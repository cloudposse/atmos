package provenance

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestBoundInputProvenance(t *testing.T) {
	t.Parallel()
	data := map[string]any{
		"atmos_component": "network",
		"inheritance":     []any{"base-network"},
		"vars":            map[string]any{"network_cidr": "winning", "options": map[string]any{"owner": "platform", "size": 9}},
		"settings": map[string]any{
			"configuration": map[string]any{
				schema.ConfigurationOwnedKey: true,
				"stack_variable_inputs": map[string]any{
					"network_cidr": map[string]any{"name": "cidr", "default_origin": map[string]any{"file": "main.tfcomponent.hcl", "line": int64(5)}},
					"options":      map[string]any{"name": "settings"},
				},
			},
		},
	}
	for _, base := range []string{"base.yaml", "base.atmos.hcl"} {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			ctx := m.NewMergeContext()
			ctx.EnableProvenance()
			record := func(path, file string, line int) {
				ctx.RecordProvenance(path, m.ProvenanceEntry{File: file, Line: line})
			}
			require.Regexp(t, `network_cidr: winning[^\n]*\[default\] main\.tfcomponent\.hcl:5`, RenderComponentProvenance(data, ctx, nil, "outer.yaml", data))
			record("components.terraform.base-network.vars.options.owner", "base-component.yaml", 12)
			record("vars.settings.owner", base, 3)
			record("vars.settings.size", base, 4)
			output := RenderComponentProvenance(data, ctx, nil, "outer.yaml", data)
			require.Regexp(t, `owner: platform[^\n]*base-component\.yaml:12`, output)
			require.Regexp(t, `size: 9[^\n]*`+regexp.QuoteMeta(base)+`:4`, output)
			record("vars.cidr", base, 1)
			record("vars.cidr", "over.yaml", 2)
			// The outer manifest re-emitted the merged map, without authoring cidr.
			record("vars.cidr", "outer.yaml", 0)
			record("components.terraform.other.vars.network_cidr", "other.yaml", 8)
			line := `network_cidr: winning[^\n]*over\.yaml:2`
			require.Regexp(t, line, RenderComponentProvenance(data, ctx, nil, "outer.yaml", data))

			record("components.terraform.base-network.vars.network_cidr", "base-component.yaml", 11)
			require.Regexp(t, `network_cidr: winning[^\n]*base-component\.yaml:11`, RenderComponentProvenance(data, ctx, nil, "outer.yaml", data))
			record("components.terraform.network.vars.network_cidr", "component.yaml", 7)
			require.Regexp(t, `network_cidr: winning[^\n]*component\.yaml:7`, RenderComponentProvenance(data, ctx, nil, "outer.yaml", data))
			record("overrides.vars.network_cidr", "overrides.yaml", 5)
			require.Regexp(t, `network_cidr: winning[^\n]*overrides\.yaml:5`, RenderComponentProvenance(data, ctx, nil, "outer.yaml", data))
		})
	}
}

func TestAppendedBoundListProvenance(t *testing.T) {
	data := map[string]any{
		"atmos_component": "app",
		"vars":            map[string]any{"items": []any{"default", "local"}},
		"settings": map[string]any{"list_merge_strategy": "append", "configuration": map[string]any{
			schema.ConfigurationOwnedKey: true,
			"stack_variable_inputs":      map[string]any{"items": map[string]any{"name": "values", "default": []any{"default"}, "default_origin": map[string]any{"file": "defaults.tfcomponent.hcl", "line": 2}}},
		}},
	}
	ctx := m.NewMergeContext()
	ctx.EnableProvenance()
	ctx.RecordProvenance("components.terraform.app.vars.items[0]", m.ProvenanceEntry{File: "prod.yaml", Line: 8})
	text := RenderComponentProvenance(data, ctx, nil, "prod.yaml", data)
	require.Regexp(t, `- default[^\n]*\[default\] defaults.tfcomponent.hcl:2`, text)
	require.Regexp(t, `- local[^\n]*prod.yaml:8`, text)
}

func TestAppendedListAuthoredOrigins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		defaults, values  []any
		global, terraform []any
		stackStrategy     string
		want              []string
	}{
		{"combined stack prefix", []any{"D"}, []any{"G1", "G2", "T1", "T2", "local"}, []any{"G1", "G2"}, []any{"T1", "T2"}, m.ListMergeStrategyAppend, []string{`- G1[^\n]*stack.yaml:3`, `- G2[^\n]*stack.yaml:4`, `- T1[^\n]*terraform.yaml:3`, `- T2[^\n]*terraform.yaml:4`}},
		{"terraform replaces global", []any{"D"}, []any{"T1", "local"}, []any{"G1", "G2"}, []any{"T1"}, m.ListMergeStrategyReplace, []string{`- T1[^\n]*terraform.yaml:3`}},
		{"terraform merges by index", []any{"D"}, []any{"T1", "G2", "local"}, []any{"G1", "G2"}, []any{"T1"}, m.ListMergeStrategyMerge, []string{`- T1[^\n]*terraform.yaml:3`, `- G2[^\n]*stack.yaml:4`}},
		{"explicit global", []any{"D"}, []any{"S", "local"}, []any{"S"}, nil, m.ListMergeStrategyAppend, []string{`- S[^\n]*stack.yaml:3`}},
		{"explicit terraform", []any{"D"}, []any{"S", "local"}, nil, []any{"S"}, m.ListMergeStrategyAppend, []string{`- S[^\n]*terraform.yaml:3`}},
		{"empty default with explicit stack list", []any{}, []any{"S", "local"}, []any{"S"}, nil, m.ListMergeStrategyAppend, []string{`- S[^\n]*stack.yaml:3`}},
		{"empty authored stack list", []any{}, []any{"local"}, []any{}, nil, m.ListMergeStrategyAppend, []string{`- local[^\n]*component.yaml:8`}},
		{"global list with empty terraform list", []any{}, []any{"S", "local"}, []any{"S"}, []any{}, m.ListMergeStrategyAppend, []string{`- S[^\n]*stack.yaml:3`}},
		{"terraform replaces global before component append", []any{"D"}, []any{"local"}, []any{"G"}, []any{}, m.ListMergeStrategyReplace, []string{`- local[^\n]*component.yaml:8`}},
		{"empty global with terraform list", []any{}, []any{"S", "local"}, []any{}, []any{"S"}, m.ListMergeStrategyAppend, []string{`- S[^\n]*terraform.yaml:3`}},
		{"both scopes empty override default", []any{"D"}, []any{"local"}, []any{}, []any{}, m.ListMergeStrategyAppend, []string{`- local[^\n]*component.yaml:8`}},
		{"empty default", []any{}, []any{"local"}, nil, nil, m.ListMergeStrategyAppend, []string{`- local[^\n]*component.yaml:8`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := m.NewMergeContext()
			ctx.EnableProvenance()
			ctx.RecordProvenance("components.terraform.app.vars.items[0]", m.ProvenanceEntry{File: "component.yaml", Line: 8})
			recordList := func(path, file string, values []any) {
				if values == nil {
					return
				}
				ctx.RecordProvenance(path, *m.NewProvenanceEntry(m.ProvenanceEntryParams{File: file, Line: 2, Value: values}))
				for i := range values {
					ctx.RecordProvenance(path+"["+strconv.Itoa(i)+"]", m.ProvenanceEntry{File: file, Line: 3 + i})
				}
			}
			recordList("vars.values", "stack.yaml", tc.global)
			recordList("terraform.vars.values", "terraform.yaml", tc.terraform)
			data := map[string]any{"atmos_component": "app", "vars": map[string]any{"items": tc.values}, "settings": map[string]any{
				"list_merge_strategy": "append", "configuration": map[string]any{schema.ConfigurationOwnedKey: true, "stack_variable_inputs": map[string]any{
					"items": map[string]any{"name": "values", "default": tc.defaults, "default_origin": map[string]any{"file": "defaults.tfcomponent.hcl", "line": 2}},
				}},
			}}
			config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: tc.stackStrategy}}
			text := RenderComponentProvenance(data, ctx, config, "component.yaml", data)
			for _, pattern := range tc.want {
				require.Regexp(t, pattern, text)
			}
			require.Regexp(t, `- local[^\n]*component.yaml:8`, text)
			require.NotRegexp(t, `- (S|local)[^\n]*\[default\]`, text)
		})
	}
}
