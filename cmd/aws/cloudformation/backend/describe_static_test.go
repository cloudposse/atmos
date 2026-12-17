package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
)

// A dry run reads the component with Go templates rendered, so it reports the
// real bucket name, while YAML functions stay unevaluated.
func TestDescribeComponentStatic_RendersTemplates(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(name, content string) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("atmos.yaml", `base_path: "./"
components:
  "aws/cloudformation":
    base_path: "components/cloudformation"
stacks:
  base_path: "stacks"
  included_paths:
    - "*.yaml"
  name_template: "{{ .vars.stage }}"
`)
	writeFile(filepath.Join("stacks", "dev.yaml"), `vars:
  stage: dev
  namespace: acme
components:
  aws/cloudformation:
    app:
      stack_name: app
      provision:
        targets:
          artifacts:
            kind: aws/s3
            bucket: "{{ .vars.namespace }}-cfn-artifacts"
            region: !env ATMOS_TEST_UNSET_REGION_VARIABLE
`)
	t.Chdir(dir)

	section, err := (&defaultConfigInitializer{}).DescribeComponentStatic("app", "dev")
	require.NoError(t, err)
	provision, ok := section[cfg.ProvisionSectionName].(map[string]any)
	require.True(t, ok)
	artifacts := provision["targets"].(map[string]any)["artifacts"].(map[string]any)
	assert.Equal(t, "acme-cfn-artifacts", artifacts["bucket"])
	assert.NotEqual(t, "", artifacts["region"], "YAML functions are not evaluated")
}
