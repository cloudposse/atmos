package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// writeScopedLocalsManifest writes a project whose dev stack is the given manifest, with a component folder for
// each named component.
func writeScopedLocalsManifest(t *testing.T, manifest string, components ...string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"atmos.yaml": scopedLocalsAtmosYAML,
		filepath.Join("stacks", "deploy", "dev.yaml"): manifest,
	}
	for _, component := range components {
		files[filepath.Join("components", "terraform", component, "main.tf")] = ""
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return dir
}

// mixedLocalsManifest declares a component template that reads a section local and a component var. A sibling
// that reads the component name makes the whole-manifest render fail when withSibling is set.
func mixedLocalsManifest(withSibling bool) string {
	manifest := `locals:
  name: root
vars:
  stage: dev
  tier: base
terraform:
  locals:
    name: section
components:
  terraform:
    mixed:
      vars:
        tier: app
        label: "{{ .locals.name }}-{{ .vars.tier }}"
        tier_ref: "{{ .vars.tier }}"
        indexed: '{{ index . "locals" "name" }}'
`
	if withSibling {
		manifest += `    sibling:
      vars:
        component: "{{ .atmos_component }}"
`
	}
	return manifest
}

// TestScopedLocals_MixedTemplateFollowsTheManifestRender verifies that a template reading a scoped local and a
// var binds the var to the manifest's vars when the whole manifest renders at load time, and to the component's
// vars when that render is deferred to the component, as such a template did before locals were scoped. A plain
// reference to a var binds to the manifest's vars in both cases.
func TestScopedLocals_MixedTemplateFollowsTheManifestRender(t *testing.T) {
	t.Run("the whole manifest renders at load time", func(t *testing.T) {
		isolateUserDirs(t)
		t.Chdir(writeScopedLocalsManifest(t, mixedLocalsManifest(false), "mixed"))

		vars := describeScopedLocalsVars(t, "mixed")

		assert.Equal(t, "base", vars["tier_ref"])
		assert.Equal(t, "section-base", vars["label"])
		assert.Equal(t, "section", vars["indexed"])
	})

	t.Run("the manifest render is deferred to the component", func(t *testing.T) {
		isolateUserDirs(t)
		t.Chdir(writeScopedLocalsManifest(t, mixedLocalsManifest(true), "mixed", "sibling"))

		vars := describeScopedLocalsVars(t, "mixed")

		assert.Equal(t, "base", vars["tier_ref"])
		assert.Equal(t, "section-app", vars["label"])
		assert.Equal(t, "section", vars["indexed"])
	})
}

// TestScopedLocals_DeferredComponentLocalsKeepSectionLocals verifies that a component whose own locals can only
// be resolved later still reads a section local, not the root local of the same name, in a template that does
// not read the component's own locals.
func TestScopedLocals_DeferredComponentLocalsKeepSectionLocals(t *testing.T) {
	isolateUserDirs(t)
	t.Chdir(writeScopedLocalsManifest(t, `locals:
  name: root
vars:
  stage: dev
terraform:
  locals:
    name: section
components:
  terraform:
    deferred:
      locals:
        later: "{{ .settings.missing }}"
      vars:
        name: "{{ .locals.name }}"
`, "deferred"))

	vars := describeScopedLocalsVars(t, "deferred")

	assert.Equal(t, "section", vars["name"])
}

// TestScopedLocals_DeferredLocalsAndInputs covers how templates that read deferred component locals are
// recognized and how the manifest input is prepared when the whole-manifest render is deferred.
func TestScopedLocals_DeferredLocalsAndInputs(t *testing.T) {
	in := &manifestLocalsInput{delims: delimiters.Default(), deferredLocals: map[string]bool{"later": true}}

	t.Run("reads a deferred local", func(t *testing.T) {
		assert.True(t, readsDeferredLocal("{{ .locals.later }}", in))
		assert.True(t, readsDeferredLocal(`{{ index .locals "later" }}`, in), "an indirect access may read it")
		assert.True(t, readsDeferredLocal("{{ .locals.later }", in), "a template that does not parse is left as written")
		assert.False(t, readsDeferredLocal("{{ .locals.name }}-{{ .vars.stage }}", in))
		assert.False(t, readsDeferredLocal("{{ .locals.later }}", &manifestLocalsInput{delims: delimiters.Default()}))
	})

	t.Run("a template that reads a deferred local is left as written", func(t *testing.T) {
		scoped := map[string]any{"locals": map[string]any{"later": "section", "name": "section"}}
		config := &schema.AtmosConfiguration{}
		assert.Equal(t, "{{ .locals.later }}", renderLocalsString(config, in, "{{ .locals.later }}", scoped))
		assert.Equal(t, "section", renderLocalsString(config, in, "{{ .locals.name }}", scoped))
	})

	t.Run("mentions locals", func(t *testing.T) {
		assert.True(t, mentionsLocals("{{ .locals.name }}"))
		assert.True(t, mentionsLocals(`{{ index . "locals" "name" }}`))
		assert.True(t, mentionsLocals("{{ index . `locals` \"name\" }}"))
		assert.False(t, mentionsLocals("{{ .vars.stage }}"))
	})

	t.Run("deferred manifest input", func(t *testing.T) {
		config := &schema.AtmosConfiguration{}
		assert.Equal(t, "rendered", deferredManifestTemplateInput(config, nil, "rendered"))

		notYAML := &manifestLocalsInput{yamlContent: "{{ if }}: [", filePath: "dev.yaml", delims: delimiters.Default(), context: map[string]any{}}
		assert.Equal(t, notYAML.yamlContent, deferredManifestTemplateInput(config, notYAML, "rendered"))

		cyclic := &manifestLocalsInput{
			yamlContent: "locals:\n  a: x\ncomponents:\n  terraform:\n    c:\n      locals:\n        p: \"{{ .locals.q }}\"\n        q: \"{{ .locals.p }}\"\n",
			filePath:    "dev.yaml", relativeFilePath: "dev.yaml", delims: delimiters.Default(),
			context: map[string]any{"locals": map[string]any{"a": "x"}},
		}
		assert.Equal(t, "rendered", deferredManifestTemplateInput(config, cyclic, "rendered"), "an input that fails again keeps the rendered manifest")
	})
}
