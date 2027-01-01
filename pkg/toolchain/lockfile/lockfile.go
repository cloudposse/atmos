package lockfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// DirPermissions is the default permission for directories.
	dirPermissions = 0o755
	// FilePermissions is the default permission for files.
	filePermissions = 0o644
	// YamlIndent matches pkg/utils.DefaultYAMLIndent. It's duplicated here (rather than
	// importing pkg/utils) to avoid an import cycle: pkg/utils imports pkg/version, which
	// imports pkg/toolchain.
	yamlIndent = 2
)

// lockFileHeader is the YAML preamble written to the top of every toolchain.lock.yaml.
// It is informational only — the YAML parser ignores comment lines — but it tells humans
// what this file is and how to interact with it. Trailing blank line separates the
// preamble from the YAML body for readability.
const lockFileHeader = `# toolchain.lock.yaml — programmatically managed by Atmos.
#
# This file pins exact versions, URLs, and SHA-256 checksums for every tool the
# Atmos toolchain installs, across every platform the registry advertises. It is
# the source of truth for reproducible installs in CI, on teammates' machines,
# and across OS / arch boundaries.
#
# RECOMMENDATION: commit this file to version control alongside atmos.yaml.
# Committing it is the entire point — without it in git, "reproducible" is a
# promise the next clone can't keep.
#
# Equivalents in other ecosystems:
#   - pnpm:      pnpm-lock.yaml
#   - cargo:     Cargo.lock
#   - terraform: .terraform.lock.hcl
#   - aqua:      aqua-checksums.json
#
# Do not edit by hand. To regenerate:
#   atmos toolchain lock        # refresh for every registry-advertised platform
#   atmos toolchain install     # additive: add the current platform if missing

`

// Error definitions for the lockfile package.
var (
	// ErrInvalidLockFile indicates the lock file is malformed or missing required fields.
	ErrInvalidLockFile = errors.New("invalid lock file")

	// ErrLockFileNil indicates the lock file is nil.
	ErrLockFileNil = errors.New("lock file is nil")

	// ErrToolMissingVersion indicates a tool entry has no version entries.
	ErrToolMissingVersion = errors.New("tool missing version")

	// ErrToolNoPlatforms indicates a version entry has no platform entries.
	ErrToolNoPlatforms = errors.New("tool has no platform entries")

	// ErrPlatformNoURL indicates a platform entry is missing the URL field.
	ErrPlatformNoURL = errors.New("platform entry missing URL")

	// ErrPlatformNoChecksum indicates a platform entry is missing the checksum field.
	ErrPlatformNoChecksum = errors.New("platform entry missing checksum")

	// ErrToolEntryNil indicates a tool entry in the lock file is nil.
	ErrToolEntryNil = errors.New("tool entry is nil")

	// ErrVersionEntryNil indicates a version entry in the lock file is nil.
	ErrVersionEntryNil = errors.New("version entry is nil")

	// ErrPlatformEntryNil indicates a platform entry in the lock file is nil.
	ErrPlatformEntryNil = errors.New("platform entry is nil")

	// ErrLegacyLockFileMigrationFailed indicates a pre-v2 lock file's raw bytes could not be
	// re-parsed during the v1-to-v2 migration Load performs (see migrateLegacyTools).
	ErrLegacyLockFileMigrationFailed = errors.New("failed to migrate legacy lock file")
)

// LockFile represents the toolchain.lock.yaml structure.
type LockFile struct {
	Version  int              `yaml:"version"`
	Tools    map[string]*Tool `yaml:"tools"`
	Metadata LockFileMetadata `yaml:"metadata"`
}

// Tool represents a locked tool, keyed by owner/repo. Versions holds one entry per pinned
// version of this tool (keyed by version string) -- a .tool-versions line can legitimately pin
// more than one version of the same tool (e.g. "yq 4.45.1 4.50.1"), so each version's checksum
// data must be tracked independently rather than overwriting a single flat entry.
type Tool struct {
	Versions map[string]*VersionEntry `yaml:"versions"`
}

// VersionEntry represents a single locked version of a tool.
type VersionEntry struct {
	Source      string                    `yaml:"source,omitempty"`
	Platforms   map[string]*PlatformEntry `yaml:"platforms"`
	BinaryName  string                    `yaml:"binary_name,omitempty"`
	InstalledAt string                    `yaml:"installed_at"` // RFC3339
}

// PlatformEntry represents platform-specific download information.
type PlatformEntry struct {
	URL               string   `yaml:"url"`
	Checksum          string   `yaml:"checksum"`
	Size              int64    `yaml:"size"`
	ChecksumAlgorithm string   `yaml:"checksum_algorithm,omitempty"`
	Verification      []string `yaml:"verification,omitempty"`
}

// LockFileMetadata contains metadata about the lock file.
type LockFileMetadata struct {
	GeneratedAt     string `yaml:"generated_at"` // RFC3339
	AtmosVersion    string `yaml:"atmos_version"`
	Platform        string `yaml:"platform"` // GOOS_GOARCH
	LockFileVersion int    `yaml:"lock_file_version"`
}

// New creates a new empty lock file.
func New() *LockFile {
	defer perf.Track(nil, "lockfile.New")()

	return &LockFile{
		Version: 1,
		Tools:   make(map[string]*Tool),
		Metadata: LockFileMetadata{
			GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
			AtmosVersion:    atmosVersion(),
			Platform:        runtime.GOOS + "_" + runtime.GOARCH,
			LockFileVersion: currentLockFileVersion,
		},
	}
}

// currentLockFileVersion bumped from 1 to 2 with the move from a single flat Version/Platforms
// pair per tool to a nested per-version Versions map, so a tool pinned to multiple versions
// (e.g. "yq 4.45.1 4.50.1") can have each version's checksum data recorded independently instead
// of the second locked version silently overwriting the first's.
const currentLockFileVersion = 2

// Load loads a lock file from disk.
func Load(filePath string) (*LockFile, error) {
	defer perf.Track(nil, "lockfile.Load")()

	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read lock file: %w", err)
	}

	var lockFile LockFile
	if err := yaml.Unmarshal(data, &lockFile); err != nil {
		return nil, fmt.Errorf("failed to parse lock file: %w", err)
	}

	// Validate
	if lockFile.Version == 0 {
		return nil, fmt.Errorf("%w: missing version", ErrInvalidLockFile)
	}

	// A pre-v2 lock file (every release through v1.226.0-rc.4) stores "version"/"platforms"
	// directly on the tool, not nested under a "versions" map -- unmarshaling that shape into
	// the current Tool struct silently leaves Versions nil for every tool, dropping every
	// recorded checksum. Recover it from the raw bytes rather than losing it; see Tool's doc
	// comment for why the shape changed.
	//
	// Keyed off exactly 1 (the only real prior schema version), not "< currentLockFileVersion":
	// a file with metadata version 0 is missing/invalid, not legacy-shaped, and must still fail
	// Verify's own explicit check for that below rather than being silently "fixed" here.
	if lockFile.Metadata.LockFileVersion == 1 {
		if err := migrateLegacyTools(data, &lockFile); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrLegacyLockFileMigrationFailed, err)
		}
	}

	return &lockFile, nil
}

// legacyTool is the pre-v2, flat (single-version) on-disk shape of a locked tool -- see Tool's
// doc comment for why this changed to a nested Versions map. Used only to recover a v1
// toolchain.lock.yaml's data during the migration Load performs.
type legacyTool struct {
	Version     string                    `yaml:"version"`
	Source      string                    `yaml:"source,omitempty"`
	Platforms   map[string]*PlatformEntry `yaml:"platforms"`
	BinaryName  string                    `yaml:"binary_name,omitempty"`
	InstalledAt string                    `yaml:"installed_at"`
}

// migrateLegacyTools re-parses the raw lock file bytes in the pre-v2 flat shape and folds any
// tool that came back with no Versions data (from the initial, v2-shaped unmarshal in Load)
// into a single-entry Versions map, preserving its recorded checksum data. Tools that already
// have Versions data (e.g. a file re-saved after a partial upgrade) are left untouched.
func migrateLegacyTools(raw []byte, lockFile *LockFile) error {
	var legacy struct {
		Tools map[string]*legacyTool `yaml:"tools"`
	}
	if err := yaml.Unmarshal(raw, &legacy); err != nil {
		return err
	}

	if lockFile.Tools == nil {
		lockFile.Tools = make(map[string]*Tool)
	}

	for name, old := range legacy.Tools {
		if old == nil || old.Version == "" {
			continue
		}
		tool := lockFile.Tools[name]
		if tool == nil {
			tool = &Tool{}
			lockFile.Tools[name] = tool
		}
		if len(tool.Versions) > 0 {
			continue
		}
		tool.Versions = map[string]*VersionEntry{
			old.Version: {
				Source:      old.Source,
				Platforms:   old.Platforms,
				BinaryName:  old.BinaryName,
				InstalledAt: old.InstalledAt,
			},
		}
	}

	lockFile.Metadata.LockFileVersion = currentLockFileVersion
	return nil
}

// Save writes the lock file to disk, updating metadata fields and creating parent directories if needed.
// The function updates GeneratedAt, AtmosVersion, and Platform fields in the lockfile metadata to reflect
// the current environment. It creates the parent directory structure if it doesn't exist (with 0o755 permissions)
// and writes the lockfile with 0o644 permissions. Returns an error if the lockfile is nil, marshaling fails,
// directory creation fails, or file writing fails.
func Save(filePath string, lockFile *LockFile) error {
	defer perf.Track(nil, "lockfile.Save")()

	if lockFile == nil {
		return ErrLockFileNil
	}

	// Update metadata
	lockFile.Metadata.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	lockFile.Metadata.AtmosVersion = atmosVersion()
	lockFile.Metadata.Platform = runtime.GOOS + "_" + runtime.GOARCH

	data, err := marshalYAMLIndented(lockFile)
	if err != nil {
		return fmt.Errorf("failed to marshal lock file: %w", err)
	}

	// Ensure directory exists
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, dirPermissions); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	content := lockFileHeader + string(data)

	// An existing lockfile may be mounted as an individual file in a container.
	if err := filesystem.WriteFileAtomicOrInPlace(filesystem.NewOSFileSystem(), filesystem.ResolveSymlinkTarget(filePath), []byte(content), filePermissions); err != nil {
		return fmt.Errorf("failed to write lock file: %w", err)
	}

	return nil
}

// marshalYAMLIndented marshals v with the repo's 2-space YAML indent standard. A bare
// yaml.Marshal defaults to yaml.v3's 4-space indent, which drifted toolchain.lock.yaml away
// from every other Atmos-generated YAML file.
func marshalYAMLIndented(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(yamlIndent)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// atmosVersion reads build metadata without importing pkg/version. Keeping the
// lock-format package below the toolchain installer avoids an import cycle and
// lets every writer use this canonical model.
func atmosVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "unknown"
}

// GetOrCreateTool gets or creates a tool entry in the lock file.
func (lf *LockFile) GetOrCreateTool(tool string) *Tool {
	defer perf.Track(nil, "lockfile.LockFile.GetOrCreateTool")()

	if lf.Tools == nil {
		lf.Tools = make(map[string]*Tool)
	}

	if entry, exists := lf.Tools[tool]; exists {
		if entry.Versions == nil {
			entry.Versions = make(map[string]*VersionEntry)
		}
		return entry
	}

	entry := &Tool{Versions: make(map[string]*VersionEntry)}
	lf.Tools[tool] = entry
	return entry
}

// GetOrCreateVersion gets or creates the entry for a specific version of this tool. Locking or
// installing a second version of an already-locked tool must not disturb any other version's
// recorded data -- each version's checksum/platform data lives in its own entry.
func (t *Tool) GetOrCreateVersion(version string) *VersionEntry {
	defer perf.Track(nil, "lockfile.Tool.GetOrCreateVersion")()

	if t.Versions == nil {
		t.Versions = make(map[string]*VersionEntry)
	}

	if entry, exists := t.Versions[version]; exists {
		if entry.Platforms == nil {
			entry.Platforms = make(map[string]*PlatformEntry)
		}
		return entry
	}

	entry := &VersionEntry{
		Platforms:   make(map[string]*PlatformEntry),
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	}
	t.Versions[version] = entry
	return entry
}

// RemoveTool removes a tool (all of its locked versions) from the lock file.
func (lf *LockFile) RemoveTool(tool string) {
	defer perf.Track(nil, "lockfile.LockFile.RemoveTool")()

	delete(lf.Tools, tool)
}

// RemoveVersion removes a single locked version of this tool.
func (t *Tool) RemoveVersion(version string) {
	defer perf.Track(nil, "lockfile.Tool.RemoveVersion")()

	delete(t.Versions, version)
}

// Verify verifies the integrity and validity of the lock file at the specified path.
// It loads the lockfile from disk and performs comprehensive validation including:
// version field checks, metadata validation, and per-tool validation (version presence,
// platform entries existence, and platform-specific URL/checksum requirements).
// Returns nil if the lockfile is valid, or an error describing the validation failure
// (e.g., missing required fields, nil entries, empty values).
func Verify(filePath string) error {
	defer perf.Track(nil, "lockfile.Verify")()

	lockFile, err := Load(filePath)
	if err != nil {
		return err
	}

	// Basic validation.
	if lockFile.Version == 0 {
		return fmt.Errorf("%w: version is 0", ErrInvalidLockFile)
	}

	if lockFile.Metadata.LockFileVersion == 0 {
		return fmt.Errorf("%w: metadata version is 0", ErrInvalidLockFile)
	}

	// Validate each tool entry.
	for toolName, tool := range lockFile.Tools {
		if err := validateToolEntry(toolName, tool); err != nil {
			return err
		}
	}

	return nil
}

// validateToolEntry validates a single tool entry in the lock file.
func validateToolEntry(toolName string, tool *Tool) error {
	// Guard against nil entries.
	if tool == nil {
		return fmt.Errorf("%w: %s", ErrToolEntryNil, toolName)
	}

	if len(tool.Versions) == 0 {
		return fmt.Errorf("%w: %s", ErrToolMissingVersion, toolName)
	}

	for version, entry := range tool.Versions {
		if err := validateVersionEntry(toolName, version, entry); err != nil {
			return err
		}
	}

	return nil
}

// validateVersionEntry validates a single locked version of a tool.
func validateVersionEntry(toolName, version string, entry *VersionEntry) error {
	if entry == nil {
		return fmt.Errorf("%w: %s@%s", ErrVersionEntryNil, toolName, version)
	}

	if len(entry.Platforms) == 0 {
		return fmt.Errorf("%w: %s@%s", ErrToolNoPlatforms, toolName, version)
	}

	for platform, platformEntry := range entry.Platforms {
		if err := validatePlatformEntry(toolName, platform, platformEntry); err != nil {
			return err
		}
	}

	return nil
}

// validatePlatformEntry validates a single platform entry for a tool.
func validatePlatformEntry(toolName, platform string, entry *PlatformEntry) error {
	// Guard against nil platform entries.
	if entry == nil {
		return fmt.Errorf("%w: %s/%s", ErrPlatformEntryNil, toolName, platform)
	}
	if entry.URL == "" {
		return fmt.Errorf("%w: %s/%s", ErrPlatformNoURL, toolName, platform)
	}
	if entry.Checksum == "" {
		return fmt.Errorf("%w: %s/%s", ErrPlatformNoChecksum, toolName, platform)
	}
	return nil
}
