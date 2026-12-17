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

func TestFreshnessEnv_ConditionOnUnresolvedValueFails(t *testing.T) {
	// The placeholder never reaches the output: eq is false, so the pattern renders "west/**".
	// The read is found from the template itself.
	for _, pattern := range []string{
		`{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}/**`,
		`{{ if eq (index .env "REGION") "us-east-1" }}east{{ else }}west{{ end }}/**`,
	} {
		t.Run(pattern, func(t *testing.T) {
			_, err := renderFreshness(NewVariables(), &FreshnessEnvRequest{
				Layers: []FreshnessEnvLayer{{
					Name:       `command "deploy" env`,
					Sequential: true,
					Values:     []FreshnessEnvValue{{Key: "REGION", Value: failingValue}},
				}},
				Declared: sourcesOf(pattern),
			})
			require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
			assert.Contains(t, err.Error(), `"REGION"`)
		})
	}
}

func TestFreshnessEnv_ValueWithConditionOnUnresolvedValueIsUnresolved(t *testing.T) {
	req := &FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{
			{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{{Key: "REGION", Value: failingValue}}},
			{Name: "step env", Values: []FreshnessEnvValue{
				{Key: "BUILD_DIR", Value: `{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}`},
				{Key: "OTHER", Value: "{{ .env.HOME }}"},
			}},
		},
		Base:     map[string]string{"HOME": "/home/user"},
		Declared: sourcesOf("{{ .env.BUILD_DIR }}/**"),
	}
	vars := NewVariables()
	result := vars.FreshnessEnv(req)
	assert.Equal(t, freshness.UnresolvedEnvValue("BUILD_DIR"), result.Env["BUILD_DIR"])
	assert.Equal(t, "/home/user", result.Env["OTHER"], "a value that reads only resolved keys renders")

	_, err := renderFreshness(vars, req)
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"BUILD_DIR"`)
}

// selectByRegion is an env value whose text is itself a template, so only a later render pass
// reads REGION.
const selectByRegion = `{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}`

func TestFreshnessEnv_LaterPassReadsUnresolvedValue(t *testing.T) {
	// Custom commands render in three passes, so an env value that holds template text is
	// rendered again by a later pass.
	multiPass := func() *Variables {
		vars := NewVariables()
		vars.SetTemplatePasses(3)
		return vars
	}
	request := func(region FreshnessEnvValue, step ...FreshnessEnvValue) *FreshnessEnvRequest {
		return &FreshnessEnvRequest{
			Base: map[string]string{"SELECT": selectByRegion},
			Layers: []FreshnessEnvLayer{
				{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{region}},
				{Name: "step env", Values: step},
			},
			Declared: sourcesOf("{{ .env.SELECT }}/**", "{{ .env.DIR }}/*.txt"),
		}
	}

	t.Run("pattern fails instead of choosing a branch from the placeholder", func(t *testing.T) {
		_, err := renderFreshness(multiPass(), request(FreshnessEnvValue{Key: "REGION", Deferred: true}))
		require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
		assert.Contains(t, err.Error(), `"REGION"`)
		assert.NotContains(t, err.Error(), "west/**")
	})

	t.Run("env value that a later pass makes read the placeholder is unresolved", func(t *testing.T) {
		vars := multiPass()
		req := request(FreshnessEnvValue{Key: "REGION", Deferred: true}, FreshnessEnvValue{Key: "DIR", Value: "{{ .env.SELECT }}"})
		result := vars.FreshnessEnv(req)
		assert.Equal(t, freshness.UnresolvedEnvValue("DIR"), result.Env["DIR"])
		require.Error(t, result.Unresolved["DIR"])
		assert.Contains(t, result.Unresolved["DIR"].Error(), "REGION")
	})

	t.Run("resolved value still renders through every pass", func(t *testing.T) {
		got, err := renderFreshness(multiPass(), request(
			FreshnessEnvValue{Key: "REGION", Value: "us-east-1"},
			FreshnessEnvValue{Key: "DIR", Value: "{{ .env.SELECT }}"},
		))
		require.NoError(t, err)
		assert.Equal(t, []string{"east/**", "east/*.txt"}, got.Inputs.Sources)
	})
}

func TestFreshnessEnv_OpaqueLayer(t *testing.T) {
	layers := func(step ...FreshnessEnvValue) []FreshnessEnvLayer {
		return []FreshnessEnvLayer{
			{Name: "component env", Opaque: true},
			{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{{Key: "OUT", Value: "out"}}},
			{Name: "step env", Values: step},
		}
	}
	tests := []struct {
		name    string
		pattern string
		step    []FreshnessEnvValue
		want    string
		failKey string
	}{
		{"key set after the opaque layer resolves", "{{ .env.OUT }}/**", nil, "out/**", ""},
		{"process key the component may replace fails", "{{ .env.BUILD_DIR }}/**", nil, "", `"BUILD_DIR"`},
		{"literal step value replaces it", "{{ .env.BUILD_DIR }}/**", []FreshnessEnvValue{{Key: "BUILD_DIR", Value: "new"}}, "new/**", ""},
		{"step value reading it fails", "{{ .env.DIR }}/**", []FreshnessEnvValue{{Key: "DIR", Value: "{{ .env.BUILD_DIR }}"}}, "", `"DIR"`},
		{"dynamic read fails", "{{ index .env .flags.key }}/**", nil, "", `"*"`},
		{"no env read renders", "src/{{ .flags.key }}/**", nil, "src/OUT/**", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vars := NewVariables()
			vars.SetFlag("key", "OUT")
			got, err := renderFreshness(vars, &FreshnessEnvRequest{
				Base:     map[string]string{"BUILD_DIR": "old"},
				Layers:   layers(tc.step...),
				Declared: sourcesOf(tc.pattern),
			})
			if tc.failKey != "" {
				require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
				assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvDeferred)
				assert.Contains(t, err.Error(), tc.failKey)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []string{tc.want}, got.Inputs.Sources)
		})
	}
}

func TestFreshnessEnv_DefinitionsMatchTheRenderedTemplate(t *testing.T) {
	request := func(pattern string) *FreshnessEnvRequest {
		return &FreshnessEnvRequest{
			Layers: []FreshnessEnvLayer{{
				Name:       "command env",
				Sequential: true,
				Values:     []FreshnessEnvValue{{Key: "REGION", Deferred: true}},
			}},
			Declared: sourcesOf(pattern),
		}
	}

	t.Run("a definition the analysis could confuse with its root still finds the branch read", func(t *testing.T) {
		_, err := renderFreshness(NewVariables(), request(
			`{{ define "freshness" }}unused{{ end }}{{ if eq .env.REGION "east" }}east{{ else }}west{{ end }}/*.txt`,
		))
		require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
		assert.Contains(t, err.Error(), `"REGION"`)
	})

	t.Run("an uncalled definition does not make the pattern depend on its reads", func(t *testing.T) {
		got, err := renderFreshness(NewVariables(), request(`{{ define "unused" }}{{ .env.REGION }}{{ end }}out/*.txt`))
		require.NoError(t, err)
		assert.Equal(t, []string{"out/*.txt"}, got.Inputs.Sources)
	})

	t.Run("a called definition still fails", func(t *testing.T) {
		_, err := renderFreshness(NewVariables(), request(`{{ define "dir" }}{{ .env.REGION }}{{ end }}{{ template "dir" . }}/*.txt`))
		require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	})
}

func TestFreshnessEnv_KeyNamedLikeTheOpaqueWildcard(t *testing.T) {
	// A real env key spelled "*" is checked like any other key, so its placeholder cannot steer a
	// branch without failing.
	_, err := renderFreshness(NewVariables(), &FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{{
			Name:       "command env",
			Sequential: true,
			Values:     []FreshnessEnvValue{{Key: "*", Deferred: true}},
		}},
		Declared: sourcesOf(`{{ if eq (index .env "*") "east" }}east{{ else }}west{{ end }}/*.txt`),
	})
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvDeferred)
	assert.NotContains(t, err.Error(), "west/*.txt")
}

func TestFreshnessEnv_SequentialValueReadingOwnKeyAfterOpaqueLayer(t *testing.T) {
	_, err := renderFreshness(NewVariables(), &FreshnessEnvRequest{
		Base: map[string]string{"PATH": "/usr/bin"},
		Layers: []FreshnessEnvLayer{
			{Name: "component env", Opaque: true},
			{Name: "command env", Sequential: true, Values: []FreshnessEnvValue{{Key: "PATH", Value: "/tools:{{ .env.PATH }}"}}},
		},
		Declared: sourcesOf("{{ .env.PATH }}/**"),
	})
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "PATH reads the PATH the component env may set")
}

func TestFreshnessEnv_AdjustRunsBetweenLayers(t *testing.T) {
	got, err := renderFreshness(NewVariables(), &FreshnessEnvRequest{
		Layers: []FreshnessEnvLayer{
			{
				Name: "command env", Sequential: true,
				Values: []FreshnessEnvValue{{Key: "PATH", Value: "/tools"}},
				Adjust: func(env map[string]string) { env["PATH"] = "/atmos:" + env["PATH"] },
			},
			{Name: "step env", Values: []FreshnessEnvValue{
				{Key: "BUILD_DIR", Value: `{{ if eq .env.PATH "/tools" }}old{{ else }}new{{ end }}`},
			}},
		},
		Declared: sourcesOf("{{ .env.BUILD_DIR }}/**"),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"new/**"}, got.Inputs.Sources, "the step value renders with the adjusted PATH")
}

func TestVariables_AnyTemplatePass(t *testing.T) {
	// Parse each pass as the freshness walker does: an env reference inside a string literal is not a read.
	readsEnv := func(name, text string) bool {
		keys, dynamic, err := freshness.EnvReads(name, text, delimiters.Default())
		return err == nil && (dynamic || len(keys) > 0)
	}

	t.Run("a later pass reads what the first pass produced", func(t *testing.T) {
		vars := NewVariables()
		vars.SetTemplatePasses(3)
		var names []string
		reads := func(name, text string) bool {
			names = append(names, name)
			return readsEnv(name, text)
		}
		assert.True(t, vars.AnyTemplatePass(`{{ "{{ .env.AWS_PROFILE }}" }}.lock`, reads))
		assert.Equal(t, []string{"step-pass-1", "step-pass-2"}, names)
	})

	t.Run("one pass does not see the second pass", func(t *testing.T) {
		vars := NewVariables()
		assert.False(t, vars.AnyTemplatePass(`{{ "{{ .env.AWS_PROFILE }}" }}.lock`, readsEnv))
	})

	t.Run("literal text runs no pass", func(t *testing.T) {
		vars := NewVariables()
		called := false
		assert.False(t, vars.AnyTemplatePass("bin/app", func(string, string) bool { called = true; return true }))
		assert.False(t, called)
	})

	t.Run("a pass that fails to render ends the check", func(t *testing.T) {
		vars := NewVariables()
		vars.SetTemplatePasses(3)
		assert.False(t, vars.AnyTemplatePass(`{{ .steps.missing.value }}`, readsEnv))
	})
}
