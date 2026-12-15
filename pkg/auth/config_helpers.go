package auth

import (
	"fmt"
	"sort"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// CopyGlobalAuthConfig creates an independent copy of global auth configuration.
// Mutable integration and console settings are cloned so component-level merges
// cannot mutate the caller's global configuration.
func CopyGlobalAuthConfig(globalAuth *schema.AuthConfig) *schema.AuthConfig {
	if globalAuth == nil {
		return &schema.AuthConfig{}
	}

	config := &schema.AuthConfig{
		Realm:       globalAuth.Realm,
		RealmSource: globalAuth.RealmSource,
		Edition:     globalAuth.Edition,
		Logs:        globalAuth.Logs,
		Keyring: schema.KeyringConfig{
			Type: globalAuth.Keyring.Type,
		},
	}

	if globalAuth.Keyring.Spec != nil {
		config.Keyring.Spec = make(map[string]any, len(globalAuth.Keyring.Spec))
		for k, v := range globalAuth.Keyring.Spec {
			config.Keyring.Spec[k] = v
		}
	}

	if globalAuth.Providers != nil {
		config.Providers = make(map[string]schema.Provider, len(globalAuth.Providers))
		for k := range globalAuth.Providers {
			config.Providers[k] = globalAuth.Providers[k]
		}
	}

	if globalAuth.Identities != nil {
		config.Identities = make(map[string]schema.Identity, len(globalAuth.Identities))
		for k := range globalAuth.Identities {
			config.Identities[k] = globalAuth.Identities[k]
		}
	}

	if globalAuth.Console != nil {
		config.Console = &schema.AuthConsoleConfig{}
		if globalAuth.Console.Isolated != nil {
			isolated := *globalAuth.Console.Isolated
			config.Console.Isolated = &isolated
		}
	}

	if globalAuth.Integrations != nil {
		config.Integrations = make(map[string]schema.Integration, len(globalAuth.Integrations))
		for name, integration := range globalAuth.Integrations {
			config.Integrations[name] = copyIntegration(integration)
		}
	}

	if globalAuth.IdentityCaseMap != nil {
		config.IdentityCaseMap = make(map[string]string, len(globalAuth.IdentityCaseMap))
		for k, v := range globalAuth.IdentityCaseMap {
			config.IdentityCaseMap[k] = v
		}
	}

	return config
}

// copyIntegration clones an integration and all of its mutable nested configuration.
func copyIntegration(integration schema.Integration) schema.Integration {
	result := schema.Integration{Kind: integration.Kind}

	if integration.Via != nil {
		via := *integration.Via
		result.Via = &via
	}

	if integration.Spec != nil {
		spec := *integration.Spec
		if integration.Spec.AutoProvision != nil {
			autoProvision := *integration.Spec.AutoProvision
			spec.AutoProvision = &autoProvision
		}
		if integration.Spec.Registry != nil {
			registry := *integration.Spec.Registry
			spec.Registry = &registry
		}
		if integration.Spec.Cluster != nil {
			cluster := *integration.Spec.Cluster
			if integration.Spec.Cluster.Kubeconfig != nil {
				kubeconfig := *integration.Spec.Cluster.Kubeconfig
				cluster.Kubeconfig = &kubeconfig
			}
			spec.Cluster = &cluster
		}
		if integration.Spec.Repos != nil {
			spec.Repos = append([]string(nil), integration.Spec.Repos...)
		}
		if integration.Spec.RevokeOnExit != nil {
			revokeOnExit := *integration.Spec.RevokeOnExit
			spec.RevokeOnExit = &revokeOnExit
		}
		result.Spec = &spec
	}

	return result
}

// AuthConfigToMap converts AuthConfig struct to map[string]any for deep merging.
// Uses mapstructure to convert struct fields according to mapstructure tags.
func AuthConfigToMap(authConfig *schema.AuthConfig) (map[string]any, error) {
	if authConfig == nil {
		return make(map[string]any), nil
	}

	var result map[string]any
	if err := mapstructure.Decode(authConfig, &result); err != nil {
		return nil, fmt.Errorf("%w: auth config struct to map: %w", errUtils.ErrEncode, err)
	}

	return result, nil
}

// RestoreComponentAuthMetadata restores the runtime metadata that an auth config loses when it
// is decoded from a component's auth section. The edition pin has no serialized field, so a
// decoded config carries an empty pin, which reads as an unpinned project, until the project's
// edition is copied back. Call it after every such decode and before creating an auth manager.
func RestoreComponentAuthMetadata(authConfig *schema.AuthConfig, atmosConfig *schema.AtmosConfiguration) {
	if authConfig == nil || atmosConfig == nil {
		return
	}
	authConfig.Edition = atmosConfig.Edition
	restoreRealm(authConfig, &atmosConfig.Auth)
}

// restoreRealm gives a decoded component auth section the project's realm when it has none, and the source
// of the project's realm when it carries that same explicitly configured realm. Any other realm is one the
// component sets, so it is a configured realm. The source has no serialized field, so without this a realm that was only
// derived from the configuration path would be taken for an explicit one.
func restoreRealm(authConfig, projectAuth *schema.AuthConfig) {
	switch {
	case authConfig.Realm == "":
		authConfig.Realm = projectAuth.Realm
		authConfig.RealmSource = projectAuth.RealmSource
	case isGlobalRealm(projectAuth, authConfig.Realm):
		authConfig.RealmSource = projectAuth.RealmSource
	default:
		authConfig.RealmSource = realm.SourceConfig
	}
}

// MergeComponentAuthConfig merges component-level auth config with global auth config.
// Returns the merged AuthConfig with component overrides applied.
//
// When the component auth section declares any identity with `default: true`,
// all existing `default: true` flags in the global auth config are cleared
// before merging. This ensures the component-level default wins over the
// global default (matching Atmos inheritance semantics: more specific config
// overrides more general). Without this step, a global default and a
// component-level default would both survive the deep merge, causing
// "multiple default identities" prompts or errors.
func MergeComponentAuthConfig(
	atmosConfig *schema.AtmosConfiguration,
	globalAuthConfig *schema.AuthConfig,
	componentAuthSection map[string]any,
) (*schema.AuthConfig, error) {
	// Work on a copy so the caller's globalAuthConfig is never mutated.
	// MergeComponentAuthFromConfig already passes a copy, but copying here
	// makes MergeComponentAuthConfig safe for any future direct caller too.
	workingGlobalAuth := CopyGlobalAuthConfig(globalAuthConfig)

	// Normalize default-only component identity markers before they can be
	// materialized as incomplete identities by the deep merge.
	normalizedComponentAuth, err := normalizeComponentIdentityDefaultMarkers(workingGlobalAuth, componentAuthSection)
	if err != nil {
		return nil, err
	}

	// If the component declares its own default identity, clear any existing
	// defaults from the working copy so the component-level default wins.
	// This matches the precedence pattern used by MergeStackAuthDefaults in
	// pkg/config/stack_auth_loader.go.
	if componentAuthHasDefault(normalizedComponentAuth) {
		clearExistingIdentityDefaults(workingGlobalAuth)
	}

	// Convert global auth config to map for deep merging.
	globalAuthMap, err := AuthConfigToMap(workingGlobalAuth)
	if err != nil {
		return nil, err
	}

	// Deep merge global and component auth configs.
	// Component config takes precedence and can override parts of identities/providers (not just whole objects).
	mergedMap, err := merge.Merge(atmosConfig, []map[string]any{globalAuthMap, normalizedComponentAuth})
	if err != nil {
		return nil, fmt.Errorf("%w: global and component auth configs: %w", errUtils.ErrMerge, err)
	}

	// Convert merged map back to AuthConfig struct.
	var finalAuthConfig schema.AuthConfig
	if err := mapstructure.Decode(mergedMap, &finalAuthConfig); err != nil {
		return nil, fmt.Errorf("%w: auth config map to struct: %w", errUtils.ErrDecode, err)
	}

	// RealmSource is runtime metadata with no serialized field, so it is lost in the map round
	// trip. Restore it so credential stores can tell an explicit realm from the auto-derived one.
	// A realm the component itself sets is explicit.
	finalAuthConfig.RealmSource = workingGlobalAuth.RealmSource
	// The edition pin is project-wide runtime metadata, lost in the same round trip.
	finalAuthConfig.Edition = workingGlobalAuth.Edition
	if v, ok := normalizedComponentAuth["realm"].(string); ok && v != "" && !isGlobalRealm(workingGlobalAuth, v) {
		finalAuthConfig.RealmSource = realm.SourceConfig
	}

	// Rebuild IdentityCaseMap to include both global and component identities.
	// IdentityCaseMap is runtime metadata that gets lost during map conversion
	// because it has mapstructure:"-" tag. We need to rebuild it from the merged result
	// to ensure case-insensitive lookups work for all identities (global + component).
	if globalAuthConfig != nil && globalAuthConfig.IdentityCaseMap != nil {
		// Create a copy to avoid mutating the caller's state.
		finalAuthConfig.IdentityCaseMap = make(map[string]string, len(globalAuthConfig.IdentityCaseMap))
		for k, v := range globalAuthConfig.IdentityCaseMap {
			finalAuthConfig.IdentityCaseMap[k] = v
		}
	}
	if finalAuthConfig.IdentityCaseMap == nil {
		finalAuthConfig.IdentityCaseMap = make(map[string]string, len(finalAuthConfig.Identities))
	}
	// Add entries for all identities in the merged result.
	for name := range finalAuthConfig.Identities {
		lowered := strings.ToLower(name)
		if _, ok := finalAuthConfig.IdentityCaseMap[lowered]; !ok {
			finalAuthConfig.IdentityCaseMap[lowered] = name
		}
	}

	return &finalAuthConfig, nil
}

// isGlobalRealm reports whether value is the explicitly configured realm of the global auth configuration, which
// a stored component auth section carries from the global layer. It keeps the source of that realm. A derived
// realm is never stored, so a component that repeats one has set it.
func isGlobalRealm(globalAuth *schema.AuthConfig, value string) bool {
	return globalAuth != nil && globalAuth.Realm == value && realm.IsExplicitSource(globalAuth.RealmSource)
}

// normalizeComponentIdentityDefaultMarkers removes component identity entries that are only
// `default: false` markers for identities absent from the active global auth configuration.
// It also rejects undefined `default: true` markers because they select an identity that cannot
// be authenticated. All other entries remain identity declarations and continue through the
// existing deep-merge and validation flow.
func normalizeComponentIdentityDefaultMarkers(
	globalAuth *schema.AuthConfig,
	componentAuth map[string]any,
) (map[string]any, error) {
	// Copy the top-level map and the identities map before filtering so callers' resolved component
	// configuration remains unchanged.
	normalized := make(map[string]any, len(componentAuth))
	for key, value := range componentAuth {
		normalized[key] = value
	}

	identities, ok := componentAuth["identities"].(map[string]any)
	if !ok {
		return normalized, nil
	}

	// Visit spellings in sorted order: several entries can canonicalize to the same global identity (identity names
	// are case-insensitive), and they are combined rather than left to map iteration order.
	identityNames := make([]string, 0, len(identities))
	for identityName := range identities {
		identityNames = append(identityNames, identityName)
	}
	sort.Strings(identityNames)

	normalizedIdentities := make(map[string]any, len(identities))
	for _, identityName := range identityNames {
		marker, err := resolveComponentIdentityMarker(globalAuth, identityName, identities[identityName])
		if err != nil {
			return nil, err
		}
		if !marker.keep {
			continue
		}
		if existing, collides := normalizedIdentities[marker.canonicalName]; collides {
			normalizedIdentities[marker.canonicalName] = combineCanonicalIdentityEntries(existing, marker.value)
			continue
		}
		normalizedIdentities[marker.canonicalName] = marker.value
	}

	normalized["identities"] = normalizedIdentities
	return normalized, nil
}

// combineCanonicalIdentityEntries combines two component identity entries that canonicalize to the same global
// identity, given in sorted spelling order. Map entries are merged recursively (see mergeIdentityFields), so nested
// maps such as `credentials` or `principal` keep the keys set under each spelling. When either entry carries a
// `default` marker the identity is the default if any of them marks it `default: true`, so a selected default is never
// lost to a conflicting `default: false` spelling. When either entry is not a map (for example an `!include` string),
// the first entry is kept. Neither input is mutated.
func combineCanonicalIdentityEntries(first, second any) any {
	firstEntry, firstIsMap := first.(map[string]any)
	secondEntry, secondIsMap := second.(map[string]any)
	if !firstIsMap || !secondIsMap {
		return first
	}

	combined := mergeIdentityFields(firstEntry, secondEntry)

	_, firstHasDefault := firstEntry[authLayerDefaultKey]
	_, secondHasDefault := secondEntry[authLayerDefaultKey]
	if firstHasDefault || secondHasDefault {
		combined[authLayerDefaultKey] = firstEntry[authLayerDefaultKey] == true || secondEntry[authLayerDefaultKey] == true
	}
	return combined
}

// mergeIdentityFields returns a new map with the fields of second merged over those of first. When both values for a
// key are maps they are merged recursively; otherwise the value from second wins (scalars and lists are last-wins).
// Nested maps are copied, so neither input is mutated and the result shares no maps with them.
func mergeIdentityFields(first, second map[string]any) map[string]any {
	// Size from first only: the map grows for keys that exist only in second, and summing the two lengths in the
	// allocation size could overflow.
	merged := make(map[string]any, len(first))
	for key, value := range first {
		merged[key] = copyIdentityFieldValue(value)
	}
	for key, value := range second {
		firstMap, firstIsMap := merged[key].(map[string]any)
		secondMap, secondIsMap := value.(map[string]any)
		if firstIsMap && secondIsMap {
			merged[key] = mergeIdentityFields(firstMap, secondMap)
			continue
		}
		merged[key] = copyIdentityFieldValue(value)
	}
	return merged
}

// copyIdentityFieldValue returns a copy of value when it is a map (recursively), and value itself otherwise.
func copyIdentityFieldValue(value any) any {
	nested, ok := value.(map[string]any)
	if !ok {
		return value
	}
	return mergeIdentityFields(nested, nil)
}

// componentIdentityMarker is the classification of a single component
// identity entry, returned by resolveComponentIdentityMarker.
type componentIdentityMarker struct {
	// canonicalName is the key to write value back under: the globally-configured
	// casing when the entry resolves to a global identity, otherwise identityName unchanged.
	canonicalName string
	// value is what to store under canonicalName; nil when keep is false.
	value any
	// keep reports whether this entry should remain in the normalized identities map.
	keep bool
}

// resolveComponentIdentityMarker classifies a single component identity entry: entries that
// aren't bare `default` markers, or that reference an identity defined in the active global
// auth configuration, pass through unchanged (keep=true). An undefined `default: false` marker
// has no identity to override and is dropped (keep=false). An undefined `default: true` marker
// selects an identity that cannot be authenticated and is rejected.
//
// Global identity names are resolved case-insensitively via globalAuth.IdentityCaseMap (Viper
// lower-cases config keys during load, so a component marker's own casing, e.g. "IDENTITY",
// otherwise never matches globalAuth.Identities' "identity" key). The returned canonicalName
// is the globally-configured casing so callers write markers back under the same key as the
// identity they're overriding, rather than creating a separate, differently-cased entry.
func resolveComponentIdentityMarker(
	globalAuth *schema.AuthConfig,
	identityName string,
	rawIdentity any,
) (componentIdentityMarker, error) {
	identity, isIdentityMap := rawIdentity.(map[string]any)
	defaultValue, hasDefault := identity["default"]
	isDefault, isBooleanDefault := defaultValue.(bool)

	// Entries are markers only when they contain exactly one boolean `default` field. Any other entry is kept as-is,
	// but an entry that names a global identity under a different spelling (identity names are case-insensitive) is
	// written back under the global spelling, so a partial override merges into that identity instead of creating a
	// second, differently-cased identity without its kind and credentials.
	if !isIdentityMap || len(identity) != 1 || !hasDefault || !isBooleanDefault {
		canonicalName := identityName
		if resolved, ok := resolveGlobalIdentityKey(globalAuth, identityName); ok {
			canonicalName = resolved
		}
		return componentIdentityMarker{canonicalName: canonicalName, value: rawIdentity, keep: true}, nil
	}

	if resolved, ok := resolveGlobalIdentityKey(globalAuth, identityName); ok {
		return componentIdentityMarker{canonicalName: resolved, value: rawIdentity, keep: true}, nil
	}

	if !isDefault {
		// An undefined false-only marker has no identity to override and must not create one.
		return componentIdentityMarker{canonicalName: identityName, keep: false}, nil
	}

	return componentIdentityMarker{}, errUtils.Build(errUtils.ErrInvalidIdentityConfig).
		WithExplanationf("Component default identity %q is not defined in the active global auth configuration", identityName).
		WithHint("Define the identity in atmos.yaml or the active profile, or select an existing identity").
		WithContext("identity", identityName).
		WithExitCode(1).
		Err()
}

// resolveGlobalIdentityKey looks up identityName in globalAuth.Identities, first as an exact
// match (also covers callers, e.g. tests, that build Identities directly without populating
// IdentityCaseMap), then case-insensitively via IdentityCaseMap. Returns the identity's own key
// in Identities and whether a match was found.
func resolveGlobalIdentityKey(globalAuth *schema.AuthConfig, identityName string) (string, bool) {
	if globalAuth == nil {
		return "", false
	}
	if _, ok := globalAuth.Identities[identityName]; ok {
		return identityName, true
	}
	resolved, ok := globalAuth.IdentityCaseMap[strings.ToLower(identityName)]
	if !ok {
		return "", false
	}
	if _, ok := globalAuth.Identities[resolved]; !ok {
		return "", false
	}
	return resolved, true
}

// MergeComponentAuthFromConfig merges component-specific auth config from component configuration
// with global auth config. This allows components to define their own auth identities and defaults
// in stack configurations.
//
// Parameters:
//   - globalAuth: Global auth configuration from atmos.yaml
//   - componentConfig: The full component configuration map (from ExecuteDescribeComponent or similar)
//   - atmosConfig: AtmosConfiguration for merge settings
//   - authSectionName: The name of the auth section in component config (typically "auth")
//
// Returns:
//   - Merged AuthConfig with component overrides applied
//   - Global auth config if no component auth section found
func MergeComponentAuthFromConfig(
	globalAuth *schema.AuthConfig,
	componentConfig map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	authSectionName string,
) (*schema.AuthConfig, error) {
	// Start with a copy of global auth config.
	mergedAuthConfig := CopyGlobalAuthConfig(globalAuth)

	// Return global config if no component config provided.
	if componentConfig == nil {
		return mergedAuthConfig, nil
	}

	// Extract auth section from component config.
	componentAuthSection, ok := componentConfig[authSectionName].(map[string]any)
	if !ok || componentAuthSection == nil {
		return mergedAuthConfig, nil
	}

	// Merge component auth with global auth.
	return MergeComponentAuthConfig(atmosConfig, mergedAuthConfig, componentAuthSection)
}

// MergeStoredComponentAuthFromConfig merges the auth section of a component configuration that the stack
// processor produced with the global auth configuration. The stored section already includes the `auth` layer
// of atmos.yaml, so a list in it is authoritative: under the append list merge strategy, merging the global
// layer again would repeat its entries. Maps still merge, so settings the section does not carry (such as the
// keyring) come from the global configuration. Use MergeComponentAuthFromConfig for a section that does not
// include the global layer.
func MergeStoredComponentAuthFromConfig(
	globalAuth *schema.AuthConfig,
	componentConfig map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	authSectionName string,
) (*schema.AuthConfig, error) {
	defer perf.Track(atmosConfig, "auth.MergeStoredComponentAuthFromConfig")()

	// Lists of the stored section replace the global ones; every other setting merges as usual.
	replacing := schema.AtmosConfiguration{}
	if atmosConfig != nil {
		replacing = *atmosConfig
	}
	replacing.Settings.ListMergeStrategy = merge.ListMergeStrategyReplace
	return MergeComponentAuthFromConfig(globalAuth, componentConfig, &replacing, authSectionName)
}

// componentAuthHasDefault checks whether a component-level auth section
// (as a raw map from the stack processor) contains any identity with
// `default: true`. This is used to decide whether to clear global defaults
// before merging.
func componentAuthHasDefault(componentAuth map[string]any) bool {
	identities, ok := componentAuth["identities"].(map[string]any)
	if !ok {
		return false
	}
	for _, identity := range identities {
		identityMap, ok := identity.(map[string]any)
		if !ok {
			continue
		}
		if d, ok := identityMap["default"]; ok && d == true {
			return true
		}
	}
	return false
}

// clearExistingIdentityDefaults removes the `Default` flag from all
// identities in an AuthConfig struct. Called before merging when the
// component-level auth declares its own default, so the component-level
// default wins cleanly without producing "multiple defaults" conflicts.
func clearExistingIdentityDefaults(authConfig *schema.AuthConfig) {
	if authConfig == nil {
		return
	}
	for name, identity := range authConfig.Identities {
		if identity.Default {
			identity.Default = false
			authConfig.Identities[name] = identity
		}
	}
}

// Raw auth-layer keys shared by the default-identity helpers.
const (
	authLayerIdentitiesKey = "identities"
	authLayerDefaultKey    = "default"
)

// ClearSupersededAuthDefaults applies "more specific wins" to `default: true`
// identity markers across raw auth layers ordered from least to most specific
// (for example stack-level, base component, component, overrides). When a layer
// marks an identity as default, every less specific layer's `default: true`
// markers are replaced with `default: false`, so a single default survives the
// deep merge instead of both silently surviving and leaving the choice ambiguous.
//
// Layers are never mutated: layers that need changes are returned as copies, and
// the others are returned as-is. A layer's own markers are never cleared by itself.
func ClearSupersededAuthDefaults(layers []map[string]any) []map[string]any {
	defer perf.Track(nil, "auth.ClearSupersededAuthDefaults")()

	result := make([]map[string]any, len(layers))
	copy(result, layers)
	// Walk from the most specific layer down, remembering whether a more specific layer declares a default.
	superseded := false
	for i := len(layers) - 1; i >= 0; i-- {
		if superseded {
			result[i] = withoutDefaultMarkers(layers[i])
		}
		if componentAuthHasDefault(layers[i]) {
			superseded = true
		}
	}
	return result
}

// withoutDefaultMarkers returns a copy of an auth layer whose `default: true` identity markers are false.
func withoutDefaultMarkers(layer map[string]any) map[string]any {
	identities, ok := layer[authLayerIdentitiesKey].(map[string]any)
	if !ok || !componentAuthHasDefault(layer) {
		return layer
	}
	clearedIdentities := make(map[string]any, len(identities))
	for name, raw := range identities {
		clearedIdentities[name] = raw
		entry, isMap := raw.(map[string]any)
		if !isMap || entry[authLayerDefaultKey] != true {
			continue
		}
		cleared := make(map[string]any, len(entry))
		for key, value := range entry {
			cleared[key] = value
		}
		cleared[authLayerDefaultKey] = false
		clearedIdentities[name] = cleared
	}
	cleared := make(map[string]any, len(layer))
	for key, value := range layer {
		cleared[key] = value
	}
	cleared[authLayerIdentitiesKey] = clearedIdentities
	return cleared
}
