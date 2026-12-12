package schema

import (
	"fmt"
	"strings"
	"testing"
	"time"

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

// TestExpect_DecodeYAMLRejectsDuplicateKeys verifies that a repeated expect key is refused instead
// of keeping only the last value. Lists remain the way to give alternatives.
func TestExpect_DecodeYAMLRejectsDuplicateKeys(t *testing.T) {
	for _, tc := range []struct{ source, field string }{
		{`expect: {response: [required], response: [".*"]}`, "`expect.response`"},
		{`expect: {stdout: a, stdout: b}`, "`expect.stdout`"},
		{`expect: {status: [200], status: [500]}`, "`expect.status`"},
	} {
		var step WorkflowStep
		err := yaml.Unmarshal([]byte("type: http\n"+tc.source), &step)
		require.ErrorIs(t, err, ErrWorkflowControlStepInvalid, tc.source)
		assert.Contains(t, err.Error(), tc.field, tc.source)
		assert.Contains(t, err.Error(), "is defined more than once", tc.source)
	}
}

// TestExpect_DecodeYAMLMergeKeys verifies that YAML merge keys keep their precedence: explicit
// keys override merged ones, the first merged mapping wins over later ones, and a merged scalar
// pattern still uses the string shorthand.
func TestExpect_DecodeYAMLMergeKeys(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *Expect
	}{
		{"explicit key overrides merged scalar", "base: &b {response: ignored, status: [500]}\nexpect: {<<: *b, response: [ok]}", &Expect{Status: []int{500}, Response: []string{"ok"}}},
		{"explicit key before merge", "base: &b {response: ignored}\nexpect: {response: [ok], <<: *b}", &Expect{Response: []string{"ok"}}},
		{"merged scalar uses the shorthand", "base: &b {response: ok}\nexpect: {<<: *b, status: [200]}", &Expect{Status: []int{200}, Response: []string{"ok"}}},
		{"inline merge mapping", "expect: {<<: {stdout: a, stderr: [b]}, stderr: c}", &Expect{Stdout: []string{"a"}, Stderr: []string{"c"}}},
		{"first merged mapping wins", "a: &a {stdout: first}\nb: &b {stdout: second, output: o}\nexpect: {<<: [*a, *b]}", &Expect{Stdout: []string{"first"}, Output: []string{"o"}}},
		{"nested merge", "a: &a {stdout: deep, status: [201]}\nb: &b {<<: *a, stdout: mid}\nexpect: {<<: *b}", &Expect{Stdout: []string{"mid"}, Status: []int{201}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var step WorkflowStep
			require.NoError(t, yaml.Unmarshal([]byte("type: http\n"+tt.yaml), &step))
			assert.Equal(t, tt.want, step.Expect)
		})
	}

	var step WorkflowStep
	err := yaml.Unmarshal([]byte("type: http\nexpect: {<<: [a, b]}"), &step)
	require.ErrorIs(t, err, ErrWorkflowControlStepInvalid)
	assert.Contains(t, err.Error(), "merge")
}

// TestExpect_DecodeYAMLRejectsUnknownKeys verifies that a misspelled expect key, such as stdot, is
// refused with the list of valid keys instead of being dropped, which would remove the check.
func TestExpect_DecodeYAMLRejectsUnknownKeys(t *testing.T) {
	for _, source := range []string{
		`expect: {stdot: [ready]}`,
		`expect: {status: [200], respnse: ok}`,
		"base: &b {stdot: x}\nexpect: {<<: *b, stdout: y}",
	} {
		var step WorkflowStep
		err := yaml.Unmarshal([]byte("type: shell\n"+source), &step)
		require.ErrorIs(t, err, ErrWorkflowControlStepInvalid, source)
		assert.Contains(t, err.Error(), "`expect` does not support", source)
		assert.Contains(t, err.Error(), "status, response, stdout, stderr, output", source)

		var task Task
		require.ErrorIs(t, yaml.Unmarshal([]byte("type: shell\n"+source), &task), ErrWorkflowControlStepInvalid, source)
	}
}

// decodeWithin fails the test instead of hanging when decoding does not finish in time.
func decodeWithin(t *testing.T, source string, out any) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- yaml.Unmarshal([]byte(source), out) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("decoding did not finish: %s", source)
		return nil
	}
}

// TestExpect_DecodeYAMLRejectsMergeCycles verifies that a mapping merging itself, directly or
// through another mapping, fails naming the field instead of recursing until the stack overflows,
// while the same mapping merged twice without a cycle stays valid.
func TestExpect_DecodeYAMLRejectsMergeCycles(t *testing.T) {
	for _, tc := range []struct{ source, field string }{
		{"type: shell\nexpect: &self {<<: *self}", "`expect`"},
		{"type: shell\nexpect: &self {stdout: a, <<: [*self]}", "`expect`"},
		{"type: shell\nbackground: true\nready: &self {<<: *self}", "`ready`"},
		{"type: shell\nbackground: true\nready: &self {output: up, <<: [*self]}", "`ready`"},
	} {
		var step WorkflowStep
		err := decodeWithin(t, tc.source, &step)
		require.ErrorIs(t, err, ErrWorkflowControlStepInvalid, tc.source)
		assert.Contains(t, err.Error(), "merges itself", tc.source)
		assert.Contains(t, err.Error(), tc.field, tc.source)
	}

	var step WorkflowStep
	require.NoError(t, decodeWithin(t, "type: shell\na: &a {stdout: x}\nb: &b {<<: *a}\nexpect: {<<: [*a, *b, *a]}", &step))
	assert.Equal(t, &Expect{Stdout: []string{"x"}}, step.Expect)
	require.NoError(t, decodeWithin(t, "type: shell\nbackground: true\na: &a {output: up}\nb: &b {<<: *a}\nready: {<<: [*b, *a]}", &step))
	assert.Equal(t, &StepReady{Output: []string{"up"}}, step.Ready)
}

// TestExpect_DecodeYAMLRepeatedMergesStayLinear verifies that a chain of mappings, each merging
// the previous one twice, decodes in linear time instead of re-flattening every shared mapping
// (2^30 visits for 30 levels), and that merge precedence still yields the expected keys.
func TestExpect_DecodeYAMLRepeatedMergesStayLinear(t *testing.T) {
	const levels = 30
	var source strings.Builder
	source.WriteString("type: shell\nm0: &m0 {stdout: deep, stderr: [low]}\n")
	for i := 1; i <= levels; i++ {
		extra := ""
		if i == levels/2 {
			extra = ", output: mid, stdout: middle"
		}
		fmt.Fprintf(&source, "m%d: &m%d {<<: [*m%d, *m%d]%s}\n", i, i, i-1, i-1, extra)
	}
	fmt.Fprintf(&source, "expect: {<<: [*m%d, *m%d], stderr: top}\n", levels, levels)

	var step WorkflowStep
	require.NoError(t, decodeWithin(t, source.String(), &step))
	assert.Equal(t, &Expect{Stdout: []string{"middle"}, Stderr: []string{"top"}, Output: []string{"mid"}}, step.Expect)
}
