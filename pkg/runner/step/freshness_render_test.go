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

// failingValue is an env value that fails to render where freshness renders, as a value that
// needs component configuration does before that configuration is loaded.
const failingValue = "{{ .ComponentConfig.vars.region | noSuchTemplateFunction }}"

func sourcesOf(patterns ...string) freshness.StepDeclarations {
	return freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: patterns}}
}

func TestFreshnessEnv_LiteralPatternsRenderNoEnv(t *testing.T) {
	vars := NewVariables()
	env, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"HOME": "/home/user"},
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values:     []FreshnessEnvValue{{Key: "REGION", Value: failingValue}},
		}},
		Declared: sourcesOf("src/**"),
	})
	require.NoError(t, err, "literal patterns must not render component-dependent env values")
	assert.Equal(t, map[string]string{"HOME": "/home/user"}, env)
}

func TestFreshnessEnv_RendersOnlyReferencedKeys(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateData(map[string]any{"Arguments": map[string]string{"target": "api"}})
	env, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"HOME": "/home/user"},
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values: []FreshnessEnvValue{
				{Key: "REGION", Value: failingValue},
				{Key: "ROOT", Value: "builds"},
				{Key: "BUILD_DIR", Value: "{{ .env.ROOT }}/{{ .Arguments.target }}"},
			},
		}},
		Declared: sourcesOf("{{ .env.BUILD_DIR }}/**"),
	})
	require.NoError(t, err)
	assert.Equal(t, "builds/api", env["BUILD_DIR"], "a referenced key renders with the keys its value references")
	assert.NotContains(t, env, "REGION", "an unreferenced templated key is left unrendered")
}

func TestFreshnessEnv_ReferencedKeyErrorNamesKey(t *testing.T) {
	vars := NewVariables()
	_, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{{
			Name:       `command "deploy" env`,
			Sequential: true,
			Values:     []FreshnessEnvValue{{Key: "REGION", Value: failingValue}},
		}},
		Declared: sourcesOf(`{{ index .env "REGION" }}/**`),
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestFreshnessEnv_IncompleteReferencesToleratesUnreferencedErrors(t *testing.T) {
	vars := NewVariables()
	env, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values: []FreshnessEnvValue{
				{Key: "REGION", Value: failingValue},
				{Key: "TARGET", Value: "{{ print \"api\" }}"},
			},
		}},
		// Ranging over .env cannot be attributed to one key, so every value renders.
		Declared: sourcesOf("{{ range $k, $v := .env }}{{ end }}{{ .env.TARGET }}/**"),
	})
	require.NoError(t, err, "an error on a key the patterns do not reference must not fail freshness")
	assert.Equal(t, "api", env["TARGET"])
	assert.NotContains(t, env, "REGION")
}

func TestFreshnessEnv_LayerPrecedenceAndScope(t *testing.T) {
	vars := NewVariables()
	env, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"BUILD_DIR": "process", "ROOT": "process-root"},
		Layers: []FreshnessEnvLayer{
			{
				Name:       "command env",
				Sequential: true,
				Values: []FreshnessEnvValue{
					{Key: "ROOT", Value: "cmd-root"},
					{Key: "BUILD_DIR", Value: "command"},
					{Key: "SKIPPED", Value: "from-command", Deferred: true},
				},
			},
			{
				Name: "step env",
				Values: []FreshnessEnvValue{
					{Key: "BUILD_DIR", Value: "{{ .env.ROOT }}/step"},
					{Key: "RAW", Value: "{{ .env.ROOT }}", Literal: true},
				},
			},
		},
		Declared: sourcesOf("{{ .env.BUILD_DIR }}/{{ .env.RAW }}/{{ .env.SKIPPED }}"),
	})
	require.NoError(t, err)
	assert.Equal(t, "cmd-root/step", env["BUILD_DIR"], "step env wins and renders with the command env")
	assert.Equal(t, "{{ .env.ROOT }}", env["RAW"], "a literal value is kept as written")
	assert.NotContains(t, env, "SKIPPED", "a deferred value is left out")
}

func TestFreshnessEnv_NonSequentialLayerSeesEarlierLayersOnly(t *testing.T) {
	vars := NewVariables()
	env, err := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"A": "base"},
		Layers: []FreshnessEnvLayer{{
			Name: "step env",
			Values: []FreshnessEnvValue{
				{Key: "A", Value: "step"},
				{Key: "B", Value: "{{ .env.A }}"},
			},
		}},
		Declared: sourcesOf("{{ .env.B }}"),
	})
	require.NoError(t, err)
	assert.Equal(t, "base", env["B"], "a step env value renders with the layers before it, as execution does")
}
