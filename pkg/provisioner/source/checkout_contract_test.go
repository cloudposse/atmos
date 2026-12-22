package source

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"

	"github.com/cloudposse/atmos/pkg/provisioner"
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

func TestLiteralCheckoutDelimiter(t *testing.T) {
	first := filepath.Join(t.TempDir(), "playbooks?local")
	require.NotEmpty(t, SourceFingerprint(first), "literal checkout parsed as remote query")
	require.NotEqual(t, SourceFingerprint(first), SourceFingerprint(first+"%"))
	require.Empty(t, SourceFingerprint("https://example.org/repo?local"))
	if runtime.GOOS == "windows" {
		return // Windows disallows question marks in directory names.
	}
	refreshWrite(t, first, "site.yml", "literal")
	params, _, _ := isolatedFixture(t)
	delete(params.ComponentConfig, "provision")
	params.ComponentConfig["source"] = first
	require.NoError(t, Provision(t.Context(), params))
	require.FileExists(t, filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo", "site.yml"))
}

func TestGeneratedReceiptRepair(t *testing.T) {
	base, src := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "main.tf", "# first")
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": src, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	params := &ProvisionParams{AtmosConfig: &schema.AtmosConfiguration{BasePath: base}, ComponentType: cfg.TerraformComponentType, Component: "demo", ComponentConfig: section, Stack: "dev"}
	target, err := ResolveProvisionPath(params.AtmosConfig, params.ComponentType, "demo", section)
	require.NoError(t, err)
	require.True(t, target.IsWorkdir)
	require.False(t, target.EnforceOwner)
	require.NoError(t, Provision(t.Context(), params))
	refreshWrite(t, target.Dir, workdirReceipt, "{")
	refreshWrite(t, target.Dir, "terraform.tfstate", "retained")
	refreshWrite(t, src, "main.tf", "# new")
	params.Force = true
	require.NoError(t, Provision(t.Context(), params), "generated receipt prevented forced recovery")
	requireCheckoutBytes(t, target.Dir, "main.tf", "# new")
	requireCheckoutBytes(t, target.Dir, "terraform.tfstate", "retained")
	owner, err := workdir.ReadMetadata(target.Dir)
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.Equal(t, cfg.TerraformComponentType, owner.ComponentType)
}

func TestLegacyRuntimeEvidence(t *testing.T) {
	dir := t.TempDir()
	target := &Target{Dir: dir, Instance: "demo", kind: cfg.TerraformComponentType, IsWorkdir: true, EnforceOwner: true, customWorkdir: true, policy: terraformRuntime}
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	require.Error(t, validateTargetOwner(target, "dev"))
	refreshWrite(t, dir, "terraform.tfstate", `{"version":4,"lineage":"test","serial":1}`)
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	require.Error(t, validateTargetOwner(target, "other"))
	require.NoError(t, validateTargetOwner(target, "dev"), "legacy runtime evidence rejected")
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf","terraform.tfstate"]}`)
	require.Error(t, validateTargetOwner(target, "dev"))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	refreshWrite(t, dir, "terraform.tfstate", "not state")
	require.Error(t, validateTargetOwner(target, "dev"))
}

func TestInterruptedLegacySwap(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, Provision(t.Context(), params))
	refreshWrite(t, dir, "private.txt", "retained")
	p := sourcePublication{target: dir, stage: t.TempDir(), rename: func(from, to string) error {
		if from == dir {
			return os.Rename(from, to)
		}
		return os.ErrPermission
	}}
	require.ErrorIs(t, p.replaceLegacyWorkdir(t.Context()), os.ErrPermission)
	require.NoDirExists(t, dir)
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(dir), ".atmos-ansible-backup-*", "checkout"))
	require.NoError(t, err)
	require.Len(t, backups, 1)
	requireCheckoutBytes(t, backups[0], "private.txt", "retained")
	params.Force = true
	err = Provision(t.Context(), params)
	require.Error(t, err, "missing checkout hid interrupted migration")
	require.ErrorContains(t, err, ".atmos-ansible-backup-")
	require.NoDirExists(t, dir)
	requireCheckoutBytes(t, backups[0], "private.txt", "retained")
}

func TestCorruptReceiptRollback(t *testing.T) {
	dir, stage := t.TempDir(), t.TempDir()
	refreshWrite(t, dir, workdirReceipt, "{")
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	refreshWrite(t, dir, "main.tf", "original")
	refreshWrite(t, stage, "main.tf", "replacement")
	require.NoError(t, workdir.WriteMetadata(stage, &workdir.WorkdirMetadata{Component: "demo", Stack: "dev", ComponentType: cfg.TerraformComponentType}))
	p := sourcePublication{policy: terraformRuntime, target: dir, stage: stage, backup: t.TempDir(), rename: func(from, to string) error {
		if to == workdir.MetadataPath(dir) {
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}}
	require.Error(t, p.invalidateReceipt(map[string]bool{workdirReceipt: true}))
	requireCheckoutBytes(t, dir, workdirReceipt, "{")
	p.repairGeneratedReceipt = true
	require.ErrorIs(t, p.publish(t.Context(), []string{"main.tf", workdirReceipt}, map[string]bool{"main.tf": true, workdirReceipt: true}), os.ErrPermission)
	requireCheckoutBytes(t, dir, workdirReceipt, "{")
	requireCheckoutBytes(t, dir, "main.tf", "original")
}

func TestLegacyRemoteBackendEvidence(t *testing.T) {
	t.Setenv("TF_DATA_DIR", "")
	dir := t.TempDir()
	target := &Target{Dir: dir, Instance: "demo", kind: cfg.TerraformComponentType, IsWorkdir: true, EnforceOwner: true, customWorkdir: true, policy: terraformRuntime}
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	refreshWrite(t, dir, ".terraform/terraform.tfstate", `{"version":3,"backend":{"type":"s3","config":{},"hash":123}}`)
	require.Error(t, validateTargetOwner(target, "other"))
	require.NoError(t, validateTargetOwner(target, "dev"), "rejected remote backend")
	target.Instance = "other"
	require.Error(t, validateTargetOwner(target, "dev"))
	target.Instance = "demo"
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf",".TERRAFORM/terraform.tfstate"]}`)
	require.Error(t, validateTargetOwner(target, "dev"))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf",".terraform/terraform.tfstate"]}`)
	require.Error(t, validateTargetOwner(target, "dev"))
}

func TestOfflineLiteralCheckout(t *testing.T) {
	for _, suffix := range []string{"#local", "?local"} {
		if runtime.GOOS == "windows" && suffix == "?local" {
			continue
		}
		params, _, _ := isolatedFixture(t)
		delete(params.ComponentConfig, "provision")
		src := filepath.Join(t.TempDir(), "content"+suffix)
		refreshWrite(t, src, "site.yml", "saved")
		params.ComponentConfig["source"] = src
		require.NoError(t, Provision(t.Context(), params))
		require.NoError(t, os.RemoveAll(src))
		require.NoError(t, AutoProvisionSource(t.Context(), params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{}), "lost offline checkout")
		require.NoError(t, Provision(t.Context(), params))
		params.Force = true
		require.Error(t, Provision(t.Context(), params))
		params.Force = false
		params.ComponentConfig["source"] = src + "-other"
		require.Error(t, Provision(t.Context(), params))
		requireCheckoutBytes(t, filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo"), "site.yml", "saved")
	}
}

func TestReceiptWithoutPayload(t *testing.T) {
	for _, suffix := range []string{"#local", "?local"} {
		if runtime.GOOS == "windows" && suffix == "?local" {
			continue
		}
		for _, mode := range []string{"automatic", "pull", "force"} {
			params, _, _ := isolatedFixture(t)
			delete(params.ComponentConfig, "provision")
			base := filepath.Join(t.TempDir(), "content")
			src := base + suffix
			refreshWrite(t, base, "site.yml", "decoy")
			refreshWrite(t, src, "site.yml", "original")
			params.ComponentConfig["source"] = src
			require.NoError(t, Provision(t.Context(), params))
			payload := filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo", "site.yml")
			require.NoError(t, os.Remove(payload))
			if mode == "pull" {
				refreshWrite(t, filepath.Dir(payload), "unrelated.txt", "keep")
			}
			require.NoError(t, os.RemoveAll(src))
			params.Force = mode == "force"
			var err error
			if mode == "automatic" {
				err = AutoProvisionSource(t.Context(), params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{})
			} else {
				err = Provision(t.Context(), params)
			}
			require.ErrorIs(t, err, errUtils.ErrSourceInvalidSpec, "missing payload permitted fetch")
			require.NoFileExists(t, payload)
		}
	}
}

func TestCustomBackendEvidence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TF_DATA_DIR", ".terraform/dev")
	target := &Target{Dir: dir, Instance: "demo", kind: cfg.TerraformComponentType, IsWorkdir: true, EnforceOwner: true, customWorkdir: true, policy: terraformRuntime}
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf"]}`)
	refreshWrite(t, dir, ".terraform/dev/terraform.tfstate", `{"version":3,"backend":{"type":"s3","config":{}}}`)
	require.Error(t, validateTargetOwner(target, "other"))
	require.NoError(t, validateTargetOwner(target, "dev"), "custom backend ignored")
	target.runtimeDataDir = t.TempDir()
	refreshWrite(t, target.runtimeDataDir, "terraform.tfstate", `{"version":3,"backend":{"type":"s3","config":{}}}`)
	require.Error(t, validateTargetOwner(target, "dev"))
	target.runtimeDataDir = resolveRuntimeDataDir(dir, nil, map[string]any{"env": map[string]any{"TF_DATA_DIR": ""}})
	require.Error(t, validateTargetOwner(target, "dev"))
	target.runtimeDataDir = resolveRuntimeDataDir(dir, nil, map[string]any{"env": map[string]any{"TF_DATA_DIR": ".terraform/dev"}})
	t.Setenv("TF_DATA_DIR", "ignored")
	require.NoError(t, validateTargetOwner(target, "dev"))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["main.tf",".terraform/dev/terraform.tfstate"]}`)
	require.Error(t, validateTargetOwner(target, "dev"))
}

func TestStampPublicationOrder(t *testing.T) {
	src := t.TempDir()
	refreshWrite(t, src, "main.tf", "# first")
	config := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": src, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	var dir string
	ctx := WithProvisionWrapper(t.Context(), func(ctx context.Context, target *Target, publish func(context.Context) error) error {
		dir = target.Dir
		if err := publish(ctx); err != nil {
			return err
		}
		// Publish a later generation before the first caller returns.
		refreshWrite(t, src, "main.tf", "# second")
		return Provision(ctx, &ProvisionParams{AtmosConfig: config, ComponentType: cfg.TerraformComponentType, Component: "demo", Stack: "dev", ComponentConfig: section, Force: true})
	})
	require.NoError(t, AutoProvisionSource(ctx, config, cfg.TerraformComponentType, section, nil, provisioner.OutputWriters{}))
	requireCheckoutBytes(t, dir, "main.tf", "# second")
	owner, err := workdir.ReadMetadata(dir)
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.False(t, owner.RefreshPending)
	require.Equal(t, localSourceStamp(&schema.VendorComponentSource{Uri: src}), owner.SourceStamp, "stale publisher overwrote stamp")

	// A source edit during an explicit copy must not be stamped as already copied.
	spec := &schema.VendorComponentSource{Uri: src}
	opts := vendorSourceOptions{}
	withProvenance(&Target{IsWorkdir: true, Dir: dir, Instance: "demo", policy: terraformRuntime, kind: cfg.TerraformComponentType}, "dev", spec, nil)(&opts)
	stage := t.TempDir()
	opts.beforeCopy()
	before := localSourceStamp(spec)
	refreshWrite(t, src, "main.tf", "# third")
	require.NoError(t, opts.metadata(stage))
	staged, err := workdir.ReadMetadata(stage)
	require.NoError(t, err)
	require.NotNil(t, staged)
	require.Equal(t, before, staged.SourceStamp)
	require.NotEqual(t, localSourceStamp(spec), staged.SourceStamp)
}

func TestRuntimeDataDirConversion(t *testing.T) {
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{Env: map[string]string{"TF_DATA_DIR": "configured"}}
	t.Setenv("TF_DATA_DIR", "ambient")
	for _, tc := range []struct {
		value any
		want  string
	}{{123, "123"}, {nil, "configured"}, {"null", "configured"}, {"", ".terraform"}, {"explicit", "explicit"}} {
		section := map[string]any{"env": map[string]any{"TF_DATA_DIR": tc.value}}
		require.Equal(t, filepath.Join(dir, tc.want), resolveRuntimeDataDir(dir, config, section), "subprocess data directory mismatch")
	}
	require.Equal(t, filepath.Join(dir, "ambient"), resolveRuntimeDataDir(dir, nil, nil))
}

func TestNestedBackendEvidence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TF_DATA_DIR", "")
	target := &Target{Dir: dir, Instance: "demo", Component: "demo", kind: cfg.TerraformComponentType, IsWorkdir: true, EnforceOwner: true, policy: terraformRuntime}
	section := map[string]any{"atmos_stack": "dev", "metadata": map[string]any{"source_subdir": "modules/app"}}
	require.NoError(t, setCustomWorkdir(target, &schema.AtmosConfiguration{BasePath: t.TempDir()}, section))
	require.True(t, target.customWorkdir)
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["modules/app/main.tf"]}`)
	refreshWrite(t, dir, "modules/app/main.tf", "# module")
	refreshWrite(t, dir, "modules/app/.terraform/terraform.tfstate", `{"version":3,"backend":{"type":"s3","config":{}}}`)
	require.Error(t, validateTargetOwner(target, "other"))
	require.NoError(t, validateTargetOwner(target, "dev"), "nested backend ignored")
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["modules/app/main.tf","modules/app/.terraform/terraform.tfstate"]}`)
	require.Error(t, validateTargetOwner(target, "dev"))
}

func TestNestedLocalEvidence(t *testing.T) {
	checkNestedLocalEvidence(t, "source_subdir", "modules/app")
}

func TestLegacyNestedLocalEvidence(t *testing.T) {
	checkNestedLocalEvidence(t, "component", "modules/app")
}

func TestNormalizedLegacyNestedLocalEvidence(t *testing.T) {
	checkNestedLocalEvidence(t, "component", "./modules/app/")
}

func checkNestedLocalEvidence(t *testing.T, field, subpath string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TF_DATA_DIR", "")
	target := &Target{Dir: dir, Instance: "demo", Component: "demo", kind: cfg.TerraformComponentType, IsWorkdir: true, EnforceOwner: true, policy: terraformRuntime}
	section := map[string]any{"atmos_stack": "dev", "metadata": map[string]any{field: subpath}}
	refreshWrite(t, dir, "modules/app/main.tf", "# module")
	require.NoError(t, setCustomWorkdir(target, &schema.AtmosConfiguration{BasePath: t.TempDir()}, section))
	require.True(t, target.customWorkdir)
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: t.TempDir()}))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["modules/app/main.tf"]}`)
	forced := func(stack string) error {
		return validatePullTarget(&ProvisionParams{Force: true, Stack: stack}, target, &schema.VendorComponentSource{})
	}
	const state = `{"version":4,"lineage":"local"}`
	refreshWrite(t, dir, "modules/app/terraform.tfstate", state)
	require.Error(t, forced("other"))
	require.NoError(t, forced("dev"), "nested local state ignored")
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["modules/app/main.tf","modules/app/terraform.tfstate"]}`)
	require.Error(t, forced("dev"))
	refreshWrite(t, dir, sourceFilesManifest, `{"files":["modules/app/main.tf"]}`)
	path := filepath.Join(dir, "modules", "app", "terraform.tfstate")
	require.NoError(t, os.Remove(path))
	refreshWrite(t, dir, "terraform.tfstate", state)
	require.Error(t, forced("dev"))
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink(filepath.Join(dir, "terraform.tfstate"), path))
		require.Error(t, forced("dev"))
	}
}

func TestLegacyRuntimeWorkdirAlias(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: base}
	src := t.TempDir()
	refreshWrite(t, src, "main.tf", "# refreshed source")
	section := map[string]any{
		"atmos_component": "demo",
		"atmos_stack":     "dev",
		"source":          src,
		"provision":       map[string]any{"workdir": map[string]any{"enabled": true}},
	}
	generated, err := ResolveProvisionPath(config, cfg.TerraformComponentType, "demo", section)
	require.NoError(t, err)
	require.True(t, generated.IsWorkdir)
	spec := &schema.VendorComponentSource{Uri: src}
	refreshWrite(t, generated.Dir, "main.tf", "# legacy source")
	require.NoError(t, writeWorkdirMetadata(generated.Dir, "demo", "dev", spec))

	alias := filepath.Join(base, "alias")
	if err := os.Symlink(generated.Dir, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	section["settings"] = map[string]any{"working_directory": alias}
	target, err := ResolveProvisionPath(config, cfg.TerraformComponentType, "demo", section)
	require.NoError(t, err, "same generated workdir rejected through symlink alias")
	require.True(t, target.EnforceOwner)
	require.Error(t, validateTargetOwner(target, "other"))
	require.NoError(t, validateTargetOwner(target, "dev"), "same generated workdir rejected through symlink alias")

	refreshWrite(t, generated.Dir, "local.txt", "keep local data")
	params := &ProvisionParams{
		AtmosConfig: config, ComponentType: cfg.TerraformComponentType,
		Component: "demo", Stack: "dev", ComponentConfig: section, Force: true,
	}
	require.NoError(t, Provision(t.Context(), params), "force refresh through the accepted alias")
	require.Equal(t, generated.Dir, target.Dir)
	requireCheckoutBytes(t, generated.Dir, "main.tf", "# refreshed source")
	requireCheckoutBytes(t, generated.Dir, "local.txt", "keep local data")
	link, err := os.Readlink(alias)
	require.NoError(t, err)
	require.Equal(t, generated.Dir, link)
	requireCheckoutBytes(t, alias, "main.tf", "# refreshed source")
}

func TestLegacyRuntimeDistinctWorkdirRefused(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: base}
	section := map[string]any{
		"atmos_component": "demo",
		"atmos_stack":     "dev",
		"source":          t.TempDir(),
		"provision":       map[string]any{"workdir": map[string]any{"enabled": true}},
	}
	distinct := filepath.Join(base, "distinct")
	refreshWrite(t, distinct, "main.tf", "# another directory")
	spec := &schema.VendorComponentSource{Uri: t.TempDir()}
	require.NoError(t, writeWorkdirMetadata(distinct, "demo", "dev", spec))
	section["settings"] = map[string]any{"working_directory": distinct}
	_, err := ResolveProvisionPath(config, cfg.TerraformComponentType, "demo", section)
	require.ErrorIs(t, err, errUtils.ErrWorkdirProvision)
}
