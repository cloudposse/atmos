package schema

import (
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestStepReady_DecodeYAMLAliases(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *StepReady
	}{
		{"alias to a string", "ready: {stdout: &p \"^ready$\", stderr: *p}", &StepReady{Stdout: []string{"^ready$"}, Stderr: []string{"^ready$"}}},
		{"alias to a list", "ready: {stdout: &p [a, b], output: *p}", &StepReady{Stdout: []string{"a", "b"}, Output: []string{"a", "b"}}},
		{"alias to the whole check", "x: &r {stderr: up}\nready: *r", &StepReady{Stderr: []string{"up"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var step WorkflowStep
			require.NoError(t, yaml.Unmarshal([]byte("type: shell\nbackground: true\n"+tt.yaml), &step))
			assert.Equal(t, tt.want, step.Ready)
		})
	}
}

func TestExpect_DecodeYAMLStringOrList(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *Expect
	}{
		{"lists", "expect: {stdout: [a], stderr: [b], output: [c]}", &Expect{Stdout: []string{"a"}, Stderr: []string{"b"}, Output: []string{"c"}}},
		{"single strings", "expect: {stdout: a, stderr: b, output: c}", &Expect{Stdout: []string{"a"}, Stderr: []string{"b"}, Output: []string{"c"}}},
		{"alias to a string", "expect: {stdout: &p \"^ok$\", output: *p}", &Expect{Stdout: []string{"^ok$"}, Output: []string{"^ok$"}}},
		{"alias to a list", "expect: {stdout: &p [a, b], stderr: *p}", &Expect{Stdout: []string{"a", "b"}, Stderr: []string{"a", "b"}}},
		{"http criteria unchanged", "expect: {status: [200, 204], response: [ok]}", &Expect{Status: []int{200, 204}, Response: []string{"ok"}}},
		{"single response pattern", "expect: {response: ok}", &Expect{Response: []string{"ok"}}},
		{"null pattern field", "expect: {stdout: null, status: [200]}", &Expect{Status: []int{200}}},
		{"absent", "name: x", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var step WorkflowStep
			require.NoError(t, yaml.Unmarshal([]byte("type: shell\n"+tt.yaml), &step))
			assert.Equal(t, tt.want, step.Expect)

			var task Task
			require.NoError(t, yaml.Unmarshal([]byte("type: shell\n"+tt.yaml), &task))
			assert.Equal(t, tt.want, task.Expect)
		})
	}
}

func TestExpect_DecodeYAMLRejectsNonStringPattern(t *testing.T) {
	for _, source := range []string{"expect: {stdout: 5}", "expect: {output: true}", "expect: {stderr: {a: b}}"} {
		var step WorkflowStep
		err := yaml.Unmarshal([]byte("type: shell\n"+source), &step)
		require.ErrorIs(t, err, ErrWorkflowControlStepInvalid, source)
		assert.Contains(t, err.Error(), "must be a pattern or a list of patterns", source)
	}
}

func TestExpect_MapstructureStringShorthand(t *testing.T) {
	tasks := decodeTasksFromSlice([]any{
		map[string]any{"name": "a", "type": "shell", "command": "x", "expect": map[string]any{"stdout": "^ok$", "stderr": []any{"warn"}}},
		map[string]any{"name": "b", "type": "http", "url": "https://example.com", "expect": map[string]any{"status": []any{200}, "response": "ok"}},
	})
	require.Len(t, tasks, 2)
	require.NoError(t, tasks[0].LoadError)
	assert.Equal(t, &Expect{Stdout: []string{"^ok$"}, Stderr: []string{"warn"}}, tasks[0].Expect)
	require.NoError(t, tasks[1].LoadError)
	assert.Equal(t, &Expect{Status: []int{200}, Response: []string{"ok"}}, tasks[1].Expect)

	original := map[string]any{"name": "a", "expect": map[string]any{"output": "done"}}
	var step WorkflowStep
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{Result: &step, DecodeHook: WorkflowStepDecodeHook()})
	require.NoError(t, err)
	require.NoError(t, decoder.Decode(original))
	assert.Equal(t, &Expect{Output: []string{"done"}}, step.Expect)
	assert.Equal(t, "done", original["expect"].(map[string]any)["output"], "the caller's map is not modified")
}
