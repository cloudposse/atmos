package permission

import (
	"context"
	"strings"
	"testing"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the settings fields these tests rely on.
var (
	_ = schema.AIToolSettings{Mode: "", Allowed: nil, Restricted: nil, Blocked: nil}
	_ = schema.AIToolSettings{YOLOMode: false, RequireConfirmation: nil} //nolint:staticcheck // Deprecated aliases are still honored for backwards compatibility.
)

// TestNewFromConfig_NonInteractive covers the checker built for callers that cannot
// prompt (the MCP server): mode unset behaves as allow, blocked is enforced, restricted
// tools and explicit require_confirmation are refused with a hint, and yolo runs everything.
//
//nolint:staticcheck // Deprecated aliases are still honored for backwards compatibility.
func TestNewFromConfig_NonInteractive(t *testing.T) {
	yes, no := true, false
	readOnly := orderTool{name: "atmos_list_stacks"}
	writer := orderTool{name: "write_stack_file", requiresPermission: true}
	flagged := orderTool{name: "flagged_tool", restricted: true}

	tests := []struct {
		name        string
		tools       schema.AIToolSettings
		tool        orderTool
		wantAllowed bool
		wantErr     error
	}{
		{name: "mode unset runs a tool that needs approval", tools: schema.AIToolSettings{}, tool: writer, wantAllowed: true},
		{name: "mode unset runs a read-only tool", tools: schema.AIToolSettings{}, tool: readOnly, wantAllowed: true},
		{name: "blocked is enforced", tools: schema.AIToolSettings{Blocked: []string{"atmos_list_stacks"}}, tool: readOnly, wantErr: errUtils.ErrAIToolBlocked},
		{name: "restricted list is refused", tools: schema.AIToolSettings{Restricted: []string{"atmos_list_*"}}, tool: readOnly, wantErr: errUtils.ErrInteractiveNotAvailable},
		{name: "restricted flag is refused", tools: schema.AIToolSettings{}, tool: flagged, wantErr: errUtils.ErrInteractiveNotAvailable},
		{name: "restricted and allowed runs", tools: schema.AIToolSettings{Restricted: []string{"flagged_tool"}, Allowed: []string{"flagged_tool"}}, tool: flagged, wantAllowed: true},
		{name: "explicit allow still refuses restricted", tools: schema.AIToolSettings{Mode: "allow", Restricted: []string{"atmos_list_stacks"}}, tool: readOnly, wantErr: errUtils.ErrInteractiveNotAvailable},
		{name: "require_confirmation refuses a tool that needs approval", tools: schema.AIToolSettings{Mode: "require_confirmation"}, tool: writer, wantErr: errUtils.ErrInteractiveNotAvailable},
		{name: "require_confirmation runs a read-only tool", tools: schema.AIToolSettings{Mode: "require_confirmation"}, tool: readOnly, wantAllowed: true},
		{name: "require_confirmation with allowed list runs", tools: schema.AIToolSettings{Mode: "require_confirmation", Allowed: []string{"write_stack_file"}}, tool: writer, wantAllowed: true},
		{name: "deprecated require_confirmation true refuses", tools: schema.AIToolSettings{RequireConfirmation: &yes}, tool: writer, wantErr: errUtils.ErrInteractiveNotAvailable},
		{name: "deprecated require_confirmation false runs", tools: schema.AIToolSettings{RequireConfirmation: &no}, tool: writer, wantAllowed: true},
		{name: "yolo runs a blocked tool", tools: schema.AIToolSettings{Mode: "yolo", Blocked: []string{"atmos_list_stacks"}}, tool: readOnly, wantAllowed: true},
		{name: "deprecated yolo_mode runs a restricted tool", tools: schema.AIToolSettings{YOLOMode: true, Restricted: []string{"atmos_list_stacks"}}, tool: readOnly, wantAllowed: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker, err := NewFromConfig(testConfig(t, &tt.tools), WithNonInteractive(), WithDefaultMode(ModeAllow))
			require.NoError(t, err)

			allowed, err := checker.CheckPermission(context.Background(), tt.tool, nil)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantAllowed, allowed)
		})
	}
}

func TestNewFromConfig_DefaultModeOnlyWhenUnset(t *testing.T) {
	writer := orderTool{name: "write_stack_file", requiresPermission: true}

	// Without WithDefaultMode the unset mode keeps the interactive default (prompt).
	prompter := &countingPrompter{answer: false}
	checker, err := NewFromConfig(testConfig(t, &schema.AIToolSettings{}), WithPrompter(prompter))
	require.NoError(t, err)
	allowed, err := checker.CheckPermission(context.Background(), writer, nil)
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, 1, prompter.calls)

	// WithDefaultMode does not override an explicit mode.
	prompter = &countingPrompter{answer: true}
	checker, err = NewFromConfig(testConfig(t, &schema.AIToolSettings{Mode: "require_confirmation"}),
		WithPrompter(prompter), WithDefaultMode(ModeAllow))
	require.NoError(t, err)
	allowed, err = checker.CheckPermission(context.Background(), writer, nil)
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, 1, prompter.calls)
}

func TestNewFromConfig_NonInteractiveInvalidMode(t *testing.T) {
	_, err := NewFromConfig(testConfig(t, &schema.AIToolSettings{Mode: "sometimes"}), WithNonInteractive(), WithDefaultMode(ModeAllow))
	require.ErrorIs(t, err, errUtils.ErrAIToolsInvalidMode)
}

func TestNonInteractivePrompter_RefusesWithHint(t *testing.T) {
	allowed, err := NewNonInteractivePrompter().Prompt(context.Background(), orderTool{name: "write_stack_file"}, nil)

	assert.False(t, allowed)
	require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
	hints := strings.Join(cockroachErrors.GetAllHints(err), "\n")
	assert.Contains(t, hints, "ai.tools.allowed")
	assert.Contains(t, hints, "ai.tools.mode: allow")
	assert.Contains(t, hints, "write_stack_file")
}
