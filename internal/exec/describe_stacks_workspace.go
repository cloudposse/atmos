package exec

import (
	comp "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// setWorkspaceComponentContext fills the component identity the Terraform workspace name uses, the same
// way ProcessStacks does for plan and apply: Context.Component is the Atmos component and
// Context.BaseComponent is the Terraform component it is derived from (empty when it is not derived).
// Without it, a derived component's workspace would fall back to the bare stack name.
func setWorkspaceComponentContext(info *schema.ConfigAndStacksInfo, componentName string, componentSection, metadata map[string]any) {
	identity := map[string]any{cfg.MetadataSectionName: metadata}
	if base, ok := componentSection[cfg.ComponentSectionName]; ok {
		identity[cfg.ComponentSectionName] = base
	}
	info.Context.Component = componentName
	info.Context.BaseComponent = comp.ProcessMetadata(componentName, identity).BaseComponent
}
