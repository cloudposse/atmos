package datafetcher

import "testing"

func TestStackSchemasComponentVariableLayers(t *testing.T) {
	for schemaName, schema := range map[string][]byte{
		"manifest":     loadEmbeddedSchemaBytes(t),
		"stack-config": loadStackConfigSchemaBytes(t),
	} {
		for _, kind := range []string{"terraform", "packer"} {
			t.Run(schemaName+"/"+kind, func(t *testing.T) {
				manifest := func(vars any) map[string]any {
					return map[string]any{"components": map[string]any{
						kind: map[string]any{"example": map[string]any{"vars": vars}},
					}}
				}
				defaults := map[string]any{"region": "us-east-1"}
				assertSchemaValid(t, schema, manifest(defaults))
				assertSchemaValid(t, schema, manifest([]any{defaults, "!include vars/dev.tfvars"}))
				assertSchemaInvalid(t, schema, manifest([]any{defaults, "vars/dev.tfvars"}))
				assertSchemaInvalid(t, schema, map[string]any{kind: map[string]any{"vars": []any{defaults}}})
			})
		}
	}
}
