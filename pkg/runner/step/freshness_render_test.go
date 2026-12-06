package step

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

func TestFreshnessPatternRenderer_RendersWithTemplateDataAndEnvOverlay(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateData(map[string]any{"Arguments": map[string]string{"target": "api"}})
	vars.SetFlag("variant", "dev")
	vars.SetEnv("BUILD_DIR", "stale")

	renderer := vars.FreshnessPatternRenderer("build", map[string]string{"BUILD_DIR": "out"})
	got, err := renderer.Apply(freshness.StepDeclarations{
		Inputs: &schema.Inputs{Sources: []string{
			"builds/{{ .Arguments.target }}/**",
			"configs/{{ .flags.variant }}.yaml",
			"{{ .env.BUILD_DIR }}/src/**",
		}},
		Artifacts: &schema.Artifacts{Paths: []string{"bin/{{ .Arguments.target }}"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"builds/api/**", "configs/dev.yaml", "out/src/**"}, got.Inputs.Sources)
	assert.Equal(t, []string{"bin/api"}, got.Artifacts.Paths)
	assert.Equal(t, "stale", vars.Env["BUILD_DIR"], "the overlay applies to these renders only")
}

func TestFreshnessPatternRenderer_UsesConfiguredDelimiters(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateDelimiters(delimiters.Delimiters{Left: "[[", Right: "]]"})
	vars.SetTemplateData(map[string]any{"Arguments": map[string]string{"target": "api"}})

	got, err := vars.FreshnessPatternRenderer("build", nil).Apply(freshness.StepDeclarations{
		Inputs: &schema.Inputs{Sources: []string{"[[ .Arguments.target ]]/*.go"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"api/*.go"}, got.Inputs.Sources)
}

func TestFreshnessPatternRenderer_RenderErrorIsReported(t *testing.T) {
	vars := NewVariables()
	_, err := vars.FreshnessPatternRenderer("build", nil).Apply(freshness.StepDeclarations{
		Inputs: &schema.Inputs{Sources: []string{"{{ .x | noSuchTemplateFunction }}"}},
	})
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
}

func TestUntemplatedValues(t *testing.T) {
	vars := NewVariables()
	got := vars.UntemplatedValues(map[string]string{"PLAIN": "dir", "TEMPLATED": "{{ .flags.x }}"})
	assert.Equal(t, map[string]string{"PLAIN": "dir"}, got)
}
