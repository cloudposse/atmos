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

func TestFindUnevaluatedInNamedTypes(t *testing.T) {
	type Vars map[string]any
	type List []any
	vars := Vars{"region": fn("!env", "AWS_REGION"), "zones": List{"a", fn("!env", "ZONE")}}

	assert.Equal(t, []Found{
		{Path: "region", Function: fn("!env", "AWS_REGION")},
		{Path: "zones[1]", Function: fn("!env", "ZONE")},
	}, FindUnevaluated(vars), "a named map or slice gives the same result as map[string]any and []any")
	plain := FindUnevaluated(map[string]any{"region": fn("!env", "AWS_REGION")})
	assert.Equal(t, plain, FindUnevaluated(Vars{"region": fn("!env", "AWS_REGION")}))
	assert.Equal(t, []Found{{Path: "[1]", Function: fn("!env", "X")}}, FindUnevaluated([2]any{"a", fn("!env", "X")}))
	assert.Empty(t, FindUnevaluated(map[int]any{1: fn("!env", "X")}), "only string-keyed maps are public results")
}

func TestFindUnevaluatedStopsAtCyclesAndReportsSharedValues(t *testing.T) {
	shared := map[string]any{"token": fn("!env", "TOKEN")}
	root := map[string]any{"first": shared, "second": shared}
	root["self"] = root
	list := []any{fn("!env", "ITEM"), nil}
	list[1] = list
	root["list"] = list

	assert.Equal(t, []Found{
		{Path: "first.token", Function: fn("!env", "TOKEN")},
		{Path: "list[0]", Function: fn("!env", "ITEM")},
		{Path: "second.token", Function: fn("!env", "TOKEN")},
	}, FindUnevaluated(root), "a cycle is not followed; a shared value is reported under each path")
}

func TestFindUnevaluatedQuotesKeysWithPathDelimiters(t *testing.T) {
	found := FindUnevaluated(map[string]any{
		"a.b": fn("!env", "LITERAL_DOT"),
		"a":   map[string]any{"b": fn("!env", "NESTED")},
		"tags": map[string]any{
			"x[0]":     fn("!env", "BRACKETS"),
			`say "hi"`: fn("!env", "QUOTE"),
			"":         fn("!env", "EMPTY"),
		},
	})

	assert.Equal(t, []Found{
		{Path: "a.b", Function: fn("!env", "NESTED")},
		{Path: `["a.b"]`, Function: fn("!env", "LITERAL_DOT")},
		{Path: `tags[""]`, Function: fn("!env", "EMPTY")},
		{Path: `tags["say \"hi\""]`, Function: fn("!env", "QUOTE")},
		{Path: `tags["x[0]"]`, Function: fn("!env", "BRACKETS")},
	}, found, "a literal key with a delimiter cannot be confused with a nested path")
}
