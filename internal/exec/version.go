package exec

import (
	"context"
	"crypto/fips140"
	_ "embed"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"

	errUtils "github.com/cloudposse/atmos/errors"
	tuiUtils "github.com/cloudposse/atmos/internal/tui/utils"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/installer"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/upgrade"
	u "github.com/cloudposse/atmos/pkg/utils"

	"github.com/cloudposse/atmos/pkg/version"
)

//go:embed examples/version_format.md
var versionFormatExample string

type versionExec struct {
	atmosConfig                               *schema.AtmosConfiguration
	printStyledText                           func(string) error
	getLatestGitHubRepoRelease                func() (string, error)
	printMessage                              func(string)
	printMessageToUpgradeToAtmosLatestRelease func(string)
	loadCacheConfig                           func() (cfg.CacheConfig, error)
	shouldCheckForUpdates                     func(lastChecked int64, frequency string) bool
}

func NewVersionExec(atmosConfig *schema.AtmosConfiguration) *versionExec {
	defer perf.Track(atmosConfig, "exec.NewVersionExec")()

	return &versionExec{
		atmosConfig:     atmosConfig,
		printStyledText: tuiUtils.PrintStyledText,
		getLatestGitHubRepoRelease: func() (string, error) {
			return u.GetLatestGitHubRepoRelease("cloudposse", "atmos")
		},
		printMessage: func(s string) { _ = data.Writeln(s) },
		printMessageToUpgradeToAtmosLatestRelease: func(latestVersion string) {
			root := ""
			if atmosConfig != nil {
				root = atmosConfig.Toolchain.InstallPath
				if root != "" && !filepath.IsAbs(root) {
					root = filepath.Join(atmosConfig.BasePathAbsolute, root)
				}
			}
			installation := installer.Detect(context.Background(), installer.WithNativeRoots(root))
			upgrade.PrintNotice(version.Version, latestVersion, installation.UpgradeHint(latestVersion))
		},
		loadCacheConfig:       cfg.LoadCache,
		shouldCheckForUpdates: cfg.ShouldCheckForUpdates,
	}
}

func (v versionExec) Execute(checkFlag bool, format string) error {
	defer perf.Track(nil, "exec.Execute")()

	if format != "" {
		return v.displayVersionInFormat(checkFlag, format)
	}
	// Print a styled Atmos logo to the terminal.
	v.printMessage("")
	err := v.printStyledText("ATMOS")
	if err != nil {
		return errUtils.Build(errUtils.ErrVersionDisplayFailed).
			WithHint("Try using --format json for machine-readable output").
			WithContext("error", err.Error()).
			Err()
	}

	atmosIcon := "\U0001F47D"

	v.printMessage(fmt.Sprintf("%s Atmos %s on %s/%s", atmosIcon, version.Version, runtime.GOOS, runtime.GOARCH))
	v.printMessage("")

	if checkFlag {
		v.checkRelease()
		return nil
	}

	if updatedVersion, ok := v.GetLatestVersion(false); ok {
		v.printMessageToUpgradeToAtmosLatestRelease(updatedVersion)
	}
	return nil
}

type Version struct {
	Capabilities  map[string]bool `json:"capabilities,omitempty" yaml:"-"`
	Version       string          `json:"version" yaml:"version"`
	OS            string          `json:"os" yaml:"os"`
	Arch          string          `json:"arch" yaml:"arch"`
	FIPS          bool            `json:"fips" yaml:"fips"`
	UpdateVersion string          `json:"update_version,omitempty" yaml:"update_version,omitempty"`
}

// isFIPSBuild reports whether FIPS 140-3 mode is actively enforced in this
// running process right now (see docs/prd/fips-140-mode.md). It delegates to
// crypto/fips140.Enabled(). GOFIPS140 at build time (linking Go's native
// FIPS 140-3 crypto module) sets the default, but GODEBUG=fips140=on can
// enable FIPS mode at runtime even on a binary built without GOFIPS140, and
// GODEBUG=fips140=off can disable a GOFIPS140-enabled binary's default — this
// function reflects whichever wins. This reflects FIPS 140-3 mode being
// active, not a CMVP compliance certification.
func isFIPSBuild() bool {
	return fips140.Enabled()
}

func (v versionExec) isCheckVersionEnabled(forceCheck bool) bool {
	if forceCheck {
		// If force checking is enabled, always return true.
		return true
	}

	// If version checking is disabled in the configuration, do nothing.
	if !v.atmosConfig.Version.Check.Enabled {
		return false
	}

	// Load the cache.
	cacheCfg, err := v.loadCacheConfig()
	if err != nil {
		enrichedErr := errUtils.Build(errUtils.ErrVersionCacheLoadFailed).
			WithHint("Cache file may be corrupted or inaccessible").
			WithContext("operation", "load_cache").
			Err()
		log.Warn("Could not load cache", "error", enrichedErr)
		return false
	}

	// Determine if it's time to check for updates based on frequency and last_checked.
	if !v.shouldCheckForUpdates(cacheCfg.LastChecked, v.atmosConfig.Version.Check.Frequency) {
		// Not due for another check yet, so return without printing anything.
		return false
	}

	return true
}

func (v versionExec) GetLatestVersion(forceCheck bool) (string, bool) {
	defer perf.Track(nil, "exec.GetLatestVersion")()

	if !v.isCheckVersionEnabled(forceCheck) {
		return "", false
	}
	// Get the latest Atmos release from GitHub.
	latestReleaseTag, err := v.getLatestGitHubRepoRelease()
	if err != nil {
		enrichedErr := errUtils.Build(errUtils.ErrVersionGitHubAPIFailed).
			WithHint("Check your internet connection").
			WithHint("Verify GitHub is accessible from your network").
			WithHint("GitHub API may be rate-limited (60 requests/hour without auth)").
			WithContext("operation", "fetch_latest_release").
			Err()
		log.Warn("Failed to retrieve latest Atmos release info", "error", enrichedErr)
		return "", false
	}

	if latestReleaseTag == "" {
		enrichedErr := errUtils.Build(errUtils.ErrVersionCheckFailed).
			WithHint("GitHub API returned empty release information").
			WithContext("operation", "parse_release_tag").
			Err()
		log.Warn("No release information available", "error", enrichedErr)
		return "", false
	}

	// Compare semantically (accepting a "v" prefix) so a newer build or prerelease is never
	// told to "update" to an older release.
	return upgrade.NewerRelease(version.Version, latestReleaseTag)
}

func (v versionExec) displayVersionInFormat(forceCheck bool, format string) error {
	version := Version{
		Capabilities: version.HostCapabilities(),
		Version:      version.Version,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		FIPS:         isFIPSBuild(),
	}
	if v, ok := v.GetLatestVersion(forceCheck); ok {
		version.UpdateVersion = strings.TrimPrefix(v, "v")
	}
	switch format {
	case "json":
		if err := tuiUtils.WriteJSON(version); err != nil {
			return errUtils.Build(errUtils.ErrVersionDisplayFailed).
				WithHint("Check if stdout is writable").
				WithContext("format", "json").
				Err()
		}
		return nil
	case "yaml":
		if err := tuiUtils.WriteYAML(version); err != nil {
			return errUtils.Build(errUtils.ErrVersionDisplayFailed).
				WithHint("Check if stdout is writable").
				WithContext("format", "yaml").
				Err()
		}
		return nil
	default:
		return errUtils.Build(errUtils.ErrVersionFormatInvalid).
			WithExplanationf("The format '%s' is not supported for version output", format).
			WithExample(versionFormatExample).
			WithHint("Use --format json for JSON output").
			WithHint("Use --format yaml for YAML output").
			WithContext("format", format).
			WithExitCode(2). // Usage error
			Err()
	}
}

func (v versionExec) checkRelease() {
	// Check for the latest Atmos release on GitHub
	latestReleaseTag, err := v.getLatestGitHubRepoRelease()
	if err != nil || latestReleaseTag == "" {
		log.Debug("Did not get release tag", "err", err, "latestReleaseTag", latestReleaseTag)
		return
	}
	order, ok := upgrade.CompareVersions(version.Version, latestReleaseTag)
	switch {
	case !ok:
		// An unparsable version (such as a development build) cannot be ordered, so suggest nothing.
		log.Debug("Skipped version check", "version", version.Version, "latestReleaseTag", latestReleaseTag)
	case order < 0:
		v.printMessageToUpgradeToAtmosLatestRelease(strings.TrimPrefix(latestReleaseTag, "v"))
	default:
		ui.Writeln("")
		ui.Success("You are running the latest version of Atmos")
		ui.Writeln("")
		log.Debug("Version check completed", "version", version.Version, "latestReleaseTag", latestReleaseTag)
	}
}
