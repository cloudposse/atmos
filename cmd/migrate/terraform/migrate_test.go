package terraform

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/cmd/migrate"
	core "github.com/cloudposse/atmos/pkg/migration"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

func runAssessment(t *testing.T, cfg *schema.AtmosConfiguration, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c := migrate.NewCommand(cfg, Adapter())
	c.SetArgs(args)
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetIn(strings.NewReader("synthetic-read-token\n"))
	err := c.ExecuteContext(t.Context())
	return out.String(), err
}

func TestMigrationCLI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	data, err := runAssessment(t, cfg, "sources")
	require.NoError(t, err)
	require.JSONEq(t, `{"schema":1,"sources":[]}`, data)
	_, err = runAssessment(t, cfg, "discover", "unknown", "--project", "demo", "--organization", "acme")
	require.ErrorIs(t, err, migrate.ErrUnknownSource)
	_, err = runAssessment(t, cfg, "list", "--project", "../demo")
	require.ErrorIs(t, err, migrate.ErrMigrationScope)
}

func TestMigrationNativeSources(t *testing.T) {
	if testing.Short() {
		t.Skip("builds standalone plugin fixtures")
	}
	for _, tc := range []struct {
		name, dir string
		build     []string
		count     int
	}{
		{"sites", "../../../sdk/plugin/testdata/migration", []string{"build"}, 2},
		{"hcp", "../../../plugins/hcp/", []string{"test", "-c"}, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buildEnv := os.Environ()
			home := t.TempDir()
			t.Setenv("HOME", home)
			homedir.Reset()
			t.Cleanup(homedir.Reset)
			t.Setenv("USERPROFILE", home)
			dir := t.TempDir()
			manifest, err := os.ReadFile(filepath.Join(tc.dir, "plugin.yaml"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.yaml"), manifest, 0o600))
			cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
			cfg.Plugins.Packages = map[string]schema.PluginPackage{"fixture": {Path: dir}}
			data, err := runAssessment(t, cfg, "sources")
			require.NoError(t, err)
			require.Contains(t, data, tc.name)
			bin := filepath.Join(dir, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin")
			if runtime.GOOS == "windows" {
				bin += ".exe"
			}
			require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
			build := exec.CommandContext(t.Context(), "go", append(tc.build, "-o", bin, ".")...)
			build.Dir = tc.dir
			build.Env = buildEnv
			output, err := build.CombinedOutput()
			require.NoError(t, err, string(output))
			args := []string{"discover", tc.name, "--organization", "acme", "--project", "demo"}
			if tc.name == "hcp" {
				args = append(args, "--token-stdin")
			}
			host := ""
			if tc.name == "hcp" {
				host = "app.terraform.io"
			}
			_, err = runAssessment(t, cfg, args...)
			require.Error(t, err)
			executable, err := os.ReadFile(bin)
			require.NoError(t, err)
			if tc.name == "hcp" {
				t.Run("wizard", func(t *testing.T) { checkWizard(t, dir, executable) })
			}
			config := filepath.Join(home, ".config", "atmos")
			require.NoError(t, os.MkdirAll(config, 0o700))
			pin := fmt.Sprintf(`{"fixture":{"path":%q,"source":%q,"sha256":"%x","host":%q}}`, dir, tc.name, sha256.Sum256(executable), host)
			require.NoError(t, os.WriteFile(filepath.Join(config, "migration.json"), []byte(pin), 0o600))
			data, err = runAssessment(t, cfg, args...)
			require.NoError(t, err)
			require.NotContains(t, data, "synthetic-read-token")
			require.NotContains(t, data, "secret")
			i, err := core.Load(cfg.BasePath, "demo")
			require.NoError(t, err)
			require.Len(t, i.Units, tc.count)
			require.Equal(t, tc.name == "sites", i.Complete)
			if tc.name == "sites" {
				require.Equal(t, "site-a", i.Units[0].ID)
				_, accessErr := runAssessment(t, cfg, "workspace-access", "--project", "demo")
				require.ErrorIs(t, accessErr, migrate.ErrUnsupportedAdapter)
				checkDiscoveryOnlyGuide(t, cfg)
				for _, step := range []string{"plan", "rehearse", "adopt", "verify"} {
					args := []string{step, "--project", "demo", "--no-input"}
					if step != "plan" {
						args = append(args, "--approve", "untrusted")
					}
					_, e := runAssessment(t, cfg, args...)
					require.ErrorIs(t, e, migrate.ErrUnsupportedAdapter)
				}
				again, err := runAssessment(t, cfg, args...)
				require.NoError(t, err)
				require.Equal(t, data, again)
			} else {
				require.Contains(t, data, "stack-deployments-access-denied")
				access, e := runAssessment(t, cfg, "workspace-access", "--project", "demo", "--workspace", "ws-z", "--token-stdin")
				require.NoError(t, e)
				require.Contains(t, access, "ws-reader")
				require.Contains(t, access, "varset-test")
				require.Contains(t, access, `"priority":true`)
				require.NotContains(t, access, "private-")
				require.NotContains(t, access, "secret")
				require.NotContains(t, access, "ws-a")
				checkGuidedCLI(t, cfg)
				for _, args := range [][]string{
					{"--workspace", "ws-missing"}, {"--workspace", "ws-z", "--host", "untrusted.invalid"}, {"--workspace", "ws-z", "--all-workspaces"},
				} {
					_, accessErr := runAssessment(t, cfg, append([]string{"workspace-access", "--project", "demo"}, args...)...)
					require.Error(t, accessErr)
				}
				wrong := strings.Replace(pin, "app.terraform.io", "other.invalid", 1)
				require.NoError(t, os.WriteFile(filepath.Join(config, "migration.json"), []byte(wrong), 0o600))
				_, err = runAssessment(t, cfg, args...)
				require.ErrorIs(t, err, bootstrap.ErrMigrationTrust)
				loginDir := fixtureLoginDir(t, home)
				require.NoError(t, os.MkdirAll(loginDir, 0o700))
				credentials := `{"credentials":{"app.terraform.io":{"token":"wrong-grant"},"other.invalid":{"token":"synthetic-read-token"}}}`
				require.NoError(t, os.WriteFile(filepath.Join(loginDir, "credentials.tfrc.json"), []byte(credentials), 0o600))
				visible, err := runAssessment(t, cfg, "discover", "hcp", "--host", "other.invalid", "--no-input")
				require.NoError(t, err)
				require.Contains(t, visible, "org-1")
				require.NotContains(t, visible, "synthetic-read-token")
				_, err = runAssessment(t, cfg, "discover", "hcp", "--host", "untrusted.invalid")
				require.ErrorIs(t, err, bootstrap.ErrMigrationTrust)
			}
			cfg.Plugins.Packages = nil
			require.NoError(t, os.Remove(bin))
			saved, err := runAssessment(t, cfg, "list", "--project", "demo")
			require.NoError(t, err)
			require.Equal(t, data, saved)
		})
	}
}

func checkGuidedCLI(t *testing.T, cfg *schema.AtmosConfiguration) {
	t.Helper()
	cfg.Plugins.Packages = nil
	catalog, err := runAssessment(t, cfg, "discover", "hcp", "--token-stdin")
	require.NoError(t, err)
	require.Contains(t, catalog, "org-1")
	flags := []string{"--project", "demo", "--stack-id", "st-dev", "--all-deployments", "--backend", "local", "--token-stdin"}
	plan, err := runAssessment(t, cfg, append([]string{"plan"}, flags...)...)
	require.NoError(t, err)
	require.Contains(t, plan, "needs-reviewed-imports")
	require.Contains(t, plan, `module.child[\"prod\"].module.clock.time_static.stamp[\"private\"]`)
	require.Contains(t, plan, `module.child[\"dev\"].module.clock.time_static.stamp[\"private\"]`)
	require.Contains(t, plan, "random_id.two")
	for _, private := range []string{"synthetic-read-token", "signed-secret", "DO-NOT-INFER", "BAUG", "ws-z"} {
		require.NotContains(t, plan, private)
	}
	_, err = runAssessment(t, cfg, append([]string{"adopt", "--approve", "wrong"}, flags...)...)
	require.ErrorIs(t, err, migration.ErrChanged)
	require.NoFileExists(t, filepath.Join(cfg.BasePath, "atmos.yaml"))
}

func fixtureLoginDir(t *testing.T, home string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", home)
		return filepath.Join(home, "terraform.d")
	}
	return filepath.Join(home, ".terraform.d")
}
