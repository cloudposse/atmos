package exec

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// authDefaults returns the sorted names of the identities marked `default: true` in a component's auth section.
func authDefaults(t *testing.T, component map[string]any) []string {
	t.Helper()

	authSection, ok := component[cfg.AuthSectionName].(map[string]any)
	require.True(t, ok, "component should have an auth section")
	identities, ok := authSection["identities"].(map[string]any)
	require.True(t, ok, "auth section should have identities")

	defaults := []string{}
	for name, raw := range identities {
		if entry, ok := raw.(map[string]any); ok && entry["default"] == true {
			defaults = append(defaults, name)
		}
	}
	sort.Strings(defaults)
	return defaults
}

// identityAuth builds an auth block with the given identities; each value is the identity's `default` marker, or nil
// to omit the marker.
func identityAuth(identities map[string]any) map[string]any {
	out := map[string]any{}
	for name, def := range identities {
		entry := map[string]any{"kind": "aws/user"}
		if def != nil {
			entry["default"] = def
		}
		out[name] = entry
	}
	return map[string]any{"identities": out}
}

// TestResolveCustomComponentInheritance_AuthDefaults verifies that custom-type inheritance (used by container and
// emulator components) applies the same "more specific default wins" rule as the built-in component types: a child
// that declares its own `default: true` identity supersedes the default inherited from its base.
func TestResolveCustomComponentInheritance_AuthDefaults(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	tests := []struct {
		name         string
		components   map[string]any
		component    string
		wantDefaults []string
	}{
		{
			name: "child default supersedes the base default",
			components: map[string]any{
				"base":  map[string]any{"auth": identityAuth(map[string]any{"base-admin": true})},
				"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": identityAuth(map[string]any{"child-admin": true})},
			},
			component:    "child",
			wantDefaults: []string{"child-admin"},
		},
		{
			name: "child without its own default keeps the inherited default",
			components: map[string]any{
				"base":  map[string]any{"auth": identityAuth(map[string]any{"base-admin": true})},
				"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": identityAuth(map[string]any{"extra": nil})},
			},
			component:    "child",
			wantDefaults: []string{"base-admin"},
		},
		{
			name: "child without auth keeps the inherited default",
			components: map[string]any{
				"base":  map[string]any{"auth": identityAuth(map[string]any{"base-admin": true})},
				"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}},
			},
			component:    "child",
			wantDefaults: []string{"base-admin"},
		},
		{
			name: "child marking the inherited identity as default keeps a single default",
			components: map[string]any{
				"base":  map[string]any{"auth": identityAuth(map[string]any{"base-admin": true, "child-admin": nil})},
				"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": identityAuth(map[string]any{"child-admin": true})},
			},
			component:    "child",
			wantDefaults: []string{"child-admin"},
		},
		{
			name: "multi-level chain: the most specific default wins",
			components: map[string]any{
				"grandparent": map[string]any{"auth": identityAuth(map[string]any{"org-admin": true})},
				"parent":      map[string]any{"metadata": map[string]any{"inherits": []any{"grandparent"}}, "auth": identityAuth(map[string]any{"team-admin": true})},
				"child":       map[string]any{"metadata": map[string]any{"inherits": []any{"parent"}}},
			},
			component:    "child",
			wantDefaults: []string{"team-admin"},
		},
		{
			name: "multi-level chain: the leaf default supersedes every ancestor",
			components: map[string]any{
				"grandparent": map[string]any{"auth": identityAuth(map[string]any{"org-admin": true})},
				"parent":      map[string]any{"metadata": map[string]any{"inherits": []any{"grandparent"}}, "auth": identityAuth(map[string]any{"team-admin": true})},
				"child":       map[string]any{"metadata": map[string]any{"inherits": []any{"parent"}}, "auth": identityAuth(map[string]any{"leaf-admin": true})},
			},
			component:    "child",
			wantDefaults: []string{"leaf-admin"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			componentMap, ok := tt.components[tt.component].(map[string]any)
			require.True(t, ok)

			resolved, err := resolveCustomComponentInheritance(atmosConfig, componentMap, tt.components, map[string]bool{})
			require.NoError(t, err)
			assert.Equal(t, tt.wantDefaults, authDefaults(t, resolved))
		})
	}
}

// TestResolveCustomComponentInheritance_AuthDefaultsDoNotMutateInputs verifies isolation in both directions: clearing
// an inherited default must not change the base component in the stack, and mutating the resolved component must not
// reach the base or the child it was resolved from.
func TestResolveCustomComponentInheritance_AuthDefaultsDoNotMutateInputs(t *testing.T) {
	base := map[string]any{"auth": identityAuth(map[string]any{"base-admin": true})}
	child := map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": identityAuth(map[string]any{"child-admin": true})}
	components := map[string]any{"base": base, "child": child}

	resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, child, components, map[string]bool{})
	require.NoError(t, err)
	require.Equal(t, []string{"child-admin"}, authDefaults(t, resolved))

	// Inputs -> result: the base keeps its own default for other components that inherit it.
	assert.Equal(t, []string{"base-admin"}, authDefaults(t, base), "the base component must not be mutated")
	assert.Equal(t, []string{"child-admin"}, authDefaults(t, child), "the child component must not be mutated")

	// Result -> inputs: mutating the resolved identities must not leak back.
	resolvedIdentities := resolved[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
	resolvedIdentities["base-admin"].(map[string]any)["default"] = true
	resolvedIdentities["child-admin"].(map[string]any)["default"] = false
	assert.Equal(t, []string{"base-admin"}, authDefaults(t, base))
	assert.Equal(t, []string{"child-admin"}, authDefaults(t, child))
}

// TestCustomComponentAuthDefaults_StackProcessing runs the fix end to end through stack processing for both custom
// component types that honor component-level auth.
func TestCustomComponentAuthDefaults_StackProcessing(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
stacks:
  base_path: stacks
  included_paths: ["*"]
  name_template: "{{ .vars.stage }}"
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(`vars:
  stage: dev
components:
  container:
    db-base:
      metadata:
        type: abstract
      image: postgres:16
      auth:
        identities:
          base-admin:
            default: true
    db-inherits:
      metadata:
        inherits: [db-base]
    db-overrides:
      metadata:
        inherits: [db-base]
      auth:
        identities:
          child-admin:
            default: true
  emulator:
    aws-base:
      metadata:
        type: abstract
      driver: floci/aws
      auth:
        identities:
          base-admin:
            default: true
    aws-overrides:
      metadata:
        inherits: [aws-base]
      auth:
        identities:
          child-admin:
            default: true
`), 0o600))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)

	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	stacksMap, _, _, err := FindStacksMap(&ac, false)
	require.NoError(t, err)
	stack, ok := stacksMap["dev"].(map[string]any)
	require.True(t, ok, "stack 'dev' should be processed")
	components, ok := stack[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok)

	for _, tc := range []struct {
		componentType string
		component     string
		wantDefaults  []string
	}{
		{cfg.ContainerSectionName, "db-inherits", []string{"base-admin"}},
		{cfg.ContainerSectionName, "db-overrides", []string{"child-admin"}},
		{cfg.EmulatorSectionName, "aws-overrides", []string{"child-admin"}},
	} {
		t.Run(tc.componentType+"/"+tc.component, func(t *testing.T) {
			typed, ok := components[tc.componentType].(map[string]any)
			require.Truef(t, ok, "stack should have %s components", tc.componentType)
			component, ok := typed[tc.component].(map[string]any)
			require.Truef(t, ok, "component %q should exist", tc.component)
			assert.Equal(t, tc.wantDefaults, authDefaults(t, component))
		})
	}
}
