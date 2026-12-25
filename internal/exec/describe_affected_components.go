//nolint:gocognit,revive,nestif // Complex component processing logic requires nested conditionals
package exec

import (
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/go-viper/mapstructure/v2"

	"github.com/cloudposse/atmos/pkg/component/basepath"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/helm/valuesfile"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Affected reason constants.
const (
	affectedReasonStackMetadata   = "stack.metadata"
	affectedReasonComponent       = "component"
	affectedReasonComponentModule = "component.module"
	affectedReasonStackVars       = "stack.vars"
	affectedReasonStackEnv        = "stack.env"
	affectedReasonStackSettings   = "stack.settings"
	affectedReasonStackSource     = "stack.source"
	affectedReasonStackBasePath   = "stack.base_path"
	affectedReasonStackProvision  = "stack.provision"
	affectedReasonStackGenerate   = "stack.generate"
	affectedReasonStackPaths      = "stack.paths"
	affectedReasonStackManifests  = "stack.manifests"
	affectedReasonStackRender     = "stack.render"
	affectedReasonStackValues     = "stack.values"
	affectedReasonStackValuesFile = "stack.values_files"
	affectedReasonStackChart      = "stack.chart"
	affectedReasonStackRepos      = "stack.repositories"
	affectedReasonStackRepository = "stack.repository"
	affectedReasonStackVersion    = "stack.version"
	affectedReasonStackNamespace  = "stack.namespace"
	affectedReasonStackName       = "stack.name"
	affectedReasonStackCreateNS   = "stack.create_namespace"
	affectedReasonStackRelease    = "stack.release"
	affectedReasonDeleted         = "deleted"
	affectedReasonDeletedStack    = "deleted.stack"

	// Dependent reason: a dependent lifted into the top-level affected list, either by --tags/--labels
	// promotion or by --flatten. The literal matches what pkg/list/extract/affected.go reports for dependent rows.
	affectedReasonDependent = "dependent"

	// Secret-file dependency: a component is affected because a SOPS secret file it consumes
	// changed. SOPS secret files are implicit file dependencies derived from the component's
	// declared secrets (store-backed secrets are not files and contribute nothing).
	affectedReasonSecretFile = "secret.file"

	// Affected reasons for the remaining top-level component sections written by the
	// stack processor. Keep these (and componentSectionChecks below) in sync with the
	// sections assigned in stack_processor_merge.go (the comp[...] block) and with the
	// "Evaluated sections" list in website/docs/cli/commands/describe/describe-affected.mdx.
	affectedReasonStackProviders              = "stack.providers"
	affectedReasonStackRequiredProviders      = "stack.required_providers"
	affectedReasonStackRequiredVersion        = "stack.required_version"
	affectedReasonStackBackend                = "stack.backend"
	affectedReasonStackBackendType            = "stack.backend_type"
	affectedReasonStackRemoteStateBackend     = "stack.remote_state_backend"
	affectedReasonStackRemoteStateBackendType = "stack.remote_state_backend_type"
	affectedReasonStackAuth                   = "stack.auth"
	affectedReasonStackCommand                = "stack.command"
	affectedReasonStackDependencies           = "stack.dependencies"

	// Affected reasons for aws/cloudformation-specific sections.
	affectedReasonStackStackName             = "stack.stack_name"
	affectedReasonStackTemplate              = "stack.template"
	affectedReasonStackPath                  = "stack.path"
	affectedReasonStackParameters            = "stack.parameters"
	affectedReasonStackCapabilities          = "stack.capabilities"
	affectedReasonStackTags                  = "stack.tags"
	affectedReasonStackStackPolicy           = "stack.stack_policy"
	affectedReasonStackRoleArn               = "stack.role_arn"
	affectedReasonStackNotificationArns      = "stack.notification_arns"
	affectedReasonStackDisableRollback       = "stack.disable_rollback"
	affectedReasonStackTerminationProtection = "stack.termination_protection"
	affectedReasonStackTimeoutInMinutes      = "stack.timeout_in_minutes"
	affectedReasonStackTimeout               = "stack.timeout"
)

// Deletion type constants.
const (
	deletionTypeComponent = "component"
	deletionTypeStack     = "stack"
)

// Section name constants for isEqual comparisons.
const (
	sectionNameMetadata   = "metadata"
	sectionNameVars       = "vars"
	sectionNameEnv        = "env"
	sectionNameSource     = "source"
	sectionNameProvision  = "provision"
	sectionNameGenerate   = "generate"
	sectionNamePaths      = "paths"
	sectionNameManifests  = "manifests"
	sectionNameRender     = "render"
	sectionNameValues     = "values"
	sectionNameValuesF    = "values_files"
	sectionNameChart      = "chart"
	sectionNameRepos      = "repositories"
	sectionNameRepository = "repository"
	sectionNameVersion    = "version"
	sectionNameNamespace  = "namespace"
	sectionNameName       = "name"

	// Section name constants for aws/cloudformation-specific isEqual comparisons.
	sectionNameStackName             = "stack_name"
	sectionNameTemplate              = "template"
	sectionNamePath                  = "path"
	sectionNameParameters            = "parameters"
	sectionNameCapabilities          = "capabilities"
	sectionNameTags                  = "tags"
	sectionNameStackPolicy           = "stack_policy"
	sectionNameRoleArn               = "role_arn"
	sectionNameNotificationArns      = "notification_arns"
	sectionNameDisableRollback       = "disable_rollback"
	sectionNameTerminationProtection = "termination_protection"
	sectionNameTimeoutInMinutes      = "timeout_in_minutes"
	sectionNameTimeout               = "timeout"
)

// AffectedFilter narrows which components `describe affected` reports.
// The zero value applies no filtering beyond the always-on abstract/disabled exclusions.
type AffectedFilter struct {
	// ExcludeLocked drops components with `metadata.locked: true`.
	ExcludeLocked bool
	// Tags keeps only components whose `metadata.tags` contain at least one of these tags (match any).
	Tags []string
	// Labels keeps only components whose `metadata.labels` contain every one of these key/value pairs (match all).
	Labels map[string]string
	// DeferSelectors keeps Tags and Labels on the filter but stops the live-component processors from
	// applying them. The caller applies them after the dependents are resolved, so a dependent that
	// matches can still be promoted when its excluded parent is dropped. Deleted components are still
	// matched inside findAffected, because their metadata only exists in BASE and they never have dependents.
	DeferSelectors bool
}

// hasSelectors reports whether the filter restricts components by `metadata.tags` or `metadata.labels`.
func (f AffectedFilter) hasSelectors() bool {
	return len(f.Tags) > 0 || len(f.Labels) > 0
}

// selectorsApplyNow reports whether the live-component processors must apply the selectors themselves,
// which is the case unless the caller deferred them until the dependents are resolved.
func (f AffectedFilter) selectorsApplyNow() bool {
	return f.hasSelectors() && !f.DeferSelectors
}

// matchesSelectors reports whether the component metadata satisfies the tags and labels selectors.
// Tags and labels that are not already resolved to a list or a map of strings (for example an
// unrendered template when `--process-templates=false`) never match, so an undecidable component
// is excluded rather than leaking past a selector that is meant to keep it out.
func (f AffectedFilter) matchesSelectors(metadataSection map[string]any) bool {
	if len(f.Tags) > 0 && !tags.MatchesTags(tags.ToStringSlice(metadataSection[metadataTagsKey]), f.Tags, tags.TagModeAny) {
		return false
	}
	if len(f.Labels) > 0 && !tags.MatchesLabels(tags.ToStringMap(metadataSection[metadataLabelsKey]), f.Labels) {
		return false
	}
	return true
}

// shouldSkipComponent determines if a component should be skipped based on metadata.
func shouldSkipComponent(metadataSection map[string]any, componentName string, filter AffectedFilter) bool {
	// Skip abstract components.
	if metadataType, ok := metadataSection["type"].(string); ok {
		if metadataType == "abstract" {
			return true
		}
	}

	// Skip disabled components.
	if !isComponentEnabled(metadataSection, componentName) {
		return true
	}

	// Skip locked components if requested.
	if filter.ExcludeLocked && isComponentLocked(metadataSection) {
		return true
	}

	// Deferred selectors are applied by the caller once the dependents are resolved.
	if filter.DeferSelectors {
		return false
	}

	// Skip components that do not match the `--tags` / `--labels` selectors.
	return !filter.matchesSelectors(metadataSection)
}

// addAffectedComponent adds an affected component to the list.
// This is a thread-safe helper that doesn't modify shared state.
func addAffectedComponent(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	affectedReason string,
	includeSpaceliftAdminStacks bool,
	currentStacks *map[string]any,
	includeSettings bool,
) error {
	affectedItem := schema.Affected{
		ComponentType: componentType,
		Component:     componentName,
		Stack:         stackName,
		Affected:      affectedReason,
	}

	// Append to the local slice (thread-safe as each goroutine has its own slice).
	return appendToAffected(
		atmosConfig,
		componentName,
		stackName,
		componentSection,
		affected,
		&affectedItem,
		includeSpaceliftAdminStacks,
		currentStacks,
		includeSettings,
	)
}

// sectionCheck pairs a top-level component section name with the `affected` reason
// reported when that section differs between the two refs.
type sectionCheck struct {
	section string
	reason  string
}

// componentSectionChecks lists the top-level component sections compared verbatim
// between refs to determine if a component is affected. `metadata` and `settings`
// are intentionally absent: they have bespoke handling (metadata gates component
// skipping; settings also drives dependency checks).
//
// This list MUST stay in sync with the sections the stack processor writes into the
// final component map (the comp[...] assignments in stack_processor_merge.go) and with
// the "Evaluated sections" list in
// website/docs/cli/commands/describe/describe-affected.mdx. `locals`, `overrides`,
// `inheritance`, `retry`, and `hooks` are deliberately excluded (see that doc for
// rationale): in particular `hooks` is operational/execution-time behavior (what runs
// before/after a command), not provisioned infrastructure, so it does not mark a
// component as affected by default. Users who want it can add `hooks` to
// `describe.affected.sections`, where it reports as `stack.hooks`.
//
// Order is significant: the first changed section becomes the headline `affected`
// reason (all changed sections are still recorded in `affected_all`).
var componentSectionChecks = []sectionCheck{
	{sectionNameVars, affectedReasonStackVars},
	{sectionNameEnv, affectedReasonStackEnv},
	{cfg.ProvidersSectionName, affectedReasonStackProviders},
	{cfg.RequiredProvidersSectionName, affectedReasonStackRequiredProviders},
	{cfg.RequiredVersionSectionName, affectedReasonStackRequiredVersion},
	{cfg.GenerateSectionName, affectedReasonStackGenerate},
	{cfg.BackendSectionName, affectedReasonStackBackend},
	{cfg.BackendTypeSectionName, affectedReasonStackBackendType},
	{cfg.RemoteStateBackendSectionName, affectedReasonStackRemoteStateBackend},
	{cfg.RemoteStateBackendTypeSectionName, affectedReasonStackRemoteStateBackendType},
	{cfg.AuthSectionName, affectedReasonStackAuth},
	{cfg.CommandSectionName, affectedReasonStackCommand},
	{cfg.DependenciesSectionName, affectedReasonStackDependencies},
	{sectionNameSource, affectedReasonStackSource},
	{sectionNameProvision, affectedReasonStackProvision},
}

// resolveComponentSectionChecks returns the effective list of section checks. When
// `describe.affected.sections` is configured it fully replaces the built-in defaults:
// each configured name is mapped to its labeled reason when known, otherwise to a
// generic `stack.<name>` reason so custom sections still report sensibly.
func resolveComponentSectionChecks(atmosConfig *schema.AtmosConfiguration) []sectionCheck {
	if atmosConfig == nil || len(atmosConfig.Describe.Affected.Sections) == 0 {
		return componentSectionChecks
	}

	reasonByName := make(map[string]string, len(componentSectionChecks))
	for _, c := range componentSectionChecks {
		reasonByName[c.section] = c.reason
	}

	checks := make([]sectionCheck, 0, len(atmosConfig.Describe.Affected.Sections))
	for _, name := range atmosConfig.Describe.Affected.Sections {
		reason, ok := reasonByName[name]
		if !ok {
			reason = fmt.Sprintf("stack.%s", name)
		}
		checks = append(checks, sectionCheck{section: name, reason: reason})
	}
	return checks
}

// checkComponentSections compares every section in the effective check list that is
// present on the component and records the component as affected on any difference.
func checkComponentSections(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	locator := remoteComponentLocator{
		remoteStacks:  remoteStacks,
		stackName:     stackName,
		componentType: componentType,
		componentName: componentName,
	}

	for _, c := range resolveComponentSectionChecks(atmosConfig) {
		value, ok := (*componentSection)[c.section]
		if !ok {
			continue
		}
		if isSectionValueEqual(locator, value, c.section) {
			continue
		}
		if err := addAffectedComponent(affected, atmosConfig, componentName, stackName, componentType,
			componentSection, c.reason, includeSpaceliftAdminStacks, currentStacks, includeSettings); err != nil {
			return err
		}
	}
	return nil
}

// processTerraformComponentsIndexed processes Terraform components using the files index.
//
//nolint:cyclop,funlen // Component processing requires checking multiple sections (metadata, vars, env, settings, modules)
func processTerraformComponentsIndexed(
	stackName string,
	terraformSection map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
	filter AffectedFilter,
) ([]schema.Affected, error) {
	var affected []schema.Affected

	for componentName, compSection := range terraformSection {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			continue
		}

		// Check metadata section and skip if needed.
		metadataSection, hasMetadata := componentSection[sectionNameMetadata].(map[string]any)
		// A selector (--tags/--labels) can only match metadata, so components without a metadata section are excluded.
		if !hasMetadata && filter.selectorsApplyNow() {
			continue
		}
		if hasMetadata {
			if shouldSkipComponent(metadataSection, componentName, filter) {
				continue
			}

			// Check metadata changes.
			if !isEqual(remoteStacks, stackName, cfg.TerraformComponentType, componentName, metadataSection, sectionNameMetadata) {
				err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
					&componentSection, affectedReasonStackMetadata, includeSpaceliftAdminStacks, currentStacks, includeSettings)
				if err != nil {
					return nil, err
				}
			}
		}

		// Moving the stack to another track changes the component folder even when no file in it changed.
		locator := remoteComponentLocator{
			remoteStacks:  remoteStacks,
			stackName:     stackName,
			componentType: cfg.TerraformComponentType,
			componentName: componentName,
		}
		if isTrackChanged(atmosConfig, locator, componentSection) {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
				&componentSection, affectedReasonStackBasePath, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		// Resolve the component folder for path matching.
		component := GetComponentFolder(&componentSection, componentName)

		// A stack-level `components.terraform.base_path` moves the component folder under its track.
		if tracked, trackErr := basepath.Folder(atmosConfig, componentSection, component); trackErr == nil {
			component = tracked
		}

		// Check component folder and module changes.
		changed, err := areTerraformComponentModulesChangedIndexed(component, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
				&componentSection, affectedReasonComponentModule, false, nil, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		// Check component folder changes.
		changed, err = isComponentFolderChangedIndexed(component, cfg.TerraformComponentType, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
				&componentSection, affectedReasonComponent, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		// Check the comparable component sections (vars, env, providers, hooks, generate,
		// backend, source, provision, ...) via the shared section table. `metadata` is
		// handled above; `settings` is handled below because it also drives dependency checks.
		err = checkComponentSections(
			&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
			&componentSection, remoteStacks, currentStacks,
			includeSpaceliftAdminStacks, includeSettings,
		)
		if err != nil {
			return nil, err
		}

		if settingsSection, ok := componentSection[cfg.SettingsSectionName].(map[string]any); ok {
			err := checkSettingsAndDependenciesIndexed(
				&affected, atmosConfig, componentName, stackName, cfg.TerraformComponentType,
				&componentSection, settingsSection, remoteStacks, currentStacks, filesIndex,
				includeSpaceliftAdminStacks, includeSettings,
			)
			if err != nil {
				return nil, err
			}
		}
	}

	return affected, nil
}

// isTrackChanged reports whether the track folder selected by the stack-level
// `components.terraform.base_path` differs between the remote (BASE) and local (HEAD) component,
// including when the setting was added or removed. A component that is absent from BASE is not
// reported here: the metadata comparison already marks it as affected.
func isTrackChanged(atmosConfig *schema.AtmosConfiguration, locator remoteComponentLocator, componentSection map[string]any) bool {
	remoteSection, ok := locator.remoteComponentMap()
	if !ok {
		return false
	}
	localTrack, localErr := basepath.FromSection(atmosConfig, componentSection)
	remoteTrack, remoteErr := basepath.FromSection(atmosConfig, remoteSection)
	if localErr != nil || remoteErr != nil {
		// An invalid value is reported when the stack is processed; compare the raw settings instead.
		return componentSection[basepath.SectionName] != remoteSection[basepath.SectionName]
	}
	return localTrack != remoteTrack
}

// simpleAffectedComponentTypes are the non-Terraform component types whose affected-detection has no
// type-specific logic, so they all share processSimpleComponentsIndexed. Terraform, Kubernetes, and
// Helm are handled by dedicated processors (Terraform integrations, Kubernetes manifests, Helm values
// files) and are intentionally absent here. See #3203.
var simpleAffectedComponentTypes = []string{
	cfg.HelmfileComponentType,
	cfg.PackerComponentType,
	cfg.AnsibleComponentType,
	cfg.ContainerComponentType,
	cfg.EmulatorComponentType,
}

// processSimpleComponentsIndexed processes a non-Terraform component type whose affected-detection
// has no type-specific logic. For each component it compares metadata, checks whether the
// component's source folder changed (a no-op for types with no filesystem source, e.g. emulator),
// compares the shared component sections (vars, env, source, provision, ...), and checks
// settings/dependencies. Terraform, Kubernetes, and Helm have dedicated processors with extra logic
// (Terraform integrations wiring, Kubernetes manifests, Helm values files); every other
// affected-eligible type (helmfile, packer, ansible, container, emulator) routes here. See #3203.
//
//nolint:funlen // Straightforward per-component checks; splitting would reduce readability.
func processSimpleComponentsIndexed(
	componentType string,
	stackName string,
	section map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
	filter AffectedFilter,
) ([]schema.Affected, error) {
	var affected []schema.Affected

	for componentName, compSection := range section {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			continue
		}

		metadataSection, hasMetadata := componentSection[sectionNameMetadata].(map[string]any)
		// A selector (--tags/--labels) can only match metadata, so components without a metadata section are excluded.
		if !hasMetadata && filter.selectorsApplyNow() {
			continue
		}
		if hasMetadata {
			if shouldSkipComponent(metadataSection, componentName, filter) {
				continue
			}

			if !isEqual(remoteStacks, stackName, componentType, componentName, metadataSection, sectionNameMetadata) {
				err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, componentType,
					&componentSection, affectedReasonStackMetadata, false, nil, includeSettings)
				if err != nil {
					return nil, err
				}
			}
		}

		// Resolve the component folder for path matching.
		component := GetComponentFolder(&componentSection, componentName)

		changed, err := isComponentFolderChangedIndexed(component, componentType, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, componentType,
				&componentSection, affectedReasonComponent, false, nil, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		// Check the comparable component sections (vars, env, source, provision, ...) via the
		// shared section table. `metadata` is handled above; `settings` is handled below
		// because it also drives dependency checks.
		err = checkComponentSections(
			&affected, atmosConfig, componentName, stackName, componentType,
			&componentSection, remoteStacks, currentStacks,
			false, includeSettings,
		)
		if err != nil {
			return nil, err
		}

		// Always run the settings/dependencies check, even when there is no settings section: a
		// component can declare file/folder dependencies (dependencies.components) without any
		// settings, and those must still be checked. The settings-equality comparison inside is
		// guarded on the settings section being present. See #3204.
		settingsSection, _ := componentSection[cfg.SettingsSectionName].(map[string]any)
		if err := checkSettingsAndDependenciesIndexed(
			&affected, atmosConfig, componentName, stackName, componentType,
			&componentSection, settingsSection, remoteStacks, currentStacks, filesIndex,
			includeSpaceliftAdminStacks, includeSettings,
		); err != nil {
			return nil, err
		}
	}

	return affected, nil
}

// processKubernetesComponentsIndexed processes Kubernetes components using the files index.
//
//nolint:funlen,dupl // Mirrors the per-type indexed processors (Terraform/Helmfile/Packer/Helm) with Kubernetes-specific sections.
func processKubernetesComponentsIndexed(
	stackName string,
	kubernetesSection map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
	filter AffectedFilter,
) ([]schema.Affected, error) {
	var affected []schema.Affected

	for componentName, compSection := range kubernetesSection {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			continue
		}

		metadataSection, hasMetadata := componentSection[sectionNameMetadata].(map[string]any)
		// A selector (--tags/--labels) can only match metadata, so components without a metadata section are excluded.
		if !hasMetadata && filter.selectorsApplyNow() {
			continue
		}
		if hasMetadata {
			if shouldSkipComponent(metadataSection, componentName, filter) {
				continue
			}

			if !isEqual(remoteStacks, stackName, cfg.KubernetesComponentType, componentName, metadataSection, sectionNameMetadata) {
				err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.KubernetesComponentType,
					&componentSection, affectedReasonStackMetadata, includeSpaceliftAdminStacks, currentStacks, includeSettings)
				if err != nil {
					return nil, err
				}
			}
		}

		component := GetComponentFolder(&componentSection, componentName)

		changed, err := isComponentFolderChangedIndexed(component, cfg.KubernetesComponentType, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.KubernetesComponentType,
				&componentSection, affectedReasonComponent, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		if err := addKubernetesSectionAffected(&affected, atmosConfig, componentName, stackName, &componentSection, remoteStacks, currentStacks, includeSpaceliftAdminStacks, includeSettings); err != nil {
			return nil, err
		}

		if settingsSection, ok := componentSection[cfg.SettingsSectionName].(map[string]any); ok {
			err := checkSettingsAndDependenciesIndexed(
				&affected, atmosConfig, componentName, stackName, cfg.KubernetesComponentType,
				&componentSection, settingsSection, remoteStacks, currentStacks, filesIndex,
				includeSpaceliftAdminStacks, includeSettings,
			)
			if err != nil {
				return nil, err
			}
		}
	}

	return affected, nil
}

func addKubernetesSectionAffected(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentSection *map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	// These sections include the Kubernetes-specific paths/manifests/render, which are
	// not part of the shared componentSectionChecks table; comparison reuses the shared
	// isSectionValueEqual primitive via remoteComponentLocator.
	sections := append([]sectionCheck{}, []sectionCheck{
		{sectionNameVars, affectedReasonStackVars},
		{sectionNameEnv, affectedReasonStackEnv},
		{sectionNameSource, affectedReasonStackSource},
		{sectionNameProvision, affectedReasonStackProvision},
		{sectionNameGenerate, affectedReasonStackGenerate},
		{cfg.ProviderSectionName, fmt.Sprintf("stack.%s", cfg.ProviderSectionName)},
		{sectionNamePaths, affectedReasonStackPaths},
		{sectionNameManifests, affectedReasonStackManifests},
		{sectionNameRender, affectedReasonStackRender},
		{cfg.ValidateSectionName, fmt.Sprintf("stack.%s", cfg.ValidateSectionName)},
	}...)
	sections = appendSectionChecks(sections, resolveComponentSectionChecks(atmosConfig)...)

	locator := remoteComponentLocator{
		remoteStacks:  remoteStacks,
		stackName:     stackName,
		componentType: cfg.KubernetesComponentType,
		componentName: componentName,
	}

	for _, section := range sections {
		value, ok := (*componentSection)[section.section]
		if !ok {
			// validate is presence-sensitive: removing it locally (reverting to the
			// enabled default) while the remote stack still has it explicitly set is
			// itself a behavior change and must be detected, not silently skipped.
			if section.section != cfg.ValidateSectionName || !locator.sectionPresent(section.section) {
				continue
			}
		} else if isSectionValueEqual(locator, value, section.section) {
			continue
		}
		err := addAffectedComponent(affected, atmosConfig, componentName, stackName, cfg.KubernetesComponentType,
			componentSection, section.reason, includeSpaceliftAdminStacks, currentStacks, includeSettings)
		if err != nil {
			return err
		}
	}

	return nil
}

// processHelmComponentsIndexed processes native Helm components using the files index.
//
//nolint:funlen,dupl // Similar structure to Kubernetes with Helm-specific sections.
func processHelmComponentsIndexed(
	stackName string,
	helmSection map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
	filter AffectedFilter,
) ([]schema.Affected, error) {
	var affected []schema.Affected

	for componentName, compSection := range helmSection {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			continue
		}

		metadataSection, hasMetadata := componentSection[sectionNameMetadata].(map[string]any)
		// A selector (--tags/--labels) can only match metadata, so components without a metadata section are excluded.
		if !hasMetadata && filter.selectorsApplyNow() {
			continue
		}
		if hasMetadata {
			if shouldSkipComponent(metadataSection, componentName, filter) {
				continue
			}

			if !isEqual(remoteStacks, stackName, cfg.HelmComponentType, componentName, metadataSection, sectionNameMetadata) {
				err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.HelmComponentType,
					&componentSection, affectedReasonStackMetadata, includeSpaceliftAdminStacks, currentStacks, includeSettings)
				if err != nil {
					return nil, err
				}
			}
		}

		component := GetComponentFolder(&componentSection, componentName)

		changed, err := isComponentFolderChangedIndexed(component, cfg.HelmComponentType, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.HelmComponentType,
				&componentSection, affectedReasonComponent, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		if helmValuesFileChanged(component, componentSection, atmosConfig, filesIndex) {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.HelmComponentType,
				&componentSection, affectedReasonStackValuesFile, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		if err := addHelmSectionAffected(&affected, atmosConfig, componentName, stackName, &componentSection, remoteStacks, currentStacks, includeSpaceliftAdminStacks, includeSettings); err != nil {
			return nil, err
		}

		if settingsSection, ok := componentSection[cfg.SettingsSectionName].(map[string]any); ok {
			err := checkSettingsAndDependenciesIndexed(
				&affected, atmosConfig, componentName, stackName, cfg.HelmComponentType,
				&componentSection, settingsSection, remoteStacks, currentStacks, filesIndex,
				includeSpaceliftAdminStacks, includeSettings,
			)
			if err != nil {
				return nil, err
			}
		}
	}

	return affected, nil
}

// helmValuesFileChanged reports whether a native Helm component consumes a
// values file changed by the compared git refs. Relative paths are resolved
// with valuesfile.Resolve, the same rules Helm values loading uses: against the
// physical component directory when the file exists there (or the reference
// starts with "."), otherwise against the current directory. The
// target may live outside the Helm component base path, so lookup uses the
// complete changed-file set rather than the component-path index.
func helmValuesFileChanged(
	component string,
	componentSection map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
) bool {
	if filesIndex == nil {
		return false
	}

	// Resolve the component directory the way Helm does at run time, so an absolute
	// components.helm.base_path is not prefixed with the project base path again.
	componentPath, err := u.GetComponentPath(atmosConfig, cfg.HelmComponentType, "", component)
	if err != nil {
		return false
	}
	for _, ref := range stringSlice(componentSection[cfg.ValuesFilesSectionName]) {
		absPath, err := filepath.Abs(valuesfile.Resolve(ref, componentPath))
		if err == nil && filesIndex.isChangedFile(absPath) {
			return true
		}
	}

	return false
}

func stringSlice(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, ok := item.(string); ok && str != "" {
				result = append(result, str)
			}
		}
		return result
	case string:
		if typed != "" {
			return []string{typed}
		}
	}

	return nil
}

// processCloudFormationComponentsIndexed detects affected aws/cloudformation
// components, mirroring processHelmComponentsIndexed's shape (SDK-native
// component types use the *Indexed helpers, not the legacy per-file scan path).
//
//nolint:funlen // Mirrors the per-type indexed processors (Terraform/Helmfile/Packer/Kubernetes/Helm) with aws/cloudformation-specific sections.
func processCloudFormationComponentsIndexed(
	stackName string,
	cloudFormationSection map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
	filter AffectedFilter,
) ([]schema.Affected, error) {
	var affected []schema.Affected

	for componentName, compSection := range cloudFormationSection {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			continue
		}

		metadataSection, hasMetadata := componentSection[sectionNameMetadata].(map[string]any)
		// A selector (--tags/--labels) can only match metadata, so components without a metadata section are excluded.
		if !hasMetadata && filter.selectorsApplyNow() {
			continue
		}
		if hasMetadata && shouldSkipComponent(metadataSection, componentName, filter) {
			continue
		}

		locator := remoteComponentLocator{
			remoteStacks:  remoteStacks,
			stackName:     stackName,
			componentType: cfg.CloudFormationComponentType,
			componentName: componentName,
		}

		if err := checkCloudFormationMetadataAffected(
			&affected, atmosConfig, componentName, stackName, &componentSection,
			metadataSection, hasMetadata, locator, remoteStacks,
			includeSpaceliftAdminStacks, currentStacks, includeSettings,
		); err != nil {
			return nil, err
		}

		component := GetComponentFolder(&componentSection, componentName)

		changed, err := isComponentFolderChangedIndexed(component, cfg.CloudFormationComponentType, atmosConfig, filesIndex, patternCache)
		if err != nil {
			return nil, err
		}
		if changed {
			err := addAffectedComponent(&affected, atmosConfig, componentName, stackName, cfg.CloudFormationComponentType,
				&componentSection, affectedReasonComponent, includeSpaceliftAdminStacks, currentStacks, includeSettings)
			if err != nil {
				return nil, err
			}
		}

		if err := addCloudFormationSectionAffected(&affected, atmosConfig, componentName, stackName, &componentSection, remoteStacks, currentStacks, includeSpaceliftAdminStacks, includeSettings); err != nil {
			return nil, err
		}

		if err := checkCloudFormationSettingsAffected(
			&affected, atmosConfig, componentName, stackName, &componentSection,
			locator, remoteStacks, currentStacks, filesIndex,
			includeSpaceliftAdminStacks, includeSettings,
		); err != nil {
			return nil, err
		}
	}

	return affected, nil
}

// checkCloudFormationMetadataAffected compares the `metadata` section
// symmetrically: a component whose metadata was removed locally (hasMetadata
// == false) but still exists remotely must be detected as changed too, not
// silently skipped just because there's nothing local to gate the comparison
// on. Split out of processCloudFormationComponentsIndexed to keep its
// cyclomatic complexity down.
func checkCloudFormationMetadataAffected(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentSection *map[string]any,
	metadataSection map[string]any,
	hasMetadata bool,
	locator remoteComponentLocator,
	remoteStacks *map[string]any,
	includeSpaceliftAdminStacks bool,
	currentStacks *map[string]any,
	includeSettings bool,
) error {
	if !hasMetadata && !locator.sectionPresent(sectionNameMetadata) {
		return nil
	}
	if isEqual(remoteStacks, stackName, cfg.CloudFormationComponentType, componentName, metadataSection, sectionNameMetadata) {
		return nil
	}
	return addAffectedComponent(affected, atmosConfig, componentName, stackName, cfg.CloudFormationComponentType,
		componentSection, affectedReasonStackMetadata, includeSpaceliftAdminStacks, currentStacks, includeSettings)
}

// checkCloudFormationSettingsAffected compares the `settings` section
// symmetrically, same rationale as checkCloudFormationMetadataAffected above.
// When neither side has a `settings` section, `dependencies.components` —
// which lives at the top level of componentSection, not under settings —
// must still be checked independently of settings presence, so this falls
// back to checkDependencyChangesIndexed directly instead of skipping the
// dependency check entirely. Split out of processCloudFormationComponentsIndexed
// to keep its cyclomatic complexity down.
func checkCloudFormationSettingsAffected(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentSection *map[string]any,
	locator remoteComponentLocator,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	filesIndex *changedFilesIndex,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	settingsSection, hasSettings := (*componentSection)[cfg.SettingsSectionName].(map[string]any)
	if hasSettings || locator.sectionPresent(cfg.SettingsSectionName) {
		return checkSettingsAndDependenciesIndexed(
			affected, atmosConfig, componentName, stackName, cfg.CloudFormationComponentType,
			componentSection, settingsSection, remoteStacks, currentStacks, filesIndex,
			includeSpaceliftAdminStacks, includeSettings,
		)
	}
	return checkDependencyChangesIndexed(
		affected, atmosConfig, componentName, stackName, cfg.CloudFormationComponentType,
		componentSection, nil, filesIndex,
		includeSpaceliftAdminStacks, currentStacks, includeSettings,
	)
}

// addCloudFormationSectionAffected checks shared vars, env, source, and provision
// sections together with aws/cloudformation-specific first-class sections
// (stack_name, template, path, parameters, capabilities, tags,
// stack_policy, role_arn, notification_arns, disable_rollback,
// termination_protection, timeout, timeout_in_minutes) for inline config changes
// between the remote and current stacks, mirroring addHelmSectionAffected.
func addCloudFormationSectionAffected(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentSection *map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	sections := []struct {
		name   string
		reason string
	}{
		{sectionNameVars, affectedReasonStackVars},
		{sectionNameEnv, affectedReasonStackEnv},
		{sectionNameSource, affectedReasonStackSource},
		{sectionNameProvision, affectedReasonStackProvision},
		{sectionNameStackName, affectedReasonStackStackName},
		{sectionNameTemplate, affectedReasonStackTemplate},
		{sectionNamePath, affectedReasonStackPath},
		{sectionNameParameters, affectedReasonStackParameters},
		{sectionNameCapabilities, affectedReasonStackCapabilities},
		{sectionNameTags, affectedReasonStackTags},
		{sectionNameStackPolicy, affectedReasonStackStackPolicy},
		{sectionNameRoleArn, affectedReasonStackRoleArn},
		{sectionNameNotificationArns, affectedReasonStackNotificationArns},
		{sectionNameDisableRollback, affectedReasonStackDisableRollback},
		{sectionNameTerminationProtection, affectedReasonStackTerminationProtection},
		{sectionNameTimeout, affectedReasonStackTimeout},
		{sectionNameTimeoutInMinutes, affectedReasonStackTimeoutInMinutes},
	}

	for _, section := range sections {
		value, localOk := (*componentSection)[section.name]
		remoteValue, remoteOk := remoteComponentSectionValue(remoteStacks, stackName, cfg.CloudFormationComponentType, componentName, section.name)

		// Compare presence and values on both sides: a section present on
		// only one side (added or removed) is a change, not just a differing
		// value on a section present on both. Skipping when the section is
		// merely absent locally would silently miss a removed `tags`,
		// `stack_policy`, `role_arn`, etc. that still exists on the remote
		// ref — the exact regression this symmetric check guards against.
		if !localOk && !remoteOk {
			continue
		}
		if localOk && remoteOk && reflect.DeepEqual(value, remoteValue) {
			continue
		}

		err := addAffectedComponent(affected, atmosConfig, componentName, stackName, cfg.CloudFormationComponentType,
			componentSection, section.reason, includeSpaceliftAdminStacks, currentStacks, includeSettings)
		if err != nil {
			return err
		}
	}

	return nil
}

// remoteComponentSectionValue returns a section and its presence on the remote component.
func remoteComponentSectionValue(remoteStacks *map[string]any, stackName, componentType, componentName, sectionName string) (any, bool) {
	remoteStackSection, ok := (*remoteStacks)[stackName].(map[string]any)
	if !ok {
		return nil, false
	}
	remoteComponentsSection, ok := remoteStackSection["components"].(map[string]any)
	if !ok {
		return nil, false
	}
	remoteComponentTypeSection, ok := remoteComponentsSection[componentType].(map[string]any)
	if !ok {
		return nil, false
	}
	remoteComponentSection, ok := remoteComponentTypeSection[componentName].(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := remoteComponentSection[sectionName]
	return value, ok
}

func addHelmSectionAffected(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentSection *map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	sections := []struct {
		name   string
		reason string
	}{
		{sectionNameVars, affectedReasonStackVars},
		{sectionNameEnv, affectedReasonStackEnv},
		{sectionNameSource, affectedReasonStackSource},
		{sectionNameProvision, affectedReasonStackProvision},
		{sectionNameGenerate, affectedReasonStackGenerate},
		{sectionNameRender, affectedReasonStackRender},
		{sectionNameValues, affectedReasonStackValues},
		{sectionNameValuesF, affectedReasonStackValuesFile},
		{sectionNameChart, affectedReasonStackChart},
		{sectionNameRepos, affectedReasonStackRepos},
		{sectionNameRepository, affectedReasonStackRepository},
		{sectionNameVersion, affectedReasonStackVersion},
		{sectionNameNamespace, affectedReasonStackNamespace},
		{sectionNameName, affectedReasonStackName},
		{cfg.HelmCreateNamespaceSectionName, affectedReasonStackCreateNS},
		{cfg.HelmReleaseSectionName, affectedReasonStackRelease},
	}

	for _, section := range sections {
		value, ok := (*componentSection)[section.name]
		if !ok {
			switch section.name {
			case sectionNameRepository, sectionNameVersion, sectionNameNamespace, sectionNameName, cfg.HelmCreateNamespaceSectionName, cfg.HelmReleaseSectionName:
				if _, remoteOK := remoteComponentSectionValue(remoteStacks, stackName, cfg.HelmComponentType, componentName, section.name); !remoteOK {
					continue
				}
			default:
				continue
			}
		} else if isComponentSectionEqual(remoteStacks, stackName, cfg.HelmComponentType, componentName, value, section.name) {
			continue
		}
		err := addAffectedComponent(affected, atmosConfig, componentName, stackName, cfg.HelmComponentType,
			componentSection, section.reason, includeSpaceliftAdminStacks, currentStacks, includeSettings)
		if err != nil {
			return err
		}
	}

	return nil
}

func isComponentSectionEqual(
	remoteStacks *map[string]any,
	localStackName string,
	componentType string,
	localComponentName string,
	localSection any,
	sectionName string,
) bool {
	if remoteStackSection, ok := (*remoteStacks)[localStackName].(map[string]any); ok {
		if remoteComponentsSection, ok := remoteStackSection["components"].(map[string]any); ok {
			if remoteComponentTypeSection, ok := remoteComponentsSection[componentType].(map[string]any); ok {
				if remoteComponentSection, ok := remoteComponentTypeSection[localComponentName].(map[string]any); ok {
					remoteSection, ok := remoteComponentSection[sectionName]
					if ok {
						return deepEqualValues(localSection, remoteSection)
					}
				}
			}
		}
	}
	return false
}

func appendSectionChecks(base []sectionCheck, extras ...sectionCheck) []sectionCheck {
	seen := make(map[string]struct{}, len(base)+len(extras))
	for _, section := range base {
		seen[section.section] = struct{}{}
	}
	for _, section := range extras {
		if _, ok := seen[section.section]; ok {
			continue
		}
		base = append(base, section)
		seen[section.section] = struct{}{}
	}
	return base
}

// checkSettingsAndDependenciesIndexed checks settings using indexed files.
func checkSettingsAndDependenciesIndexed(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	settingsSection map[string]any,
	remoteStacks *map[string]any,
	currentStacks *map[string]any,
	filesIndex *changedFilesIndex,
	includeSpaceliftAdminStacks bool,
	includeSettings bool,
) error {
	// Check settings section changes when EITHER ref has a settings section: HEAD
	// (settingsSection != nil, which also covers an explicitly emptied `settings: {}`) or BASE (the
	// remote component has the key). This detects a settings section that was added, modified,
	// emptied, or removed. When neither ref has one, skip: comparing a nil local against an absent
	// remote via isEqual returns false (isEqual yields false whenever the remote section is absent),
	// which would falsely flag every settings-less component. The dependency check below still runs
	// regardless (dependencies.components can be declared without settings). See #3204.
	settingsLocator := remoteComponentLocator{
		remoteStacks:  remoteStacks,
		stackName:     stackName,
		componentType: componentType,
		componentName: componentName,
	}
	if (settingsSection != nil || settingsLocator.sectionPresent(cfg.SettingsSectionName)) &&
		!isEqual(remoteStacks, stackName, componentType, componentName, settingsSection, cfg.SettingsSectionName) {
		err := addAffectedComponent(affected, atmosConfig, componentName, stackName, componentType,
			componentSection, affectedReasonStackSettings, includeSpaceliftAdminStacks, currentStacks, includeSettings)
		if err != nil {
			return err
		}
	}

	// Check file/folder dependencies (dependencies.components and legacy settings.depends_on),
	// independent of whether a settings section is present.
	return checkDependencyChangesIndexed(
		affected, atmosConfig, componentName, stackName, componentType,
		componentSection, settingsSection, filesIndex,
		includeSpaceliftAdminStacks, currentStacks, includeSettings,
	)
}

// checkDependencyChangesIndexed checks if dependent files or folders have changed.
// This helper reduces cyclomatic complexity of checkSettingsAndDependenciesIndexed.
// It checks both dependencies.components (preferred) and settings.depends_on (legacy) for file/folder dependencies.
func checkDependencyChangesIndexed(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	settingsSection map[string]any,
	filesIndex *changedFilesIndex,
	includeSpaceliftAdminStacks bool,
	currentStacks *map[string]any,
	includeSettings bool,
) error {
	// Get file/folder dependencies from dependencies.components or settings.depends_on.
	deps := getFileFolderDependencies(*componentSection, settingsSection)
	provider := configuration.WatchPaths(atmosConfig, settingsSection, deps)
	watchIndex, err := configurationWatchIndex(atmosConfig, settingsSection, filesIndex)
	if err != nil {
		return err
	}
	if len(deps) > 0 {
		index, matched := configurationMatchInputs(watchIndex, deps, provider)
		isFolderOrFileChanged, changedType, changedFileOrFolder, err := isComponentDependentFolderOrFileChangedIndexed(
			index,
			matched,
		)
		if err != nil {
			return err
		}
		if isFolderOrFileChanged {
			changedFileOrFolder = configuration.ConfiguredDependencyPath(deps, matched, changedFileOrFolder)
			return addDependencyAffectedItem(
				affected, atmosConfig, componentName, stackName, componentType,
				componentSection, changedType, changedFileOrFolder,
				includeSpaceliftAdminStacks, currentStacks, includeSettings,
			)
		}
	}

	// SOPS secret files the component consumes are implicit file dependencies: a changed secret
	// file marks every component that reads it affected (store-backed secrets are not files).
	return checkSecretFileChangesIndexed(
		affected, atmosConfig, componentName, stackName, componentType,
		componentSection, filesIndex, includeSpaceliftAdminStacks, currentStacks, includeSettings,
	)
}

// checkSecretFileChangesIndexed marks the component affected (reason secret.file) when any SOPS
// secret file it consumes has changed. The backing files are derived from the component's resolved
// `secrets:` section via the same path logic the SOPS provider uses, so detection and storage can
// never drift.
func checkSecretFileChangesIndexed(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	filesIndex *changedFilesIndex,
	includeSpaceliftAdminStacks bool,
	currentStacks *map[string]any,
	includeSettings bool,
) error {
	secretDeps := getSecretFileDependencies(atmosConfig, stackName, componentName, *componentSection)
	if len(secretDeps) == 0 {
		return nil
	}

	changed, _, changedFile, err := isComponentDependentFolderOrFileChangedIndexed(filesIndex, secretDeps)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}

	return addDependencyAffectedItem(
		affected, atmosConfig, componentName, stackName, componentType,
		componentSection, affectedReasonSecretFile, changedFile,
		includeSpaceliftAdminStacks, currentStacks, includeSettings,
	)
}

// getSecretFileDependencies returns the SOPS files the component's declared secrets resolve to,
// as file dependencies. Store-backed secrets contribute nothing (they are not files).
//
// `describe affected` normally runs without credentials, so a SOPS declaration whose backend is a
// YAML-function selector (for example `sops: !aws.cloudformation.output ...`) cannot be resolved
// here. Skipping it would silently hide a changed secret file, so the component is instead treated
// as affected by any change under the locations its SOPS providers can use (folder dependencies),
// and a warning names the component and declaration. Other declarations that cannot be resolved
// are skipped.
func getSecretFileDependencies(atmosConfig *schema.AtmosConfiguration, stackName, componentName string, componentSection map[string]any) []schema.ComponentDependency {
	set := secrets.NewService(atmosConfig, stackName, componentName, componentSection).ResolveFileDependencies()
	for i := range set.Unresolved {
		u := &set.Unresolved[i]
		log.Warn(
			"SOPS secret backend selector cannot be resolved without credentials; treating the component as affected by any change under the SOPS provider locations",
			"component", componentName,
			"stack", stackName,
			"secret", u.Declaration,
			"field", u.Field,
			"selector", u.Selector,
			"folders", u.Locations.Folders,
			"files", u.Locations.Files,
			"reason", u.Err,
		)
	}
	if len(set.Files) == 0 && len(set.Folders) == 0 {
		return nil
	}
	deps := make([]schema.ComponentDependency, 0, len(set.Files))
	for _, f := range set.Files {
		deps = append(deps, schema.ComponentDependency{Kind: "file", Path: f})
	}
	for _, f := range set.Folders {
		deps = append(deps, schema.ComponentDependency{Kind: "folder", Path: f})
	}
	return deps
}

// getFileFolderDependencies extracts file/folder dependencies from dependencies.components or settings.depends_on.
// Returns a slice of ComponentDependency with kind="file" or kind="folder".
func getFileFolderDependencies(componentSection map[string]any, settingsSection map[string]any) []schema.ComponentDependency {
	// Check dependencies.components first (preferred location).
	if result := getFileFolderDependenciesFromNewFormat(componentSection); len(result) > 0 {
		return result
	}

	// Fall back to settings.depends_on (legacy location).
	return getFileFolderDependenciesFromLegacyFormat(settingsSection)
}

// getFileFolderDependenciesFromNewFormat extracts file/folder deps from the
// `dependencies` section. It accepts both the v2 surface
// (`dependencies.files` / `dependencies.folders` sibling keys) and the legacy
// inline shape (`dependencies.components[]` with `kind: file` / `kind: folder`).
// Both surfaces produce equivalent ComponentDependency entries — Normalize
// reconciles them.
func getFileFolderDependenciesFromNewFormat(componentSection map[string]any) []schema.ComponentDependency {
	depsSection, ok := componentSection[cfg.DependenciesSectionName].(map[string]any)
	if !ok {
		return nil
	}

	// Fast path: nothing to read if none of the entry-bearing keys are present.
	if !hasDependencyEntries(depsSection) {
		return nil
	}

	var deps schema.Dependencies
	if err := mapstructure.Decode(depsSection, &deps); err != nil {
		return nil
	}
	if err := deps.Normalize(); err != nil {
		log.Warn("invalid dependencies section; file/folder deps may be silently ignored", "error", err)
		return nil
	}
	if len(deps.Components) == 0 {
		return nil
	}

	// Filter to only file/folder dependencies. Normalize has already mirrored
	// any v2 sibling-key entries into Components, so this single filter
	// covers both surfaces.
	var result []schema.ComponentDependency
	for i := range deps.Components {
		if deps.Components[i].IsFileDependency() || deps.Components[i].IsFolderDependency() {
			result = append(result, deps.Components[i])
		}
	}
	return result
}

// getFileFolderDependenciesFromLegacyFormat extracts file/folder deps from settings.depends_on.
func getFileFolderDependenciesFromLegacyFormat(settingsSection map[string]any) []schema.ComponentDependency {
	if settingsSection == nil {
		return nil
	}

	var stackComponentSettings schema.Settings
	if err := mapstructure.Decode(settingsSection, &stackComponentSettings); err != nil {
		return nil
	}

	if reflect.ValueOf(stackComponentSettings.DependsOn).IsZero() || len(stackComponentSettings.DependsOn) == 0 {
		return nil
	}

	// Filter to only file/folder entries and convert to ComponentDependency.
	var result []schema.ComponentDependency
	for key := range stackComponentSettings.DependsOn {
		dep := stackComponentSettings.DependsOn[key]
		if dep.File != "" {
			result = append(result, schema.ComponentDependency{
				Kind: "file",
				Path: dep.File,
			})
		}
		if dep.Folder != "" {
			result = append(result, schema.ComponentDependency{
				Kind: "folder",
				Path: dep.Folder,
			})
		}
	}

	if len(result) > 0 {
		log.Debug("'settings.depends_on' is deprecated, use 'dependencies.components' instead. See: https://atmos.tools/stacks/dependencies/components")
	}

	return result
}

// addDependencyAffectedItem adds an affected item for a dependency change.
// This helper further reduces complexity by handling the affected item creation.
func addDependencyAffectedItem(
	affected *[]schema.Affected,
	atmosConfig *schema.AtmosConfiguration,
	componentName string,
	stackName string,
	componentType string,
	componentSection *map[string]any,
	changedType string,
	changedFileOrFolder string,
	includeSpaceliftAdminStacks bool,
	currentStacks *map[string]any,
	includeSettings bool,
) error {
	changedFile := ""
	if changedType == "file" || changedType == affectedReasonSecretFile {
		changedFile = changedFileOrFolder
	}

	changedFolder := ""
	if changedType == "folder" {
		changedFolder = changedFileOrFolder
	}

	affectedItem := schema.Affected{
		ComponentType: componentType,
		Component:     componentName,
		Stack:         stackName,
		Affected:      changedType,
		File:          changedFile,
		Folder:        changedFolder,
	}

	return appendToAffected(
		atmosConfig,
		componentName,
		stackName,
		componentSection,
		affected,
		&affectedItem,
		includeSpaceliftAdminStacks,
		currentStacks,
		includeSettings,
	)
}
