package exec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// processRootOverridesStack writes the manifests, loads root.yaml and returns the final components.
func processRootOverridesStack(t *testing.T, config *schema.AtmosConfiguration, files map[string]string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	config.StacksBaseAbsolutePath = dir
	loaded, err := ProcessYAMLConfigFileWithOptions(config, dir, filepath.Join(dir, "root.yaml"), StackLoadOptions{SkipTemplates: true})
	require.NoError(t, err)

	result, _, err := ProcessStackConfig(config, "/s", "/t", "/h", "/p", "/a", "dev.yaml", loaded.DeepMergedConfig, false, false, "",
		map[string]map[string][]string{}, map[string]map[string]any{}, false)
	require.NoError(t, err)
	components, ok := result["components"].(map[string]any)
	require.True(t, ok)
	return components
}

// finalComponent returns one component of the processed stack and checks that the internal record is gone.
func finalComponent(t *testing.T, components map[string]any, componentType, name string) map[string]any {
	t.Helper()
	typeComponents, ok := components[componentType].(map[string]any)
	require.True(t, ok, "components of type %s", componentType)
	component, ok := typeComponents[name].(map[string]any)
	require.True(t, ok, "component %s/%s", componentType, name)
	_, leaked := component[rootOverridesKey]
	assert.False(t, leaked, "the internal root overrides record is not part of %s/%s", componentType, name)
	return component
}

func sectionValue(t *testing.T, component map[string]any, section, key string) any {
	t.Helper()
	values, ok := component[section].(map[string]any)
	require.True(t, ok, "section %s", section)
	return values[key]
}

func configWithStrategy(strategy string) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: strategy}}
}

// TestRootOverridesApplyOncePerDeclaration verifies that a root-level overrides declaration is applied once to
// a component of a type without a type-level overrides chain, when one manifest or several sibling manifests
// declare the component, under every list merge strategy.
func TestRootOverridesApplyOncePerDeclaration(t *testing.T) {
	const root = "import: [catalog/*]\noverrides:\n  vars: {items: [root]}\n"
	sibling := func(componentType, vars string) string {
		return "components:\n  " + componentType + ":\n    app:\n      vars: " + vars + "\n"
	}
	single := func(componentType string) map[string]string {
		return map[string]string{
			"root.yaml": "overrides:\n  vars: {items: [root]}\n" + sibling(componentType, "{items: [base]}"),
		}
	}
	siblings := func(componentType string) map[string]string {
		return map[string]string{
			"root.yaml":      root,
			"catalog/a.yaml": sibling(componentType, "{items: [base]}"),
			"catalog/b.yaml": sibling(componentType, "{extra: b}"),
		}
	}
	strategies := map[string][]any{
		"append":  {"base", "root"},
		"merge":   {"base"}, // An overlapping list item that is not a map keeps the existing item.
		"replace": {"root"},
	}
	for _, componentType := range []string{"container", "helm", "packer"} {
		for layout, files := range map[string]map[string]string{"one manifest": single(componentType), "sibling manifests": siblings(componentType)} {
			for strategy, want := range strategies {
				t.Run(componentType+"/"+layout+"/"+strategy, func(t *testing.T) {
					components := processRootOverridesStack(t, configWithStrategy(strategy), files)
					app := finalComponent(t, components, componentType, "app")
					assert.Equal(t, want, sectionValue(t, app, "vars", "items"))
					overrides, ok := app["overrides"].(map[string]any)
					require.True(t, ok)
					assert.Equal(t, []any{"root"}, overrides["vars"].(map[string]any)["items"])
				})
			}
		}
	}
}

// TestRootOverridesKeepIntentionalDuplicates verifies that the values one declaration lists twice are kept.
func TestRootOverridesKeepIntentionalDuplicates(t *testing.T) {
	components := processRootOverridesStack(t, configWithStrategy("append"), map[string]string{
		"root.yaml":      "import: [catalog/*]\noverrides:\n  vars: {items: [root, root]}\n",
		"catalog/a.yaml": "components:\n  container:\n    app:\n      vars: {items: [base]}\n",
		"catalog/b.yaml": "components:\n  container:\n    app:\n      vars: {extra: b}\n",
	})
	assert.Equal(t, []any{"base", "root", "root"}, sectionValue(t, finalComponent(t, components, "container", "app"), "vars", "items"))
}

// TestRootOverridesApplyOnceAcrossImports verifies the precedence and the single application of the
// declarations of several manifests: an earlier import's own overrides that reach a later import, a manifest
// imported twice, and a custom component whose base is declared in a sibling manifest.
func TestRootOverridesApplyOnceAcrossImports(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  map[string][]any
	}{
		{
			name: "an earlier import's overrides reach a later import once",
			files: map[string]string{
				"root.yaml": "import: [a, b]\noverrides:\n  vars: {items: [root]}\n",
				"a.yaml":    "overrides:\n  vars: {items: [from-a]}\ncomponents:\n  container:\n    app:\n      vars: {items: [base]}\n",
				"b.yaml":    "components:\n  container:\n    app:\n      vars: {extra: b}\n",
			},
			want: map[string][]any{"app": {"base", "from-a", "root"}},
		},
		{
			name: "a manifest imported twice applies its overrides once",
			files: map[string]string{
				"root.yaml":   "import: [a, b]\noverrides:\n  vars: {items: [root]}\n",
				"a.yaml":      "import: [shared]\n",
				"b.yaml":      "import: [shared]\n",
				"shared.yaml": "overrides:\n  vars: {items: [shared]}\ncomponents:\n  container:\n    app:\n      vars: {name: app}\n",
			},
			want: map[string][]any{"app": {"shared", "root"}},
		},
		{
			name: "a base in a sibling manifest",
			files: map[string]string{
				"root.yaml":      "import: [catalog/*]\noverrides:\n  vars: {items: [root]}\n",
				"catalog/a.yaml": "components:\n  container:\n    base:\n      vars: {items: [base]}\n",
				"catalog/b.yaml": "components:\n  container:\n    app:\n      metadata: {inherits: [base]}\n    base:\n      vars: {extra: b}\n",
			},
			want: map[string][]any{"app": {"base", "root"}, "base": {"base", "root"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			components := processRootOverridesStack(t, configWithStrategy("append"), tc.files)
			for name, want := range tc.want {
				assert.Equal(t, want, sectionValue(t, finalComponent(t, components, "container", name), "vars", "items"), name)
			}
		})
	}
}

// TestRootOverridesKeepHelmTypeOverridesPrecedence verifies that `helm.overrides` still take precedence over
// the root-level overrides, which take precedence over the component's own overrides, when sibling manifests
// declare the component.
func TestRootOverridesKeepHelmTypeOverridesPrecedence(t *testing.T) {
	components := processRootOverridesStack(t, configWithStrategy("append"), map[string]string{
		"root.yaml":      "import: [catalog/*]\noverrides:\n  vars: {tier: root, team: root, items: [root]}\nhelm:\n  overrides:\n    vars: {tier: helm}\n",
		"catalog/a.yaml": "components:\n  helm:\n    app:\n      vars: {items: [base]}\n      overrides:\n        vars: {tier: own, team: own, owner: own}\n",
		"catalog/b.yaml": "components:\n  helm:\n    app:\n      vars: {extra: b}\n",
	})
	app := finalComponent(t, components, "helm", "app")
	assert.Equal(t, "helm", sectionValue(t, app, "vars", "tier"))
	assert.Equal(t, "root", sectionValue(t, app, "vars", "team"))
	assert.Equal(t, "own", sectionValue(t, app, "vars", "owner"))
	assert.Equal(t, []any{"base", "root"}, sectionValue(t, app, "vars", "items"))
}

// TestRootOverridesPinnedEditionKeepsComponentValues verifies that an edition pinned before root-level overrides
// reached every component type keeps the component's own values.
func TestRootOverridesPinnedEditionKeepsComponentValues(t *testing.T) {
	config := configWithStrategy("append")
	config.Edition = "2026-12-01"
	components := processRootOverridesStack(t, config, map[string]string{
		"root.yaml":      "import: [catalog/*]\noverrides:\n  vars: {items: [root]}\n",
		"catalog/a.yaml": "components:\n  container:\n    app:\n      vars: {items: [base]}\n",
		"catalog/b.yaml": "components:\n  container:\n    app:\n      vars: {extra: b}\n",
	})
	assert.Equal(t, []any{"base"}, sectionValue(t, finalComponent(t, components, "container", "app"), "vars", "items"))
}

var errUnencodableOverrides = errors.New("unencodable overrides")

// unencodableOverrides is a value whose YAML encoding fails.
type unencodableOverrides struct{}

func (unencodableOverrides) MarshalYAML() (any, error) {
	return nil, errUnencodableOverrides
}

func TestRootOverridesDeclarationsAndRecords(t *testing.T) {
	t.Run("an empty declaration is not recorded", func(t *testing.T) {
		assert.Empty(t, rootOverridesDeclaration("00000.", "a.yaml", nil))
	})

	t.Run("an import extends the position", func(t *testing.T) {
		chain := overridesChain{position: "00001."}.forImport(12)
		assert.Equal(t, "00001.00012.", chain.position)
	})

	t.Run("declarations combine by key", func(t *testing.T) {
		first := rootOverridesDeclaration("00000.", "a.yaml", map[string]any{"vars": map[string]any{"a": 1}})
		second := rootOverridesDeclaration("", "root.yaml", map[string]any{"vars": map[string]any{"b": 2}})
		union := unionRootOverrides(first, second, first)
		assert.Len(t, union, 2)
		assert.Contains(t, union, "00000."+rootOverridesPositionEnd)
		assert.Contains(t, union, rootOverridesPositionEnd)
	})

	t.Run("records decode in precedence order and repeated declarations apply once", func(t *testing.T) {
		declarations := unionRootOverrides(
			rootOverridesDeclaration("", "root.yaml", map[string]any{"vars": map[string]any{"from": "root"}}),
			rootOverridesDeclaration("00000.00000.", "shared.yaml", map[string]any{"vars": map[string]any{"from": "shared"}}),
			rootOverridesDeclaration("00001.00000.", "shared.yaml", map[string]any{"vars": map[string]any{"from": "shared"}}),
			rootOverridesDeclaration("00000.", "a.yaml", map[string]any{"vars": map[string]any{"from": "a"}}),
		)
		records, err := encodeRootOverrides(declarations)
		require.NoError(t, err)
		records["ignored"] = 42

		decoded, err := recordedRootOverrides(records)
		require.NoError(t, err)
		require.Len(t, decoded, 3)
		assert.Equal(t, map[string]any{"vars": map[string]any{"from": "a"}}, decoded[0])
		assert.Equal(t, map[string]any{"vars": map[string]any{"from": "shared"}}, decoded[1])
		assert.Equal(t, map[string]any{"vars": map[string]any{"from": "root"}}, decoded[2])
	})

	t.Run("an invalid record is reported", func(t *testing.T) {
		_, err := recordedRootOverrides(map[string]any{rootOverridesPositionEnd: "overrides: [unterminated"})
		assert.ErrorIs(t, err, errUtils.ErrInvalidOverridesSection)
		err = foldRootOverridesIntoComponent(nil, map[string]any{rootOverridesKey: map[string]any{rootOverridesPositionEnd: "{"}})
		assert.ErrorIs(t, err, errUtils.ErrInvalidOverridesSection)
	})

	t.Run("a declaration that cannot be encoded is reported", func(t *testing.T) {
		_, err := encodeRootOverrides(map[string]any{rootOverridesPositionEnd: map[string]any{"overrides": unencodableOverrides{}}})
		assert.ErrorIs(t, err, errUtils.ErrInvalidOverridesSection)
		assert.ErrorIs(t, err, errUnencodableOverrides)
	})

	t.Run("an invalid record fails the built-in fold", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{
			"helm":      map[string]any{"app": map[string]any{rootOverridesKey: map[string]any{rootOverridesPositionEnd: "{"}}},
			"container": map[string]any{"app": map[string]any{rootOverridesKey: map[string]any{rootOverridesPositionEnd: "{"}}},
		}}
		err := foldRootOverridesForBuiltInTypes(nil, stack)
		assert.ErrorIs(t, err, errUtils.ErrInvalidOverridesSection)
		_, kept := stack["components"].(map[string]any)["container"].(map[string]any)["app"].(map[string]any)[rootOverridesKey]
		assert.True(t, kept, "custom types fold after inheritance")
	})
}
