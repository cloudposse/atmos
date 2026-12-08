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

// failingValue is an env value that fails to render where freshness renders, as a value that
// needs component configuration does before that configuration is loaded.
const failingValue = "{{ .ComponentConfig.vars.region | noSuchTemplateFunction }}"

func sourcesOf(patterns ...string) freshness.StepDeclarations {
	return freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: patterns}}
}

// renderFreshness builds the freshness env for req and renders its patterns with it.
func renderFreshness(vars *Variables, req *FreshnessEnvRequest) (freshness.StepDeclarations, error) {
	return vars.FreshnessEnvRenderer("build", vars.FreshnessEnv(req)).Apply(req.Declared)
}

func TestFreshnessEnv_LiteralPatternsApplyNoLayer(t *testing.T) {
	vars := NewVariables()
	result := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"HOME": "/home/user"},
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values:     []FreshnessEnvValue{{Key: "REGION", Value: failingValue}},
		}},
		Declared: sourcesOf("src/**"),
	})
	assert.Equal(t, map[string]string{"HOME": "/home/user"}, result.Env, "literal patterns render no env value")
	assert.Empty(t, result.Unresolved)
}

func TestFreshnessEnv_FailedValueHoldsPlaceholderAndOthersRender(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateData(map[string]any{"Arguments": map[string]string{"target": "api"}})
	req := &FreshnessEnvRequest{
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
	}
	result := vars.FreshnessEnv(req)
	assert.Equal(t, "builds/api", result.Env["BUILD_DIR"])
	assert.Equal(t, freshness.UnresolvedEnvValue("REGION"), result.Env["REGION"])
	require.Contains(t, result.Unresolved, "REGION")

	got, err := renderFreshness(vars, req)
	require.NoError(t, err, "a pattern that never reads the failed value renders")
	assert.Equal(t, []string{"builds/api/**"}, got.Inputs.Sources)
}

func TestFreshnessEnv_PatternReadingFailedValueFailsNamingKey(t *testing.T) {
	// Every access form reaches the placeholder, so each fails naming the key.
	for _, pattern := range []string{
		"{{ .env.REGION }}/**",
		"{{ .Env.REGION }}/**",
		`{{ index .env "REGION" }}/**`,
		`{{ index . "env" "REGION" }}/**`,
		"{{ index .env .flags.key }}/**",
		"{{ range $k, $v := .env }}{{ if eq $k \"REGION\" }}{{ $v }}{{ end }}{{ end }}/**",
	} {
		t.Run(pattern, func(t *testing.T) {
			vars := NewVariables()
			vars.SetFlag("key", "REGION")
			_, err := renderFreshness(vars, &FreshnessEnvRequest{
				Layers: []FreshnessEnvLayer{{
					Name:       `command "deploy" env`,
					Sequential: true,
					Values:     []FreshnessEnvValue{{Key: "REGION", Value: failingValue}},
				}},
				Declared: sourcesOf(pattern),
			})
			require.Error(t, err)
			assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
			assert.Contains(t, err.Error(), `"REGION"`)
		})
	}
}

func TestFreshnessEnv_SequentialScope(t *testing.T) {
	// Process B=old, command env [A="{{ .env.B }}", B="new"]: A reads B before B is set.
	vars := NewVariables()
	result := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"B": "old"},
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values: []FreshnessEnvValue{
				{Key: "A", Value: "{{ .env.B }}"},
				{Key: "B", Value: "new"},
			},
		}},
		Declared: sourcesOf("{{ .env.A }}"),
	})
	assert.Equal(t, "old", result.Env["A"], "a value renders with the values before it only")
	assert.Equal(t, "new", result.Env["B"])
}

func TestFreshnessEnv_LiteralStepOverrideReplacesFailedValue(t *testing.T) {
	vars := NewVariables()
	got, err := renderFreshness(vars, &FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{
			{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{{Key: "REGION", Value: failingValue}}},
			{Name: "step env", Values: []FreshnessEnvValue{{Key: "REGION", Value: "us-east-1"}}},
		},
		Declared: sourcesOf("{{ .env.REGION }}/**"),
	})
	require.NoError(t, err, "a step value that replaces the failed command value resolves it")
	assert.Equal(t, []string{"us-east-1/**"}, got.Inputs.Sources)
}

func TestFreshnessEnv_StepValueReadingFailedValueFails(t *testing.T) {
	vars := NewVariables()
	_, err := renderFreshness(vars, &FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{
			{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{{Key: "REGION", Value: failingValue}}},
			{Name: "step env", Values: []FreshnessEnvValue{{Key: "REGION", Value: "{{ .env.REGION }}/suffix"}}},
		},
		Declared: sourcesOf("{{ .env.REGION }}/**"),
	})
	require.Error(t, err, "a step value that reads the failed command value carries it forward")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestFreshnessEnv_DeferredValueIsUnresolved(t *testing.T) {
	vars := NewVariables()
	req := &FreshnessEnvRequest{
		Base: map[string]string{"TOKEN": "process"},
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values:     []FreshnessEnvValue{{Key: "TOKEN", Value: "", Deferred: true}},
		}},
		Declared: sourcesOf("{{ .env.TOKEN }}/**"),
	}
	result := vars.FreshnessEnv(req)
	assert.Equal(t, freshness.UnresolvedEnvValue("TOKEN"), result.Env["TOKEN"], "the process value never stands in for a valueCommand result")

	_, err := renderFreshness(vars, req)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvDeferred)
}

func TestFreshnessEnv_LayerPrecedenceAndScope(t *testing.T) {
	vars := NewVariables()
	result := vars.FreshnessEnv(&FreshnessEnvRequest{
		Base: map[string]string{"BUILD_DIR": "process", "ROOT": "process-root"},
		Layers: []FreshnessEnvLayer{
			{
				Name:       "command env",
				Sequential: true,
				Values: []FreshnessEnvValue{
					{Key: "ROOT", Value: "cmd-root"},
					{Key: "BUILD_DIR", Value: "command"},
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
		Declared: sourcesOf("{{ .env.BUILD_DIR }}/{{ .env.RAW }}"),
	})
	assert.Equal(t, "cmd-root/step", result.Env["BUILD_DIR"], "step env wins and renders with the command env")
	assert.Equal(t, "{{ .env.ROOT }}", result.Env["RAW"], "a literal value is kept as written")
}

func TestFreshnessEnv_NonSequentialLayerSeesEarlierLayersOnly(t *testing.T) {
	vars := NewVariables()
	result := vars.FreshnessEnv(&FreshnessEnvRequest{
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
	assert.Equal(t, "base", result.Env["B"], "a step env value renders with the layers before it, as execution does")
}
