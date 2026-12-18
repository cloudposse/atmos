package exec

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Parallel children share one auth manager, which lazily publishes the workflow's
// credential directory. Environment preparation must not overlap across children.
func TestExecuteWorkflowControlStepSerializesAuthentication(t *testing.T) {
	const children = 4
	showSummary := false
	authManager := authTypes.NewMockAuthManager(gomock.NewController(t))
	var active, overlaps, calls atomic.Int32
	authManager.EXPECT().GetCachedCredentials(gomock.Any(), "runner").
		Return(&authTypes.WhoamiInfo{Identity: "runner"}, nil).Times(children)
	authManager.EXPECT().PrepareShellEnvironment(gomock.Any(), "runner", gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, env []string) ([]string, error) {
			if active.Add(1) > 1 {
				overlaps.Add(1)
			}
			defer active.Add(-1)
			calls.Add(1)
			// Hold the call long enough for an unserialized sibling to enter.
			time.Sleep(50 * time.Millisecond)
			return env, nil
		}).Times(children)
	parent := &schema.WorkflowStep{
		Name:           "checks",
		Type:           schema.TaskTypeParallel,
		ParallelOutput: &schema.ParallelOutputConfig{Mode: "none", ShowSummary: &showSummary},
	}
	for i := range children {
		parent.Steps = append(parent.Steps, schema.WorkflowStep{
			Name: fmt.Sprintf("child-%d", i), Type: schema.TaskTypeShell, Command: "echo child",
		})
	}

	err := executeWorkflowControlStep(t.Context(), &workflowControlContext{
		workflowDefinition:  &schema.WorkflowDefinition{},
		dryRun:              true,
		commandLineIdentity: "runner",
		authManager:         authManager,
	}, parent)

	require.NoError(t, err)
	assert.EqualValues(t, children, calls.Load())
	assert.Zero(t, overlaps.Load(), "children must not prepare authentication concurrently")
}
