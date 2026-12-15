// Package lockfile stores the immutable identities and installed-file inventory
// produced by Atmos vendoring.
//
// intentionally throughout this file (map iteration + mutate + reassign, by-value receipt
// building); pointer indirection would fight the existing read-modify-write pattern LockFile's map
// requires (Go cannot take the address of a map value).
//
//nolint:gocritic // Artifact/RecordTarget/MaterializationParams are value-semantics structs copied
package lockfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/vendor"
)

const (
	// DefaultFileName is the default committed vendor lock file.
	DefaultFileName = "vendor.lock.yaml"
	lockVersion     = 1
	fileMode        = 0o644
	directoryMode   = 0o755
	// Wraps a sentinel and an underlying error around a quoted path.
	errWrapPathFormat = "%w %q: %w"
	// Wraps a sentinel around a quoted value with no further error to chain.
	errWrapQuotedFormat = "%w: %q"
	// The "." path element Clean/Dir return for an empty or fully-consumed relative path.
	currentDirToken = "."
)

// LockFile is the versioned vendor.lock.yaml format.
type LockFile struct {
	Version   int                 `yaml:"version" json:"version"`
	Artifacts map[string]Artifact `yaml:"artifacts" json:"artifacts"`
}

// Artifact is one independently materialized source, target, or mixin.
type Artifact struct {
	Name   string `yaml:"name,omitempty" json:"name,omitempty"`
	Kind   string `yaml:"kind" json:"kind"`
	Target string `yaml:"target" json:"target"`
	Source Source `yaml:"source" json:"source"`
	Files  []File `yaml:"files" json:"files"`
	Order  int    `yaml:"order" json:"order"`
	// IncludedPaths/ExcludedPaths are the copy-filter patterns in effect when this artifact was
	// recorded (see RecordOptions.IncludedPaths/ExcludedPaths). Omitted entirely for artifacts
	// recorded with no filtering (mixins, and unfiltered sources), so a committed lock file written
	// before these fields existed loads with both nil -- IsMaterialized treats that identically to
	// an explicit empty list, never spuriously reporting drift on an old receipt.
	IncludedPaths []string `yaml:"included_paths,omitempty" json:"included_paths,omitempty"`
	ExcludedPaths []string `yaml:"excluded_paths,omitempty" json:"excluded_paths,omitempty"`
}

// Source identifies the immutable artifact that was installed.
type Source struct {
	Declared     string `yaml:"declared" json:"declared"`
	Resolved     string `yaml:"resolved,omitempty" json:"resolved,omitempty"`
	Digest       string `yaml:"digest,omitempty" json:"digest,omitempty"`
	ETag         string `yaml:"etag,omitempty" json:"etag,omitempty"`
	LastModified string `yaml:"last_modified,omitempty" json:"last_modified,omitempty"`
	// QueryDigest distinguishes fetch options such as Git refs without storing raw
	// query parameters, which may contain credentials, in a committed receipt.
	QueryDigest string `yaml:"query_digest,omitempty" json:"query_digest,omitempty"`
	// VersionConstraint is the raw semver-range expression declared in a source's `version:` field
	// (e.g. "^1.0.0"), populated only when `version:` was a range rather than an exact pin. Empty
	// for every exact-pinned source -- the overwhelming common case. Distinct from Resolved above:
	// Resolved is the post-fetch resolved identity (e.g. a resolved commit/digest);
	// VersionConstraint/ResolvedVersion are pre-fetch version-range resolution provenance -- see
	// pkg/vendoring/install/version_resolve.go.
	VersionConstraint string `yaml:"version_constraint,omitempty" json:"version_constraint,omitempty"`
	// ResolvedVersion is the concrete version VersionConstraint last resolved to. Empty whenever
	// VersionConstraint is empty.
	ResolvedVersion string `yaml:"resolved_version,omitempty" json:"resolved_version,omitempty"`
}

// File records one lock-owned output path. SHA256 is the file bytes, or the
// symlink target text for a symlink.
type File struct {
	Path   string `yaml:"path" json:"path"`
	Type   string `yaml:"type" json:"type"`
	Mode   uint32 `yaml:"mode" json:"mode"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// Drift reports a missing or changed lock-owned file.
type Drift struct {
	Artifact string
	Path     string
	Reason   string
}

// CleanReport summarizes a vendor clean operation.
type CleanReport struct {
	Removed   []string
	Conflicts []Drift
	// Forgotten lists the component names whose lock entries were removed (or, in a dry run, would
	// be removed) because CleanOptions.PruneLock was set. Empty when PruneLock is false.
	Forgotten []string
}

// CleanOptions configures a vendor clean operation.
type CleanOptions struct {
	// Force deletes lock-owned files even when they were modified since vendoring.
	Force bool
	// DryRun reports what would be removed/forgotten without changing the filesystem or the lock.
	DryRun bool
	// PruneLock also removes the selected artifacts' entries from the lock file. Without it, lock
	// entries are preserved for future reinstalls (the default since #3169); with it, a source
	// permanently removed from vendor.yaml no longer leaves an orphan entry that `vendor verify`
	// reports as missing. See #3196.
	PruneLock bool
}

// Path returns the absolute vendor lock path for the given Atmos configuration.
func Path(config *schema.AtmosConfiguration) string { //nolint:lintroller // Trivial pure path computation; perf.Track overhead is unwarranted.
	lockPath := DefaultFileName
	basePath := configuredProjectBase(config)
	if config != nil {
		if config.Vendor.LockFile != "" {
			lockPath = config.Vendor.LockFile
		}
	}
	if filepath.IsAbs(lockPath) {
		return lockPath
	}
	if basePath == "" {
		basePath, _ = os.Getwd()
	}
	return filepath.Join(basePath, lockPath)
}

// New returns an empty lock file.
func New() *LockFile { //nolint:lintroller // Trivial constructor; perf.Track overhead is unwarranted.
	return &LockFile{Version: lockVersion, Artifacts: map[string]Artifact{}}
}

// Load returns an empty lock when no lock file has been created yet.
func Load(config *schema.AtmosConfiguration) (*LockFile, error) {
	defer perf.Track(config, "lockfile.Load")()

	data, err := os.ReadFile(Path(config))
	if os.IsNotExist(err) {
		return New(), nil
	}
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, ErrReadVendorLock, err)
	}
	lock := New()
	if err := yaml.Unmarshal(data, lock); err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, ErrParseVendorLock, err)
	}
	if lock.Version != lockVersion {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedVendorLockVersion, lock.Version)
	}
	if lock.Artifacts == nil {
		lock.Artifacts = map[string]Artifact{}
	}
	return lock, nil
}

// Save atomically replaces the committed lock with deterministic YAML.
func Save(config *schema.AtmosConfiguration, lock *LockFile) error {
	defer perf.Track(config, "lockfile.Save")()

	if lock == nil {
		lock = New()
	}
	if lock.Version == 0 {
		lock.Version = lockVersion
	}
	if lock.Artifacts == nil {
		lock.Artifacts = map[string]Artifact{}
	}
	if err := normalizeSaveArtifacts(config, lock); err != nil {
		return err
	}
	y, err := utils.ConvertToYAML(lock, utils.YAMLOptions{Indent: utils.DefaultYAMLIndent})
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrMarshalVendorLock, err)
	}
	data := []byte(y)
	return writeLockFileAtomically(Path(config), data)
}

// normalizeSaveArtifacts relativizes each artifact's target and local source paths, redacts
// credentials from its declared/resolved source before Save marshals the lock, and keeps each
// artifact's Files sorted for deterministic YAML output.
func normalizeSaveArtifacts(config *schema.AtmosConfiguration, lock *LockFile) error {
	for id, artifact := range lock.Artifacts {
		target, targetErr := projectRelativeTarget(config, artifact.Target)
		if targetErr != nil {
			return fmt.Errorf("%w: artifact %q: %w", ErrNormalizeLockTarget, id, targetErr)
		}
		artifact.Target = target
		if digest := sourceQueryDigest(artifact.Source.Declared); digest != "" {
			artifact.Source.QueryDigest = digest
		}
		artifact.Source.Declared = downloader.RedactSource(projectRelativeSource(config, artifact.Source.Declared))
		artifact.Source.Resolved = downloader.RedactSource(projectRelativeSource(config, artifact.Source.Resolved))
		sort.Slice(artifact.Files, func(i, j int) bool { return artifact.Files[i].Path < artifact.Files[j].Path })
		lock.Artifacts[id] = artifact
	}
	return nil
}

// writeLockFileAtomically marshals data to a temp file beside lockPath, then renames it into
// place -- the same write-temp-then-rename sequence Save has always used to avoid a reader ever
// observing a partially-written vendor.lock.yaml.
func writeLockFileAtomically(lockPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(lockPath), directoryMode); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrCreateVendorLockDir, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(lockPath), ".vendor.lock-*")
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrCreateTempVendorLock, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrWriteTempVendorLock, err)
	}
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrSetVendorLockPermissions, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrCloseTempVendorLock, err)
	}
	if err := os.Rename(tmpName, lockPath); err != nil { //nolint:gosec // G703: tmpName is from os.CreateTemp and lockPath from Path(), not tainted input.
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrReplaceVendorLock, err)
	}
	return nil
}

// Inventory records every regular file and symlink below root with no exclusions at all (not
// even .git). Used by tests that need to assert exact directory contents after an operation;
// production code uses VendorInventory/VendorInventoryWithPatterns instead, both of which apply
// real skip rules.
func Inventory(root string) ([]File, error) { //nolint:lintroller // Delegates entirely to the tracked walkInventory.
	return walkInventory(root, nil)
}

// VendorInventory records the files that the standard directory vendoring
// copy writes. Git metadata is deliberately excluded because the installer
// never copies it to the materialized target.
func VendorInventory(root string) ([]File, error) { //nolint:lintroller // Delegates entirely to the tracked walkInventory.
	return walkInventory(root, func(info os.FileInfo, path, _ string) (bool, error) {
		return info.IsDir() && filepath.Base(path) == ".git", nil
	})
}

// VendorInventoryWithPatterns records the exact files selected by the shared
// vendor copy policy. It allows component.yaml sources to own only copied
// files, rather than taking a broad snapshot of a component directory that
// may also contain local configuration or mixin output.
func VendorInventoryWithPatterns(root string, includedPaths, excludedPaths []string) ([]File, error) { //nolint:lintroller // Delegates entirely to the tracked walkInventory.
	return walkInventory(root, inventorySkipWithDirParity(root, includedPaths, excludedPaths))
}

// inventorySkipWithDirParity wraps the shared vendor skip policy with glob-copy parity: the
// vendor.yaml copy path (copyToTargetWithPatterns) copies a *directory* matched by an
// included_paths pattern recursively, while vendor.CreateSkipFunc matches include patterns
// per-file. Without this wrapper, `included_paths: ["modules"]` vendors every file under
// modules/ but records none of them, so Verify would silently trust an unchecked subtree.
// A file rejected by the per-file matcher is therefore re-admitted when a non-excluded
// ancestor directory matches an include pattern.
func inventorySkipWithDirParity(root string, includedPaths, excludedPaths []string) func(os.FileInfo, string, string) (bool, error) {
	skip := vendor.CreateSkipFunc(root, includedPaths, excludedPaths)
	if len(includedPaths) == 0 {
		return skip
	}
	return func(info os.FileInfo, src, dest string) (bool, error) {
		skipped, err := skip(info, src, dest)
		if err != nil || !skipped || info.IsDir() {
			return skipped, err
		}
		trimmed := strings.TrimPrefix(strings.TrimPrefix(filepath.ToSlash(src), filepath.ToSlash(root)), "/")
		admitted, err := dirParityAdmits(trimmed, includedPaths, excludedPaths)
		if err != nil {
			return true, err
		}
		return !admitted, nil
	}
}

// dirParityAdmits reports whether a file the per-file matcher rejected should still be
// inventoried because a non-excluded ancestor directory matches an include pattern. Excludes win:
// the file may have been skipped by the exclude check, not the include check, and directory
// parity must never resurrect an excluded file.
func dirParityAdmits(trimmed string, includedPaths, excludedPaths []string) (bool, error) {
	if len(excludedPaths) > 0 {
		excluded, err := vendor.ShouldExcludeFile(excludedPaths, trimmed)
		if err != nil || excluded {
			return false, err
		}
	}
	for dir := path.Dir(trimmed); dir != currentDirToken && dir != "/"; dir = path.Dir(dir) {
		dirSkipped, err := vendor.ShouldIncludeFile(includedPaths, dir)
		if err != nil {
			return false, err
		}
		if !dirSkipped {
			return true, nil
		}
	}
	return false, nil
}

// walkInventory is the single WalkDir+SHA256 tree-inventory implementation, parameterized by a
// skip predicate matching pkg/vendor.CreateSkipFunc's existing signature. A nil skip inventories
// every regular file and symlink below root with no exclusions. Paths are always relative and
// slash-normalized so the lock is portable across operating systems.
func walkInventory(root string, skip func(os.FileInfo, string, string) (bool, error)) ([]File, error) {
	defer perf.Track(nil, "lockfile.walkInventory")()

	files := []File{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		return visitInventoryEntry(root, path, entry, skip, &files)
	})
	if err != nil {
		return nil, fmt.Errorf(errWrapPathFormat, ErrInventoryWalk, root, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// visitInventoryEntry is walkInventory's per-entry WalkDirFunc body, extracted so the skip
// predicate, directory pruning, and File-record construction each read as one linear step.
func visitInventoryEntry(root, path string, entry os.DirEntry, skip func(os.FileInfo, string, string) (bool, error), files *[]File) error {
	info, err := entry.Info()
	if err != nil {
		return err
	}
	shouldSkip, err := evaluateInventorySkip(skip, info, path)
	if err != nil {
		return err
	}
	if shouldSkip && entry.IsDir() {
		return filepath.SkipDir
	}
	if shouldSkip || entry.IsDir() {
		return nil
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	entryFile, err := fileEntryFor(rel, path, info)
	if err != nil {
		return err
	}
	*files = append(*files, entryFile)
	return nil
}

// evaluateInventorySkip runs the optional skip predicate for one walked entry. A nil skip never
// excludes anything, matching Inventory's "no exclusions at all" contract.
func evaluateInventorySkip(skip func(os.FileInfo, string, string) (bool, error), info os.FileInfo, path string) (bool, error) {
	if skip == nil {
		return false, nil
	}
	return skip(info, path, "")
}

// fileEntryFor builds a File record for one walked entry: rel is the root-relative path (in
// OS-native separator form, as returned by filepath.Rel), path is the entry's full filesystem
// path, and info is its os.FileInfo. Symlinks record the hash of their target text; regular
// files record the hash of their bytes.
func fileEntryFor(rel, path string, info os.FileInfo) (File, error) {
	file := File{Path: filepath.ToSlash(rel), Mode: uint32(info.Mode().Perm())}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return File{}, err
		}
		file.Type, file.SHA256 = "symlink", hashString(target)
		return file, nil
	}
	digest, err := hashFile(path)
	if err != nil {
		return File{}, err
	}
	file.Type, file.SHA256 = "file", digest
	return file, nil
}

// FilesDigest returns the deterministic SHA-256 identity for an installation
// manifest. It is used only when a source has no stronger immutable identity.
func FilesDigest(files []File) string {
	defer perf.Track(nil, "lockfile.FilesDigest")()

	copyFiles := append([]File(nil), files...)
	sort.Slice(copyFiles, func(i, j int) bool { return copyFiles[i].Path < copyFiles[j].Path })
	hash := sha256.New()
	for _, file := range copyFiles {
		_, _ = fmt.Fprintf(hash, "%s\x00%s\x00%o\x00%s\n", file.Path, file.Type, file.Mode, file.SHA256)
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}

// ArtifactID returns a stable key for the writer that owns a target. The
// declared source is deliberately not part of the key: a new declared ref for
// the same target replaces the old receipt and can safely prune its stale files.
//
// Target is relativized against config's project base before hashing (the same
// projectRelativeTarget normalization Replace/IsMaterialized already apply to the stored Target
// field) so the same logical artifact hashes to the same ID regardless of the checkout's absolute
// path. Without this, a vendor.lock.yaml committed to git -- its entire purpose -- would never
// match on a different developer's or CI runner's checkout, since every installer computes this ID
// from an absolute path (see ResolveComponentPath's own doc comment on why that path is absolute).
func ArtifactID(config *schema.AtmosConfiguration, kind, target string, writers ...string) (string, error) {
	defer perf.Track(config, "lockfile.ArtifactID")()

	relTarget, err := projectRelativeTarget(config, target)
	if err != nil {
		return "", err
	}
	identity := strings.Join(append([]string{kind, relTarget}, writers...), "\x00")
	hash := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(hash[:]), nil
}

// RecordOptions configures how Record inventories and identifies a materialized artifact.
type RecordOptions struct {
	// IncludedPaths/ExcludedPaths select VendorInventoryWithPatterns-style filtered inventory,
	// matching a vendor.yaml or component.yaml source's own copy-filter configuration. Passed
	// through even when both are empty (an unfiltered patterned source still uses this path,
	// matching this package's existing behavior).
	IncludedPaths []string
	ExcludedPaths []string
	// Mixin marks a mixin install: inventoried via plain VendorInventory (no pattern filtering,
	// since mixins install a set of individually-declared files rather than a filtered directory
	// copy), and its filename is appended to ArtifactID's writer list so a component and its
	// mixins never collide on the same lock key.
	Mixin         bool
	MixinFilename string
	// HTTPMetadata is best-effort HTTP cache metadata (ETag/Last-Modified) captured during the
	// fetch that staged tempDir, when it was an HTTP(S) source -- see downloader.FetchMetadata's
	// doc comment. Zero-value for git, OCI, and local sources, whose fetch has no HTTP response to
	// observe. Cache metadata only: never read by IsMaterialized or Verify, both of which continue
	// to rely solely on Digest and the per-file SHA256 values for integrity/drift decisions.
	HTTPMetadata downloader.FetchMetadata
	// VersionConstraint/ResolvedVersion record a range-declared `version:`'s resolution -- see
	// pkg/vendoring/install/version_resolve.go. Both empty for an exact-pinned version: (the common
	// case), matching Source.VersionConstraint/ResolvedVersion's own omitempty fields.
	VersionConstraint string
	ResolvedVersion   string
}

// RecordTarget identifies the writer and destination Record is recording a receipt for. A struct
// rather than five positional string parameters: Options Pattern (CLAUDE.md) applies once a
// function has more than four parameters, counting ctx/atmosConfig/target/opts.
type RecordTarget struct {
	// Kind is the installer's PkgType.String() (e.g. "remote", "oci", "local").
	Kind string
	// Name is the vendor.yaml/component.yaml source's declared name.
	Name string
	// TempDir is the staged fetch content Record inventories.
	TempDir string
	// Path is the materialized destination (a vendor.yaml target or a component's path).
	Path string
	// DeclaredSource is the pre-fetch declared URI (oci:// restored, credentials still present --
	// Record redacts it via lockfile.RedactSource before it reaches the committed lock).
	DeclaredSource string
}

// Record inventories target.TempDir (honoring opts), resolves target.DeclaredSource's immutable
// identity via downloader.ResolveArtifact (falling back to a files digest when the resolver has
// none), and replaces the lock artifact identified by (target.Kind, target.Path, target.Name[,
// opts.MixinFilename]). This is the single writer of vendor.lock.yaml artifacts — every install
// path (vendor.yaml sources, component.yaml sources, and mixins) calls this instead of hand
// rolling the inventory->resolve->Replace sequence itself.
func Record(ctx context.Context, atmosConfig *schema.AtmosConfiguration, target RecordTarget, opts RecordOptions) error {
	defer perf.Track(atmosConfig, "lockfile.Record")()

	prepared, err := PrepareRecord(ctx, atmosConfig, target, opts)
	if err != nil {
		return err
	}
	return ReplaceContext(ctx, atmosConfig, prepared.id, prepared.artifact)
}

// PrepareRecord inventories staged files and resolves provenance without holding mutation locks.
func PrepareRecord(ctx context.Context, atmosConfig *schema.AtmosConfiguration, target RecordTarget, opts RecordOptions) (*PreparedRecord, error) {
	defer perf.Track(atmosConfig, "lockfile.PrepareRecord")()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var (
		files []File
		err   error
	)
	if opts.Mixin {
		files, err = VendorInventory(target.TempDir)
	} else {
		files, err = VendorInventoryWithPatterns(target.TempDir, opts.IncludedPaths, opts.ExcludedPaths)
	}
	if err != nil {
		return nil, err
	}

	resolved, err := downloader.ResolveArtifact(ctx, atmosConfig, target.DeclaredSource, target.TempDir)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identity := resolved.Identity
	if identity == "" {
		identity = FilesDigest(files)
	}

	source := recordSource(target.DeclaredSource, resolved.Resolved, identity, opts)

	artifact := Artifact{
		Name:          target.Name,
		Kind:          target.Kind,
		Target:        target.Path,
		Source:        source,
		Files:         files,
		IncludedPaths: opts.IncludedPaths,
		ExcludedPaths: opts.ExcludedPaths,
	}

	writers := []string{target.Name}
	if opts.Mixin {
		writers = append(writers, opts.MixinFilename)
	}
	id, err := ArtifactID(atmosConfig, target.Kind, target.Path, writers...)
	if err != nil {
		return nil, err
	}
	return &PreparedRecord{id: id, artifact: artifact}, nil
}

// recordSource builds Record's Source value, applying opts' optional cache-metadata and
// version-resolution fields only when the caller supplied them, matching their omitempty tags.
func recordSource(declaredSource, resolvedSource, identity string, opts RecordOptions) Source {
	source := Source{Declared: declaredSource, Resolved: resolvedSource, Digest: identity}
	if opts.HTTPMetadata.ETag != "" {
		source.ETag = opts.HTTPMetadata.ETag
	}
	if opts.HTTPMetadata.LastModified != "" {
		source.LastModified = opts.HTTPMetadata.LastModified
	}
	if opts.VersionConstraint != "" {
		source.VersionConstraint = opts.VersionConstraint
	}
	if opts.ResolvedVersion != "" {
		source.ResolvedVersion = opts.ResolvedVersion
	}
	return source
}

// MaterializationParams identifies the artifact IsMaterialized checks and the source's
// currently-declared identity and copy-filter patterns to compare against the lock receipt. A
// struct rather than positional parameters: with IncludedPaths/ExcludedPaths added to ID/Declared/
// Target, this crosses the Options Pattern threshold (CLAUDE.md) of more than four parameters.
type MaterializationParams struct {
	// ID is the lock artifact key -- see ArtifactID.
	ID string
	// Declared is the source's currently-declared URI (pre-redaction and, for a local path,
	// pre-relativization; IsMaterialized normalizes it itself before comparing against the
	// receipt's already-normalized Source.Declared).
	Declared string
	// Target is the source's currently-declared destination path.
	Target string
	// IncludedPaths/ExcludedPaths are the source's currently-declared copy-filter patterns.
	IncludedPaths []string
	ExcludedPaths []string
}

// MaterializationCheck is IsMaterialized's structured result: whether a package's on-disk state
// still matches its vendor.lock.yaml receipt, and -- when it doesn't -- why.
type MaterializationCheck struct {
	Materialized bool
	// Uninstalled means the receipt still matches the declaration, but every owned file is absent.
	// This is expected after cleanup or on a checkout that only contains the lockfile.
	Uninstalled bool
	// Reason is empty when Materialized is true. Otherwise one of: "no lock entry", "target path
	// changed", "declared source changed", "included/excluded paths changed", or a per-file reason
	// naming the file (e.g. `file "foo.tf" missing`, `file "foo.tf" checksum mismatch`).
	Reason string
}

// notMaterialized is a small constructor keeping every early-return in IsMaterialized to one line.
func notMaterialized(reason string) (MaterializationCheck, error) {
	return MaterializationCheck{Reason: reason}, nil
}

// IsMaterialized reports whether a declared source (identity and copy-filter patterns alike) has a
// complete, unchanged installation receipt at target. It never treats cache metadata as evidence of
// integrity.
func IsMaterialized(config *schema.AtmosConfiguration, params MaterializationParams) (MaterializationCheck, error) {
	defer perf.Track(config, "lockfile.IsMaterialized")()

	lock, err := Load(config)
	if err != nil {
		return MaterializationCheck{}, err
	}
	lockTarget, err := projectRelativeTarget(config, params.Target)
	if err != nil {
		return MaterializationCheck{}, err
	}
	artifact, found := lock.Artifacts[params.ID]
	if !found {
		return notMaterialized("no lock entry")
	}
	if artifact.Target != lockTarget {
		return notMaterialized("target path changed")
	}
	if artifact.Source.Declared != downloader.RedactSource(projectRelativeSource(config, params.Declared)) {
		return notMaterialized("declared source changed")
	}
	if artifact.Source.QueryDigest != sourceQueryDigest(params.Declared) {
		return notMaterialized("declared source query changed")
	}
	if !slices.Equal(artifact.IncludedPaths, params.IncludedPaths) || !slices.Equal(artifact.ExcludedPaths, params.ExcludedPaths) {
		return notMaterialized("included/excluded paths changed")
	}
	return filesMaterialized(config, artifact)
}

// filesMaterialized checks IsMaterialized's remaining condition -- every lock-owned file for
// artifact still exists on disk with a matching checksum -- once the receipt's identity and
// copy-filter patterns have already been confirmed unchanged.
func filesMaterialized(config *schema.AtmosConfiguration, artifact Artifact) (MaterializationCheck, error) {
	missing := 0
	firstMissing := ""
	for _, file := range artifact.Files {
		path, pathErr := lockedPath(config, artifact.Target, file.Path)
		if pathErr != nil {
			return MaterializationCheck{}, pathErr
		}
		info, statErr := os.Lstat(path)
		if os.IsNotExist(statErr) {
			missing++
			if firstMissing == "" {
				firstMissing = fmt.Sprintf("file %q missing", file.Path)
			}
			continue
		}
		if statErr != nil {
			return notMaterialized(fmt.Sprintf("file %q missing", file.Path))
		}
		if !matches(file, path, info) {
			return notMaterialized(fmt.Sprintf("file %q checksum mismatch", file.Path))
		}
	}
	if missing > 0 {
		return MaterializationCheck{Uninstalled: missing == len(artifact.Files), Reason: firstMissing}, nil
	}
	return MaterializationCheck{Materialized: true}, nil
}

// Replace atomically updates one artifact receipt after its files have been
// materialized. It safely prunes stale, unchanged files from the previous
// receipt while retaining files claimed by another artifact.
func Replace(config *schema.AtmosConfiguration, id string, artifact Artifact) error {
	defer perf.Track(config, "lockfile.Replace")()

	return ReplaceContext(context.Background(), config, id, artifact)
}

// ReplaceContext replaces a receipt while honoring cancellation during lock acquisition.
func ReplaceContext(ctx context.Context, config *schema.AtmosConfiguration, id string, artifact Artifact) error {
	defer perf.Track(config, "lockfile.ReplaceContext")()
	return WithMutation(ctx, config, func() error { return replaceUnlocked(config, id, artifact) })
}

func replaceUnlocked(config *schema.AtmosConfiguration, id string, artifact Artifact) error {
	target, err := projectRelativeTarget(config, artifact.Target)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrNormalizeArtifactTarget, err)
	}
	artifact.Target = target
	lock, err := Load(config)
	if err != nil {
		return err
	}
	previous, hadPrevious := lock.Artifacts[id]
	if hadPrevious {
		artifact.Order = previous.Order
	} else {
		artifact.Order = nextOrder(lock)
	}
	newPaths, err := newArtifactPaths(config, artifact)
	if err != nil {
		return err
	}
	if hadPrevious {
		if err := pruneStaleArtifactFiles(config, lock, id, previous, newPaths); err != nil {
			return err
		}
	}
	lock.Artifacts[id] = artifact
	return Save(config, lock)
}

// newArtifactPaths resolves the on-disk path for each of artifact's lock-owned files, so
// pruneStaleArtifactFiles can tell a previous receipt's still-current files from files a new
// declared source dropped.
func newArtifactPaths(config *schema.AtmosConfiguration, artifact Artifact) (map[string]struct{}, error) {
	newPaths := map[string]struct{}{}
	for _, file := range artifact.Files {
		path, pathErr := lockedPath(config, artifact.Target, file.Path)
		if pathErr != nil {
			return nil, pathErr
		}
		newPaths[path] = struct{}{}
	}
	return newPaths, nil
}

// pruneStaleArtifactFiles removes previous's lock-owned files that the new artifact receipt no
// longer claims, unless another artifact now owns the same path (ownedByAnother) or the file was
// modified out-of-band since it was last recorded (in which case Replace refuses to touch it).
func pruneStaleArtifactFiles(config *schema.AtmosConfiguration, lock *LockFile, id string, previous Artifact, newPaths map[string]struct{}) error {
	otherOwned := pathsOwnedByOthers(config, lock, id)
	for _, file := range previous.Files {
		path, pathErr := lockedPath(config, previous.Target, file.Path)
		if pathErr != nil {
			return pathErr
		}
		if _, retained := newPaths[path]; retained {
			continue
		}
		if _, owned := otherOwned[path]; owned {
			continue
		}
		info, statErr := os.Lstat(path)
		if os.IsNotExist(statErr) {
			continue
		}
		if statErr != nil {
			return fmt.Errorf(errWrapPathFormat, ErrInspectLockOwnedFile, path, statErr)
		}
		if !matches(file, path, info) {
			return fmt.Errorf(errWrapQuotedFormat, ErrStaleLockOwnedFileModified, path)
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf(errWrapPathFormat, ErrRemoveLockOwnedFile, path, err)
		}
		previousRoot, rootErr := lockTargetRoot(config, previous.Target)
		if rootErr != nil {
			return rootErr
		}
		removeEmptyParents(filepath.Dir(path), previousRoot)
	}
	return nil
}

// Verify compares lock-owned files with the current target tree and rejects
// lock targets that escape the configured project root.
func Verify(config *schema.AtmosConfiguration, lock *LockFile) ([]Drift, error) {
	defer perf.Track(config, "lockfile.Verify")()

	if lock == nil {
		return nil, nil
	}
	var drifts []Drift
	for id, artifact := range lock.Artifacts {
		for _, file := range artifact.Files {
			drift, err := verifyArtifactFile(config, id, artifact.Target, file)
			if err != nil {
				return nil, err
			}
			if drift != nil {
				drifts = append(drifts, *drift)
			}
		}
	}
	return drifts, nil
}

// verifyArtifactFile checks one lock-owned file against the current target tree, returning a
// non-nil Drift when the file is missing, unreadable, or its checksum no longer matches the
// receipt, or nil when it still matches.
func verifyArtifactFile(config *schema.AtmosConfiguration, artifactID, target string, file File) (*Drift, error) {
	path, pathErr := lockedPath(config, target, file.Path)
	if pathErr != nil {
		return nil, pathErr
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return &Drift{Artifact: artifactID, Path: path, Reason: "missing"}, nil
	}
	if err != nil {
		return &Drift{Artifact: artifactID, Path: path, Reason: err.Error()}, nil //nolint:nilerr // A stat failure is a Drift result, not a function error.
	}
	var digest string
	if file.Type == "symlink" && info.Mode()&os.ModeSymlink != 0 {
		linkTarget, readErr := os.Readlink(path)
		if readErr == nil {
			digest = hashString(linkTarget)
		}
	} else if info.Mode().IsRegular() {
		digest, _ = hashFile(path)
	}
	if digest == "" || digest != file.SHA256 {
		return &Drift{Artifact: artifactID, Path: path, Reason: "checksum mismatch"}, nil
	}
	return nil, nil
}

// Clean removes files owned by selected lock artifacts. A blank component
// selects every artifact. Modified files are preserved unless force is true.
// Lock entries are preserved so cleanup retains recorded versions and provenance.
func Clean(config *schema.AtmosConfiguration, component string, force, dryRun bool) (*CleanReport, error) {
	defer perf.Track(config, "lockfile.Clean")()

	var components []string
	if component != "" {
		components = []string{component}
	}
	return CleanSelected(config, components, force, dryRun)
}

// CleanSelected removes files owned by selected lock artifacts. An empty/nil components selects
// every artifact (same as Clean's blank-component behavior); otherwise only artifacts whose Name is
// in components are selected. Modified files are preserved unless force is true. Lock entries
// remain unchanged, including after every selected file has been removed.
func CleanSelected(config *schema.AtmosConfiguration, components []string, force, dryRun bool) (*CleanReport, error) {
	defer perf.Track(config, "lockfile.CleanSelected")()

	return CleanSelectedContext(context.Background(), config, components, CleanOptions{Force: force, DryRun: dryRun})
}

// CleanSelectedContext coordinates cleanup with materialization and honors cancellation while waiting.
func CleanSelectedContext(ctx context.Context, config *schema.AtmosConfiguration, components []string, opts CleanOptions) (*CleanReport, error) {
	defer perf.Track(config, "lockfile.CleanSelectedContext")()
	var report *CleanReport
	err := WithMutation(ctx, config, func() error {
		var err error
		report, err = cleanSelectedUnlocked(config, components, opts)
		return err
	})
	return report, err
}

func cleanSelectedUnlocked(config *schema.AtmosConfiguration, components []string, opts CleanOptions) (*CleanReport, error) {
	lock, err := Load(config)
	if err != nil {
		return nil, err
	}
	report := &CleanReport{}
	if err := RequireSelectedArtifacts(lock, components); err != nil {
		return nil, err
	}
	selected, remainingOwners, err := selectCleanArtifacts(config, lock, components)
	if err != nil {
		return nil, err
	}
	if err := validateCleanArtifacts(config, selected, remainingOwners, opts.Force, report); err != nil {
		return nil, err
	}
	if len(report.Conflicts) > 0 {
		return report, nil
	}
	if err := removeCleanArtifacts(config, selected, remainingOwners, opts.DryRun, report); err != nil {
		return nil, err
	}
	if opts.PruneLock {
		if err := pruneSelectedLockEntries(config, lock, selected, opts.DryRun, report); err != nil {
			return nil, err
		}
	}
	return report, nil
}

// pruneSelectedLockEntries removes the selected artifacts' entries from the lock (restoring the
// permanent-removal path for sources deleted from vendor.yaml; see #3196). It only touches the
// artifacts already selected by the same component filter as the file cleanup, so it never prunes
// entries the caller did not target (e.g. component.yaml artifacts sharing the lock). In a dry run
// it records the would-be-forgotten names without writing the lock.
func pruneSelectedLockEntries(config *schema.AtmosConfiguration, lock *LockFile, selected map[string]Artifact, dryRun bool, report *CleanReport) error {
	if len(selected) == 0 {
		return nil
	}
	forgotten := map[string]struct{}{}
	for id, artifact := range selected {
		forgotten[artifact.Name] = struct{}{}
		if !dryRun {
			delete(lock.Artifacts, id)
		}
	}
	for name := range forgotten {
		report.Forgotten = append(report.Forgotten, name)
	}
	sort.Strings(report.Forgotten)
	if dryRun {
		return nil
	}
	return Save(config, lock)
}

// selectCleanArtifacts partitions lock's artifacts into the selected set (matching components,
// or every artifact when components is empty) and remainingOwners (the file paths still owned by
// artifacts NOT selected, so removeCleanArtifacts never deletes a file another surviving artifact
// still owns).
func selectCleanArtifacts(config *schema.AtmosConfiguration, lock *LockFile, components []string) (map[string]Artifact, map[string]struct{}, error) {
	wanted := make(map[string]bool, len(components))
	for _, component := range components {
		wanted[component] = true
	}

	selected := map[string]Artifact{}
	remainingOwners := map[string]struct{}{}
	for id, artifact := range lock.Artifacts {
		if len(wanted) == 0 || wanted[artifact.Name] {
			selected[id] = artifact
			continue
		}
		if err := collectArtifactOwners(config, artifact, remainingOwners); err != nil {
			return nil, nil, err
		}
	}
	return selected, remainingOwners, nil
}

func collectArtifactOwners(config *schema.AtmosConfiguration, artifact Artifact, owners map[string]struct{}) error {
	for _, file := range artifact.Files {
		path, err := lockedPath(config, artifact.Target, file.Path)
		if err != nil {
			return err
		}
		owners[path] = struct{}{}
	}
	return nil
}

// validateCleanArtifacts validates every selected path before changing either
// the filesystem or the lock. This keeps a conflict from producing a partial receipt.
func validateCleanArtifacts(config *schema.AtmosConfiguration, selected map[string]Artifact, remainingOwners map[string]struct{}, force bool, report *CleanReport) error {
	for id, artifact := range selected {
		for _, file := range artifact.Files {
			path, err := lockedPath(config, artifact.Target, file.Path)
			if err != nil {
				return err
			}
			if _, shared := remainingOwners[path]; shared {
				continue
			}
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return fmt.Errorf(errWrapPathFormat, ErrInspectLockOwnedFile, path, err)
			}
			if !force && !matches(file, path, info) {
				report.Conflicts = append(report.Conflicts, Drift{Artifact: id, Path: path, Reason: "checksum mismatch"})
			}
		}
	}
	return nil
}

func removeCleanArtifacts(config *schema.AtmosConfiguration, selected map[string]Artifact, remainingOwners map[string]struct{}, dryRun bool, report *CleanReport) error {
	for _, artifact := range selected {
		for _, file := range artifact.Files {
			path, err := lockedPath(config, artifact.Target, file.Path)
			if err != nil {
				return err
			}
			if _, shared := remainingOwners[path]; shared {
				continue
			}
			if err := removeCleanFile(config, artifact.Target, path, dryRun); err != nil {
				return err
			}
			report.Removed = append(report.Removed, path)
		}
	}
	return nil
}

func removeCleanFile(config *schema.AtmosConfiguration, target, path string, dryRun bool) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf(errWrapPathFormat, ErrInspectLockOwnedFile, path, err)
	}
	if dryRun {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf(errWrapPathFormat, ErrRemoveLockOwnedFile, path, err)
	}
	root, err := lockTargetRoot(config, target)
	if err != nil {
		return err
	}
	removeEmptyParents(filepath.Dir(path), root)
	return nil
}

func lockedPath(config *schema.AtmosConfiguration, target, relative string) (string, error) {
	root, err := lockTargetRoot(config, target)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(filepath.FromSlash(relative))
	if cleaned == currentDirToken || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || cleaned == ".." {
		return "", fmt.Errorf(errWrapQuotedFormat, ErrInvalidLockOwnedFilePath, relative)
	}
	return filepath.Join(root, cleaned), nil
}

// projectRelativeSource relativizes a local filesystem source against the project base so a
// committed vendor.lock.yaml never embeds one checkout's absolute path. An absolute path would make
// every other checkout -- another developer's clone, a CI runner -- report the artifact as
// "declared source changed" and re-fetch it, or refuse outright under strict lock enforcement.
//
// It is the source-side sibling of projectRelativeTarget with one deliberate difference: a source
// may live outside the project (e.g. "../../shared/mock"), so ".." is permitted here. A source is
// read-only input, whereas a target is a write destination that must never escape the project.
//
// Only a plain absolute filesystem path is rewritten. URL-form sources (any scheme, go-getter
// "forcing::" prefixes, oci://) and already-relative paths are returned verbatim, so this is a
// no-op for every remote source. A path that cannot be expressed relative to the base (e.g. a
// different Windows volume) keeps its absolute form rather than failing the whole lock operation.
func projectRelativeSource(config *schema.AtmosConfiguration, source string) string {
	if source == "" || strings.Contains(source, "://") || strings.Contains(source, "::") {
		return source
	}
	cleaned := filepath.Clean(filepath.FromSlash(source))
	if !filepath.IsAbs(cleaned) {
		return source
	}
	base, err := projectBase(config)
	if err != nil {
		return source
	}
	rel, err := filepath.Rel(base, cleaned)
	if err != nil {
		return filepath.ToSlash(cleaned)
	}
	return filepath.ToSlash(rel)
}

// projectRelativeTarget canonicalizes a runtime target before it is persisted.
// Absolute targets are accepted only when they resolve beneath the project root.
func projectRelativeTarget(config *schema.AtmosConfiguration, target string) (string, error) {
	base, err := projectBase(config)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(filepath.FromSlash(target))
	if filepath.IsAbs(cleaned) {
		cleaned, err = filepath.Rel(base, cleaned)
		if err != nil {
			return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrMakeTargetRelative, err)
		}
	}
	if cleaned == currentDirToken || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || cleaned == ".." {
		return "", fmt.Errorf(errWrapQuotedFormat, ErrInvalidVendorLockTarget, target)
	}
	return filepath.ToSlash(cleaned), nil
}

// lockTargetRoot resolves a persisted target beneath the project root. Persisted
// targets must be relative so a crafted lock cannot redirect filesystem actions.
func lockTargetRoot(config *schema.AtmosConfiguration, target string) (string, error) {
	if filepath.IsAbs(filepath.FromSlash(target)) {
		return "", fmt.Errorf(errWrapQuotedFormat, ErrAbsoluteVendorLockTarget, target)
	}
	relative, err := projectRelativeTarget(config, target)
	if err != nil {
		return "", err
	}
	base, err := projectBase(config)
	if err != nil {
		return "", err
	}
	root := filepath.Join(base, filepath.FromSlash(relative))
	if relative, err := filepath.Rel(base, root); err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf(errWrapQuotedFormat, ErrVendorLockTargetEscapesRoot, target)
	}
	return root, nil
}

// configuredProjectBase follows config loading's resolved root before considering
// manually constructed configurations. CliConfigPath is legacy metadata and may
// contain multiple semicolon-separated directories, so prefer the selected source.
func configuredProjectBase(config *schema.AtmosConfiguration) string {
	if config == nil {
		return ""
	}
	if config.BasePathAbsolute != "" {
		return config.BasePathAbsolute
	}
	if config.BasePath != "" {
		return config.BasePath
	}
	if config.BasePathConfigDir != "" {
		return config.BasePathConfigDir
	}
	return config.CliConfigPath
}

func projectBase(config *schema.AtmosConfiguration) (string, error) {
	base := configuredProjectBase(config)
	if base == "" {
		var err error
		base, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrGetProjectRoot, err)
		}
	}
	abs, err := filepath.Abs(base)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrResolveProjectRoot, err)
	}
	return filepath.Clean(abs), nil
}

func matches(file File, path string, info os.FileInfo) bool {
	if file.Type == "symlink" {
		if info.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, err := os.Readlink(path)
		return err == nil && hashString(target) == file.SHA256
	}
	if !info.Mode().IsRegular() {
		return false
	}
	digest, err := hashFile(path)
	return err == nil && digest == file.SHA256
}

func removeEmptyParents(path, root string) {
	root = filepath.Clean(root)
	for path != root && path != currentDirToken {
		if err := os.Remove(path); err != nil {
			return
		}
		path = filepath.Dir(path)
	}
}

func nextOrder(lock *LockFile) int {
	order := 0
	for _, artifact := range lock.Artifacts {
		if artifact.Order > order {
			order = artifact.Order
		}
	}
	return order + 1
}

// pathsOwnedByOthers precomputes every on-disk path owned by artifacts other than excludedID,
// so pruning checks set membership instead of rescanning the whole lock for each candidate file
// (previously an O(previousFiles × artifacts × files) scan on every Replace). Unresolvable
// paths are skipped, matching the previous per-path leniency.
func pathsOwnedByOthers(config *schema.AtmosConfiguration, lock *LockFile, excludedID string) map[string]struct{} {
	owned := map[string]struct{}{}
	for id, artifact := range lock.Artifacts {
		if id == excludedID {
			continue
		}
		for _, file := range artifact.Files {
			if artifactPath, err := lockedPath(config, artifact.Target, file.Path); err == nil {
				owned[artifactPath] = struct{}{}
			}
		}
	}
	return owned
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path) // #nosec G304 -- inventory paths are rooted at a caller-selected vendor target.
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func hashString(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}
