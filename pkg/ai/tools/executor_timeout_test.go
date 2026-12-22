package tools

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
)

// deadlineTool records the deadline of the context it runs with and can set its own timeout.
type deadlineTool struct {
	executableTool
	timeout      time.Duration
	gotRemaining time.Duration
}

func (t *deadlineTool) Timeout() time.Duration { return t.timeout }

func (t *deadlineTool) Execute(ctx context.Context, _ map[string]interface{}) (*Result, error) {
	if deadline, ok := ctx.Deadline(); ok {
		t.gotRemaining = time.Until(deadline)
	}
	return &Result{Success: true}, nil
}

func TestExecute_UsesToolTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		toolTimeout time.Duration
		wantAbove   time.Duration
		wantAtMost  time.Duration
	}{
		{name: "tool timeout above the default is used", toolTimeout: 5 * time.Minute, wantAbove: 4 * time.Minute, wantAtMost: 5 * time.Minute},
		{name: "tool timeout below the default is used", toolTimeout: 2 * time.Second, wantAbove: time.Second, wantAtMost: 2 * time.Second},
		{name: "zero tool timeout keeps the executor default", toolTimeout: 0, wantAbove: 9 * time.Second, wantAtMost: 10 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			registry := NewRegistry()
			tool := &deadlineTool{executableTool: executableTool{name: "mcp_tool"}, timeout: tt.toolTimeout}
			require.NoError(t, registry.Register(tool))
			exec := NewExecutor(registry, permission.NewChecker(&permission.Config{Mode: permission.ModeAllow}, nil), 10*time.Second)

			_, err := exec.Execute(context.Background(), "mcp_tool", nil)
			require.NoError(t, err)
			assert.Greater(t, tool.gotRemaining, tt.wantAbove)
			assert.LessOrEqual(t, tool.gotRemaining, tt.wantAtMost)
		})
	}
}
