package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

func TestTemplateIncludedVariableNumbers(t *testing.T) {
	for _, tc := range []struct{ file, content string }{
		{"inputs.tfvars.json", `{"x":1.0,"list":[1.2500],"wide":0.1234567890123456789012}`},
		{"inputs.tfvars", "x = 1.0\nlist = [1.25]\nwide = 0.1234567890123456789012\n"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.content), 0o600))
			config := &schema.AtmosConfiguration{}
			config.Templates.Settings.Enabled = true
			config.Templates.Settings.Gomplate.Enabled = true
			input, err := u.UnmarshalYAMLFromFile[map[string]any](config, "vars: !include ./"+tc.file+"\n", filepath.Join(dir, "stack.yaml"))
			require.NoError(t, err)
			vars := input["vars"].(map[string]any)
			require.IsType(t, scalar.Number(""), vars["wide"])
			const source = "x: {{ math.Add .vars.x 1 }}\ny: {{ math.Mul (index .vars.list 0) 2 }}\n"
			got, err := ProcessTmplWithDatasources(config, nil, schema.Settings{}, "test", source, input, false)
			require.NoError(t, err)
			require.Equal(t, "x: 2\ny: 2.5\n", got)
			_, err = ProcessTmpl(config, "test", "{{ math.Add .vars.wide 1 }}", input, false)
			require.Error(t, err)
			if tc.file == "inputs.tfvars.json" {
				require.Equal(t, scalar.Number("1.0"), vars["x"])
				require.Equal(t, scalar.Number("1.2500"), vars["list"].([]any)[0])
			}
		})
	}
}

func TestTemplatePreservedIntegerRange(t *testing.T) {
	data := map[string]any{"n": scalar.Number("9007199254740993.0"), "wide": scalar.Number("18446744073709551617")}
	got, err := ProcessTmpl(nil, "test", "{{ math.Add .n 1 }}", data, false)
	require.NoError(t, err)
	require.Equal(t, "9007199254740994", got)
	_, err = ProcessTmpl(nil, "test", "{{ math.Add .wide 1 }}", data, false)
	require.Error(t, err)
	require.Equal(t, data, templateData(data, false))
}

func TestTemplateCheckedArithmetic(t *testing.T) {
	data := map[string]any{
		"x": scalar.Number("9007199254740993.0"), "zero": scalar.Number("0.0"),
		"max": scalar.Number("9223372036854775807.0"), "min": scalar.Number("-9223372036854775808.0"),
		"exact": scalar.Number("9007199254740992.0"),
	}
	for _, expression := range []string{"math.Add .x .zero", "math.Sub .zero .x", "math.Mul .x 1.0"} {
		_, err := ProcessTmpl(nil, "test", "{{ "+expression+" }}", data, false)
		require.ErrorContains(t, err, "lose precision")
	}
	for _, expression := range []string{"math.Add .max 1", "math.Sub .min 1", "math.Mul .max 2", "math.Mul .min -1", "math.Add .max 1 -1"} {
		_, err := ProcessTmpl(nil, "test", "{{ "+expression+" }}", data, false)
		require.ErrorContains(t, err, "integer arithmetic overflow")
	}
	got, err := ProcessTmpl(nil, "test", "{{ math.Sub .x 1 }} {{ math.Mul .x 2 }} {{ math.Add .exact .zero | printf \"%.0f\" }}", data, false)
	require.NoError(t, err)
	require.Equal(t, "9007199254740992 18014398509481986 9007199254740992", got)
}
