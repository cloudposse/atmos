package toolchain

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/cloudposse/atmos/pkg/filelock"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	manifestLF                       = "\n"
	defaultFileWritePermissions      = 0o644
	toolVersionsDirectoryPermissions = 0o755
)

// ToolVersions represents the .tool-versions file format (asdf-compatible: tool -> list of versions, first is default).
type ToolVersions struct {
	Tools map[string][]string
}

// LoadToolVersions loads a .tool-versions file (asdf-compatible: tool version1 [version2 ...]).
func LoadToolVersions(filePath string) (*ToolVersions, error) {
	defer perf.Track(nil, "toolchain.LoadToolVersions")()

	// A missing manifest is a read failure, not a reason to create its directory
	// or concurrency lock (particularly during automatic bootstrap).
	if _, err := os.Stat(filePath); err != nil {
		return nil, err
	}

	return loadToolVersionsShared(filePath, false)
}

// LoadToolVersionsLenient loads a .tool-versions file like LoadToolVersions, but
// skips malformed lines (a tool without a version) with a warning instead of
// failing. Use it only for read-only consumers such as project tool defaults;
// callers that rewrite the file must use LoadToolVersions so no line is dropped.
func LoadToolVersionsLenient(filePath string) (*ToolVersions, error) {
	defer perf.Track(nil, "toolchain.LoadToolVersionsLenient")()

	if _, err := os.Stat(filePath); err != nil {
		return nil, err
	}
	return loadToolVersionsShared(filePath, true)
}

// loadToolVersionsShared reads the manifest under the shared lock with the requested parsing strictness.
func loadToolVersionsShared(filePath string, lenient bool) (*ToolVersions, error) {
	var toolVersions *ToolVersions
	err := withToolVersionsSharedLock(filePath, func() error {
		var err error
		toolVersions, err = loadToolVersionsFile(filePath, lenient)
		return err
	})
	return toolVersions, err
}

// loadToolVersionsUnlocked strictly parses a manifest without acquiring an additional lock.
func loadToolVersionsUnlocked(filePath string) (*ToolVersions, error) {
	return loadToolVersionsFile(filePath, false)
}

// loadToolVersionsFile reads and parses versions, optionally warning and skipping malformed lines.
func loadToolVersionsFile(filePath string, lenient bool) (*ToolVersions, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	toolVersions := &ToolVersions{
		Tools: make(map[string][]string),
	}

	lines := strings.Split(string(data), manifestLF)
	for i, line := range lines {
		declaration, _ := splitManifestComment(line)
		line = strings.TrimSpace(declaration)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			if lenient {
				log.Warn("Skipping malformed .tool-versions line: missing version", "file", filePath, "line", i+1, "content", line)
				continue
			}
			return nil, fmt.Errorf("%w: invalid format at line %d: '%s' (missing version)", ErrInvalidToolSpec, i+1, line)
		}
		tool := parts[0]
		versions := parts[1:]
		toolVersions.Tools[tool] = append(toolVersions.Tools[tool], versions...)
	}

	return toolVersions, nil
}

// SaveToolVersions saves a ToolVersions struct to a .tool-versions file (asdf-compatible).
func SaveToolVersions(filePath string, toolVersions *ToolVersions) error {
	defer perf.Track(nil, "toolchain.SaveToolVersions")()
	return withToolVersionsLock(filePath, func() error {
		return saveToolVersionsUnlocked(filePath, toolVersions)
	})
}

func saveToolVersionsUnlocked(filePath string, toolVersions *ToolVersions) error {
	if toolVersions == nil || toolVersions.Tools == nil {
		return fmt.Errorf("%w: toolVersions or toolVersions.Tools is nil", ErrInvalidToolSpec)
	}
	for tool, versions := range toolVersions.Tools {
		for _, version := range versions {
			if strings.HasPrefix(version, "#") {
				return fmt.Errorf("%w: version %q for %s starts a manifest comment", ErrInvalidToolSpec, version, tool)
			}
		}
		if slices.Contains(versions, "") {
			return fmt.Errorf("%w: tool '%s' is missing a version", ErrInvalidToolSpec, tool)
		}
	}
	// #nosec G703 -- filePath is the configured manifest itself. Tool names and versions are only file contents.
	original, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := renderManifest(string(original), toolVersions.Tools)
	// #nosec G703 -- update the same caller-selected manifest under its writer lock.
	return os.WriteFile(filePath, []byte(content), defaultFileWritePermissions)
}

// A comment starts at a field boundary. A hash inside a ref is part of that ref.
func splitManifestComment(line string) (string, string) {
	boundary := true
	for i, r := range line {
		if r == '#' && boundary {
			return line[:i], line[i:]
		}
		boundary = unicode.IsSpace(r)
	}
	return line, ""
}

// Keep untouched declarations byte-for-byte, including repeated keys. A changed
// declaration is written once, retaining comments from its other original lines.
func renderManifest(original string, tools map[string][]string) string {
	old := make(map[string][]string)
	for line := range strings.Lines(original) {
		data, _ := splitManifestComment(line)
		if parts := strings.Fields(data); len(parts) > 0 {
			old[parts[0]] = append(old[parts[0]], parts[1:]...)
		}
	}
	var out strings.Builder
	written := map[string]bool{}
	for line := range strings.Lines(original) {
		out.WriteString(rewriteManifestLine(line, tools, old, written))
	}
	newline := manifestLF
	if strings.Contains(original, "\r\n") {
		newline = "\r\n"
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if written[name] || len(tools[name]) == 0 {
			continue
		}
		if out.Len() > 0 && !strings.HasSuffix(out.String(), manifestLF) {
			out.WriteString(newline)
		}
		out.WriteString(name + " " + strings.Join(tools[name], " ") + newline)
	}
	return out.String()
}

func rewriteManifestLine(line string, tools, old map[string][]string, written map[string]bool) string {
	text := strings.TrimSuffix(strings.TrimSuffix(line, manifestLF), "\r")
	ending := line[len(text):]
	data, comment := splitManifestComment(text)
	parts := strings.Fields(data)
	if len(parts) == 0 {
		return line
	}
	name := parts[0]
	first := !written[name]
	written[name] = true
	if slices.Equal(old[name], tools[name]) {
		return line
	}
	indent := data[:len(data)-len(strings.TrimLeftFunc(data, unicode.IsSpace))]
	if first && len(tools[name]) > 0 {
		trailing := data[len(strings.TrimRightFunc(data, unicode.IsSpace)):]
		return indent + name + " " + strings.Join(tools[name], " ") + trailing + comment + ending
	}
	if comment != "" {
		return indent + comment + ending
	}
	return ""
}

// AddVersionToTool adds a version to a tool, optionally as default (front of list).
func AddVersionToTool(toolVersions *ToolVersions, tool, version string, asDefault bool) {
	defer perf.Track(nil, "toolchain.AddVersionToTool")()

	// Guard against nil map.
	if toolVersions.Tools == nil {
		toolVersions.Tools = make(map[string][]string)
	}

	// asDefault mirrors asdf's own "set" convention: the whole line becomes exactly the
	// version given, full stop -- not a merge that preserves other previously-pinned
	// versions. asdf's docs describe `asdf set <tool> <version>` as equivalent to
	// `echo "<tool> <version>" > .tool-versions`. This is what lets set/add --default/update
	// keep the documented guarantee that a tool is never left pinned to two versions at once.
	if asDefault {
		toolVersions.Tools[tool] = []string{version}
		return
	}

	versions := toolVersions.Tools[tool]
	for _, v := range versions {
		if v == version {
			return
		}
	}
	toolVersions.Tools[tool] = append(versions, version)
}

// GetDefaultVersion returns the default (first) version for a tool.
func GetDefaultVersion(toolVersions *ToolVersions, tool string) (string, bool) {
	defer perf.Track(nil, "toolchain.GetDefaultVersion")()

	versions := toolVersions.Tools[tool]
	if len(versions) == 0 {
		return "", false
	}
	return versions[0], true
}

// GetAllVersions returns all versions for a tool.
func GetAllVersions(toolVersions *ToolVersions, tool string) []string {
	defer perf.Track(nil, "toolchain.GetAllVersions")()

	return toolVersions.Tools[tool]
}

// AddToolToVersions adds a tool/version combination to the .tool-versions file
// If the tool already exists, it updates the version
// If the aliased version already exists, it skips adding the non-aliased version to prevent duplicates.
func AddToolToVersions(filePath, tool, version string) error {
	defer perf.Track(nil, "toolchain.AddToolToVersions")()

	return addToolToVersionsInternal(filePath, tool, version, false)
}

// AddToolToVersionsAsDefault adds a tool and version to the .tool-versions file as the default
// If the tool already exists, it updates the version and sets it as default.
func AddToolToVersionsAsDefault(filePath, tool, version string) error {
	defer perf.Track(nil, "toolchain.AddToolToVersionsAsDefault")()

	return addToolToVersionsInternal(filePath, tool, version, true)
}

// addToolToVersionsInternal is the single path for adding tools to .tool-versions
// All other functions should use this to ensure consistent duplicate checking.
func addToolToVersionsInternal(filePath, tool, version string, asDefault bool) error {
	defer perf.Track(nil, "toolchain.addToolToVersionsInternal")()

	if version == "" {
		return fmt.Errorf("%w: cannot add tool '%s' without a version", ErrInvalidToolSpec, tool)
	}
	if version == VersionSystem {
		if _, err := ResolvePathRequest(GetAtmosConfig(), tool, version); err != nil {
			return err
		}
	}
	return withToolVersionsLock(filePath, func() error {
		// Load existing tool versions while holding the lock so separate Atmos
		// processes cannot lose each other's additions.
		toolVersions, err := loadToolVersionsUnlocked(filePath)
		if err != nil {
			if !os.IsNotExist(err) {
				return fmt.Errorf("failed to load existing .tool-versions: %w", err)
			}
			toolVersions = &ToolVersions{Tools: make(map[string][]string)}
		}

		recipe, err := SystemRecipe(GetAtmosConfig(), tool)
		if err != nil {
			return err
		}
		if recipe != nil {
			keys := systemManifestKeys(GetAtmosConfig(), toolVersions, systemRecipeID(recipe))
			if len(keys) == 0 {
				keys = []string{tool}
			}
			return addSystemPin(filePath, toolVersions, keys, version, asDefault)
		}

		if duplicateKey := duplicateManagedVersion(toolVersions, tool, version); duplicateKey != "" {
			// The version is already tracked under a different key (an alias vs. its
			// canonical owner/repo form, or vice versa). Don't create a second,
			// disconnected entry -- but when the caller wants this version to become
			// the default, promote it within its existing key instead of silently
			// doing nothing.
			if asDefault {
				AddVersionToTool(toolVersions, duplicateKey, version, true)
				return saveToolVersionsUnlocked(filePath, toolVersions)
			}
			return nil
		}

		AddVersionToTool(toolVersions, tool, version, asDefault)
		return saveToolVersionsUnlocked(filePath, toolVersions)
	})
}

// A PATH declaration names an executable directly and has no registry identity.
func duplicateManagedVersion(versions *ToolVersions, tool, version string) string {
	if version == VersionSystem {
		return ""
	}
	return findDuplicateKey(versions, tool, version, NewInstaller().GetResolver())
}

func withToolVersionsLock(filePath string, fn func() error) error {
	lock, err := toolVersionsLock(filePath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(filePath), toolVersionsDirectoryPermissions); err != nil {
		return fmt.Errorf("create .tool-versions directory: %w", err)
	}
	return lock.WithExclusive(context.Background(), fn)
}

// withToolVersionsSharedLock uses the same external lock as writers, so reads
// work in read-only projects without creating a sibling lock file. Lock failures
// prevent reads as well as writes; callbacks never run without coordination.
func withToolVersionsSharedLock(filePath string, fn func() error) error {
	lock, err := toolVersionsLock(filePath)
	if err != nil {
		return err
	}
	return lock.WithShared(context.Background(), fn)
}

// toolVersionsLock keeps coordination state outside the project, so even a
// read-only project can be read under a shared lock. Never remove these files:
// replacing a lock inode would let concurrent processes acquire different locks.
func toolVersionsLock(filePath string) (*filelock.Lock, error) {
	return toolVersionsLockWithCasePolicy(filePath, toolVersionsPreserveCase)
}

func toolVersionsLockWithCasePolicy(filePath string, preserveCase func(string) (bool, error)) (*filelock.Lock, error) {
	defer perf.Track(nil, "toolchain.toolVersionsLockWithCasePolicy")()

	absolutePath, err := filepath.Abs(filePath)
	if err != nil {
		return nil, fmt.Errorf("resolve .tool-versions path: %w", err)
	}
	canonicalPath, err := canonicalToolVersionsPath(absolutePath)
	if err != nil {
		return nil, fmt.Errorf("resolve .tool-versions symlinks: %w", err)
	}
	canonicalPath, err = canonicalToolVersionsCase(canonicalPath, preserveCase)
	if err != nil {
		return nil, fmt.Errorf("resolve .tool-versions path casing: %w", err)
	}
	dir, err := xdg.GetXDGDataDir(filepath.Join("locks", "tool-versions"), toolVersionsDirectoryPermissions)
	if err != nil {
		return nil, fmt.Errorf("create .tool-versions lock directory: %w", err)
	}
	return filelock.New(filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(canonicalPath))))), nil
}

// canonicalToolVersionsCase preserves names only when the parent directory's
// metadata establishes case-sensitive lookups. Unknown filesystems fold names
// conservatively, which may serialize distinct manifests but never splits aliases.
// Missing suffixes inherit the nearest existing directory's behavior, so a first
// writer and later readers use the same key.
// Native metadata queries avoid creating probe files in read-only projects.
// The policy never depends on directory contents, so creating a file cannot
// change a held lock's identity.
func canonicalToolVersionsCase(path string, preserveCase func(string) (bool, error)) (string, error) {
	volume := filepath.VolumeName(path)
	separator := string(filepath.Separator)
	parent := volume + separator
	key := strings.ToLower(volume) + separator
	sensitive := true
	for _, name := range strings.Split(strings.TrimPrefix(path[len(volume):], separator), separator) {
		parentSensitive, err := preserveCase(parent)
		if err == nil {
			sensitive = parentSensitive
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent = filepath.Join(parent, name)
		if !sensitive {
			name = strings.ToLower(name)
		}
		key = filepath.Join(key, name)
	}
	return key, nil
}

// toolVersionsFallbackCasePolicy validates access and conservatively folds lock
// keys when the filesystem cannot establish its case behavior. This affects
// coordination only; manifest I/O always retains the original path spelling.
func toolVersionsFallbackCasePolicy(path string) (bool, error) {
	_, err := os.Stat(path)
	return false, err
}

// canonicalToolVersionsPath resolves existing symlinks, including a dangling
// manifest symlink, and preserves missing path suffixes. Thus first-time writers
// use the same lock before and after creating a manifest or its parent directory.
func canonicalToolVersionsPath(path string) (string, error) {
	defer perf.Track(nil, "toolchain.canonicalToolVersionsPath")()

	resolved, err := filepath.EvalSymlinks(path)
	if err == nil || !os.IsNotExist(err) {
		return resolved, err
	}
	info, statErr := os.Lstat(path)
	if statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return canonicalToolVersionsSymlink(path)
	}
	parentPath := filepath.Dir(path)
	if parentPath == path {
		return "", err
	}
	parent, parentErr := canonicalToolVersionsPath(parentPath)
	if parentErr != nil {
		return "", parentErr
	}
	// A missing suffix is creatable only below directories. Some platforms
	// report a missing path when an existing ancestor is actually a file.
	if parentInfo, statErr := os.Stat(parent); statErr == nil && !parentInfo.IsDir() {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// canonicalToolVersionsSymlink resolves a dangling manifest link relative to its
// own directory so readers and first-time writers coordinate on the same path.
func canonicalToolVersionsSymlink(path string) (string, error) {
	defer perf.Track(nil, "toolchain.canonicalToolVersionsSymlink")()

	target, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return canonicalToolVersionsPath(target)
}

// isLockUnavailableError reports whether err means the lock file cannot be
// created or opened because of permissions or a read-only filesystem.
func isLockUnavailableError(err error) bool {
	return errors.Is(err, fs.ErrPermission) || isReadOnlyFilesystemError(err)
}

// findDuplicateKey checks whether adding a tool/version combination would create a duplicate
// with an existing aliased version, and if so returns the key under which the version is
// already tracked. For example, if "opentofu/opentofu 1.10.3" already exists, adding
// "opentofu 1.10.3" would create a duplicate, and findDuplicateKey returns "opentofu/opentofu".
// Returns "" when there is no duplicate.
func findDuplicateKey(toolVersions *ToolVersions, tool, version string, resolver ToolResolver) string {
	// Check if the tool is an alias that conflicts with an existing full name.
	if key := aliasConflictsWithFullName(toolVersions, tool, version, resolver); key != "" {
		return key
	}

	// Check if the tool is a full name that conflicts with an existing alias.
	if key := fullNameConflictsWithAlias(toolVersions, tool, version, resolver); key != "" {
		return key
	}

	return ""
}

// aliasConflictsWithFullName checks if an alias conflicts with an existing full name entry.
// For example, if "opentofu/opentofu 1.10.3" already exists, adding "opentofu 1.10.3" would be a
// duplicate. Returns the conflicting key ("opentofu/opentofu"), or "" if there is none.
func aliasConflictsWithFullName(toolVersions *ToolVersions, tool, version string, resolver ToolResolver) string {
	// Check if the tool is an alias (e.g., "opentofu").
	owner, repo, err := resolver.Resolve(tool)
	if err != nil || owner == "" || repo == "" {
		return ""
	}

	// This is an alias, check if the full name already exists.
	aliasKey := owner + "/" + repo
	versions, ok := toolVersions.Tools[aliasKey]
	if !ok {
		return ""
	}

	// Check if any existing version matches.
	for _, v := range versions {
		if v == version {
			return aliasKey // Duplicate found.
		}
	}

	return ""
}

// fullNameConflictsWithAlias checks if a full name conflicts with an existing alias entry.
// For example, if "opentofu 1.10.3" already exists, adding "opentofu/opentofu 1.10.3" would be a
// duplicate. Returns the conflicting key ("opentofu"), or "" if there is none.
func fullNameConflictsWithAlias(toolVersions *ToolVersions, tool, version string, resolver ToolResolver) string {
	for existingTool, versions := range toolVersions.Tools {
		// Resolving a shorthand may query a remote catalog. Only an equal
		// version could be a duplicate, regardless of the declaration's name.
		if existingTool == tool || !slices.Contains(versions, version) {
			continue
		}
		owner, repo, err := resolver.Resolve(existingTool)
		if err == nil && owner != "" && repo != "" && owner+"/"+repo == tool {
			return existingTool
		}
	}

	return ""
}

// LookupToolVersion attempts to find the version for a tool, trying both the raw name and its resolved alias.
// Returns the key found (raw or alias), the version, and whether it was found.
func LookupToolVersion(tool string, toolVersions *ToolVersions, resolver ToolResolver) (resolvedKey, version string, found bool) {
	defer perf.Track(nil, "toolchain.LookupToolVersion")()

	// Try raw tool name first
	if versions, ok := toolVersions.Tools[tool]; ok && len(versions) > 0 {
		return tool, versions[0], true
	}
	// Try alias resolution
	owner, repo, err := resolver.Resolve(tool)
	if err == nil {
		aliasKey := owner + "/" + repo
		if versions, ok := toolVersions.Tools[aliasKey]; ok && len(versions) > 0 {
			return aliasKey, versions[0], true
		}
	}
	return "", "", false
}

// ToolVersionLookupResult holds the result of looking up a tool version.
type ToolVersionLookupResult struct {
	ResolvedKey string // The key found (raw tool name or owner/repo alias).
	Version     string // The version string.
	Found       bool   // Whether the tool was found in toolVersions.
	UsedLatest  bool   // Whether 'latest' was used as a fallback.
}

// LookupToolVersionOrLatest attempts to find the version for a tool, trying both the raw name and its resolved alias.
// If not found, but the alias resolves, returns 'latest' as the version and usedLatest=true.
func LookupToolVersionOrLatest(tool string, toolVersions *ToolVersions, resolver ToolResolver) ToolVersionLookupResult {
	defer perf.Track(nil, "toolchain.LookupToolVersionOrLatest")()

	// Try raw tool name first
	if versions, ok := toolVersions.Tools[tool]; ok && len(versions) > 0 {
		return ToolVersionLookupResult{ResolvedKey: tool, Version: versions[0], Found: true, UsedLatest: false}
	}
	// Try alias resolution
	owner, repo, err := resolver.Resolve(tool)
	if err == nil {
		aliasKey := owner + "/" + repo
		if versions, ok := toolVersions.Tools[aliasKey]; ok && len(versions) > 0 {
			return ToolVersionLookupResult{ResolvedKey: aliasKey, Version: versions[0], Found: true, UsedLatest: false}
		}
		// Alias resolves, but not in toolVersions: fallback to latest
		return ToolVersionLookupResult{ResolvedKey: aliasKey, Version: "latest", Found: false, UsedLatest: true}
	}
	return ToolVersionLookupResult{ResolvedKey: "", Version: "", Found: false, UsedLatest: false}
}

// ParseToolVersionArg parses a CLI argument in the form tool, tool@version, or owner/repo@version.
// Returns tool (or owner/repo), version (may be empty), and error if invalid.
func ParseToolVersionArg(arg string) (string, string, error) {
	defer perf.Track(nil, "toolchain.ParseToolVersionArg")()

	if arg == "" {
		return "", "", fmt.Errorf("%w: empty tool argument", ErrInvalidToolSpec)
	}
	if strings.Count(arg, "@") > 1 {
		return "", "", fmt.Errorf("%w: %q (multiple @)", ErrInvalidToolSpec, arg)
	}
	parts := strings.SplitN(arg, "@", 2)
	if len(parts) == 1 {
		if parts[0] == "" {
			return "", "", fmt.Errorf("%w: %q (missing tool name)", ErrInvalidToolSpec, arg)
		}
		return parts[0], "", nil
	}
	if parts[0] == "" {
		return "", "", fmt.Errorf("%w: %q (missing tool name before @)", ErrInvalidToolSpec, arg)
	}
	if parts[1] == "" {
		return "", "", fmt.Errorf("%w: %q (missing version after @)", ErrInvalidToolSpec, arg)
	}
	return parts[0], parts[1], nil
}

// RemoveToolFromVersions removes a tool from the .tool-versions file.
func RemoveToolFromVersions(filePath, tool, version string) error {
	defer perf.Track(nil, "toolchain.RemoveToolFromVersions")()

	return withToolVersionsLock(filePath, func() error {
		toolVersions, err := loadToolVersionsUnlocked(filePath)
		if err != nil {
			return fmt.Errorf("failed to load .tool-versions: %w", err)
		}
		delete(toolVersions.Tools, tool)
		return saveToolVersionsUnlocked(filePath, toolVersions)
	})
}

func addSystemPin(filePath string, toolVersions *ToolVersions, keys []string, version string, asDefault bool) error {
	if err := validateSystemPin(version); err != nil {
		return err
	}
	changed := false
	for _, key := range keys {
		old := toolVersions.Tools[key]
		if len(old) == 1 && old[0] == version {
			continue
		}
		if len(old) > 0 && !asDefault {
			return fmt.Errorf("%w: %s already requires %s; use add --default to replace it", ErrInvalidToolSpec, key, strings.Join(old, " "))
		}
		toolVersions.Tools[key] = []string{version}
		changed = true
	}
	if !changed {
		return nil
	}
	return saveToolVersionsUnlocked(filePath, toolVersions)
}
