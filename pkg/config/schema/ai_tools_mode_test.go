package configschema

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAIToolsModeSchemaIsCaseInsensitive checks that the schema accepts ai.tools.mode in any letter
// case, as Atmos does at runtime, and still rejects unknown modes.
func TestAIToolsModeSchemaIsCaseInsensitive(t *testing.T) {
	root, err := RepoRoot()
	require.NoError(t, err)
	committed, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(EmbeddedPath)))
	require.NoError(t, err)

	for name, raw := range map[string][]byte{"generated": generatedSchema(t), "committed": committed} {
		t.Run(name, func(t *testing.T) {
			compiler := stjsonschema.NewCompiler()
			require.NoError(t, compiler.AddResource("atmos-config.json", bytes.NewReader(raw)))
			compiled, err := compiler.Compile("atmos-config.json#/$defs/AIToolSettings/properties/mode")
			require.NoError(t, err)

			for _, mode := range []any{"", "allow", "Allow", "YOLO", "require_confirmation", "Require_Confirmation", " allow ", nil} {
				assert.NoError(t, compiled.Validate(mode), "mode: %#v", mode)
			}
			for _, mode := range []any{"bogus", "allowed", "yolo_mode"} {
				assert.Error(t, compiled.Validate(mode), "mode: %#v", mode)
			}
		})
	}
}
