package cmd

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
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

// TestCustomCommandIntegration_ArtifactLockTimeoutHonorsContinue verifies that an artifact lock
// wait that reaches the step's `timeout:` fails the step through the normal failure path: the
// step's command does not run, and `continue: always` lets the following step run.
func TestCustomCommandIntegration_ArtifactLockTimeoutHonorsContinue(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode")
	}
	t.Setenv(freshness.ArtifactLocksEnv, "")

	_ = NewTestKit(t)
	atmosConfig := loadAuthMockAtmosConfig(t)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	lockedLog := filepath.Join(tmpDir, "locked.txt")
	afterLog := filepath.Join(tmpDir, "after.txt")

	// Another run holds the lock for the artifact the step declares.
	holder, err := freshness.LockArtifacts(t.Context(),
		freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"bin/app"}}},
		freshness.StepIdentity{BaseDir: tmpDir, StateDir: freshness.StateDir(tmpDir), StepName: "holder"})
	require.NoError(t, err)
	defer holder.Release()

	atmosConfig.Commands = []schema.Command{{
		Name:             "ti-lock-timeout",
		WorkingDirectory: tmpDir,
		Steps: schema.Tasks{
			{
				Type:      "shell",
				Command:   customCommandAppendHelperCommand(t, lockedLog, "ran"),
				Timeout:   "50ms",
				Artifacts: &schema.Artifacts{Paths: []string{"bin/app"}},
				Continue:  schema.MustCondition(schema.ConditionPredicateAlways),
			},
			{
				Type:    "shell",
				Command: customCommandAppendHelperCommand(t, afterLog, "ran"),
			},
		},
	}}
	require.NoError(t, processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd))
	target := findTemplatedInputsCommand(t, "ti-lock-timeout")

	target.Run(target, nil)
	assert.NoFileExists(t, lockedLog, "the step whose lock wait timed out does not run")
	content, err := os.ReadFile(afterLog)
	require.NoError(t, err, "the step after the forgiven failure runs")
	assert.Len(t, splitNonEmptyLines(string(content)), 1)
}
