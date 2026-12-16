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

// deferredLocalsStack declares a component whose own locals can only be resolved with the component's context,
// and templates that read root, section, and component locals with functions and variables.
const deferredLocalsStack = `locals:
  name: root
  only_root: kept
vars:
  stage: dev
terraform:
  locals:
    name: section
components:
  terraform:
    deferred:
      locals:
        later: "{{ .atmos_component }}"
      vars:
        label: "{{ .locals.name }}-{{ .atmos_component }}"
        root: "{{ .locals.only_root }}-{{ .atmos_component }}"
    funcs:
      vars:
        upper: "{{ upper .locals.name }}"
        root_var: "{{ $.locals.name }}"
        scope_var: "{{ $scope := . }}{{ $scope.locals.name }}"
`

// writeDeferredLocalsProject writes a project with the deferred locals manifest.
func writeDeferredLocalsProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"atmos.yaml": scopedLocalsAtmosYAML,
		filepath.Join("stacks", "deploy", "dev.yaml"):                   deferredLocalsStack,
		filepath.Join("components", "terraform", "deferred", "main.tf"): "",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return dir
}

// TestScopedLocals_DeferredComponentLocalsKeepParentLocals verifies that a component whose own locals can only be
// resolved later with its full context still sees the root and section locals in that later render, with the
// section local overriding the root local of the same name.
func TestScopedLocals_DeferredComponentLocalsKeepParentLocals(t *testing.T) {
	isolateUserDirs(t)
	t.Chdir(writeDeferredLocalsProject(t))

	vars := describeScopedLocalsVars(t, "deferred")

	assert.Equal(t, "section-deferred", vars["label"])
	assert.Equal(t, "kept-deferred", vars["root"])
}

// TestScopedLocals_FunctionsAndVariablesSeeScopedLocals verifies that a template calling a template function
// over a local, or reading a local through a variable that holds the data, sees the section local.
func TestScopedLocals_FunctionsAndVariablesSeeScopedLocals(t *testing.T) {
	isolateUserDirs(t)
	t.Chdir(writeDeferredLocalsProject(t))

	vars := describeScopedLocalsVars(t, "funcs")

	assert.Equal(t, "SECTION", vars["upper"])
	assert.Equal(t, "section", vars["root_var"])
	assert.Equal(t, "section", vars["scope_var"])
}

// TestScopeComponentLocals_DeferredLocalsLayering verifies the locals a deferred component keeps: its own
// declarations over the root and section locals, which are not modified.
func TestScopeComponentLocals_DeferredLocalsLayering(t *testing.T) {
	in := &manifestLocalsInput{
		relativeFilePath: "deploy/dev.yaml",
		delims:           delimiters.Default(),
		context:          map[string]any{"locals": map[string]any{"name": "root"}},
	}
	typeLocals := map[string]any{"name": "section", "shared": "section"}
	component := map[string]any{
		"locals": map[string]any{"later": "{{ .atmos_component }}", "shared": "component"},
		"vars":   map[string]any{"label": "{{ .locals.name }}-{{ .atmos_component }}"},
	}

	require.NoError(t, scopeComponentLocals(&schema.AtmosConfiguration{}, in, component, typeLocals))

	assert.Equal(t, map[string]any{"later": "{{ .atmos_component }}", "shared": "component", "name": "section"}, component["locals"])
	assert.Equal(t, map[string]any{"name": "section", "shared": "section"}, typeLocals, "the section locals are not modified")
	assert.Equal(t, "{{ .locals.name }}-{{ .atmos_component }}", component["vars"].(map[string]any)["label"])

	t.Run("locals that are not a map are left as written", func(t *testing.T) {
		invalid := map[string]any{"locals": "not-a-map"}
		require.NoError(t, scopeComponentLocals(&schema.AtmosConfiguration{}, in, invalid, typeLocals))
		assert.Equal(t, "not-a-map", invalid["locals"])
	})
}
