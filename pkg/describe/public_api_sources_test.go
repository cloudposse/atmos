package describe

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource/sourcetest"
)

// Regression tests for #3833: public describe APIs returned the internal YAML function
// source transport (with a per-process id and the manifest path) for unevaluated functions.

func TestProcessComponentInStackReturnsPlainFunctionStrings(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)

	component, err := ProcessComponentInStack("app", "dev", project.Dir, project.Dir,
		WithProcessYamlFunctions(false))
	require.NoError(t, err)

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	sourcetest.RequireExpectedVars(t, vars)
	sourcetest.RequireNoTransport(t, component, project)
}

func TestProcessComponentFromContextReturnsPlainFunctionStrings(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)

	component, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:          "app",
		Stage:              "dev",
		AtmosCliConfigPath: project.Dir,
		AtmosBasePath:      project.Dir,
	}, WithProcessYamlFunctions(false))
	require.NoError(t, err)

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	sourcetest.RequireExpectedVars(t, vars)
	sourcetest.RequireNoTransport(t, component, project)
}

func TestExecuteDescribeComponentReturnsPlainFunctionStrings(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)
	t.Chdir(project.Dir)

	component, err := ExecuteDescribeComponent("app", "dev", true, false, nil)
	require.NoError(t, err)

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	sourcetest.RequireExpectedVars(t, vars)
	sourcetest.RequireNoTransport(t, component, project)
}

func TestPublicResultConvertsSourcesAndKeepsErrors(t *testing.T) {
	t.Parallel()

	source := (yamlsource.Source{Tag: "!env", Argument: "AWS_REGION", File: "/abs/stacks/dev.yaml", Line: 3}).Encode()

	got, err := publicResult(map[string]any{"vars": map[string]any{"region": source}}, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"vars": map[string]any{"region": "!env AWS_REGION"}}, got)

	partial := map[string]any{"vars": map[string]any{"region": source}}
	got, err = publicResult(partial, errUtils.ErrNilParam)
	require.ErrorIs(t, err, errUtils.ErrNilParam)
	assert.Equal(t, partial, got, "an error result is returned as is")

	got, err = publicResult(nil, nil)
	require.NoError(t, err)
	assert.Nil(t, got)
}
