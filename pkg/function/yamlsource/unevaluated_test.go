package yamlsource

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestUnevaluatedMarshalsToItsTag(t *testing.T) {
	tests := []struct {
		name  string
		value Unevaluated
		yaml  string
		text  string
	}{
		{"scalar argument", Unevaluated{Tag: "!terraform.output", Arg: "vpc vpc_id"}, "v: !terraform.output \"vpc vpc_id\"\n", "!terraform.output vpc vpc_id"},
		{"no argument", Unevaluated{Tag: "!repo-root"}, "v: !repo-root \"\"\n", "!repo-root"},
		{"sequence argument", Unevaluated{Tag: "!terraform.state", Arg: "[vpc, vpc_id]", Sequence: true}, "v: !terraform.state [vpc, vpc_id]\n", "!terraform.state [vpc, vpc_id]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := yaml.Marshal(map[string]any{"v": tt.value})
			require.NoError(t, err)
			assert.Equal(t, tt.yaml, string(out))

			// The YAML reads back as the same tag and argument.
			var node yaml.Node
			require.NoError(t, yaml.Unmarshal(out, &node))
			value := node.Content[0].Content[1]
			assert.Equal(t, tt.value.Tag, value.Tag)

			assert.Equal(t, tt.text, tt.value.String())
			encoded, err := json.Marshal(map[string]any{"v": tt.value})
			require.NoError(t, err)
			wantJSON, err := json.Marshal(map[string]string{"v": tt.text})
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(encoded), "JSON has no tags: the value is its readable text")
		})
	}
}

func TestFindUnevaluated(t *testing.T) {
	backend := PublicMap(map[string]any{
		"bucket": marker("!terraform.output", "tfstate bucket"),
		"region": "us-east-1",
		"assume_role": map[string]any{
			"role_arn": marker("!exec", "get-role"),
			"tags":     []any{"plain", marker("!env", "TAG")},
		},
		"literal": "!env QUOTED",
	})

	found := FindUnevaluated(backend)
	assert.Equal(t, []Found{
		{Path: "assume_role.role_arn", Function: fn("!exec", "get-role")},
		{Path: "assume_role.tags[1]", Function: fn("!env", "TAG")},
		{Path: "bucket", Function: fn("!terraform.output", "tfstate bucket")},
	}, found, "found in path order; an authored string is not a function")

	assert.Empty(t, FindUnevaluated(map[string]any{"bucket": "name"}))
	assert.Empty(t, FindUnevaluated(nil))
	assert.Equal(t, []Found{{Path: "", Function: fn("!env", "X")}}, FindUnevaluated(fn("!env", "X")))
	assert.Equal(t, []Found{{Path: "[0]", Function: fn("!env", "X")}}, FindUnevaluated([]any{fn("!env", "X")}))
}
