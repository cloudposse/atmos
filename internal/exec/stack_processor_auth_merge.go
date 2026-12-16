package exec

import (
	"github.com/cloudposse/atmos/pkg/auth"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// processAuthConfig merges the `auth` section of atmos.yaml with the auth layers of a component, from the
// least to the most specific. See auth.MergeComponentAuth for how default identities and identity spellings
// are settled across the layers.
//
// Returns the merge's *merge.DeferredMergeContext alongside the merged map, so deferred YAML functions
// embedded in `auth:` blocks can be resolved with every layer's contribution.
func processAuthConfig(atmosConfig *schema.AtmosConfiguration, globalAuthConfig map[string]any, layers []map[string]any) (map[string]any, *m.DeferredMergeContext, error) {
	return auth.MergeComponentAuth(atmosConfig, globalAuthConfig, layers)
}
