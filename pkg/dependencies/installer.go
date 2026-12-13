package dependencies

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	execPkg "os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	log "github.com/charmbracelet/log"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	native "github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// InstallFunc is the function signature for installing a tool.
// The showHint parameter controls whether to show the PATH export hint message.
// The showProgressBar parameter controls whether to show spinner and success messages.
type InstallFunc func(toolSpec string, setAsDefault, reinstallFlag, showHint, showProgressBar bool) error

// BatchInstallFunc is the function signature for batch installing multiple tools.
// Shows status messages scrolling up with a single progress bar at bottom.
type BatchInstallFunc func(toolSpecs []string, reinstallFlag bool) error

// BinaryPathFinder finds installed tool binaries.
// This interface allows testing without the full toolchain installer.
type BinaryPathFinder interface {
	FindBinaryPath(owner, repo, version string, binaryName ...string) (string, error)
}

// VersionLister fetches available versions for a tool from its release source.
// This interface decouples constraint resolution from the concrete registry implementation.
type VersionLister interface {
	GetAvailableVersions(owner, repo string) ([]string, error)
}

// InstalledVersionLister lists locally installed versions for a tool.
// Used to check if an installed version already satisfies a constraint
// before making a network call to resolve it.
type InstalledVersionLister interface {
	ListInstalledVersions(owner, repo string) ([]string, error)
}

// Installer handles automatic tool installation.
type Installer struct {
	atmosConfig            *schema.AtmosConfiguration
	resolver               toolchain.ToolResolver
	installFunc            InstallFunc
	batchInstallFunc       BatchInstallFunc
	fileExistsFunc         func(path string) bool
	binaryPathFinder       BinaryPathFinder
	locator                *toolchain.Installer
	versionLister          VersionLister
	installedVersionLister InstalledVersionLister
}

// InstallerOption is a functional option for configuring Installer.
type InstallerOption func(*Installer)

// WithResolver sets a custom ToolResolver (for testing).
func WithResolver(resolver toolchain.ToolResolver) InstallerOption {
	defer perf.Track(nil, "dependencies.WithResolver")()

	return func(i *Installer) {
		i.resolver = resolver
	}
}

// WithInstallFunc sets a custom install function (for testing).
func WithInstallFunc(fn InstallFunc) InstallerOption {
	defer perf.Track(nil, "dependencies.WithInstallFunc")()

	return func(i *Installer) {
		i.installFunc = fn
	}
}

// WithBatchInstallFunc sets a custom batch install function (for testing).
func WithBatchInstallFunc(fn BatchInstallFunc) InstallerOption {
	defer perf.Track(nil, "dependencies.WithBatchInstallFunc")()

	return func(i *Installer) {
		i.batchInstallFunc = fn
	}
}

// WithFileExistsFunc sets a custom file exists function (for testing).
func WithFileExistsFunc(fn func(path string) bool) InstallerOption {
	defer perf.Track(nil, "dependencies.WithFileExistsFunc")()

	return func(i *Installer) {
		i.fileExistsFunc = fn
	}
}

// WithBinaryPathFinder sets a custom binary path finder (for testing).
func WithBinaryPathFinder(finder BinaryPathFinder) InstallerOption {
	defer perf.Track(nil, "dependencies.WithBinaryPathFinder")()

	return func(i *Installer) {
		i.binaryPathFinder = finder
	}
}

// WithVersionLister sets a custom version lister (for testing).
func WithVersionLister(lister VersionLister) InstallerOption {
	defer perf.Track(nil, "dependencies.WithVersionLister")()

	return func(i *Installer) {
		i.versionLister = lister
	}
}

// WithInstalledVersionLister sets a custom installed version lister (for testing).
func WithInstalledVersionLister(lister InstalledVersionLister) InstallerOption {
	defer perf.Track(nil, "dependencies.WithInstalledVersionLister")()

	return func(i *Installer) {
		i.installedVersionLister = lister
	}
}

// NewInstaller creates a new tool installer.
func NewInstaller(atmosConfig *schema.AtmosConfiguration, opts ...InstallerOption) *Installer {
	defer perf.Track(nil, "dependencies.NewInstaller")()

	// Use the same path logic as toolchain installation to ensure binary detection
	// uses the same directory where tools are actually installed.
	// Honor explicit InstallPath from passed config; otherwise use toolchain's default path.
	tcInstaller := toolchain.NewInstallerForConfig(atmosConfig)
	batchInstall := func(specs []string, reinstall bool) error {
		return toolchain.RunAutomaticInstallBatchForConfig(atmosConfig, specs, reinstall)
	}

	inst := &Installer{
		atmosConfig:            atmosConfig,
		resolver:               tcInstaller.GetResolver(),
		installFunc:            func(spec string, _, _, _, _ bool) error { return batchInstall([]string{spec}, false) },
		batchInstallFunc:       batchInstall,
		fileExistsFunc:         fileExists,
		binaryPathFinder:       tcInstaller, // Uses FindBinaryPath() for proper binary detection.
		locator:                tcInstaller,
		installedVersionLister: tcInstaller, // Uses ListInstalledVersions() for local cache check.
	}

	// Apply options.
	for _, opt := range opts {
		opt(inst)
	}

	return inst
}

// EnsureTools ensures all required tools are installed.
// Installs missing tools automatically using batch install with progress bar.
// Version constraints (e.g., "^1.10.0", "~> 1.5") are resolved to concrete
// versions before installation. The dependency map is updated in-place with
// resolved versions so downstream callers (PATH building, binary lookup) use
// concrete version strings.
func (i *Installer) EnsureTools(dependencies map[string]string) error {
	defer perf.Track(i.atmosConfig, "dependencies.EnsureTools")()

	if len(dependencies) == 0 {
		return nil
	}

	// Resolve any semver constraints to concrete versions before install.
	if err := i.resolveConstraints(dependencies); err != nil {
		return err
	}

	// Collect missing tools.
	var missingTools []string
	for tool, version := range dependencies {
		if version == toolchain.VersionSystem {
			selection, err := toolchain.ResolvePathRequest(i.atmosConfig, tool, version)
			if err != nil {
				return err
			}
			if _, err := selection.PathExecutable(); err != nil {
				return err
			}
			continue
		}
		if !i.isToolInstalled(tool, version) {
			missingTools = append(missingTools, fmt.Sprintf("%s@%s", tool, version))
		}
	}

	if len(missingTools) == 0 {
		return nil
	}

	// Batch install all missing tools with progress bar.
	if err := i.batchInstallFunc(missingTools, false); err != nil {
		return errUtils.Build(errUtils.ErrToolInstall).
			WithCause(err).
			WithExplanation("Failed to install dependencies").
			Err()
	}

	return nil
}

// resolveConstraints replaces semver constraint strings in the dependency map
// with the highest concrete version that satisfies each constraint.
// For example, "^1.10.0" might resolve to "1.10.3".
//
// Fast path: if a locally installed version already satisfies the constraint,
// it is used without any network call. Only when no local match exists does
// the method fall back to querying available versions from the registry.
func (i *Installer) resolveConstraints(deps map[string]string) error {
	defer perf.Track(i.atmosConfig, "dependencies.resolveConstraints")()

	for tool, version := range deps {
		if !isConstraint(version) {
			continue
		}

		// Fast path: check if an installed version satisfies the constraint.
		if resolved, found := i.findInstalledMatch(tool, version); found {
			deps[tool] = resolved
			ui.Info(fmt.Sprintf("Using `%s` %s (satisfies %s)", tool, resolved, version))
			continue
		}

		// Slow path: resolve via network.
		resolved, err := i.resolveOneConstraint(tool, version)
		if err != nil {
			return err
		}

		// Update the map in-place so downstream code uses the concrete version.
		deps[tool] = resolved
	}

	return nil
}

// findInstalledMatch checks if any locally installed version of the tool
// satisfies the given constraint. Returns the highest matching version and
// true, or ("", false) if no installed version matches.
func (i *Installer) findInstalledMatch(tool, constraintStr string) (string, bool) {
	defer perf.Track(i.atmosConfig, "dependencies.findInstalledMatch")()

	constraint, err := semver.NewConstraint(constraintStr)
	if err != nil {
		return "", false
	}

	candidates, err := i.toolCandidates(tool, true)
	if errors.Is(err, registry.ErrCatalogUnavailableOffline) {
		// Automatic resolution may discover a cold catalog before inspecting local binaries.
		candidates, err = i.toolCandidates(tool, false)
	}
	if err != nil {
		return "", false
	}
	version, err := bestInstalledCandidate(candidates, constraint, i.installedVersionLister.ListInstalledVersions, i.binaryPathFinder.FindBinaryPath)
	return version, err == nil
}

// resolveOneConstraint resolves a single tool's version constraint to the
// highest concrete version, showing a spinner during the network call.
func (i *Installer) resolveOneConstraint(tool, version string) (string, error) {
	defer perf.Track(i.atmosConfig, "dependencies.resolveOneConstraint")()

	// Parse the constraint.
	constraint, err := semver.NewConstraint(version)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrDependencyConstraint).
			WithCause(err).
			WithExplanationf("Invalid version constraint %q for tool %q", version, tool).
			Err()
	}

	candidates, err := i.toolCandidates(tool, false)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrDependencyResolution).
			WithCause(err).
			WithExplanationf("Cannot resolve tool %q to owner/repo for constraint resolution", tool).
			Err()
	}

	var resolved string
	spinnerErr := spinner.ExecWithSpinnerDynamic(fmt.Sprintf("Resolving %s version for constraint %s", tool, version), func() (string, error) {
		resolved, err = bestCandidate(candidates, constraint, func(candidate native.ToolCandidate) ([]string, error) {
			if i.locator.Frozen() {
				return i.locator.LockedVersions(candidate.Owner, candidate.Repo)
			}
			return i.fetchAvailableVersionsWithRetry(candidate, version)
		}, nil)
		if err != nil {
			if i.locator.Frozen() && errors.Is(err, errUtils.ErrDependencyConstraint) {
				return "", fmt.Errorf("%w: no locked version of %s satisfies %q", errUtils.ErrFrozenLockfile, tool, version)
			}
			return "", fmt.Errorf("resolve %s constraint %q: %w", tool, version, err)
		}
		if _, _, err = resolveToolVersion(i.resolver, tool, resolved); err != nil {
			return "", err
		}
		return fmt.Sprintf("Resolved `%s` %s → `%s`", tool, version, resolved), nil
	})
	if spinnerErr != nil {
		return "", spinnerErr
	}

	return resolved, nil
}

// Retry configuration for version resolution network calls.
const (
	versionRetryMaxAttempts = 3
	versionRetryMaxDelay    = 5 * time.Second
	versionRetryJitter      = 0.3
)

// fetchAvailableVersionsWithRetry fetches available versions from the registry,
// retrying transient HTTP errors with exponential backoff.
func (i *Installer) fetchAvailableVersionsWithRetry(candidate native.ToolCandidate, version string) ([]string, error) {
	defer perf.Track(i.atmosConfig, "dependencies.fetchAvailableVersionsWithRetry")()

	owner, repo := candidate.Owner, candidate.Repo
	var available []string
	maxAttempts := versionRetryMaxAttempts
	initialDelay := 1 * time.Second
	maxDelay := versionRetryMaxDelay
	jitter := versionRetryJitter
	retryConfig := &schema.RetryConfig{
		MaxAttempts:     &maxAttempts,
		BackoffStrategy: schema.BackoffExponential,
		InitialDelay:    &initialDelay,
		MaxDelay:        &maxDelay,
		RandomJitter:    &jitter,
	}
	retryErr := retry.WithPredicate(
		context.Background(),
		retryConfig,
		func() error {
			var err error
			if i.versionLister != nil {
				available, err = i.versionLister.GetAvailableVersions(owner, repo)
				return err
			}
			bound, err := i.locator.BindCandidate(candidate)
			if err != nil {
				return err
			}
			available, err = toolchain.CandidateVersions(context.Background(), bound, owner, repo)
			return err
		},
		isRetryableHTTPError,
	)
	if retryErr != nil {
		return nil, errUtils.Build(errUtils.ErrDependencyResolution).
			WithCause(retryErr).
			WithExplanationf("Failed to fetch available versions for %s/%s", owner, repo).
			WithHintf("Check your network connection or try specifying a concrete version instead of %q", version).
			Err()
	}

	return available, nil
}

// isConstraint returns true if the version string is a semver constraint
// rather than a concrete version. Constraints contain operators like ^, ~, >, <, =, ||, or spaces.
func isConstraint(version string) bool {
	if version == "" || version == "latest" || version == toolchain.VersionSystem {
		return false
	}
	// A concrete version parses successfully as a semver version.
	// If it fails, but succeeds as a constraint, it's a constraint.
	_, err := semver.NewVersion(strings.TrimPrefix(version, "v"))
	return err != nil
}

// highestMatch finds the highest version from candidates that satisfies the constraint.
func highestMatch(candidates []string, constraint *semver.Constraints) (string, error) {
	var matched []*semver.Version
	for _, c := range candidates {
		v, err := semver.NewVersion(strings.TrimPrefix(c, "v"))
		if err != nil {
			continue // Skip unparseable versions.
		}
		if constraint.Check(v) {
			matched = append(matched, v)
		}
	}

	if len(matched) == 0 {
		return "", errUtils.ErrDependencyConstraint
	}

	// Sort descending and pick the highest.
	sort.Sort(sort.Reverse(semver.Collection(matched)))
	return matched[0].Original(), nil
}

// ensureTool ensures a specific tool version is installed.
func (i *Installer) ensureTool(tool string, version string) error {
	defer perf.Track(i.atmosConfig, "dependencies.ensureTool")()

	// Check if already installed.
	if i.isToolInstalled(tool, version) {
		return nil
	}

	// Install missing tool. Pass showHint=false to suppress PATH hint, showProgressBar=true for spinner.
	toolSpec := fmt.Sprintf("%s@%s", tool, version)
	if err := i.installFunc(toolSpec, false, false, false, true); err != nil {
		return errUtils.Build(errUtils.ErrToolInstall).
			WithCause(err).
			WithExplanationf("Failed to install %s", toolSpec).
			Err()
	}

	return nil
}

// isToolInstalled checks if a tool version is already installed.
// Uses FindBinaryPath for proper binary detection, which handles:
// - Binaries with different names than the repo (e.g., opentofu -> tofu)
// - Files[0].Name from registry configuration
// - Auto-detection of executables in the version directory.
func (i *Installer) isToolInstalled(tool string, version string) bool {
	defer perf.Track(i.atmosConfig, "dependencies.Installer.isToolInstalled")()

	// Resolve tool to owner/repo using the shared resolver.
	owner, repo, err := resolveInstalledCoordinates(i.locator, i.resolver, tool, &version)
	if err != nil {
		return false
	}

	// Use FindBinaryPath for proper binary detection.
	// This handles tools where binary name differs from repo name.
	_, err = i.binaryPathFinder.FindBinaryPath(owner, repo, version)
	return err == nil
}

// ResolveExecutablePath resolves a bare executable name (e.g., "tofu") to its absolute path
// using the toolchain dependency map. This is needed when the executable is installed via
// `atmos toolchain install` and is not on the system PATH.
//
// Resolution order:
//  1. For each dependency, check if the toolchain-installed binary matches the executable name.
//  2. Fall back to exec.LookPath to check the system PATH.
//  3. If nothing found, return the original name (let the caller fail with a clear error).
func (i *Installer) ResolveExecutablePath(deps map[string]string, executable string) string {
	defer perf.Track(i.atmosConfig, "dependencies.Installer.ResolveExecutablePath")()

	// If the executable is already an absolute path, return it as-is.
	if filepath.IsAbs(executable) {
		return executable
	}

	// Try to find the executable in toolchain-installed dependencies.
	for tool, version := range deps {
		if version == toolchain.VersionSystem {
			s, err := toolchain.ResolvePathRequest(i.atmosConfig, tool, version)
			if err == nil && s.Ready && (s.Package == executable || tool == executable) {
				return s.Binary
			}
			continue
		}
		owner, repo, err := resolveInstalledCoordinates(i.locator, i.resolver, tool, &version)
		if err != nil {
			continue
		}

		binaryPath, err := i.binaryPathFinder.FindBinaryPath(owner, repo, version)
		if err != nil {
			continue
		}

		// Normalize names so bare executables still match platform-specific suffixes (e.g. .exe on Windows).
		binaryBase := strings.TrimSuffix(filepath.Base(binaryPath), filepath.Ext(binaryPath))
		executableBase := strings.TrimSuffix(executable, filepath.Ext(executable))
		if binaryBase == executableBase {
			return binaryPath
		}
	}

	// Fall back to system PATH lookup.
	if path, err := execPkg.LookPath(executable); err == nil {
		return path
	}

	// Return the original name; the caller will get a clear error from tfexec.NewTerraform.
	return executable
}

// fileExists checks if a file exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isRetryableHTTPError determines whether an error from GetAvailableVersions
// is a transient network/HTTP error worth retrying.
// Uses a hybrid approach: first gates on registry.ErrHTTPRequest sentinel to
// avoid retrying constraint parsing or "no versions found" errors, then
// string-matches within HTTP errors to distinguish transient from permanent.
func isRetryableHTTPError(err error) bool {
	if err == nil {
		return false
	}

	// Only retry HTTP-related errors, not constraint or resolution errors.
	if !errors.Is(err, registry.ErrHTTPRequest) {
		return false
	}

	// Within HTTP errors, distinguish transient from permanent (e.g., 404).
	errStr := strings.ToLower(err.Error())
	transientPatterns := []string{
		"connection reset",
		"connection refused",
		"timeout",
		"timed out",
		"eof",
		"stream error",
		"stream cancel",
		"temporary failure",
		"ssl",
		"tls",
		"rate limit",
		"too many requests",
		"service unavailable",
		"internal server error",
		"bad gateway",
		"gateway timeout",
		"failed to read response body",
	}
	for _, pattern := range transientPatterns {
		if strings.Contains(errStr, pattern) {
			log.Warn("Retryable HTTP error detected, will retry", "error", err)
			return true
		}
	}
	return false
}

// getPathFromEnv retrieves PATH from environment.
func getPathFromEnv() string {
	return os.Getenv("PATH") //nolint:forbidigo // Reading PATH env var directly is intentional here
}

// BuildToolchainPATH constructs a PATH string with toolchain binaries prepended.
// This function does NOT modify the global environment - it returns the PATH string
// which should be added to ComponentEnvList for subprocess execution.
//
// Onedir (multi-file) tools such as nodejs/node or aws-cli keep their executables
// nested inside a preserved .pkg tree (described by .atmos-onedir.json), not at the
// bare version-dir root. PATH entries are therefore resolved through the same
// onedir-aware helper as `atmos toolchain env` (toolchain.EntrypointDirsForVersion),
// so every installed entrypoint is reachable; flat installs still contribute their
// single version directory. A tool that is not installed falls back to its bare
// version directory to preserve backward compatibility.
func BuildToolchainPATH(atmosConfig *schema.AtmosConfiguration, dependencies map[string]string) (string, error) {
	defer perf.Track(atmosConfig, "dependencies.BuildToolchainPATH")()

	proxyEnv, err := toolchain.PrepareProxyEnvironment(atmosConfig)
	if err != nil {
		return "", fmt.Errorf("prepare toolchain proxies: %w", err)
	}
	currentPath := getPathFromEnv()
	if len(dependencies) == 0 {
		if proxyEnv.Path == "" || strings.HasPrefix(currentPath, proxyEnv.Path+string(os.PathListSeparator)) || currentPath == proxyEnv.Path {
			return currentPath, nil
		}
		return strings.Join([]string{proxyEnv.Path, currentPath}, string(os.PathListSeparator)), nil
	}

	// Use the same path logic as toolchain installation to ensure PATH points
	// to where tools are actually installed (XDG by default, or configured path).
	// Honor explicit InstallPath from passed config; otherwise use toolchain's default path.
	binDir := filepath.Join(toolchain.GetInstallPathForConfig(atmosConfig), "bin")
	locator := toolchain.NewInstallerForConfig(atmosConfig)
	resolver := locator.GetResolver()

	paths := collectToolchainDirs(locator, resolver, binDir, dependencies)

	// Prepend toolchain paths to existing PATH.
	if len(paths) == 0 {
		if proxyEnv.Path == "" {
			return currentPath, nil
		}
		paths = append(paths, proxyEnv.Path)
	}
	if proxyEnv.Path != "" && !slices.Contains(paths, proxyEnv.Path) {
		paths = append([]string{proxyEnv.Path}, paths...)
	}

	// Append currentPath only when non-empty: a trailing list separator is
	// interpreted as "." by exec lookups, which would run binaries from the
	// working directory.
	if currentPath != "" {
		paths = append(paths, currentPath)
	}
	return strings.Join(paths, string(os.PathListSeparator)), nil
}

// collectToolchainDirs resolves the deduplicated, absolute PATH directories for a
// set of resolved dependencies. Onedir tools contribute each nested entrypoint
// directory; flat tools contribute their version directory. A tool that cannot be
// located on disk falls back to its bare version directory.
func collectToolchainDirs(locator *toolchain.Installer, resolver toolchain.ToolResolver, binDir string, dependencies map[string]string) []string {
	defer perf.Track(nil, "dependencies.collectToolchainDirs")()

	var paths []string
	seen := make(map[string]struct{})
	// Visit tools in name order: directory order decides which same-named executable runs,
	// so it must not depend on map iteration order.
	for _, tool := range slices.Sorted(maps.Keys(dependencies)) {
		version := dependencies[tool]
		if version == toolchain.VersionSystem {
			continue
		}
		// Resolve tool to owner/repo using the shared resolver.
		owner, repo, err := resolveInstalledCoordinates(locator, resolver, tool, &version)
		if err != nil {
			continue // Skip invalid tools.
		}

		dirs := toolchain.EntrypointDirsForVersion(locator, owner, repo, version, false)
		if len(dirs) == 0 {
			// Not installed (or unusual layout): prepend the bare version directory
			// so callers still get a usable entry. Convert to absolute to avoid
			// Go 1.19+ exec.LookPath rejection of relative PATH entries.
			absBinPath, absErr := filepath.Abs(filepath.Join(binDir, owner, repo, version))
			if absErr != nil {
				absBinPath = filepath.Join(binDir, owner, repo, version)
			}
			dirs = []string{absBinPath}
		}

		for _, dir := range dirs {
			if _, ok := seen[dir]; ok {
				continue
			}
			seen[dir] = struct{}{}
			paths = append(paths, dir)
		}
	}
	return paths
}

// UpdatePathForTools updates PATH environment variable to include tool binaries.
// Deprecated: Use BuildToolchainPATH() instead and add to ComponentEnvList.
// This function is kept for backwards compatibility but should not be used.
func UpdatePathForTools(atmosConfig *schema.AtmosConfiguration, dependencies map[string]string) error {
	defer perf.Track(atmosConfig, "dependencies.UpdatePathForTools")()

	newPath, err := BuildToolchainPATH(atmosConfig, dependencies)
	if err != nil {
		return err
	}

	// Only set if PATH actually changed.
	if newPath != getPathFromEnv() {
		os.Setenv("PATH", newPath)
	}

	return nil
}

// resolveToolVersion honors version-bounded registry selections for the concrete native resolver.
// The concrete pin for a selector can outlive a change to its repository's
// latest pointer. Use its own coordinates for the binary and every entrypoint.
func resolveInstalledCoordinates(locator *toolchain.Installer, resolver toolchain.ToolResolver, tool string, version *string) (string, string, error) {
	if locator != nil && locator.GetResolver() == resolver {
		if pin := storedLatest(locator, tool, version); pin != nil {
			return pin.Owner, pin.Repo, nil
		}
	}
	return resolveToolVersion(resolver, tool, *version)
}

func storedLatest(locator *toolchain.Installer, tool string, version *string) *native.InstalledToolVersion {
	if *version != latestVersion {
		return nil
	}
	pin := locator.InstalledLatestVersion(tool)
	if pin != nil {
		*version = pin.Version
	}
	return pin
}

func resolveToolVersion(resolver toolchain.ToolResolver, tool, version string) (string, string, error) {
	if pinned, ok := resolver.(*toolchain.DefaultToolResolver); ok {
		return pinned.ResolveVersion(tool, version)
	}
	return resolver.Resolve(tool)
}
