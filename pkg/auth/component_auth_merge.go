package auth

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// MergeComponentAuth merges the `auth` section of atmos.yaml with the auth layers of a component, from the
// least to the most specific.
//
// A layer that marks a default identity supersedes the defaults of the less specific layers, and the
// identities of every stack layer are aligned to the spelling the atmos.yaml section uses, as identity
// names are case-insensitive: a component identity `ADMIN` then overrides the global `admin` instead of
// being merged next to it.
//
// Returns the merge's *merge.DeferredMergeContext alongside the merged map, so deferred YAML functions
// embedded in `auth:` blocks can be resolved with every layer's contribution. The context records the
// identities whose default marker is inherited from atmos.yaml, for ClearInheritedDefaults.
func MergeComponentAuth(atmosConfig *schema.AtmosConfiguration, globalAuthConfig map[string]any, layers []map[string]any) (map[string]any, *merge.DeferredMergeContext, error) {
	defer perf.Track(atmosConfig, "auth.MergeComponentAuth")()

	// Use the pre-converted global auth config to avoid race conditions.
	// The globalAuthConfig parameter is pre-converted from atmosConfig.Auth before parallel processing starts,
	// without a realm Atmos derived for the project (see GlobalAuthSectionForComponents).
	inputs := make([]map[string]any, 0, len(layers))
	inputs = append(inputs, globalAuthConfig)
	for _, layer := range layers {
		inputs = append(inputs, AlignIdentitySpellings(globalAuthConfig, layer))
	}
	mergedAuthConfig, mergeCtx, err := merge.MergeWithDeferred(atmosConfig, ClearSupersededAuthDefaults(inputs))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: merge auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}
	mergeCtx.InheritedMarkers = inheritedDefaultIdentities(globalAuthConfig, inputs[1:])

	// Write back unresolved function strings for callers that skip Stage 3; mergeCtx is also
	// returned to the caller so Stage 3 can resolve and deep-merge properly. See vars' comment in
	// mergeComponentConfigurations for why the nil-processor call and the returned context can
	// safely coexist.
	if err := merge.ApplyDeferredMerges(mergeCtx, mergedAuthConfig, atmosConfig, nil); err != nil {
		return nil, nil, fmt.Errorf("%w: apply deferred merges for auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}

	return mergedAuthConfig, mergeCtx, nil
}

// inheritedDefaultIdentities returns the identities that atmos.yaml marks as a default and that no stack layer
// mentions a `default` for. Their marker is inherited, so a default that a stack layer chooses may supersede it,
// while a marker that a layer declares itself never is. A layer that sets the identity, or the whole
// `identities` map, with a function may still declare a `default`; that is only known once the function is
// evaluated, so ClearInheritedDefaults checks the function's result.
func inheritedDefaultIdentities(globalAuthConfig map[string]any, stackLayers []map[string]any) map[string]bool {
	globalIdentities, _ := globalAuthConfig[authLayerIdentitiesKey].(map[string]any)
	inherited := map[string]bool{}
	for name, identity := range globalIdentities {
		if entry, ok := identity.(map[string]any); ok && entry[authLayerDefaultKey] == true && !layersDeclareDefault(stackLayers, name) {
			inherited[name] = true
		}
	}
	return inherited
}

// layersDeclareDefault reports whether any layer sets `default` on the identity, to any value.
func layersDeclareDefault(layers []map[string]any, name string) bool {
	for _, layer := range layers {
		identities, _ := layer[authLayerIdentitiesKey].(map[string]any)
		if entry, ok := identities[name].(map[string]any); ok {
			if _, declared := entry[authLayerDefaultKey]; declared {
				return true
			}
		}
	}
	return false
}
