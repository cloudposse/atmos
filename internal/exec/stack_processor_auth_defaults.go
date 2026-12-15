package exec

import (
	"strings"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// clearGlobalDefaultsSupersededByStack applies "more specific wins" to default identities once every YAML
// function in a component's `auth` section is evaluated. The merge of the layers settles a literal
// `default: true` that a stack layer sets, but a `default` that is a function is only known after evaluation.
// When an identity that is not a default of atmos.yaml has resolved to `default: true`, the stack has chosen
// the default, so the defaults that atmos.yaml declares are cleared and a single default remains.
func clearGlobalDefaultsSupersededByStack(atmosConfig *schema.AtmosConfiguration, componentSection map[string]any) {
	if atmosConfig == nil {
		return
	}
	authSection, _ := componentSection[cfg.AuthSectionName].(map[string]any)
	identities, _ := authSection["identities"].(map[string]any)
	if !stackChoseDefault(atmosConfig, identities) {
		return
	}
	for name, identity := range identities {
		entry, ok := identity.(map[string]any)
		if ok && entry["default"] == true && isGlobalDefaultIdentity(atmosConfig, name) {
			entry["default"] = false
		}
	}
}

// stackChoseDefault reports whether an identity that atmos.yaml does not mark as a default is the default.
func stackChoseDefault(atmosConfig *schema.AtmosConfiguration, identities map[string]any) bool {
	for name, identity := range identities {
		entry, ok := identity.(map[string]any)
		if ok && entry["default"] == true && !isGlobalDefaultIdentity(atmosConfig, name) {
			return true
		}
	}
	return false
}

// isGlobalDefaultIdentity reports whether atmos.yaml marks the identity as a default. Identity names are
// case-insensitive.
func isGlobalDefaultIdentity(atmosConfig *schema.AtmosConfiguration, name string) bool {
	for globalName, identity := range atmosConfig.Auth.Identities {
		if identity.Default && strings.EqualFold(globalName, name) {
			return true
		}
	}
	return false
}
