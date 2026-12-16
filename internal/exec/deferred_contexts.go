package exec

import (
	"fmt"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/deferred"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// ComponentDeferredContexts holds deferred sections for one component.
type ComponentDeferredContexts = component.ComponentDeferredContexts

// StackComponentDeferredContexts holds deferred sections by type and component.
type StackComponentDeferredContexts = component.StackComponentDeferredContexts

// AllStacksDeferredContexts holds deferred sections by stack.
type AllStacksDeferredContexts = component.AllStacksDeferredContexts

// cloneComponentSectionWithOverrides returns a fresh copy of raw (a component's complete merged
// section, straight from FindStacksMap) with overrides layered on top. Used by the terraform
// generate backends/varfiles batch flows so their ConfigAndStacksInfo.ComponentSection carries
// every section (auth, hooks, generate, required_providers, etc.), not just the ones the
// generator directly consumes — matching what the main describe/plan path (processStacks in
// utils.go) provides for deferred-YAML-function template rendering and structural resolution. A
// reduced map here would silently drop data for a deferred !template expression (or
// ProcessTmplWithDatasources render) that references an "unrelated" section. The raw argument is
// never mutated; the caller's later field writes land on the returned copy only.
func cloneComponentSectionWithOverrides(raw, overrides map[string]any) map[string]any {
	defer perf.Track(nil, "exec.cloneComponentSectionWithOverrides")()

	// Size from a single len(): a summed allocation size could overflow (CodeQL go/allocation-size-overflow).
	// The map grows for override keys that are not in raw.
	cloned := make(map[string]any, len(raw))
	for k, v := range raw {
		cloned[k] = v
	}
	for k, v := range overrides {
		cloned[k] = v
	}
	return cloned
}

// resolveDeferredYamlFunctions is Stage 3 of the deferred-merge pipeline: for each section with
// deferred YAML functions recovered from the FindStacksMap cache
// (configAndStacksInfo.DeferredMergeContexts), resolve them with a real
// TemplateAwareYAMLProcessor and deep-merge the result into configAndStacksInfo.ComponentSection,
// in place. See the call site in processStacks (utils.go) for why this must run where it does.
//
// The evalSections parameter is the opt-in evaluation-scope filter described on
// deferred.IsSectionRequired: nil (every caller except the `list` commands) resolves every section,
// exactly as before this parameter was added; a non-nil filter skips sections outside it
// entirely, leaving their deferred function strings unresolved.
func resolveDeferredYamlFunctions(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo *schema.ConfigAndStacksInfo,
	settingsSectionStruct *schema.Settings,
	componentTemplateContext map[string]any,
	skip []string,
	evalSections []string,
	warnings ...func(DegradationWarning),
) error {
	defer perf.Track(atmosConfig, "exec.resolveDeferredYamlFunctions")()

	compDctx, ok := configAndStacksInfo.DeferredMergeContexts.(ComponentDeferredContexts)
	if !ok || len(compDctx) == 0 {
		return nil
	}

	resolutionCtx := GetOrCreateResolutionContext()
	processor := NewTemplateAwareYAMLProcessor(&TemplateAwareYAMLProcessorOptions{
		AtmosConfig:              atmosConfig,
		ConfigAndStacksInfo:      configAndStacksInfo,
		SettingsSection:          *settingsSectionStruct,
		ComponentTemplateContext: componentTemplateContext,
		Skip:                     skip,
		ResolutionCtx:            resolutionCtx,
	})
	if len(warnings) > 0 && warnings[0] != nil {
		processor = &deferred.ValueProcessor{
			Inner:       processor,
			Recoverable: func(err error) bool { return canDegradeValue(atmosConfig, err) },
			Warn: func(value string, err error) {
				warnings[0](DegradationWarning{Stack: configAndStacksInfo.Stack, Component: configAndStacksInfo.Component, Function: value, Reason: err.Error()})
			},
		}
	}

	// Mirror mergeComponentConfigurations' effectiveAtmosConfig: a component-level
	// `settings.list_merge_strategy` must govern list-typed deferred merges here the same way it
	// governed the Stage 2 structural merge, or a component that opts into append/merge semantics
	// would see Stage 2 and Stage 3 disagree on how its own lists combine.
	mergeConfig := effectiveAtmosConfig(atmosConfig, configAndStacksInfo.ComponentSettingsSection)

	// Record what the functions that set a whole identity return, so a default they declare is not taken
	// for one inherited from atmos.yaml.
	processor, authDefaults := auth.WatchDefaultDeclarations(processor, compDctx[cfg.AuthSectionName])

	// Render inherited strings only after merging, so replaced values are never evaluated.
	concreteFilter := deferred.ConcreteStringFilter(atmosConfig.Templates.Settings.Delimiters, componentTemplateContext != nil)
	processor = deferred.WithConcreteResolution(processor, concreteFilter)

	if err := applyDeferredSections(compDctx, configAndStacksInfo, evalSections, mergeConfig, processor); err != nil {
		return err
	}
	if deferred.IsSectionRequired(evalSections, cfg.AuthSectionName) {
		authSection, _ := configAndStacksInfo.ComponentSection[cfg.AuthSectionName].(map[string]any)
		auth.ClearInheritedDefaults(compDctx[cfg.AuthSectionName], authSection, authDefaults)
	}

	return nil
}

// applyDeferredSections resolves the deferred YAML functions of every section in compDctx that the
// evaluation scope requires and deep-merges the results into configAndStacksInfo.ComponentSection.
func applyDeferredSections(
	compDctx ComponentDeferredContexts,
	configAndStacksInfo *schema.ConfigAndStacksInfo,
	evalSections []string,
	mergeConfig *schema.AtmosConfiguration,
	processor m.YAMLFunctionProcessor,
) error {
	for sectionName, sectionDctx := range compDctx {
		if sectionDctx == nil || !sectionDctx.HasDeferredValues() {
			continue
		}
		if !deferred.IsSectionRequired(evalSections, sectionName) {
			continue
		}
		sectionMap, ok := configAndStacksInfo.ComponentSection[sectionName].(map[string]any)
		if !ok {
			continue
		}
		// Clone before resolving: sectionDctx may be a reference into the shared FindStacksMap
		// cache (see DeferredMergeContexts' doc comment on ConfigAndStacksInfo).
		selected := sectionDctx.Clone()
		deferred.FilterDeferredFields(selected, sectionName, configAndStacksInfo.EvaluationPaths)
		deferred.ExcludeComputedFields(selected, sectionMap)
		if err := m.ApplyDeferredMerges(selected, sectionMap, mergeConfig, processor); err != nil {
			return fmt.Errorf("failed to resolve deferred YAML functions in %q: %w", sectionName, err)
		}
	}
	return nil
}
