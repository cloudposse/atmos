package exec

import (
	"fmt"
	"strings"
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

func TestBoundListBaseReplacementOrigins(t *testing.T) {
	const manifest = `name: prod
components:
  terraform:
    a:
      metadata: {type: abstract}
      vars:
        items:
          - A
    b:
      metadata: {type: abstract}
      settings: {list_merge_strategy: %s}
      vars:
        %s
%s
    c:
      metadata: {type: abstract}
      settings: {list_merge_strategy: %s}
      vars:
        items:
          - C
    app:
      metadata: {inherits: [%s]}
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
`
	origins := map[string]string{
		"D": `defaults\.tfcomponent\.hcl:7\b`,
		"A": `prod\.yaml:8\b`, "B": `prod\.yaml:13\b`, "E": `prod\.yaml:14\b`,
		"C": `prod\.yaml:20\b`, "L": `prod\.yaml:34\b`,
	}
	for _, tc := range []struct {
		name, b, c, bVars, inherits string
		want                        []string
	}{
		{"equal positional bases", "merge", "append", "items: [B]", "a,b", []string{"D", "A", "L"}},
		{"longer positional base", "merge", "append", "items: [B,\n          E]", "a,b", []string{"D", "A", "E", "L"}},
		{"shorter positional base", "append", "merge", "items: [B]", "a,b,c", []string{"D", "A", "B", "L"}},
		{"replace then positional", "replace", "merge", "items: [B]", "a,b,c", []string{"D", "B", "L"}},
		{"positional then append", "merge", "append", "items: [B,\n          E]", "a,b,c", []string{"D", "A", "E", "C", "L"}},
		{"replace", "replace", "append", "items: [B]", "a,b", []string{"D", "B", "L"}},
		{"replace then append", "replace", "append", "items: [B]", "a,b,c", []string{"D", "B", "C", "L"}},
		{"append then replace", "append", "replace", "items: [B]", "a,b,c", []string{"D", "C", "L"}},
		{"all append", "append", "append", "items: [B]", "a,b,c", []string{"D", "A", "B", "C", "L"}},
		{"empty replacement", "replace", "append", "items: []", "a,b,c", []string{"D", "C", "L"}},
		{"unrelated replacement", "replace", "append", "other: [B]", "a,b,c", []string{"D", "A", "C", "L"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstLine, secondLine, _ := strings.Cut(tc.bVars, "\n")
			config := bindingTestConfig(t, fmt.Sprintf(manifest, tc.b, firstLine, secondLine, tc.c, tc.inherits))
			config.TrackProvenance = true
			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
				AtmosConfig: &config, Component: "app", ComponentType: "terraform", Stack: "prod", ProcessTemplates: true, ProcessYamlFunctions: true,
			})
			require.NoError(t, err)
			vars := result.ComponentSection["vars"].(map[string]any)
			items := vars["items"].([]any)
			require.Len(t, items, len(tc.want))
			for i, item := range tc.want {
				require.Equal(t, item, items[i])
			}
			text := p.RenderComponentProvenance(map[string]any{"vars": vars}, result.MergeContext, &config, result.StackFile, result.ComponentSection)
			for _, item := range tc.want {
				require.Regexp(t, "- "+item+`[^\n]*`+origins[item], text)
			}
		})
	}
}

func TestNestedPositionalListOrigins(t *testing.T) {
	const manifest = `name: prod
components:
  terraform:
    a:
      metadata: {type: abstract}
      vars:
        items:
          - options:
              - A0
              - A1
            label: before
            rows:
              - keep: kept
                edit: old
    b:
      metadata: {type: abstract}
      settings: {list_merge_strategy: merge}
      vars:
        items:
          - options:
              - B0
            label: after
            rows:
              - edit: new
              - extra: added
    app:
      metadata: {inherits: [a,b]}
      settings:
        list_merge_strategy: append
        configuration:
          provider: adapter
          stack_variable_inputs:
            items:
              name: values
              default: [D]
              default_origin: {file: defaults.tfcomponent.hcl, line: 7}
`
	config := bindingTestConfig(t, manifest)
	config.TrackProvenance = true
	result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
		AtmosConfig: &config, Component: "app", ComponentType: "terraform", Stack: "prod", ProcessTemplates: true, ProcessYamlFunctions: true,
	})
	require.NoError(t, err)
	vars := result.ComponentSection["vars"].(map[string]any)
	require.Equal(t, []any{"D", map[string]any{
		"options": []any{"A0", "A1"}, "label": "after",
		"rows": []any{map[string]any{"keep": "kept", "edit": "new"}, map[string]any{"extra": "added"}},
	}}, vars["items"])
	text := p.RenderComponentProvenance(map[string]any{"vars": vars}, result.MergeContext, &config, result.StackFile, result.ComponentSection)
	for _, tc := range []struct {
		value string
		line  int
	}{
		{"- A0", 9}, {"- A1", 10}, {"label: after", 22}, {"keep: kept", 13}, {"edit: new", 24}, {"extra: added", 25},
	} {
		require.Regexp(t, fmt.Sprintf(`%s[^\n]*prod\.yaml:%d\b`, tc.value, tc.line), text)
	}
}
