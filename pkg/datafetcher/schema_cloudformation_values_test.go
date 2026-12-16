package datafetcher

import (
	"bytes"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/require"
)

// compileSchemaBytes compiles a schema copy with the library and draft `atmos validate stacks` uses.
func compileSchemaBytes(t *testing.T, data []byte) *jsonschema.Schema {
	t.Helper()

	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft2020
	require.NoError(t, compiler.AddResource("schema.json", bytes.NewReader(data)))
	schema, err := compiler.Compile("schema.json")
	require.NoError(t, err, "schema must compile")
	return schema
}

// cloudFormationValueSchemas returns every maintained schema copy, compiled.
func cloudFormationValueSchemas(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()

	return map[string]*jsonschema.Schema{
		"manifest":     compileSchemaBytes(t, loadEmbeddedSchemaBytes(t)),
		"stack-config": compileSchemaBytes(t, loadStackConfigSchemaBytes(t)),
		"fixture":      compileSchemaBytes(t, loadFixtureSchemaBytes(t)),
	}
}

// assertManifestVerdict validates a manifest and checks the expected verdict.
func assertManifestVerdict(t *testing.T, schema *jsonschema.Schema, manifest map[string]any, valid bool) {
	t.Helper()

	err := validateManifest(t, schema, manifest)
	if valid {
		require.NoError(t, err)
		return
	}
	require.Error(t, err)
}

// TestSchemaCloudFormationTimeout checks every CloudFormation timeout location accepts positive
// durations in the documented forms and rejects zero, negative, and unparsable values.
func TestSchemaCloudFormationTimeout(t *testing.T) {
	tests := []struct {
		name  string
		value any
		valid bool
	}{
		{name: "seconds number", value: 90, valid: true},
		{name: "fractional seconds number", value: 0.5, valid: true},
		{name: "bare seconds string", value: "90", valid: true},
		{name: "scientific notation seconds", value: "1e3", valid: true},
		{name: "go duration", value: "1h30m", valid: true},
		{name: "go duration with sub-second unit", value: "1500ms", valid: true},
		{name: "fractional go duration", value: "1.5h", valid: true},
		{name: "days", value: "2d", valid: true},
		{name: "days and hours", value: "1d12h", valid: true},
		{name: "keyword", value: "daily", valid: true},
		{name: "keyword is case-insensitive", value: "Hourly", valid: true},
		{name: "iso8601", value: "PT15M", valid: true},
		{name: "iso8601 lowercase", value: "p1dt12h", valid: true},
		{name: "go template", value: "{{ .vars.timeout }}", valid: true},
		{name: "yaml function", value: "!env CFN_TIMEOUT", valid: true},
		{name: "zero number", value: 0},
		{name: "negative number", value: -5},
		{name: "zero string", value: "0"},
		{name: "zero duration", value: "0s"},
		{name: "zero days", value: "0d0h"},
		{name: "negative duration", value: "-1m"},
		{name: "negative scientific notation", value: "-1e3"},
		{name: "unparsable", value: "abc"},
		{name: "unknown unit", value: "5x"},
		{name: "empty", value: ""},
		{name: "boolean", value: true},
	}
	for name, schema := range cloudFormationValueSchemas(t) {
		t.Run(name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					// Stack default, component-type default, component, and deprecated-style settings locations.
					assertManifestVerdict(t, schema, map[string]any{"timeout": tt.value}, tt.valid)
					assertManifestVerdict(t, schema, map[string]any{"aws/cloudformation": map[string]any{"timeout": tt.value}}, tt.valid)
					assertManifestVerdict(t, schema, cloudFormationComponent(map[string]any{"path": "t.yaml", "timeout": tt.value}), tt.valid)
				})
			}
		})
	}
}

// TestSchemaCloudFormationTags checks stack tags accept scalar values and YAML functions such as
// !labels, and still reject nested values and plain strings.
func TestSchemaCloudFormationTags(t *testing.T) {
	tests := []struct {
		name  string
		tags  any
		valid bool
	}{
		{name: "string values", tags: map[string]any{"Team": "platform"}, valid: true},
		{name: "number and boolean values", tags: map[string]any{"Count": 3, "Enabled": true}, valid: true},
		{name: "labels function", tags: "!labels", valid: true},
		{name: "include function", tags: "!include tags.yaml", valid: true},
		{name: "nested map value", tags: map[string]any{"Team": map[string]any{"name": "x"}}},
		{name: "list value", tags: map[string]any{"Team": []any{"x"}}},
		{name: "aws cli list form", tags: []any{map[string]any{"Key": "Team", "Value": "platform"}}},
		{name: "plain string", tags: "Team=platform"},
	}
	for name, schema := range cloudFormationValueSchemas(t) {
		t.Run(name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					assertManifestVerdict(t, schema, cloudFormationComponent(map[string]any{"path": "t.yaml", "tags": tt.tags}), tt.valid)
				})
			}
		})
	}
}

// TestSchemaPartialOverrides checks that a manifest may override part of an inherited source or
// provision target without repeating source.uri or the target kind. The merged configuration is
// validated at runtime: a source without uri is treated as no source, and a target without a kind
// fails with a clear error when it is used.
func TestSchemaPartialOverrides(t *testing.T) {
	for name, schema := range cloudFormationValueSchemas(t) {
		t.Run(name, func(t *testing.T) {
			partialSource := map[string]any{"path": "t.yaml", "source": map[string]any{"version": "v2"}}
			assertManifestVerdict(t, schema, cloudFormationComponent(partialSource), true)
			if name != "stack-config" {
				// The source definition is shared by every component type in the manifest schema copies.
				assertManifestVerdict(t, schema, map[string]any{"components": map[string]any{"terraform": map[string]any{
					"vpc": map[string]any{"source": map[string]any{"version": "v2"}},
				}}}, true)
			}

			partialTarget := map[string]any{"path": "t.yaml", "provision": map[string]any{"targets": map[string]any{
				"artifacts": map[string]any{"region": "us-east-1"},
			}}}
			assertManifestVerdict(t, schema, cloudFormationComponent(partialTarget), true)

			// Wrong types are still rejected. The stack-config copy models source as an open map.
			if name != "stack-config" {
				assertManifestVerdict(t, schema, cloudFormationComponent(map[string]any{"path": "t.yaml", "source": map[string]any{"uri": 42}}), false)
			}
			assertManifestVerdict(t, schema, cloudFormationComponent(map[string]any{"path": "t.yaml", "provision": map[string]any{"targets": map[string]any{
				"artifacts": map[string]any{"kind": 42},
			}}}), false)
		})
	}
}
