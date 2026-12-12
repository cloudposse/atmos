package cmd

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// templatedInputsCase describes one template form in inputs.sources: the command declaration,
// how to invoke it, the file the template selects, and a sibling file it does not select.
type templatedInputsCase struct {
	name       string
	source     string
	arguments  []schema.CommandArgument
	flags      []schema.CommandFlag
	runArgs    []string
	flagValues map[string]string
	env        map[string]string
	globalEnv  map[string]string
	commandEnv []schema.CommandEnv
	stepEnv    map[string]string
	selected   []string
	unselected []string
}

// writeFixtureFile writes content to the file at tmpDir joined with parts, creating parents.
func writeFixtureFile(t *testing.T, tmpDir string, parts []string, content string) string {
	t.Helper()
	path := filepath.Join(append([]string{tmpDir}, parts...)...)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func findTemplatedInputsCommand(t *testing.T, name string) *cobra.Command {
	t.Helper()
	for _, c := range RootCmd.Commands() {
		if c.Name() == name {
			return c
		}
	}
	require.FailNowf(t, "command not registered", "%s", name)
	return nil
}

// TestCustomCommandIntegration_TemplatedInputsSources verifies that inputs.sources renders with
// the same template data as the step's command -- a positional argument, a flag value, and an
// environment variable -- so the checksum tracks the file the template selects: the first run
// executes, an unchanged second run skips, editing a file the template does not select still
// skips, and editing the selected file runs the step again.
func TestCustomCommandIntegration_TemplatedInputsSources(t *testing.T) {
	cases := []templatedInputsCase{
		{
			name:       "argument",
			source:     "builds/{{ .Arguments.target }}/**",
			arguments:  []schema.CommandArgument{{Name: "target"}},
			runArgs:    []string{"api"},
			selected:   []string{"builds", "api", "main.go"},
			unselected: []string{"builds", "web", "main.go"},
		},
		{
			name:       "flag",
			source:     "configs/{{ .Flags.variant }}.yaml",
			flags:      []schema.CommandFlag{{Name: "variant", Type: "string"}},
			flagValues: map[string]string{"variant": "dev"},
			selected:   []string{"configs", "dev.yaml"},
			unselected: []string{"configs", "prod.yaml"},
		},
		{
			name:       "env",
			source:     "{{ .env.BUILD_DIR }}/src/**",
			env:        map[string]string{"BUILD_DIR": "selected-dir"},
			selected:   []string{"selected-dir", "src", "main.go"},
			unselected: []string{"other-dir", "src", "main.go"},
		},
		{
			name:       "command env",
			source:     "{{ .env.BUILD_DIR }}/src/**",
			commandEnv: []schema.CommandEnv{{Key: "BUILD_DIR", Value: "selected-dir"}},
			selected:   []string{"selected-dir", "src", "main.go"},
			unselected: []string{"other-dir", "src", "main.go"},
		},
		{
			// A templated command env value replaces the process value of the same key, as it
			// does for the command: process BUILD_DIR=old, command BUILD_DIR=<target argument>.
			name:       "templated command env",
			source:     "{{ .env.BUILD_DIR }}/**",
			arguments:  []schema.CommandArgument{{Name: "target"}},
			runArgs:    []string{"new"},
			env:        map[string]string{"BUILD_DIR": "old"},
			commandEnv: []schema.CommandEnv{{Key: "BUILD_DIR", Value: "{{ .Arguments.target }}"}},
			selected:   []string{"new", "main.go"},
			unselected: []string{"old", "main.go"},
		},
		{
			// The step's own env wins over the process environment for freshness, as it does
			// for the step's execution: process BUILD_DIR=old, step BUILD_DIR=new.
			name:       "step env",
			source:     "{{ .env.BUILD_DIR }}/*.txt",
			env:        map[string]string{"BUILD_DIR": "old"},
			stepEnv:    map[string]string{"BUILD_DIR": "new"},
			selected:   []string{"new", "a.txt"},
			unselected: []string{"old", "a.txt"},
		},
		{
			// The step's own env wins over the command-level env, and renders with it.
			name:       "templated step env",
			source:     "{{ .env.BUILD_DIR }}/*.txt",
			commandEnv: []schema.CommandEnv{{Key: "ROOT", Value: "base"}, {Key: "BUILD_DIR", Value: "old"}},
			stepEnv:    map[string]string{"BUILD_DIR": "{{ .env.ROOT }}/new"},
			selected:   []string{"base", "new", "a.txt"},
			unselected: []string{"old", "a.txt"},
		},
		{
			// The global atmos.yaml env wins over the process environment, as it does for the
			// step's execution: process BUILD_DIR=old, global BUILD_DIR=new.
			name:       "global env",
			source:     "{{ .env.BUILD_DIR }}/**",
			env:        map[string]string{"BUILD_DIR": "old"},
			globalEnv:  map[string]string{"BUILD_DIR": "new"},
			selected:   []string{"new", "main.go"},
			unselected: []string{"old", "main.go"},
		},
		{
			// The command env wins over the global env.
			name:       "command env over global env",
			source:     "{{ .env.BUILD_DIR }}/**",
			globalEnv:  map[string]string{"BUILD_DIR": "old"},
			commandEnv: []schema.CommandEnv{{Key: "BUILD_DIR", Value: "new"}},
			selected:   []string{"new", "main.go"},
			unselected: []string{"old", "main.go"},
		},
		{
			// A command env value renders with the values before it only, as it does for the
			// step's execution: process B=old, command env [A="{{ .env.B }}", B="new"], so A=old.
			name:       "sequential command env",
			source:     "{{ .env.A }}/**",
			env:        map[string]string{"B": "old"},
			commandEnv: []schema.CommandEnv{{Key: "A", Value: "{{ .env.B }}"}, {Key: "B", Value: "new"}},
			selected:   []string{"old", "main.go"},
			unselected: []string{"new", "main.go"},
		},
		{
			// Indexing the root data selects the command env value, not the process value.
			name:       "root index",
			source:     `{{ index . "env" "BUILD_DIR" }}/**`,
			env:        map[string]string{"BUILD_DIR": "old"},
			commandEnv: []schema.CommandEnv{{Key: "BUILD_DIR", Value: "new"}},
			selected:   []string{"new", "main.go"},
			unselected: []string{"old", "main.go"},
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if testing.Short() {
				t.Skipf("Skipping integration test in short mode")
			}
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			_ = NewTestKit(t)
			atmosConfig := loadAuthMockAtmosConfig(t)
			tmpDir := t.TempDir()
			atmosConfig.BasePath = tmpDir
			atmosConfig.Env = tc.globalEnv

			selected := writeFixtureFile(t, tmpDir, tc.selected, "v1")
			unselected := writeFixtureFile(t, tmpDir, tc.unselected, "v1")
			runLog := filepath.Join(tmpDir, "run.txt")

			name := []string{"ti-arg", "ti-flag", "ti-env", "ti-command-env", "ti-templated-command-env", "ti-step-env", "ti-templated-step-env", "ti-global-env", "ti-command-over-global-env", "ti-sequential-command-env", "ti-root-index"}[i]
			atmosConfig.Commands = []schema.Command{{
				Name:             name,
				WorkingDirectory: tmpDir,
				Arguments:        tc.arguments,
				Flags:            tc.flags,
				Env:              tc.commandEnv,
				Steps: schema.Tasks{{
					Type:    "shell",
					Command: customCommandAppendHelperCommand(t, runLog, "ran"),
					Env:     tc.stepEnv,
					Inputs:  &schema.Inputs{Sources: []string{tc.source}},
				}},
			}}
			require.NoError(t, processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd))
			target := findTemplatedInputsCommand(t, name)
			for flagName, value := range tc.flagValues {
				flag := target.Flag(flagName)
				require.NotNil(t, flag, "flag %s must be registered", flagName)
				require.NoError(t, flag.Value.Set(value))
			}

			countRuns := func() int {
				content, readErr := os.ReadFile(runLog)
				if os.IsNotExist(readErr) {
					return 0
				}
				require.NoError(t, readErr)
				return len(splitNonEmptyLines(string(content)))
			}

			target.Run(target, tc.runArgs)
			assert.Equal(t, 1, countRuns(), "first run must execute")

			target.Run(target, tc.runArgs)
			assert.Equal(t, 1, countRuns(), "unchanged second run must skip")

			require.NoError(t, os.WriteFile(unselected, []byte("v2"), 0o644))
			target.Run(target, tc.runArgs)
			assert.Equal(t, 1, countRuns(), "editing a file the template does not select must still skip")

			require.NoError(t, os.WriteFile(selected, []byte("v2"), 0o644))
			target.Run(target, tc.runArgs)
			assert.Equal(t, 2, countRuns(), "editing the selected file must run the step again")
		})
	}
}

// TestCustomCommandIntegration_TemplatedInputsRenderErrorExits verifies that a template that fails
// to render in inputs.sources fails the command before the step runs, rather than being globbed
// as literal text.
func TestCustomCommandIntegration_TemplatedInputsRenderErrorExits(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}

	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	marker := filepath.Join(tmpDir, "marker.txt")

	exited := registerAndRunCustomCommand(t, &atmosConfig, &schema.Command{
		Name:             "ti-render-error",
		WorkingDirectory: tmpDir,
		Steps: schema.Tasks{{
			Type:    "shell",
			Inputs:  &schema.Inputs{Sources: []string{"builds/{{ .Arguments.target | noSuchTemplateFunction }}/**"}},
			Command: customCommandWriteHelperCommand(t, marker, "ran"),
		}},
	})

	assert.True(t, exited, "a templated inputs.sources pattern that fails to render must fail the command")
	assert.NoFileExists(t, marker, "the step must never run once its sources fail to render")
}

// TestCustomCommandIntegration_TemplatedInputsCommandEnvErrorExits verifies that a command-level
// env value that fails to render fails the command before the step runs, instead of rendering
// inputs.sources with the process value of that key.
func TestCustomCommandIntegration_TemplatedInputsCommandEnvErrorExits(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}

	t.Setenv("BUILD_DIR", "old")
	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	writeFixtureFile(t, tmpDir, []string{"old", "main.go"}, "v1")
	marker := filepath.Join(tmpDir, "marker.txt")

	exited := registerAndRunCustomCommand(t, &atmosConfig, &schema.Command{
		Name:             "ti-command-env-error",
		WorkingDirectory: tmpDir,
		Env:              []schema.CommandEnv{{Key: "BUILD_DIR", Value: "{{ .Arguments.target | noSuchTemplateFunction }}"}},
		Steps: schema.Tasks{{
			Type:    "shell",
			Inputs:  &schema.Inputs{Sources: []string{"{{ .env.BUILD_DIR }}/**"}},
			Command: customCommandWriteHelperCommand(t, marker, "ran"),
		}},
	})

	assert.True(t, exited, "a command env value that fails to render must fail the command")
	assert.NoFileExists(t, marker, "the step must never run once its environment fails to render")
}

// TestCustomCommandIntegration_ZeroMatchSourcesRunEveryTime verifies the zero-match backstop end to
// end: sources that match no files can never change their checksum, so the step runs on every
// invocation instead of being skipped after the first.
func TestCustomCommandIntegration_ZeroMatchSourcesRunEveryTime(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}

	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	runLog := filepath.Join(tmpDir, "run.txt")

	atmosConfig.Commands = []schema.Command{{
		Name:             "ti-zero-match",
		WorkingDirectory: tmpDir,
		Steps: schema.Tasks{{
			Type:    "shell",
			Command: customCommandAppendHelperCommand(t, runLog, "ran"),
			Inputs:  &schema.Inputs{Sources: []string{"does-not-exist/**"}},
		}},
	}}
	require.NoError(t, processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd))
	target := findTemplatedInputsCommand(t, "ti-zero-match")

	target.Run(target, nil)
	target.Run(target, nil)
	content, err := os.ReadFile(runLog)
	require.NoError(t, err)
	assert.Len(t, splitNonEmptyLines(string(content)), 2, "a step whose sources match nothing must run every time")
}

// TestCustomCommandIntegration_FalseWhenSkipsBeforeFreshnessRender verifies that a step whose
// `when:` is false regardless of freshness facts is skipped before its freshness patterns render,
// so a template error on a step that never runs does not fail the command or stop later steps.
func TestCustomCommandIntegration_FalseWhenSkipsBeforeFreshnessRender(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}

	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	skipped := filepath.Join(tmpDir, "skipped.txt")
	later := filepath.Join(tmpDir, "later.txt")

	exited := registerAndRunCustomCommand(t, &atmosConfig, &schema.Command{
		Name:             "ti-false-when",
		WorkingDirectory: tmpDir,
		Steps: schema.Tasks{
			{
				Type:    "shell",
				When:    schema.MustCondition("never"),
				Inputs:  &schema.Inputs{Sources: []string{"builds/{{ .Arguments.target | noSuchTemplateFunction }}/**"}},
				Command: customCommandWriteHelperCommand(t, skipped, "ran"),
			},
			{
				Type:    "shell",
				Command: customCommandWriteHelperCommand(t, later, "ran"),
			},
		},
	})

	assert.False(t, exited, "a step skipped by `when:` must not render its freshness patterns")
	assert.NoFileExists(t, skipped)
	assert.FileExists(t, later, "a later step must still run")
}

// newFreshnessStepVars returns step variables that render with the same renderer a custom command
// uses, before component configuration is loaded.
func newFreshnessStepVars(t *testing.T) *stepPkg.Variables {
	t.Helper()
	atmosConfig := &schema.AtmosConfiguration{}
	vars := stepPkg.NewStepExecutor().Variables()
	vars.SetTemplateRenderer(func(name, input string, data any) (string, error) {
		return e.ProcessStepTmpl(atmosConfig, name, input, data, delimiters.Default())
	})
	vars.SetTemplateData(map[string]any{"Arguments": map[string]any{}, "Flags": map[string]any{}})
	return vars
}

// componentEnvCommand declares a command-level env value that needs component configuration.
func componentEnvCommand() *schema.Command {
	return &schema.Command{
		Name: "deploy",
		Env: []schema.CommandEnv{
			{Key: "REGION", Value: "{{ .ComponentConfig.vars.region }}"},
			{Key: "BUILD_DIR", Value: "out"},
		},
	}
}

// freshnessParams returns the freshness parameters of a step named build of componentEnvCommand
// with the given step env and inputs.sources.
func freshnessParams(stepEnv map[string]string, sources ...string) *customCommandFreshnessEnvParams {
	return &customCommandFreshnessEnvParams{
		commandConfig: componentEnvCommand(),
		step:          &schema.Task{Name: "build"},
		stepName:      "build",
		stepEnv:       stepEnv,
		atmosConfig:   &schema.AtmosConfiguration{},
		declared:      freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: sources}},
	}
}

func TestCustomCommandFreshnessEnv_LiteralSourcesSkipEnvBuilding(t *testing.T) {
	vars := newFreshnessStepVars(t)
	// Sanity check: the value cannot render before component configuration exists.
	_, renderErr := vars.Resolve("{{ .ComponentConfig.vars.region }}")
	require.Error(t, renderErr, "the fixture value must fail to render without component data")

	params := freshnessParams(nil, "src/**")
	env := customCommandFreshnessEnv(vars, params)
	assert.Empty(t, env.Env, "literal sources build no environment")
	assert.Empty(t, env.Unresolved)

	rendered, err := renderCustomCommandFreshness(vars, params)
	require.NoError(t, err)
	assert.Equal(t, []string{"src/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_UnreadComponentValueDoesNotFail(t *testing.T) {
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), freshnessParams(nil, "{{ .env.BUILD_DIR }}/**"))
	require.NoError(t, err, "a component-dependent value the sources never read must not fail freshness")
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_ReadComponentValueFailsNamingKey(t *testing.T) {
	_, err := renderCustomCommandFreshness(newFreshnessStepVars(t), freshnessParams(nil, "{{ .env.REGION }}/**"))
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_LiteralStepOverrideShadowsComponentValue(t *testing.T) {
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t),
		freshnessParams(map[string]string{"REGION": "us-east-1"}, "{{ .env.REGION }}/**"))
	require.NoError(t, err, "a step value that replaces the component-dependent command value resolves it")
	assert.Equal(t, []string{"us-east-1/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_StepValueReadingComponentValueFails(t *testing.T) {
	_, err := renderCustomCommandFreshness(newFreshnessStepVars(t),
		freshnessParams(map[string]string{"REGION": "{{ .env.REGION }}/suffix"}, "{{ .env.REGION }}/**"))
	require.Error(t, err, "a step value that reads the component-dependent command value needs it")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_RootIndexSelectsCommandValue(t *testing.T) {
	t.Setenv("BUILD_DIR", "process")
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), freshnessParams(nil, `{{ index . "env" "BUILD_DIR" }}/**`))
	require.NoError(t, err)
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources, "the command env value wins over the process value")
}

func TestCustomCommandFreshnessEnv_ComputedKeySelectingComponentValueFails(t *testing.T) {
	vars := newFreshnessStepVars(t)
	vars.SetTemplateData(map[string]any{"Arguments": map[string]any{}, "Flags": map[string]any{"key": "REGION"}})
	_, err := renderCustomCommandFreshness(vars, freshnessParams(nil, "{{ index .env .Flags.key }}/**"))
	require.Error(t, err, "a computed key that selects the component-dependent value must fail, not drop it")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_GlobalEnvPrecedence(t *testing.T) {
	t.Setenv("GLOBAL_ONLY", "process")
	t.Setenv("BUILD_DIR", "process")
	params := freshnessParams(nil, "{{ .env.GLOBAL_ONLY }}/{{ .env.BUILD_DIR }}")
	params.atmosConfig = &schema.AtmosConfiguration{Env: map[string]string{"GLOBAL_ONLY": "global", "BUILD_DIR": "global"}}
	env := customCommandFreshnessEnv(newFreshnessStepVars(t), params)
	assert.Equal(t, "global", env.Env["GLOBAL_ONLY"], "process < global env")
	assert.Equal(t, "out", env.Env["BUILD_DIR"], "global env < command env")
}

func TestCustomCommandBaseEnv_OneEntryPerKeyGlobalWins(t *testing.T) {
	t.Setenv("BUILD_DIR", "old")
	env := customCommandBaseEnv(&schema.AtmosConfiguration{Env: map[string]string{"BUILD_DIR": "global"}})

	var entries []string
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); key == "BUILD_DIR" {
			entries = append(entries, entry)
		}
	}
	assert.Equal(t, []string{"BUILD_DIR=global"}, entries, "the process duplicate is dropped and the global value kept")

	// Execution applies the step value with envpkg.UpdateEnvVar, which replaces only the first
	// entry; with one entry the shell and freshness both see the step value.
	executed := envpkg.UpdateEnvVar(env, "BUILD_DIR", "new")
	assert.Equal(t, "new", envSliceToTemplateMap(executed)["BUILD_DIR"])
	assert.NotContains(t, executed, "BUILD_DIR=global")
}

func TestUniqueEnvEntries(t *testing.T) {
	got := uniqueEnvEntries([]string{"A=1", "B=2", "A=3", "C=", "B=4"})
	assert.Equal(t, []string{"A=3", "B=4", "C="}, got, "the last value wins at the key's first position")
	assert.Empty(t, uniqueEnvEntries(nil))
}

func TestCustomCommandFreshnessEnv_SequentialCommandEnv(t *testing.T) {
	t.Setenv("B", "old")
	params := freshnessParams(nil, "{{ .env.A }}/**")
	params.commandConfig = &schema.Command{Name: "deploy", Env: []schema.CommandEnv{
		{Key: "A", Value: "{{ .env.B }}"},
		{Key: "B", Value: "new"},
	}}
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"old/**"}, rendered.Inputs.Sources, "A reads B before the command env sets it")
}

func TestCustomCommandFreshnessEnv_StepEnvOverridesCommandEnv(t *testing.T) {
	t.Setenv("BUILD_DIR", "old")
	params := freshnessParams(map[string]string{"BUILD_DIR": "{{ .env.BUILD_DIR }}/new", "RAW": "{{ .env.X }}"},
		"{{ .env.BUILD_DIR }}/{{ .env.RAW }}")
	params.step = &schema.Task{Name: "build", LiteralFields: []string{"env.RAW"}}
	env := customCommandFreshnessEnv(newFreshnessStepVars(t), params)
	assert.Equal(t, "out/new", env.Env["BUILD_DIR"], "process < command env < step env")
	assert.Equal(t, "{{ .env.X }}", env.Env["RAW"], "a !literal step env value is kept as written")
}

func TestCustomCommandFreshnessEnv_ConditionOnComponentValueFails(t *testing.T) {
	_, err := renderCustomCommandFreshness(newFreshnessStepVars(t),
		freshnessParams(nil, `{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}/**`))
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "a branch on the component-dependent value must fail, not pick west")
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_ComponentEnvSectionIsUnresolved(t *testing.T) {
	t.Setenv("PROCESS_DIR", "old")
	params := freshnessParams(nil, "{{ .env.PROCESS_DIR }}/**")
	params.componentEnv = true
	_, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "the component env may replace the process value")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvDeferred)
	assert.Contains(t, err.Error(), `"PROCESS_DIR"`)

	params = freshnessParams(nil, "{{ .env.BUILD_DIR }}/**")
	params.componentEnv = true
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err, "the command env replaces any component env value")
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_IdentityEnvIsUnresolved(t *testing.T) {
	params := freshnessParams(nil, "{{ .env.BUILD_DIR }}/**")
	params.identityEnv = true
	_, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "identity credentials are added after the command env")

	params = freshnessParams(map[string]string{"BUILD_DIR": "step"}, "{{ .env.BUILD_DIR }}/**")
	params.identityEnv = true
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err, "the step env replaces any identity value")
	assert.Equal(t, []string{"step/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_StepEnvSeesBinaryOnCommandPath(t *testing.T) {
	params := freshnessParams(map[string]string{"BUILD_DIR": `{{ if eq .env.PATH "/tools" }}old{{ else }}new{{ end }}`},
		"{{ .env.BUILD_DIR }}/**")
	params.commandConfig = &schema.Command{Name: "deploy", Env: []schema.CommandEnv{{Key: "PATH", Value: "/tools"}}}
	rendered, err := renderCustomCommandFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"new/**"}, rendered.Inputs.Sources, "execution puts the atmos binary directory back on PATH before step env renders")
}

// TestCustomCommandIntegration_CommandRendersWithStepEnv verifies that a step's command renders
// {{ .env.* }} with the step's own env, as its process and freshness patterns do: process
// TARGET=<old path>, step TARGET=<new path>, so the command writes the new file.
func TestCustomCommandIntegration_CommandRendersWithStepEnv(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}

	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	oldPath := filepath.Join(tmpDir, "old.txt")
	newPath := filepath.Join(tmpDir, "new.txt")
	encode := func(path string) string { return base64.RawURLEncoding.EncodeToString([]byte(path)) }
	t.Setenv("ATMOS_TEST_TARGET", encode(oldPath))

	exe, err := os.Executable()
	require.NoError(t, err)
	command := fmt.Sprintf("%s -test.run=TestCustomCommandIntegrationAppendHelper -- {{ .env.ATMOS_TEST_TARGET }} %s",
		quoteExecutablePath(exe), encode("ran"))
	atmosConfig.Commands = []schema.Command{{
		Name:             "ti-step-env-command",
		WorkingDirectory: tmpDir,
		Steps: schema.Tasks{{
			Type:    "shell",
			Command: command,
			Env:     map[string]string{"ATMOS_TEST_TARGET": encode(newPath)},
		}},
	}}
	require.NoError(t, processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd))
	target := findTemplatedInputsCommand(t, "ti-step-env-command")

	target.Run(target, nil)
	content, err := os.ReadFile(newPath)
	require.NoError(t, err, "the command must render with the step env value")
	assert.Equal(t, "ran\n", string(content))
	assert.NoFileExists(t, oldPath, "the process value must not reach the command when the step overrides it")
}

// TestCustomCommandStepRenderVars_StepEnvDoesNotLeak verifies that the step env is applied to a
// copy: the copy sees it, and the shared variables later steps render with do not.
func TestCustomCommandStepRenderVars_StepEnvDoesNotLeak(t *testing.T) {
	shared := newFreshnessStepVars(t)
	shared.SetEnv("BUILD_DIR", "old")

	render := customCommandStepRenderVars(shared, map[string]string{"BUILD_DIR": "new", "STEP_ONLY": "x"})
	got, err := render.Resolve("{{ .env.BUILD_DIR }}:{{ .env.STEP_ONLY }}")
	require.NoError(t, err)
	assert.Equal(t, "new:x", got)

	after, err := shared.Resolve("{{ .env.BUILD_DIR }}:{{ index .env \"STEP_ONLY\" }}")
	require.NoError(t, err)
	assert.Equal(t, "old:", after, "the step env must not reach the shared variables")
	assert.Same(t, shared, customCommandStepRenderVars(shared, nil), "a step without env renders with the shared variables")
}

// TestCustomCommandFreshnessPathFollowsExecutionOrder verifies that the freshness template
// environment adjusts the same PATH entry as execution when the inherited environment uses one
// case (Windows `Path`) and the command env sets another (`PATH`). Execution adjusts the first
// PATH entry of its ordered environment, whatever its case, and the templates then read the PATH
// entries the process receives.
func TestCustomCommandFreshnessPathFollowsExecutionOrder(t *testing.T) {
	execPath, err := os.Executable()
	require.NoError(t, err)
	binDir := filepath.Dir(execPath)
	sep := string(os.PathListSeparator)
	inherited := "inherited" + sep + binDir
	commandEnv := []schema.CommandEnv{{Key: "PATH", Value: "override"}}

	t.Run("first PATH key comes from the ordered base, then the command env", func(t *testing.T) {
		assert.Equal(t, "Path", firstPathKey([]string{"HOME=/h", "Path=" + inherited}, commandEnv))
		assert.Equal(t, "PATH", firstPathKey([]string{"HOME=/h"}, commandEnv))
		assert.Empty(t, firstPathKey([]string{"HOME=/h"}, nil))
	})

	for i := 0; i < 20; i++ {
		// Map iteration order varies between runs; the result must not.
		templateEnv := map[string]string{"Path": inherited, "PATH": "override"}
		ensureBinaryInTemplatePath(templateEnv, "Path")
		require.Equal(t, inherited, templateEnv["Path"], "the inherited entry already holds the binary directory")
		require.Equal(t, "override", templateEnv["PATH"], "execution leaves the command's PATH unchanged")
	}

	// Execution: the ordered process environment, adjusted the same way, then copied into the templates.
	processEnv := envpkg.UpdateEnvVar([]string{"Path=" + inherited}, "PATH", "override")
	processEnv = envpkg.EnsureBinaryInPath(processEnv, execPath)
	vars := newFreshnessStepVars(t)
	vars.SetEnv("Path", inherited)
	vars.SetEnv("PATH", "override")
	syncTemplatePath(vars, processEnv)
	assert.Equal(t, inherited, vars.Env["Path"])
	assert.Equal(t, "override", vars.Env["PATH"], "the templates read the PATH the process receives")

	t.Run("adds PATH when execution has none", func(t *testing.T) {
		templateEnv := map[string]string{"HOME": "/h"}
		ensureBinaryInTemplatePath(templateEnv, "")
		assert.Equal(t, binDir, templateEnv["PATH"])
	})

	t.Run("prepends the binary directory to the entry execution adjusts", func(t *testing.T) {
		templateEnv := map[string]string{"PATH": "override"}
		ensureBinaryInTemplatePath(templateEnv, "PATH")
		assert.Equal(t, binDir+sep+"override", templateEnv["PATH"])
	})
}
