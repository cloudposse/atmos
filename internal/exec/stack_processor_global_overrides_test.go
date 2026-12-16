package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// globalOverridesFiles is a stack whose root-level overrides must reach components of every type
// defined in the manifest and in its imports, with helm.overrides taking precedence for Helm.
var globalOverridesFiles = map[string]string{
	"root": `import: [catalog/apps]
overrides:
  vars: {team: platform, tier: root}
helm:
  overrides:
    vars: {tier: helm}
components:
  kubernetes:
    inline-manifests:
      vars: {name: inline}
`,
	"catalog/apps": `components:
  helm:
    chart:
      overrides:
        vars: {own: kept, team: component}
  kubernetes:
    manifests: {vars: {}}
  packer:
    image: {vars: {}}
  terraform:
    vpc: {vars: {}}
`,
}

func loadGlobalOverridesStack(t *testing.T, edition string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	for name, content := range globalOverridesFiles {
		path := filepath.Join(dir, filepath.FromSlash(name)+".yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir, Edition: edition}
	result, err := ProcessYAMLConfigFileWithOptions(config, dir, filepath.Join(dir, "root.yaml"), StackLoadOptions{SkipTemplates: true})
	require.NoError(t, err)
	components, ok := result.DeepMergedConfig["components"].(map[string]any)
	require.True(t, ok)
	return components
}

func componentOverrideVars(t *testing.T, components map[string]any, componentType, name string) map[string]any {
	t.Helper()
	typeComponents, ok := components[componentType].(map[string]any)
	require.True(t, ok, componentType)
	component, ok := typeComponents[name].(map[string]any)
	require.True(t, ok, name)
	overrides, _ := component["overrides"].(map[string]any)
	vars, _ := overrides["vars"].(map[string]any)
	if vars == nil {
		return map[string]any{}
	}
	return vars
}

// TestGlobalOverridesReachEveryComponentType verifies that root-level overrides apply to the
// components of every type, not only Terraform and Helmfile.
func TestGlobalOverridesReachEveryComponentType(t *testing.T) {
	tests := []struct {
		name    string
		edition string
		want    map[[2]string]map[string]any
	}{
		{
			name: "root overrides reach every component type",
			want: map[[2]string]map[string]any{
				// helm.overrides wins over the root overrides; the component's own overrides stay below both.
				{"helm", "chart"}:                  {"own": "kept", "team": "platform", "tier": "helm"},
				{"kubernetes", "manifests"}:        {"team": "platform", "tier": "root"},
				{"kubernetes", "inline-manifests"}: {"team": "platform", "tier": "root"},
				{"packer", "image"}:                {"team": "platform", "tier": "root"},
				{"terraform", "vpc"}:               {"team": "platform", "tier": "root"},
			},
		},
		{
			name:    "earlier editions apply root overrides to Terraform and Helmfile only",
			edition: "2026-12-01",
			want: map[[2]string]map[string]any{
				{"helm", "chart"}:                  {"own": "kept", "team": "component", "tier": "helm"},
				{"kubernetes", "manifests"}:        {},
				{"kubernetes", "inline-manifests"}: {},
				{"packer", "image"}:                {},
				{"terraform", "vpc"}:               {"team": "platform", "tier": "root"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			components := loadGlobalOverridesStack(t, tc.edition)
			for key, want := range tc.want {
				assert.Equal(t, want, componentOverrideVars(t, components, key[0], key[1]), "%s/%s", key[0], key[1])
			}
		})
	}
}

func TestApplyGlobalOverridesToOtherTypes_Errors(t *testing.T) {
	overrides := rootOverridesDeclaration("", "deploy/dev.yaml", map[string]any{"vars": map[string]any{"a": 1}})

	t.Run("invalid component overrides", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{"kubernetes": map[string]any{"app": map[string]any{"overrides": "bad"}}}}
		err := applyGlobalOverridesToOtherTypes(&schema.AtmosConfiguration{}, stack, overrides, "deploy/dev.yaml")
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentOverrides)
	})

	t.Run("invalid edition pin", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{}}
		err := applyGlobalOverridesToOtherTypes(&schema.AtmosConfiguration{Edition: "not-a-date"}, stack, overrides, "deploy/dev.yaml")
		require.Error(t, err)
	})

	t.Run("non-map sections are skipped", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{"kubernetes": "bad", "packer": map[string]any{"image": "bad"}}}
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, stack, overrides, "deploy/dev.yaml"))
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, map[string]any{}, overrides, "deploy/dev.yaml"))
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, stack, nil, "deploy/dev.yaml"))
	})
}

// TestCustomComponentTypeAppliesEffectiveOverrides verifies the final fields of a custom-type component
// honor the root-level overrides (which win over the component's own values), not only the recorded
// `overrides` section, and that earlier editions keep the component's own values.
func TestCustomComponentTypeAppliesEffectiveOverrides(t *testing.T) {
	build := func() map[string]any {
		return map[string]any{
			"components": map[string]any{
				"container": map[string]any{
					"app": map[string]any{
						"vars":     map[string]any{"team": "component", "keep": "yes"},
						"settings": map[string]any{"tier": "component"},
					},
				},
			},
		}
	}
	rootOverrides := map[string]any{
		"vars":     map[string]any{"team": "platform"},
		"settings": map[string]any{"tier": "root"},
		"env":      map[string]any{"MODE": "override"},
	}
	finalApp := func(t *testing.T, edition string) map[string]any {
		t.Helper()
		config := &schema.AtmosConfiguration{Edition: edition}
		stack := build()
		declarations := rootOverridesDeclaration("", "deploy/dev.yaml", rootOverrides)
		require.NoError(t, applyGlobalOverridesToOtherTypes(config, stack, declarations, "deploy/dev.yaml"))
		result, _, err := ProcessStackConfig(config, "/s", "/t", "/h", "/p", "/a", "dev.yaml", stack, false, false, "",
			map[string]map[string][]string{}, map[string]map[string]any{}, false)
		require.NoError(t, err)
		components := result["components"].(map[string]any)
		return components["container"].(map[string]any)["app"].(map[string]any)
	}

	t.Run("current edition applies the overrides to the final fields", func(t *testing.T) {
		app := finalApp(t, "")
		assert.Equal(t, map[string]any{"team": "platform", "keep": "yes"}, app["vars"])
		assert.Equal(t, map[string]any{"tier": "root"}, app["settings"])
		assert.Equal(t, map[string]any{"MODE": "override"}, app["env"])
	})

	t.Run("earlier editions keep the component values", func(t *testing.T) {
		app := finalApp(t, "2026-12-01")
		assert.Equal(t, map[string]any{"team": "component", "keep": "yes"}, app["vars"])
		assert.Equal(t, map[string]any{"tier": "component"}, app["settings"])
	})
}

func TestApplyOverridesToCustomComponent_EdgeCases(t *testing.T) {
	t.Run("no overrides is a no-op", func(t *testing.T) {
		component := map[string]any{"vars": map[string]any{"a": 1}}
		require.NoError(t, applyOverridesToCustomComponent(nil, component))
		assert.Equal(t, map[string]any{"a": 1}, component["vars"])
	})
	t.Run("empty override section is skipped", func(t *testing.T) {
		component := map[string]any{"overrides": map[string]any{"vars": map[string]any{}}}
		require.NoError(t, applyOverridesToCustomComponent(nil, component))
		_, has := component["vars"]
		assert.False(t, has)
	})
	t.Run("invalid edition pin is reported", func(t *testing.T) {
		require.Error(t, applyOverridesToCustomComponent(&schema.AtmosConfiguration{Edition: "bad"}, map[string]any{}))
	})
}

// TestApplyOverridesToCustomComponent_HonorsTheComponentListMergeStrategy verifies that the component's own
// `settings.list_merge_strategy`, and then its overrides', decide how lists in the overrides merge, with the
// global strategy as the fallback.
func TestApplyOverridesToCustomComponent_HonorsTheComponentListMergeStrategy(t *testing.T) {
	build := func(settings, overrideSettings map[string]any) map[string]any {
		overrides := map[string]any{"vars": map[string]any{"items": []any{"b"}}}
		if overrideSettings != nil {
			overrides["settings"] = overrideSettings
		}
		return map[string]any{
			"vars":      map[string]any{"items": []any{"a"}},
			"settings":  settings,
			"overrides": overrides,
		}
	}
	replace := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "replace"}}

	tests := []struct {
		name      string
		component map[string]any
		want      []any
	}{
		{"global strategy is the fallback", build(map[string]any{}, nil), []any{"b"}},
		{"component settings append", build(map[string]any{"list_merge_strategy": "append"}, nil), []any{"a", "b"}},
		{
			"override settings win over component settings",
			build(map[string]any{"list_merge_strategy": "append"}, map[string]any{"list_merge_strategy": "replace"}),
			[]any{"b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, applyOverridesToCustomComponent(replace, tt.component))
			assert.Equal(t, tt.want, tt.component["vars"].(map[string]any)["items"])
		})
	}
}

// TestCustomComponentOverridesDoNotDependOnProcessingOrder verifies that a base component's overrides are
// not written into the stored base while another component inherits from it, so the result is the same
// whichever of the two is processed first.
func TestCustomComponentOverridesDoNotDependOnProcessingOrder(t *testing.T) {
	config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "append"}}
	for range 40 {
		stack := map[string]any{"components": map[string]any{"container": map[string]any{
			"base": map[string]any{
				"vars":     map[string]any{"items": []any{"base"}},
				"settings": map[string]any{"items": []any{"base"}},
				"env":      map[string]any{"ITEMS": []any{"base"}},
				"overrides": map[string]any{
					"vars":     map[string]any{"items": []any{"override"}},
					"settings": map[string]any{"items": []any{"override"}},
					"env":      map[string]any{"ITEMS": []any{"override"}},
				},
			},
			"app": map[string]any{"metadata": map[string]any{"inherits": []any{"base"}}},
		}}}

		result, _, err := ProcessStackConfig(config, "/s", "/t", "/h", "/p", "/a", "dev.yaml", stack, false, false, "",
			map[string]map[string][]string{}, map[string]map[string]any{}, false)
		require.NoError(t, err)

		app := result["components"].(map[string]any)["container"].(map[string]any)["app"].(map[string]any)
		want := []any{"base", "override"}
		assert.Equal(t, want, app["vars"].(map[string]any)["items"])
		assert.Equal(t, want, app["settings"].(map[string]any)["items"])
		assert.Equal(t, want, app["env"].(map[string]any)["ITEMS"])
		if t.Failed() {
			return
		}
	}
}

// TestCustomComponentRootOverridesApplyOnceThroughInheritance verifies that the root-level overrides reach an
// inheriting custom component once, whatever the list merge strategy: they are not carried by the base
// component's own overrides, so inheritance does not add them a second time, while a base's own overrides are
// still inherited.
func TestCustomComponentRootOverridesApplyOnceThroughInheritance(t *testing.T) {
	const manifest = `overrides:
  vars: {items: [root]}
components:
  container:
    base:
      vars: {items: [base]}
    app:
      metadata: {inherits: [base]}
`
	const ownOverrides = `overrides:
  vars: {items: [root]}
components:
  container:
    base:
      vars: {items: [base]}
      overrides:
        vars: {items: [own]}
    app:
      metadata: {inherits: [base]}
`
	tests := []struct {
		name     string
		manifest string
		want     map[string][]any
	}{
		{"root once through a base", manifest, map[string][]any{"app": {"base", "root"}, "base": {"base", "root"}}},
		{"a base's own overrides stay inheritable", ownOverrides, map[string][]any{"app": {"base", "own", "root"}, "base": {"base", "own", "root"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "root.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.manifest), 0o600))
			config := &schema.AtmosConfiguration{
				StacksBaseAbsolutePath: dir,
				Settings:               schema.AtmosSettings{ListMergeStrategy: "append"},
			}
			loaded, err := ProcessYAMLConfigFileWithOptions(config, dir, path, StackLoadOptions{SkipTemplates: true})
			require.NoError(t, err)

			result, _, err := ProcessStackConfig(config, "/s", "/t", "/h", "/p", "/a", "dev.yaml", loaded.DeepMergedConfig, false, false, "",
				map[string]map[string][]string{}, map[string]map[string]any{}, false)
			require.NoError(t, err)

			containers := result["components"].(map[string]any)["container"].(map[string]any)
			for name, want := range tc.want {
				component := containers[name].(map[string]any)
				assert.Equal(t, want, component["vars"].(map[string]any)["items"], name)
				_, leaked := component[rootOverridesKey]
				assert.False(t, leaked, "the internal root overrides record is not part of the component")
			}
		})
	}
}
