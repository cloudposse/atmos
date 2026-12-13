package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	log "github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/filelock"
	github "github.com/cloudposse/atmos/pkg/github"
	httpClient "github.com/cloudposse/atmos/pkg/http"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/registry/aqua"
	"github.com/cloudposse/atmos/pkg/toolchain/verification"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	// VersionPrefix is the standard version prefix for tools.
	VersionPrefix               = "v"
	defaultFileWritePermissions = 0o644
	defaultMkdirPermissions     = 0o755
	executablePermissionMask    = 0o111 // Mask for checking if file is executable.
	maxUnixPermissions          = 0o7777
	maxDecompressedSizeMB       = 3000
	bufferSizeBytes             = 32 * 1024
	// Symlink targets read from an archive are bounded to maxSymlinkTargetBytes.
	// Real link targets are short filesystem paths; a huge payload is malformed
	// or hostile and would otherwise let a crafted archive drive a large
	// allocation.
	maxSymlinkTargetBytes = 4096

	// Registry path parsing constants.
	filenameKey = "filename" // Key for filename in template replacements.

	// Log field names for consistent debugging.
	logFieldOwner   = "owner"
	logFieldRepo    = "repo"
	logFieldVersion = "version"

	// Windows constants.
	windowsExeExt = ".exe"

	// Fallback cosign verifier bootstrap version for transient GitHub latest-release lookup failures.
	// renovate: datasource=github-releases depName=sigstore/cosign.
	defaultCosignVerifierVersion = "v3.0.6"
	// LegacyCosignVerifierVersion is retained for release metadata that supplies
	// a certificate and detached signature instead of a Sigstore bundle. Cosign
	// v3 deprecates those flags and its Rekor lookup can reject otherwise-valid
	// legacy evidence; v2.6.1 verifies that evidence without the deprecated
	// path. New bundle-based metadata continues to use the current verifier.
	// renovate: datasource=github-releases depName=sigstore/cosign.
	legacyCosignVerifierVersion = "v2.6.1"

	// VerifierSubprocessTimeout bounds a bootstrap verifier subprocess (e.g. cosign)
	// when the caller's context has no deadline. The subprocess runs inside the
	// tool version's install lock, so a hung verifier would otherwise block every
	// other install or verification of that same tool version indefinitely.
	verifierSubprocessTimeout = 5 * time.Minute
)

// EnsureWindowsExeExtension appends .exe to the binary name on Windows if not already present.
// This follows Aqua's behavior where executables need the .exe extension on Windows
// to be found by os/exec.LookPath.
func EnsureWindowsExeExtension(binaryName string) string {
	defer perf.Track(nil, "installer.EnsureWindowsExeExtension")()

	return ensureWindowsExeExtensionForOS(binaryName, runtime.GOOS)
}

func ensureWindowsExeExtensionForOS(binaryName, goos string) string {
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(binaryName), windowsExeExt) {
		return binaryName + windowsExeExt
	}
	return binaryName
}

// ToolResolver defines an interface for resolving tool names to owner/repo pairs
// This allows for mocking in tests and flexible resolution in production.
type ToolResolver interface {
	Resolve(toolName string) (owner, repo string, err error)
}

// BuiltinAliases are always available and can be overridden in atmos.yaml.
// These provide convenient shortcuts for common tools.
//
// "tofu" is explicit rather than relying on the aqua-registry short-name
// search (Resolve's step 3): that search depends on a populated registry
// index, which isn't guaranteed in every environment (see the incident
// where `atmos toolchain exec -- tofu ...` failed inside an older pinned
// container image whose resolver had no short-name search at all --
// docs/fixes covers the .tool-versions workaround this alias makes
// unnecessary for any atmos release built with it).
var BuiltinAliases = map[string]string{
	"atmos": "cloudposse/atmos",
	"tofu":  "opentofu/opentofu",
}

var defaultRegistry = registry.DefaultRegistry

type shortNameResolver interface {
	ResolveShortName(string) (string, string, error)
}

// DefaultToolResolver implements ToolResolver using configured aliases and registry search.
type DefaultToolResolver struct {
	AtmosConfig *schema.AtmosConfiguration
}

func defaultShortNameResolver() (shortNameResolver, bool) {
	reg := defaultRegistry()
	if reg == nil {
		return nil, false
	}
	resolver, ok := reg.(shortNameResolver)
	return resolver, ok
}

func (d *DefaultToolResolver) Resolve(toolName string) (string, string, error) {
	defer perf.Track(nil, "installer.DefaultToolResolver.Resolve")()
	return d.ResolveVersion(toolName, "")
}

func (d *DefaultToolResolver) ResolveVersion(toolName, version string) (string, string, error) {
	defer perf.Track(nil, "toolchain.DefaultToolResolver.Resolve")()

	selection, err := d.selectTool(toolName, version, false)
	return selection.owner, selection.repo, err
}

var unscopedAqua = &schema.ToolchainRegistry{Type: "aqua"}

type toolSelection struct {
	owner, repo string
	source      *schema.ToolchainRegistry
}

func (d *DefaultToolResolver) resolveAlias(toolName string) (string, error) {
	if d.AtmosConfig != nil && !registry.IsNamedMiseLocator(toolName) {
		aliases := d.AtmosConfig.Toolchain.Aliases
		if target, ok := aliases[toolName]; ok {
			seen := map[string]bool{toolName: true}
			for next, exists := target, true; exists && !registry.IsNamedMiseLocator(next); next, exists = aliases[next] {
				if seen[next] {
					return "", fmt.Errorf("%w: alias cycle at %s", ErrInvalidToolSpec, next)
				}
				seen[next] = true
			}
			// Project aliases retain their existing single-hop semantics.
			toolName = target
		}
	}
	if target, ok := BuiltinAliases[toolName]; ok {
		toolName = target
	}
	return toolName, nil
}

func (d *DefaultToolResolver) selectTool(toolName, version string, offline bool) (toolSelection, error) {
	name, err := d.resolveAlias(toolName)
	if err != nil {
		return toolSelection{}, err
	}
	if id, qualified := strings.CutPrefix(name, "aqua:"); qualified {
		if !registry.ValidAquaPackageID(id) {
			return toolSelection{}, fmt.Errorf("%w: invalid Aqua reference %q", ErrInvalidToolSpec, id)
		}
		return selectionForID(id, unscopedAqua), nil
	}
	if strings.Contains(name, "/") && !strings.HasPrefix(name, "mise:") {
		if !registry.ValidBackendID(name) {
			return toolSelection{}, fmt.Errorf("%w: invalid tool specification: %s", ErrInvalidToolSpec, name)
		}
		return selectionForID(name, nil), nil
	}
	return d.selectCatalogTool(name, version, offline)
}

func (d *DefaultToolResolver) selectCatalogTool(name, version string, offline bool) (toolSelection, error) {
	selectCatalog := registry.ResolveCatalogSelection
	if offline {
		selectCatalog = registry.SelectCachedCatalog
	}
	id, source, err := selectCatalog(d.AtmosConfig, name, version)
	if err == nil {
		return selectionForID(id, source), nil
	}
	if !errors.Is(err, registry.ErrToolNotFound) || strings.HasPrefix(name, "mise:") {
		return toolSelection{}, err
	}
	return d.selectDefaultTool(name, version, offline)
}

func selectionForID(id string, source *schema.ToolchainRegistry) toolSelection {
	owner, repo, _ := strings.Cut(id, "/")
	return toolSelection{owner: owner, repo: repo, source: source}
}

func resolveDefaultShortName(name string, offline bool) (string, string, error) {
	resolver, ok := defaultShortNameResolver()
	if !ok {
		return "", "", registry.ErrToolNotFound
	}
	if !offline {
		return resolver.ResolveShortName(name)
	}
	cached, ok := resolver.(interface {
		ResolveCachedShortName(string) (string, string, error)
	})
	if !ok {
		return "", "", registry.ErrCatalogUnavailableOffline
	}
	return cached.ResolveCachedShortName(name)
}

func (d *DefaultToolResolver) selectDefaultTool(toolName, version string, offline bool) (toolSelection, error) {
	owner, repo, err := resolveDefaultShortName(toolName, offline)
	switch {
	case err == nil:
		return toolSelection{owner: owner, repo: repo}, nil
	case errors.Is(err, errUtils.ErrToolRegistryIndexUnavailable):
		return toolSelection{}, registryIndexUnavailableError(toolName, err)
	case !errors.Is(err, registry.ErrToolNotFound):
		return toolSelection{}, err
	}
	if d.AtmosConfig == nil || len(d.AtmosConfig.Toolchain.Registries) == 0 {
		id, source, err := registry.ResolveCatalogSelection(d.AtmosConfig, "mise:"+toolName, version)
		if err == nil {
			return selectionForID(id, source), nil
		}
		if !errors.Is(err, registry.ErrToolNotFound) {
			return toolSelection{}, err
		}
	}
	return toolSelection{}, errUtils.Build(errUtils.ErrToolNotInRegistry).
		WithExplanationf("Tool '%s' not found in Aqua registry", toolName).
		WithHintf("Add an alias in atmos.yaml:\n```yaml\ntoolchain:\n  aliases:\n    %s: owner/repo\n```", toolName).
		WithHint("Or use full format: owner/repo (e.g., hashicorp/terraform)").
		WithHint("Run 'atmos toolchain registry search' to browse available tools").
		WithHint("See https://atmos.tools/cli/commands/toolchain/ for toolchain configuration").
		WithContext("tool", toolName).
		WithExitCode(2).
		Err()
}

// registryIndexUnavailableError reports that the Aqua registry index could not be
// loaded or fetched, so a short tool name could not be resolved. This is distinct
// from the tool genuinely being absent from a registry that did load.
func registryIndexUnavailableError(toolName string, cause error) error {
	// The cause already wraps ErrToolRegistryIndexUnavailable; building from it
	// keeps errors.Is working without repeating the sentinel text in the message.
	return errUtils.Build(cause).
		WithExplanationf("Could not load the Aqua registry index to resolve '%s'", toolName).
		WithHintf("Use the full owner/repo form (e.g., hashicorp/terraform) instead of '%s'", toolName).
		WithHintf("Or add an alias in atmos.yaml:\n```yaml\ntoolchain:\n  aliases:\n    %s: owner/repo\n```", toolName).
		WithHint("Check network connectivity and proxy settings (HTTPS_PROXY), or run once with network access to populate the registry index cache").
		WithContext("tool", toolName).
		WithExitCode(2).
		Err()
}

// Installer handles the installation of CLI binaries.
type Installer struct {
	registryPath        string
	cacheDir            string
	binDir              string
	registries          []string
	resolver            ToolResolver
	selectedID          string
	selectedSpec        string
	selectedCatalog     *schema.ToolchainRegistry
	selectedBackend     registry.ToolRegistry
	selectedRegistry    string
	configuredReg       registry.ToolRegistry // Registry loaded from atmos.yaml config.
	useConfiguredReg    bool                  // Whether to use configured registry vs builtin registry list.
	registryFactory     RegistryFactory       // Factory for creating Aqua registry instances.
	verificationPolicy  verification.Policy
	frozenLockFile      bool
	useLockFile         bool
	verifyAgainstLock   bool // Distinct from useLockFile: false for lock's own force-write/refresh path.
	lockFilePath        string
	downloadIdleTimeout time.Duration
	downloadProgress    func(downloaded, total int64)
}

// RegistryFactory creates registry instances. This allows dependency injection.
type RegistryFactory interface {
	NewAquaRegistry() registry.ToolRegistry
}

// Option is a functional option for configuring the Installer.
type Option func(*Installer)

// WithBinDir sets the binary installation directory.
func WithBinDir(binDir string) Option {
	defer perf.Track(nil, "installer.WithBinDir")()

	return func(i *Installer) {
		i.binDir = binDir
	}
}

// WithCacheDir sets the cache directory.
func WithCacheDir(cacheDir string) Option {
	defer perf.Track(nil, "installer.WithCacheDir")()

	return func(i *Installer) {
		i.cacheDir = cacheDir
	}
}

// WithDownloadProgress reports bytes received while an asset is downloaded.
// A total value below zero means the server did not provide Content-Length.
func WithDownloadProgress(progress func(downloaded, total int64)) Option {
	defer perf.Track(nil, "installer.WithDownloadProgress")()

	return func(i *Installer) {
		i.downloadProgress = progress
	}
}

// WithResolver sets the tool resolver.
func WithResolver(resolver ToolResolver) Option {
	defer perf.Track(nil, "installer.WithResolver")()

	return func(i *Installer) {
		i.resolver = resolver
	}
}

// WithAtmosConfig sets the AtmosConfig on the default resolver for alias resolution.
// This must be called after the installer is created to update the default resolver.
func WithAtmosConfig(config *schema.AtmosConfiguration) Option {
	defer perf.Track(nil, "installer.WithAtmosConfig")()

	return func(i *Installer) {
		// If using the default resolver, update its AtmosConfig.
		if resolver, ok := i.resolver.(*DefaultToolResolver); ok {
			resolver.AtmosConfig = config
		} else {
			log.Debug("WithAtmosConfig skipped: resolver is not DefaultToolResolver")
		}
		if config != nil {
			i.downloadIdleTimeout = config.Toolchain.DownloadIdleTimeout
			i.verificationPolicy = verification.PolicyFromConfig(config.Toolchain.Verification)
			i.frozenLockFile = config.Toolchain.FrozenLockFile
			i.useLockFile = config.Toolchain.UseLockFile || i.frozenLockFile
			i.verifyAgainstLock = i.useLockFile
			i.lockFilePath = resolveLockFilePath(config)
		}
	}
}

// WithForceLockFile forces lock-file writes to be enabled regardless of
// toolchain.use_lock_file, for commands (like `atmos toolchain lock`) whose entire
// purpose is to populate the lock file even before the user has opted into runtime
// verification against it. Call after WithAtmosConfig, which resolves lockFilePath (to
// toolchain.lock_file, or <install_path>/toolchain.lock.yaml by default) regardless of
// the use_lock_file toggle -- this option only flips the write-gating bool.
//
// Unless frozen mode is active, verifyAgainstLock is deliberately disabled here:
// `atmos toolchain lock` intentionally refreshes previously recorded checksums.
// Frozen mode retains verification and rejects the refresh before downloading.
func WithForceLockFile() Option {
	defer perf.Track(nil, "installer.WithForceLockFile")()

	return func(i *Installer) {
		i.useLockFile = true
		i.verifyAgainstLock = i.frozenLockFile
	}
}

// WithConfiguredRegistry sets a pre-configured registry.
func WithConfiguredRegistry(reg registry.ToolRegistry) Option {
	defer perf.Track(nil, "installer.WithConfiguredRegistry")()

	return func(i *Installer) {
		i.configuredReg = reg
		i.useConfiguredReg = true
	}
}

// WithRegistryFactory sets the factory for creating registry instances.
func WithRegistryFactory(factory RegistryFactory) Option {
	defer perf.Track(nil, "installer.WithRegistryFactory")()

	return func(i *Installer) {
		i.registryFactory = factory
	}
}

// defaultRegistryFactory is a no-op factory that returns nil.
// The actual factory is injected from the toolchain package.
type defaultRegistryFactory struct{}

func (d *defaultRegistryFactory) NewAquaRegistry() registry.ToolRegistry {
	defer perf.Track(nil, "installer.defaultRegistryFactory.NewAquaRegistry")()

	return nil
}

// New creates a new Installer with the given options.
func New(opts ...Option) *Installer {
	defer perf.Track(nil, "installer.New")()

	// Use XDG-compliant cache directory.
	cacheDir, err := xdg.GetXDGCacheDir("toolchain", defaultMkdirPermissions)
	if err != nil || cacheDir == "" {
		// Fallback to manual construction if XDG fails.
		log.Warn("XDG cache dir unavailable, falling back to manual construction", "error", err)
		homeDir, _ := homedir.Dir()
		if homeDir == "" {
			log.Warn("Falling back to temp dir for cache")
			cacheDir = filepath.Join(os.TempDir(), ".cache", "tools-cache")
		} else {
			cacheDir = filepath.Join(homeDir, ".cache", "tools-cache")
		}
	}

	installer := &Installer{
		registryPath: "./tool-registry",
		cacheDir:     cacheDir,
		registries: []string{
			// Overridable via ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL (see aqua.RegistryBaseURL);
			// this is a separate concern from the repo endpoints (GITHUB_SERVER_URL), since
			// aqua-registry tools live on public github.com even for GHES users, by default.
			aqua.RegistryBaseURL() + "/pkgs",
			"./tool-registry",
		},
		registryFactory:    &defaultRegistryFactory{},
		resolver:           &DefaultToolResolver{}, // Default resolver.
		verificationPolicy: verification.PolicyFromConfig(nil),
	}

	// Apply options.
	for _, opt := range opts {
		opt(installer)
	}

	return installer
}

// NewInstallerWithResolver allows injecting a custom ToolResolver (for tests).
// Deprecated: Use New() with WithResolver() option instead.
func NewInstallerWithResolver(resolver ToolResolver, binDir string) *Installer {
	defer perf.Track(nil, "installer.NewInstallerWithResolver")()

	return New(
		WithResolver(resolver),
		WithBinDir(binDir),
	)
}

// Install installs a tool from the registry.
func (i *Installer) Install(owner, repo, version string) (string, error) {
	defer perf.Track(nil, "installer.Install")()

	return i.InstallContext(context.Background(), owner, repo, version)
}

// InstallContext installs one version using the caller's cancellation and deadline.
func (i *Installer) InstallContext(ctx context.Context, owner, repo, version string) (string, error) {
	defer perf.Track(nil, "installer.InstallContext")()
	return i.installWithVersionLock(ctx, owner, repo, version, nil)
}

// installWithVersionLock installs one tool version while holding its stable
// sibling lock. Callers that immediately execute the installed binary can
// provide afterInstall to keep that execution inside the same critical section.
// This prevents a concurrent installer from replacing an executable while the
// kernel is running it.
func (i *Installer) installWithVersionLock(ctx context.Context, owner, repo, version string, afterInstall func(string) error) (string, error) {
	if err := i.requireFrozenEntry(owner, repo, version); err != nil {
		return "", err
	}

	// The complete check/extract/replace transaction for one installed version
	// must be exclusive across Atmos processes. The stable sibling lock survives
	// the atomic replacements performed by the extractor.
	versionDir := filepath.Join(i.GetToolDir(owner, repo), version)
	if err := os.MkdirAll(filepath.Dir(versionDir), defaultMkdirPermissions); err != nil {
		return "", fmt.Errorf("%w: failed to create installation parent directory: %w", ErrFileOperation, err)
	}
	lock := filelock.New(versionDir + ".lock")
	var binaryPath string
	err := lock.WithExclusive(ctx, func() error {
		// Get tool from registry while the target is protected: registry metadata
		// can choose different entrypoints for the same installed version.
		tool, findErr := i.FindTool(owner, repo, version)
		if findErr != nil {
			return findErr
		}
		var installErr error
		binaryPath, installErr = i.installFromTool(ctx, tool, version)
		if installErr != nil {
			return installErr
		}
		if afterInstall != nil {
			return afterInstall(binaryPath)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return binaryPath, nil
}

// Helper to handle the rest of the install logic.
func (i *Installer) installFromTool(ctx context.Context, tool *registry.Tool, version string) (string, error) {
	owner, repo := tool.PackageCoordinates()
	if err := i.requireFrozenEntry(owner, repo, version); err != nil {
		return "", err
	}

	// Set version on tool so extraction functions can use it for template expansion.
	tool.Version = version

	// Apply platform-specific overrides before building the asset URL.
	ApplyPlatformOverrides(tool)

	// Pre-flight platform check: verify the tool supports the current platform.
	// This provides a better user experience than waiting for a 404 error.
	if platformErr := CheckPlatformSupport(tool); platformErr != nil {
		return "", buildPlatformNotSupportedError(platformErr)
	}

	assetURL, err := i.BuildAssetURL(tool, version)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrInvalidToolSpec, err)
	}
	log.Debug("Downloading tool", "owner", tool.RepoOwner, "repo", tool.RepoName, logFieldVersion, version, "url", assetURL)

	downloadResult, err := i.downloadAssetWithVersionFallback(ctx, tool, version, assetURL)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrHTTPRequest, err)
	}
	// Render files[].src and archive paths using the version that actually
	// downloaded. Some tools (e.g. nodejs) publish under a "v"-prefixed path, so a
	// bare "24.18.0" pin resolves to "v24.18.0" via the download fallback; the
	// extracted archive's top-level directory carries the same prefix. The version
	// DIRECTORY on disk still uses the originally requested `version` for
	// .tool-versions / lookup consistency.
	tool.Version = downloadResult.effectiveVersion

	verificationResult, err := i.verifyDownloadedAsset(ctx, tool, version, downloadResult.effectiveURL, downloadResult.assetPath)
	if err != nil {
		_ = os.Remove(downloadResult.assetPath) // #nosec G703 -- assetPath is the installer-created cache file for the downloaded asset.
		return "", err
	}
	// Reject a lock file checksum mismatch before extraction, not after: this must run before
	// extractAndInstall places the binary in the install tree, or a tampered/unexpectedly
	// changed artifact would already be installed by the time the error is returned.
	if err := i.checkLockFileChecksumMismatch(tool, version, verificationResult); err != nil {
		_ = os.Remove(downloadResult.assetPath) // #nosec G703 -- assetPath is the installer-created cache file for the downloaded asset.
		return "", err
	}
	return i.installVerifiedAsset(ctx, tool, version, downloadResult, verificationResult)
}

func (i *Installer) installVerifiedAsset(ctx context.Context, tool *registry.Tool, version string, downloadResult downloadFallbackResult, verificationResult *verification.Result) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	marker, err := i.beginLockRecord(tool, version, verificationResult)
	if err != nil {
		return "", err
	}
	owner, repo := tool.PackageCoordinates()
	artifact := i.artifactMarker(owner, repo, version)
	if err := createPendingMarker(artifact); err != nil {
		return "", err
	}
	binaryPath, err := i.extractAndInstall(tool, downloadResult.assetPath, version)
	if err != nil {
		// A failed extraction may have overwritten an existing binary. Keep the marker until repair succeeds.
		return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
	}
	if err := os.Chmod(binaryPath, defaultMkdirPermissions); err != nil {
		return "", fmt.Errorf("%w: failed to make binary executable: %w", ErrFileOperation, err)
	}
	// Set mod time to now so install date reflects installation, not archive timestamp
	now := time.Now()
	_ = os.Chtimes(binaryPath, now, now)
	if err := i.updateLockFile(ctx, tool, version, downloadResult.effectiveURL, verificationResult); err != nil {
		return "", err
	}
	if err := i.RememberInstalledIdentity(version); err != nil {
		return "", err
	}
	if err := finishLockRecord(marker); err != nil {
		return "", err
	}
	if err := finishLockRecord(artifact); err != nil {
		return "", err
	}
	return binaryPath, nil
}

// LockTool downloads and verifies the artifact for tool at version and writes/updates its
// toolchain.lock.yaml entry, without extracting a binary into the install tree. Used by
// `atmos toolchain lock` to populate lock entries -- including for tools that aren't
// (yet) installed -- without requiring a full install.
//
// Mirrors installFromTool's download/verify steps exactly (platform overrides, asset URL,
// download-with-fallback, verification) and shares its cleanup-on-verification-failure
// behavior, but stops before extractAndInstall/chmod/chtimes since updateLockFile only
// needs the download and verification results, not a placed binary.
func (i *Installer) LockTool(tool *registry.Tool, version string) error {
	defer perf.Track(nil, "installer.Installer.LockTool")()

	if i.frozenLockFile {
		return errUtils.ErrFrozenLockfile
	}

	ctx := context.Background()
	tool.Version = version

	ApplyPlatformOverrides(tool)

	if platformErr := CheckPlatformSupport(tool); platformErr != nil {
		return buildPlatformNotSupportedError(platformErr)
	}

	assetURL, err := i.BuildAssetURL(tool, version)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrInvalidToolSpec, err)
	}
	log.Debug("Downloading tool for locking", "owner", tool.RepoOwner, "repo", tool.RepoName, logFieldVersion, version, "url", assetURL)

	downloadResult, err := i.downloadAssetWithVersionFallback(ctx, tool, version, assetURL)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrHTTPRequest, err)
	}
	tool.Version = downloadResult.effectiveVersion

	verificationResult, err := i.verifyDownloadedAsset(ctx, tool, version, downloadResult.effectiveURL, downloadResult.assetPath)
	if err != nil {
		_ = os.Remove(downloadResult.assetPath) // #nosec G703 -- assetPath is the installer-created cache file for the downloaded asset.
		return err
	}

	return i.updateLockFile(ctx, tool, version, downloadResult.effectiveURL, verificationResult)
}

func (i *Installer) verifyDownloadedAsset(ctx context.Context, tool *registry.Tool, version, assetURL, assetPath string) (*verification.Result, error) {
	// Attach a GitHub token when available so checksum/signature/SLSA sidecar fetches from
	// GitHub release assets (verification.HTTPDownloader's default is an unauthenticated
	// http.DefaultClient) get the same rate-limit headroom as the asset download itself
	// (downloadToCacheOnce, a few functions away in this package, already does this).
	verifier := verification.Verifier{
		Downloader: verification.HTTPDownloader{
			Client: httpClient.NewGitHubAuthenticatedHTTPClient(github.GetGitHubTokenContext(ctx)),
		},
	}
	result, err := verifier.Verify(ctx, verification.Request{
		Tool:      tool,
		Version:   version,
		AssetURL:  assetURL,
		AssetPath: assetPath,
		Policy:    i.verificationPolicy,
		Runner:    verifierCommandRunner{installer: i, policy: i.verificationPolicy},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to verify downloaded asset: %w", err)
	}
	if err := i.prepareLockChecksum(tool, version, assetPath, result); err != nil {
		return nil, err
	}
	return result, nil
}

type verifierCommandRunner struct {
	installer *Installer
	policy    verification.Policy
}

func (r verifierCommandRunner) Run(ctx context.Context, name string, args ...string) error {
	defer perf.Track(nil, "installer.verifierCommandRunner.Run")()

	legacyVersion := legacyVerifierVersion(name, args)
	// Do not route legacy certificate/signature verification through a
	// user- or Atmos-provided Cosign v3 found on PATH: v3 deprecated this path
	// and its Rekor client can reject valid legacy evidence. Bootstrap the
	// compatible v2 verifier below instead.
	if path, err := exec.LookPath(name); err == nil && legacyVersion == "" {
		return runVerifierCommand(ctx, path, args...)
	}
	if r.policy.VerifierInstall != verification.VerifierInstallAuto {
		return verification.ExecRunner{}.Run(ctx, name, args...)
	}
	owner, repo, ok := verifierTool(name)
	if !ok {
		return verification.ExecRunner{}.Run(ctx, name, args...)
	}
	bootstrap := *r.installer
	bootstrap.verificationPolicy = verification.Policy{
		Checksums:       verification.PolicyWhenAvailable,
		Signatures:      verification.PolicyDisabled, // Avoid circularity: verifying cosign's signature would itself need cosign.
		VerifierInstall: verification.VerifierInstallPathOnly,
	}
	version := legacyVersion
	if version == "" {
		version, err := bootstrap.resolveVerifierInstallVersion(owner, repo)
		if err != nil {
			return fmt.Errorf("%w: resolve verifier %s version: %w", verification.ErrVerifierCommandRequired, name, err)
		}
		return r.runBootstrapVerifier(ctx, &verifierBootstrapRequest{name: name, version: version, owner: owner, repo: repo, installer: bootstrap, args: args})
	}
	return r.runBootstrapVerifier(ctx, &verifierBootstrapRequest{name: name, version: version, owner: owner, repo: repo, installer: bootstrap, args: args})
}

type verifierBootstrapRequest struct {
	name      string
	version   string
	owner     string
	repo      string
	installer Installer
	args      []string
}

func (r verifierCommandRunner) runBootstrapVerifier(ctx context.Context, request *verifierBootstrapRequest) error {
	// Keep installation, trust repair, and invocation under the verifier's
	// version lock. A separate worker may otherwise reinstall this same binary
	// between Install returning and exec starting, which Linux rejects with
	// ETXTBSY when the first process is already running it.
	var runErr error
	_, err := request.installer.installWithVersionLock(ctx, request.owner, request.repo, request.version, func(binaryPath string) error {
		runCtx, cancel := boundedVerifierContext(ctx)
		defer cancel()
		runErr = runTrustedVerifier(binaryPath, r.policy, func() error {
			return runVerifierCommand(runCtx, binaryPath, request.args...)
		})
		return runErr
	})
	if err != nil {
		if runErr != nil {
			return runErr
		}
		return fmt.Errorf("%w: install verifier %s: %w", verification.ErrVerifierCommandRequired, request.name, err)
	}
	return nil
}

// legacyVerifierVersion returns a compatible bootstrap version only for
// signature formats that Cosign v3 has deprecated. The flags are intentionally
// detected by shape, not URL: Atmos materializes remote sidecars before
// running Cosign, so their values are local paths by this point.
func legacyVerifierVersion(name string, args []string) string {
	if name != "cosign" {
		return ""
	}
	var certificate, signature bool
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--certificate":
			certificate = true
		case "--signature":
			signature = true
		}
	}
	if certificate && signature {
		return legacyCosignVerifierVersion
	}
	return ""
}

// trustVerifierBinaryFunc indirects trustVerifierBinary so tests can observe
// and override the platform-specific trust step without depending on
// darwin-only behavior.
var trustVerifierBinaryFunc = trustVerifierBinary

// The caller holds the installed version's lock for the full verifier lifecycle.
// Trust repair is performed at most once per installed binary: repeatedly
// re-signing a shared executable makes macOS re-evaluate it and can itself
// interrupt a running verifier.
func runTrustedVerifier(binaryPath string, policy verification.Policy, run func() error) error {
	trustMarkerPath := binaryPath + ".trusted"
	if policy.VerifierTrust != verification.VerifierTrustDisabled && !fileExists(trustMarkerPath) {
		if trustErr := trustVerifierBinaryFunc(binaryPath); trustErr != nil {
			log.Warn("Could not mark downloaded verifier binary as locally trusted; the next command may fail",
				"path", binaryPath, "error", trustErr)
		} else if markerErr := os.WriteFile(trustMarkerPath, nil, defaultFileWritePermissions); markerErr != nil {
			log.Warn("Could not record local verifier trust state; it will be retried before the next command",
				"path", binaryPath, "error", markerErr)
		}
	}
	return run()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (i *Installer) resolveVerifierInstallVersion(owner, repo string) (string, error) {
	var lookupErrs []error

	if i.useConfiguredReg {
		latest, err := latestVerifierVersion(i.configuredReg, owner, repo, "configured registry")
		if latest != "" {
			return latest, nil
		}
		if err != nil {
			lookupErrs = append(lookupErrs, err)
		}
	}

	latest, err := latestVerifierVersion(i.aquaRegistry(), owner, repo, "aqua registry")
	if latest != "" {
		return latest, nil
	}
	if err != nil {
		lookupErrs = append(lookupErrs, err)
	}

	if version, ok := fallbackVerifierInstallVersion(owner, repo); ok && len(lookupErrs) > 0 {
		log.Debug(
			"Using fallback verifier bootstrap version after latest lookup failure",
			logFieldOwner, owner,
			logFieldRepo, repo,
			logFieldVersion, version,
			"lookup_errors", errors.Join(lookupErrs...),
		)
		return version, nil
	}

	return "", verifierVersionUnavailableError(owner, repo, lookupErrs)
}

func fallbackVerifierInstallVersion(owner, repo string) (string, bool) {
	if owner == "sigstore" && repo == "cosign" {
		return defaultCosignVerifierVersion, true
	}
	return "", false
}

func (i *Installer) aquaRegistry() registry.ToolRegistry {
	if i.registryFactory == nil {
		return nil
	}
	return i.registryFactory.NewAquaRegistry()
}

func latestVerifierVersion(reg registry.ToolRegistry, owner, repo, source string) (string, error) {
	if reg == nil {
		return "", nil
	}
	latest, err := reg.GetLatestVersion(owner, repo)
	if err != nil {
		return "", fmt.Errorf("%s latest version lookup failed: %w", source, err)
	}
	return latest, nil
}

func verifierVersionUnavailableError(owner, repo string, lookupErrs []error) error {
	if len(lookupErrs) > 0 {
		return fmt.Errorf("%w: %s/%s: %w", ErrVerifierVersionUnavailable, owner, repo, errors.Join(lookupErrs...))
	}
	return fmt.Errorf("%w: %s/%s", ErrVerifierVersionUnavailable, owner, repo)
}

// boundedVerifierContext returns ctx unchanged when it already carries a
// deadline (the caller owns that timeout). Otherwise it derives a context
// bounded by verifierSubprocessTimeout so a hung verifier subprocess cannot
// hold the caller's install-version lock forever. Callers must invoke the
// returned cancel func once the subprocess completes.
func boundedVerifierContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, verifierSubprocessTimeout)
}

func runVerifierCommand(ctx context.Context, path string, args ...string) error {
	// #nosec G204,G702 -- verifier path is discovered via PATH or installed by the toolchain.
	cmd := exec.CommandContext(ctx, path, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s %v: %w\n%s", verification.ErrSignatureFailed, path, args, err, string(output))
	}
	return nil
}

func verifierTool(name string) (owner, repo string, ok bool) {
	switch name {
	case "cosign":
		return "sigstore", "cosign", true
	case "slsa-verifier":
		return "slsa-framework", "slsa-verifier", true
	case "gh":
		return "cli", "cli", true
	case "minisign":
		return "jedisct1", "minisign", true
	default:
		return "", "", false
	}
}

// FindTool searches for a tool in the registry.
func (i *Installer) FindTool(owner, repo, version string) (*registry.Tool, error) {
	defer perf.Track(nil, "installer.FindTool")()

	log.Debug("Finding tool in registries",
		logFieldOwner, owner,
		logFieldRepo, repo,
		logFieldVersion, version,
		"useConfiguredReg", i.useConfiguredReg,
		"hasConfiguredReg", i.configuredReg != nil,
		"builtinRegistryCount", len(i.registries))

	if i.selectedBackend != nil && i.selectedID == owner+"/"+repo {
		tool, err := i.selectedBackend.GetToolWithVersion(owner, repo, version)
		if err != nil {
			return nil, err
		}
		clone := *tool
		if !strings.Contains(repo, "/") {
			clone.RepoOwner, clone.RepoName = owner, repo
		}
		clone.BindAquaPackage(i.selectedID)
		if i.selectedRegistry != "" {
			clone.Registry = i.selectedRegistry
		}
		return &clone, nil
	}
	// Use configured registries from atmos.yaml if available.
	if i.useConfiguredReg && i.configuredReg != nil {
		tool, err := i.configuredReg.GetToolWithVersion(owner, repo, version)
		if err == nil {
			clone := *tool
			clone.RepoOwner, clone.RepoName = owner, repo
			return &clone, nil
		}
		if !errors.Is(err, registry.ErrToolNotFound) {
			return nil, err
		}
	}

	// Fallback: Search through builtin registries.
	if tool, found := i.findToolInBuiltinRegistries(owner, repo, version); found {
		return tool, nil
	}

	// Tool not found, return error with context.
	registryNames := make([]string, len(i.registries))
	copy(registryNames, i.registries)

	return nil, errUtils.Build(errUtils.ErrToolNotInRegistry).
		WithExplanationf("Tool `%s/%s@%s` was not found in any configured registry. "+
			"Atmos searches registries in priority order: Atmos registry → Aqua registry → custom registries.", owner, repo, version).
		WithHint("Run `atmos toolchain registry search` to browse available tools").
		WithHint("Verify network connectivity to registries").
		WithHint("Check registry configuration in `atmos.yaml`").
		WithContext("tool", fmt.Sprintf("%s/%s@%s", owner, repo, version)).
		WithContext("registries_searched", strings.Join(registryNames, ", ")).
		WithExitCode(2).
		Err()
}

// findToolInBuiltinRegistries searches through builtin registries.
func (i *Installer) findToolInBuiltinRegistries(owner, repo, version string) (*registry.Tool, bool) {
	log.Debug("Falling back to builtin registries", "count", len(i.registries))
	for _, reg := range i.registries {
		log.Debug("Searching builtin registry", "registry", reg)
		tool, err := i.searchRegistry(reg, owner, repo, version)
		if err == nil {
			log.Debug("Tool found in builtin registry", "registry", reg)
			return tool, true
		}
		log.Debug("Tool not found in builtin registry", "registry", reg, "error", err)
	}
	return nil, false
}

// searchRegistry searches a specific registry for a tool.
// Version is required to apply version-specific overrides from the registry.
func (i *Installer) searchRegistry(reg, owner, repo, version string) (*registry.Tool, error) {
	// Try to fetch from Aqua registry for remote registries.
	if strings.HasPrefix(reg, "http") {
		// Use the injected registry factory.
		if i.registryFactory == nil {
			return nil, fmt.Errorf("%w: registry factory not configured", ErrInvalidToolSpec)
		}
		ar := i.registryFactory.NewAquaRegistry()
		if ar == nil {
			return nil, fmt.Errorf("%w: failed to create Aqua registry", ErrInvalidToolSpec)
		}
		tool, err := ar.GetToolWithVersion(owner, repo, version)
		if err != nil {
			return nil, err
		}
		// Ensure RepoOwner and RepoName are set correctly.
		tool.RepoOwner = owner
		tool.RepoName = repo
		return tool, nil
	}

	// Try local registry.
	return i.searchLocalRegistry(reg, owner, repo)
}

// searchLocalRegistry searches a local registry for a tool.
func (i *Installer) searchLocalRegistry(registryPath, owner, repo string) (*registry.Tool, error) {
	toolFile := filepath.Join(registryPath, owner, repo+".yaml")
	if _, err := os.Stat(toolFile); os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: tool file not found: %s", ErrToolNotFound, toolFile)
	}

	return i.loadToolFile(toolFile)
}

// loadToolFile loads a tool YAML file.
func (i *Installer) loadToolFile(filePath string) (*registry.Tool, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	var registryFile struct {
		Packages []registry.Tool `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &registryFile); err != nil {
		return nil, err
	}

	// Return the first tool (assuming single tool per file)
	if len(registryFile.Packages) > 0 {
		return &registryFile.Packages[0], nil
	}

	return nil, fmt.Errorf("%w: no tools found in %s", ErrToolNotFound, filePath)
}

// ResolveInstalledIdentity looks up a declaration without reading remote registries.
func (i *Installer) ResolveInstalledIdentity(name, version string) (string, string, error) {
	defer perf.Track(nil, "installer.Installer.ResolveInstalledIdentity")()
	record, err := i.ResolveInstalledVersion(name, version)
	return record.Owner, record.Repo, err
}

// ResolveInstalledVersion keeps a selector's concrete latest pin with its package coordinates.
func (i *Installer) ResolveInstalledVersion(name, version string) (InstalledToolVersion, error) {
	defer perf.Track(nil, "installer.Installer.ResolveInstalledVersion")()
	resolver, ok := i.resolver.(*DefaultToolResolver)
	if !ok {
		return InstalledToolVersion{}, registry.ErrCatalogUnavailableOffline
	}
	if version == latestSelector {
		if record := i.InstalledLatestVersion(name); record != nil {
			return *record, nil
		}
	}
	selection, err := resolver.selectTool(name, version, true)
	if errors.Is(err, registry.ErrCatalogUnavailableOffline) {
		if owner, repo, ok := i.readInstalledIdentity(name, version); ok {
			return InstalledToolVersion{owner, repo, version}, nil
		}
	}
	return InstalledToolVersion{selection.owner, selection.repo, version}, err
}

// BindToolSpec retains a selected backend for subsequent inspection or installation.
//
//revive:disable-next-line:function-result-limit These public results preserve the calling contract for toolchain consumers.
func (i *Installer) BindToolSpec(name, version string) (*Installer, string, string, error) {
	defer perf.Track(nil, "installer.Installer.BindToolSpec")()
	resolver, ok := i.resolver.(*DefaultToolResolver)
	if !ok || name == "" {
		owner, repo, err := i.ParseToolSpecWithVersion(name, version)
		return i, owner, repo, err
	}
	selection, err := resolver.selectTool(name, version, false)
	owner, repo, source := selection.owner, selection.repo, selection.source
	if err != nil {
		return i, owner, repo, err
	}
	bound, err := i.BindCandidate(ToolCandidate{Owner: owner, Repo: repo, source: source, cfg: resolver.AtmosConfig, spec: name})
	if err != nil {
		return nil, "", "", err
	}
	return bound, owner, repo, nil
}

// LatestTool resolves the release through the selected registry, then rechecks the exact version's backend bounds.
//
//revive:disable-next-line:function-result-limit These public results preserve the calling contract for toolchain consumers.
func (i *Installer) LatestTool(owner, repo string) (*Installer, string, string, string, error) {
	defer perf.Track(nil, "installer.Installer.LatestTool")()
	source := i.selectedBackend
	if source == nil {
		source = i.configuredReg
	}
	if source == nil {
		source = i.aquaRegistry()
	}
	if source == nil {
		return nil, "", "", "", registry.ErrRegistryNotRegistered
	}
	v, err := source.GetLatestVersion(owner, repo)
	// Inline recipe catalogs delegate release discovery to the historical Aqua/GitHub resolver.
	// Backend-qualified requests retain their selected source, including its version-query errors.
	if i.selectedBackend == nil && i.configuredReg != nil && errors.Is(err, registry.ErrVersionQueryUnsupported) {
		if upstream := i.aquaRegistry(); upstream != nil {
			v, err = upstream.GetLatestVersion(owner, repo)
		}
	}
	if err != nil {
		return nil, "", "", "", err
	}
	if i.selectedSpec == "" {
		return i, owner, repo, v, nil
	}
	bound, o, r, err := i.BindToolSpec(i.selectedSpec, v)
	return bound, o, r, v, err
}

// Frozen reports whether this installer requires an exact locked artifact.
func (i *Installer) Frozen() bool {
	defer perf.Track(nil, "installer.Installer.Frozen")()
	return i.frozenLockFile
}

// ParseToolSpec parses a tool specification (owner/repo or just repo).
func (i *Installer) ParseToolSpec(tool string) (string, string, error) {
	defer perf.Track(nil, "installer.Installer.ParseToolSpec")()
	return i.ParseToolSpecWithVersion(tool, "")
}

func (i *Installer) ParseToolSpecWithVersion(tool, version string) (string, string, error) {
	defer perf.Track(nil, "installer.ParseToolSpec")()
	if tool != "" && (strings.HasPrefix(tool, "aqua:") || strings.HasPrefix(tool, "mise:") || !strings.Contains(tool, "/")) {
		if r, ok := i.resolver.(*DefaultToolResolver); ok {
			return r.ResolveVersion(tool, version)
		}
		if registry.IsNamedMiseLocator(tool) {
			return i.resolver.Resolve(tool)
		}
	}

	if tool == "" {
		return "", "", fmt.Errorf("%w: empty tool specification", ErrInvalidToolSpec)
	}

	parts := strings.Split(tool, "/")
	if len(parts) == 2 {
		return parts[0], parts[1], nil
	} else if len(parts) == 1 {
		return i.resolver.Resolve(parts[0])
	}
	return "", "", fmt.Errorf("%w: invalid tool specification: %s", ErrInvalidToolSpec, tool)
}

// extractAndInstall extracts the binary from the asset and installs it.
func (i *Installer) extractAndInstall(tool *registry.Tool, assetPath, version string) (string, error) {
	// Create version-specific directory
	owner, repo := tool.PackageCoordinates()
	versionDir := filepath.Join(i.GetToolDir(owner, repo), version)
	// Track whether the version dir pre-existed so a failed install of a fresh
	// version cleans up after itself (no orphaned partial install that would fool
	// FindBinaryPath), without clobbering a previously installed good copy.
	preExisting := dirExists(versionDir)
	if err := os.MkdirAll(versionDir, defaultMkdirPermissions); err != nil {
		return "", fmt.Errorf("%w: failed to create version directory: %w", ErrFileOperation, err)
	}

	// Determine the binary name using shared resolution logic.
	binaryName := resolveBinaryName(tool)

	// Ensure Windows executables have .exe extension.
	binaryName = EnsureWindowsExeExtension(binaryName)

	binaryPath := filepath.Join(versionDir, binaryName)

	// For now, just copy the file (simplified extraction)
	if err := i.simpleExtract(assetPath, binaryPath, tool); err != nil {
		if !preExisting {
			// Remove the partial install so a subsequent run does not treat the
			// orphaned binary as "installed".
			_ = os.RemoveAll(versionDir) // #nosec G703 -- versionDir is the installer-created version directory.
		}
		return "", fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
	}

	// A flat install writes the primary binary at binaryPath; a onedir install
	// writes only the .pkg tree + manifest (never binaryPath). So if the binary
	// is at binaryPath, this install is flat: clear any stale onedir artifacts
	// from a prior same-version onedir install, which would otherwise shadow the
	// freshly installed flat binary through readOnedirManifest below.
	if info, err := os.Stat(binaryPath); err == nil && !info.IsDir() {
		if err := finalizeFlatInstall(versionDir); err != nil {
			return "", err
		}
	}

	// Onedir (multi-file) installs record the real entrypoint path in a sidecar
	// manifest instead of exposing a root symlink (Atmos creates no symlinks of
	// its own; see onedir.go). Resolve the primary here so the caller (chmod,
	// mtime, lock file) targets the file that was actually installed. Flat
	// installs are unaffected: with no manifest present, binaryPath is returned.
	if path, ok := resolveManifestEntrypoint(versionDir, ""); ok {
		return path, nil
	}

	return binaryPath, nil
}

// GetBinDir returns the binary installation directory.
func (i *Installer) GetBinDir() string {
	defer perf.Track(nil, "installer.Installer.GetBinDir")()

	return i.binDir
}

// GetToolDir returns the install directory for a two- or three-segment recipe ID.
// Keep subpackages at the same directory depth as existing tools so enumeration
// cannot mistake a sibling package for an installed version.
func (i *Installer) GetToolDir(owner, repo string) string {
	defer perf.Track(nil, "installer.Installer.GetToolDir")()
	return filepath.Join(i.binDir, owner, strings.ReplaceAll(repo, "/", "%2F"))
}

// GetBinaryPath returns the path to a specific version of a binary.
// If binaryName is provided and non-empty, it names the desired entrypoint;
// otherwise the tool's primary entrypoint is used. Onedir (multi-file) installs
// resolve the entrypoint's real (nested) path through the sidecar manifest;
// flat installs fall back to the version-dir root, auto-detecting an executable
// or using the repo name.
func (i *Installer) GetBinaryPath(owner, repo, version, binaryName string) string {
	defer perf.Track(nil, "installer.Installer.GetBinaryPath")()

	versionDir := filepath.Join(i.GetToolDir(owner, repo), version)

	// Onedir installs record each entrypoint's real path in a sidecar manifest
	// instead of exposing a root symlink (Atmos creates no symlinks of its own;
	// see onedir.go). Resolve through it first — an explicit name maps to its
	// manifest entry, an empty name to the primary — since the entrypoint lives
	// nested inside the preserved .pkg tree, not at the version-dir root.
	if path, ok := resolveManifestEntrypoint(versionDir, binaryName); ok {
		return path
	}

	// If binary name is explicitly provided, use it directly (flat layout).
	if binaryName != "" {
		return filepath.Join(versionDir, binaryName)
	}

	// Flat packages can ship several programs. Prefer the repository's own
	// executable before considering differently named commands such as tofu.
	primary := filepath.Join(versionDir, EnsureWindowsExeExtension(filepath.Base(repo)))
	if found, err := exec.LookPath(primary); err == nil && found == primary {
		return primary
	}

	// Try to find the actual binary in the version directory.
	// Some tools have different binary names than the repo name (e.g., opentofu -> tofu).
	entries, err := os.ReadDir(versionDir)
	if err == nil && len(entries) > 0 {
		// Look for an executable file.
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			entryPath := filepath.Join(versionDir, entry.Name())
			info, err := os.Stat(entryPath)
			if err != nil {
				continue
			}
			// On Unix, check executable permission bits.
			// On Windows, check for .exe extension (permission bits don't apply).
			isExec := info.Mode()&executablePermissionMask != 0
			if runtime.GOOS == "windows" {
				isExec = strings.HasSuffix(strings.ToLower(entry.Name()), windowsExeExt)
			}
			if isExec {
				// Found an executable.
				return entryPath
			}
		}
	}

	// Fallback: use repo name as binary name.
	return filepath.Join(versionDir, repo)
}

// GetBinaryPaths returns every installed entrypoint path for a version. A onedir
// (multi-file) package exposes multiple commands that may live in different
// directories inside the preserved .pkg tree, so all of them are returned (for
// example so callers can add each command's directory to PATH). It returns nil
// for a flat install (no manifest); callers should fall back to GetBinaryPath.
func (i *Installer) GetBinaryPaths(owner, repo, version string) []string {
	defer perf.Track(nil, "installer.Installer.GetBinaryPaths")()

	if version == latestSelector {
		if actual, err := i.ReadLatestFile(owner, repo); err == nil {
			version = actual
		}
	}

	versionDir := filepath.Join(i.GetToolDir(owner, repo), version)
	manifest, ok := readOnedirManifest(versionDir)
	if !ok || len(manifest.Entrypoints) == 0 {
		return nil
	}

	paths := make([]string, 0, len(manifest.Entrypoints))
	for _, rel := range manifest.Entrypoints {
		paths = append(paths, filepath.Join(versionDir, rel))
	}
	sort.Strings(paths)
	return paths
}

// Uninstall removes a previously installed tool.
func (i *Installer) Uninstall(owner, repo, version string) error {
	defer perf.Track(nil, "toolchain.Installer.Uninstall")()

	if version == latestSelector {
		actualVersion, err := i.ReadLatestFile(owner, repo)
		if err != nil {
			return fmt.Errorf("%w: tool %s/%s@%s is not installed", ErrToolNotFound, owner, repo, version)
		}
		version = actualVersion
	}

	if !filepath.IsLocal(version) || version == "." || strings.ContainsAny(version, `/\`) || !registry.ValidAquaPackageID(owner+"/"+repo) {
		return fmt.Errorf("%w: %s/%s@%s", ErrInvalidToolSpec, owner, repo, version)
	}
	versionDir := filepath.Join(i.GetToolDir(owner, repo), version)
	if err := os.MkdirAll(filepath.Dir(versionDir), defaultMkdirPermissions); err != nil {
		return fmt.Errorf("%w: failed to create uninstall parent directory: %w", ErrFileOperation, err)
	}
	lock := filelock.New(versionDir + ".lock")
	return lock.WithExclusive(context.Background(), func() error {
		binaryDir, err := i.removableVersionDir(owner, repo, version)
		if err != nil {
			return err
		}
		if err := os.RemoveAll(binaryDir); err != nil {
			return fmt.Errorf("%w: failed to remove %s: %w", ErrFileOperation, binaryDir, err)
		}
		if i.lockFilePath != "" {
			if err := finishLockRecord(i.pendingLockMarker(owner, repo, version)); err != nil {
				return err
			}
		}
		if err := finishLockRecord(i.artifactMarker(owner, repo, version)); err != nil {
			return err
		}

		for parentDir := filepath.Dir(binaryDir); parentDir != i.binDir && parentDir != "."; parentDir = filepath.Dir(parentDir) {
			if os.Remove(parentDir) != nil {
				break
			}
		}

		log.Debug("Successfully uninstalled tool", logFieldOwner, owner, logFieldRepo, repo, "version", version)
		//nolint:nilerr // Parent-directory cleanup is deliberately best-effort after uninstall succeeds.
		return nil
	})
}

// removableVersionDir also recognizes interrupted versions that execution must reject.
func (i *Installer) removableVersionDir(owner, repo, version string) (string, error) {
	if err := i.checkPendingLock(owner, repo, version); err != nil {
		if errors.Is(err, ErrToolNotFound) {
			return filepath.Join(i.GetToolDir(owner, repo), version), nil
		}
		return "", err
	}
	path, err := i.FindBinaryPath(owner, repo, version)
	if err != nil {
		return "", err
	}
	return versionDirFromBinaryPath(i.binDir, path), nil
}

// FindBinaryPath searches for a binary with the given owner, repo, and version.
// The binaryName parameter is optional - pass empty string to auto-detect.
func (i *Installer) FindBinaryPath(owner, repo, version string, binaryName ...string) (string, error) {
	defer perf.Track(nil, "toolchain.installBinaryFromGitHub")()

	return i.FindBinaryPathContext(context.Background(), owner, repo, version, binaryName...)
}

// FindBinaryPathContext locates an executable and honors cancellation while reading the latest pointer.
func (i *Installer) FindBinaryPathContext(ctx context.Context, owner, repo, version string, binaryName ...string) (string, error) {
	defer perf.Track(nil, "installer.Installer.FindBinaryPathContext")()
	path, _, err := i.installedBinary(ctx, owner, repo, version, binaryName...)
	return path, err
}

func (i *Installer) installedBinary(ctx context.Context, owner, repo, version string, binaryName ...string) (string, InstalledToolVersion, error) {
	if version == latestSelector {
		if record := i.InstalledLatestVersion(i.selectedSpec); record != nil {
			owner, repo, version = record.Owner, record.Repo, record.Version
		}
	}
	if err := i.requireFrozenEntry(owner, repo, version); err != nil {
		return "", InstalledToolVersion{}, err
	}

	// Handle "latest" keyword
	if version == latestSelector {
		actualVersion, err := i.readLatestFile(ctx, owner, repo)
		if err != nil {
			return "", InstalledToolVersion{}, fmt.Errorf("%w: failed to read latest version for %s/%s: %w", ErrFileOperation, owner, repo, err)
		}
		version = actualVersion
	}

	if err := i.checkPendingLock(owner, repo, version); err != nil {
		return "", InstalledToolVersion{}, err
	}
	path, err := i.findInstalledBinary(owner, repo, version, binaryName...)
	return path, InstalledToolVersion{owner, repo, version}, err
}

func (i *Installer) findInstalledBinary(owner, repo, version string, binaryName ...string) (string, error) {
	// Extract binary name from variadic parameter.
	name := ""
	if len(binaryName) > 0 && binaryName[0] != "" {
		name = binaryName[0]
	}

	// Try the expected path first (binDir/owner/repo/version/binaryName)
	expectedPath := i.GetBinaryPath(owner, repo, version, name)
	if _, err := os.Stat(expectedPath); err == nil {
		return expectedPath, nil
	}

	// Aqua subpackages have always used their own package-specific directory.
	if strings.Contains(repo, "/") {
		return "", fmt.Errorf("%w: binary not found at %s", ErrToolNotFound, expectedPath)
	}
	// Try the alternative path structure (binDir/version/binaryName) that was used in some installations
	// Determine the binary name (use repo name as default if not provided)
	fallbackName := repo
	if name != "" {
		fallbackName = name
	}

	alternativePath := filepath.Join(i.binDir, version, fallbackName)
	if _, err := os.Stat(alternativePath); err == nil {
		return alternativePath, nil
	}

	// If neither path exists, return an error
	return "", fmt.Errorf("%w: binary not found at expected paths: %s or %s", ErrToolNotFound, expectedPath, alternativePath)
}
