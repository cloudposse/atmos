package bootstrap

import (
	"context"
	"maps"
	"os"
	"path/filepath"

	"github.com/charmbracelet/huh"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/plugin/manage"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terminal"
)

const (
	terragruntAlias   = "terragrunt"
	terragruntSource  = "oci://ghcr.io/cloudposse/atmos/plugins/terragrunt"
	terragruntVersion = "^0.1.0"
)

type repairActions struct {
	source, version string
	interactive     func() bool
	confirm         func(context.Context, string) (bool, error)
	add             func(context.Context, *schema.AtmosConfiguration, *manage.AddOptions) error
}

func interactiveRepair() bool {
	return viper.GetBool("interactive") && terminal.HasRealTTYInput() && terminal.IsTTYWriter(os.Stderr) && terminal.IsTTYWriter(os.Stdout)
}

func confirmRepair(ctx context.Context, filename string) (bool, error) {
	var yes bool
	question := uiutils.NewAtmosConfirm().Title("Install cloudposse/terragrunt " + terragruntVersion + "?").
		Description("Updates " + filename + " and .atmos.plugins.lock.yaml.").
		Affirmative("Install").Negative("No").Value(&yes)
	err := huh.NewForm(huh.NewGroup(question)).WithTheme(uiutils.NewAtmosHuhTheme()).WithOutput(os.Stderr).RunWithContext(ctx)
	return yes, err
}

func addProvider(ctx context.Context, a *schema.AtmosConfiguration, options *manage.AddOptions) error {
	descriptors, err := Descriptors()
	if err != nil {
		return err
	}
	service, err := install.NewService(a, descriptors, install.WithRegistryAuthPreparation(func(call context.Context) (func(), error) { return PrepareAvailable(call, a) }))
	if err != nil {
		return err
	}
	manager := manage.Manager{Project: ProjectDirectory(a), ConfigFile: "atmos.yaml", Config: a, Installer: service}
	return manager.Add(ctx, *options)
}

// Repair only the known missing provider. Never infer a registry from user-supplied names.
func repairProvider(ctx context.Context, a *schema.AtmosConfiguration, refs []ComponentReference, actions repairActions) error {
	if err := checkRepairTarget(a, refs); err != nil {
		return err
	}
	hint := errUtils.Build(errUtils.ErrPluginUnsupportedExtension).
		WithExplanation("Terragrunt is enabled but its plugin package is missing.").
		WithHint("Run `atmos plugin install " + terragruntSource + " --as terragrunt --version '" + terragruntVersion + "'`.").Err()
	if inCI() || a.Plugins.Policy.Offline || !actions.interactive() {
		return hint
	}
	path := repairConfigPath(a)
	if path == "" {
		return hint
	}
	yes, err := actions.confirm(ctx, filepath.Base(path))
	if err != nil {
		return err
	}
	if !yes {
		return hint
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	options := manage.AddOptions{Alias: terragruntAlias, Source: actions.source, Constraint: actions.version}
	if err := actions.add(ctx, a, &options); err != nil {
		return err
	}
	packages := map[string]schema.PluginPackage{terragruntAlias: {Source: actions.source, Version: actions.version}}
	maps.Copy(packages, a.Plugins.Packages)
	a.Plugins.Packages = packages
	return nil
}

func checkRepairTarget(a *schema.AtmosConfiguration, refs []ComponentReference) error {
	if len(refs) == 0 || len(enabledSections(a)[terragruntAlias]) == 0 {
		return missingProviderError(refs)
	}
	for _, ref := range refs {
		if ref.Provider != terragruntAlias {
			return missingProviderError(refs)
		}
	}
	return checkRepairConflicts(a, refs)
}

func checkRepairConflicts(a *schema.AtmosConfiguration, refs []ComponentReference) error {
	for alias := range a.Plugins.Packages {
		if alias == terragruntAlias || a.Plugins.Packages[alias].Source == terragruntSource {
			return missingProviderError(refs)
		}
	}
	file, err := pluginlock.Load(ProjectDirectory(a))
	if err != nil {
		return err
	}
	for alias := range file.Spec.Packages {
		if alias == terragruntAlias || file.Spec.Packages[alias].Source == terragruntSource {
			return missingProviderError(refs)
		}
	}
	return nil
}

func repairConfigPath(a *schema.AtmosConfiguration) string {
	// Conventional discovery sets CliConfigPath. Only explicit --config sources
	// set BasePathConfigDir. The editable file and release lock must share a project.
	dir := a.BasePathConfigDir
	if dir == "" {
		dir = a.CliConfigPath
	}
	if dir == "" {
		return ""
	}
	project, err := os.Stat(ProjectDirectory(a))
	if err != nil {
		return ""
	}
	configDir, err := os.Stat(dir)
	if err != nil || !os.SameFile(project, configDir) {
		return ""
	}
	path := filepath.Join(dir, "atmos.yaml")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}
