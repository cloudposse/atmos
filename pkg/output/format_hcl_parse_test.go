package output

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	errUtils "github.com/cloudposse/atmos/errors"
)

// parseHCLAttributes parses formatter output as a Terraform .tfvars file and returns each attribute's evaluated value
// as plain Go data (via JSON), failing the test on any parse or evaluation diagnostic. Evaluation uses no variables or
// functions, exactly like Terraform loading a .tfvars file.
func parseHCLAttributes(t *testing.T, src string) map[string]any {
	t.Helper()

	file, diags := hclsyntax.ParseConfig([]byte(src), "outputs.auto.tfvars", hcl.InitialPos)
	require.Falsef(t, diags.HasErrors(), "generated HCL must parse:\n%s\n%s", src, diags.Error())

	attrs, diags := file.Body.JustAttributes()
	require.Falsef(t, diags.HasErrors(), "generated HCL must contain only attributes:\n%s\n%s", src, diags.Error())

	result := make(map[string]any, len(attrs))
	for name, attr := range attrs {
		value, diags := attr.Expr.Value(nil)
		require.Falsef(t, diags.HasErrors(), "attribute %q must evaluate without variables or functions:\n%s\n%s", name, src, diags.Error())

		raw, err := ctyjson.Marshal(value, value.Type())
		require.NoError(t, err)
		var decoded any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		result[name] = decoded
	}
	return result
}

// normalizeViaJSON returns v as it round-trips through JSON (numbers become float64), matching parseHCLAttributes.
func normalizeViaJSON(t *testing.T, v any) any {
	t.Helper()

	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

// TestFormatHCL_RoundTripsThroughHCLParser reproduces https://github.com/cloudposse/atmos/issues/3808 and its
// neighbors: every output must parse as a .tfvars file and evaluate back to exactly the original data. Map keys that
// are not HCL identifiers (for example keys with spaces or slashes, a leading digit, or the `for` keyword) must be
// quoted, and string content must be escaped for HCL rather than Go, including the `${` and `%{` template introducers.
func TestFormatHCL_RoundTripsThroughHCLParser(t *testing.T) {
	tests := []struct {
		name    string
		outputs map[string]any
	}{
		{
			name: "issue reproduction: map keys with a space and a slash",
			outputs: map[string]any{"tags": map[string]any{
				"owner team":         "platform",
				"kubernetes.io/role": "worker",
			}},
		},
		{
			name: "map keys that are not identifiers",
			outputs: map[string]any{"labels": map[string]any{
				"1st":           "leading digit",
				"a.b":           "dot",
				"a:b":           "colon",
				"with\"quote":   "quote",
				"back\\slash":   "backslash",
				"tab\there":     "tab",
				"":              "empty key",
				"café":          "non-ASCII letters",
				"✓ check":       "symbol",
				"${not.a.var}":  "template introducer in a key",
				"%{if x}y%{ }z": "directive introducer in a key",
			}},
		},
		{
			name: "map keys that are HCL keywords",
			outputs: map[string]any{"words": map[string]any{
				"for": "1", "in": "2", "if": "3", "null": "4", "true": "5", "false": "6",
			}},
		},
		{
			// A bare `for` as the first key starts a for expression (`{ for ... }`), which fails to parse.
			name:    "the for keyword as the first map key",
			outputs: map[string]any{"words": map[string]any{"for": "only key"}},
		},
		{
			name: "identifier keys stay valid",
			outputs: map[string]any{"ids": map[string]any{
				"name": "a", "my-key": "b", "under_score": "c", "Mixed99": "d",
			}},
		},
		{
			name: "nested maps and lists with unsafe keys",
			outputs: map[string]any{"cluster": map[string]any{
				"node pools": []any{
					map[string]any{"kubernetes.io/role": "worker", "count": float64(3)},
					map[string]any{"for": true, "labels": map[string]any{"team/name": "platform"}},
				},
				"empty map":  map[string]any{},
				"empty list": []any{},
			}},
		},
		{
			name: "string values with template sequences",
			// Top-level names are Terraform output names, which are always HCL identifiers.
			outputs: map[string]any{
				"interpolation":     "prefix ${var.x} suffix",
				"directive":         "a %{ if true }b%{ endif }",
				"already_escaped":   "$${literal} and %%{literal}",
				"lone_dollar":       "cost: $5 and 100%",
				"trailing_dollar":   "ends with $",
				"trailing_percent":  "ends with %",
				"skipped_null":      nil,
				"nested_with_templ": []any{"${a}", map[string]any{"k": "%{b}"}},
			},
		},
		{
			name: "string values with control and special characters",
			outputs: map[string]any{
				"newlines":  "line1\nline2\r\nline3",
				"tab":       "a\tb",
				"bell":      "a\ab",
				"vt_ff":     "a\vb\fc",
				"nul":       "a\x00b",
				"del":       "a\x7fb",
				"quotes":    `say "hi"`,
				"backslash": `C:\path\to\file`,
				"unicode":   "café ✓ 日本語 🚀",
			},
		},
		{
			name: "scalars",
			outputs: map[string]any{
				"int": float64(42), "float": float64(3.14), "negative": float64(-7), "bool": true, "string": "plain",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, err := FormatOutputs(tt.outputs, FormatHCL)
			require.NoError(t, err)

			got := parseHCLAttributes(t, src)

			// Null outputs are skipped by the formatter.
			want := map[string]any{}
			for key, value := range tt.outputs {
				if value != nil {
					want[key] = normalizeViaJSON(t, value)
				}
			}
			assert.Equal(t, want, got, "generated HCL:\n%s", src)
		})
	}
}

// TestFormatSingleValueHCL_RoundTripsThroughHCLParser covers the single-output path
// (`atmos terraform output <component> <output> --format=hcl`).
func TestFormatSingleValueHCL_RoundTripsThroughHCLParser(t *testing.T) {
	value := map[string]any{
		"owner team":         "platform",
		"kubernetes.io/role": "worker",
		"for":                "${not interpolated}",
	}

	src, err := FormatSingleValue("tags", value, FormatHCL)
	require.NoError(t, err)

	got := parseHCLAttributes(t, src)
	assert.Equal(t, map[string]any{"tags": normalizeViaJSON(t, value)}, got, "generated HCL:\n%s", src)
}

// TestFormatHCL_IdentifierKeysUnchanged pins that keys HCL already accepts as identifiers keep the existing unquoted
// output, so only keys that previously produced invalid HCL change.
func TestFormatHCL_IdentifierKeysUnchanged(t *testing.T) {
	src, err := FormatOutputs(map[string]any{"tags": map[string]any{"name": "x", "my-key": "y"}}, FormatHCL)
	require.NoError(t, err)
	assert.Equal(t, "tags = {\n    my-key = \"y\"\n    name = \"x\"\n  }\n", src)
}

// TestHCLObjectKey pins the key quoting rule.
func TestHCLObjectKey(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{"name", "name"},
		{"my-key", "my-key"},
		{"_private", "_private"},
		{"owner team", `"owner team"`},
		{"kubernetes.io/role", `"kubernetes.io/role"`},
		{"1st", `"1st"`},
		{"", `""`},
		{"for", `"for"`},
		{"in", `"in"`},
		{"if", `"if"`},
		{"null", `"null"`},
		{"true", `"true"`},
		{"false", `"false"`},
		{"${x}", `"$${x}"`},
		{"%{x}", `"%%{x}"`},
		{`a"b`, `"a\"b"`},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			assert.Equal(t, tt.want, hclObjectKey(tt.key))
		})
	}
}

// TestQuoteHCLString pins HCL (not Go) string escaping.
func TestQuoteHCLString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello", `"hello"`},
		{"quote and backslash", `a"b\c`, `"a\"b\\c"`},
		{"newline tab carriage return", "a\nb\tc\rd", `"a\nb\tc\rd"`},
		{"interpolation", "${var.x}", `"$${var.x}"`},
		{"directive", "%{ if x }", `"%%{ if x }"`},
		{"lone dollar and percent", "$5 and 100%", `"$5 and 100%"`},
		{"control character", "a\ab", `"a\u0007b"`},
		{"non-ASCII kept as-is", "café ✓", `"café ✓"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, quoteHCLString(tt.in))
		})
	}
}

// TestFormatHCL_InvalidTopLevelNamesAreRejected covers top-level attribute names, which HCL cannot quote. With
// --flatten, nested map keys become part of the top-level name (`tags` + `owner team` -> `tags_owner team`), so the
// formatter must reject the name with a clear error instead of writing a file that does not parse.
func TestFormatHCL_InvalidTopLevelNamesAreRejected(t *testing.T) {
	outputs := map[string]any{"tags": map[string]any{"owner team": "platform", "name": "app"}}

	t.Run("flatten produces a name that is not an identifier", func(t *testing.T) {
		_, err := FormatOutputsWithOptions(outputs, FormatHCL, FormatOptions{Flatten: true})
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrHCLInvalidAttributeName)
		assert.Contains(t, err.Error(), "tags_owner team")
	})

	t.Run("flatten with identifier keys still writes valid HCL", func(t *testing.T) {
		src, err := FormatOutputsWithOptions(map[string]any{"tags": map[string]any{"name": "app", "env": "dev"}}, FormatHCL, FormatOptions{Flatten: true})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"tags_env": "dev", "tags_name": "app"}, parseHCLAttributes(t, src))
	})

	t.Run("without flatten the nested keys are quoted and the file parses", func(t *testing.T) {
		src, err := FormatOutputsWithOptions(outputs, FormatHCL, FormatOptions{})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"tags": normalizeViaJSON(t, outputs["tags"])}, parseHCLAttributes(t, src))
	})

	t.Run("uppercase keeps identifier names valid", func(t *testing.T) {
		src, err := FormatOutputsWithOptions(map[string]any{"vpc_id": "vpc-123"}, FormatHCL, FormatOptions{Uppercase: true})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"VPC_ID": "vpc-123"}, parseHCLAttributes(t, src))
	})

	t.Run("a null value with an invalid name is skipped, not rejected", func(t *testing.T) {
		src, err := FormatOutputs(map[string]any{"bad name": nil, "ok": "v"}, FormatHCL)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"ok": "v"}, parseHCLAttributes(t, src))
	})

	t.Run("single value with an invalid name", func(t *testing.T) {
		_, err := FormatSingleValue("bad name", "v", FormatHCL)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrHCLInvalidAttributeName)
	})

	t.Run("a keyword is a valid top-level attribute name", func(t *testing.T) {
		src, err := FormatOutputs(map[string]any{"for": "v"}, FormatHCL)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"for": "v"}, parseHCLAttributes(t, src))
	})
}
