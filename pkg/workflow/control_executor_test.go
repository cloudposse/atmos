package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestControlCommandExecutorExecuteShell(t *testing.T) {
	var gotIdentity string
	var gotWorkflowEnv map[string]string
	var gotStepEnv map[string]string
	var gotProgram string
	var gotArgs []string
	var gotEnv []string

	executor := &ControlCommandExecutor{
		WorkflowDefinition:  &schema.WorkflowDefinition{Env: map[string]string{"WORKFLOW": "true"}},
		BaseEnv:             []string{"BASE=true"},
		CommandLineIdentity: "cli-id",
		PrepareEnv: func(_ context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
			assert.Equal(t, []string{"BASE=true"}, baseEnv)
			assert.Equal(t, "build", stepName)
			gotIdentity = identity
			gotWorkflowEnv = workflowEnv
			gotStepEnv = stepEnv
			return []string{"MERGED=true"}, nil
		},
		RunCommand: func(request *ControlCommandRequest) error {
			require.NotNil(t, request.Context)
			require.NotNil(t, request.Streams.Stdin)
			require.NotNil(t, request.Streams.Stdout)
			require.NotNil(t, request.Streams.Stderr)
			gotProgram = request.Program
			gotArgs = append([]string{}, request.Args...)
			gotEnv = append([]string{}, request.Env...)
			request.Stdout.WriteString("build ok")
			request.Stderr.WriteString("build warning")
			return nil
		},
	}

	result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{
		Name:    "build",
		Type:    schema.TaskTypeShell,
		Command: "make build",
		Env:     map[string]string{"STEP": "true"},
	}}, ControlChildOutput{Mode: ControlOutputNone})

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, "cli-id", gotIdentity)
	assert.Equal(t, map[string]string{"WORKFLOW": "true"}, gotWorkflowEnv)
	assert.Equal(t, map[string]string{"STEP": "true"}, gotStepEnv)
	wantProgram, wantArgs := controlShellInvocation("make build")
	assert.Equal(t, wantProgram, gotProgram)
	assert.Equal(t, wantArgs, gotArgs)
	assert.Equal(t, []string{"MERGED=true"}, gotEnv)
	assert.Equal(t, "build ok", result.Stdout)
	assert.Equal(t, "build warning", result.Stderr)
	assert.False(t, result.Canceled)
}

func TestControlCommandExecutorExecuteScript(t *testing.T) {
	var gotProgram string
	var gotArgs []string
	var gotStdin string

	executor := &ControlCommandExecutor{
		PrepareEnv: func(_ context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
			return []string{"SCRIPT_ENV=true"}, nil
		},
		RunCommand: func(request *ControlCommandRequest) error {
			gotProgram = request.Program
			gotArgs = append([]string{}, request.Args...)
			stdin, err := io.ReadAll(request.Streams.Stdin)
			require.NoError(t, err)
			gotStdin = string(stdin)
			request.Stdout.WriteString("script ok")
			return nil
		},
	}

	result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{
		Name:        "validate",
		Type:        schema.TaskTypeScript,
		Interpreter: "python3",
		Script:      "print('ok')",
	}}, ControlChildOutput{Mode: ControlOutputNone})

	require.NoError(t, err)
	assert.Equal(t, "python3", gotProgram)
	assert.Equal(t, []string{"-"}, gotArgs)
	assert.Equal(t, "print('ok')", gotStdin)
	assert.Equal(t, "script ok", result.Stdout)
}

func TestControlCommandExecutorPassesWorkingDirectory(t *testing.T) {
	basePath := t.TempDir()
	workflowDir := "workflow"
	stepDir := "step"

	tests := []struct {
		name        string
		step        schema.WorkflowStep
		wantProgram string
		wantDir     string
	}{
		{
			name: "shell inherits workflow working directory",
			step: schema.WorkflowStep{
				Name:    "shell",
				Type:    schema.TaskTypeShell,
				Command: "make test",
			},
			wantDir: filepath.Join(basePath, workflowDir),
		},
		{
			name: "script uses step working directory",
			step: schema.WorkflowStep{
				Name:             "script",
				Type:             schema.TaskTypeScript,
				Interpreter:      "python3",
				Script:           "print('ok')",
				WorkingDirectory: stepDir,
			},
			wantProgram: "python3",
			wantDir:     filepath.Join(basePath, stepDir),
		},
		{
			name: "atmos uses step working directory",
			step: schema.WorkflowStep{
				Name:             "atmos",
				Type:             schema.TaskTypeAtmos,
				Command:          "version",
				WorkingDirectory: stepDir,
			},
			wantProgram: "atmos",
			wantDir:     filepath.Join(basePath, stepDir),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotProgram string
			var gotDir string
			executor := &ControlCommandExecutor{
				WorkflowDefinition: &schema.WorkflowDefinition{WorkingDirectory: workflowDir},
				BasePath:           basePath,
				RunCommand: func(request *ControlCommandRequest) error {
					gotProgram = request.Program
					gotDir = request.Dir
					return nil
				},
			}

			_, err := executor.Execute(context.Background(), &ControlChild{Step: tt.step}, ControlChildOutput{Mode: ControlOutputNone})

			require.NoError(t, err)
			if tt.wantProgram != "" {
				assert.Equal(t, tt.wantProgram, gotProgram)
			}
			assert.Equal(t, tt.wantDir, gotDir)
		})
	}
}

func TestControlShellInvocationForOS(t *testing.T) {
	t.Run("non-windows", func(t *testing.T) {
		program, args := controlShellInvocationForOS("linux", "", "make build")
		assert.Equal(t, "sh", program)
		assert.Equal(t, []string{"-c", "make build"}, args)
	})

	t.Run("windows default", func(t *testing.T) {
		program, args := controlShellInvocationForOS("windows", "", "make build")
		assert.Equal(t, "cmd.exe", program)
		assert.Equal(t, []string{"/C", "make build"}, args)
	})

	t.Run("windows comspec", func(t *testing.T) {
		program, args := controlShellInvocationForOS("windows", `C:\Windows\System32\cmd.exe`, "make build")
		assert.Equal(t, `C:\Windows\System32\cmd.exe`, program)
		assert.Equal(t, []string{"/C", "make build"}, args)
	})

	t.Run("current os", func(t *testing.T) {
		program, args := controlShellInvocation("make build")
		if runtime.GOOS == "windows" {
			assert.NotEmpty(t, program)
			assert.Equal(t, []string{"/C", "make build"}, args)
			return
		}
		assert.Equal(t, "sh", program)
		assert.Equal(t, []string{"-c", "make build"}, args)
	})
}

func TestControlCommandExecutorExecuteAtmosAddsStackBeforeTerminator(t *testing.T) {
	var gotProgram string
	var gotArgs []string

	executor := &ControlCommandExecutor{
		WorkflowDefinition: &schema.WorkflowDefinition{Stack: "workflow-stack"},
		CommandLineTags:    []string{"networking"},
		CommandLineLabels:  "deployment:dev",
		PrepareEnv: func(_ context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
			return baseEnv, nil
		},
		RunCommand: func(request *ControlCommandRequest) error {
			gotProgram = request.Program
			gotArgs = append([]string{}, request.Args...)
			request.Stdout.WriteString("plan ok")
			return nil
		},
	}

	result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{
		Name:    "plan",
		Type:    schema.TaskTypeAtmos,
		Command: `terraform plan -- -target='module.example'`,
		Stack:   "step-stack",
	}}, ControlChildOutput{Mode: ControlOutputNone})

	require.NoError(t, err)
	assert.Equal(t, "atmos", gotProgram)
	assert.Equal(t, []string{
		"terraform", "plan", "-s", "step-stack",
		"--tags=networking", "--labels=deployment:dev",
		"--", "-target=module.example",
	}, gotArgs)
	assert.Equal(t, "plan ok", result.Stdout)
}

func TestControlCommandExecutorExecuteUsesCommandLineStackOverride(t *testing.T) {
	var gotArgs []string
	executor := &ControlCommandExecutor{
		WorkflowDefinition: &schema.WorkflowDefinition{Stack: "workflow-stack"},
		CommandLineStack:   "cli-stack",
		PrepareEnv: func(_ context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
			return baseEnv, nil
		},
		RunCommand: func(request *ControlCommandRequest) error {
			gotArgs = append([]string{}, request.Args...)
			return nil
		},
	}

	_, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{
		Name:    "plan",
		Type:    schema.TaskTypeAtmos,
		Command: "terraform plan",
		Stack:   "step-stack",
	}}, ControlChildOutput{Mode: ControlOutputNone})

	require.NoError(t, err)
	assert.Equal(t, []string{"terraform", "plan", "-s", "cli-stack"}, gotArgs)
}

func TestControlCommandExecutorErrors(t *testing.T) {
	t.Run("prepare env", func(t *testing.T) {
		executor := &ControlCommandExecutor{
			PrepareEnv: func(_ context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
				return nil, errors.New("env failed")
			},
		}
		result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell}}, ControlChildOutput{})
		require.Error(t, err)
		assert.Equal(t, "env failed", err.Error())
		assert.NotNil(t, result)
	})

	t.Run("missing runner", func(t *testing.T) {
		executor := &ControlCommandExecutor{}
		result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell}}, ControlChildOutput{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "control command runner is not configured")
		assert.NotNil(t, result)
	})

	t.Run("unsupported type", func(t *testing.T) {
		executor := &ControlCommandExecutor{}
		result, err := executor.Execute(context.Background(), &ControlChild{Step: schema.WorkflowStep{Name: "prompt", Type: "input"}}, ControlChildOutput{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported nested workflow step type")
		assert.NotNil(t, result)
	})
}

func TestControlCommandExecutorSleep(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		result, err := executeControlSleep(context.Background(), &schema.WorkflowStep{Timeout: "1ms"})
		require.NoError(t, err)
		assert.False(t, result.Canceled)
	})

	t.Run("invalid duration", func(t *testing.T) {
		result, err := executeControlSleep(context.Background(), &schema.WorkflowStep{Timeout: "not-a-duration"})
		require.Error(t, err)
		assert.NotNil(t, result)
	})

	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result, err := executeControlSleep(ctx, &schema.WorkflowStep{Timeout: time.Hour.String()})
		require.Error(t, err)
		assert.True(t, result.Canceled)
	})
}

func TestAppendAtmosStepFlags(t *testing.T) {
	assert.Equal(t, []string{"plan"}, AppendAtmosStepFlags([]string{"plan"}, AtmosStepFlags{}))
	assert.Equal(t, []string{"plan", "-s", "dev"}, AppendAtmosStepFlags([]string{"plan"}, AtmosStepFlags{Stack: "dev"}))
	assert.Equal(
		t,
		[]string{"terraform", "plan", "--tags=networking"},
		AppendAtmosStepFlags([]string{"terraform", "plan"}, AtmosStepFlags{Tags: []string{"networking"}}),
	)
	assert.Equal(
		t,
		[]string{"terraform", "apply", "--labels=deployment:dev", "--", "-auto-approve"},
		AppendAtmosStepFlags(
			[]string{"terraform", "apply", "--", "-auto-approve"},
			AtmosStepFlags{Labels: "deployment:dev"},
		),
	)
	assert.Equal(
		t,
		[]string{"terraform", "apply", "-s", "tenant1-dev", "--tags=networking", "--labels=deployment:dev", "--", "-auto-approve"},
		AppendAtmosStepFlags(
			[]string{"terraform", "apply", "--", "-auto-approve"},
			AtmosStepFlags{Stack: "tenant1-dev", Tags: []string{"networking"}, Labels: "deployment:dev"},
		),
	)
	assert.Equal(t, 1, indexOfControlArg([]string{"a", "b"}, "b"))
	assert.Equal(t, -1, indexOfControlArg([]string{"a", "b"}, "c"))
}

func TestControlChildExecutionResultCanceled(t *testing.T) {
	stdout := bytes.NewBufferString("out")
	stderr := bytes.NewBufferString("err")
	result := controlChildExecutionResult(stdout, stderr, context.Canceled)
	assert.Equal(t, "out", result.Stdout)
	assert.Equal(t, "err", result.Stderr)
	assert.True(t, result.Canceled)
}

func TestControlCommandExecutorCommandStreamsPrefixed(t *testing.T) {
	executor := &ControlCommandExecutor{}
	ioSpec := executor.commandStreams(ControlChildOutput{
		Mode:   ControlOutputPrefixed,
		Prefix: "[child] ",
	})

	_, err := ioSpec.streams.Stdout.Write([]byte("stdout\n"))
	require.NoError(t, err)
	_, err = ioSpec.streams.Stderr.Write([]byte("stderr\n"))
	require.NoError(t, err)
	ioSpec.flush()
	assert.NotNil(t, ioSpec.stdout)
	assert.NotNil(t, ioSpec.stderr)
}

// childContextKey marks the context a test passes to a child.
type childContextKey struct{}

// TestControlCommandExecutorPreparesEnvWithTheChildContext checks that a child's environment is
// prepared with the child's own context, so a group's fail-fast cancel ends a credential wait.
func TestControlCommandExecutorPreparesEnvWithTheChildContext(t *testing.T) {
	ctx := context.WithValue(t.Context(), childContextKey{}, "child")
	var gotChild any
	executor := &ControlCommandExecutor{
		PrepareEnv: func(childCtx context.Context, baseEnv []string, _, _ string, _, _ map[string]string) ([]string, error) {
			gotChild = childCtx.Value(childContextKey{})
			return baseEnv, nil
		},
		RunCommand: func(*ControlCommandRequest) error { return nil },
	}

	_, err := executor.Execute(ctx, &ControlChild{Step: schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Command: "make build"}}, ControlChildOutput{Mode: ControlOutputNone})

	require.NoError(t, err)
	assert.Equal(t, "child", gotChild, "the child's environment must be prepared with the child's context")
}

// TestControlCommandExecutorReportsACanceledEnvironmentAsCanceled checks that a child canceled
// while its environment was prepared (waiting for credentials) is reported canceled, while any
// other preparation error stays a failure.
func TestControlCommandExecutorReportsACanceledEnvironmentAsCanceled(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		canceled bool
	}{
		{name: "canceled", err: fmt.Errorf("%w: waiting: %w", errUtils.ErrAuthenticationFailed, context.Canceled), canceled: true},
		{name: "failed", err: errUtils.ErrAuthenticationFailed, canceled: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			executor := &ControlCommandExecutor{
				PrepareEnv: func(context.Context, []string, string, string, map[string]string, map[string]string) ([]string, error) {
					return nil, tt.err
				},
				RunCommand: func(*ControlCommandRequest) error {
					t.Fatal("a child whose environment failed must not run")
					return nil
				},
			}

			result, err := executor.Execute(t.Context(), &ControlChild{Step: schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Command: "make build"}}, ControlChildOutput{Mode: ControlOutputNone})

			require.ErrorIs(t, err, tt.err)
			require.NotNil(t, result)
			assert.Equal(t, tt.canceled, result.Canceled)
		})
	}
}
