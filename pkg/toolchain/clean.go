package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/tui/templates/term"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
)

// deletedFilesFromCacheFormat is the shared success message format for reporting how many
// files were deleted from a cache directory (main cache or temp cache).
const deletedFilesFromCacheFormat = "Deleted **%d** files from %s cache"

// isTTYForStdoutFunc is a function variable for detecting whether stdout supports an
// interactive TTY. This allows tests to force the non-interactive branch of confirmClean
// deterministically, without depending on the ambient test-runner environment (which may or
// may not have a real TTY attached) and without exercising the huh prompt library, which
// requires a real /dev/tty.
var isTTYForStdoutFunc = term.IsTTYSupportForStdout

// askCleanConfirmationFunc is a function variable for running the interactive Yes/No
// confirmation prompt. Like isTTYForStdoutFunc above, this is a seam so tests can drive
// the post-TTY-check dispatch logic in confirmClean (confirmed, declined, or prompt error)
// deterministically, without needing a live /dev/tty to exercise huh's real Bubble Tea prompt
// loop.
var askCleanConfirmationFunc = askCleanConfirmation

// askCleanConfirmation runs the real interactive Yes/No confirmation prompt and returns
// whether the user confirmed. A huh.ErrUserAborted (Ctrl+C) is treated as "declined", not an
// error; any other prompt failure is wrapped in ErrToolchainCleanConfirmation.
func askCleanConfirmation() (bool, error) {
	var confirmed bool
	confirmPrompt := uiutils.NewAtmosConfirm().
		Title("Are you sure you want to continue?").
		Affirmative("Yes, delete").
		Negative("No, cancel").
		Value(&confirmed).
		WithTheme(uiutils.NewAtmosHuhTheme())

	if err := confirmPrompt.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return false, nil
		}
		return false, fmt.Errorf("%w: %w", errUtils.ErrToolchainCleanConfirmation, err)
	}

	return confirmed, nil
}

// CleanOptions configures optional behavior for RunClean.
type CleanOptions struct {
	// DryRun previews what would be deleted without deleting anything.
	DryRun bool
	// CacheOnly limits cleaning to the cache/temp-cache directories, leaving installed tools alone.
	CacheOnly bool
	// MiseCacheDir identifies the cache of downloaded mise registry archives.
	MiseCacheDir string
	// Force skips the interactive confirmation prompt.
	Force bool
}

// RunClean cleans the toolchain's installed-tools and cache directories according to opts.
//
// Unless opts.DryRun or opts.Force is set, it prompts for confirmation before deleting
// anything, showing the directories that will be removed. In a non-interactive session
// (no TTY), it refuses to delete without --force rather than silently proceeding.
func RunClean(toolsDir, cacheDir, tempCacheDir string, opts CleanOptions) error {
	defer perf.Track(nil, "toolchain.RunClean")()

	targets, err := cleanTargets(toolsDir, cacheDir, tempCacheDir, opts)
	if err != nil {
		return err
	}
	if opts.DryRun {
		for _, target := range targets {
			if err := previewDir(strings.ToLower(target.label), target.path); err != nil {
				return err
			}
		}
		return nil
	}
	if !opts.Force {
		confirmed, err := confirmClean(targets)
		if err != nil {
			return err
		}
		if !confirmed {
			ui.Warning("Clean aborted.")
			return nil
		}
	}
	if opts.CacheOnly {
		if err := preserveInstalledBindings(toolsDir); err != nil {
			return err
		}
	}
	return removeCleanTargets(targets)
}

func preserveInstalledBindings(toolsDir string) error {
	cfg := GetAtmosConfig()
	if cfg == nil {
		return nil
	}
	manifest, err := LoadToolVersions(GetToolVersionsFilePathForConfig(cfg))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return NewInstallerForConfig(cfg, WithBinDir(filepath.Join(toolsDir, "bin"))).PreserveInstalledIdentities(manifest.Tools)
}

// CleanToolsAndCaches removes installed tools and downloads without confirmation.
func CleanToolsAndCaches(toolsDir, cacheDir, tempCacheDir string) error {
	defer perf.Track(nil, "toolchain.CleanToolsAndCaches")()

	return RunClean(toolsDir, cacheDir, tempCacheDir, CleanOptions{Force: true})
}

type cleanTarget struct {
	label string
	path  string
	file  bool
}

const (
	installedToolsLabel = "Installed tools"
	miseCacheLabel      = "Mise registry cache"
)

func removeCleanTargets(targets []cleanTarget) error {
	counts := make([]int, len(targets))
	for i, target := range targets {
		count, err := target.remove()
		if err != nil {
			return err
		}
		counts[i] = count
	}
	for i, target := range targets {
		if target.label == installedToolsLabel {
			ui.Successf("Deleted **%d** files/directories from %s", counts[i], target.path)
		} else {
			reportCacheDeletion(counts[i], target.path)
		}
	}
	return nil
}

func (target cleanTarget) remove() (int, error) {
	if !target.file {
		return cleanDir(target.path, target.label == installedToolsLabel)
	}
	// File targets in shared trees must never trigger recursive deletion.
	if err := os.Remove(target.path); err != nil {
		if !os.IsNotExist(err) {
			ui.Warning(fmt.Sprintf("failed to delete %s: %v", target.path, err))
		}
		return 0, nil
	}
	return 1, nil
}

func cleanTargets(tools, cache, temp string, opts CleanOptions) ([]cleanTarget, error) {
	caches := []cleanTarget{{label: "Cache", path: cache}, {label: "Temp cache", path: temp}}
	if opts.MiseCacheDir != "" {
		caches = append(caches, cleanTarget{label: miseCacheLabel, path: opts.MiseCacheDir})
	}
	if !opts.CacheOnly {
		return append([]cleanTarget{{label: installedToolsLabel, path: tools}}, caches...), nil
	}

	protected := []string{filepath.Join(tools, "bin"), filepath.Join(tools, "installed-bindings"), filepath.Join(tools, "profiles"), filepath.Join(tools, "toolchain.lock.yaml"), filepath.Join(tools, "toolchain.lock.yaml.lock")}
	if cfg := GetAtmosConfig(); cfg != nil {
		if cfg.Toolchain.LockFile != "" {
			lock := configuredProjectPath(cfg, cfg.Toolchain.LockFile)
			protected = append(protected, lock, lock+".lock")
		}
		protected = append(protected, GetToolVersionsFilePathForConfig(cfg))
	}
	install, err := resolveCleanPath(tools)
	if err != nil {
		return nil, err
	}
	var reserved []cleanPath
	for _, path := range protected {
		p, err := resolveCleanPath(path)
		if err != nil {
			return nil, err
		}
		reserved = append(reserved, p)
	}
	var targets []cleanTarget
	for _, cache := range caches {
		files, err := cache.cacheOnlyTargets(install, reserved)
		if err != nil {
			return nil, fmt.Errorf("%w: failed to inspect %s: %w", ErrFileOperation, cache.path, err)
		}
		targets = append(targets, files...)
	}
	return targets, nil
}

// Compare both paths as configured and their symlink destinations. For a
// missing path resolve the existing prefix so first-time installs are safe too.
type cleanPath struct {
	absolute string
	resolved string
}

func resolveCleanPath(path string) (cleanPath, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return cleanPath{}, err
	}
	resolved, err := canonicalToolVersionsPath(absolute)
	if err != nil {
		return cleanPath{}, fmt.Errorf("%w: resolving %s: %w", ErrFileOperation, path, err)
	}
	return cleanPath{absolute, resolved}, nil
}

func (parent cleanPath) contains(child cleanPath) bool {
	contains := func(a, b string) bool {
		// Fold conservatively, including on case-insensitive mounts.
		rel, err := filepath.Rel(strings.ToLower(a), strings.ToLower(b))
		return err == nil && filepath.IsLocal(rel)
	}
	return contains(parent.absolute, child.absolute) || contains(parent.resolved, child.resolved)
}

func (target cleanTarget) cacheOnlyTargets(install cleanPath, protected []cleanPath) ([]cleanTarget, error) {
	if isDangerousPath(target.path) {
		return nil, fmt.Errorf("%w: refusing to clean dangerous cache path: %s", ErrFileOperation, target.path)
	}
	root, err := resolveCleanPath(target.path)
	if err != nil {
		return nil, err
	}
	if isDangerousPath(root.resolved) {
		return nil, fmt.Errorf("%w: refusing to clean dangerous cache path: %s", ErrFileOperation, root.resolved)
	}
	if slices.ContainsFunc(protected, func(p cleanPath) bool { return p.contains(root) }) {
		return nil, nil
	}
	if root.contains(install) && !install.contains(root) {
		// An install nested in the cache owns its entire subtree.
		protected = append(slices.Clone(protected), install)
	}
	if !install.contains(root) && !slices.ContainsFunc(protected, root.contains) {
		return []cleanTarget{target}, nil
	}
	return target.sharedCacheFiles(root, protected)
}

var (
	cacheHashDir     = regexp.MustCompile(`^[a-f0-9]{64}$`)
	miseCacheArchive = regexp.MustCompile(`^[a-f0-9]{64}\.tar\.gz$`)
	aquaIdentityFile = regexp.MustCompile(`^[a-f0-9]{64}\.json$`)
)

const aquaCacheIndex = "aqua-registry-index.json"

// A shared root may contain arbitrary user files. Visit only cache namespaces
// and remove individual recognized files, never a shared directory or symlink.
func (target cleanTarget) sharedCacheFiles(root cleanPath, protected []cleanPath) ([]cleanTarget, error) {
	var files []cleanTarget
	err := fs.WalkDir(os.DirFS(target.path), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil || rel == "." {
			return err
		}
		// WalkDir does not follow symlink entries inside the cache.
		path := cleanPath{filepath.Join(root.absolute, rel), filepath.Join(root.resolved, rel)}
		reserved := slices.ContainsFunc(protected, func(p cleanPath) bool { return p.contains(path) })
		if entry.IsDir() {
			if reserved || !target.cacheNamespace(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if !reserved && entry.Type().IsRegular() && target.cacheFile(rel) {
			files = append(files, cleanTarget{label: target.label, path: filepath.Join(target.path, rel), file: true})
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	return files, err
}

func (target cleanTarget) cacheNamespace(rel string) bool {
	return target.label != miseCacheLabel && (rel == "registry" || rel == "aqua-identities" || cacheHashDir.MatchString(rel))
}

func (target cleanTarget) cacheFile(rel string) bool {
	if target.label == miseCacheLabel {
		return miseCacheArchive.MatchString(rel)
	}
	dir, name, nested := strings.Cut(rel, "/")
	if !nested {
		return rel == aquaCacheIndex || cachedDownloadFile(target.path, rel)
	}
	switch dir {
	case "registry":
		return (strings.HasPrefix(name, "https___") || strings.HasPrefix(name, "http___")) && strings.HasSuffix(name, "_registry.yaml.yaml")
	case "aqua-identities":
		return aquaIdentityFile.MatchString(name)
	default:
		return cacheHashDir.MatchString(dir) && name == aquaCacheIndex
	}
}

// Downloads share arbitrary basenames with user files. The installer records
// their source in a .url sidecar. Older unmarked downloads cannot be identified.
func cachedDownloadFile(root, name string) bool {
	asset := strings.TrimSuffix(name, ".url")
	assetPath := filepath.Join(root, asset)
	info, err := os.Lstat(assetPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	sidecar := assetPath + ".url"
	info, err = os.Lstat(sidecar)
	const maxURLSize = 8192
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxURLSize {
		return false
	}
	data, err := os.ReadFile(sidecar)
	if err != nil {
		return false
	}
	return matchesDownloadSource(strings.TrimSpace(string(data)), asset)
}

func matchesDownloadSource(source, asset string) bool {
	u, err := url.Parse(source)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && strings.HasSuffix(source, "/"+asset)
}

// reportCacheDeletion prints a success message for a cache directory's deletion count,
// if anything was actually deleted.
func reportCacheDeletion(count int, dir string) {
	if count > 0 {
		ui.Successf(deletedFilesFromCacheFormat, count, dir)
	}
}

// confirmClean shows the directories that will be deleted and prompts the user to confirm.
// In a non-interactive session (no TTY), it returns ErrToolchainCleanRequiresConfirmation
// instead of prompting, so callers must pass --force to proceed non-interactively.
func confirmClean(targets []cleanTarget) (bool, error) {
	defer perf.Track(nil, "toolchain.confirmClean")()

	ui.Writeln("This will permanently delete:")
	for _, target := range targets {
		ui.Writeln(fmt.Sprintf("  - %s: %s", target.label, target.path))
	}
	ui.Writeln("")

	if !isTTYForStdoutFunc() {
		ui.Error("Clean cancelled - use --force to clean in non-interactive mode")
		return false, errUtils.ErrToolchainCleanRequiresConfirmation
	}

	return askCleanConfirmationFunc()
}

// previewDir reports the file count and total size that would be deleted under path.
func previewDir(label, path string) error {
	defer perf.Track(nil, "toolchain.previewDir")()

	count, size, err := countFilesAndSize(path)
	if err != nil {
		if os.IsNotExist(err) {
			ui.Writeln(fmt.Sprintf("Would delete 0 files (0 B) from %s: %s (does not exist)", label, path))
			return nil
		}
		return fmt.Errorf("%w: failed to inspect %s: %w", ErrFileOperation, path, err)
	}
	ui.Writeln(fmt.Sprintf("Would delete %d files (%s) from %s: %s", count, formatFileSize(size), label, path))
	return nil
}

func cleanDir(path string, fatal bool) (int, error) {
	// Defensive: refuse to operate on empty or root-like paths.
	if isDangerousPath(path) {
		return 0, fmt.Errorf("%w: refusing to delete dangerous path: %s", ErrFileOperation, path)
	}

	count, err := countFiles(path)
	if err != nil && !os.IsNotExist(err) {
		msg := fmt.Sprintf("failed to count files in %s: %v", path, err)
		if fatal {
			return 0, fmt.Errorf("%w: failed to count files in %s: %w", ErrFileOperation, path, err)
		}
		ui.Warning(msg)
	}

	err = os.RemoveAll(path)
	if err != nil && !os.IsNotExist(err) {
		msg := fmt.Sprintf("failed to delete %s: %v", path, err)
		if fatal {
			return count, fmt.Errorf("%w: failed to delete %s: %w", ErrFileOperation, path, err)
		}
		ui.Warning(msg)
	}

	return count, nil
}

func countFiles(root string) (int, error) {
	count := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path != root || !info.IsDir() {
			count++
		}
		return nil
	})
	return count, err
}

// countFilesAndSize walks root and returns the number of entries (files and directories, not
// counting root itself) and the total size in bytes of the regular files under it. Used for
// `atmos toolchain clean --dry-run` previews.
func countFilesAndSize(root string) (int, int64, error) {
	count := 0
	var size int64
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path != root || !info.IsDir() {
			count++
			if !info.IsDir() {
				size += info.Size()
			}
		}
		return nil
	})
	return count, size, err
}

// isDangerousPath checks if a path is dangerous to delete (empty, root, or drive root).
// This is intentionally OS-independent -- both Unix-root ("/") and Windows-drive-root ("C:",
// "C:\") shapes are rejected no matter which OS actually runs the check, matching the
// defense-in-depth intent of guarding a delete operation.
func isDangerousPath(path string) bool {
	// Clean the path first to normalize it (handles //, /./, /../, etc.). Note that
	// filepath.Clean is OS-native: on Windows, Clean("/") returns "\" (not "/"), so both
	// slash forms must be checked directly rather than assuming one native separator.
	cleaned := filepath.Clean(path)

	if cleaned == "" || cleaned == "." || cleaned == "/" || cleaned == `\` {
		return true
	}

	// Check for a bare Windows drive root (C:, C:\, C:/, D:, etc.) on the raw, un-Clean'd
	// input -- Windows's own filepath.Clean("C:") normalizes a bare volume name to "C:."
	// rather than leaving it as a 2-character string, so this can't key off `cleaned`.
	trimmed := strings.TrimRight(path, `\/`)
	if len(trimmed) == 2 && trimmed[1] == ':' {
		return true
	}

	return false
}
