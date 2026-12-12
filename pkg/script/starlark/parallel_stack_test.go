package starlark

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
	"github.com/cloudposse/atmos/pkg/stack/scriptinventory"
)

func TestParallelComputedStackCallbackScope(t *testing.T) {
	const declarations = `prod = stack.new("prod", vars={"replicas": 6})
def nested():
    steps.parallel([prod.plan])
def run(args, flags):
    steps.parallel([nested])
def noop(args, flags):
    pass
`
	for _, tc := range []struct {
		name       string
		code       string
		dispatches bool
	}{
		{"inside run", "cli.command(run=run)", true},
		{"before run", "steps.parallel([nested])", false},
		{"validate", "cli.command(validate=run, run=noop)", false},
		{"after run", "cli.command(run=noop)\nsteps.parallel([nested])", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := NewMockRunner(gomock.NewController(t))
			if tc.dispatches {
				runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
					inventory, err := scriptinventory.Read(envpkg.SliceToMap(spec.Env)[scriptinventory.Env])
					if assert.NoError(t, err) {
						assert.Equal(t, map[string]any{"replicas": 6}, inventory["prod"]["vars"])
					}
					return process.Result{}
				})
			}
			_, err := New(WithProcessRunner(runner), WithAtmosCommands(testAtmosCatalog())).Execute(t.Context(), script.Spec{
				Source: declarations + tc.code,
				ParseCommand: func(context.Context, script.CommandSpec) (script.CommandInput, error) {
					return script.CommandInput{}, nil
				},
			})
			if tc.dispatches {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "run callback")
			}
		})
	}
}
