package configschema

import (
	"bytes"
	"testing"

	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/require"
)

func TestDependencyPathSchema(t *testing.T) {
	compiler := stjsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource("config.json", bytes.NewReader(generatedSchema(t))))
	deps, err := compiler.Compile("config.json#/$defs/Dependencies")
	require.NoError(t, err)
	for _, field := range []string{"files", "folders"} {
		require.NoError(t, deps.Validate(map[string]any{field: []any{"src/**", map[string]any{"literal": "src/[test]"}}}))
		for _, invalid := range []any{map[string]any{}, map[string]any{"literal": ""}, map[string]any{"literal": nil}, map[string]any{"literal": "x", "extra": true}, map[string]any{"Path": "x", "Literal": true}} {
			require.Error(t, deps.Validate(map[string]any{field: []any{invalid}}))
		}
	}
}
