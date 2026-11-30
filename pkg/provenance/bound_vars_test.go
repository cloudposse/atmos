package provenance

import (
	"regexp"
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
