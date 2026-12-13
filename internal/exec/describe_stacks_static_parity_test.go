package exec

import (
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestStaticStackNameMatchesRuntimeDelimiters(t *testing.T) {
	for _, source := range []string{"{{ .vars.stage }}", "[[ .vars.stage ]]"} {
		t.Run(source, func(t *testing.T) {
			config := &schema.AtmosConfiguration{}
			config.Stacks.NameTemplate = source
			config.Templates.Settings.Delimiters = []string{"[[", "]]"}
			info := schema.ConfigAndStacksInfo{ComponentSection: map[string]any{"vars": map[string]any{"stage": "dev"}}}
			normal, _, err := ResolveStackName(config, "file", "", info, nil)
			require.NoError(t, err)
			processor := &describeStacksProcessor{atmosConfig: config, staticOnly: true}
			static, _, err := processor.resolveStackName("file", "", info, nil)
			require.NoError(t, err)
			require.Equal(t, normal, static)
		})
	}
}

func TestResolveStaticStackNameWithDeferredVars(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
	}{
		{name: "known field", source: `{{ .vars.stage }}`, want: "dev"},
		{name: "known pipeline index", source: `{{ "stage" | index .vars }}`, want: "dev"},
		{name: "unknown pipeline index", source: `{{ if "region" | index .vars }}yes{{ else }}no{{ end }}`},
		{name: "missing key", source: `{{ if .vars.region }}yes{{ else }}no{{ end }}`},
		{name: "whole map", source: `{{ len .vars }}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The ordered-vars loader supplies an open map with the known assignments.
			vars := map[string]any{
				"stage":  "dev",
				"masked": (yamlsource.Source{Tag: "!include", Argument: "inputs.yaml"}).Encode(),
			}
			merge.DeferMapDefault(vars, vars["masked"].(string))
			info := schema.ConfigAndStacksInfo{ComponentSection: map[string]any{"vars": vars}}
			config := &schema.AtmosConfiguration{}
			config.Stacks.NameTemplate = tc.source
			processor := &describeStacksProcessor{atmosConfig: config, staticOnly: true}

			name, _, err := processor.resolveStackName("manifest.yaml", "", info, vars)
			if tc.want == "" {
				require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, name)
			}
			require.Len(t, vars, 2, "the internal merge marker must not leak")
		})
	}
}
