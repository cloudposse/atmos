package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

// Compile-time sentinels for the spec fields these tests exercise.
var (
	_ = script.CommandSpec{LongDescription: "", Examples: nil, Experimental: false, Deprecated: "", FlagStatus: nil}
	_ = script.FlagStatus{Internal: false, Deprecated: ""}
)

// captureSpec returns a parser that records the declared spec and lets the command run.
func captureSpec(captured *script.CommandSpec) Parser {
	return func(_ *starlark.Thread, spec script.CommandSpec) (script.CommandInput, error) {
		*captured = spec
		return script.CommandInput{Args: map[string]any{}, Flags: map[string]any{}}, nil
	}
}

func TestCommandDeclaresHelpAndLifecycle(t *testing.T) {
	t.Parallel()
	var spec script.CommandSpec
	var events []string
	_, err := executeCLI(`
cli.command(run=lambda args, flags: None, name="deploy", description="Deploy",
    long_description="Deploy a component.\n\nRuns plan, then apply.",
    examples=["# Deploy the VPC\natmos deploy vpc", "atmos deploy eks"],
    experimental=True, deprecated="use apply instead",
    flags=[cli.flag("stack"),
           cli.flag("environment", deprecated="use --stack instead"),
           cli.flag("dump", type="bool", internal=True, env="DEPLOY_DUMP")])
`, captureSpec(&spec), &events)
	require.NoError(t, err)

	assert.Equal(t, "Deploy a component.\n\nRuns plan, then apply.", spec.LongDescription)
	assert.Equal(t, []string{"# Deploy the VPC\natmos deploy vpc", "atmos deploy eks"}, spec.Examples)
	assert.True(t, spec.Experimental)
	assert.Equal(t, "use apply instead", spec.Deprecated)
	assert.Equal(t, map[string]script.FlagStatus{
		"environment": {Deprecated: "use --stack instead"},
		"dump":        {Internal: true},
	}, spec.FlagStatus, "only flags with a status are recorded")
	require.Len(t, spec.Flags, 3)
	assert.Equal(t, []string{"DEPLOY_DUMP"}, spec.Flags[2].GetEnvVars(), "an internal flag keeps its env binding")
}

func TestCommandWithoutLifecycleLeavesDefaults(t *testing.T) {
	t.Parallel()
	var spec script.CommandSpec
	var events []string
	_, err := executeCLI(`cli.command(run=lambda args, flags: None, flags=[cli.flag("stack")])`, captureSpec(&spec), &events)
	require.NoError(t, err)

	assert.Empty(t, spec.LongDescription)
	assert.Empty(t, spec.Examples)
	assert.False(t, spec.Experimental)
	assert.Empty(t, spec.Deprecated)
	assert.Nil(t, spec.FlagStatus)
}

func TestCommandRejectsNonStringExamples(t *testing.T) {
	t.Parallel()
	var spec script.CommandSpec
	var events []string
	_, err := executeCLI(`cli.command(run=lambda args, flags: None, examples=[1])`, captureSpec(&spec), &events)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
	assert.Contains(t, err.Error(), "examples must be a list of strings")
}
