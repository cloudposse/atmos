package ansible

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	sharedReceipt       = ".atmos/source.json"
	workdirReceipt      = ".atmos/metadata.json"
	sourceFilesManifest = ".atmos/source-files.json"
)

func writeCheckoutFile(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
}

func requirePlaybookBytes(t *testing.T, dir, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	require.Equal(t, []byte(want), data)
}

func isolatedFixture(t *testing.T) (*source.ProvisionParams, string, string) {
	t.Helper()
	base, src := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, src, "site.yml", "new")
	writeCheckoutFile(t, src, "roles/metadata.json", "ordinary")
	writeCheckoutFile(t, src, "omit.yml", "filtered")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": map[string]any{"uri": src, "excluded_paths": []any{"omit.yml"}}, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	params := &source.ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", ComponentConfig: section}
	target, err := source.ResolveTarget(config, cfg.AnsibleComponentType, "demo", section)
	require.NoError(t, err)
	require.True(t, target.IsWorkdir)
	return params, target.Dir, src
}

func TestPlaybookLockedOwnership(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, source.Provision(t.Context(), params))
	receipt := filepath.Join(dir, workdirReceipt)
	require.NoError(t, runWithCheckoutLock(t.Context(), dir, func(locked context.Context) error {
		require.NoError(t, os.Rename(receipt, receipt+".saved"))
		wait, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, source.Provision(wait, params), context.DeadlineExceeded)
		auto, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer stop()
		require.ErrorIs(t, source.AutoProvisionSource(auto, params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{}), context.DeadlineExceeded)
		require.NoError(t, os.Rename(receipt+".saved", receipt))
		return source.Provision(locked, params)
	}))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestPlaybookPullSelection(t *testing.T) {
	params, _, _ := isolatedFixture(t)
	delete(params.ComponentConfig, "provision")
	dir := filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo")
	require.NoError(t, source.Provision(t.Context(), params))
	require.NoError(t, source.Provision(t.Context(), params))
	before, err := os.ReadFile(filepath.Join(dir, sharedReceipt))
	require.NoError(t, err)
	spec := params.ComponentConfig["source"].(map[string]any)
	spec["version"] = "v2"
	require.Error(t, source.Provision(t.Context(), params))
	delete(spec, "version")
	spec["excluded_paths"] = []any{"site.yml"}
	require.Error(t, source.Provision(t.Context(), params))
	requirePlaybookBytes(t, dir, sharedReceipt, string(before))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestPlaybookDirectoryParity(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	const state = "terraform.tfstate"
	writeCheckoutFile(t, src, state, "authored")
	empty := filepath.Join("files", "empty")
	require.NoError(t, os.MkdirAll(filepath.Join(src, empty), 0o700))
	require.NoError(t, source.Provision(t.Context(), params))
	require.DirExists(t, filepath.Join(dir, empty))
	requirePlaybookBytes(t, dir, state, "authored")
	require.NoError(t, os.Remove(filepath.Join(dir, sourceFilesManifest)))
	params.Force = true
	require.NoError(t, source.Provision(t.Context(), params))
	require.DirExists(t, filepath.Join(dir, empty))
	requirePlaybookBytes(t, dir, state, "authored")
	require.NoError(t, source.Provision(t.Context(), params))
}

func TestPlaybookGenerationPlan(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, source.Provision(t.Context(), params))
	for _, name := range []string{"site.yml", "roles/metadata.json", sharedReceipt, workdirReceipt, sourceFilesManifest, "../outside"} {
		require.Error(t, source.ValidateGeneratedPaths(dir, dir, []string{"new.yml", name}))
	}
	require.NoError(t, source.ValidateGeneratedPaths(dir, dir, []string{"new.yml"}))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestIsolatedPullSelection(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, source.Provision(t.Context(), params))
	before, err := os.ReadFile(filepath.Join(dir, workdirReceipt))
	require.NoError(t, err)
	spec := params.ComponentConfig["source"].(map[string]any)
	spec["version"] = "new-version"
	require.ErrorIs(t, source.Provision(t.Context(), params), errUtils.ErrSourceProvision)
	delete(spec, "version")
	spec["excluded_paths"] = []any{"site.yml"}
	require.ErrorIs(t, source.Provision(t.Context(), params), errUtils.ErrSourceProvision)
	requirePlaybookBytes(t, dir, workdirReceipt, string(before))
	requirePlaybookBytes(t, dir, "site.yml", "new")
	spec["excluded_paths"] = []any{"omit.yml"}
	require.NoError(t, source.Provision(t.Context(), params))
}

func TestPlaybookTargetWaitsForExecution(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, src, "site.yml", "first")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	target := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	provision := func(ctx context.Context) error {
		section := map[string]any{"atmos_stack": "dev", "atmos_component": "demo", "source": src}
		return source.AutoProvisionSource(ctx, config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	err := runWithCheckoutLock(t.Context(), target, func(locked context.Context) error {
		writeCheckoutFile(t, target, "site.yml", "in progress")
		wait, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, provision(wait), context.DeadlineExceeded)
		require.NoError(t, os.Remove(filepath.Join(target, "site.yml")))
		require.NoError(t, provision(locked))
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, provision(t.Context()))
	data, err := os.ReadFile(filepath.Join(target, "site.yml"))
	require.NoError(t, err)
	require.Equal(t, "first", string(data))
}

func TestPlaybookIsolatedInventory(t *testing.T) {
	root := t.TempDir()
	writeCheckoutFile(t, root, "site.yml", "local")
	writeCheckoutFile(t, root, "nested/site.yml", "selected")
	require.Error(t, validateSourcePlaybook(root, root, "site.yml"))
	writeCheckoutFile(t, root, sourceFilesManifest, `{"files":["nested/site.yml"]}`)
	require.ErrorContains(t, validateSourcePlaybook(root, root, "site.yml"), "absent")
	nested := filepath.Join(root, "nested")
	require.NoError(t, validateSourcePlaybook(root, nested, "site.yml"))
	require.NoError(t, validateSourcePlaybook(root, nested, filepath.Join(nested, "site.yml")))
	require.Error(t, validateSourcePlaybook(root, nested, "../site.yml"))
	writeCheckoutFile(t, root, sourceFilesManifest, `{"files":["site.yml","../unsafe"]}`)
	require.Error(t, validateSourcePlaybook(root, root, "site.yml"))
}
