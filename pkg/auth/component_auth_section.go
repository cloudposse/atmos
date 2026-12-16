package auth

import (
	"encoding/json"
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// GlobalAuthSectionForComponents converts the atmos.yaml auth config into the map that the stack
// processor merges under every component's `auth` section. A config without providers, identities or
// integrations has no global layer.
//
// A realm is kept only when it was configured explicitly (auth.realm or ATMOS_AUTH_REALM). When
// no realm is configured, pkg/config stores a realm derived from the atmos.yaml path in
// auth.realm; copying that value into the component section would show a machine-specific hash in
// `describe component`, and a realm present in a component's auth section is treated as explicitly
// configured when the component is run.
func GlobalAuthSectionForComponents(authConfig *schema.AuthConfig) (map[string]any, error) {
	defer perf.Track(nil, "auth.GlobalAuthSectionForComponents")()

	section := map[string]any{}
	// Integrations alone are a global layer too: the runtime merge treats the stored section's lists as
	// authoritative, so leaving them out would drop the global entries of a list a stack extends.
	if authConfig == nil || (authConfig.Providers == nil && authConfig.Identities == nil && authConfig.Integrations == nil) {
		return section, nil
	}

	// JSON marshaling converts the nested structs to plain maps in one pass.
	jsonBytes, err := json.Marshal(authConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to marshal global auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}
	if err := json.Unmarshal(jsonBytes, &section); err != nil {
		return nil, fmt.Errorf("%w: failed to unmarshal global auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}

	if !realm.IsExplicitSource(authConfig.RealmSource) {
		delete(section, "realm")
	}
	return section, nil
}
