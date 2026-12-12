package spacelift

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource/sourcetest"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Regression tests for #3833: the public Spacelift APIs returned the internal YAML function
// source transport for unevaluated functions. They now return yamlsource.Unevaluated values.

// spaceliftManifest is sourcetest.StackManifest with Spacelift enabled for the component.
var spaceliftManifest = strings.Replace(sourcetest.StackManifest, "    app:\n", "    app:\n      settings:\n        spacelift:\n          workspace_enabled: true\n", 1)

func writeSpaceliftProject(t *testing.T) sourcetest.Project {
	t.Helper()
	project := sourcetest.WriteProject(t)
	require.NoError(t, os.WriteFile(project.StackFile, []byte(spaceliftManifest), 0o600))
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)
	return project
}

func onlyStackVars(t *testing.T, stacks map[string]any) map[string]any {
	t.Helper()
	require.Len(t, stacks, 1, "the enabled component produces one Spacelift stack")
	for _, stack := range stacks {
		config, ok := stack.(map[string]any)
		require.True(t, ok)
		vars, ok := config["vars"].(map[string]any)
		require.True(t, ok, "Spacelift stack vars")
		return vars
	}
	return nil
}

func TestCreateSpaceliftStacksReturnsUnevaluatedFunctions(t *testing.T) {
	for name, filePaths := range map[string]func(sourcetest.Project) []string{
		"explicit file paths":  func(p sourcetest.Project) []string { return []string{p.StackFile} },
		"discovered manifests": func(sourcetest.Project) []string { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			project := writeSpaceliftProject(t)
			t.Chdir(project.Dir)

			stacks, err := CreateSpaceliftStacks(project.StacksDir, project.ComponentsDir, "", "", "",
				filePaths(project), false, false, false, "stacks/%s.yaml")
			require.NoError(t, err)

			sourcetest.RequireExpectedVars(t, onlyStackVars(t, stacks))
			sourcetest.RequireNoTransport(t, stacks)
			sourcetest.RequireNoProjectPath(t, stacks, project)
		})
	}
}

func TestTransformStackConfigToSpaceliftStacksReturnsUnevaluatedFunctions(t *testing.T) {
	project := writeSpaceliftProject(t)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{AtmosCliConfigPath: project.Dir, AtmosBasePath: project.Dir}, true)
	require.NoError(t, err)

	source := (yamlsource.Source{Tag: "!env", Argument: "AWS_REGION", File: project.StackFile, Line: 3}).Encode()
	stacks := map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"settings": map[string]any{"spacelift": map[string]any{"workspace_enabled": true}},
						"vars":     map[string]any{"stage": "dev", "region": source},
					},
				},
			},
		},
	}

	result, err := TransformStackConfigToSpaceliftStacks(&atmosConfig, stacks, "stacks/%s.yaml", "", "", false, nil)
	require.NoError(t, err)

	vars := onlyStackVars(t, result)
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}, vars["region"])
	sourcetest.RequireNoTransport(t, result)
	sourcetest.RequireNoProjectPath(t, result, project)
}
