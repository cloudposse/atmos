package exec

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/edition"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// helmfileInheritHooksBehavior is the edition transition that makes Helmfile components
// inherit root-level `hooks:` and type-level `helmfile.hooks:`, like Terraform, Helm and
// Kubernetes components. Earlier pins keep only the component's own hooks.
const helmfileInheritHooksBehavior = "components.helmfile.inherit_hooks"

// resolveGlobalAndHelmfileHooks returns the root-level hooks merged with `helmfile.hooks:`
// for Helmfile components. Under an edition pin before helmfileInheritHooksBehavior it
// returns nil, so Helmfile components keep only their own hooks, as they did before.
func resolveGlobalAndHelmfileHooks(
	atmosConfig *schema.AtmosConfiguration,
	globalHooksSection map[string]any,
	globalHelmfileSection map[string]any,
	stackName string,
) (map[string]any, error) {
	inherits, err := edition.BehaviorChanged(atmosConfig.Edition, helmfileInheritHooksBehavior)
	if err != nil {
		return nil, err
	}
	if !inherits {
		return nil, nil
	}

	helmfileHooks := map[string]any{}
	if i, ok := globalHelmfileSection[cfg.HooksSectionName]; ok {
		helmfileHooks, ok = i.(map[string]any)
		if !ok {
			return nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHooksSection, stackName)
		}
	}

	return m.Merge(atmosConfig, []map[string]any{globalHooksSection, helmfileHooks})
}
