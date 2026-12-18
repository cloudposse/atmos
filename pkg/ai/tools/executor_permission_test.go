package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	iolib "github.com/cloudposse/atmos/pkg/io"
)

// trackingTool records whether it ran.
type trackingTool struct {
	name         string
	requiresPerm bool
	restricted   bool
	output       string
	data         map[string]interface{}
	execErr      error
	ran          bool
}

func (m *trackingTool) Name() string            { return m.name }
func (m *trackingTool) Description() string     { return "tracking mock" }
func (m *trackingTool) Parameters() []Parameter { return nil }
func (m *trackingTool) Execute(_ context.Context, _ map[string]interface{}) (*Result, error) {
	m.ran = true
	if m.execErr != nil {
		return nil, m.execErr
	}
	return &Result{Success: true, Output: m.output, Data: m.data}, nil
}
func (m *trackingTool) RequiresPermission() bool { return m.requiresPerm }
func (m *trackingTool) IsRestricted() bool       { return m.restricted }

// scriptedPrompter answers every prompt with a fixed decision and counts the prompts.
type scriptedPrompter struct {
	answer bool
	calls  int
}

func (p *scriptedPrompter) Prompt(context.Context, permission.Tool, map[string]interface{}) (bool, error) {
	p.calls++
	return p.answer, nil
}

// newTrackingExecutor registers the tool and builds an executor with the given permission config.
func newTrackingExecutor(t *testing.T, tool Tool, config *permission.Config, prompter permission.Prompter) *Executor {
	t.Helper()
	registry := NewRegistry()
	require.NoError(t, registry.Register(tool))
	return NewExecutor(registry, permission.NewChecker(config, prompter), DefaultTimeout)
}

func TestExecute_BlockedReadOnlyToolIsRefused(t *testing.T) {
	tool := &trackingTool{name: "atmos_list_stacks", output: "stacks"}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt, Blocked: []string{"atmos_list_stacks"}}, nil)

	result, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

	require.ErrorIs(t, err, errUtils.ErrAIToolBlocked)
	assert.Nil(t, result)
	assert.False(t, tool.ran, "a blocked tool must not run")
}

func TestExecute_RestrictedReadOnlyToolPrompts(t *testing.T) {
	config := &permission.Config{Mode: permission.ModePrompt, Restricted: []string{"atmos_list_stacks"}}

	t.Run("denied", func(t *testing.T) {
		tool := &trackingTool{name: "atmos_list_stacks"}
		prompter := &scriptedPrompter{answer: false}
		exec := newTrackingExecutor(t, tool, config, prompter)

		result, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

		require.ErrorIs(t, err, errUtils.ErrAIToolExecutionDenied)
		require.NotNil(t, result)
		assert.False(t, result.Success)
		assert.Equal(t, 1, prompter.calls)
		assert.False(t, tool.ran, "a denied tool must not run")
	})

	t.Run("approved", func(t *testing.T) {
		tool := &trackingTool{name: "atmos_list_stacks", output: "ok"}
		prompter := &scriptedPrompter{answer: true}
		exec := newTrackingExecutor(t, tool, config, prompter)

		result, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

		require.NoError(t, err)
		assert.Equal(t, "ok", result.Output)
		assert.Equal(t, 1, prompter.calls)
		assert.True(t, tool.ran)
	})
}

func TestExecute_UnlistedReadOnlyToolRunsWithoutPrompt(t *testing.T) {
	tool := &trackingTool{name: "atmos_list_stacks", output: "stacks"}
	prompter := &scriptedPrompter{answer: false}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, prompter)

	result, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

	require.NoError(t, err)
	assert.Equal(t, "stacks", result.Output)
	assert.Equal(t, 0, prompter.calls, "a read-only tool that is not listed must not prompt")
	assert.True(t, tool.ran)
}

func TestExecute_AllowedAndRestrictedToolRunsWithoutPrompt(t *testing.T) {
	tool := &trackingTool{name: "atmos_list_stacks", output: "stacks"}
	prompter := &scriptedPrompter{answer: false}
	config := &permission.Config{
		Mode:       permission.ModePrompt,
		Allowed:    []string{"atmos_list_stacks"},
		Restricted: []string{"atmos_list_stacks"},
	}
	exec := newTrackingExecutor(t, tool, config, prompter)

	_, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

	require.NoError(t, err)
	assert.Equal(t, 0, prompter.calls)
	assert.True(t, tool.ran)
}

func TestExecute_YOLORunsBlockedTool(t *testing.T) {
	tool := &trackingTool{name: "atmos_list_stacks", output: "stacks"}
	config := &permission.Config{Mode: permission.ModeYOLO, YOLOMode: true, Blocked: []string{"atmos_list_stacks"}}
	exec := newTrackingExecutor(t, tool, config, nil)

	_, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

	require.NoError(t, err)
	assert.True(t, tool.ran)
}

func TestExecute_NilCheckerOnlyRunsToolsWithoutApproval(t *testing.T) {
	readOnly := &trackingTool{name: "atmos_list_stacks", output: "stacks"}
	writer := &trackingTool{name: "write_stack_file", requiresPerm: true}
	registry := NewRegistry()
	require.NoError(t, registry.Register(readOnly))
	require.NoError(t, registry.Register(writer))
	exec := NewExecutor(registry, nil, DefaultTimeout)

	_, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)
	require.NoError(t, err)
	assert.True(t, readOnly.ran)

	_, err = exec.Execute(context.Background(), "write_stack_file", nil)
	require.ErrorIs(t, err, errUtils.ErrAINoPrompter)
	assert.False(t, writer.ran)
}

func TestExecute_MasksToolOutput(t *testing.T) {
	const secret = "executor-output-secret-7f3a9c"
	iolib.RegisterSecret(secret)

	tool := &trackingTool{name: "read_file", output: "password: " + secret + "\nkey: AKIAIOSFODNN7EXAMPLE"}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

	result, err := exec.Execute(context.Background(), "read_file", nil)

	require.NoError(t, err)
	assert.NotContains(t, result.Output, secret, "registered secrets must not reach the model")
	assert.NotContains(t, result.Output, "AKIAIOSFODNN7EXAMPLE", "known secret patterns must not reach the model")
	assert.Contains(t, result.Output, "password: ", "non-secret text is kept")
}

func TestExecute_KeepsOutputWithoutSecrets(t *testing.T) {
	tool := &trackingTool{name: "atmos_list_stacks", output: "plat-ue2-dev\nplat-ue2-prod"}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

	result, err := exec.Execute(context.Background(), "atmos_list_stacks", nil)

	require.NoError(t, err)
	assert.Equal(t, "plat-ue2-dev\nplat-ue2-prod", result.Output)
}

// listScope is a Scope backed by plain lists (empty allowed list allows everything).
type listScope struct {
	allowed    []string
	restricted []string
}

func (s listScope) IsToolAllowed(name string) bool {
	if len(s.allowed) == 0 {
		return true
	}
	return contains(s.allowed, name)
}

func (s listScope) IsToolRestricted(name string) bool { return contains(s.restricted, name) }

func contains(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

func TestExecute_WithScope(t *testing.T) {
	t.Run("tool outside the scope is refused", func(t *testing.T) {
		tool := &trackingTool{name: "execute_bash_command"}
		exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModeAllow}, nil)

		result, err := exec.Execute(context.Background(), "execute_bash_command", nil,
			WithScope(listScope{allowed: []string{"read_file"}}))

		require.ErrorIs(t, err, errUtils.ErrAIToolNotInSkill)
		require.NotNil(t, result)
		assert.False(t, result.Success)
		assert.False(t, tool.ran)
	})

	t.Run("tool inside the scope runs", func(t *testing.T) {
		tool := &trackingTool{name: "read_file", output: "ok"}
		exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

		_, err := exec.Execute(context.Background(), "read_file", nil,
			WithScope(listScope{allowed: []string{"read_file"}}))

		require.NoError(t, err)
		assert.True(t, tool.ran)
	})

	t.Run("tool the scope restricts prompts", func(t *testing.T) {
		tool := &trackingTool{name: "read_file"}
		prompter := &scriptedPrompter{answer: false}
		exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, prompter)

		_, err := exec.Execute(context.Background(), "read_file", nil,
			WithScope(listScope{restricted: []string{"read_file"}}))

		require.ErrorIs(t, err, errUtils.ErrAIToolExecutionDenied)
		assert.Equal(t, 1, prompter.calls)
		assert.False(t, tool.ran)
	})

	t.Run("tool the scope does not restrict does not prompt", func(t *testing.T) {
		tool := &trackingTool{name: "read_file"}
		prompter := &scriptedPrompter{answer: false}
		exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, prompter)

		_, err := exec.Execute(context.Background(), "read_file", nil,
			WithScope(listScope{restricted: []string{"edit_file"}}))

		require.NoError(t, err)
		assert.Equal(t, 0, prompter.calls)
		assert.True(t, tool.ran)
	})

	t.Run("nil scope changes nothing", func(t *testing.T) {
		tool := &trackingTool{name: "read_file"}
		exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

		_, err := exec.Execute(context.Background(), "read_file", nil, WithScope(nil), nil)

		require.NoError(t, err)
		assert.True(t, tool.ran)
	})
}

func TestFilterTools(t *testing.T) {
	first := &trackingTool{name: "read_file"}
	second := &trackingTool{name: "edit_file"}
	third := &trackingTool{name: "search_files"}
	all := []Tool{first, second, third}

	assert.Equal(t, all, FilterTools(all, nil), "a nil scope keeps every tool")
	assert.Equal(t, all, FilterTools(all, listScope{}), "an empty allowed list keeps every tool")

	filtered := FilterTools(all, listScope{allowed: []string{"search_files", "read_file"}})
	require.Len(t, filtered, 2)
	assert.Equal(t, "read_file", filtered[0].Name())
	assert.Equal(t, "search_files", filtered[1].Name())
}

func TestExecute_MasksStructuredData(t *testing.T) {
	const secret = "executor-data-secret-2b8d41"
	iolib.RegisterSecret(secret)

	original := map[string]interface{}{
		"content": "token " + secret,
		"nested":  map[string]interface{}{"list": []interface{}{"a", "b " + secret}},
		"lines":   []string{"first", secret},
		"entries": []map[string]interface{}{{"name": "a", "value": secret}, {"name": "b", "value": 1}},
		"count":   3,
	}
	tool := &trackingTool{name: "read_file", output: "ok", data: original}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

	result, err := exec.Execute(context.Background(), "read_file", nil)

	require.NoError(t, err)
	serialized, marshalErr := json.Marshal(result.Data)
	require.NoError(t, marshalErr)
	assert.NotContains(t, string(serialized), secret, "registered secrets must not reach the client through data")
	assert.Equal(t, 3, result.Data["count"], "non-string values are kept")
	assert.Equal(t, "a", result.Data["nested"].(map[string]interface{})["list"].([]interface{})[0])
	entries := result.Data["entries"].([]map[string]interface{})
	require.Len(t, entries, 2)
	assert.Equal(t, "a", entries[0]["name"])
	assert.Equal(t, 1, entries[1]["value"])
	assert.Contains(t, original["entries"].([]map[string]interface{})[0]["value"], secret, "typed slices are copied")
	assert.Contains(t, original["content"], secret, "the tool's own data is not modified")
}

func TestExecute_MasksErrorText(t *testing.T) {
	const secret = "executor-error-secret-9c1e07"
	iolib.RegisterSecret(secret)

	cause := fmt.Errorf("%w: open /base/%s/child", errUtils.ErrProcessWaitFailed, secret)
	tool := &trackingTool{name: "read_file", execErr: cause}
	exec := newTrackingExecutor(t, tool, &permission.Config{Mode: permission.ModePrompt}, nil)

	result, err := exec.Execute(context.Background(), "read_file", nil)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.ErrorIs(t, err, errUtils.ErrProcessWaitFailed, "masking keeps the error chain")
	require.NotNil(t, result)
	assert.NotContains(t, result.Error.Error(), secret)
	assert.ErrorIs(t, result.Error, errUtils.ErrAIToolExecutionFailed)
}
