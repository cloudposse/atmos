package exec

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth"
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

// TestResolveCustomComponentInheritance_CaseVariantIdentityNames covers identity names that differ only in case
// between a base and the component. Identity names are case-insensitive, so `admin` and `ADMIN` select the same
// identity: the component's entry must override the inherited one under a single key, deterministically, instead of
// leaving two spellings for later normalization to pick between by map order.
func TestResolveCustomComponentInheritance_CaseVariantIdentityNames(t *testing.T) {
	newComponents := func() map[string]any {
		return map[string]any{
			"base": map[string]any{"auth": map[string]any{"identities": map[string]any{
				"admin":    map[string]any{"kind": "aws/user", "default": true},
				"operator": map[string]any{"kind": "aws/user"},
			}}},
			"child": map[string]any{
				"metadata": map[string]any{"inherits": []any{"base"}},
				"auth": map[string]any{"identities": map[string]any{
					"ADMIN":    map[string]any{"default": true},
					"Operator": map[string]any{"region": "us-east-2"},
				}},
			},
		}
	}

	// Repeat to catch any dependence on map iteration order.
	for range 50 {
		components := newComponents()
		resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
		require.NoError(t, err)

		identities, ok := resolved[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
		require.True(t, ok)
		require.Len(t, identities, 2, "case variants must collapse onto the inherited spelling")
		assert.NotContains(t, identities, "ADMIN")
		assert.NotContains(t, identities, "Operator")

		admin, ok := identities["admin"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, true, admin["default"], "the component's default must survive")
		assert.Equal(t, "aws/user", admin["kind"], "inherited fields are kept")

		operator, ok := identities["operator"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "us-east-2", operator["region"], "the component's fields override under the inherited spelling")
		assert.Equal(t, "aws/user", operator["kind"])

		// The component keeps its own spelling in the stack; only the resolved copy is aligned.
		childIdentities := components["child"].(map[string]any)["auth"].(map[string]any)["identities"].(map[string]any)
		assert.Contains(t, childIdentities, "ADMIN")
		assert.Contains(t, childIdentities, "Operator")
	}
}

// TestCustomComponentCaseVariantDefault_MergeWithGlobalAuth runs the resolved component auth through the same merge the
// command path uses (auth.MergeComponentAuthConfig, which canonicalizes identity spellings against atmos.yaml) and
// checks that the component's selected default is the one that survives, every time.
func TestCustomComponentCaseVariantDefault_MergeWithGlobalAuth(t *testing.T) {
	globalAuth := &schema.AuthConfig{
		Identities: map[string]schema.Identity{
			"admin":    {Kind: "aws/user"},
			"operator": {Kind: "aws/user", Default: true},
		},
		IdentityCaseMap: map[string]string{"admin": "admin", "operator": "operator"},
	}

	for range 50 {
		// The base marks `admin` as default and the child selects the same identity spelled `ADMIN`: once the
		// inherited marker is cleared, `admin: false` and `ADMIN: true` must not both reach normalization.
		components := map[string]any{
			"base":  map[string]any{"auth": map[string]any{"identities": map[string]any{"admin": map[string]any{"default": true}}}},
			"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": map[string]any{"identities": map[string]any{"ADMIN": map[string]any{"default": true}}}},
		}
		resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
		require.NoError(t, err)

		merged, err := auth.MergeComponentAuthConfig(&schema.AtmosConfiguration{}, globalAuth, resolved[cfg.AuthSectionName].(map[string]any))
		require.NoError(t, err)

		var defaults []string
		for name, identity := range merged.Identities {
			if identity.Default {
				defaults = append(defaults, name)
			}
		}
		require.Equal(t, []string{"admin"}, defaults)
	}
}

// TestAlignIdentitySpellings pins the deterministic renaming rules for case-variant identity names.
func TestAlignIdentitySpellings(t *testing.T) {
	marker := func(def bool) map[string]any { return map[string]any{"default": def} }
	identitiesOf := func(authSection map[string]any) map[string]any {
		identities, ok := authSection[authIdentitiesKey].(map[string]any)
		require.True(t, ok)
		return identities
	}

	t.Run("renames a variant to the inherited spelling", func(t *testing.T) {
		inherited := map[string]any{authIdentitiesKey: map[string]any{"admin": marker(true)}}
		component := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(true), "other": marker(false)}, "realm": "prod"}

		aligned := alignIdentitySpellings(inherited, component)
		assert.Equal(t, map[string]any{"admin": marker(true), "other": marker(false)}, identitiesOf(aligned))
		assert.Equal(t, "prod", aligned["realm"], "non-identity keys are kept")
		assert.Contains(t, identitiesOf(component), "ADMIN", "the input is not mutated")
	})

	t.Run("variants within the layer collapse before renaming", func(t *testing.T) {
		inherited := map[string]any{authIdentitiesKey: map[string]any{"admin": marker(true)}}
		// The two spellings collapse into one entry (default: true wins) that is then renamed to the inherited spelling.
		component := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(false), "admin": marker(true)}}

		assert.Equal(t, map[string]any{"admin": marker(true)}, identitiesOf(alignIdentitySpellings(inherited, component)))
	})

	t.Run("an exact inherited spelling is kept after collapsing", func(t *testing.T) {
		// With an uppercase inherited spelling the collapsed entry keeps the exact spelling "ADMIN".
		inherited := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(true)}}
		component := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(true), "admin": marker(false)}}

		assert.Equal(t, map[string]any{"ADMIN": marker(true)}, identitiesOf(alignIdentitySpellings(inherited, component)))
	})

	t.Run("two variants collapse onto one identity and the default survives", func(t *testing.T) {
		inherited := map[string]any{authIdentitiesKey: map[string]any{"admin": marker(false)}}
		component := map[string]any{authIdentitiesKey: map[string]any{"Admin": marker(false), "ADMIN": marker(true)}}

		assert.Equal(t, map[string]any{"admin": marker(true)}, identitiesOf(alignIdentitySpellings(inherited, component)))
	})

	t.Run("inherited spellings resolve deterministically", func(t *testing.T) {
		inherited := map[string]any{authIdentitiesKey: map[string]any{"admin": marker(false), "Admin": marker(true)}}
		component := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(true)}}

		assert.Equal(t, map[string]any{"Admin": marker(true)}, identitiesOf(alignIdentitySpellings(inherited, component)))
	})

	t.Run("returns the input unchanged when nothing needs renaming", func(t *testing.T) {
		inherited := map[string]any{authIdentitiesKey: map[string]any{"admin": marker(true)}}
		for name, component := range map[string]map[string]any{
			"same spelling":      {authIdentitiesKey: map[string]any{"admin": marker(false)}},
			"unrelated identity": {authIdentitiesKey: map[string]any{"operator": marker(true)}},
			"no identities":      {"realm": "prod"},
			"empty identities":   {authIdentitiesKey: map[string]any{}},
			"non-map identities": {authIdentitiesKey: "!include auth.yaml"},
		} {
			t.Run(name, func(t *testing.T) {
				aligned := alignIdentitySpellings(inherited, component)
				assert.Equal(t, component, aligned)
			})
		}
	})

	t.Run("returns the input unchanged without inherited identities", func(t *testing.T) {
		component := map[string]any{authIdentitiesKey: map[string]any{"ADMIN": marker(true)}}
		for name, inherited := range map[string]map[string]any{
			"no identities":    {"realm": "prod"},
			"empty identities": {authIdentitiesKey: map[string]any{}},
		} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, component, alignIdentitySpellings(inherited, component))
			})
		}
	})
}

// TestCollapseIdentityVariants pins the deterministic rule for several spellings of one identity in a single layer.
func TestCollapseIdentityVariants(t *testing.T) {
	t.Run("keeps the smallest spelling and combines fields in sorted order", func(t *testing.T) {
		authSection := map[string]any{"realm": "prod", authIdentitiesKey: map[string]any{
			"admin":    map[string]any{"kind": "aws/user", "region": "us-east-1"},
			"ADMIN":    map[string]any{"region": "us-west-2", "default": false},
			"operator": map[string]any{"kind": "aws/user"},
		}}

		collapsed := collapseIdentityVariants(authSection)
		assert.Equal(t, "prod", collapsed["realm"])
		assert.Equal(t, map[string]any{
			// "ADMIN" < "admin": "admin" is applied last, so its region wins; no variant marks a default.
			"ADMIN":    map[string]any{"kind": "aws/user", "region": "us-east-1", "default": false},
			"operator": map[string]any{"kind": "aws/user"},
		}, collapsed[authIdentitiesKey])
		assert.Len(t, authSection[authIdentitiesKey], 3, "the input is not mutated")
	})

	t.Run("the identity is the default when any variant marks it", func(t *testing.T) {
		for _, identities := range []map[string]any{
			{"ADMIN": map[string]any{"default": true}, "admin": map[string]any{"default": false}},
			{"ADMIN": map[string]any{"default": false}, "admin": map[string]any{"default": true}},
		} {
			collapsed := collapseIdentityVariants(map[string]any{authIdentitiesKey: identities})
			assert.Equal(t, map[string]any{"ADMIN": map[string]any{"default": true}}, collapsed[authIdentitiesKey])
		}
	})

	t.Run("a variant without a default marker does not add one", func(t *testing.T) {
		collapsed := collapseIdentityVariants(map[string]any{authIdentitiesKey: map[string]any{
			"Admin": map[string]any{"kind": "aws/user"},
			"admin": map[string]any{"region": "us-east-2"},
		}})
		assert.Equal(t, map[string]any{"Admin": map[string]any{"kind": "aws/user", "region": "us-east-2"}}, collapsed[authIdentitiesKey])
	})

	t.Run("a non-map variant keeps the smallest spelling's value", func(t *testing.T) {
		collapsed := collapseIdentityVariants(map[string]any{authIdentitiesKey: map[string]any{
			"ADMIN": "!include identities/admin.yaml",
			"admin": map[string]any{"default": true},
		}})
		assert.Equal(t, map[string]any{"ADMIN": "!include identities/admin.yaml"}, collapsed[authIdentitiesKey])
	})

	t.Run("returns the input unchanged when there is nothing to collapse", func(t *testing.T) {
		for name, authSection := range map[string]map[string]any{
			"distinct names":   {authIdentitiesKey: map[string]any{"admin": map[string]any{}, "operator": map[string]any{}}},
			"no identities":    {"realm": "prod"},
			"empty identities": {authIdentitiesKey: map[string]any{}},
		} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, authSection, collapseIdentityVariants(authSection))
			})
		}
	})
}

// TestResolveCustomComponentInheritance_MultipleBasesCaseVariants covers several bases that spell one identity
// differently. Each base is merged under the spelling inherited so far, so a later base overrides an earlier one under a
// single key and the component's selected default is never lost to map iteration order.
func TestResolveCustomComponentInheritance_MultipleBasesCaseVariants(t *testing.T) {
	marker := func(def bool) map[string]any { return map[string]any{"default": def} }
	resolve := func(t *testing.T, components map[string]any) map[string]any {
		t.Helper()
		resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
		require.NoError(t, err)
		identities, ok := resolved[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
		require.True(t, ok)
		return identities
	}

	for range 50 {
		t.Run("child selects the second base's spelling", func(t *testing.T) {
			identities := resolve(t, map[string]any{
				"base-a": map[string]any{"auth": map[string]any{"identities": map[string]any{"admin": marker(true)}}},
				"base-b": map[string]any{"auth": map[string]any{"identities": map[string]any{"ADMIN": marker(true)}}},
				"child":  map[string]any{"metadata": map[string]any{"inherits": []any{"base-a", "base-b"}}, "auth": map[string]any{"identities": map[string]any{"ADMIN": marker(true)}}},
			})
			assert.Equal(t, map[string]any{"admin": marker(true)}, identities)
		})

		t.Run("the later base overrides the earlier one across spellings", func(t *testing.T) {
			identities := resolve(t, map[string]any{
				"base-a": map[string]any{"auth": map[string]any{"identities": map[string]any{"admin": map[string]any{"default": true, "kind": "aws/user"}}}},
				"base-b": map[string]any{"auth": map[string]any{"identities": map[string]any{"ADMIN": marker(false)}}},
				"child":  map[string]any{"metadata": map[string]any{"inherits": []any{"base-a", "base-b"}}},
			})
			assert.Equal(t, map[string]any{"admin": map[string]any{"default": false, "kind": "aws/user"}}, identities)
		})

		t.Run("a base with two spellings collapses before merging", func(t *testing.T) {
			identities := resolve(t, map[string]any{
				"base":  map[string]any{"auth": map[string]any{"identities": map[string]any{"admin": marker(true), "ADMIN": marker(false)}}},
				"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}},
			})
			assert.Equal(t, map[string]any{"ADMIN": marker(true)}, identities)
		})
	}
}

// TestCustomComponentMultipleBasesCaseVariantDefault_MergeWithGlobalAuth reproduces the review scenario end to end:
// two bases mark `admin` and `ADMIN` as default and the child selects `ADMIN`. After the command-path merge against
// atmos.yaml, the child's default must be the only one, every time.
func TestCustomComponentMultipleBasesCaseVariantDefault_MergeWithGlobalAuth(t *testing.T) {
	globalAuth := &schema.AuthConfig{
		Identities: map[string]schema.Identity{
			"admin":    {Kind: "aws/user"},
			"operator": {Kind: "aws/user", Default: true},
		},
		IdentityCaseMap: map[string]string{"admin": "admin", "operator": "operator"},
	}

	for range 50 {
		components := map[string]any{
			"base-a": map[string]any{"auth": map[string]any{"identities": map[string]any{"admin": map[string]any{"default": true}}}},
			"base-b": map[string]any{"auth": map[string]any{"identities": map[string]any{"ADMIN": map[string]any{"default": true}}}},
			"child":  map[string]any{"metadata": map[string]any{"inherits": []any{"base-a", "base-b"}}, "auth": map[string]any{"identities": map[string]any{"ADMIN": map[string]any{"default": true}}}},
		}
		resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
		require.NoError(t, err)

		merged, err := auth.MergeComponentAuthConfig(&schema.AtmosConfiguration{}, globalAuth, resolved[cfg.AuthSectionName].(map[string]any))
		require.NoError(t, err)

		var defaults []string
		for name, identity := range merged.Identities {
			if identity.Default {
				defaults = append(defaults, name)
			}
		}
		require.Equal(t, []string{"admin"}, defaults)
	}
}

// TestCustomComponentOwnCaseVariants_MergeWithGlobalAuth covers a component whose own `auth` selects one identity under
// two spellings with conflicting markers, when nothing collapses them during inheritance: a base without `auth`, and a
// component without bases. The command-path merge must keep the component's default every time.
func TestCustomComponentOwnCaseVariants_MergeWithGlobalAuth(t *testing.T) {
	globalAuth := &schema.AuthConfig{
		Identities: map[string]schema.Identity{
			"admin":    {Kind: "aws/user"},
			"operator": {Kind: "aws/user", Default: true},
		},
		IdentityCaseMap: map[string]string{"admin": "admin", "operator": "operator"},
	}
	childAuth := func() map[string]any {
		return map[string]any{"identities": map[string]any{
			"admin": map[string]any{"default": false},
			"ADMIN": map[string]any{"default": true},
		}}
	}

	for _, tc := range []struct {
		name       string
		components func() map[string]any
	}{
		{
			name: "base without auth",
			components: func() map[string]any {
				return map[string]any{
					"base":  map[string]any{"image": "postgres:16"},
					"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": childAuth()},
				}
			},
		},
		{
			name: "component without bases",
			components: func() map[string]any {
				return map[string]any{"child": map[string]any{"auth": childAuth()}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 50 {
				components := tc.components()
				resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
				require.NoError(t, err)

				merged, err := auth.MergeComponentAuthConfig(&schema.AtmosConfiguration{}, globalAuth, resolved[cfg.AuthSectionName].(map[string]any))
				require.NoError(t, err)

				var defaults []string
				for name, identity := range merged.Identities {
					if identity.Default {
						defaults = append(defaults, name)
					}
				}
				require.Equal(t, []string{"admin"}, defaults)
			}
		})
	}

	t.Run("a base without auth still collapses the component's variants", func(t *testing.T) {
		components := map[string]any{
			"base":  map[string]any{"image": "postgres:16"},
			"child": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}, "auth": childAuth()},
		}
		resolved, err := resolveCustomComponentInheritance(&schema.AtmosConfiguration{}, components["child"].(map[string]any), components, map[string]bool{})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"ADMIN": map[string]any{"default": true}}, resolved[cfg.AuthSectionName].(map[string]any)["identities"])
	})
}
