package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// customGlobalAuthStacks processes a project whose atmos.yaml declares auth, and returns the container
// components of its `dev` stack with the deferred contexts of that type.
func customGlobalAuthStacks(t *testing.T) (map[string]any, map[string]ComponentDeferredContexts) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
stacks:
  base_path: stacks
  included_paths: ["*"]
  name_template: "{{ .vars.stage }}"
auth:
  identities:
    org-admin:
      kind: aws/user
      default: true
    local-admin:
      kind: aws/user
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(`vars:
  stage: dev
auth:
  identities:
    stack-admin:
      kind: aws/user
      default: true
components:
  container:
    db:
      image: postgres:16
    cache:
      image: redis:7
      auth:
        identities:
          local-admin:
            default: true
    templated:
      image: redis:7
      auth:
        identities:
          local-admin:
            default: !template "true"
`), 0o600))

	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	stacksMap, _, deferredContexts, err := FindStacksMap(&ac, false)
	require.NoError(t, err)
	stackSection, ok := stacksMap["dev"].(map[string]any)
	require.True(t, ok, "stack 'dev' should be processed")
	components, ok := stackSection[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok)
	containers, ok := components[cfg.ContainerSectionName].(map[string]any)
	require.True(t, ok, "stack should have container components")
	return containers, deferredContexts["dev"][cfg.ContainerSectionName]
}

// TestCustomComponentTypesShowGlobalAuth verifies that components of custom types, such as `container`, show the
// `auth` section of atmos.yaml beneath their own, as the built-in types do, while stack-level `auth` still does
// not reach them.
func TestCustomComponentTypesShowGlobalAuth(t *testing.T) {
	containers, deferredContexts := customGlobalAuthStacks(t)

	db, ok := containers["db"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"org-admin"}, defaultIdentities(t, db), "a container without auth shows the atmos.yaml default")
	identities := db[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
	assert.Contains(t, identities, "local-admin", "every identity of atmos.yaml is shown")
	assert.NotContains(t, identities, "stack-admin", "stack-level auth does not reach custom component types")

	cache, ok := containers["cache"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"local-admin"}, defaultIdentities(t, cache), "the component's own default supersedes the atmos.yaml default")
	cacheIdentities := cache[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
	assert.Equal(t, "aws/user", cacheIdentities["local-admin"].(map[string]any)["kind"], "the atmos.yaml fields of an identity remain")

	templated, ok := deferredContexts["templated"]
	require.True(t, ok, "a custom component keeps the deferred context of its auth")
	require.NotNil(t, templated[cfg.AuthSectionName])
	assert.True(t, templated[cfg.AuthSectionName].HasDeferredValues())
	assert.Equal(t, map[string]bool{"org-admin": true}, templated[cfg.AuthSectionName].InheritedMarkers)
}

func TestMergeCustomComponentAuth(t *testing.T) {
	atmosAuth := map[string]any{"identities": map[string]any{"admin": map[string]any{"kind": "aws/user", "tags": []any{"global"}}}}
	target := func(contexts StackComponentDeferredContexts) *customComponentAuth {
		return &customComponentAuth{componentType: "container", componentName: "app", atmosAuthConfig: atmosAuth, deferredContexts: contexts}
	}

	t.Run("an auth that is not a map is left as written", func(t *testing.T) {
		component := map[string]any{cfg.AuthSectionName: "!template x"}
		require.NoError(t, mergeCustomComponentAuth(&schema.AtmosConfiguration{}, component, target(StackComponentDeferredContexts{})))
		assert.Equal(t, "!template x", component[cfg.AuthSectionName])
	})

	t.Run("no auth anywhere adds no section", func(t *testing.T) {
		component := map[string]any{}
		noAuth := &customComponentAuth{componentType: "container", componentName: "app", deferredContexts: StackComponentDeferredContexts{}}
		require.NoError(t, mergeCustomComponentAuth(&schema.AtmosConfiguration{}, component, noAuth))
		assert.NotContains(t, component, cfg.AuthSectionName)
	})

	t.Run("a merge without functions or inherited defaults records no context", func(t *testing.T) {
		component := map[string]any{}
		contexts := StackComponentDeferredContexts{}
		require.NoError(t, mergeCustomComponentAuth(&schema.AtmosConfiguration{}, component, target(contexts)))
		assert.Equal(t, atmosAuth, component[cfg.AuthSectionName])
		assert.Empty(t, contexts)
	})

	t.Run("a merge error is returned", func(t *testing.T) {
		component := map[string]any{cfg.AuthSectionName: map[string]any{"identities": map[string]any{"admin": map[string]any{"tags": []any{"stack"}}}}}
		config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "bogus"}}
		err := mergeCustomComponentAuth(config, component, target(StackComponentDeferredContexts{}))
		require.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
	})
}
