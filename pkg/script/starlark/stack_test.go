package starlark

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
	"github.com/cloudposse/atmos/pkg/stack/scriptinventory"
)

func TestComputedStackDispatch(t *testing.T) {
	for _, tc := range []struct {
		call string
		argv []string
	}{
		{`prod.plan(flags={"component":"app"})`, []string{"stack", "plan", "--component=app", "--stack=prod"}},
		{`atmos.stack("plan",flags={"stack":"prod","component":"app"})`, []string{"stack", "plan", "--component=app", "--stack=prod"}},
		{`atmos.run(["--no-color","stack","deploy","--stack=prod"])`, []string{"--no-color", "stack", "deploy", "--stack=prod"}},
		{`atmos.run(["--no-color","false","stack","plan","--stack=prod"])`, []string{"--no-color", "false", "stack", "plan", "--stack=prod"}},
		{`atmos.run(["--no-color=false","stack","plan","--stack=prod"])`, []string{"--no-color=false", "stack", "plan", "--stack=prod"}},
		{`atmos.run(["-C/tmp/project","stack","plan","--stack=prod"])`, []string{"-C/tmp/project", "stack", "plan", "--stack=prod"}},
		{`atmos.run(["-C","/tmp/project","stack","plan","--stack=prod"])`, []string{"-C", "/tmp/project", "stack", "plan", "--stack=prod"}},
		{`atmos.run(["-C=/tmp/project","stack","plan","--stack=prod"])`, []string{"-C=/tmp/project", "stack", "plan", "--stack=prod"}},
		{`atmos.stack("--no-color","plan",flags={"stack":"prod"})`, []string{"stack", "--no-color", "plan", "--stack=prod"}},
		{`atmos.describe("component","app",flags={"stack":"prod"})`, []string{"describe", "component", "app", "--stack=prod"}},
	} {
		t.Run(tc.call, func(t *testing.T) {
			runner := NewMockRunner(gomock.NewController(t))
			var snapshotPath string
			runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
				require.Equal(t, tc.argv, spec.Args)
				ref := envpkg.SliceToMap(spec.Env)[scriptinventory.Env]
				_, snapshotPath, _ = strings.Cut(ref, ":")
				inventory, err := scriptinventory.Read(ref)
				require.NoError(t, err)
				require.Equal(t, map[string]any{"replicas": 6}, inventory["prod"]["vars"])
				require.Contains(t, inventory, "shared")
				require.NoError(t, os.WriteFile(snapshotPath, []byte("{}"), 0o600))
				_, err = scriptinventory.Read(ref)
				require.ErrorContains(t, err, "changed during execution")
				return process.Result{}
			})
			_, err := New(WithProcessRunner(runner), WithAtmosCommands(testAtmosCatalog())).Execute(t.Context(), script.Spec{
				Source: "prod = stack.new(\"prod\", vars={\"replicas\": 2*3})\nshared = stack.new(\"shared\")\ndef main(args, flags):\n    return " + tc.call + "\ncli.command(run=main)",
				ParseCommand: func(context.Context, script.CommandSpec) (script.CommandInput, error) {
					return script.CommandInput{}, nil
				},
			})
			require.NoError(t, err)
			require.NoFileExists(t, snapshotPath)
		})
	}
}

func TestComputedStackExecutionBoundary(t *testing.T) {
	for _, tc := range []struct {
		source string
		help   bool
		want   string
	}{
		{"p.plan()", false, "run callback"},
		{`atmos.run(["--no-color","stack","plan"])`, false, "run callback"},
		{`atmos.run(["--no-color","maybe","stack","plan"])`, false, "could not resolve"},
		{`atmos.run(["-X/tmp/project","stack","plan"])`, false, "could not resolve"},
		{`atmos.describe("affected")`, false, "revision-backed"},
		{"def run(args, flags):\n    p.deploy()\ncli.command(run=run)", true, ""},
		{"def run(args, flags):\n    p.plan(flags={\"-s\":\"other\"})\ncli.command(run=run)", false, "omit the stack flag"},
		{"stack.new(\"prod\")", false, "already declared"},
	} {
		runner := NewMockRunner(gomock.NewController(t))
		_, err := New(WithProcessRunner(runner), WithAtmosCommands(testAtmosCatalog())).Execute(t.Context(), script.Spec{
			Source: "p = stack.new(\"prod\")\n" + tc.source,
			ParseCommand: func(context.Context, script.CommandSpec) (script.CommandInput, error) {
				return script.CommandInput{Help: tc.help}, nil
			},
		})
		if tc.want == "" {
			require.NoError(t, err)
		} else {
			require.ErrorContains(t, err, tc.want)
		}
	}
}
