package atlantis

import (
	"strings"

	"github.com/go-viper/mapstructure/v2"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// ProjectNameFromComponentConfig builds an Atlantis project name from the component config.
func ProjectNameFromComponentConfig(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo *schema.ConfigAndStacksInfo,
) (string, error) {
	defer perf.Track(atmosConfig, "atlantis.ProjectNameFromComponentConfig")()

	settings, _ := configAndStacksInfo.ComponentSettingsSection["atlantis"].(map[string]any)
	var template schema.AtlantisProjectConfig
	if inline, ok := settings["project_template"].(map[string]any); ok {
		if err := mapstructure.Decode(inline, &template); err != nil {
			return "", err
		}
	} else if name, _ := settings["project_template_name"].(string); name != "" {
		template = atmosConfig.Integrations.Atlantis.ProjectTemplates[name]
	}
	if template.Name == "" {
		return "", nil
	}
	context := cfg.GetContextFromVars(configAndStacksInfo.ComponentVarsSection)
	context.Component = strings.ReplaceAll(configAndStacksInfo.ComponentFromArg, "/", "-")
	return cfg.ReplaceContextTokens(&context, template.Name), nil
}
