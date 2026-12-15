package exec

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	cfnmanifest "github.com/cloudposse/atmos/pkg/component/aws/cloudformation/manifest"
	cfg "github.com/cloudposse/atmos/pkg/config"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets"
)

// tagSecretsScopes stamps the position-derived scope onto each secrets layer before merging: the
// stack-level (global) layer is `stack`-scoped, every component-level layer (base, component,
// overrides) is `instance`-scoped. It returns the layers in merge order (lowest→highest priority).
// A declaration whose explicit `scope` conflicts with its position is rejected as invalid secrets.
func tagSecretsScopes(global, base, component, overrides map[string]any) ([]map[string]any, error) {
	defer perf.Track(nil, "exec.tagSecretsScopes")()

	layers := []struct {
		section map[string]any
		scope   secrets.Scope
	}{
		{global, secrets.ScopeStack},
		{base, secrets.ScopeInstance},
		{component, secrets.ScopeInstance},
		{overrides, secrets.ScopeInstance},
	}
	out := make([]map[string]any, 0, len(layers))
	for _, l := range layers {
		tagged, err := secrets.TagScope(l.section, l.scope)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidComponentSecrets, err)
		}
		out = append(out, tagged)
	}
	return out, nil
}

// effectiveAtmosConfig returns an *AtmosConfiguration suitable for merging this
// component's sections. If any settings layer overrides list_merge_strategy, a
// shallow copy is returned with the new value; otherwise base is returned as-is
// (no allocation). Layers are applied in order — later entries win — matching
// the same precedence used when merging the settings section itself.
//
// Only Settings.ListMergeStrategy is written on the copy; all other fields
// remain shared with base. Do not mutate any other field on the returned copy
// without converting this to a deep copy first.
func effectiveAtmosConfig(base *schema.AtmosConfiguration, settingsLayers ...map[string]any) *schema.AtmosConfiguration {
	strategy := base.Settings.ListMergeStrategy
	for _, layer := range settingsLayers {
		if v, ok := layer["list_merge_strategy"].(string); ok && v != "" {
			strategy = v
		}
	}
	if strategy == base.Settings.ListMergeStrategy {
		return base
	}
	cfgCopy := *base
	cfgCopy.Settings.ListMergeStrategy = strategy
	return &cfgCopy
}

// mergeComponentConfigurations merges component configurations (vars, settings, env, etc.).
//
// Returns the merged component map alongside a ComponentDeferredContexts bundle (one
// *merge.DeferredMergeContext per deferred-eligible section) so a later, per-invocation stage
// (processStacks in utils.go) can resolve deferred YAML functions (!template, !terraform.output,
// !labels, etc.) with a real processor and deep-merge the result against any concrete override at
// the same path. This function itself only prevents type-conflict panics during the raw
// structural merge and writes back each deferred path's unresolved function string via a
// nil-processor ApplyDeferredMerges call (so callers that never reach Stage 3, e.g. `describe
// component` without --process-yaml-functions, still see the literal function string rather than
// a bare nil placeholder) — it deliberately does not RESOLVE deferred functions itself (that
// requires per-invocation auth context and template context this function, running during the
// shared FindStacksMap cache build, does not have); see the deferred-merge completion plan in
// docs/prd/deferred-yaml-functions-evaluation-in-merge.md.
//
//nolint:gocognit,nestif,revive,cyclop,funlen // Complex configuration merging logic with multiple component types.
func mergeComponentConfigurations(atmosConfig *schema.AtmosConfiguration, opts *ComponentProcessorOptions, result *ComponentProcessorResult) (map[string]any, ComponentDeferredContexts, error) {
	defer perf.Track(atmosConfig, "exec.mergeComponentConfigurations")()

	deferredContexts := make(ComponentDeferredContexts)

	// Drop the layers below each section set to `!unset` before merging.
	opts, result = dropUnsetSectionLayers(opts, result)

	// Resolve the effective list_merge_strategy for this component before any merge.
	// Component-level settings (at any inheritance level) override the global atmos.yaml
	// setting, so individual components can opt into a different list merge behavior
	// without changing the global configuration. The layers are applied lowest-to-highest
	// priority: global settings → base component settings → component settings → overrides.
	// Using a local config copy avoids mutating the shared atmosConfig.
	mergeConfig := effectiveAtmosConfig(
		atmosConfig,
		opts.GlobalSettings,
		result.BaseComponentSettings,
		result.ComponentSettings,
		result.ComponentOverridesSettings,
	)

	// Merge settings using deferred merge to handle YAML functions.
	finalComponentSettings, settingsCtx, err := m.MergeWithDeferred(
		mergeConfig,
		[]map[string]any{
			opts.GlobalSettings,
			result.BaseComponentSettings,
			result.ComponentSettings,
			result.ComponentOverridesSettings,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	// Write back unresolved function strings for callers that skip Stage 3. See vars above.
	if err := m.ApplyDeferredMerges(settingsCtx, finalComponentSettings, mergeConfig, nil); err != nil {
		return nil, nil, err
	}
	deferredContexts[cfg.SettingsSectionName] = settingsCtx

	// Adapters may map a stack variable to a differently named module input.
	// Resolve these after imports and mixins have supplied the stack variables,
	// but before the component and its overrides are merged.
	inputs, err := providerInputVars(atmosConfig, opts, result, finalComponentSettings)
	if err != nil {
		return nil, nil, err
	}
	// Merge vars using deferred merge to handle YAML functions.
	finalComponentVars, varsCtx, err := m.MergeWithDeferred(
		mergeConfig,
		[]map[string]any{
			inputs.values,
			result.BaseComponentVars,
			result.ComponentVars,
			result.ComponentOverridesVars,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	// Write back each deferred path's unresolved function string (nil processor: no resolution,
	// just structural placement) so callers that never reach Stage 3 (processYamlFunctions=false —
	// e.g. `describe component` without --process-yaml-functions) still see the literal function
	// string rather than a bare nil placeholder. Stage 3 (processStacks, per-invocation) later
	// resolves and deep-merges properly using the context collected below, via a real processor
	// operating on a clone — this nil-processor call never mutates varsCtx's DeferredValue
	// pointees (ApplyDeferredMerges only clones/mutates when processor != nil), so it's safe to
	// reuse the same context for both. See mergeComponentConfigurations' doc comment.
	if err := m.ApplyDeferredMerges(varsCtx, finalComponentVars, mergeConfig, nil); err != nil {
		return nil, nil, err
	}
	varsCtx.FieldConversions = inputs.conversions
	deferredContexts[cfg.VarsSectionName] = varsCtx

	// Merge env using deferred merge to handle YAML functions.
	finalComponentEnv, envCtx, err := m.MergeWithDeferred(
		mergeConfig,
		[]map[string]any{
			opts.GlobalEnv,
			result.BaseComponentEnv,
			result.ComponentEnv,
			result.ComponentOverridesEnv,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	// Write back unresolved function strings for callers that skip Stage 3. See vars above.
	if err := m.ApplyDeferredMerges(envCtx, finalComponentEnv, mergeConfig, nil); err != nil {
		return nil, nil, err
	}
	deferredContexts[cfg.EnvSectionName] = envCtx

	// Merge auth using deferred merge to handle YAML functions. The `auth` section of atmos.yaml is merged
	// into the component's auth for every component type, so describe output shows the same identities
	// and providers that authentication uses at runtime. It is the lowest layer of a single merge with the
	// stack layers, so the deferred contributions of every layer are kept for the function-evaluation stage.
	finalComponentAuth, authCtx, err := processAuthConfig(
		mergeConfig,
		opts.AtmosGlobalAuthMap,
		[]map[string]any{
			opts.GlobalAuth,
			result.BaseComponentAuth,
			result.ComponentAuth,
			result.ComponentOverridesAuth,
		},
	)
	if err != nil {
		return nil, nil, err
	}
	deferredContexts[cfg.AuthSectionName] = authCtx

	// Terraform-specific: merge providers using deferred merge.
	var finalComponentProviders map[string]any
	if opts.ComponentType == cfg.TerraformComponentType {
		var providersCtx *m.DeferredMergeContext
		finalComponentProviders, providersCtx, err = m.MergeWithDeferred(
			mergeConfig,
			[]map[string]any{
				opts.TerraformProviders,
				result.BaseComponentProviders,
				result.ComponentProviders,
				result.ComponentOverridesProviders,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Write back unresolved function strings for callers that skip Stage 3. See vars above.
		if err := m.ApplyDeferredMerges(providersCtx, finalComponentProviders, mergeConfig, nil); err != nil {
			return nil, nil, err
		}
		deferredContexts[cfg.ProvidersSectionName] = providersCtx
	}

	// Terraform-specific: merge required_providers using deferred merge (DEV-3124).
	var finalComponentRequiredProviders map[string]any
	if opts.ComponentType == cfg.TerraformComponentType {
		var requiredProvidersCtx *m.DeferredMergeContext
		finalComponentRequiredProviders, requiredProvidersCtx, err = m.MergeWithDeferred(
			mergeConfig,
			[]map[string]any{
				opts.TerraformRequiredProviders,
				result.BaseComponentRequiredProviders,
				result.ComponentRequiredProviders,
				result.ComponentOverridesRequiredProviders,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Write back unresolved function strings for callers that skip Stage 3. See vars above.
		if err := m.ApplyDeferredMerges(requiredProvidersCtx, finalComponentRequiredProviders, mergeConfig, nil); err != nil {
			return nil, nil, err
		}
		deferredContexts[cfg.RequiredProvidersSectionName] = requiredProvidersCtx
	}

	// Terraform-specific: resolve required_version (DEV-3124).
	// Uses the same precedence as command: global -> base component -> component -> overrides.
	var finalComponentRequiredVersion string
	if opts.ComponentType == cfg.TerraformComponentType {
		if opts.TerraformRequiredVersion != "" {
			finalComponentRequiredVersion = opts.TerraformRequiredVersion
		}
		if result.BaseComponentRequiredVersion != "" {
			finalComponentRequiredVersion = result.BaseComponentRequiredVersion
		}
		if result.ComponentRequiredVersion != "" {
			finalComponentRequiredVersion = result.ComponentRequiredVersion
		}
		if result.ComponentOverridesRequiredVersion != "" {
			finalComponentRequiredVersion = result.ComponentOverridesRequiredVersion
		}
	}

	// Merge hooks using deferred merge for component types with lifecycle hooks.
	var finalComponentHooks map[string]any
	if supportsComponentHooks(opts.ComponentType) {
		var hooksCtx *m.DeferredMergeContext
		finalComponentHooks, hooksCtx, err = m.MergeWithDeferred(
			mergeConfig,
			[]map[string]any{
				opts.GlobalAndTerraformHooks,
				result.BaseComponentHooks,
				result.ComponentHooks,
				result.ComponentOverridesHooks,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Write back unresolved function strings for callers that skip Stage 3. See vars above.
		if err := m.ApplyDeferredMerges(hooksCtx, finalComponentHooks, mergeConfig, nil); err != nil {
			return nil, nil, err
		}
		deferredContexts[cfg.HooksSectionName] = hooksCtx
	}

	// Terraform-specific: merge test configuration.
	var finalComponentTest map[string]any
	var finalComponentMocks map[string]any
	if opts.ComponentType == cfg.TerraformComponentType {
		var testCtx *m.DeferredMergeContext
		finalComponentTest, testCtx, err = m.MergeWithDeferred(
			mergeConfig,
			[]map[string]any{
				result.BaseComponentTest,
				result.ComponentTest,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Write back unresolved function strings for callers that skip Stage 3. See vars above.
		if err := m.ApplyDeferredMerges(testCtx, finalComponentTest, mergeConfig, nil); err != nil {
			return nil, nil, err
		}
		deferredContexts[cfg.TestSectionName] = testCtx

		finalComponentMocks, err = m.Merge(mergeConfig, []map[string]any{
			result.BaseComponentMocks,
			result.ComponentMocks,
		})
		if err != nil {
			return nil, nil, err
		}
	}

	// Merge secrets declarations (global stack → base → component → overrides). Available for
	// all component types; inherits through the stack hierarchy like other sections. The
	// stack-level (global) `secrets:` block lets providers/declarations be defined once per stack.
	//
	// Scope is derived from position and stamped onto each declaration BEFORE the merge: the
	// global (stack-level) layer is `stack`-scoped, every component-level layer is `instance`-scoped.
	// "Most-specific wins" then resolves overrides — a component re-declaring a stack secret pulls it
	// to instance scope — and enforces the one-way rule, with no merge-engine changes.
	var finalComponentSecrets map[string]any
	if len(opts.GlobalSecrets) > 0 || len(result.BaseComponentSecrets) > 0 || len(result.ComponentSecrets) > 0 || len(result.ComponentOverridesSecrets) > 0 {
		scopedSecrets, err := tagSecretsScopes(opts.GlobalSecrets, result.BaseComponentSecrets, result.ComponentSecrets, result.ComponentOverridesSecrets)
		if err != nil {
			return nil, nil, err
		}
		finalComponentSecrets, err = m.Merge(mergeConfig, scopedSecrets)
		if err != nil {
			return nil, nil, err
		}
	}

	// Merge generate section using deferred merge.
	// Merge order (lowest to highest priority):
	// 1. Global + component-type-level generate
	// 2. Base component generate (from metadata.inherits)
	// 3. Component generate (component-specific generate section)
	// 4. Component overrides generate (from overrides section)
	var finalComponentGenerate map[string]any
	if supportsGenerate(opts.ComponentType) {
		var generateCtx *m.DeferredMergeContext
		finalComponentGenerate, generateCtx, err = m.MergeWithDeferred(
			mergeConfig,
			[]map[string]any{
				opts.GlobalAndTerraformGenerate,
				result.BaseComponentGenerate,
				result.ComponentGenerate,
				result.ComponentOverridesGenerate,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Write back unresolved function strings for callers that skip Stage 3. See vars above.
		if err := m.ApplyDeferredMerges(generateCtx, finalComponentGenerate, mergeConfig, nil); err != nil {
			return nil, nil, err
		}
		deferredContexts[cfg.GenerateSectionName] = generateCtx
	}

	// Merge flags section (terraform CLI execution flag defaults). Terraform-only,
	// no deferred/YAML-function support needed — these are simple scalar values.
	// Merge order (lowest to highest priority):
	// 1. atmos.yaml global default + stack-level `terraform: flags:` (opts.GlobalAndTerraformFlags)
	// 2. Base component flags (from metadata.inherits)
	// 3. Component flags (component-specific flags section)
	// 4. Component overrides flags (from overrides section)
	var finalComponentFlags map[string]any
	if opts.ComponentType == cfg.TerraformComponentType {
		finalComponentFlags, err = m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalAndTerraformFlags,
				result.BaseComponentFlags,
				result.ComponentFlags,
				result.ComponentOverridesFlags,
			},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	// Resolve the final executable command.
	// Check for the binary in the following order:
	// - `components.<type>.command` section in `atmos.yaml` CLI config file.
	// - global `<type>.command` section.
	// - base component(s) `command` section.
	// - component `command` section.
	// - `overrides.command` section.
	finalComponentCommand := opts.ComponentType
	if opts.ComponentType == cfg.TerraformComponentType && opts.AtmosConfig.Components.Terraform.Command != "" {
		finalComponentCommand = opts.AtmosConfig.Components.Terraform.Command
	}
	if opts.ComponentType == cfg.HelmfileComponentType && opts.AtmosConfig.Components.Helmfile.Command != "" {
		finalComponentCommand = opts.AtmosConfig.Components.Helmfile.Command
	}
	if opts.ComponentType == cfg.PackerComponentType && opts.AtmosConfig.Components.Packer.Command != "" {
		finalComponentCommand = opts.AtmosConfig.Components.Packer.Command
	}
	if opts.ComponentType == cfg.AnsibleComponentType && opts.AtmosConfig.Components.Ansible.Command != "" {
		finalComponentCommand = opts.AtmosConfig.Components.Ansible.Command
	}
	if opts.GlobalCommand != "" {
		finalComponentCommand = opts.GlobalCommand
	}
	if result.BaseComponentCommand != "" {
		finalComponentCommand = result.BaseComponentCommand
	}
	if result.ComponentCommand != "" {
		finalComponentCommand = result.ComponentCommand
	}
	if result.ComponentOverridesCommand != "" {
		finalComponentCommand = result.ComponentOverridesCommand
	}

	// Precedence (lowest to highest): stack-global Kubernetes defaults → base
	// component → component instance.
	finalComponentProvider := opts.GlobalKubernetesProvider
	if result.BaseComponentProvider != "" {
		finalComponentProvider = result.BaseComponentProvider
	}
	if result.ComponentProvider != "" {
		finalComponentProvider = result.ComponentProvider
	}

	finalComponentPaths, err := mergeComponentAnySection(
		mergeConfig,
		cfg.PathsSectionName,
		opts.GlobalKubernetesPaths,
		result.BaseComponentPaths,
		result.ComponentPaths,
	)
	if err != nil {
		return nil, nil, err
	}

	finalComponentManifests, err := mergeComponentAnySection(
		mergeConfig,
		cfg.ManifestsSectionName,
		opts.GlobalKubernetesManifests,
		result.BaseComponentManifests,
		result.ComponentManifests,
	)
	if err != nil {
		return nil, nil, err
	}

	finalComponentValidate, err := mergeComponentAnySection(
		mergeConfig,
		cfg.ValidateSectionName,
		opts.GlobalKubernetesValidate,
		result.BaseComponentValidate,
		result.ComponentValidate,
	)
	if err != nil {
		return nil, nil, err
	}

	var finalComponentRender map[string]any
	if opts.ComponentType == cfg.KubernetesComponentType {
		finalComponentRender, err = m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalKubernetesRender,
				result.BaseComponentRender,
				result.ComponentRender,
			},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	// Process settings integrations.
	finalSettings, err := processSettingsIntegrationsGithub(mergeConfig, finalComponentSettings)
	if err != nil {
		return nil, nil, err
	}
	// Record whether an enabled configuration provider supplies this component. Every ownership
	// check reads this marker, never the user's free-form `settings.configuration` data.
	atmosConfig.MarkConfigurationOwnership(opts.ComponentType, finalSettings)

	// Merge metadata (global + base component + component metadata).
	// Priority (lowest to highest): global (stack-wide) → metadata.inherits base chain → component instance.
	// Excluded from inheritance: 'inherits' and 'type' (already excluded during collection).
	finalComponentMetadata := result.ComponentMetadata
	metadataInheritEnabled := atmosConfig.Stacks.Inherit.IsMetadataInheritanceEnabled() && len(result.BaseComponentMetadata) > 0
	if len(opts.GlobalMetadata) > 0 || metadataInheritEnabled {
		layers := []map[string]any{opts.GlobalMetadata}
		if metadataInheritEnabled {
			layers = append(layers, result.BaseComponentMetadata)
		}
		layers = append(layers, result.ComponentMetadata)
		finalComponentMetadata, err = m.Merge(mergeConfig, layers)
		if err != nil {
			return nil, nil, err
		}
	}

	// Merge dependencies (global + base component + component dependencies).
	// Priority (lowest to highest): global/component-type → base component → component instance.
	var finalComponentDependencies map[string]any
	if len(opts.GlobalDependencies) > 0 || len(result.BaseComponentDependencies) > 0 || len(result.ComponentDependencies) > 0 {
		finalComponentDependencies, err = m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalDependencies,
				result.BaseComponentDependencies,
				result.ComponentDependencies,
			},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	// Merge locals (base component locals + component locals).
	// Component locals take precedence over base component locals.
	// Note: Locals are used for template processing, not passed to terraform/helmfile.
	var finalComponentLocals map[string]any
	if len(result.BaseComponentLocals) > 0 || len(result.ComponentLocals) > 0 {
		finalComponentLocals, err = m.Merge(
			mergeConfig,
			[]map[string]any{
				result.BaseComponentLocals,
				result.ComponentLocals,
			},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	// Merge retry config (global → base → component → overrides).
	// Deep-merge handles top-level scalars (max_attempts, backoff_strategy, ...).
	// The list-valued `conditions:` field follows the project's configured
	// `settings.list_merge_strategy` (default: replace), so by default a concrete
	// component's conditions list replaces the inherited one rather than extending it.
	// Users who want additive conditions can opt in by setting list_merge_strategy: append.
	var finalComponentRetry map[string]any
	if len(opts.GlobalComponentRetry) > 0 || len(result.BaseComponentRetry) > 0 || len(result.ComponentRetry) > 0 || len(result.ComponentOverridesRetry) > 0 {
		finalComponentRetry, err = m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalComponentRetry,
				result.BaseComponentRetry,
				result.ComponentRetry,
				result.ComponentOverridesRetry,
			},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	// Build final component map.
	comp := map[string]any{
		cfg.VarsSectionName:        finalComponentVars,
		cfg.SettingsSectionName:    finalSettings,
		cfg.EnvSectionName:         finalComponentEnv,
		cfg.AuthSectionName:        finalComponentAuth,
		cfg.CommandSectionName:     finalComponentCommand,
		cfg.InheritanceSectionName: result.ComponentInheritanceChain,
		cfg.MetadataSectionName:    finalComponentMetadata,
		cfg.OverridesSectionName:   result.ComponentOverrides,
	}

	// Add hooks for every component type that supports lifecycle hooks — kept
	// here in one place (rather than duplicated per type-specific block below)
	// so a new hooks-capable component type only needs to be added to
	// supportsComponentHooks.
	if supportsComponentHooks(opts.ComponentType) {
		comp[cfg.HooksSectionName] = finalComponentHooks
	}

	// Add dependencies if present.
	if len(finalComponentDependencies) > 0 {
		comp[cfg.DependenciesSectionName] = finalComponentDependencies
	}

	// Add locals if present (for template processing, not passed to terraform/helmfile).
	if len(finalComponentLocals) > 0 {
		comp[cfg.LocalsSectionName] = finalComponentLocals
	}

	// Add retry config if present.
	if len(finalComponentRetry) > 0 {
		comp[cfg.RetrySectionName] = finalComponentRetry
	}

	// Add secrets declarations if present (all component types).
	if len(finalComponentSecrets) > 0 {
		comp[cfg.SecretsSectionName] = finalComponentSecrets
	}

	// Terraform-specific: process backends and add Terraform-specific fields.
	if opts.ComponentType == cfg.TerraformComponentType {
		// Validate component-owned options while backend types are still nested and
		// component inheritance is distinguishable from stack-global defaults.
		markConfigurationBackendOverrides(result, finalSettings)
		backendLayers := componentBackendLayers(result, finalSettings)
		// Process backend configuration.
		finalComponentBackendType, finalComponentBackend, err := processTerraformBackend(
			&terraformBackendConfig{
				atmosConfig:                 atmosConfig,
				component:                   opts.Component,
				stackName:                   opts.StackName,
				baseComponentName:           result.BaseComponentName,
				componentMetadata:           finalComponentMetadata,
				globalBackendType:           opts.GlobalBackendType,
				globalBackendSection:        opts.GlobalBackendSection,
				baseComponentBackendType:    backendLayers.baseType,
				baseComponentBackendSection: backendLayers.baseSection,
				componentBackendType:        backendLayers.componentType,
				componentBackendSection:     backendLayers.componentSection,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Process remote state backend configuration.
		finalComponentRemoteStateBackendType, finalComponentRemoteStateBackend, err := processTerraformRemoteStateBackend(
			&remoteStateBackendConfig{
				atmosConfig:                            atmosConfig,
				component:                              opts.Component,
				stackName:                              opts.StackName,
				finalComponentBackendType:              finalComponentBackendType,
				finalComponentBackendSection:           map[string]any{finalComponentBackendType: finalComponentBackend},
				globalRemoteStateBackendType:           opts.GlobalRemoteStateBackendType,
				globalRemoteStateBackendSection:        opts.GlobalRemoteStateBackendSection,
				baseComponentRemoteStateBackendType:    result.BaseComponentRemoteStateBackendType,
				baseComponentRemoteStateBackendSection: result.BaseComponentRemoteStateBackendSection,
				componentRemoteStateBackendType:        result.ComponentRemoteStateBackendType,
				componentRemoteStateBackendSection:     result.ComponentRemoteStateBackendSection,
			},
		)
		if err != nil {
			return nil, nil, err
		}

		// Handle abstract components: remove spacelift workspace_enabled setting.
		componentIsAbstract := false
		if componentType, componentTypeAttributeExists := result.ComponentMetadata["type"].(string); componentTypeAttributeExists {
			if componentType == cfg.AbstractSectionName {
				componentIsAbstract = true
			}
		}
		if componentIsAbstract {
			if i, ok := finalSettings["spacelift"]; ok {
				spaceliftSettings, ok := i.(map[string]any)
				if !ok {
					return nil, nil, fmt.Errorf("%w: 'components.%s.%s.settings.spacelift'", errUtils.ErrInvalidSpaceLiftSettings, opts.ComponentType, opts.Component)
				}
				delete(spaceliftSettings, "workspace_enabled")
			}
		}

		// Add Terraform-specific fields to component map.
		comp[cfg.ProvidersSectionName] = finalComponentProviders
		comp[cfg.RequiredProvidersSectionName] = finalComponentRequiredProviders
		comp[cfg.RequiredVersionSectionName] = finalComponentRequiredVersion
		if len(finalComponentTest) > 0 {
			comp[cfg.TestSectionName] = finalComponentTest
		}
		if len(finalComponentMocks) > 0 {
			comp[cfg.MocksSectionName] = finalComponentMocks
		}
		comp[cfg.GenerateSectionName] = finalComponentGenerate
		comp[cfg.BackendTypeSectionName] = finalComponentBackendType
		comp[cfg.BackendSectionName] = finalComponentBackend
		comp[cfg.RemoteStateBackendTypeSectionName] = finalComponentRemoteStateBackendType
		comp[cfg.RemoteStateBackendSectionName] = finalComponentRemoteStateBackend
		if len(finalComponentFlags) > 0 {
			comp[cfg.FlagsSectionName] = finalComponentFlags
		}
	}

	if opts.ComponentType == cfg.KubernetesComponentType {
		if finalComponentProvider != "" {
			comp[cfg.ProviderSectionName] = finalComponentProvider
		}
		if finalComponentPaths != nil {
			comp[cfg.PathsSectionName] = finalComponentPaths
		}
		if finalComponentManifests != nil {
			comp[cfg.ManifestsSectionName] = finalComponentManifests
		}
		if len(finalComponentRender) > 0 {
			comp[cfg.RenderSectionName] = finalComponentRender
		}
		if finalComponentValidate != nil {
			comp[cfg.ValidateSectionName] = finalComponentValidate
		}
		comp[cfg.GenerateSectionName] = finalComponentGenerate
	}

	if opts.ComponentType == cfg.HelmComponentType {
		finalComponentHelm, err := m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalHelmLifecycle,
				result.BaseComponentHelm,
				result.ComponentHelm,
				result.ComponentOverridesHelm,
			},
		)
		if err != nil {
			return nil, nil, err
		}
		for key, value := range finalComponentHelm {
			comp[key] = value
		}
		comp[cfg.GenerateSectionName] = finalComponentGenerate
	}

	if opts.ComponentType == cfg.CloudFormationComponentType {
		finalComponentCloudFormation, err := m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalCloudFormationDefaults,
				opts.TypeCloudFormationDefaults,
				result.BaseComponentCloudFormation,
				result.ComponentCloudFormation,
				cfnmanifest.DefaultsSection(result.ComponentOverrides),
			},
		)
		if err != nil {
			return nil, nil, err
		}
		for key, value := range finalComponentCloudFormation {
			comp[key] = value
		}
	}

	// Merge the Helm CLI plugins list (helm and helmfile components).
	// Component-type defaults, base-component plugins, and concrete component plugins
	// are merged in increasing precedence; the configured list_merge_strategy
	// (default: replace) governs how the lists combine.
	if supportsPlugins(opts.ComponentType) {
		finalComponentPlugins, err := mergeComponentAnySection(
			mergeConfig,
			cfg.PluginsSectionName,
			opts.GlobalPlugins,
			result.BaseComponentPlugins,
			result.ComponentPlugins,
		)
		if err != nil {
			return nil, nil, err
		}
		if finalComponentPlugins != nil {
			comp[cfg.PluginsSectionName] = finalComponentPlugins
		}
	}

	// Process source and provision configuration.
	if supportsSourceProvision(opts.ComponentType) {
		finalComponentSource, err := m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalSourceSection,
				result.BaseComponentSourceSection,
				result.ComponentSourceSection,
			},
		)
		if err != nil {
			return nil, nil, err
		}
		comp[cfg.SourceSectionName] = finalComponentSource

		// Merge provision from global, base component, component, and overrides levels.
		// Priority (lowest to highest): global → base component → component → overrides.
		// The global layer (`opts.GlobalProvisionSection`) is the stack-level `terraform.provision`
		// (or `helmfile.provision`, etc.) block, which is where a global provision default belongs -
		// consistent with global `vars`, `metadata`, and `secrets`. See #3197.
		finalComponentProvision, err := m.Merge(
			mergeConfig,
			[]map[string]any{
				opts.GlobalProvisionSection,
				result.BaseComponentProvisionSection,
				result.ComponentProvision,
				result.ComponentOverridesProvision,
			},
		)
		if err != nil {
			return nil, nil, err
		}
		comp[cfg.ProvisionSectionName] = finalComponentProvision
	}

	// Add base component name if present.
	if result.BaseComponentName != "" {
		comp[cfg.ComponentSectionName] = result.BaseComponentName
	}

	return comp, deferredContexts, nil
}

func mergeComponentAnySection(atmosConfig *schema.AtmosConfiguration, key string, values ...any) (any, error) {
	sections := make([]map[string]any, 0, len(values))
	for _, value := range values {
		if value == nil {
			continue
		}
		sections = append(sections, map[string]any{key: value})
	}
	if len(sections) == 0 {
		return nil, nil
	}
	merged, err := m.Merge(atmosConfig, sections)
	if err != nil {
		return nil, err
	}
	return merged[key], nil
}

// processAuthConfig merges the `auth` section of atmos.yaml with the auth layers of a component, from the
// least to the most specific.
//
// A layer that marks a default identity supersedes the defaults of the less specific layers, and the
// identities of every stack layer are aligned to the spelling the atmos.yaml section uses, as identity
// names are case-insensitive: a component identity `ADMIN` then overrides the global `admin` instead of
// being merged next to it.
//
// Returns the merge's *merge.DeferredMergeContext alongside the merged map, so deferred YAML functions
// embedded in `auth:` blocks can be resolved with every layer's contribution.
func processAuthConfig(atmosConfig *schema.AtmosConfiguration, globalAuthConfig map[string]any, layers []map[string]any) (map[string]any, *m.DeferredMergeContext, error) {
	// Use the pre-converted global auth config to avoid race conditions.
	// The globalAuthConfig parameter is pre-converted from atmosConfig.Auth before parallel processing starts.
	inputs := make([]map[string]any, 0, len(layers))
	globalAuthConfig = withoutDerivedRealm(atmosConfig, globalAuthConfig)
	inputs = append(inputs, globalAuthConfig)
	for _, layer := range layers {
		inputs = append(inputs, auth.AlignIdentitySpellings(globalAuthConfig, layer))
	}
	mergedAuthConfig, mergeCtx, err := m.MergeWithDeferred(atmosConfig, auth.ClearSupersededAuthDefaults(inputs))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: merge auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}

	// Write back unresolved function strings for callers that skip Stage 3; mergeCtx is also
	// returned to the caller so Stage 3 can resolve and deep-merge properly. See vars' comment in
	// mergeComponentConfigurations for why the nil-processor call and the returned context can
	// safely coexist.
	if err := m.ApplyDeferredMerges(mergeCtx, mergedAuthConfig, atmosConfig, nil); err != nil {
		return nil, nil, fmt.Errorf("%w: apply deferred merges for auth config: %w", errUtils.ErrInvalidAuthConfig, err)
	}

	return mergedAuthConfig, mergeCtx, nil
}

// withoutDerivedRealm returns the global auth layer without a realm that Atmos derived for the project (from
// the configuration path, or the default). Only a realm that the environment or atmos.yaml sets belongs in a
// component's stored auth section: a derived one is path dependent, and stored there it would be taken for a
// realm the component configures. The map is shared by every component, so it is copied, not modified.
func withoutDerivedRealm(atmosConfig *schema.AtmosConfiguration, globalAuthConfig map[string]any) map[string]any {
	if _, hasRealm := globalAuthConfig["realm"]; !hasRealm || realm.IsExplicitSource(atmosConfig.Auth.RealmSource) {
		return globalAuthConfig
	}
	explicit := make(map[string]any, len(globalAuthConfig))
	for key, value := range globalAuthConfig {
		if key != "realm" {
			explicit[key] = value
		}
	}
	return explicit
}
