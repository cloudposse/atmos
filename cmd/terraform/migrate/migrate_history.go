package migrate

import (
	"strings"

	comp "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	tfmigrate "github.com/cloudposse/atmos/pkg/terraform/tfmigrate"
)

// tfmigrateHistoryNames returns the per-instance tfmigrate history values. Plan, apply and list all
// build them here, so the history key a listing shows is the key a migration run reads and writes.
func tfmigrateHistoryNames(stack string, info *schema.ConfigAndStacksInfo) tfmigrate.HistoryValues {
	return tfmigrate.HistoryNames(stack, tfmigrateComponentName(info), info.TerraformWorkspace)
}

// tfmigrateListInfo rebuilds, from a described component, the identity fields that plan and apply
// read from the processed stack info: the Terraform component (the last segment of the folder the
// Atmos component uses, as ProcessStacks sets FinalComponent) and the Terraform workspace.
func tfmigrateListInfo(componentName string, componentSection map[string]any) *schema.ConfigAndStacksInfo {
	identity := map[string]any{}
	if base, ok := componentSection[cfg.ComponentSectionName]; ok {
		identity[cfg.ComponentSectionName] = base
	}
	if metadata, ok := componentSection[cfg.MetadataSectionName].(map[string]any); ok {
		identity[cfg.MetadataSectionName] = metadata
	}

	terraformComponent := componentName
	if base := comp.ProcessMetadata(componentName, identity).BaseComponent; base != "" {
		terraformComponent = base
	}
	if i := strings.LastIndex(terraformComponent, "/"); i >= 0 {
		terraformComponent = terraformComponent[i+1:]
	}

	workspace, _ := componentSection[cfg.WorkspaceSectionName].(string)
	return &schema.ConfigAndStacksInfo{
		ComponentFromArg:   componentName,
		FinalComponent:     terraformComponent,
		TerraformWorkspace: workspace,
	}
}
