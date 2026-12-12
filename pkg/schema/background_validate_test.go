package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBackgroundSteps(t *testing.T) {
	tests := []struct {
		name    string
		steps   []WorkflowStep
		wantErr string
	}{
		{
			name: "valid background container + wait + cancel",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "apply", Type: "atmos", Command: "terraform apply vpc"},
				{Name: "gate", Type: TaskTypeWait, For: []string{"emulator"}},
				{Name: "teardown", Type: TaskTypeCancel, For: []string{"emulator"}},
			},
		},
		{
			name: "wait-all needs no targets",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "gate", Type: TaskTypeWaitAll},
			},
		},
		{
			name: "background shell step with ready, timeout, wait, and cancel",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "npm run dev", Ready: &StepReady{Output: []string{"listening"}}, Timeout: "2m"},
				{Name: "gate", Type: TaskTypeWait, For: []string{"server"}},
				{Name: "stop", Type: TaskTypeCancel, For: []string{"server"}},
			},
		},
		{
			name: "background shell step without ready is ready once started",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "npm run dev"},
			},
		},
		{
			name: "background on an atmos step is rejected",
			steps: []WorkflowStep{
				{Name: "plan", Type: "atmos", BackgroundAsync: true, Command: "terraform plan vpc"},
			},
			wantErr: "background is supported for types container and shell",
		},
		{
			name: "background shell step cannot declare inputs",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "npm run dev", Inputs: &Inputs{Sources: []string{"src.txt"}}},
			},
			wantErr: "cannot declare `inputs` or `artifacts`",
		},
		{
			name: "background container step cannot declare artifacts",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}, Artifacts: &Artifacts{Paths: []string{"out"}}},
			},
			wantErr: "cannot declare `inputs` or `artifacts`",
		},
		{
			name: "background shell step cannot be interactive",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Tty: true, Command: "top"},
			},
			wantErr: "cannot set tty or interactive",
		},
		{
			name: "background shell step cannot retry",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "serve", Retry: &RetryConfig{}},
			},
			wantErr: "cannot set `retry`",
		},
		{
			name: "background shell step cannot set expect",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "serve", Expect: &Expect{Output: []string{"x"}}},
			},
			wantErr: "cannot set `expect`",
		},
		{
			name: "background shell step cannot use the viewport",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "serve", Output: "viewport"},
			},
			wantErr: "cannot set `output: viewport`",
		},
		{
			name: "background shell step cannot run in a container",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "serve", Container: &WorkflowContainer{Image: "alpine"}},
			},
			wantErr: "cannot set `container`",
		},
		{
			name: "background shell timeout requires ready",
			steps: []WorkflowStep{
				{Name: "server", Type: "shell", BackgroundAsync: true, Command: "serve", Timeout: "30s"},
			},
			wantErr: "sets `timeout` without `ready`",
		},
		{
			name: "ready on a foreground step is rejected",
			steps: []WorkflowStep{
				{Name: "build", Type: "shell", Command: "make", Ready: &StepReady{Output: []string{"done"}}},
			},
			wantErr: "applies only to a top-level shell step with `background: true`",
		},
		{
			name: "ready on a background container step is rejected",
			steps: []WorkflowStep{
				{Name: "db", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "postgres"}, Ready: &StepReady{Output: []string{"ready"}}},
			},
			wantErr: "sets `ready`",
		},
		{
			name: "ready inside a control step is rejected",
			steps: []WorkflowStep{
				{Name: "group", Type: TaskTypeParallel, Steps: []WorkflowStep{
					{Name: "child", Type: "shell", BackgroundAsync: true, Command: "serve", Ready: &StepReady{Output: []string{"up"}}},
				}},
			},
			wantErr: "in control step \"group\" sets `ready`",
		},
		{
			name: "background container cannot be interactive",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Interactive: true, Run: &ContainerRunStep{Image: "floci"}},
			},
			wantErr: "cannot set tty or interactive",
		},
		{
			name: "wait targeting an unknown step is rejected",
			steps: []WorkflowStep{
				{Name: "gate", Type: TaskTypeWait, For: []string{"nope"}},
			},
			wantErr: "references unknown or already-stopped background step",
		},
		{
			name: "wait without for is rejected",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "gate", Type: TaskTypeWait},
			},
			wantErr: "requires `for:`",
		},
		{
			name: "double cancel is rejected (target retired after first cancel)",
			steps: []WorkflowStep{
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "t1", Type: TaskTypeCancel, For: []string{"emulator"}},
				{Name: "t2", Type: TaskTypeCancel, For: []string{"emulator"}},
			},
			wantErr: "already-stopped",
		},
		{
			name: "wait may not reference a step declared later",
			steps: []WorkflowStep{
				{Name: "gate", Type: TaskTypeWait, For: []string{"emulator"}},
				{Name: "emulator", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
			},
			wantErr: "references unknown",
		},
		{
			name: "duplicate live background names are rejected (would leak the first handle)",
			steps: []WorkflowStep{
				{Name: "svc", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "svc", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
			},
			wantErr: "must be unique while live",
		},
		{
			name: "background name may be reused after the earlier one is cancelled",
			steps: []WorkflowStep{
				{Name: "svc", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
				{Name: "drop", Type: TaskTypeCancel, For: []string{"svc"}},
				{Name: "svc", Type: "container", BackgroundAsync: true, Run: &ContainerRunStep{Image: "floci"}},
			},
		},
	}

	// Compile-time sentinel: validation keys off these struct fields.
	_ = WorkflowStep{BackgroundAsync: true, For: []string{"x"}, Ready: &StepReady{Output: []string{"x"}}}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateBackgroundSteps(tt.steps)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrWorkflowControlStepInvalid)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
