package exec

import (
	"bytes"
	"encoding/json"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/version"
)

// useReleasedVersion sets a parseable current version; the default development version "test"
// cannot be ordered against a release, so it never receives an update suggestion.
func useReleasedVersion(t *testing.T) {
	t.Helper()
	original := version.Version
	version.Version = "1.0.0"
	t.Cleanup(func() { version.Version = original })
}

func TestVersionExecuteUsesInjectedNotice(t *testing.T) {
	useReleasedVersion(t)
	var notified string
	v := versionExec{
		atmosConfig:                &schema.AtmosConfiguration{Version: schema.Version{Check: schema.VersionCheck{Enabled: true}}},
		printStyledText:            func(string) error { return nil },
		printMessage:               func(string) {},
		getLatestGitHubRepoRelease: func() (string, error) { return "v9999.0.0", nil },
		loadCacheConfig:            func() (cfg.CacheConfig, error) { return cfg.CacheConfig{}, nil },
		shouldCheckForUpdates:      func(int64, string) bool { return true },
		printMessageToUpgradeToAtmosLatestRelease: func(version string) { notified = version },
	}
	require.NoError(t, v.Execute(false, ""))
	assert.Equal(t, "9999.0.0", notified)
}

func TestVersionDefaultNotice(t *testing.T) {
	config := &schema.AtmosConfiguration{BasePathAbsolute: t.TempDir()}
	config.Toolchain.InstallPath = "tools"
	for _, tt := range []struct {
		name   string
		config *schema.AtmosConfiguration
	}{
		{"no configuration", nil},
		{"relative native root", config},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			streams := &vendorModelTestStreams{stdout: &stdout, stderr: &stderr}
			ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
			require.NoError(t, err)
			ui.InitFormatter(ioCtx)
			t.Cleanup(ui.Reset)
			v := NewVersionExec(tt.config)
			v.printMessageToUpgradeToAtmosLatestRelease("9999.0.0")
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), "Update available!")
			assert.Contains(t, stderr.String(), "9999.0.0")
			assert.Contains(t, stderr.String(), "https://atmos.tools/install")
			assert.NotContains(t, stderr.String(), "Run:")
		})
	}
}

func TestVersionStructuredOutputDoesNotNotify(t *testing.T) {
	useReleasedVersion(t)
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			streams := &vendorModelTestStreams{stdout: &stdout, stderr: &stderr}
			ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
			require.NoError(t, err)
			data.InitWriter(ioCtx)
			ui.InitFormatter(ioCtx)
			t.Cleanup(func() {
				data.InitWriter(iolib.GetContext())
				ui.Reset()
			})
			v := versionExec{
				atmosConfig:                               &schema.AtmosConfiguration{},
				getLatestGitHubRepoRelease:                func() (string, error) { return "v9999.0.0", nil },
				printMessageToUpgradeToAtmosLatestRelease: func(string) { t.Fatal("structured output must not notify") },
			}
			require.NoError(t, v.Execute(true, format))
			assert.Empty(t, stderr.String())
			assert.NotContains(t, stdout.String(), "Run:")
			assert.Contains(t, stdout.String(), "update_version")
			assert.Contains(t, stdout.String(), "9999.0.0")
			if format == "json" {
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(stdout.Bytes(), &decoded))
				assert.Equal(t, map[string]any{
					"version":        "1.0.0",
					"os":             runtime.GOOS,
					"arch":           runtime.GOARCH,
					"fips":           isFIPSBuild(),
					"update_version": "9999.0.0",
					"capabilities": map[string]any{
						"container.managed_network": true,
						"emulator.private_ports":    true,
						"ci.atlantis":               true,
						"http.follow_redirects":     true,
					},
				}, decoded)
			} else {
				assert.NotContains(t, stdout.String(), "capabilities")
			}
		})
	}
}
