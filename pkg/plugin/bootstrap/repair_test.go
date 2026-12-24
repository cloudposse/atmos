package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/plugin/manage"
	"github.com/cloudposse/atmos/pkg/schema"
)

func repairFixture(t *testing.T) (*schema.AtmosConfiguration, []ComponentReference) {
	t.Helper()
	withCI(t, false)
	a := &schema.AtmosConfiguration{BasePathConfigDir: t.TempDir()}
	a.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"terragrunt": {Enabled: true}}
	require.NoError(t, os.WriteFile(filepath.Join(a.BasePathConfigDir, "atmos.yaml"), []byte("plugins:\n  packages: {}\n"), 0o600))
	return a, []ComponentReference{{Provider: "terragrunt", Capability: extension.ComponentDiscovery}}
}

func TestRepairConventionalDiscoveryInstallsAndContinues(t *testing.T) {
	a, refs := repairFixture(t)
	a.CliConfigPath, a.BasePath, a.BasePathConfigDir = a.BasePathConfigDir, a.BasePathConfigDir, ""
	fixture, requests := automaticFixture(t, strings.ReplaceAll(componentManifest, "fixture/hcl", "terragrunt"))
	release := fixture.Plugins.Packages["fixture"]
	a.Plugins.CacheDir = fixture.Plugins.CacheDir
	actions := repairActions{source: release.Source, version: release.Version, interactive: func() bool { return true }, confirm: func(_ context.Context, filename string) (bool, error) {
		require.Equal(t, "atmos.yaml", filename)
		require.Zero(t, requests.Load())
		return true, nil
	}, add: addProvider}
	registry, err := loadComponents(t.Context(), a, refs, actions)
	require.NoError(t, err)
	require.Equal(t, []string{"terragrunt"}, registry.Names())
	require.Positive(t, requests.Load())
	data, err := os.ReadFile(filepath.Join(a.CliConfigPath, "atmos.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(data), release.Source)
	lock, err := pluginlock.Load(a.CliConfigPath)
	require.NoError(t, err)
	require.Equal(t, release.Source, lock.Spec.Packages["terragrunt"].Source)
	requests.Store(0)
	_, err = loadComponents(t.Context(), a, refs, repairActions{})
	require.NoError(t, err)
	require.Zero(t, requests.Load())
}

func TestRepairDeclineAndNoninteractiveOnlyHint(t *testing.T) {
	a, refs := repairFixture(t)
	actions := repairActions{interactive: func() bool { return false }}
	check := func() {
		_, err := loadComponents(t.Context(), a, refs, actions)
		require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedExtension)
		require.Equal(t, []string{"Run `atmos plugin install oci://ghcr.io/cloudposse/atmos/plugins/terragrunt --as terragrunt --version '^0.1.0'`."}, errUtils.AllHints(err))
		require.Empty(t, a.Plugins.Packages)
		requireNoLock(t, a)
	}
	check()
	actions.interactive = func() bool { return true }
	prompts := 0
	actions.confirm = func(context.Context, string) (bool, error) { prompts++; return false, nil }
	check()
	a.Plugins.Policy.Offline = true
	check()
	a.Plugins.Policy.Offline = false
	withCI(t, true)
	check()
	require.Equal(t, 1, prompts)
}

func TestRepairRefusesUnknownOrConflictingProviders(t *testing.T) {
	a, refs := repairFixture(t)
	actions := repairActions{}
	refs[0].Provider = "unknown"
	require.ErrorIs(t, repairProvider(t.Context(), a, refs, actions), errUtils.ErrPluginUnsupportedExtension)
	refs[0].Provider = "terragrunt"
	a.Plugins.Packages = map[string]schema.PluginPackage{"terragrunt": {Path: "local"}}
	require.ErrorIs(t, repairProvider(t.Context(), a, refs, actions), errUtils.ErrPluginUnsupportedExtension)
	requireNoLock(t, a)
}

func TestRepairFailedInstallLeavesSnapshotUntouched(t *testing.T) {
	a, refs := repairFixture(t)
	actions := repairActions{interactive: func() bool { return true }, confirm: func(context.Context, string) (bool, error) { return true, nil }, add: func(context.Context, *schema.AtmosConfiguration, string, *manage.AddOptions) error {
		return context.Canceled
	}}
	_, err := loadComponents(t.Context(), a, refs, actions)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, a.Plugins.Packages)
	requireNoLock(t, a)
}

func TestRepairMixedProvidersUsesSelectedFile(t *testing.T) {
	a, refs := repairFixture(t)
	a.Plugins.Packages = localComponentFixture(t).Plugins.Packages
	refs = append(refs, componentReferences()...)
	selected := filepath.Join(a.BasePathConfigDir, "custom.yaml")
	original := []byte("plugins:\n  packages: {}\n")
	require.NoError(t, os.WriteFile(selected, original, 0o600))
	a.CLIConfigSources.SelectedFiles = []string{selected}
	fixture, _ := automaticFixture(t, strings.ReplaceAll(componentManifest, "fixture/hcl", "terragrunt"))
	release := fixture.Plugins.Packages["fixture"]
	a.Plugins.CacheDir = fixture.Plugins.CacheDir
	actions := repairActions{source: release.Source, version: release.Version, interactive: func() bool { return true }, confirm: func(_ context.Context, filename string) (bool, error) {
		require.Equal(t, "custom.yaml", filename)
		return true, nil
	}, add: addProvider}
	registry, err := loadComponents(t.Context(), a, refs, actions)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"fixture/hcl", "terragrunt"}, registry.Names())
	data, err := os.ReadFile(selected)
	require.NoError(t, err)
	require.Contains(t, string(data), release.Source)
	data, err = os.ReadFile(filepath.Join(a.BasePathConfigDir, "atmos.yaml"))
	require.NoError(t, err)
	require.Equal(t, original, data)
}

func TestRepairAmbiguousConfigOnlyHints(t *testing.T) {
	a, refs := repairFixture(t)
	a.CLIConfigSources.SelectedFiles = []string{"custom.yaml", "atmos.yaml"}
	_, err := loadComponents(t.Context(), a, refs, repairActions{interactive: func() bool { return true }})
	require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedExtension)
	requireNoLock(t, a)
}
