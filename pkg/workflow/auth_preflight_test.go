package workflow

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestStepsNeedAuth covers the startup decision to create the auth manager. A step that may run
// only after an earlier failure must still count, because its identity is needed then.
func TestStepsNeedAuth(t *testing.T) {
	plain := schema.WorkflowStep{Name: "build", Command: "echo build"}
	tests := []struct {
		name     string
		steps    []schema.WorkflowStep
		identity string
		want     bool
	}{
		{
			name:  "no identity anywhere",
			steps: []schema.WorkflowStep{plain},
			want:  false,
		},
		{
			name:  "runnable step with identity",
			steps: []schema.WorkflowStep{plain, {Name: "deploy", Command: "echo deploy", Identity: "prod"}},
			want:  true,
		},
		{
			name: "failure handler with identity",
			steps: []schema.WorkflowStep{plain, {
				Name: "rollback", Command: "echo rollback", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure"`),
			}},
			want: true,
		},
		{
			name: "failure handler that also compares an env value to a quoted word",
			steps: []schema.WorkflowStep{plain, {
				Name: "rollback", Command: "echo rollback", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure" && env['MODE'] != 'checksum'`),
			}},
			want: true,
		},
		{
			name: "failure predicate with identity",
			steps: []schema.WorkflowStep{plain, {
				Name: "notify", Command: "echo notify", Identity: "prod",
				When: schema.MustCondition("failure"),
			}},
			want: true,
		},
		{
			name: "step skipped by a startup fact keeps auth off",
			steps: []schema.WorkflowStep{plain, {
				Name: "deploy", Command: "echo deploy", Identity: "prod",
				When: schema.MustCondition(`!cel stack == "other"`),
			}},
			want: false,
		},
		{
			name:     "command-line identity with a runnable step",
			steps:    []schema.WorkflowStep{plain},
			identity: "prod",
			want:     true,
		},
		{
			name: "command-line identity with only a never step",
			steps: []schema.WorkflowStep{{
				Name: "skip", Command: "echo skip",
				When: schema.MustCondition("never"),
			}},
			identity: "prod",
			want:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			def := &schema.WorkflowDefinition{Steps: tt.steps}
			got, err := StepsNeedAuth(tt.steps, AuthPreflight{
				Workflow:            "test",
				Definition:          def,
				CommandLineStack:    "dev",
				CommandLineIdentity: tt.identity,
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestStepsNeedAuthReturnsEvaluationError keeps the preflight's error path: a condition that
// fails at startup stops the workflow instead of being read as "skip".
func TestStepsNeedAuthReturnsEvaluationError(t *testing.T) {
	steps := []schema.WorkflowStep{{
		Name: "deploy", Command: "echo deploy", Identity: "prod",
		When: schema.MustCondition("!cel env['MISSING'] == 'yes'"),
	}}
	_, err := StepsNeedAuth(steps, AuthPreflight{Workflow: "test", Definition: &schema.WorkflowDefinition{Steps: steps}})
	require.Error(t, err)
}
