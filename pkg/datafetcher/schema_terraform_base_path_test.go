package datafetcher

import "testing"

func TestManifestSchema_TerraformComponentsBasePath(t *testing.T) {
	// loadWebsiteSchemaBytes omitted: byte-identical to loadEmbeddedSchemaBytes.
	schemas := map[string][]byte{
		"embedded":     loadEmbeddedSchemaBytes(t),
		"fixture":      loadFixtureSchemaBytes(t),
		"stack-config": loadStackConfigSchemaBytes(t),
	}

	manifest := func(components map[string]any) map[string]any {
		return map[string]any{"components": map[string]any{"terraform": components}}
	}
	vpc := map[string]any{"vars": map[string]any{"name": "vpc"}}

	for schemaName, schemaData := range schemas {
		t.Run(schemaName+"/string selects the stack base path", func(t *testing.T) {
			assertSchemaValid(t, schemaData, manifest(map[string]any{"base_path": "components/terraform/prod", "vpc": vpc}))
		})
		t.Run(schemaName+"/map is a component named base_path", func(t *testing.T) {
			assertSchemaValid(t, schemaData, manifest(map[string]any{"base_path": vpc}))
		})
		t.Run(schemaName+"/similar component names are components", func(t *testing.T) {
			assertSchemaValid(t, schemaData, manifest(map[string]any{"base_paths": vpc, "base_pat": vpc, "abase_path": vpc}))
		})
		t.Run(schemaName+"/similar component names must be maps", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, manifest(map[string]any{"base_paths": "components/terraform/prod"}))
		})
		t.Run(schemaName+"/empty string is rejected", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, manifest(map[string]any{"base_path": ""}))
		})
		t.Run(schemaName+"/other types are rejected", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, manifest(map[string]any{"base_path": 42}))
		})
	}
}
