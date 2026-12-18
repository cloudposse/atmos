package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"

	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestLiteralCheckoutIdentity(t *testing.T) {
	first, second := "./content?token=one", "./content?token=two"
	require.NotEqual(t, SourceFingerprint(first), SourceFingerprint(second), "literal local paths share a receipt")
}

func TestCheckoutRejectsRuntimeOwner(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	target := &Target{Dir: dir, Instance: "demo", IsWorkdir: true, EnforceOwner: true, policy: terraformRuntime}
	spec := &schema.VendorComponentSource{Uri: src}
	require.NoError(t, recordProvenance(target, "dev", spec))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	refreshWrite(t, dir, "main.tf", "original")
	refreshWrite(t, dir, ".terraform.tfstate.lock.info", "busy")
	params.Force = true
	require.Error(t, Provision(t.Context(), params), "checkout replaced runtime owner")
	requireCheckoutBytes(t, dir, "main.tf", "original")
}

func TestRuntimeRejectsCheckoutOwner(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, Provision(t.Context(), params))
	target := &Target{Dir: dir, Instance: "demo", IsWorkdir: true, EnforceOwner: true, policy: terraformRuntime}
	require.Error(t, validateTargetOwner(target, "dev"), "runtime accepted checkout owner")
}

func TestRuntimeInterruptedOwner(t *testing.T) {
	dir := t.TempDir()
	target := &Target{Dir: dir, Instance: "demo", IsWorkdir: true, EnforceOwner: true, policy: terraformRuntime}
	spec := &schema.VendorComponentSource{Uri: t.TempDir()}
	require.NoError(t, recordProvenance(target, "dev", spec))
	refreshWrite(t, dir, "terraform.tfstate", "original")
	p := sourcePublication{target: dir, stage: t.TempDir(), backup: t.TempDir(), policy: terraformRuntime, rename: os.Rename}
	require.NoError(t, p.invalidateReceipt(map[string]bool{workdirReceipt: true}))
	require.NoError(t, validateTargetOwner(target, "dev"), "interruption lost runtime owner")
	require.Error(t, validateTargetOwner(target, "other"))
	changed, _ := needsProvisioning(dir, spec, true)
	require.True(t, changed)
	require.NoError(t, p.rollback())
	owner, err := workdir.ReadMetadata(dir)
	require.NoError(t, err)
	require.Equal(t, "demo", owner.Component)
	requireCheckoutBytes(t, dir, "terraform.tfstate", "original")
}

func isolatedFixture(t *testing.T) (*ProvisionParams, string, string) {
	t.Helper()
	base, src := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "asset.yml", "new")
	refreshWrite(t, src, "nested/metadata.json", "ordinary")
	refreshWrite(t, src, "omit.yml", "filtered")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": map[string]any{"uri": src, "excluded_paths": []any{"omit.yml"}}, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	params := &ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", ComponentConfig: section}
	target, err := ResolveTarget(config, cfg.AnsibleComponentType, "demo", section)
	require.NoError(t, err)
	require.True(t, target.IsWorkdir)
	return params, target.Dir, src
}

func TestRuntimeSameOwnerRecovery(t *testing.T) {
	base, src := t.TempDir(), t.TempDir()
	dir := filepath.Join(base, "custom")
	refreshWrite(t, src, "main.tf", "# original")
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": src, "settings": map[string]any{"working_directory": dir}, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	params := &ProvisionParams{AtmosConfig: &schema.AtmosConfiguration{BasePath: base}, ComponentType: cfg.TerraformComponentType, Component: "demo", ComponentConfig: section, Stack: "dev"}
	require.NoError(t, Provision(t.Context(), params))
	refreshWrite(t, dir, "terraform.tfstate", "retained")
	p := sourcePublication{policy: terraformRuntime, target: dir, backup: t.TempDir(), rename: os.Rename}
	require.NoError(t, p.invalidateReceipt(map[string]bool{workdirReceipt: true}))
	refreshWrite(t, dir, "main.tf", "# partial")
	require.Error(t, Provision(t.Context(), params))
	params.Force = true
	params.Stack = "other"
	require.Error(t, Provision(t.Context(), params))
	requireCheckoutBytes(t, dir, "main.tf", "# partial")
	params.Stack = "dev"
	require.NoError(t, Provision(t.Context(), params))
	requireCheckoutBytes(t, dir, "terraform.tfstate", "retained")
	requireCheckoutBytes(t, dir, "main.tf", "# original")
	owner, err := workdir.ReadMetadata(dir)
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.False(t, owner.RefreshPending)
	require.Equal(t, cfg.TerraformComponentType, owner.ComponentType)
}

func TestLegacyOwnerKindEvidence(t *testing.T) {
	params, _, _ := isolatedFixture(t)
	params.ComponentConfig["settings"] = map[string]any{"working_directory": filepath.Join(params.AtmosConfig.BasePath, "custom")}
	target, err := ResolveProvisionPath(params.AtmosConfig, params.ComponentType, "demo", params.ComponentConfig)
	require.NoError(t, err)
	require.True(t, target.customWorkdir)
	require.NoError(t, Provision(t.Context(), params))
	owner, err := workdir.ReadMetadata(target.Dir)
	require.NoError(t, err)
	require.NotNil(t, owner)
	owner.ComponentType = ""
	require.NoError(t, workdir.WriteMetadata(target.Dir, owner))
	require.NoError(t, Provision(t.Context(), params))
	owner.SourceSelection = ""
	require.NoError(t, workdir.WriteMetadata(target.Dir, owner))
	params.Force = true
	for _, kind := range []string{cfg.AnsibleComponentType, cfg.TerraformComponentType} {
		params.ComponentType = kind
		require.Error(t, Provision(t.Context(), params))
		requireCheckoutBytes(t, target.Dir, "asset.yml", "new")
	}
}

func TestRuntimeReceiptSwapRollback(t *testing.T) {
	dir, stage := t.TempDir(), t.TempDir()
	target := &Target{policy: terraformRuntime, Dir: dir, Instance: "demo", IsWorkdir: true, EnforceOwner: true}
	require.NoError(t, recordProvenance(target, "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	original, err := os.ReadFile(workdir.MetadataPath(dir))
	require.NoError(t, err)
	refreshWrite(t, dir, "main.tf", "before")
	refreshWrite(t, stage, "main.tf", "after")
	refreshWrite(t, stage, workdirReceipt, "new")
	p := sourcePublication{policy: terraformRuntime, target: dir, stage: stage, backup: t.TempDir(), rename: func(from, to string) error {
		if to == workdir.MetadataPath(dir) {
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}}
	require.ErrorIs(t, p.publish(t.Context(), []string{"main.tf", workdirReceipt}, map[string]bool{"main.tf": true, workdirReceipt: true}), os.ErrPermission)
	requireCheckoutBytes(t, dir, "main.tf", "before")
	requireCheckoutBytes(t, dir, workdirReceipt, string(original))
}
