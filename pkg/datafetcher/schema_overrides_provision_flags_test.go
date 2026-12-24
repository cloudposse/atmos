package datafetcher

import (
	"testing"
)

// overridesManifest wraps an overrides section in a Terraform-scoped stack manifest.
func overridesManifest(overrides map[string]any) map[string]any {
	return map[string]any{
		"terraform": map[string]any{
			"overrides": overrides,
		},
		"components": map[string]any{
			"terraform": map[string]any{
				"vpc": map[string]any{},
			},
		},
	}
}

// TestManifestSchema_OverridesProvision verifies that every schema copy accepts
// `overrides.provision`, which stack processing merges into components, and still rejects a
// provision value, or a Terraform state `backend` provision value, of the wrong type.
func TestManifestSchema_OverridesProvision(t *testing.T) {
	schemas := map[string][]byte{
		"embedded":     loadEmbeddedSchemaBytes(t),
		"stack-config": loadStackConfigSchemaBytes(t),
		"fixture":      loadFixtureSchemaBytes(t),
	}

	for schemaName, schemaData := range schemas {
		t.Run(schemaName+"/accepts provision", func(t *testing.T) {
			assertSchemaValid(t, schemaData, overridesManifest(map[string]any{
				"provision": map[string]any{
					"workdir": map[string]any{"enabled": true},
				},
			}))
		})

		t.Run(schemaName+"/accepts provision at the global scope", func(t *testing.T) {
			assertSchemaValid(t, schemaData, map[string]any{
				"overrides": map[string]any{
					"provision": map[string]any{
						"workdir": map[string]any{"enabled": true},
					},
				},
			})
		})

		t.Run(schemaName+"/rejects a non-object provision", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, overridesManifest(map[string]any{"provision": 5}))
		})

		t.Run(schemaName+"/accepts a backend object", func(t *testing.T) {
			assertSchemaValid(t, schemaData, overridesManifest(map[string]any{
				"provision": map[string]any{
					"backend": map[string]any{"enabled": true},
				},
			}))
		})

		t.Run(schemaName+"/rejects a non-object backend", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, overridesManifest(map[string]any{
				"provision": map[string]any{"backend": 5},
			}))
		})
	}
}

// TestManifestSchema_OverridesFlags verifies that the schema copies that model Terraform
// execution flags accept `terraform.overrides.flags`, which stack processing merges into
// Terraform components, and validate its fields.
func TestManifestSchema_OverridesFlags(t *testing.T) {
	schemas := map[string][]byte{
		"embedded":     loadEmbeddedSchemaBytes(t),
		"stack-config": loadStackConfigSchemaBytes(t),
	}

	for schemaName, schemaData := range schemas {
		t.Run(schemaName+"/accepts flags", func(t *testing.T) {
			assertSchemaValid(t, schemaData, overridesManifest(map[string]any{
				"flags": map[string]any{
					"lock_timeout": "5m",
					"parallelism":  20,
				},
			}))
		})

		t.Run(schemaName+"/rejects an unknown flag", func(t *testing.T) {
			assertSchemaInvalid(t, schemaData, overridesManifest(map[string]any{
				"flags": map[string]any{"not_a_flag": true},
			}))
		})
	}
}
