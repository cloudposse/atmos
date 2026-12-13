// Package integrations enriches Terraform component descriptions with names from configured integrations.
package integrations

import (
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TerraformNames uses the runtime Spacelift stack template evaluator.
type TerraformNames struct {
	Spacelift func(*schema.AtmosConfiguration, schema.ConfigAndStacksInfo) (string, error)
}

// SetComponent sets names before the component's template context is captured.
func (n TerraformNames) SetComponent(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	defer perf.Track(config, "integrations.TerraformNames.SetComponent")()

	stack, err := n.Spacelift(config, *info)
	if err != nil {
		return err
	}
	if stack != "" {
		info.ComponentSection["spacelift_stack"] = stack
	}
	project, err := atlantis.ProjectNameFromComponentConfig(config, info)
	if err != nil {
		return err
	}
	if project != "" {
		info.ComponentSection["atlantis_project"] = project
	}
	return nil
}

// SetAffected propagates name errors for live deployments.
func (n TerraformNames) SetAffected(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, item *schema.Affected) error {
	defer perf.Track(config, "integrations.TerraformNames.SetAffected")()

	stack, err := n.Spacelift(config, *info)
	if err != nil {
		return err
	}
	item.SpaceliftStack = stack
	project, err := atlantis.ProjectNameFromComponentConfig(config, info)
	if err == nil {
		item.AtlantisProject = project
	}
	return err
}

// SetDeleted sets each optional name independently when describing a deleted deployment.
func (n TerraformNames) SetDeleted(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, item *schema.Affected) {
	defer perf.Track(config, "integrations.TerraformNames.SetDeleted")()

	n.setOptional(config, info, &item.SpaceliftStack, &item.AtlantisProject)
}

// SetDependent sets each optional name independently when describing a dependent.
func (n TerraformNames) SetDependent(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, item *schema.Dependent) {
	defer perf.Track(config, "integrations.TerraformNames.SetDependent")()

	n.setOptional(config, info, &item.SpaceliftStack, &item.AtlantisProject)
}

func (n TerraformNames) setOptional(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, stack, project *string) {
	if value, err := n.Spacelift(config, *info); err == nil {
		*stack = value
	}
	if value, err := atlantis.ProjectNameFromComponentConfig(config, info); err == nil {
		*project = value
	}
}
