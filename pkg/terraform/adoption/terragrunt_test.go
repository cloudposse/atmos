package adoption

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
	y "github.com/cloudposse/atmos/pkg/yaml"
)

func selectedUnit(t *testing.T) (request, string) {
	t.Helper()
	r := registration(t)
	r.Project, _ = filepath.EvalSymlinks(r.Project)
	r.Dir = filepath.Join(r.Project, "infra", "net")
	unit := filepath.Join(r.Dir, unitFile)
	write(t, unit, "invalid HCL is sufficient for marker detection and preview")
	binaries(t, tg, tofu)
	t.Setenv("TG_TF_PATH", "")
	t.Setenv("TERRAGRUNT_TFPATH", "")
	t.Setenv("ATMOS_TOOLCHAIN_INSTALL_PATH", t.TempDir())
	return r, unit
}

func TestTerragruntMarkerAndNativeCommand(t *testing.T) {
	r, unit := selectedUnit(t)
	for _, path := range []string{unit, r.Dir} {
		got, err := TerragruntUnit(path)
		require.NoError(t, err)
		require.Equal(t, unit, got)
	}
	for _, cache := range []string{".terragrunt-stack", ".terragrunt-cache"} {
		_, err := TerragruntUnit(filepath.Join(r.Dir, cache, unitFile))
		require.ErrorContains(t, err, cache)
	}
	got, err := TerragruntUnit(r.Project)
	require.NoError(t, err)
	require.Empty(t, got)
	write(t, filepath.Join(r.Dir, stackFile), "")
	for _, path := range []string{r.Dir, filepath.Join(r.Dir, stackFile)} {
		_, err = TerragruntUnit(path)
		require.ErrorContains(t, err, "select a single unit")
	}
	require.ErrorContains(t, r.Save(t.Context()), "select a single unit")
	require.NoError(t, os.Mkdir(filepath.Join(r.Project, unitFile), 0o700))
	_, err = TerragruntUnit(r.Project)
	require.ErrorContains(t, err, "regular unit file")

	t.Setenv("TF_WORKSPACE", "blue")
	t.Setenv("TG_TF_PATH", "/original")
	for _, explicit := range []string{"", "/override"} {
		cmd, err := TerragruntPlan(t.Context(), unit, r.Project, explicit, []string{"-out=dev plan"})
		require.NoError(t, err)
		require.Equal(t, r.Dir, cmd.WorkingDir)
		require.Equal(t, []string{"--working-dir", r.Dir, "run", "--", "plan", "-out=dev plan"}, cmd.Args)
		require.Contains(t, cmd.Env, "TF_WORKSPACE=blue")
		require.Contains(t, cmd.Env, "TG_TF_PATH="+unitOverride(explicit))
	}
}

func TestTerragruntRejectsLinkedGeneratedUnit(t *testing.T) {
	for _, cache := range []string{".terragrunt-cache", ".terragrunt-stack"} {
		t.Run(cache, func(t *testing.T) {
			root := t.TempDir()
			generated := filepath.Join(root, cache, "unit")
			write(t, filepath.Join(generated, unitFile), "")
			alias := filepath.Join(root, "selected")
			if err := os.Symlink(generated, alias); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			for _, path := range []string{alias, filepath.Join(alias, unitFile)} {
				_, err := TerragruntUnit(path)
				require.ErrorContains(t, err, cache)
			}
			// A normal source directory may also contain a link to a generated unit file.
			normal := filepath.Join(root, "normal")
			require.NoError(t, os.Mkdir(normal, 0o700))
			require.NoError(t, os.Symlink(filepath.Join(generated, unitFile), filepath.Join(normal, unitFile)))
			_, err := TerragruntUnit(normal)
			require.ErrorContains(t, err, cache)
			// Even a shared HCL outside the cache would execute in the generated directory.
			shared := filepath.Join(root, "common.hcl")
			require.NoError(t, os.Rename(filepath.Join(generated, unitFile), shared))
			require.NoError(t, os.Symlink(shared, filepath.Join(generated, unitFile)))
			for _, path := range []string{alias, filepath.Join(alias, unitFile)} {
				_, err := TerragruntUnit(path)
				require.ErrorContains(t, err, cache)
			}
		})
	}
}

func TestTerragruntToolPins(t *testing.T) {
	r, unit := selectedUnit(t)
	versions := filepath.Join(r.Dir, ".tool-versions")
	for _, tc := range []struct{ manifest, want, failure string }{
		{"terragrunt 1.2.1", "1.2.1", ""},
		{"gruntwork-io/terragrunt v1.2.1", "1.2.1", ""},
		{"terragrunt v1.2.1\ngruntwork-io/terragrunt 1.2.1", "1.2.1", ""},
		{"terragrunt system", "", ""},
		{"terragrunt latest", "", "exact terragrunt pin"},
		{"terragrunt 1.0.0\ngruntwork-io/terragrunt 1.2.1", "", "conflicting"},
		{"terragrunt", "", "missing version"},
	} {
		write(t, versions, tc.manifest)
		got, err := unitPin([]string{r.Dir, r.Project})
		if tc.failure != "" {
			require.ErrorContains(t, err, tc.failure)
		} else {
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		}
	}
	_, err := TerragruntPlan(t.Context(), unit, r.Project, "", nil)
	require.Error(t, err)
	write(t, versions, "terragrunt 1.2.0")
	_, err = unitTool(t.Context(), unit, r.Project, "", nil)
	require.ErrorContains(t, err, "reports")
	require.NoError(t, os.Remove(versions))
	_, err = unitVersion("terragrunt version v0.99.1", "")
	require.ErrorContains(t, err, "or newer")
	_, err = unitVersion("unknown", "")
	require.ErrorContains(t, err, "or newer")
	install := t.TempDir()
	t.Setenv("ATMOS_TOOLCHAIN_INSTALL_PATH", install)
	name := tg
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cached := filepath.Join(install, "bin", "gruntwork-io", tg, "1.2.1", name)
	require.NoError(t, os.MkdirAll(filepath.Dir(cached), 0o700))
	require.NoError(t, os.WriteFile(cached, versionProbe(t), 0o700))
	t.Setenv("PATH", t.TempDir())
	c := &schema.AtmosConfiguration{}
	c.Toolchain.InstallPath = install
	tool, err := unitTool(t.Context(), unit, r.Project, "1.2.1", c)
	require.NoError(t, err)
	require.Equal(t, cached, tool.path)
	_, err = unitTool(t.Context(), unit, r.Project, "", nil)
	require.ErrorContains(t, err, "needs terragrunt")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = unitTool(ctx, unit, r.Project, "1.2.1", c)
	require.ErrorContains(t, err, "--version")
}

func TestTerragruntPreviewAndRetry(t *testing.T) {
	r, unit := selectedUnit(t)
	r.Defaults = &schema.AtmosConfiguration{}
	r.DryRun = true
	r.Explicit = tofu
	t.Setenv("TF_WORKSPACE", "blue")
	var out bytes.Buffer
	r.Output = &out
	require.NoError(t, r.Save(t.Context()))
	for _, text := range []string{"+++ b/atmos.yaml", "+++ b/stacks/dev.yaml", "mode: executable", unitPackage, "terragrunt://infra/net/terragrunt.hcl", "TF_WORKSPACE: blue", "terragrunt: 1.2.1", "tofu: 8.7.6", "Save: atmos stack add", "--workspace blue"} {
		require.Contains(t, out.String(), text)
	}
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	require.NoFileExists(t, filepath.Join(r.Project, ".atmos.plugins.lock.yaml"))
	require.NoDirExists(t, filepath.Join(r.Project, "stacks"))
	// Replay the printed workspace in a different shell.
	r.Workspace = "blue"
	t.Setenv("TF_WORKSPACE", "other")
	out.Reset()
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, out.String(), "TF_WORKSPACE: blue")

	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	require.NoError(t, u.configureProject(&r))
	require.NoError(t, u.addImport(r.Stack))
	require.NoError(t, u.componentSettings(t.Context(), &r, unit, executableMode))
	require.NoError(t, u.project.Write())
	require.NoError(t, u.manifest.Write())
	c := u.config
	c.Stacks.IncludedPaths = []string{"*.yaml"}
	c.StacksBaseAbsolutePath = filepath.Dir(u.manifest.Path)
	r.Config = c
	out.Reset()
	require.NoError(t, r.Save(t.Context()))
	require.NotContains(t, out.String(), "+++")
	out.Reset()
	r.Dir = filepath.Join(r.Project, "live", "dev", "database")
	write(t, filepath.Join(r.Dir, unitFile), "")
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, out.String(), "terragrunt://live/dev/database/terragrunt.hcl")
	r.Dir = filepath.Join(r.Project, "live", "prod", "net")
	write(t, filepath.Join(r.Dir, unitFile), "")
	require.ErrorContains(t, r.Save(t.Context()), "both register net")
	r.Stack = "prod"
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, out.String(), "+++ b/stacks/prod.yaml")
	r.Dir = r.Project
	write(t, filepath.Join(r.Dir, unitFile), "")
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, out.String(), "Component: root")
}

func TestTerragruntDestinationConflicts(t *testing.T) {
	r, unit := selectedUnit(t)
	r.DryRun = true
	stackDir := filepath.Join(r.Project, "stacks")
	file := filepath.Join(stackDir, "dev.yaml")
	for _, body := range []string{"name: other", "components: [", "vars: {region: west}", "import: [catalog/common]", "components: {terraform: {net: {}}}", "import: [terragrunt://other/net/terragrunt.hcl]"} {
		write(t, file, body)
		require.Error(t, r.Save(t.Context()), body)
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		require.Equal(t, body, string(data))
	}
	write(t, file, "# retain me\ncomponents: {terraform: {other: {}}}\n")
	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	require.NoError(t, u.addImport(r.Stack))
	require.Contains(t, string(u.manifest.After), "# retain me")
	_, err = r.unitDestination(filepath.Join(t.TempDir(), unitFile))
	require.ErrorContains(t, err, "inside")
	_, err = r.unitDestination(filepath.Join(t.TempDir(), "missing", unitFile))
	require.Error(t, err)
	p := filepath.Join(r.Project, "atmos.yaml")
	write(t, p, "# existing")
	require.ErrorContains(t, r.Save(t.Context()), "reload and retry")
	r.Config = &schema.AtmosConfiguration{}
	require.ErrorContains(t, r.Save(t.Context()), "filename-named")
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.StacksBaseAbsolutePath = stackDir
	require.NoError(t, os.Remove(p))
	require.ErrorContains(t, r.Save(t.Context()), "enable the Terragrunt provider")
	require.NoError(t, os.Mkdir(p, 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "regular file")
	require.NoError(t, os.Remove(p))
	require.NoError(t, os.Remove(file))
	require.NoError(t, os.Mkdir(file, 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "regular file")
	r.Config.StacksBaseAbsolutePath = filepath.Join(r.Project, "not-directory")
	write(t, r.Config.StacksBaseAbsolutePath, "")
	require.Error(t, r.Save(t.Context()))
}

func TestTerragruntExistingProviderAndSettings(t *testing.T) {
	r, unit := selectedUnit(t)
	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	settings := map[string]schema.ComponentConfiguration{tg: {Enabled: true, Mode: "native"}}
	u.config.Components.Terraform.ConfigurationProviders = settings
	enabled := true
	u.config.Plugins.Packages = map[string]schema.PluginPackage{tg: {Path: "../package", Enabled: &enabled}}
	require.NoError(t, u.enableProvider())
	require.Empty(t, u.project.After)
	require.Equal(t, "native", u.config.Components.Terraform.ConfigurationProviders[tg].Mode)
	enabled = false
	require.ErrorContains(t, u.enableProvider(), "package is disabled")
	settings[tg] = schema.ComponentConfiguration{Enabled: true, Provider: "alternate"}
	u.config.Components.Terraform.ConfigurationProviders = settings
	require.ErrorContains(t, u.enableProvider(), "another provider")
	require.NoError(t, checkUnitProvider(&schema.ComponentConfiguration{Enabled: true, Discovery: schema.ComponentDiscoveryConfig{Enabled: true}}))
	require.NoError(t, u.componentValue("command", "./wrapper"))
	require.NoError(t, u.setEngine(t.Context(), r.Dir, r.Project, "./wrapper"))
	require.ErrorContains(t, u.setEngine(t.Context(), r.Dir, r.Project, tofu), "differs")
	u.manifest.After = nil
	require.NoError(t, u.componentValue("env.TF_WORKSPACE", "original"))
	t.Setenv("TF_WORKSPACE", "changed")
	require.ErrorContains(t, u.componentSettings(t.Context(), &r, unit, "native"), "differs")
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("PATH", t.TempDir())
	require.ErrorContains(t, u.componentSettings(t.Context(), &r, unit, executableMode), "needs terragrunt")
	require.ErrorContains(t, u.setEngine(t.Context(), r.Dir, r.Project, tofu), "unavailable")
	write(t, filepath.Join(r.Dir, ".tool-versions"), "tofu")
	require.ErrorContains(t, u.setEngine(t.Context(), r.Dir, r.Project, tofu), "missing version")
	require.Error(t, u.project.Set("[", "", y.TypeString))
	u.project.Path = filepath.Join(unit, "sub", "atmos.yaml")
	u.project.After = []byte("change")
	require.Error(t, u.project.Write())
}

type fixtureUnitImport struct {
	schema.ComponentConfigurationRuntime
	units   map[string]any
	handled bool
	err     error
}

func (f fixtureUnitImport) ImportComponents(context.Context, string) (map[string]any, bool, error) {
	return f.units, f.handled, f.err
}

func TestTerragruntImportValidation(t *testing.T) {
	r, unit := selectedUnit(t)
	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	_, err = u.validate(t.Context())
	require.Error(t, err)
	for _, f := range []fixtureUnitImport{{}, {handled: true, units: map[string]any{"other": nil}}, {handled: true, units: map[string]any{"net": nil, "other": nil}}, {err: errors.New("unresolved HCL")}} {
		u.config.ComponentConfigurations = f
		require.Error(t, u.finish(t.Context(), &r))
		require.NoFileExists(t, u.manifest.Path)
	}
	u.config.ComponentConfigurations = fixtureUnitImport{handled: true, units: map[string]any{"net": map[string]any{unitCommand: "tofu"}}}
	resolved, err := u.validate(t.Context())
	require.NoError(t, err)
	require.Equal(t, tofu, resolved)
	u.project.After = []byte(stackadoption.StarterConfig)
	require.NoError(t, u.addImport("dev"))
	require.NoError(t, u.finish(t.Context(), &r))
	require.FileExists(t, u.manifest.Path)
	u.project.Path = filepath.Join(unit, "child", "atmos.yaml")
	require.Error(t, u.finish(t.Context(), &r))
}

func TestTerragruntResolvedEngine(t *testing.T) {
	r, unit := selectedUnit(t)
	for _, tc := range []struct{ name, declared, command, pin string }{
		{"Terragrunt default", "", "tofu", "8.7.6"},
		{"HCL selects OpenTofu", "tofu", "", "8.7.6"},
		{"HCL selects wrapper", "./wrapper", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := r.unitDestination(unit)
			require.NoError(t, err)
			require.NoError(t, u.saveResolvedEngine(t.Context(), &r, tc.declared))
			entry := "components.terraform.net."
			cmd, _ := y.Get(u.manifest.After, entry+"command")
			require.Equal(t, tc.command, cmd)
			pin, _ := y.Get(u.manifest.After, entry+"dependencies.tools.tofu")
			require.Equal(t, tc.pin, pin)
			u.manifest.Before = u.manifest.After
			require.NoError(t, u.saveResolvedEngine(t.Context(), &r, tc.declared))
			require.Equal(t, u.manifest.Before, u.manifest.After)
		})
	}
	mismatch, err := r.unitDestination(unit)
	require.NoError(t, err)
	write(t, filepath.Join(r.Dir, ".tool-versions"), "opentofu 8.7.5")
	require.ErrorContains(t, mismatch.saveResolvedEngine(t.Context(), &r, "tofu"), "native unit uses 8.7.6")

	t.Setenv("PATH", t.TempDir())
	require.Equal(t, terraform, defaultWrappedCommand())
	r.DryRun = false
	require.ErrorContains(t, r.Save(t.Context()), "needs terragrunt")
}

func TestTerragruntPreviewDefersEngineSelection(t *testing.T) {
	r, unit := selectedUnit(t)
	var preview bytes.Buffer
	r.Output = &preview
	r.DryRun = true
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, preview.String(), "On save, Atmos reads the unit's terraform_binary")
	require.NotContains(t, preview.String(), "tofu: 8.7.6")
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	require.NoDirExists(t, filepath.Join(r.Project, "stacks"))

	// When provider startup is cancelled, a save must discard its proposed
	// project and manifest. Native mode reaches startup without probing a CLI.
	r.DryRun = false
	r.Defaults = &schema.AtmosConfiguration{}
	r.Defaults.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{
		tg: {Enabled: true, Mode: "native"},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, r.saveUnit(ctx, unit), context.Canceled)
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	require.NoDirExists(t, filepath.Join(r.Project, "stacks"))
}

func TestTerragruntRegistrationPreservesSavedToolPin(t *testing.T) {
	r, _ := selectedUnit(t)
	const existing = `import: [terragrunt://infra/net/terragrunt.hcl]
components:
  terraform:
    net:
      dependencies:
        tools:
          terragrunt: 1.2.0
`
	manifest := filepath.Join(r.Project, "stacks", "dev.yaml")
	write(t, manifest, existing)
	write(t, filepath.Join(r.Dir, ".tool-versions"), "terragrunt 1.2.1")
	require.ErrorContains(t, r.Save(t.Context()), "terragrunt differs from 1.2.1")
	data, err := os.ReadFile(manifest)
	require.NoError(t, err)
	require.Equal(t, existing, string(data))
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
}

func TestTerragruntRegistrationRespectsDisabledPackage(t *testing.T) {
	r, _ := selectedUnit(t)
	project := filepath.Join(r.Project, "atmos.yaml")
	const existing = "plugins:\n  packages:\n    terragrunt:\n      enabled: false\n"
	write(t, project, existing)
	disabled := false
	r.Config = &schema.AtmosConfiguration{}
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.StacksBaseAbsolutePath = filepath.Join(r.Project, "stacks")
	r.Config.Plugins.Packages = map[string]schema.PluginPackage{tg: {Enabled: &disabled}}
	require.ErrorContains(t, r.Save(t.Context()), "plugin package is disabled")
	data, err := os.ReadFile(project)
	require.NoError(t, err)
	require.Equal(t, existing, string(data))
	require.Nil(t, r.Config.Components.Terraform.ConfigurationProviders)
	require.NoDirExists(t, r.Config.StacksBaseAbsolutePath)
}

func TestTerragruntGuidedPreviewIncludesInferredEngine(t *testing.T) {
	// The provider factory is registered once per process. Keep the test provider
	// isolated so the rest of the suite still exercises normal provider startup.
	const helper = "ATMOS_TEST_GUIDED_UNIT_PROVIDER"
	if os.Getenv(helper) != "1" {
		binary, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestTerragruntGuidedPreviewIncludesInferredEngine$")
		cmd.Env = append(os.Environ(), helper+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	require.NoError(t, configuration.Register("plugin", func(context.Context, *schema.AtmosConfiguration, string) (schema.ComponentConfigurationRuntime, error) {
		return fixtureUnitImport{handled: true, units: map[string]any{"net": map[string]any{}}}, nil
	}))
	r, _ := selectedUnit(t)
	var preview bytes.Buffer
	r.Output = &preview
	r.DryRun = true
	var confirmed *stackadoption.Registration
	r.OnPreview = func(proposal stackadoption.Registration) {
		require.Nil(t, confirmed)
		confirmed = &proposal
	}
	require.NoError(t, r.Save(t.Context()))
	require.NotNil(t, confirmed)
	require.Contains(t, preview.String(), "tofu: 8.7.6")
	path := filepath.Join(r.Project, "stacks", "dev.yaml")
	require.NoFileExists(t, path)
	confirmed.DryRun, confirmed.OnPreview = false, nil
	require.NoError(t, confirmed.Save(t.Context()))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	for field, want := range map[string]string{"command": "tofu", "dependencies.tools.tofu": "8.7.6"} {
		got, err := y.Get(data, "components.terraform.net."+field)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestTerragruntUnitLinkAndMarkerInspection(t *testing.T) {
	r, unit := selectedUnit(t)
	shared := filepath.Join(r.Project, "common.hcl")
	require.NoError(t, os.Rename(unit, shared))
	if err := os.Symlink(shared, unit); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	got, err := TerragruntUnit(r.Dir)
	require.NoError(t, err)
	require.Equal(t, unit, got)
	marker := filepath.Join(r.Dir, stackFile)
	require.NoError(t, os.Symlink(stackFile, marker))
	_, err = TerragruntUnit(r.Dir)
	require.ErrorIs(t, err, errUtils.ErrStatFile)
}

func TestTerragruntChecksSavedEngineAndNormalizedImport(t *testing.T) {
	r, unit := selectedUnit(t)
	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	exists, err := u.hasImport([]string{"terragrunt://./infra/net/terragrunt.hcl"})
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, u.componentValue("dependencies.tools.tofu", "1.0.0"))
	u.manifest.Before = u.manifest.After
	require.ErrorContains(t, u.pinEngine(t.Context(), r.Dir, r.Project, tofu), "differs from 8.7.6")
	if runtime.GOOS != "windows" {
		path, err := exec.LookPath(tofu)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\necho 'Terraform v8.7.6'\n"), 0o700))
		require.ErrorIs(t, u.pinEngine(t.Context(), r.Dir, r.Project, tofu), errUtils.ErrExecutableVersion)
	}
}
