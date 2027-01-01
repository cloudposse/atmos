package exec

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestProcessTerraformComponentsIndexed_BasePathTrack verifies that switching the stack-level
// `components.terraform.base_path` between BASE and HEAD marks the component as affected even when no
// file changed, and that an unchanged track is not reported.
func TestProcessTerraformComponentsIndexed_BasePathTrack(t *testing.T) {
	project := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 project,
		BasePathAbsolute:         project,
		TerraformDirAbsolutePath: filepath.Join(project, "components", "terraform"),
		Components: schema.Components{
			Terraform: schema.Terraform{BasePath: filepath.Join("components", "terraform")},
		},
	}
	beta := filepath.Join("components", "terraform", "beta")
	prod := filepath.Join("components", "terraform", "prod")

	tests := []struct {
		name      string
		remote    string
		local     string
		wantCount int
	}{
		{name: "switched from beta to prod", remote: beta, local: prod, wantCount: 1},
		{name: "setting added", remote: "", local: prod, wantCount: 1},
		{name: "setting removed", remote: prod, local: "", wantCount: 1},
		{name: "track unchanged", remote: prod, local: prod, wantCount: 0},
		{name: "no track on either side", remote: "", local: "", wantCount: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			section := func(track string) map[string]any {
				component := map[string]any{"component": "vpc", "metadata": map[string]any{}}
				if track != "" {
					component["base_path"] = track
				}
				return component
			}
			stacks := func(track string) (map[string]any, map[string]any) {
				terraform := map[string]any{"vpc": section(track)}
				return terraform, map[string]any{"prod": map[string]any{"components": map[string]any{"terraform": terraform}}}
			}
			_, remoteStacks := stacks(tt.remote)
			terraform, currentStacks := stacks(tt.local)

			affected, err := processTerraformComponentsIndexed(
				"prod", terraform, &remoteStacks, &currentStacks, atmosConfig,
				newChangedFilesIndex(atmosConfig, []string{}, project), newComponentPathPatternCache(),
				false, false, AffectedFilter{},
			)
			require.NoError(t, err)
			require.Len(t, affected, tt.wantCount)
			if tt.wantCount > 0 {
				assert.Equal(t, "vpc", affected[0].Component)
				assert.Equal(t, affectedReasonStackBasePath, affected[0].Affected)
			}
		})
	}
}
