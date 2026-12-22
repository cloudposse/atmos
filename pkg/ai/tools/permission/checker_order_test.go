package permission

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// orderTool is a Tool whose permission needs are configurable per test case.
type orderTool struct {
	name               string
	restricted         bool
	requiresPermission bool
}

func (o orderTool) Name() string             { return o.name }
func (o orderTool) Description() string      { return "order test tool" }
func (o orderTool) IsRestricted() bool       { return o.restricted }
func (o orderTool) RequiresPermission() bool { return o.requiresPermission }

// countingPrompter records how often it was asked and answers with a fixed decision.
type countingPrompter struct {
	calls  int
	answer bool
	err    error
}

func (p *countingPrompter) Prompt(context.Context, Tool, map[string]interface{}) (bool, error) {
	p.calls++
	return p.answer, p.err
}

// TestChecker_CheckPermission_Order covers every step of the documented decision order:
// yolo, blocked, mode, allowed list, restricted (list or flag), RequiresPermission, allow.
func TestChecker_CheckPermission_Order(t *testing.T) {
	readOnly := orderTool{name: "atmos_list_stacks"}
	writer := orderTool{name: "write_stack_file", requiresPermission: true}
	flagged := orderTool{name: "flagged_tool", restricted: true}

	tests := []struct {
		name        string
		config      *Config
		tool        orderTool
		answer      bool
		wantAllowed bool
		wantErr     error
		wantPrompts int
	}{
		{
			name:        "yolo runs a blocked tool",
			config:      &Config{Mode: ModePrompt, YOLOMode: true, Blocked: []string{"atmos_list_stacks"}},
			tool:        readOnly,
			wantAllowed: true,
		},
		{
			name:    "blocked read-only tool is refused",
			config:  &Config{Mode: ModePrompt, Blocked: []string{"atmos_list_stacks"}},
			tool:    readOnly,
			wantErr: errUtils.ErrAIToolBlocked,
		},
		{
			name:    "blocked read-only tool is refused even in allow mode",
			config:  &Config{Mode: ModeAllow, Blocked: []string{"atmos_*"}},
			tool:    readOnly,
			wantErr: errUtils.ErrAIToolBlocked,
		},
		{
			name:    "deny mode refuses a read-only tool",
			config:  &Config{Mode: ModeDeny},
			tool:    readOnly,
			wantErr: errUtils.ErrAIToolsDisabled,
		},
		{
			name:        "allow mode runs a tool that requires permission without prompting",
			config:      &Config{Mode: ModeAllow},
			tool:        writer,
			wantAllowed: true,
		},
		{
			name:        "allow mode runs a restricted tool without prompting",
			config:      &Config{Mode: ModeAllow, Restricted: []string{"atmos_list_stacks"}},
			tool:        readOnly,
			wantAllowed: true,
		},
		{
			name:        "allowed list wins over the restricted list",
			config:      &Config{Mode: ModePrompt, Allowed: []string{"atmos_list_stacks"}, Restricted: []string{"atmos_list_stacks"}},
			tool:        readOnly,
			wantAllowed: true,
		},
		{
			name:        "restricted read-only tool prompts and runs when approved",
			config:      &Config{Mode: ModePrompt, Restricted: []string{"atmos_list_*"}},
			tool:        readOnly,
			answer:      true,
			wantAllowed: true,
			wantPrompts: 1,
		},
		{
			name:        "restricted read-only tool prompts and stops when denied",
			config:      &Config{Mode: ModePrompt, Restricted: []string{"atmos_list_stacks"}},
			tool:        readOnly,
			answer:      false,
			wantAllowed: false,
			wantPrompts: 1,
		},
		{
			name:        "tool restricted by its own flag prompts",
			config:      &Config{Mode: ModePrompt},
			tool:        flagged,
			answer:      true,
			wantAllowed: true,
			wantPrompts: 1,
		},
		{
			name:        "tool that requires permission prompts",
			config:      &Config{Mode: ModePrompt},
			tool:        writer,
			answer:      false,
			wantAllowed: false,
			wantPrompts: 1,
		},
		{
			name:        "unlisted read-only tool runs without a prompt",
			config:      &Config{Mode: ModePrompt},
			tool:        readOnly,
			wantAllowed: true,
		},
		{
			name:        "confirm-restricted asks for a restricted tool in allow mode",
			config:      &Config{Mode: ModeAllow, ConfirmRestricted: true, Restricted: []string{"atmos_list_stacks"}},
			tool:        readOnly,
			answer:      false,
			wantAllowed: false,
			wantPrompts: 1,
		},
		{
			name:        "confirm-restricted asks for a flagged tool in allow mode",
			config:      &Config{Mode: ModeAllow, ConfirmRestricted: true},
			tool:        flagged,
			answer:      true,
			wantAllowed: true,
			wantPrompts: 1,
		},
		{
			name:        "confirm-restricted keeps allow mode for tools that are not restricted",
			config:      &Config{Mode: ModeAllow, ConfirmRestricted: true},
			tool:        writer,
			wantAllowed: true,
		},
		{
			name:        "confirm-restricted still honors the allowed list",
			config:      &Config{Mode: ModeAllow, ConfirmRestricted: true, Allowed: []string{"flagged_tool"}},
			tool:        flagged,
			wantAllowed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prompter := &countingPrompter{answer: tt.answer}
			checker := NewChecker(tt.config, prompter)

			allowed, err := checker.CheckPermission(context.Background(), tt.tool, nil)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.True(t, errors.Is(err, tt.wantErr), "expected %v, got %v", tt.wantErr, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantAllowed, allowed)
			assert.Equal(t, tt.wantPrompts, prompter.calls, "unexpected number of prompts")
		})
	}
}

// TestChecker_CheckPermission_NilChecker verifies a nil checker does not panic and
// only lets through tools that need no approval.
func TestChecker_CheckPermission_NilChecker(t *testing.T) {
	var checker *Checker

	allowed, err := checker.CheckPermission(context.Background(), orderTool{name: "atmos_list_stacks"}, nil)
	require.NoError(t, err)
	assert.True(t, allowed)

	allowed, err = checker.CheckPermission(context.Background(), orderTool{name: "write_stack_file", requiresPermission: true}, nil)
	require.ErrorIs(t, err, errUtils.ErrAINoPrompter)
	assert.False(t, allowed)

	allowed, err = checker.CheckPermission(context.Background(), orderTool{name: "flagged_tool", restricted: true}, nil)
	require.ErrorIs(t, err, errUtils.ErrAINoPrompter)
	assert.False(t, allowed)
}
