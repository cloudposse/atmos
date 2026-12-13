package exec

import (
	"testing"

	"github.com/stretchr/testify/require"

	p "github.com/cloudposse/atmos/pkg/provenance"
)

func TestBoundListMergedOrigins(t *testing.T) {
	const component = `components:
  terraform:
    base:
      metadata:
        type: abstract
      vars:
        items:
          - B
    app:
      metadata:
        inherits: [base]
      settings:
        list_merge_strategy: append
        configuration:
          provider: adapter
          stack_variable_inputs:
            items:
              name: values
              default: [D]
              default_origin: {file: defaults.tfcomponent.hcl, line: 7}
      vars:
        items:
          - L
      overrides:
        vars:
          items:
            - O
`
	const globals = `vars:
  values:
    - G1
    - G2
terraform:
  vars:
    values:
      - T1
`
	for _, tc := range []struct {
		name, prefix string
		want         []any
		origins      []string
	}{
		{"positional scalars", globals, []any{"G1", "G2", "B", "L", "O"}, []string{`- G1[^\n]*prod\.yaml:4\b`, `- G2[^\n]*prod\.yaml:5\b`}},
		{"component layers", "", []any{"D", "B", "L", "O"}, []string{`- D[^\n]*defaults\.tfcomponent\.hcl:7\b`, `- B[^\n]*prod\.yaml:9\b`, `- L[^\n]*prod\.yaml:24\b`, `- O[^\n]*prod\.yaml:28\b`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := bindingTestConfig(t, "name: prod\n"+tc.prefix+component)
			config.Settings.ListMergeStrategy = "merge"
			config.TrackProvenance = true
			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
				AtmosConfig: &config, Component: "app", ComponentType: "terraform", Stack: "prod", ProcessTemplates: true, ProcessYamlFunctions: true,
			})
			require.NoError(t, err)
			vars := result.ComponentSection["vars"].(map[string]any)
			require.Equal(t, tc.want, vars["items"])
			text := p.RenderComponentProvenance(map[string]any{"vars": vars}, result.MergeContext, &config, result.StackFile, result.ComponentSection)
			for _, pattern := range tc.origins {
				require.Regexp(t, pattern, text)
			}
		})
	}
}
