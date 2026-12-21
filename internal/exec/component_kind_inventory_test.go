package exec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func componentKindFixture(t *testing.T, manifest string) *schema.AtmosConfiguration {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	require.NoError(t, os.Mkdir("stacks", 0o755))
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
commands:
  - name: report
    component:
      type: inventorytest
    steps: ["echo ok"]
`), 0o600))
	require.NoError(t, os.WriteFile("stacks/dev.yaml", []byte("name: dev\ncomponents:\n"+manifest), 0o600))
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return &config
}

func TestComponentKindUnknownInventory(t *testing.T) {
	config := componentKindFixture(t, `  terraform:
    actual: {vars: {stage: dev}}
  terrafrom:
    typo: {vars: {stage: dev}}
`)
	require.ErrorContains(t, ValidateStacks(config), "terrafrom")
	_, err := ExecuteDescribeStacks(config, "", nil, nil, nil, false, false, false, false, nil, nil)
	require.ErrorContains(t, err, "terrafrom")
}

func TestComponentKindDeclaredCommand(t *testing.T) {
	config := componentKindFixture(t, `  inventorytest:
    demo: {vars: {app: store}}
`)
	stacks, err := ExecuteDescribeStacks(config, "", nil, nil, nil, false, false, false, false, nil, nil)
	require.NoError(t, err)
	require.Contains(t, stacks["dev"].(map[string]any)["components"], "inventorytest")
	result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: config, Stack: "dev", Component: "demo"})
	require.NoError(t, err)
	require.Equal(t, "inventorytest", result.ComponentSection[cfg.ComponentTypeSectionName])
	require.Equal(t, "store", result.ComponentSection["vars"].(map[string]any)["app"])
}

func TestComponentKindAnsibleSource(t *testing.T) {
	config := componentKindFixture(t, `  ansible:
    demo:
      source: {uri: ./library, version: pinned}
      provision: {workdir: {enabled: true}}
`)
	stacks, err := ExecuteDescribeStacks(config, "", nil, nil, nil, false, false, false, false, nil, nil)
	require.NoError(t, err)
	components := stacks["dev"].(map[string]any)["components"].(map[string]any)
	demo := components["ansible"].(map[string]any)["demo"].(map[string]any)
	require.Equal(t, map[string]any{"uri": "./library", "version": "pinned"}, demo["source"])
	require.Equal(t, map[string]any{"workdir": map[string]any{"enabled": true}}, demo["provision"])
}

func TestComponentKindUnknownOnly(t *testing.T) {
	config := componentKindFixture(t, `  terrafrom:
    typo: {vars: {stage: dev}}
`)
	_, err := ExecuteDescribeStacks(config, "", nil, nil, nil, false, false, false, false, nil, nil)
	require.ErrorContains(t, err, "terrafrom")
}
