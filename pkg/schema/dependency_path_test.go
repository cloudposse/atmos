package schema

import (
	"encoding/json"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDependencyPathLiteralAndPattern(t *testing.T) {
	t.Parallel()
	path := "shared/env[1].yaml"
	input := map[string]any{"files": []any{path, map[string]any{"literal": path}}}
	var deps Dependencies
	require.NoError(t, mapstructure.Decode(input, &deps))
	require.NoError(t, deps.Normalize())
	require.NoError(t, deps.Normalize())
	require.Equal(t, []ComponentDependency{
		{Kind: "file", Path: path}, {Kind: "file", Path: path, LiteralPath: true},
	}, deps.Components)
	js, err := json.Marshal(deps.Files)
	require.NoError(t, err)
	require.JSONEq(t, `["shared/env[1].yaml", {"literal":"shared/env[1].yaml"}]`, string(js))
	var roundtrip []DependencyPath
	require.NoError(t, json.Unmarshal(js, &roundtrip))
	require.Equal(t, deps.Files, roundtrip)
	data, err := yaml.Marshal(deps.Files)
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(data, &roundtrip))
	require.Equal(t, deps.Files, roundtrip)
}

func TestDependencyPathDecoderErrors(t *testing.T) {
	var path DependencyPath
	var syntaxError *json.SyntaxError
	err := path.UnmarshalJSON([]byte("{"))
	require.ErrorIs(t, err, ErrInvalidDependencyPath)
	require.ErrorAs(t, err, &syntaxError)
	var node yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("!!int invalid"), &node))
	require.ErrorIs(t, path.UnmarshalYAML(node.Content[0]), ErrInvalidDependencyPath)
	require.ErrorIs(t, path.UnmarshalMapstructure(map[string]any{"literal": ""}), ErrInvalidDependencyPath)
	require.ErrorIs(t, json.Unmarshal([]byte("{}"), &path), ErrInvalidDependencyPath)
	require.ErrorIs(t, yaml.Unmarshal([]byte("{}"), &path), ErrInvalidDependencyPath)
}
