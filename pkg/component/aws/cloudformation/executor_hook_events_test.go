package cloudformation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/hooks"
	"github.com/cloudposse/atmos/pkg/schema"
)

// eventlessHookServer returns hooks with one HTTP step hook that declares no
// `events:`, plus a counter of the requests the hook made.
func eventlessHookServer(t *testing.T) (*hooks.Hooks, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	hookSet, err := hooks.NewOperationHooks(&schema.AtmosConfiguration{}, map[string]any{
		"notify": map[string]any{
			"kind": "step", "type": "http",
			"with": map[string]any{"url": server.URL, "method": "POST"},
		},
	}, hooks.OperationContext{Type: "aws/cloudformation", Name: "vpc"})
	require.NoError(t, err)
	return hookSet, &calls
}

// A verb with no lifecycle events (render) must not run hooks that declare no
// `events:`: an empty event would otherwise match every such hook, twice.
func TestExecute_HooklessVerbSkipsEventlessHooks(t *testing.T) {
	tempDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "template.yaml"), []byte("Resources: {}\n"), 0o644))
	installLocalOnlyExecutionStubs(t, tempDir, OperationRender)
	hookSet, calls := eventlessHookServer(t)
	getHooks = func(_ *schema.AtmosConfiguration, _ *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return hookSet, nil
	}

	ctx := &component.ExecutionContext{ConfigAndStacksInfo: schema.ConfigAndStacksInfo{ComponentFromArg: "vpc"}}
	var err error
	out := captureStdout(t, func() { err = Execute(ctx, OperationRender) })
	require.NoError(t, err)
	assert.Equal(t, "Resources: {}\n", out)
	assert.Zero(t, calls.Load(), "render has no lifecycle events, so no hook may run")
}

// Verbs with lifecycle events still run hooks that declare no `events:`.
func TestRunHookEvent_RunsEventlessHooksForRealEvents(t *testing.T) {
	hookSet, calls := eventlessHookServer(t)
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", Stack: "dev"}

	require.NoError(t, runHookEvent(hookSet, "", &schema.AtmosConfiguration{}, info))
	assert.Zero(t, calls.Load(), "an empty event runs nothing")

	require.NoError(t, runHookEvent(hookSet, hooks.BeforeAwsCloudFormationApply, &schema.AtmosConfiguration{}, info))
	assert.EqualValues(t, 1, calls.Load(), "a real event still runs a hook without events")
}

// The component timeout must not cut off `logs --follow`, which streams until
// interrupted, while every other operation stays bounded.
func TestOperationHonorsTimeout(t *testing.T) {
	tests := []struct {
		name      string
		operation Operation
		flags     map[string]any
		want      bool
	}{
		{name: "logs follow", operation: OperationLogs, flags: map[string]any{"follow": true}, want: false},
		{name: "logs single pass", operation: OperationLogs, flags: map[string]any{"follow": false}, want: true},
		{name: "logs without flags", operation: OperationLogs, flags: nil, want: true},
		{name: "watch", operation: OperationWatch, flags: map[string]any{"follow": true}, want: true},
		{name: "apply", operation: OperationApply, flags: map[string]any{}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, operationHonorsTimeout(tt.operation, tt.flags))
		})
	}
}

// runRemoteOperation applies the deadline to bounded operations only.
func TestRunRemoteOperation_TimeoutExemptsLogsFollow(t *testing.T) {
	original := operationHandlers[OperationLogs]
	var sawDeadline bool
	operationHandlers[OperationLogs] = func(octx *opContext, _ CloudFormationClient, _ *stackSpec, summary map[string]any) (map[string]any, error) {
		_, sawDeadline = octx.Ctx.Deadline()
		return summary, nil
	}
	t.Cleanup(func() { operationHandlers[OperationLogs] = original })

	for _, follow := range []bool{true, false} {
		octx := &opContext{Ctx: context.Background(), Info: &schema.ConfigAndStacksInfo{}, Flags: map[string]any{"follow": follow}}
		_, err := runRemoteOperation(octx, OperationLogs, nil, &stackSpec{StackName: "vpc", Timeout: time.Minute}, map[string]any{})
		require.NoError(t, err)
		assert.Equal(t, !follow, sawDeadline, "follow=%t", follow)
	}
}
