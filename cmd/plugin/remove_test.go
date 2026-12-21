package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/plugin/manifest"
	"github.com/cloudposse/atmos/pkg/schema"
)

func removalFixture(t *testing.T) (string, string) {
	t.Helper()
	project := t.TempDir()
	t.Chdir(project)
	previous := atmosConfig
	t.Cleanup(func() { SetAtmosConfig(previous) })
	SetAtmosConfig(&schema.AtmosConfiguration{BasePathConfigDir: project, Plugins: schema.PluginsConfig{CacheDir: t.TempDir()}})
	config := filepath.Join(project, "atmos.yaml")
	require.NoError(t, os.WriteFile(config, []byte(`plugins:
  packages:
    terragrunt:
      source: oci://registry.example/terragrunt
      version: 0.1.5
`), 0o600))
	lock := pluginlock.New()
	lock.Spec.Packages["terragrunt"] = pluginlock.Entry{
		Plugin:       "example/terragrunt",
		Source:       "oci://registry.example/terragrunt",
		Constraint:   "0.1.5",
		Version:      "0.1.5",
		IndexDigest:  digest.FromString("index").String(),
		Platforms:    map[string]string{install.CurrentPlatform(): digest.FromString("platform").String()},
		Runtime:      manifest.Runtime{Type: "native", Protocol: 1, Executable: "bin/plugin"},
		Exports:      []pluginlock.Export{{Capability: "command", Name: "terragrunt"}},
		Verification: pluginlock.Verification{Signature: "unverified"},
	}
	require.NoError(t, pluginlock.Save(project, lock))
	release := filepath.Join(atmosConfig.Plugins.CacheDir, "releases", strings.TrimPrefix(lock.Spec.Packages["terragrunt"].IndexDigest, "sha256:"), install.CurrentPlatform())
	require.NoError(t, os.MkdirAll(filepath.Join(release, "payload"), 0o700))
	return project, release
}

func TestRemoveReportsOnlyCommittedRemoval(t *testing.T) {
	project, release := removalFixture(t)
	config := filepath.Join(project, "atmos.yaml")
	stdout, stderr := captureStreams(t)
	cmd := removeCommand()
	cmd.SetContext(t.Context())
	args := []string{"terragrunt"}
	require.NoError(t, cmd.RunE(cmd, args))
	require.Empty(t, stdout.String())
	require.Contains(t, ansi.Strip(stderr.String()), "Removed plugin terragrunt from the project.")
	after, err := pluginlock.Load(project)
	require.NoError(t, err)
	require.Empty(t, after.Spec.Packages)
	require.DirExists(t, filepath.Join(release, "payload"))
	raw, err := os.ReadFile(config)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "terragrunt")
	stderr.Reset()
	require.ErrorIs(t, cmd.RunE(cmd, args), errUtils.ErrPluginNotInstalled)
	require.Empty(t, stderr.String())
}

func TestRemovePurgeAndUninstall(t *testing.T) {
	project, release := removalFixture(t)
	stdout, stderr := captureStreams(t)
	config := filepath.Join(project, "atmos.yaml")
	before, err := os.ReadFile(config)
	require.NoError(t, err)
	lock, err := os.ReadFile(pluginlock.Path(project))
	require.NoError(t, err)
	uninstall := uninstallCommand()
	uninstall.SetArgs([]string{"terragrunt"})
	require.NoError(t, uninstall.ExecuteContext(t.Context()))
	require.NoDirExists(t, release)
	require.Contains(t, ansi.Strip(stderr.String()), "Uninstalled plugin terragrunt locally")
	require.FileExists(t, config)
	actual, err := os.ReadFile(config)
	require.NoError(t, err)
	require.Equal(t, before, actual)
	actual, err = os.ReadFile(pluginlock.Path(project))
	require.NoError(t, err)
	require.Equal(t, lock, actual)
	require.NoError(t, os.MkdirAll(filepath.Join(release, "payload"), 0o700))
	stderr.Reset()
	remove := removeCommand()
	remove.SetArgs([]string{"terragrunt", "--purge"})
	require.NoError(t, remove.ExecuteContext(t.Context()))
	require.NoDirExists(t, release)
	require.Empty(t, stdout.String())
	require.Contains(t, ansi.Strip(stderr.String()), "Removed plugin terragrunt from the project and the local cache.")
	after, err := pluginlock.Load(project)
	require.NoError(t, err)
	require.Empty(t, after.Spec.Packages)
}

func TestRemovalGuardsConfiguredProviderAndSharedAlias(t *testing.T) {
	project, release := removalFixture(t)
	file, err := pluginlock.Load(project)
	require.NoError(t, err)
	entry := file.Spec.Packages["terragrunt"]
	entry.Exports = []pluginlock.Export{{Capability: "component.discovery", Name: "terragrunt"}}
	file.Spec.Packages["terragrunt"] = entry
	require.NoError(t, pluginlock.Save(project, file))
	atmosConfig.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"units": {Enabled: true, Provider: "terragrunt"}}
	cmd := removeCommand()
	cmd.SetContext(t.Context())
	require.NoError(t, cmd.Flags().Set("purge", "true"))
	args := []string{"terragrunt"}
	err = cmd.RunE(cmd, args)
	require.ErrorIs(t, err, errUtils.ErrPluginInUse)
	require.Contains(t, strings.Join(errUtils.AllHints(err), " "), "atmos plugin uninstall terragrunt")
	atmosConfig.Components.Terraform.ConfigurationProviders = nil
	file.Spec.Packages["another"] = entry
	require.NoError(t, pluginlock.Save(project, file))
	require.ErrorIs(t, cmd.RunE(cmd, args), errUtils.ErrPluginInUse)
	require.DirExists(t, filepath.Join(release, "payload"))
	after, err := pluginlock.Load(project)
	require.NoError(t, err)
	require.Len(t, after.Spec.Packages, 2)
}
