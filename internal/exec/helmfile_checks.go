package exec

import (
	"context"
	"fmt"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/provisioner"
	provSource "github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
	"github.com/cloudposse/atmos/pkg/schema"
	tfgenerate "github.com/cloudposse/atmos/pkg/terraform/generate"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// helmfileProvisionDefaultBehavior is the edition transition that makes Helmfile
// apply, sync, and deploy honor `provision.default` when `--target` is omitted, like
// native Helm apply. Earlier pins only deliver to a provision target selected with
// an explicit `--target`.
const helmfileProvisionDefaultBehavior = "components.helmfile.provision_default_target"

// helmfileComponentCheckTimeout bounds resolving the component directory for a dry run.
const helmfileComponentCheckTimeout = 5 * time.Minute

// helmfileReleaseSubcommands are the Helmfile subcommands that apply releases to a
// cluster, and therefore deliver to the default provision target instead.
var helmfileReleaseSubcommands = map[string]bool{
	"apply":  true,
	"sync":   true,
	"deploy": true,
}

// selectHelmfileTarget resolves the provision target for a Helmfile command. An
// explicit `--target` is honored for any subcommand. Without it, the subcommands
// that apply releases honor `provision.default`; a nil result means the command runs
// against the cluster as usual.
func selectHelmfileTarget(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, flagTarget string) (*target.SelectedTarget, error) {
	provisionSection, _ := info.ComponentSection[cfg.ProvisionSectionName].(map[string]any)
	if flagTarget != "" {
		return target.SelectTarget(provisionSection, flagTarget)
	}
	if !helmfileReleaseSubcommands[info.SubCommand] {
		return nil, nil
	}
	honorsDefault, err := edition.BehaviorChanged(atmosConfig.Edition, helmfileProvisionDefaultBehavior)
	if err != nil {
		return nil, err
	}
	if !honorsDefault {
		return nil, nil
	}
	return target.SelectTarget(provisionSection, "")
}

// missingHelmfileComponentError reports that the component's Helmfile directory does not exist.
func missingHelmfileComponentError(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	basePath, _ := u.GetComponentBasePath(atmosConfig, componentTypeHelmfile)
	return fmt.Errorf(
		"%w: '%s' points to the Helmfile component '%s', but it does not exist in '%s'",
		errUtils.ErrInvalidComponent,
		info.ComponentFromArg,
		info.FinalComponent,
		basePath,
	)
}

// checkHelmfileComponentPolicies validates the component against its `settings.validation` policies.
func checkHelmfileComponentPolicies(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	valid, err := ValidateComponent(atmosConfig, info.ComponentFromArg, info.ComponentSection, "", "", nil, 0)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf(
			"%w: the component '%s' did not pass the validation policies",
			errUtils.ErrInvalidComponent,
			info.ComponentFromArg,
		)
	}
	return nil
}

// helmfileComponentIsGenerated reports whether a real run would create the component
// directory from the component's `generate` section (auto_generate_files enabled).
func helmfileComponentIsGenerated(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) bool {
	return atmosConfig.Components.Helmfile.AutoGenerateFiles &&
		tfgenerate.GetGenerateSectionFromComponent(info.ComponentSection) != nil
}

// checkHelmfilePreviewComponent runs the checks a real Helmfile run makes before it
// executes, without provisioning anything: the component directory must exist (unless
// it comes from a JIT source that a real run would download or from a `generate` section
// that a real run would write), and the component must
// pass its validation policies.
func checkHelmfilePreviewComponent(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	componentPath, err := u.GetComponentPath(atmosConfig, componentTypeHelmfile, info.ComponentFolderPrefix, info.FinalComponent)
	if err != nil {
		return fmt.Errorf("failed to resolve component path: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), helmfileComponentCheckTimeout)
	defer cancel()
	_, exists, err := component.ProvisionAndResolveComponentPath(
		ctx, provisioner.OutputWriters{}, atmosConfig, info, cfg.HelmfileComponentType, componentPath,
	)
	if err != nil {
		return err
	}
	if !exists && !provSource.HasSource(info.ComponentSection) && !helmfileComponentIsGenerated(atmosConfig, info) {
		return missingHelmfileComponentError(atmosConfig, info)
	}
	return checkHelmfileComponentPolicies(atmosConfig, info)
}
