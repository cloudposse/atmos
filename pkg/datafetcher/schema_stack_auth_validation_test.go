package datafetcher

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manifestSchemaURL is the embedded Atmos stack manifest schema.
const manifestSchemaURL = "atmos://schema/atmos/manifest/1.0"

// authSectionDefinitions are the component-type section definitions (for example `terraform:` and
// `helmfile:`) whose `auth` the stack processor merges into every component of that type. Each one
// must model `auth`, otherwise `atmos validate stacks` rejects a manifest that `describe stacks` and
// `terraform plan` accept (see internal/exec/stack_processor_process_stacks.go).
var authSectionDefinitions = []string{
	"terraform",
	"helmfile",
	"packer",
	"ansible",
	"kubernetes",
	"helm",
	"aws_cloudformation",
}

// authComponentManifestDefinitions are the component manifest definitions whose component-level
// `auth` is merged with the global auth config before a command runs. Each one must model `auth`
// through component_auth so a malformed block is reported instead of silently accepted.
var authComponentManifestDefinitions = []string{
	"terraform_component_manifest",
	"helmfile_component_manifest",
	"packer_component_manifest",
	"ansible_component_manifest",
	"kubernetes_component_manifest",
	"helm_component_manifest",
	"aws_cloudformation_component_manifest",
	"container_component_manifest",
	"emulator_component_manifest",
}

// compileManifestSchema compiles the embedded manifest schema with the same library and draft
// that `atmos validate stacks` uses (santhosh-tekuri/jsonschema, Draft 2020-12), so these tests
// reproduce the CLI's verdict rather than a different validator's.
func compileManifestSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()

	data, err := (&atmosFetcher{}).FetchData(manifestSchemaURL)
	require.NoError(t, err, "failed to fetch embedded manifest schema")

	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft2020
	require.NoError(t, compiler.AddResource("manifest.json", bytes.NewReader(data)))

	schema, err := compiler.Compile("manifest.json")
	require.NoError(t, err, "embedded manifest schema must compile")
	return schema
}

// validateManifest round-trips the manifest through JSON (the shape the stack processor validates)
// and returns the validation error, if any.
func validateManifest(t *testing.T, schema *jsonschema.Schema, manifest map[string]any) error {
	t.Helper()

	raw, err := json.Marshal(manifest)
	require.NoError(t, err)

	var doc any
	require.NoError(t, json.Unmarshal(raw, &doc))
	return schema.Validate(doc)
}

// stackDefaultIdentityAuth is a stack- or section-level auth block that names the default
// identity for every component it applies to — the use case from the issue.
func stackDefaultIdentityAuth() map[string]any {
	return map[string]any{
		"identities": map[string]any{
			"prod-admin": map[string]any{
				"default": true,
			},
		},
	}
}

// TestManifestSchema_SectionDefinitionsModelAuth verifies every component-type section the stack
// processor reads `auth` from references the shared component_auth definition, and that the
// manifest root does too.
func TestManifestSchema_SectionDefinitionsModelAuth(t *testing.T) {
	data, err := (&atmosFetcher{}).FetchData(manifestSchemaURL)
	require.NoError(t, err)

	var schemaMap map[string]any
	require.NoError(t, json.Unmarshal(data, &schemaMap))

	topLevel, ok := schemaMap["properties"].(map[string]any)
	require.True(t, ok, "manifest schema should have top-level properties")
	topLevelAuth, ok := topLevel["auth"].(map[string]any)
	require.True(t, ok, "manifest schema should model a top-level 'auth' property")
	assert.Equal(t, "#/definitions/component_auth", topLevelAuth["$ref"])

	definitions, ok := schemaMap["definitions"].(map[string]any)
	require.True(t, ok, "manifest schema should have definitions")

	for _, name := range append(append([]string{}, authSectionDefinitions...), authComponentManifestDefinitions...) {
		t.Run(name, func(t *testing.T) {
			definition, ok := definitions[name].(map[string]any)
			require.Truef(t, ok, "manifest schema should have a %q definition", name)

			props := objectVariantProperties(t, definition)
			auth, ok := props["auth"].(map[string]any)
			require.Truef(t, ok, "%q should model an 'auth' property", name)
			assert.Equal(t, "#/definitions/component_auth", auth["$ref"])
		})
	}

	// The ansible section and the ansible components are wired into the manifest root and the
	// components section, like every other built-in component type.
	ansibleSection, ok := topLevel["ansible"].(map[string]any)
	require.True(t, ok, "manifest schema should model a top-level 'ansible' section")
	assert.Equal(t, "#/definitions/ansible", ansibleSection["$ref"])

	components, ok := definitions["components"].(map[string]any)
	require.True(t, ok, "manifest schema should have a components definition")
	ansibleComponents, ok := objectVariantProperties(t, components)["ansible"].(map[string]any)
	require.True(t, ok, "components should model an 'ansible' component type")
	assert.Equal(t, "#/definitions/ansible_components", ansibleComponents["$ref"])
}

// objectVariantProperties returns the `properties` of a definition's object branch. Section
// definitions are a oneOf of an `!include` string and an object.
func objectVariantProperties(t *testing.T, definition map[string]any) map[string]any {
	t.Helper()

	if props, ok := definition["properties"].(map[string]any); ok {
		return props
	}

	oneOf, ok := definition["oneOf"].([]any)
	require.True(t, ok, "definition should have properties or a oneOf")
	for _, branch := range oneOf {
		variant, ok := branch.(map[string]any)
		if !ok || variant["type"] != "object" {
			continue
		}
		props, ok := variant["properties"].(map[string]any)
		require.True(t, ok, "object variant should have properties")
		return props
	}

	require.FailNow(t, "definition has no object variant")
	return nil
}

// TestManifestSchema_StackAndSectionLevelAuth validates stack-level and component-type-level
// `auth` against the embedded schema the way `atmos validate stacks` does. Before the fix every
// section case failed with "additionalProperties 'auth' not allowed".
func TestManifestSchema_StackAndSectionLevelAuth(t *testing.T) {
	schema := compileManifestSchema(t)

	valid := []struct {
		name     string
		manifest map[string]any
	}{
		{name: "top-level auth", manifest: map[string]any{"auth": stackDefaultIdentityAuth()}},
		{name: "terraform auth", manifest: map[string]any{"terraform": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{name: "helmfile auth", manifest: map[string]any{"helmfile": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{name: "packer auth", manifest: map[string]any{"packer": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{name: "kubernetes auth", manifest: map[string]any{"kubernetes": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{name: "helm auth", manifest: map[string]any{"helm": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{name: "aws/cloudformation auth", manifest: map[string]any{"aws/cloudformation": map[string]any{"auth": stackDefaultIdentityAuth()}}},
		{
			name: "stack, section and component auth together",
			manifest: map[string]any{
				"auth": map[string]any{
					"identities": map[string]any{
						"org-admin": map[string]any{"default": true},
					},
				},
				"terraform": map[string]any{
					"vars": map[string]any{"stage": "prod"},
					"auth": stackDefaultIdentityAuth(),
				},
				"components": map[string]any{
					"terraform": map[string]any{
						"vpc": map[string]any{
							"auth": map[string]any{
								"identities": map[string]any{
									"network-admin": map[string]any{"default": true},
								},
							},
						},
					},
				},
			},
		},
		{name: "section auth from an include", manifest: map[string]any{"terraform": map[string]any{"auth": "!include catalog/auth/prod.yaml"}}},
		{name: "section auth unset", manifest: map[string]any{"helmfile": map[string]any{"auth": "!unset"}}},
		{name: "section auth with providers and realm", manifest: map[string]any{"packer": map[string]any{"auth": map[string]any{
			"realm":      "prod",
			"providers":  map[string]any{"sso": map[string]any{"kind": "aws/iam-identity-center"}},
			"identities": map[string]any{"builder": map[string]any{"kind": "aws/permission-set", "default": true}},
		}}}},
	}

	for _, tt := range valid {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			assert.NoError(t, validateManifest(t, schema, tt.manifest))
		})
	}

	invalid := []struct {
		name     string
		manifest map[string]any
		contains string
	}{
		{
			name:     "non-object top-level auth",
			manifest: map[string]any{"auth": 5},
			contains: "auth",
		},
		{
			name:     "non-object section auth",
			manifest: map[string]any{"terraform": map[string]any{"auth": []any{"prod-admin"}}},
			contains: "auth",
		},
		{
			name: "section auth identity with a non-boolean required",
			manifest: map[string]any{"kubernetes": map[string]any{"auth": map[string]any{
				"identities": map[string]any{"deployer": map[string]any{"kind": "aws/assume-role", "required": "yes"}},
			}}},
			contains: "required",
		},
		{
			// Negative guard: adding `auth` must not open the section to arbitrary keys.
			name:     "unknown key in a section",
			manifest: map[string]any{"terraform": map[string]any{"bogus": true}},
			contains: "bogus",
		},
	}

	for _, tt := range invalid {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			err := validateManifest(t, schema, tt.manifest)
			require.Error(t, err)

			var validationErr *jsonschema.ValidationError
			require.ErrorAs(t, err, &validationErr)
			assert.Truef(t, strings.Contains(validationErr.GoString(), tt.contains),
				"expected validation error to mention %q, got:\n%s", tt.contains, validationErr.GoString())
		})
	}
}

// TestManifestSchema_AnsibleSectionAndComponents validates the `ansible` component-type section and
// `components.ansible` against the embedded schema. Both were unmodeled before, so any content —
// including malformed `auth` — was accepted without validation.
func TestManifestSchema_AnsibleSectionAndComponents(t *testing.T) {
	schema := compileManifestSchema(t)

	valid := []struct {
		name     string
		manifest map[string]any
	}{
		{
			name: "ansible section with every supported key",
			manifest: map[string]any{"ansible": map[string]any{
				"vars":         map[string]any{"region": "us-east-2"},
				"env":          map[string]any{"ANSIBLE_STDOUT_CALLBACK": "yaml"},
				"settings":     map[string]any{"ansible": map[string]any{"inventory": "inventory.ini"}},
				"command":      "ansible-playbook",
				"dependencies": map[string]any{"components": []any{map[string]any{"component": "vpc"}}},
				"auth":         stackDefaultIdentityAuth(),
			}},
		},
		{
			name: "ansible components (examples/demo-ansible catalog)",
			manifest: map[string]any{"components": map[string]any{"ansible": map[string]any{
				"hello-world": map[string]any{
					"vars": map[string]any{"app_name": "my-app", "app_version": "1.0.0", "app_port": 8080},
					"settings": map[string]any{"ansible": map[string]any{
						"playbook":  "site.yml",
						"inventory": "inventory.ini",
					}},
				},
			}}},
		},
		{
			name: "ansible component with metadata, auth and secrets",
			manifest: map[string]any{"components": map[string]any{"ansible": map[string]any{
				"webserver": map[string]any{
					"metadata": map[string]any{"component": "web", "inherits": []any{"webserver-defaults"}},
					"auth":     stackDefaultIdentityAuth(),
					"secrets":  map[string]any{"vars": map[string]any{"DB_PASSWORD": map[string]any{"store": "ssm"}}},
				},
			}}},
		},
		{name: "ansible section from an include", manifest: map[string]any{"ansible": "!include catalog/ansible/defaults.yaml"}},
	}

	for _, tt := range valid {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			assert.NoError(t, validateManifest(t, schema, tt.manifest))
		})
	}

	invalid := []struct {
		name     string
		manifest map[string]any
		contains string
	}{
		{
			name:     "unknown key in the ansible section",
			manifest: map[string]any{"ansible": map[string]any{"bogus": true}},
			contains: "bogus",
		},
		{
			name:     "unknown key in an ansible component",
			manifest: map[string]any{"components": map[string]any{"ansible": map[string]any{"web": map[string]any{"bogus": true}}}},
			contains: "bogus",
		},
		{
			name: "ansible section auth with a non-boolean default",
			manifest: map[string]any{"ansible": map[string]any{"auth": map[string]any{
				"identities": map[string]any{"deployer": map[string]any{"default": "yes"}},
			}}},
			contains: "default",
		},
		{
			name:     "non-object ansible component",
			manifest: map[string]any{"components": map[string]any{"ansible": map[string]any{"web": 42}}},
			contains: "web",
		},
	}

	for _, tt := range invalid {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			assertSchemaRejects(t, validateManifest(t, schema, tt.manifest), tt.contains)
		})
	}
}

// TestManifestSchema_ContainerAndEmulatorComponentAuth validates component-level `auth` on container
// and emulator components. Their manifests allow additional properties, so before `auth` was
// modeled a malformed block was accepted silently even though it is merged into the command's
// auth config.
func TestManifestSchema_ContainerAndEmulatorComponentAuth(t *testing.T) {
	schema := compileManifestSchema(t)

	for _, componentType := range []string{"container", "emulator"} {
		t.Run(componentType, func(t *testing.T) {
			component := func(auth any) map[string]any {
				return map[string]any{"components": map[string]any{componentType: map[string]any{
					"local": map[string]any{"auth": auth},
				}}}
			}

			assert.NoError(t, validateManifest(t, schema, component(stackDefaultIdentityAuth())), "a valid auth block must be accepted")
			assert.NoError(t, validateManifest(t, schema, component("!include catalog/auth/local.yaml")), "an included auth block must be accepted")

			assertSchemaRejects(t, validateManifest(t, schema, component(map[string]any{"require_identity": "yes"})), "require_identity")
			assertSchemaRejects(t, validateManifest(t, schema, component([]any{"local-admin"})), "auth")
		})
	}
}

// assertSchemaRejects asserts that validation failed with a schema validation error mentioning want.
func assertSchemaRejects(t *testing.T, err error, want string) {
	t.Helper()

	require.Error(t, err)
	var validationErr *jsonschema.ValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Truef(t, strings.Contains(validationErr.GoString(), want),
		"expected validation error to mention %q, got:\n%s", want, validationErr.GoString())
}
