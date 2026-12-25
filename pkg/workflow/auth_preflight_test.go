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
		want     AuthNeed
	}{
		{
			name:  "no identity anywhere",
			steps: []schema.WorkflowStep{plain},
			want:  AuthNotNeeded,
		},
		{
			name:  "runnable step with identity",
			steps: []schema.WorkflowStep{plain, {Name: "deploy", Command: "echo deploy", Identity: "prod"}},
			want:  AuthNeeded,
		},
		{
			name: "failure handler with identity",
			steps: []schema.WorkflowStep{plain, {
				Name: "rollback", Command: "echo rollback", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure"`),
			}},
			want: AuthNeededAfterFailure,
		},
		{
			name: "failure handler that also compares an env value to a quoted word",
			steps: []schema.WorkflowStep{plain, {
				Name: "rollback", Command: "echo rollback", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure" && env['MODE'] != 'checksum'`),
			}},
			want: AuthNeededAfterFailure,
		},
		{
			name: "failure predicate with identity",
			steps: []schema.WorkflowStep{plain, {
				Name: "notify", Command: "echo notify", Identity: "prod",
				When: schema.MustCondition("failure"),
			}},
			want: AuthNeededAfterFailure,
		},
		{
			name: "step skipped by a startup fact keeps auth off",
			steps: []schema.WorkflowStep{plain, {
				Name: "deploy", Command: "echo deploy", Identity: "prod",
				When: schema.MustCondition(`!cel stack == "other"`),
			}},
			want: AuthNotNeeded,
		},
		{
			name: "identity on a parallel child",
			steps: []schema.WorkflowStep{plain, {
				Name: "group", Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{{Name: "deploy", Command: "echo deploy", Identity: "prod"}},
			}},
			want: AuthNeededByNestedStep,
		},
		{
			name: "identity two levels below a group",
			steps: []schema.WorkflowStep{{
				Name: "outer", Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{{
					Name: "inner", Type: schema.TaskTypeParallel,
					Steps: []schema.WorkflowStep{{Name: "deploy", Command: "echo deploy", Identity: "prod"}},
				}},
			}},
			want: AuthNeededByNestedStep,
		},
		{
			name: "identity on a sleep child is unused",
			steps: []schema.WorkflowStep{plain, {
				Name: "group", Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{{Name: "wait", Type: "sleep", Identity: "prod"}},
			}},
			want: AuthNotNeeded,
		},
		{
			name: "identity on a script child",
			steps: []schema.WorkflowStep{plain, {
				Name: "group", Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{{Name: "run", Type: schema.TaskTypeScript, Identity: "prod"}},
			}},
			want: AuthNeededByNestedStep,
		},
		{
			name: "parallel group without identities",
			steps: []schema.WorkflowStep{{
				Name: "group", Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{plain},
			}},
			want: AuthNotNeeded,
		},
		{
			name: "skipped group keeps a child identity off",
			steps: []schema.WorkflowStep{{
				Name: "group", Type: schema.TaskTypeParallel,
				When:  schema.MustCondition(`!cel stack == "other"`),
				Steps: []schema.WorkflowStep{{Name: "deploy", Command: "echo deploy", Identity: "prod"}},
			}},
			want: AuthNotNeeded,
		},
		{
			name: "a step's own identity wins over a child identity",
			steps: []schema.WorkflowStep{{
				Name: "group", Type: schema.TaskTypeParallel, Identity: "prod",
				Steps: []schema.WorkflowStep{{Name: "deploy", Command: "echo deploy", Identity: "prod"}},
			}},
			want: AuthNeeded,
		},
		{
			name: "success-path identity wins over a failure handler",
			steps: []schema.WorkflowStep{
				{Name: "rollback", Command: "echo rollback", Identity: "prod", When: schema.MustCondition("failure")},
				{Name: "deploy", Command: "echo deploy", Identity: "prod"},
			},
			want: AuthNeeded,
		},
		{
			name: "failure handler wrapping a child identity",
			steps: []schema.WorkflowStep{{
				Name: "cleanup", Type: schema.TaskTypeParallel, When: schema.MustCondition("failure"),
				Steps: []schema.WorkflowStep{{Name: "drop", Command: "echo drop", Identity: "prod"}},
			}},
			want: AuthNeededAfterFailure,
		},
		{
			name: "failure-only freshness condition",
			steps: []schema.WorkflowStep{plain, {
				Name: "rollback", Command: "echo rollback", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure" && checksum.changed`),
			}},
			want: AuthNeededAfterFailure,
		},
		{
			name: "failure or freshness condition",
			steps: []schema.WorkflowStep{plain, {
				Name: "sync", Command: "echo sync", Identity: "prod",
				When: schema.MustCondition(`!cel status == "failure" || checksum.changed`),
			}},
			want: AuthNeeded,
		},
		{
			name: "freshness step ruled out by a startup fact",
			steps: []schema.WorkflowStep{plain, {
				Name: "sync", Command: "echo sync", Identity: "prod",
				When: schema.MustCondition(`!cel stack == "other" && checksum.changed`),
			}},
			want: AuthNotNeeded,
		},
		{
			name: "later failure handler does not downgrade a success-path identity",
			steps: []schema.WorkflowStep{
				{Name: "deploy", Command: "echo deploy", Identity: "prod"},
				{Name: "rollback", Command: "echo rollback", Identity: "prod", When: schema.MustCondition("failure")},
			},
			want: AuthNeeded,
		},
		{
			name:     "command-line identity with a runnable step",
			steps:    []schema.WorkflowStep{plain},
			identity: "prod",
			want:     AuthNeeded,
		},
		{
			name: "command-line identity with only a never step",
			steps: []schema.WorkflowStep{{
				Name: "skip", Command: "echo skip",
				When: schema.MustCondition("never"),
			}},
			identity: "prod",
			want:     AuthNotNeeded,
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

// TestStepsNeedAuthChecksEveryCondition keeps the startup check going after a step that needs
// auth, so a later condition error still stops the workflow before any work runs.
func TestStepsNeedAuthChecksEveryCondition(t *testing.T) {
	steps := []schema.WorkflowStep{
		{
			Name: "group", Type: schema.TaskTypeParallel,
			Steps: []schema.WorkflowStep{{Name: "deploy", Command: "echo deploy", Identity: "prod"}},
		},
		{Name: "later", Command: "echo later", When: schema.MustCondition("!cel env['MISSING'] == 'yes'")},
	}
	_, err := StepsNeedAuth(steps, AuthPreflight{Workflow: "test", Definition: &schema.WorkflowDefinition{Steps: steps}})
	require.Error(t, err)
}

// TestStepsNeedAuthReturnsEvaluationError keeps the preflight's error path: a condition that
// fails at startup stops the workflow before any work runs, including a condition that also
// references the lifecycle status.
func TestStepsNeedAuthReturnsEvaluationError(t *testing.T) {
	for _, when := range []string{
		"!cel env['MISSING'] == 'yes'",
		"!cel status == 'failure' || env['MISSING'] == 'yes'",
	} {
		t.Run(when, func(t *testing.T) {
			steps := []schema.WorkflowStep{{
				Name: "deploy", Command: "echo deploy", Identity: "prod",
				When: schema.MustCondition(when),
			}}
			_, err := StepsNeedAuth(steps, AuthPreflight{Workflow: "test", Definition: &schema.WorkflowDefinition{Steps: steps}})
			require.Error(t, err)
		})
	}
}

// TestAuthNeedSharesAuthWithComponentLookups keeps an auth context that only nested children or
// failure handlers authenticate away from component lookups.
func TestAuthNeedSharesAuthWithComponentLookups(t *testing.T) {
	assert.True(t, AuthNeeded.SharesAuthWithComponentLookups(), "a success-path identity shares the manager")
	assert.False(t, AuthNeededByNestedStep.SharesAuthWithComponentLookups(), "nested-only identities")
	assert.False(t, AuthNeededAfterFailure.SharesAuthWithComponentLookups(), "failure-only identities")
	assert.False(t, AuthNotNeeded.SharesAuthWithComponentLookups(), "no identities")
}
