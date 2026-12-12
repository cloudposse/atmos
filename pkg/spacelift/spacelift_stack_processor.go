package spacelift

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// CreateSpaceliftStacks takes a list of paths to YAML config files, processes and deep-merges all imports, and returns a map of Spacelift stack configs.
//
// PUBLIC API - DO NOT REMOVE. Programs that embed Atmos call it (for example terraform-provider-utils,
// data "utils_spacelift_stack_config"). Unevaluated YAML functions are returned as yamlsource.Unevaluated
// values, never as Atmos's internal source transport: see yamlsource.Public. On an edition before
// explicit YAML tags they stay "!tag argument" strings (see yamlsource.Unevaluated).
func CreateSpaceliftStacks(
	stacksBasePath string,
	terraformComponentsBasePath string,
	helmfileComponentsBasePath string,
	packerComponentsBasePath string,
	ansibleComponentsBasePath string,
	filePaths []string,
	processStackDeps bool,
	processComponentDeps bool,
	processImports bool,
	stackConfigPathTemplate string,
) (map[string]any, error) {
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	if err != nil {
		return nil, err
	}

	if len(filePaths) > 0 {
		_, stacks, rawStackConfigs, _, err := e.ProcessYAMLConfigFiles(
			&atmosConfig,
			stacksBasePath,
			terraformComponentsBasePath,
			helmfileComponentsBasePath,
			packerComponentsBasePath,
			ansibleComponentsBasePath,
			filePaths,
			processStackDeps,
			processComponentDeps,
			false,
		)
		if err != nil {
			return nil, err
		}

		// Explicit file paths bypass base_path discovery entirely, so — matching legacy
		// behavior — stacks are identified by their raw file path rather than a
		// name_template/name_pattern-resolved logical name.
		return TransformStackConfigToSpaceliftStacks(
			&atmosConfig,
			stacks,
			stackConfigPathTemplate,
			"",
			"",
			processImports,
			rawStackConfigs,
		)
	} else {
		_, stacks, rawStackConfigs, _, err := e.ProcessYAMLConfigFiles(
			&atmosConfig,
			atmosConfig.StacksBaseAbsolutePath,
			atmosConfig.TerraformDirAbsolutePath,
			atmosConfig.HelmfileDirAbsolutePath,
			atmosConfig.PackerDirAbsolutePath,
			atmosConfig.AnsibleDirAbsolutePath,
			atmosConfig.StackConfigFilesAbsolutePaths,
			processStackDeps,
			processComponentDeps,
			false,
		)
		if err != nil {
			return nil, err
		}

		return TransformStackConfigToSpaceliftStacks(
			&atmosConfig,
			stacks,
			stackConfigPathTemplate,
			e.GetStackNameTemplate(&atmosConfig),
			e.GetStackNamePattern(&atmosConfig),
			processImports,
			rawStackConfigs,
		)
	}
}

// componentDeclaresDependenciesComponents reports whether a component has a `dependencies.components` section, so the
// index of generated Spacelift stacks is only built when something needs it.
func componentDeclaresDependenciesComponents(componentMap map[string]any) bool {
	dependencies, ok := componentMap[cfg.DependenciesSectionName].(map[string]any)
	if !ok {
		return false
	}
	_, ok = dependencies["components"]
	return ok
}

// TransformStackConfigToSpaceliftStacks takes a map of stack manifests and transforms it to a map of Spacelift stacks.
//
// PUBLIC API - DO NOT REMOVE. Each unevaluated YAML function, carried through the pipeline as an internal
// source transport that holds a per-process id and the manifest path, is returned as a
// yamlsource.Unevaluated value: see yamlsource.Public.
func TransformStackConfigToSpaceliftStacks(
	atmosConfig *schema.AtmosConfiguration,
	stacks map[string]any,
	stackConfigPathTemplate string,
	stackNameTemplate string,
	stackNamePattern string,
	processImports bool,
	rawStackConfigs map[string]map[string]any,
) (map[string]any, error) {
	var err error
	res := map[string]any{}

	stackNaming := e.SpaceliftStackNaming{NameTemplate: stackNameTemplate, NamePattern: stackNamePattern}

	allStackNames, err := e.BuildSpaceliftStackNames(atmosConfig, stacks, stackNaming)
	if err != nil {
		return nil, err
	}

	// Index of the Spacelift stacks that are actually generated, built on first use by `dependencies.components`.
	var generatedStacks map[e.SpaceliftStackKey]string

	for stackName, stackConfig := range stacks {
		config := stackConfig.(map[string]any)
		var imports []string

		if processImports {
			if i, ok := config["imports"]; ok {
				imports = i.([]string)
			}
		}

		if i, ok := config["components"]; ok {
			componentsSection := i.(map[string]any)

			if terraformComponents, ok := componentsSection["terraform"]; ok {
				terraformComponentsMap := terraformComponents.(map[string]any)

				for component, v := range terraformComponentsMap {
					componentMap := v.(map[string]any)

					componentSettings := map[string]any{}
					if i, ok2 := componentMap["settings"]; ok2 {
						componentSettings = i.(map[string]any)
					}

					spaceliftSettings := map[string]any{}
					spaceliftWorkspaceEnabled := false

					if i, ok2 := componentSettings["spacelift"]; ok2 {
						spaceliftSettings = i.(map[string]any)

						if i3, ok3 := spaceliftSettings["workspace_enabled"]; ok3 {
							spaceliftWorkspaceEnabled = i3.(bool)
						}
					}

					// If Spacelift workspace is disabled, don't include it, continue to the next component
					if !spaceliftWorkspaceEnabled {
						continue
					}

					spaceliftExplicitLabels, labelsErr := explicitSpaceliftLabels(spaceliftSettings)
					if labelsErr != nil {
						return nil, fmt.Errorf("%w: component '%s' in stack '%s'", labelsErr, component, stackName)
					}

					spaceliftConfig := map[string]any{}
					spaceliftConfig["enabled"] = spaceliftWorkspaceEnabled

					componentVars := map[string]any{}
					if i, ok2 := componentMap["vars"]; ok2 {
						componentVars = i.(map[string]any)
					}

					componentEnv := map[string]any{}
					if i, ok2 := componentMap["env"]; ok2 {
						componentEnv = i.(map[string]any)
					}

					componentStacks := []string{}
					if i, ok2 := componentMap["stacks"]; ok2 {
						componentStacks = i.([]string)
					}

					componentInheritance := []string{}
					if i, ok2 := componentMap["inheritance"]; ok2 {
						componentInheritance = i.([]string)
					}

					// Process component metadata and find a base component (if any) and whether the component is real or abstract
					componentMetadata, baseComponentName, componentIsAbstract, componentIsEnabled, _ := e.ProcessComponentMetadata(component, componentMap)

					if componentIsAbstract || !componentIsEnabled {
						continue
					}

					context := cfg.GetContextFromVars(componentVars)
					context.Component = component
					context.BaseComponent = baseComponentName

					contextPrefix, err := e.ResolveSpaceliftContextPrefix(atmosConfig, stackName, &context, componentVars, stackNaming)
					if err != nil {
						return nil, err
					}

					spaceliftConfig[cfg.ComponentSectionName] = component
					spaceliftConfig["stack"] = contextPrefix
					spaceliftConfig["imports"] = imports
					spaceliftConfig[cfg.VarsSectionName] = componentVars
					spaceliftConfig[cfg.SettingsSectionName] = componentSettings
					spaceliftConfig[cfg.EnvSectionName] = componentEnv
					spaceliftConfig["stacks"] = componentStacks
					spaceliftConfig["inheritance"] = componentInheritance
					spaceliftConfig["base_component"] = baseComponentName
					spaceliftConfig[cfg.MetadataSectionName] = componentMetadata

					// backend
					backendTypeName := ""
					if backendType, backendTypeExist := componentMap["backend_type"]; backendTypeExist {
						backendTypeName = backendType.(string)
					}
					spaceliftConfig["backend_type"] = backendTypeName

					componentBackend := map[string]any{}
					if i, ok2 := componentMap["backend"]; ok2 {
						componentBackend = i.(map[string]any)
					}
					spaceliftConfig["backend"] = componentBackend

					configAndStacksInfo := schema.ConfigAndStacksInfo{
						ComponentFromArg:          component,
						ComponentType:             "terraform",
						StackFile:                 stackName,
						ComponentVarsSection:      componentVars,
						ComponentEnvSection:       componentEnv,
						ComponentSettingsSection:  componentSettings,
						ComponentMetadataSection:  componentMetadata,
						ComponentBackendSection:   componentBackend,
						ComponentBackendType:      backendTypeName,
						ComponentInheritanceChain: componentInheritance,
						Context:                   context,
						ComponentSection: map[string]any{
							cfg.VarsSectionName:        componentVars,
							cfg.EnvSectionName:         componentEnv,
							cfg.SettingsSectionName:    componentSettings,
							cfg.MetadataSectionName:    componentMetadata,
							cfg.BackendSectionName:     componentBackend,
							cfg.BackendTypeSectionName: backendTypeName,
						},
					}

					// Component dependencies
					sources, err := e.ProcessConfigSources(configAndStacksInfo, rawStackConfigs)
					if err != nil {
						return nil, err
					}

					componentDeps, componentDepsAll, err := e.FindComponentDependencies(stackName, sources)
					if err != nil {
						return nil, err
					}

					spaceliftConfig["deps"] = componentDeps
					spaceliftConfig["deps_all"] = componentDepsAll

					// Terraform workspace
					workspace, err := e.BuildTerraformWorkspace(atmosConfig, configAndStacksInfo)
					if err != nil {
						return nil, err
					}
					spaceliftConfig["workspace"] = workspace

					// labels
					labels := []string{}
					for _, v := range imports {
						labels = append(labels, fmt.Sprintf("import:"+stackConfigPathTemplate, v))
					}
					for _, v := range componentStacks {
						labels = append(labels, fmt.Sprintf("stack:"+stackConfigPathTemplate, v))
					}
					for _, v := range componentDeps {
						labels = append(labels, fmt.Sprintf("deps:"+stackConfigPathTemplate, v))
					}
					labels = append(labels, spaceliftExplicitLabels...)

					var terraformComponentNamesInCurrentStack []string

					for v2 := range terraformComponentsMap {
						terraformComponentNamesInCurrentStack = append(terraformComponentNamesInCurrentStack, strings.Replace(v2, "/", "-", -1))
					}

					// Legacy/deprecated `settings.spacelift.depends_on`
					spaceliftDependsOn := []any{}
					if i, ok2 := spaceliftSettings["depends_on"]; ok2 {
						spaceliftDependsOn = i.([]any)
					}

					var spaceliftStackNameDependsOnLabels1 []string

					for _, dep := range spaceliftDependsOn {
						spaceliftStackNameDependsOn, err := e.BuildDependentStackNameFromDependsOnLegacy(
							dep.(string),
							allStackNames,
							contextPrefix,
							terraformComponentNamesInCurrentStack,
							component,
						)
						if err != nil {
							return nil, err
						}
						spaceliftStackNameDependsOnLabels1 = append(spaceliftStackNameDependsOnLabels1, fmt.Sprintf("depends-on:%s", spaceliftStackNameDependsOn))
					}

					sort.Strings(spaceliftStackNameDependsOnLabels1)
					labels = append(labels, spaceliftStackNameDependsOnLabels1...)

					// `dependencies.components` supersedes `settings.depends_on`. When it declares Terraform
					// dependencies, `settings.depends_on` is ignored, matching `atmos describe dependents`.
					if generatedStacks == nil && componentDeclaresDependenciesComponents(componentMap) {
						generatedStacks, err = e.BuildSpaceliftGeneratedStackIndex(atmosConfig, stacks, stackNaming)
						if err != nil {
							return nil, err
						}
					}

					dependenciesComponentsStackNames, dependenciesComponentsDeclared, err := e.BuildDependentStackNamesFromDependenciesComponents(
						atmosConfig,
						componentMap,
						component,
						contextPrefix,
						generatedStacks,
					)
					if err != nil {
						return nil, err
					}

					var spaceliftStackNameDependsOnLabels3 []string
					for _, spaceliftStackNameDependsOn := range dependenciesComponentsStackNames {
						spaceliftStackNameDependsOnLabels3 = append(spaceliftStackNameDependsOnLabels3, fmt.Sprintf("depends-on:%s", spaceliftStackNameDependsOn))
					}

					sort.Strings(spaceliftStackNameDependsOnLabels3)
					labels = append(labels, spaceliftStackNameDependsOnLabels3...)

					// Deprecated `settings.depends_on`
					var stackComponentSettingsDependsOn schema.Settings
					err = mapstructure.Decode(componentSettings, &stackComponentSettingsDependsOn)
					if err != nil {
						return nil, err
					}

					if dependenciesComponentsDeclared {
						stackComponentSettingsDependsOn.DependsOn = nil
					}

					var spaceliftStackNameDependsOnLabels2 []string

					for _, stackComponentSettingsDependsOnContext := range stackComponentSettingsDependsOn.DependsOn {
						if stackComponentSettingsDependsOnContext.Component == "" {
							continue
						}

						if stackComponentSettingsDependsOnContext.Namespace == "" {
							stackComponentSettingsDependsOnContext.Namespace = context.Namespace
						}
						if stackComponentSettingsDependsOnContext.Tenant == "" {
							stackComponentSettingsDependsOnContext.Tenant = context.Tenant
						}
						if stackComponentSettingsDependsOnContext.Environment == "" {
							stackComponentSettingsDependsOnContext.Environment = context.Environment
						}
						if stackComponentSettingsDependsOnContext.Stage == "" {
							stackComponentSettingsDependsOnContext.Stage = context.Stage
						}
						if stackComponentSettingsDependsOnContext.Region == "" {
							stackComponentSettingsDependsOnContext.Region = context.Region
						}

						dependsOnVars := map[string]any{
							"namespace":   stackComponentSettingsDependsOnContext.Namespace,
							"tenant":      stackComponentSettingsDependsOnContext.Tenant,
							"environment": stackComponentSettingsDependsOnContext.Environment,
							"stage":       stackComponentSettingsDependsOnContext.Stage,
							"region":      stackComponentSettingsDependsOnContext.Region,
						}
						contextPrefixDependsOn, err := e.ResolveSpaceliftContextPrefix(
							atmosConfig,
							stackName,
							&stackComponentSettingsDependsOnContext,
							dependsOnVars,
							stackNaming,
						)
						if err != nil {
							return nil, err
						}

						spaceliftStackNameDependsOn, err := e.BuildDependentStackNameFromDependsOn(
							component,
							contextPrefix,
							stackComponentSettingsDependsOnContext.Component,
							contextPrefixDependsOn,
							allStackNames,
						)
						if err != nil {
							return nil, err
						}
						spaceliftStackNameDependsOnLabels2 = append(spaceliftStackNameDependsOnLabels2, fmt.Sprintf("depends-on:%s", spaceliftStackNameDependsOn))
					}

					sort.Strings(spaceliftStackNameDependsOnLabels2)
					labels = append(labels, spaceliftStackNameDependsOnLabels2...)

					// Add `component` and `folder` labels
					labels = append(labels, fmt.Sprintf("folder:component/%s", component))
					labels = append(labels, fmt.Sprintf("folder:%s", strings.Replace(contextPrefix, "-", "/", -1)))

					spaceliftConfig["labels"] = u.UniqueStrings(labels)

					// Spacelift stack name
					spaceliftStackName, spaceliftStackNamePattern, err := e.BuildSpaceliftStackName(spaceliftSettings, context, contextPrefix)
					if err != nil {
						return nil, err
					}

					// Add Spacelift stack config to the final map
					spaceliftStackNameKey := strings.Replace(spaceliftStackName, "/", "-", -1)

					if !u.MapKeyExists(res, spaceliftStackNameKey) {
						res[spaceliftStackNameKey] = spaceliftConfig
					} else {
						errorMessage := fmt.Sprintf(
							"\nDuplicate Spacelift stack name %q for component %q in the stack %q."+
								"\nCheck if the component name is correct and the Spacelift stack name pattern %q is specific enough."+
								"\nDid you specify the correct context tokens {namespace}, {tenant}, {environment}, {stage}, {component}?",
							spaceliftStackName,
							component,
							stackName,
							"stack_name_pattern="+spaceliftStackNamePattern,
						)
						er := errors.New(errorMessage)
						return nil, er
					}
				}
			}
		}
	}

	return yamlsource.PublicMap(res), nil
}

// explicitSpaceliftLabels returns settings.spacelift.labels as readable text, before the labels are
// deduplicated. A label that holds a YAML function, either as the pipeline's source transport or
// as an unevaluated function from a public result (for example from stack.ProcessYAMLConfigFiles),
// becomes its readable text "!tag argument", so it deduplicates with an authored '!tag argument'
// label exactly as the public result would show them. Absent or null labels are no labels; any
// other value that is not a list of strings is an error rather than a panic.
func explicitSpaceliftLabels(spaceliftSettings map[string]any) ([]string, error) {
	raw, ok := spaceliftSettings["labels"]
	if !ok || raw == nil {
		return nil, nil
	}
	switch items := raw.(type) {
	case []string:
		labels := make([]string, 0, len(items))
		for _, label := range items {
			labels = append(labels, yamlsource.Readable(label))
		}
		return labels, nil
	case []any:
		return readableSpaceliftLabelItems(items)
	default:
		return nil, fmt.Errorf("%w: got %T", errUtils.ErrSpaceliftInvalidLabels, raw)
	}
}

// readableSpaceliftLabelItems returns the readable text of each label in a decoded YAML list, and
// an error for an item that is neither a string nor an unevaluated YAML function.
func readableSpaceliftLabelItems(items []any) ([]string, error) {
	labels := make([]string, 0, len(items))
	for i, item := range items {
		switch label := item.(type) {
		case string:
			labels = append(labels, yamlsource.Readable(label))
		case yamlsource.Unevaluated:
			labels = append(labels, label.String())
		default:
			return nil, fmt.Errorf("%w: item %d is %T", errUtils.ErrSpaceliftInvalidLabels, i, item)
		}
	}
	return labels, nil
}
