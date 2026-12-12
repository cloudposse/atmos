package exec

import (
	"fmt"
	"strings"

	"github.com/cloudposse/atmos/internal/integrations"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// spaceliftNameSeparator replaces `/` when a stack or component name is turned into a Spacelift stack name.
const spaceliftNameSeparator = "-"

// BuildSpaceliftStackName builds a Spacelift stack name from the provided context and stack name pattern.
func BuildSpaceliftStackName(spaceliftSettings map[string]any, context schema.Context, contextPrefix string) (string, string, error) {
	defer perf.Track(nil, "exec.BuildSpaceliftStackName")()

	if spaceliftStackNamePattern, ok := spaceliftSettings["stack_name_pattern"].(string); ok {
		return cfg.ReplaceContextTokens(&context, spaceliftStackNamePattern), spaceliftStackNamePattern, nil
	} else if spaceliftStackName, ok := spaceliftSettings["stack_name"].(string); ok {
		return spaceliftStackName, contextPrefix, nil
	} else {
		defaultSpaceliftStackNamePattern := fmt.Sprintf("%s-%s", contextPrefix, context.Component)
		return strings.ReplaceAll(defaultSpaceliftStackNamePattern, "/", spaceliftNameSeparator), contextPrefix, nil
	}
}

// SpaceliftStackNaming bundles the two (mutually preferred) stack-naming schemes so callers that
// need to resolve a stack's logical name don't have to pass them as separate positional arguments.
type SpaceliftStackNaming struct {
	// NameTemplate is `stacks.name_template` (Go template, recommended).
	NameTemplate string
	// NamePattern is `stacks.name_pattern` (deprecated, token-based). Only consulted when
	// NameTemplate is empty.
	NamePattern string
}

// ResolveSpaceliftContextPrefix computes the logical stack name (context prefix) used for
// Spacelift stack naming. Precedence: naming.NameTemplate (Go template, recommended) >
// naming.NamePattern (deprecated, token-based) > the raw stack name. Callers decide which of the
// two configured naming schemes (if any) applies — e.g. explicit-file-path invocations
// intentionally pass an empty SpaceliftStackNaming to preserve raw path-based naming.
func ResolveSpaceliftContextPrefix(
	atmosConfig *schema.AtmosConfiguration,
	stackName string,
	context *schema.Context,
	componentVars map[string]any,
	naming SpaceliftStackNaming,
) (string, error) {
	defer perf.Track(atmosConfig, "exec.ResolveSpaceliftContextPrefix")()

	switch {
	case naming.NameTemplate != "":
		section := map[string]any{cfg.VarsSectionName: componentVars}
		prefix, err := processStackNameTemplate(
			atmosConfig,
			stackName,
			naming.NameTemplate,
			section,
			atmosConfig.Templates.Settings.IgnoreMissingTemplateValues,
		)
		if err != nil {
			return "", err
		}
		return prefix, ensureLiteralStackIdentity(stackName, prefix, section)
	case naming.NamePattern != "":
		prefix, err := cfg.GetContextPrefix(stackName, context, naming.NamePattern, stackName)
		if err != nil {
			return "", err
		}
		return prefix, ensureLiteralStackIdentity(stackName, prefix, map[string]any{cfg.VarsSectionName: componentVars})
	default:
		return strings.ReplaceAll(stackName, "/", spaceliftNameSeparator), nil
	}
}

// buildSpaceliftStackNameForComponent resolves a single Terraform component's Spacelift stack name.
func buildSpaceliftStackNameForComponent(
	atmosConfig *schema.AtmosConfiguration,
	stackName string,
	componentName string,
	componentMap map[string]any,
	naming SpaceliftStackNaming,
) (string, error) {
	name, _, err := buildSpaceliftStackNameAndPrefix(atmosConfig, stackName, componentName, componentMap, naming)
	return name, err
}

// buildSpaceliftStackNameAndPrefix resolves a single Terraform component's Spacelift stack name together with the
// logical stack name (context prefix) it was derived from.
func buildSpaceliftStackNameAndPrefix(
	atmosConfig *schema.AtmosConfiguration,
	stackName string,
	componentName string,
	componentMap map[string]any,
	naming SpaceliftStackNaming,
) (string, string, error) {
	componentVars := map[string]any{}
	if i, ok := componentMap["vars"]; ok {
		componentVars = i.(map[string]any)
	}

	spaceliftSettings := map[string]any{}
	if i, ok := componentMap["settings"]; ok {
		componentSettings := i.(map[string]any)
		if i2, ok2 := componentSettings["spacelift"]; ok2 {
			spaceliftSettings = i2.(map[string]any)
		}
	}

	context := cfg.GetContextFromVars(componentVars)

	// Set the base component before resolving the name, as the Spacelift stack processor does, so naming
	// patterns that use `{base-component}` resolve the same way here.
	context.BaseComponent = component.ProcessMetadata(componentName, componentMap).BaseComponent

	contextPrefix, err := ResolveSpaceliftContextPrefix(atmosConfig, stackName, &context, componentVars, naming)
	if err != nil {
		return "", "", err
	}

	context.Component = componentName

	spaceliftStackName, _, err := BuildSpaceliftStackName(spaceliftSettings, context, contextPrefix)
	if err != nil {
		return "", "", err
	}

	return strings.ReplaceAll(spaceliftStackName, "/", spaceliftNameSeparator), contextPrefix, nil
}

// SpaceliftStackKey identifies a Terraform component by its logical stack name (context prefix) and component name.
type SpaceliftStackKey struct {
	Stack     string
	Component string
}

// NewSpaceliftStackKey builds the lookup key for a logical stack and component. The stack is normalized the same
// way Spacelift stack names are normalized; the component is kept exact so distinct component names (for example
// `tgw/hub` and `tgw-hub`) stay distinct.
func NewSpaceliftStackKey(stack, componentName string) SpaceliftStackKey {
	defer perf.Track(nil, "exec.NewSpaceliftStackKey")()

	return SpaceliftStackKey{
		Stack:     strings.ReplaceAll(stack, "/", spaceliftNameSeparator),
		Component: componentName,
	}
}

// BuildSpaceliftGeneratedStackIndex maps every Terraform component that generates a Spacelift stack to that stack's
// name. Like the Spacelift stack processor, it skips abstract and disabled components and components without
// `settings.spacelift.workspace_enabled: true`. The name honors `settings.spacelift.stack_name` and
// `settings.spacelift.stack_name_pattern`, so it is the name the stack is actually created with.
func BuildSpaceliftGeneratedStackIndex(
	atmosConfig *schema.AtmosConfiguration,
	stacks map[string]any,
	naming SpaceliftStackNaming,
) (map[SpaceliftStackKey]string, error) {
	defer perf.Track(atmosConfig, "exec.BuildSpaceliftGeneratedStackIndex")()

	index := map[SpaceliftStackKey]string{}

	for stackName, stackConfig := range stacks {
		componentsSection, ok := stackConfig.(map[string]any)["components"].(map[string]any)
		if !ok {
			continue
		}
		terraformComponents, ok := componentsSection["terraform"].(map[string]any)
		if !ok {
			continue
		}

		for componentName, v := range terraformComponents {
			componentMap := v.(map[string]any)

			if !spaceliftStackIsGenerated(componentName, componentMap) {
				continue
			}

			name, contextPrefix, err := buildSpaceliftStackNameAndPrefix(atmosConfig, stackName, componentName, componentMap, naming)
			if err != nil {
				return nil, err
			}
			index[NewSpaceliftStackKey(contextPrefix, componentName)] = name
		}
	}

	return index, nil
}

// spaceliftStackIsGenerated reports whether a Terraform component produces a Spacelift stack: it must be real
// (not abstract), enabled, and have `settings.spacelift.workspace_enabled: true`.
func spaceliftStackIsGenerated(componentName string, componentMap map[string]any) bool {
	metadata := component.ProcessMetadata(componentName, componentMap)
	if metadata.Abstract || !metadata.Enabled {
		return false
	}

	settings, _ := componentMap["settings"].(map[string]any)
	spaceliftSettings, _ := settings["spacelift"].(map[string]any)
	workspaceEnabled, _ := spaceliftSettings["workspace_enabled"].(bool)

	return workspaceEnabled
}

// BuildSpaceliftStackNames builds Spacelift stack names.
func BuildSpaceliftStackNames(atmosConfig *schema.AtmosConfiguration, stacks map[string]any, naming SpaceliftStackNaming) ([]string, error) {
	defer perf.Track(atmosConfig, "exec.BuildSpaceliftStackNames")()

	var allStackNames []string

	for stackName, stackConfig := range stacks {
		config := stackConfig.(map[string]any)

		i, ok := config["components"]
		if !ok {
			continue
		}
		componentsSection := i.(map[string]any)

		terraformComponents, ok := componentsSection["terraform"]
		if !ok {
			continue
		}
		terraformComponentsMap := terraformComponents.(map[string]any)

		for component, v := range terraformComponentsMap {
			spaceliftStackName, err := buildSpaceliftStackNameForComponent(atmosConfig, stackName, component, v.(map[string]any), naming)
			if err != nil {
				return nil, err
			}
			allStackNames = append(allStackNames, spaceliftStackName)
		}
	}

	return allStackNames, nil
}

var terraformNames = integrations.TerraformNames{Spacelift: BuildSpaceliftStackNameFromComponentConfig}

// BuildSpaceliftStackNameFromComponentConfig builds Spacelift stack name from the component config.
func BuildSpaceliftStackNameFromComponentConfig(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo schema.ConfigAndStacksInfo,
) (string, error) {
	defer perf.Track(atmosConfig, "exec.BuildSpaceliftStackNameFromComponentConfig")()

	var spaceliftStackName string
	var spaceliftSettingsSection map[string]any
	var contextPrefix string
	var err error

	if i, ok2 := configAndStacksInfo.ComponentSettingsSection["spacelift"]; ok2 {
		spaceliftSettingsSection = i.(map[string]any)
	}

	// Spacelift stack
	if spaceliftWorkspaceEnabled, ok := spaceliftSettingsSection["workspace_enabled"].(bool); ok && spaceliftWorkspaceEnabled {
		context := cfg.IntegrationNameContext(configAndStacksInfo.ComponentVarsSection)
		context.Component = strings.ReplaceAll(configAndStacksInfo.ComponentFromArg, "/", spaceliftNameSeparator)

		if atmosConfig.Stacks.NameTemplate != "" {
			contextPrefix, err = processStackNameTemplate(atmosConfig, configAndStacksInfo.Stack, atmosConfig.Stacks.NameTemplate, configAndStacksInfo.ComponentSection, atmosConfig.Templates.Settings.IgnoreMissingTemplateValues)
			if err != nil {
				return "", err
			}
		} else {
			contextPrefix, err = cfg.GetContextPrefix(configAndStacksInfo.Stack, &context, GetStackNamePattern(atmosConfig), configAndStacksInfo.Stack)
			if err != nil {
				return "", err
			}
		}
		if err = ensureLiteralStackIdentity(configAndStacksInfo.Stack, contextPrefix, configAndStacksInfo.ComponentSection); err != nil {
			return "", err
		}

		spaceliftStackName, _, err = BuildSpaceliftStackName(spaceliftSettingsSection, context, contextPrefix)
		if err != nil {
			return "", err
		}
	}

	return cfg.ResolvedIntegrationName(spaceliftStackName), nil
}
