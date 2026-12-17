package atlantis

import (
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestProjectNameFromComponentConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		atmosConfig     schema.AtmosConfiguration
		configAndStacks schema.ConfigAndStacksInfo
		expectedName    string
		expectedErr     bool
	}{
		{
			name:        "project_template provided",
			atmosConfig: schema.AtmosConfiguration{},
			configAndStacks: schema.ConfigAndStacksInfo{
				ComponentSettingsSection: map[string]interface{}{
					"atlantis": map[string]interface{}{
						"project_template": map[string]interface{}{
							"Name": "test-project-{component}",
						},
					},
				},
				ComponentFromArg: "test/component",
				ComponentVarsSection: map[string]interface{}{
					"environment": "dev",
				},
			},
			expectedName: "test-project-test-component",
			expectedErr:  false,
		},
		{
			name: "project_template_name provided",
			atmosConfig: schema.AtmosConfiguration{
				Integrations: schema.Integrations{
					Atlantis: schema.Atlantis{
						ProjectTemplates: map[string]schema.AtlantisProjectConfig{
							"template1": {
								Name: "template-project-{component}",
							},
						},
					},
				},
			},
			configAndStacks: schema.ConfigAndStacksInfo{
				ComponentSettingsSection: map[string]interface{}{
					"atlantis": map[string]interface{}{
						"project_template_name": "template1",
					},
				},
				ComponentFromArg: "test/component",
				ComponentVarsSection: map[string]interface{}{
					"environment": "dev",
				},
			},
			expectedName: "template-project-test-component",
			expectedErr:  false,
		},
		{
			name: "unknown named template",
			configAndStacks: schema.ConfigAndStacksInfo{
				ComponentSettingsSection: map[string]any{
					"atlantis": map[string]any{"project_template_name": "retired"},
				},
			},
			expectedName: "",
		},
		{
			name:        "no atlantis settings",
			atmosConfig: schema.AtmosConfiguration{},
			configAndStacks: schema.ConfigAndStacksInfo{
				ComponentSettingsSection: map[string]interface{}{},
				ComponentFromArg:         "test/component",
			},
			expectedName: "",
			expectedErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ProjectNameFromComponentConfig(&tt.atmosConfig, &tt.configAndStacks)

			if (err != nil) != tt.expectedErr {
				t.Errorf("ProjectNameFromComponentConfig() error = %v, expectedErr %v", err, tt.expectedErr)
				return
			}

			if got != tt.expectedName {
				t.Errorf("ProjectNameFromComponentConfig() got = %v, want %v", got, tt.expectedName)
			}
		})
	}
}

func TestInvalidProjectNameTemplateClassifiesDecodeError(t *testing.T) {
	info := &schema.ConfigAndStacksInfo{ComponentSettingsSection: map[string]any{"atlantis": map[string]any{"project_template": map[string]any{"delete_source_branch_on_merge": "invalid"}}}}
	_, err := ProjectNameFromComponentConfig(&schema.AtmosConfiguration{}, info)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	var cause *mapstructure.DecodeError
	require.ErrorAs(t, err, &cause)
}
