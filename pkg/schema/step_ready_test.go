package schema

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestStepReady_DecodeYAML(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *StepReady
	}{
		{"string is one combined-output pattern", "ready: Forwarding from", &StepReady{Output: []string{"Forwarding from"}}},
		{"slash-delimited string", "ready: /^ready$/", &StepReady{Output: []string{"/^ready$/"}}},
		{"mapping of streams", "ready: {stdout: [a, b], stderr: [c]}", &StepReady{Stdout: []string{"a", "b"}, Stderr: []string{"c"}}},
		{"stream accepts one pattern", "ready: {output: listening}", &StepReady{Output: []string{"listening"}}},
		{"absent", "name: x", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var step WorkflowStep
			require.NoError(t, yaml.Unmarshal([]byte("type: shell\nbackground: true\n"+tt.yaml), &step))
			assert.Equal(t, tt.want, step.Ready)

			var task Task
			require.NoError(t, yaml.Unmarshal([]byte("type: shell\n"+tt.yaml), &task))
			assert.Equal(t, tt.want, task.Ready)
		})
	}
}

func TestStepReady_DecodeYAMLRejectsInvalidShapes(t *testing.T) {
	tests := []struct {
		name, yaml, wantErr string
	}{
		{"http-only field", "ready: {status: [200]}", "does not support \"status\""},
		{"unknown field", "ready: {stdin: [x]}", "does not support \"stdin\""},
		{"empty mapping", "ready: {}", "at least one pattern"},
		{"boolean", "ready: true", "must be a pattern string or a mapping"},
		{"empty string", "ready: \"\"", "must be a pattern string or a mapping"},
		{"list", "ready: [a, b]", "must be a pattern string or a mapping"},
		{"non-string pattern", "ready: {output: 5}", "`ready.output` must be a pattern"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var step WorkflowStep
			err := yaml.Unmarshal([]byte("type: shell\n"+tt.yaml), &step)
			require.ErrorIs(t, err, ErrWorkflowControlStepInvalid)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestStepReady_Expect(t *testing.T) {
	var nilReady *StepReady
	assert.Nil(t, nilReady.Expect())
	got := (&StepReady{Stdout: []string{"a"}, Stderr: []string{"b"}, Output: []string{"c"}}).Expect()
	assert.Equal(t, &Expect{Stdout: []string{"a"}, Stderr: []string{"b"}, Output: []string{"c"}}, got)
	assert.True(t, got.HasCommandCriteria())
}

func TestStepReady_MapstructureShorthand(t *testing.T) {
	// The mapstructure decode path (workflows and commands in atmos.yaml) accepts the same shorthand.
	tasks := decodeTasksFromSlice([]any{
		map[string]any{"name": "fwd", "type": "shell", "command": "kubectl port-forward", "ready": "Forwarding from"},
		map[string]any{"name": "srv", "type": "shell", "command": "serve", "ready": map[string]any{"stderr": "listening"}},
	})
	require.Len(t, tasks, 2)
	require.NoError(t, tasks[0].LoadError)
	assert.Equal(t, &StepReady{Output: []string{"Forwarding from"}}, tasks[0].Ready)
	assert.Equal(t, &StepReady{Stderr: []string{"listening"}}, tasks[1].Ready)

	original := map[string]any{"name": "fwd", "ready": "x"}
	var step WorkflowStep
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{Result: &step, DecodeHook: WorkflowStepDecodeHook()})
	require.NoError(t, err)
	require.NoError(t, decoder.Decode(original))
	assert.Equal(t, &StepReady{Output: []string{"x"}}, step.Ready)
	assert.Equal(t, "x", original["ready"], "the caller's map is not modified")
}

func TestStepReady_ConversionRoundTrip(t *testing.T) {
	ready := &StepReady{Output: []string{"up"}}
	task := Task{Name: "svc", Type: TaskTypeShell, BackgroundAsync: true, Ready: ready}
	step := task.ToWorkflowStep()
	assert.Same(t, ready, step.Ready)
	assert.Same(t, ready, TaskFromWorkflowStep(&step).Ready)
}

// TestStepReady_DecodeYAMLRejectsDuplicateStreams verifies that a repeated stream key is refused
// instead of silently replacing the earlier health criterion.
func TestStepReady_DecodeYAMLRejectsDuplicateStreams(t *testing.T) {
	for _, source := range []string{
		`ready: {stdout: ["^healthy$"], stdout: [".*"]}`,
		"ready:\n  output: up\n  stderr: warn\n  output: \".*\"",
	} {
		var step WorkflowStep
		err := yaml.Unmarshal([]byte("type: shell\nbackground: true\n"+source), &step)
		require.ErrorIs(t, err, ErrWorkflowControlStepInvalid, source)
		assert.Contains(t, err.Error(), "is defined more than once", source)
	}
	var step WorkflowStep
	err := yaml.Unmarshal([]byte("type: shell\nbackground: true\nready: {stdout: [\"^healthy$\"], stdout: [\".*\"]}"), &step)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "`ready.stdout`")

	// Distinct streams and pattern lists stay valid.
	require.NoError(t, yaml.Unmarshal([]byte("type: shell\nbackground: true\nready: {stdout: [a, b], stderr: c, output: [d]}"), &step))
	assert.Equal(t, &StepReady{Stdout: []string{"a", "b"}, Stderr: []string{"c"}, Output: []string{"d"}}, step.Ready)
}

// TestStepReady_PublishedSchemasMatchDecoder checks that both published schemas accept exactly the
// `ready:` values the decoder accepts, so an editor warns before workflow loading fails.
func TestStepReady_PublishedSchemasMatchDecoder(t *testing.T) {
	schemaDir := filepath.Join("..", "datafetcher", "schema", "atmos")
	locations := []struct{ file, pointer string }{
		{filepath.Join(schemaDir, "config", "1.0.json"), "#/$defs/WorkflowStep/properties/ready"},
		{filepath.Join(schemaDir, "config", "1.0.json"), "#/$defs/Task/properties/ready"},
		{filepath.Join(schemaDir, "manifest", "1.0.json"), "#/definitions/workflow_step/properties/ready"},
	}
	values := []struct {
		yaml  string
		valid bool
	}{
		{`ready: listening`, true},
		{`ready: {stdout: [], stderr: ready}`, true},
		{`ready: {output: [a, b]}`, true},
		{`ready: {stderr: x}`, true},
		{`ready: ""`, false},
		{`ready: "   "`, false},
		{`ready: {}`, false},
		{`ready: {stdout: []}`, false},
		{`ready: {stdout: [], stderr: [], output: []}`, false},
		{`ready: {stdout: ~}`, false},
	}
	for _, loc := range locations {
		data, err := os.ReadFile(loc.file)
		require.NoError(t, err)
		compiler := stjsonschema.NewCompiler()
		require.NoError(t, compiler.AddResource("schema.json", bytes.NewReader(data)))
		readySchema, err := compiler.Compile("schema.json" + loc.pointer)
		require.NoError(t, err)
		for _, v := range values {
			t.Run(loc.file+loc.pointer+" "+v.yaml, func(t *testing.T) {
				var decoded struct {
					Ready *StepReady `yaml:"ready"`
				}
				decodeErr := yaml.Unmarshal([]byte(v.yaml), &decoded)
				require.Equal(t, v.valid, decodeErr == nil, "precondition: the decoder's verdict")

				var doc map[string]any
				require.NoError(t, yaml.Unmarshal([]byte(v.yaml), &doc))
				schemaErr := readySchema.Validate(doc["ready"])
				assert.Equal(t, v.valid, schemaErr == nil, "schema verdict: %v", schemaErr)
			})
		}
	}
}
