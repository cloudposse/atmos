package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestDescribeStacksWorkspaceMatchesProcessStacks verifies that describe stacks reports the same
// Terraform workspace that plan and apply select, including for components derived from another
// Terraform component through `component` or `metadata.component`.
func TestDescribeStacksWorkspaceMatchesProcessStacks(t *testing.T) {
	writeManifestLoadFixture(t, "dev.yaml", `vars:
  stage: dev
components:
  terraform:
    app: {}
    app-blue:
      metadata:
        component: app
    app-green:
      component: app
    app-pinned:
      metadata:
        component: app
        terraform_workspace: pinned
`)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	stacks, err := ExecuteDescribeStacks(&atmosConfig, "dev", nil, nil, nil, false, true, true, false, nil, nil)
	require.NoError(t, err)
	terraformComponents := stacks["dev"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)

	tests := []struct {
		component string
		want      string
	}{
		{component: "app", want: "dev"},
		{component: "app-blue", want: "dev-app-blue"},
		{component: "app-green", want: "dev-app-green"},
		{component: "app-pinned", want: "pinned"},
	}

	for _, tt := range tests {
		t.Run(tt.component, func(t *testing.T) {
			described := terraformComponents[tt.component].(map[string]any)
			assert.Equal(t, tt.want, described["workspace"], "describe stacks workspace")

			info, err := ProcessStacks(&atmosConfig, schema.ConfigAndStacksInfo{
				ComponentFromArg: tt.component,
				Stack:            "dev",
				ComponentType:    cfg.TerraformComponentType,
			}, true, true, true, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, info.TerraformWorkspace, described["workspace"], "describe stacks must match plan and apply")
		})
	}
}
