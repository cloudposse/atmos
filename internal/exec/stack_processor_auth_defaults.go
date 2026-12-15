package exec

import (
	cfg "github.com/cloudposse/atmos/pkg/config"
	m "github.com/cloudposse/atmos/pkg/merge"
)

// clearInheritedDefaultsSupersededByStack applies "more specific wins" to default identities once every YAML
// function in a component's `auth` section is evaluated. The merge of the layers settles a literal
// `default: true` that a stack layer sets, but a `default` that is a function is only known after evaluation.
// When an identity whose default is not inherited from atmos.yaml has resolved to `default: true`, the stack has
// chosen the default, so the inherited defaults are cleared and a single default remains. A marker that a stack
// layer declares itself is never cleared, so two defaults declared at the same level stay visible as a conflict.
// The inherited markers are recorded by processAuthConfig; without them there is nothing to clear.
func clearInheritedDefaultsSupersededByStack(authCtx *m.DeferredMergeContext, componentSection map[string]any) {
	if authCtx == nil || len(authCtx.InheritedMarkers) == 0 {
		return
	}
	authSection, _ := componentSection[cfg.AuthSectionName].(map[string]any)
	identities, _ := authSection["identities"].(map[string]any)
	if !stackChoseDefault(authCtx.InheritedMarkers, identities) {
		return
	}
	for name := range authCtx.InheritedMarkers {
		if entry, ok := identities[name].(map[string]any); ok && entry["default"] == true {
			entry["default"] = false
		}
	}
}

// stackChoseDefault reports whether an identity whose default is not inherited is the default.
func stackChoseDefault(inherited map[string]bool, identities map[string]any) bool {
	for name, identity := range identities {
		if entry, ok := identity.(map[string]any); ok && entry["default"] == true && !inherited[name] {
			return true
		}
	}
	return false
}
