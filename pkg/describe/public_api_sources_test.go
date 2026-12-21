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
// They now return yamlsource.Unevaluated values.

func TestProcessComponentInStackReturnsUnevaluatedFunctions(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)

	component, err := ProcessComponentInStack("app", "dev", project.Dir, project.Dir,
		WithProcessYamlFunctions(false))
	require.NoError(t, err)

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	sourcetest.RequireExpectedVars(t, vars)
	sourcetest.RequireNoTransport(t, component)
	sourcetest.RequireNoProjectPath(t, component["vars"], project)
}

func TestProcessComponentFromContextReturnsUnevaluatedFunctions(t *testing.T) {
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
	sourcetest.RequireNoTransport(t, component)
	sourcetest.RequireNoProjectPath(t, component["vars"], project)
}

func TestExecuteDescribeComponentReturnsUnevaluatedFunctions(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)
	t.Chdir(project.Dir)

	component, err := ExecuteDescribeComponent("app", "dev", true, false, nil)
	require.NoError(t, err)

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	sourcetest.RequireExpectedVars(t, vars)
	sourcetest.RequireNoTransport(t, component)
	sourcetest.RequireNoProjectPath(t, component["vars"], project)
}

func TestPublicResultConvertsSourcesAndKeepsErrors(t *testing.T) {
	t.Parallel()

	source := (yamlsource.Source{Tag: "!env", Argument: "AWS_REGION", File: "/abs/stacks/dev.yaml", Line: 3}).Encode()

	got, err := publicResult(map[string]any{"vars": map[string]any{"region": source, "quoted": "!env AWS_REGION"}}, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"vars": map[string]any{
		"region": yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"},
		"quoted": "!env AWS_REGION",
	}}, got, "the unevaluated function and the authored string are told apart")

	partial := map[string]any{"vars": map[string]any{"region": source}}
	got, err = publicResult(partial, errUtils.ErrNilParam)
	require.ErrorIs(t, err, errUtils.ErrNilParam)
	assert.Equal(t, partial, got, "an error result is returned as is")

	got, err = publicResult(nil, nil)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestProcessComponentInStackSkipsOnlyTheNamedFunctions(t *testing.T) {
	project := sourcetest.WriteProject(t)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)
	t.Setenv("AWS_REGION", "us-east-2")

	component, err := ProcessComponentInStack("app", "dev", project.Dir, project.Dir,
		WithProcessYamlFunctions(true),
		WithSkipYamlFunctions(ChildProcessYamlFunctions()...))
	require.NoError(t, err, "a skipped !terraform.output must not run terraform")

	vars, ok := component["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!terraform.output", Arg: "vpc vpc_id"}, vars["vpc_id"], "the skipped function is unevaluated")
	assert.Equal(t, "us-east-2", vars["region"], "!env is evaluated")
	assert.Equal(t, "app-name", vars["name"], "!template is evaluated")
	assert.Equal(t, "!env QUOTED", vars["quoted"], "an authored string stays a string")
	sourcetest.RequireNoTransport(t, component)
	sourcetest.RequireNoProjectPath(t, component["vars"], project)
}

func TestWithSkipYamlFunctionsAccumulates(t *testing.T) {
	t.Parallel()

	o := applyProcessOptions([]ProcessOption{WithSkipYamlFunctions("!exec"), WithSkipYamlFunctions("!terraform.output", "!store")})
	assert.Equal(t, []string{"!exec", "!terraform.output", "!store"}, o.skipYamlFunctions)
	assert.True(t, o.processYamlFunctions, "skipping functions does not disable the others")
	assert.Empty(t, defaultProcessOptions().skipYamlFunctions)
}

func TestChildProcessYamlFunctions(t *testing.T) {
	t.Parallel()

	functions := ChildProcessYamlFunctions()
	assert.Equal(t, []string{"!terraform.output", "!exec"}, functions)
	functions[0] = "changed"
	assert.Equal(t, "!terraform.output", ChildProcessYamlFunctions()[0], "each call returns a new slice")
}
