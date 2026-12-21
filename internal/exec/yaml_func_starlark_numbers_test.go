package exec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

func TestStarlarkIncludedVariableNumbers(t *testing.T) {
	for _, tc := range []struct{ file, content string }{
		{"inputs.tfvars.json", `{"x":1.0,"big":18446744073709551617}`},
		{"inputs.tfvars", "x = 1.0\nbig = 18446744073709551617\n"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.content), 0o600))
			config := &schema.AtmosConfiguration{}
			source := "vars: !include ./" + tc.file + "\nsettings:\n  result: !starlark |\n    return [ctx.vars['x'] + 1, ctx.vars['big'] % 10]\n"
			input, err := u.UnmarshalYAMLFromFile[map[string]any](config, source, filepath.Join(dir, "stack.yaml"))
			require.NoError(t, err)
			vars := input["vars"].(map[string]any)
			require.IsType(t, scalar.Number(""), vars["big"])
			before, err := json.Marshal(vars)
			require.NoError(t, err)
			info := &schema.ConfigAndStacksInfo{Component: "api", ComponentType: "terraform", ComponentSection: input}
			result, err := ProcessCustomYamlTags(config, explicitYAMLFunctionsForTest(input), "dev", nil, info)
			require.NoError(t, err)
			numbers := result["settings"].(map[string]any)["result"].([]any)
			require.EqualValues(t, 2, numbers[0])
			require.Equal(t, int64(7), numbers[1])
			after, err := json.Marshal(result["vars"])
			require.NoError(t, err)
			require.Equal(t, string(before), string(after))
		})
	}
}
