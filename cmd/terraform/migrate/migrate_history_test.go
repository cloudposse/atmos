package migrate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// envValue returns the value of key in a KEY=VALUE environment list.
func envValue(t *testing.T, env []string, key string) string {
	t.Helper()

	prefix := key + "="
	for _, entry := range env {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			return entry[len(prefix):]
		}
	}
	require.Failf(t, "missing environment variable", "%s not found", key)
	return ""
}

// TestTfmigrateListRowMatchesPlanHistory verifies that `migrate list` reports the same history key
// and workspace that `migrate plan` and `migrate apply` export, for plain, namespaced and derived
// components. The list reads the described component; plan and apply read the processed stack info.
func TestTfmigrateListRowMatchesPlanHistory(t *testing.T) {
	tests := []struct {
		name             string
		atmosComponent   string
		componentSection map[string]any
		planInfo         schema.ConfigAndStacksInfo
		wantKey          string
	}{
		{
			name:             "plain component",
			atmosComponent:   "vpc",
			componentSection: map[string]any{cfg.ComponentSectionName: "vpc", cfg.WorkspaceSectionName: "dev"},
			planInfo:         schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", FinalComponent: "vpc", TerraformWorkspace: "dev"},
			wantKey:          "tfmigrate/dev/vpc/dev/history.json",
		},
		{
			name:           "derived through metadata.component",
			atmosComponent: "vpc-blue",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
				cfg.MetadataSectionName:  map[string]any{cfg.ComponentSectionName: "vpc"},
				cfg.WorkspaceSectionName: "dev-vpc-blue",
			},
			planInfo: schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc-blue", FinalComponent: "vpc", TerraformWorkspace: "dev-vpc-blue"},
			wantKey:  "tfmigrate/dev/vpc/dev-vpc-blue/history.json",
		},
		{
			name:           "derived from a namespaced folder",
			atmosComponent: "network",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "infra/vpc",
				cfg.WorkspaceSectionName: "dev-network",
			},
			planInfo: schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "network", FinalComponent: "vpc", TerraformWorkspace: "dev-network"},
			wantKey:  "tfmigrate/dev/vpc/dev-network/history.json",
		},
		{
			name:             "namespaced component name",
			atmosComponent:   "infra/vpc",
			componentSection: map[string]any{cfg.ComponentSectionName: "infra/vpc", cfg.WorkspaceSectionName: "dev"},
			planInfo:         schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "infra/vpc", FinalComponent: "vpc", TerraformWorkspace: "dev"},
			wantKey:          "tfmigrate/dev/vpc/dev/history.json",
		},
		{
			name:             "no workspace uses the default workspace",
			atmosComponent:   "vpc",
			componentSection: map[string]any{},
			planInfo:         schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", FinalComponent: "vpc"},
			wantKey:          "tfmigrate/dev/vpc/default/history.json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := tfmigrateListRow("dev", tt.atmosComponent, tt.componentSection)
			assert.Equal(t, tt.wantKey, row[tfmigrateListKeyHistoryKey])
			// The component column still names the Atmos component the user selects.
			assert.Equal(t, tt.atmosComponent, row[tfmigrateListKeyComponent])

			env, err := buildTfmigrateEnv(&schema.AtmosConfiguration{BasePath: "."}, &tt.planInfo, nil)
			require.NoError(t, err)
			assert.Equal(t, envValue(t, env, "ATMOS_TFMIGRATE_HISTORY_KEY"), row[tfmigrateListKeyHistoryKey])
			assert.Equal(t, envValue(t, env, "ATMOS_TERRAFORM_WORKSPACE"), row[tfmigrateListKeyWorkspace])
		})
	}
}
