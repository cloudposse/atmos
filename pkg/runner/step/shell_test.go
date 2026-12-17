package step

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/data"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

var shellInitOnce sync.Once

func TestWorkflowShellCredentialLaunch(t *testing.T) {
	initShellTestIO(t)
	binary, err := os.Executable()
	require.NoError(t, err)
	denied := errors.New("synthetic profile denied")
	for _, profile := range []string{"denied", "allowed"} {
		t.Run(profile, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "child-profile")
			vars := NewVariables()
			vars.SetEnv("AWS_PROFILE", "prepared")
			vars.SetEnv("ATMOS_CREDENTIAL_TEST_BINARY", binary)
			vars.SetEnv("ATMOS_CREDENTIAL_TEST_MARKER", marker)
			ctx := guard.WithCredentialLaunchCheck(t.Context(), func(_ context.Context, env []string) error {
				require.Equal(t, profile, envpkg.SliceToMap(env)["AWS_PROFILE"])
				if profile == "denied" {
					return denied
				}
				return nil
			})
			_, err := (&ShellHandler{}).Execute(ctx, &schema.WorkflowStep{
				Name: "profile", Type: schema.TaskTypeShell, Output: "none",
				Command: `"$ATMOS_CREDENTIAL_TEST_BINARY" -test.run=^TestWorkflowShellCredentialLaunchChild$`,
				Env:     map[string]string{"AWS_PROFILE": profile},
			}, vars)
			if profile == "denied" {
				require.ErrorIs(t, err, denied)
				require.NoFileExists(t, marker)
				return
			}
			require.NoError(t, err)
			content, err := os.ReadFile(marker)
			require.NoError(t, err)
			require.Equal(t, profile, string(content))
		})
	}
}

func TestWorkflowShellCredentialLaunchChild(t *testing.T) {
	if marker := os.Getenv("ATMOS_CREDENTIAL_TEST_MARKER"); marker != "" {
		require.NoError(t, os.WriteFile(marker, []byte(os.Getenv("AWS_PROFILE")), 0o600))
	}
}

// initShellTestIO initializes the I/O context and data writer for shell tests.
func initShellTestIO(t *testing.T) {
	t.Helper()
	shellInitOnce.Do(func() {
		ioCtx, err := iolib.NewContext()
		require.NoError(t, err)
		data.InitWriter(ioCtx)
		ui.InitFormatter(ioCtx)
	})
}

// Shell handler registration is tested in command_handlers_test.go.
// Shell handler basic validation is tested in command_handlers_test.go.
// This file focuses on Execute() tests with real shell commands.

func TestShellHandlerExecution(t *testing.T) {
	initShellTestIO(t)
	handler, ok := Get("shell")
	require.True(t, ok)

	t.Run("simple echo command", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_echo",
			Type:    "shell",
			Command: "echo hello",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "hello")
		assert.Equal(t, 0, result.Metadata["exit_code"])
	})

	t.Run("command with exit code", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_exit",
			Type:    "shell",
			Command: "exit 42",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		assert.Error(t, err)
		assert.Equal(t, 42, result.Metadata["exit_code"])
	})

	t.Run("command with environment variables", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_env",
			Type:    "shell",
			Command: "echo $TEST_VAR",
			Output:  "none",
			Env: map[string]string{
				"TEST_VAR": "custom_value",
			},
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "custom_value")
	})

	t.Run("inherits variable environment", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_inherited_env",
			Type:    "shell",
			Command: "echo $INHERITED_VAR",
			Output:  "none",
		}
		vars := NewVariables()
		vars.SetEnv("INHERITED_VAR", "from_variables")

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "from_variables")
	})

	t.Run("step environment overrides variable environment", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_env_override",
			Type:    "shell",
			Command: "echo $OVERRIDE_VAR",
			Output:  "none",
			Env: map[string]string{
				"OVERRIDE_VAR": "from_step",
			},
		}
		vars := NewVariables()
		vars.SetEnv("OVERRIDE_VAR", "from_variables")

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "from_step")
	})

	t.Run("preserves baseline OS environment", func(t *testing.T) {
		t.Setenv("BASELINE_OS_ENV", "from_os")
		step := &schema.WorkflowStep{
			Name:    "test_baseline_env",
			Type:    "shell",
			Command: "echo $BASELINE_OS_ENV",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "from_os")
	})

	t.Run("command with template in command", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_template",
			Type:    "shell",
			Command: "echo {{ .steps.input.value }}",
			Output:  "none",
		}
		vars := NewVariables()
		vars.Set("input", NewStepResult("template_value"))

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "template_value")
	})

	t.Run("command with working directory", func(t *testing.T) {
		// Prove the working directory is honored without depending on the shell's
		// path format (mvdan/sh prints native paths, e.g. D:\tmp on Windows): drop
		// a uniquely named marker file and glob it from the working directory.
		dir := t.TempDir()
		marker := "atmos_workdir_probe_marker"
		require.NoError(t, os.WriteFile(filepath.Join(dir, marker), []byte("x"), 0o600))
		step := &schema.WorkflowStep{
			Name:             "test_workdir",
			Type:             "shell",
			Command:          "echo *",
			Output:           "none",
			WorkingDirectory: dir,
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Contains(t, result.Value, marker)
	})

	t.Run("context cancellation", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_cancel",
			Type:    "shell",
			Command: "sleep 10",
			Output:  "none",
		}
		vars := NewVariables()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, err := handler.Execute(ctx, step, vars)
		assert.Error(t, err)
	})

	t.Run("stderr capture", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_stderr",
			Type:    "shell",
			Command: "echo error >&2 && exit 1",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		assert.Error(t, err)
		assert.Contains(t, result.Metadata["stderr"], "error")
		assert.Equal(t, 1, result.Metadata["exit_code"])
	})

	t.Run("invalid command template", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_bad_command",
			Type:    "shell",
			Command: "echo {{ .invalid.template",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.Error(t, err)
		assert.Nil(t, result)
	})

	t.Run("invalid working_directory template", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:             "test_bad_workdir",
			Type:             "shell",
			Command:          "echo hello",
			WorkingDirectory: "{{ .invalid.template",
			Output:           "none",
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Contains(t, err.Error(), "failed to resolve working_directory")
	})

	t.Run("defaults output mode to log when unset", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_default_mode",
			Type:    "shell",
			Command: "echo default_mode_output",
			// Output intentionally left unset to exercise the
			// `if mode == "" { mode = OutputModeLog }` fallback.
		}
		vars := NewVariables()

		result, err := handler.Execute(context.Background(), step, vars)
		require.NoError(t, err)
		assert.Equal(t, 0, result.Metadata[exitCodeMetadata])
	})
}

func TestShellHandlerExecuteWithWorkflow(t *testing.T) {
	initShellTestIO(t)
	handler, ok := Get("shell")
	require.True(t, ok)
	shellHandler := handler.(*ShellHandler)

	t.Run("with workflow output mode", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_workflow",
			Type:    "shell",
			Command: "echo workflow_test",
		}
		workflow := &schema.WorkflowDefinition{
			Output: "none",
		}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "workflow_test")
	})

	t.Run("step output overrides workflow", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_override",
			Type:    "shell",
			Command: "echo override_test",
			Output:  "none",
		}
		workflow := &schema.WorkflowDefinition{
			Output: "log",
		}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "override_test")
	})

	t.Run("with template in env", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_template_env",
			Type:    "shell",
			Command: "echo $MY_VAR",
			Output:  "none",
			Env: map[string]string{
				"MY_VAR": "{{ .steps.value.value }}",
			},
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()
		vars.Set("value", NewStepResult("resolved_value"))

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "resolved_value")
	})

	// Covers the working-directory handling in ExecuteWithWorkflow (shell.go),
	// which only the plain Execute() path exercised previously. Uses a marker
	// file + glob so it is independent of the shell's native path format.
	t.Run("with resolved working directory", func(t *testing.T) {
		dir := t.TempDir()
		marker := "atmos_workflow_workdir_probe_marker"
		require.NoError(t, os.WriteFile(filepath.Join(dir, marker), []byte("x"), 0o600))
		step := &schema.WorkflowStep{
			Name:             "test_workflow_workdir",
			Type:             "shell",
			Command:          "echo *",
			Output:           "none",
			WorkingDirectory: dir,
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, marker)
	})
}

func TestShellHandlerExecutePropagatesEnvTemplateError(t *testing.T) {
	initShellTestIO(t)
	handler, ok := Get("shell")
	require.True(t, ok)

	step := &schema.WorkflowStep{
		Name:    "test_bad_env",
		Type:    "shell",
		Command: "echo hello",
		Output:  "none",
		Env: map[string]string{
			"BAD": "{{ .invalid.template",
		},
	}

	result, err := handler.Execute(context.Background(), step, NewVariables())
	require.Error(t, err)
	assert.Nil(t, result)
}

func TestShellHandlerResolveEnvDefaultsToOSEnvironWhenVariablesEnvEmpty(t *testing.T) {
	t.Setenv("SHELL_RESOLVEENV_MARKER", "present")

	handler := &ShellHandler{}
	// A zero-value Variables has a nil Env map, so EnvSlice() returns an
	// empty slice and resolveEnv must fall back to os.Environ().
	vars := &Variables{}

	env, err := handler.resolveEnv(&schema.WorkflowStep{Name: "no-env"}, vars)
	require.NoError(t, err)
	require.NotEmpty(t, env)

	found := false
	for _, entry := range env {
		if entry == "SHELL_RESOLVEENV_MARKER=present" {
			found = true
			break
		}
	}
	assert.True(t, found, "expected os.Environ() fallback to include SHELL_RESOLVEENV_MARKER=present")
}

func TestGetExitCode(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected int
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: 1, // Default for non-exit errors.
		},
		{
			name: "exec.ExitError with code 2",
			err: &exec.ExitError{
				ProcessState: nil, // Will use default.
			},
			expected: -1, // ProcessState is nil.
		},
		{
			name:     "generic error",
			err:      assert.AnError,
			expected: 1, // Default for non-exit errors.
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				// Test that nil is handled - though in practice getExitCode is only called on error.
				return
			}
			result := getExitCode(tt.err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestShellHandlerWithOutputModes(t *testing.T) {
	initShellTestIO(t)
	handler, ok := Get("shell")
	require.True(t, ok)

	outputModes := []string{"none", "raw", "log"}

	for _, mode := range outputModes {
		t.Run("output_mode_"+mode, func(t *testing.T) {
			step := &schema.WorkflowStep{
				Name:    "test_mode",
				Type:    "shell",
				Command: "echo test_output",
				Output:  mode,
			}
			vars := NewVariables()

			result, err := handler.Execute(context.Background(), step, vars)
			require.NoError(t, err)
			// In none and raw modes, the output is captured.
			if mode == "none" || mode == "raw" {
				assert.Contains(t, result.Value, "test_output")
			}
			// All modes should have exit code metadata.
			assert.Equal(t, 0, result.Metadata["exit_code"])
		})
	}
}

func TestShellHandlerExecuteWithWorkflowErrorCases(t *testing.T) {
	initShellTestIO(t)
	handler, ok := Get("shell")
	require.True(t, ok)
	shellHandler := handler.(*ShellHandler)

	t.Run("invalid command template", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_invalid_cmd",
			Type:    "shell",
			Command: "echo {{ .invalid.template",
			Output:  "none",
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		_, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		assert.Error(t, err)
	})

	t.Run("invalid workdir template", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:             "test_invalid_workdir",
			Type:             "shell",
			Command:          "echo hello",
			WorkingDirectory: "{{ .invalid.template",
			Output:           "none",
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		_, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		assert.Error(t, err)
	})

	t.Run("invalid env template", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_invalid_env",
			Type:    "shell",
			Command: "echo hello",
			Output:  "none",
			Env: map[string]string{
				"BAD": "{{ .invalid.template",
			},
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		_, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		assert.Error(t, err)
	})

	t.Run("with show config from workflow", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_show",
			Type:    "shell",
			Command: "echo show_test",
			Output:  "none",
		}
		showCommand := true
		workflow := &schema.WorkflowDefinition{
			Show: &schema.ShowConfig{
				Command: &showCommand,
			},
		}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "show_test")
	})

	t.Run("with show config from step", func(t *testing.T) {
		showCommand := true
		step := &schema.WorkflowStep{
			Name:    "test_step_show",
			Type:    "shell",
			Command: "echo step_show_test",
			Output:  "none",
			Show: &schema.ShowConfig{
				Command: &showCommand,
			},
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "step_show_test")
	})

	t.Run("with nil workflow", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_nil_workflow",
			Type:    "shell",
			Command: "echo nil_workflow",
			Output:  "none",
		}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, nil)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "nil_workflow")
	})

	t.Run("failing command returns error result", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_failing_command",
			Type:    "shell",
			Command: "echo failure_output >&2 && exit 3",
			Output:  "none",
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.Error(t, err)
		require.NotNil(t, result)
		assert.Contains(t, result.Metadata["stderr"], "failure_output")
		assert.Equal(t, 3, result.Metadata[exitCodeMetadata])
	})

	t.Run("command with stderr and success", func(t *testing.T) {
		step := &schema.WorkflowStep{
			Name:    "test_stderr_success",
			Type:    "shell",
			Command: "echo 'stdout' && echo 'stderr' >&2",
			Output:  "none",
		}
		workflow := &schema.WorkflowDefinition{}
		vars := NewVariables()

		result, err := shellHandler.ExecuteWithWorkflow(context.Background(), step, vars, workflow)
		require.NoError(t, err)
		assert.Contains(t, result.Value, "stdout")
		assert.Contains(t, result.Metadata["stderr"], "stderr")
	})
}

func TestShellHandlerTtyStep(t *testing.T) {
	initShellTestIO(t)
	handler := &ShellHandler{BaseHandler: NewBaseHandler("shell", CategoryCommand, false)}

	step := &schema.WorkflowStep{
		Name:    "tty-step",
		Type:    "shell",
		Command: "exit 7",
		Tty:     true,
		Output:  "viewport", // Must be ignored for tty steps.
	}

	result, err := handler.Execute(context.Background(), step, NewVariables())
	require.Error(t, err)
	require.NotNil(t, result)
	// TTY steps produce no capturable output; only the exit code is recorded.
	assert.Empty(t, result.Value)
	assert.Equal(t, 7, result.Metadata[exitCodeMetadata])
}

func TestShellHandlerTtyStepSuccess(t *testing.T) {
	initShellTestIO(t)
	handler := &ShellHandler{BaseHandler: NewBaseHandler("shell", CategoryCommand, false)}

	step := &schema.WorkflowStep{
		Name:    "tty-step",
		Type:    "shell",
		Command: "exit 0",
		Tty:     true,
	}

	result, err := handler.Execute(context.Background(), step, NewVariables())
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Empty(t, result.Value)
	assert.Equal(t, 0, result.Metadata[exitCodeMetadata])
}

func TestShellHandlerInteractiveStepUsesShellSession(t *testing.T) {
	initShellTestIO(t)
	handler := &ShellHandler{BaseHandler: NewBaseHandler("shell", CategoryCommand, false)}

	step := &schema.WorkflowStep{
		Name:        "interactive-step",
		Type:        "shell",
		Command:     "exit 0",
		Interactive: true,
		Output:      "none",
	}

	result, err := handler.Execute(context.Background(), step, NewVariables())
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Empty(t, result.Value)
	assert.Equal(t, 0, result.Metadata[exitCodeMetadata])
}

func TestShellHandlerInteractiveStepWithWorkflowUsesShellSession(t *testing.T) {
	initShellTestIO(t)
	handler := &ShellHandler{BaseHandler: NewBaseHandler("shell", CategoryCommand, false)}

	step := &schema.WorkflowStep{
		Name:        "interactive-step",
		Type:        "shell",
		Command:     "exit 0",
		Interactive: true,
	}
	workflow := &schema.WorkflowDefinition{Output: "none"}

	result, err := handler.ExecuteWithWorkflow(context.Background(), step, NewVariables(), workflow)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Empty(t, result.Value)
	assert.Equal(t, 0, result.Metadata[exitCodeMetadata])
}
