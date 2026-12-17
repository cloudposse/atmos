package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	u "github.com/cloudposse/atmos/pkg/utils"
)

func TestRenderManifestSchemaErrorItems_IncludeAndTypeMismatch(t *testing.T) {
	position := u.Position{Line: 10, Column: 14}
	includeItem := manifestSchemaErrorItem{
		path: "components.kubernetes.demo.paths", position: position,
		message: manifestSchemaErrorMessage("does not match pattern '^!include'"), includeRef: true,
	}
	typeItem := manifestSchemaErrorItem{types: &manifestSchemaTypeAlternatives{
		path: "components.kubernetes.demo.paths", position: position, got: "string", expected: []string{"array"},
	}}

	t.Run("type mismatch carries the include guidance in one finding", func(t *testing.T) {
		rendered := renderManifestSchemaErrorItems("demo.yaml", []manifestSchemaErrorItem{includeItem, typeItem})
		require.Len(t, rendered, 1)
		assert.Equal(t,
			"- demo.yaml:10:14: error: components.kubernetes.demo.paths: expected array, but got string; file references must use the !include YAML tag",
			rendered[0])
	})

	t.Run("include finding alone is kept", func(t *testing.T) {
		rendered := renderManifestSchemaErrorItems("demo.yaml", []manifestSchemaErrorItem{includeItem})
		require.Len(t, rendered, 1)
		assert.Equal(t, "- demo.yaml:10:14: error: components.kubernetes.demo.paths: file references must use the !include YAML tag", rendered[0])
	})

	t.Run("type mismatch without an include branch is unchanged", func(t *testing.T) {
		rendered := renderManifestSchemaErrorItems("demo.yaml", []manifestSchemaErrorItem{typeItem})
		require.Len(t, rendered, 1)
		assert.Equal(t, "- demo.yaml:10:14: error: components.kubernetes.demo.paths: expected array, but got string", rendered[0])
	})

	t.Run("a more specific finding still wins over the type mismatch", func(t *testing.T) {
		specific := manifestSchemaErrorItem{path: "components.kubernetes.demo.paths", position: position, message: "value is too long"}
		rendered := renderManifestSchemaErrorItems("demo.yaml", []manifestSchemaErrorItem{includeItem, typeItem, specific})
		assert.Equal(t, []string{
			"- demo.yaml:10:14: error: components.kubernetes.demo.paths: file references must use the !include YAML tag",
			"- demo.yaml:10:14: error: components.kubernetes.demo.paths: value is too long",
		}, rendered)
	})
}

func TestIsManifestSchemaIncludePattern(t *testing.T) {
	assert.True(t, isManifestSchemaIncludePattern("does not match pattern '^!include'"))
	assert.True(t, isManifestSchemaIncludePattern("does not match pattern '^!(include|unset)'"))
	assert.False(t, isManifestSchemaIncludePattern("does not match pattern '^component'"))
}

// TestValidateStacks_StringWhereListExpected verifies that a string given where a list (or an
// !include file reference) is expected reports the expected type, not only the !include rule.
func TestValidateStacks_StringWhereListExpected(t *testing.T) {
	manifest := "vars:\n  stage: dev\ncomponents:\n  kubernetes:\n    demo:\n      paths: manifests/app.yaml\n"
	err := validateStacksProject(t, "", manifest)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "components.kubernetes.demo.paths: expected array, but got string; file references must use the !include YAML tag")
}
