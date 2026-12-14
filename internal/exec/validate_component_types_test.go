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

// writeValidateTypesProject writes a project with one component of every native
// type `validate component` supports, each with a JSON Schema validation.
func writeValidateTypesProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"atmos.yaml": `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
  helmfile:
    base_path: "components/helmfile"
  packer:
    base_path: "components/packer"
  helm:
    base_path: "components/helm"
  kubernetes:
    base_path: "components/kubernetes"
  "aws/cloudformation":
    base_path: "components/cloudformation"
schemas:
  jsonschema:
    base_path: "schemas"
stacks:
  base_path: "stacks"
  included_paths:
    - "*.yaml"
  name_template: "{{ .vars.stage }}"
`,
		filepath.Join("schemas", "stage.json"): `{"type": "object", "properties": {"vars": {"type": "object", "required": ["stage"]}}}`,
		filepath.Join("stacks", "dev.yaml"): `vars:
  stage: dev
settings:
  validation:
    stage:
      schema_type: jsonschema
      schema_path: stage.json
components:
  terraform:
    tf-app: {}
  helmfile:
    hf-app: {}
  packer:
    pk-app: {}
  helm:
    helm-app: {}
  kubernetes:
    k8s-app: {}
  aws/cloudformation:
    cfn-app:
      stack_name: cfn-app
      template: "Resources: {}"
    cfn-invalid:
      stack_name: cfn-invalid
      template: "Resources: {}"
      settings:
        validation:
          owner:
            schema_type: jsonschema
            schema_path: owner.json
`,
		filepath.Join("schemas", "owner.json"): `{"type": "object", "properties": {"vars": {"type": "object", "required": ["owner"]}}}`,
		filepath.Join("stacks", "broken.yaml"): `vars:
  stage: broken
components:
  helm:
    helm-broken:
      vars:
        name: '{{ fail "broken template" }}'
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return dir
}

// `validate component` finds components of every native type, not only
// terraform, helmfile, and packer.
func TestExecuteValidateComponent_FindsEveryNativeType(t *testing.T) {
	t.Chdir(writeValidateTypesProject(t))
	info := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(info, true)
	require.NoError(t, err)

	for _, component := range []string{"tf-app", "hf-app", "pk-app", "helm-app", "k8s-app", "cfn-app"} {
		t.Run(component, func(t *testing.T) {
			ok, err := ExecuteValidateComponent(&atmosConfig, info, component, "dev", "", "", nil, 0)
			require.NoError(t, err)
			assert.True(t, ok)
		})
	}

	t.Run("missing component", func(t *testing.T) {
		_, err := ExecuteValidateComponent(&atmosConfig, info, "missing", "dev", "", "", nil, 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	})

	t.Run("processing error of the defining type is not hidden", func(t *testing.T) {
		// helm-broken is found under helm, whose processing fails; the lookup misses of the
		// other types must not replace that error with "component not found".
		_, err := ExecuteValidateComponent(&atmosConfig, info, "helm-broken", "broken", "", "", nil, 0)
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrInvalidComponent)
		assert.Contains(t, err.Error(), "broken template")
	})

	t.Run("validation runs against the found component", func(t *testing.T) {
		ok, err := ExecuteValidateComponent(&atmosConfig, info, "cfn-invalid", "dev", "", "", nil, 0)
		assert.False(t, ok)
		require.Error(t, err)
	})
}
