package workflow

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// newFreshnessStepVars returns step variables with the invocation roots a custom command step sees,
// before component configuration is loaded.
func newFreshnessStepVars(t *testing.T) *stepPkg.Variables {
	t.Helper()
	vars := stepPkg.NewStepExecutor().Variables()
	// Step templates fail on a missing map key, as the Atmos step renderer does.
	vars.SetTemplateRenderer(func(name, input string, data any) (string, error) {
		tmpl, err := template.New(name).Option("missingkey=error").Parse(input)
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			return "", err
		}
		return buf.String(), nil
	})
	vars.SetTemplateData(map[string]any{"Arguments": map[string]any{}, "Flags": map[string]any{}})
	return vars
}

// componentEnvCommand declares a command-level env value that needs component configuration.
func componentEnvCommand() *schema.Command {
	return &schema.Command{
		Name: "deploy",
		Env: []schema.CommandEnv{
			{Key: "REGION", Value: "{{ .ComponentConfig.vars.region }}"},
			{Key: "BUILD_DIR", Value: "out"},
		},
	}
}

// freshnessParams returns the freshness parameters of a step named build of componentEnvCommand
// with the given step env and inputs.sources.
func freshnessParams(stepEnv map[string]string, sources ...string) *CommandFreshnessParams {
	return &CommandFreshnessParams{
		Command:     componentEnvCommand(),
		Step:        &schema.Task{Name: "build"},
		StepName:    "build",
		StepEnv:     stepEnv,
		AtmosConfig: &schema.AtmosConfiguration{},
		Declared:    freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: sources}},
	}
}

func TestCustomCommandFreshnessEnv_LiteralSourcesSkipEnvBuilding(t *testing.T) {
	vars := newFreshnessStepVars(t)
	// Sanity check: the value cannot render before component configuration exists.
	_, renderErr := vars.Resolve("{{ .ComponentConfig.vars.region }}")
	require.Error(t, renderErr, "the fixture value must fail to render without component data")

	params := freshnessParams(nil, "src/**")
	env := commandFreshnessEnv(vars, params)
	assert.Empty(t, env.Env, "literal sources build no environment")
	assert.Empty(t, env.Unresolved)

	rendered, err := RenderCommandStepFreshness(vars, params)
	require.NoError(t, err)
	assert.Equal(t, []string{"src/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_UnreadComponentValueDoesNotFail(t *testing.T) {
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), freshnessParams(nil, "{{ .env.BUILD_DIR }}/**"))
	require.NoError(t, err, "a component-dependent value the sources never read must not fail freshness")
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_ReadComponentValueFailsNamingKey(t *testing.T) {
	_, err := RenderCommandStepFreshness(newFreshnessStepVars(t), freshnessParams(nil, "{{ .env.REGION }}/**"))
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_LiteralStepOverrideShadowsComponentValue(t *testing.T) {
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t),
		freshnessParams(map[string]string{"REGION": "us-east-1"}, "{{ .env.REGION }}/**"))
	require.NoError(t, err, "a step value that replaces the component-dependent command value resolves it")
	assert.Equal(t, []string{"us-east-1/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_StepValueReadingComponentValueFails(t *testing.T) {
	_, err := RenderCommandStepFreshness(newFreshnessStepVars(t),
		freshnessParams(map[string]string{"REGION": "{{ .env.REGION }}/suffix"}, "{{ .env.REGION }}/**"))
	require.Error(t, err, "a step value that reads the component-dependent command value needs it")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_RootIndexSelectsCommandValue(t *testing.T) {
	t.Setenv("BUILD_DIR", "process")
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), freshnessParams(nil, `{{ index . "env" "BUILD_DIR" }}/**`))
	require.NoError(t, err)
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources, "the command env value wins over the process value")
}

func TestCustomCommandFreshnessEnv_ComputedKeySelectingComponentValueFails(t *testing.T) {
	vars := newFreshnessStepVars(t)
	vars.SetTemplateData(map[string]any{"Arguments": map[string]any{}, "Flags": map[string]any{"key": "REGION"}})
	_, err := RenderCommandStepFreshness(vars, freshnessParams(nil, "{{ index .env .Flags.key }}/**"))
	require.Error(t, err, "a computed key that selects the component-dependent value must fail, not drop it")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_GlobalEnvPrecedence(t *testing.T) {
	t.Setenv("GLOBAL_ONLY", "process")
	t.Setenv("BUILD_DIR", "process")
	params := freshnessParams(nil, "{{ .env.GLOBAL_ONLY }}/{{ .env.BUILD_DIR }}")
	params.AtmosConfig = &schema.AtmosConfiguration{Env: map[string]string{"GLOBAL_ONLY": "global", "BUILD_DIR": "global"}}
	env := commandFreshnessEnv(newFreshnessStepVars(t), params)
	assert.Equal(t, "global", env.Env["GLOBAL_ONLY"], "process < global env")
	assert.Equal(t, "out", env.Env["BUILD_DIR"], "global env < command env")
}

func TestCustomCommandBaseEnv_OneEntryPerKeyGlobalWins(t *testing.T) {
	t.Setenv("BUILD_DIR", "old")
	env := CustomCommandBaseEnv(&schema.AtmosConfiguration{Env: map[string]string{"BUILD_DIR": "global"}})

	var entries []string
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); key == "BUILD_DIR" {
			entries = append(entries, entry)
		}
	}
	assert.Equal(t, []string{"BUILD_DIR=global"}, entries, "the process duplicate is dropped and the global value kept")

	// Execution applies the step value with envpkg.UpdateEnvVar, which replaces only the first
	// entry; with one entry the shell and freshness both see the step value.
	executed := envpkg.UpdateEnvVar(env, "BUILD_DIR", "new")
	assert.Equal(t, "new", envSliceToTemplateMap(executed)["BUILD_DIR"])
	assert.NotContains(t, executed, "BUILD_DIR=global")
}

func TestUniqueEnvEntries(t *testing.T) {
	got := uniqueEnvEntries([]string{"A=1", "B=2", "A=3", "C=", "B=4"})
	assert.Equal(t, []string{"A=3", "B=4", "C="}, got, "the last value wins at the key's first position")
	assert.Empty(t, uniqueEnvEntries(nil))
}

func TestCustomCommandFreshnessEnv_SequentialCommandEnv(t *testing.T) {
	t.Setenv("B", "old")
	params := freshnessParams(nil, "{{ .env.A }}/**")
	params.Command = &schema.Command{Name: "deploy", Env: []schema.CommandEnv{
		{Key: "A", Value: "{{ .env.B }}"},
		{Key: "B", Value: "new"},
	}}
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"old/**"}, rendered.Inputs.Sources, "A reads B before the command env sets it")
}

func TestCustomCommandFreshnessEnv_StepEnvOverridesCommandEnv(t *testing.T) {
	t.Setenv("BUILD_DIR", "old")
	params := freshnessParams(map[string]string{"BUILD_DIR": "{{ .env.BUILD_DIR }}/new", "RAW": "{{ .env.X }}"},
		"{{ .env.BUILD_DIR }}/{{ .env.RAW }}")
	params.Step = &schema.Task{Name: "build", LiteralFields: []string{"env.RAW"}}
	env := commandFreshnessEnv(newFreshnessStepVars(t), params)
	assert.Equal(t, "out/new", env.Env["BUILD_DIR"], "process < command env < step env")
	assert.Equal(t, "{{ .env.X }}", env.Env["RAW"], "a !literal step env value is kept as written")
}

func TestCustomCommandFreshnessEnv_ConditionOnComponentValueFails(t *testing.T) {
	_, err := RenderCommandStepFreshness(newFreshnessStepVars(t),
		freshnessParams(nil, `{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}/**`))
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "a branch on the component-dependent value must fail, not pick west")
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestCustomCommandFreshnessEnv_ComponentEnvSectionIsUnresolved(t *testing.T) {
	t.Setenv("PROCESS_DIR", "old")
	params := freshnessParams(nil, "{{ .env.PROCESS_DIR }}/**")
	params.ComponentEnv = true
	_, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "the component env may replace the process value")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvDeferred)
	assert.Contains(t, err.Error(), `"PROCESS_DIR"`)

	params = freshnessParams(nil, "{{ .env.BUILD_DIR }}/**")
	params.ComponentEnv = true
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err, "the command env replaces any component env value")
	assert.Equal(t, []string{"out/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_IdentityEnvIsUnresolved(t *testing.T) {
	params := freshnessParams(nil, "{{ .env.BUILD_DIR }}/**")
	params.IdentityEnv = true
	_, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "identity credentials are added after the command env")

	params = freshnessParams(map[string]string{"BUILD_DIR": "step"}, "{{ .env.BUILD_DIR }}/**")
	params.IdentityEnv = true
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err, "the step env replaces any identity value")
	assert.Equal(t, []string{"step/**"}, rendered.Inputs.Sources)
}

func TestCustomCommandFreshnessEnv_StepEnvSeesBinaryOnCommandPath(t *testing.T) {
	params := freshnessParams(map[string]string{"BUILD_DIR": `{{ if eq .env.PATH "/tools" }}old{{ else }}new{{ end }}`},
		"{{ .env.BUILD_DIR }}/**")
	params.Command = &schema.Command{Name: "deploy", Env: []schema.CommandEnv{{Key: "PATH", Value: "/tools"}}}
	rendered, err := RenderCommandStepFreshness(newFreshnessStepVars(t), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"new/**"}, rendered.Inputs.Sources, "execution puts the atmos binary directory back on PATH before step env renders")
}

// TestCustomCommandStepRenderVars_StepEnvDoesNotLeak verifies that the step env is applied to a
// copy: the copy sees it, and the shared variables later steps render with do not.
func TestCustomCommandStepRenderVars_StepEnvDoesNotLeak(t *testing.T) {
	shared := newFreshnessStepVars(t)
	shared.SetEnv("BUILD_DIR", "old")

	render := CommandStepRenderVars(shared, map[string]string{"BUILD_DIR": "new", "STEP_ONLY": "x"})
	got, err := render.Resolve("{{ .env.BUILD_DIR }}:{{ .env.STEP_ONLY }}")
	require.NoError(t, err)
	assert.Equal(t, "new:x", got)

	after, err := shared.Resolve("{{ .env.BUILD_DIR }}:{{ index .env \"STEP_ONLY\" }}")
	require.NoError(t, err)
	assert.Equal(t, "old:", after, "the step env must not reach the shared variables")
	assert.Same(t, shared, CommandStepRenderVars(shared, nil), "a step without env renders with the shared variables")
}

// TestCustomCommandFreshnessPathFollowsExecutionOrder verifies that the freshness template
// environment adjusts the same PATH entry as execution when the inherited environment uses one
// case (Windows `Path`) and the command env sets another (`PATH`). Execution adjusts the first
// PATH entry of its ordered environment, whatever its case, and the templates then read the PATH
// entries the process receives.
func TestCustomCommandFreshnessPathFollowsExecutionOrder(t *testing.T) {
	execPath, err := os.Executable()
	require.NoError(t, err)
	binDir := filepath.Dir(execPath)
	sep := string(os.PathListSeparator)
	inherited := "inherited" + sep + binDir
	commandEnv := []schema.CommandEnv{{Key: "PATH", Value: "override"}}

	t.Run("first PATH key comes from the ordered base, then the command env", func(t *testing.T) {
		assert.Equal(t, "Path", firstPathKey([]string{"HOME=/h", "Path=" + inherited}, commandEnv))
		assert.Equal(t, "PATH", firstPathKey([]string{"HOME=/h"}, commandEnv))
		assert.Empty(t, firstPathKey([]string{"HOME=/h"}, nil))
	})

	for i := 0; i < 20; i++ {
		// Map iteration order varies between runs; the result must not.
		templateEnv := map[string]string{"Path": inherited, "PATH": "override"}
		ensureBinaryInTemplatePath(templateEnv, "Path")
		require.Equal(t, inherited, templateEnv["Path"], "the inherited entry already holds the binary directory")
		require.Equal(t, "override", templateEnv["PATH"], "execution leaves the command's PATH unchanged")
	}

	// Execution: the ordered process environment, adjusted the same way, then copied into the templates.
	processEnv := envpkg.UpdateEnvVar([]string{"Path=" + inherited}, "PATH", "override")
	processEnv = envpkg.EnsureBinaryInPath(processEnv, execPath)
	vars := newFreshnessStepVars(t)
	// Stale values, so the assertions below pass only when SyncTemplatePath copies both entries.
	vars.SetEnv("Path", "stale-path")
	vars.SetEnv("PATH", "stale-PATH")
	SyncTemplatePath(vars, processEnv)
	assert.Equal(t, inherited, vars.Env["Path"])
	assert.Equal(t, "override", vars.Env["PATH"], "the templates read the PATH the process receives")
	pathValue, err := vars.Resolve("{{ .env.Path }}")
	require.NoError(t, err)
	assert.Equal(t, inherited, pathValue, "templates resolve the synchronized Path")
	upperValue, err := vars.Resolve("{{ .env.PATH }}")
	require.NoError(t, err)
	assert.Equal(t, "override", upperValue, "templates resolve the synchronized PATH")

	t.Run("adds PATH when execution has none", func(t *testing.T) {
		templateEnv := map[string]string{"HOME": "/h"}
		ensureBinaryInTemplatePath(templateEnv, "")
		assert.Equal(t, binDir, templateEnv["PATH"])
	})

	t.Run("prepends the binary directory to the entry execution adjusts", func(t *testing.T) {
		templateEnv := map[string]string{"PATH": "override"}
		ensureBinaryInTemplatePath(templateEnv, "PATH")
		assert.Equal(t, binDir+sep+"override", templateEnv["PATH"])
	})
}

func TestResolveStepStack(t *testing.T) {
	def := &schema.WorkflowDefinition{Stack: " wf "}
	assert.Equal(t, "wf", ResolveStepStack(def, &schema.WorkflowStep{}, ""), "the workflow stack applies when nothing overrides it")
	assert.Equal(t, "step", ResolveStepStack(def, &schema.WorkflowStep{Stack: " step "}, ""), "the step stack overrides the workflow stack")
	assert.Equal(t, "cli", ResolveStepStack(def, &schema.WorkflowStep{Stack: "step"}, "cli"), "the command line wins")
	assert.Empty(t, ResolveStepStack(&schema.WorkflowDefinition{}, &schema.WorkflowStep{}, ""))
}

// recordingPrepareEnv returns a PrepareStepEnvFunc that merges the layers over base the way
// workflow execution does, records the identity it received, and fails when fail is set.
func recordingPrepareEnv(base []string, identities *[]string, fail error) PrepareStepEnvFunc {
	return func(identity string, workflowEnv, persistentEnv, stepEnv map[string]string) ([]string, error) {
		*identities = append(*identities, identity)
		if fail != nil {
			return nil, fail
		}
		env := append([]string(nil), base...)
		for _, layer := range []map[string]string{workflowEnv, persistentEnv, stepEnv} {
			for key, value := range layer {
				env = envpkg.UpdateEnvVar(env, key, value)
			}
		}
		if identity != "" {
			env = envpkg.UpdateEnvVar(env, "AWS_PROFILE", identity)
		}
		return env, nil
	}
}

func TestRenderWorkflowFreshness(t *testing.T) {
	base := []string{"AWS_PROFILE=old", "BUILD_DIR=base"}
	step := &schema.WorkflowStep{
		Name:          "build",
		Env:           map[string]string{"BUILD_DIR": "{{ .env.BUILD_DIR }}/step", "RAW": "{{ .env.X }}"},
		LiteralFields: []string{"env.RAW"},
	}

	t.Run("layers, literal values, and the step stack render the patterns", func(t *testing.T) {
		var identities []string
		env := &WorkflowFreshnessEnv{
			BaseEnv: base, WorkflowEnv: map[string]string{"REGION": "{{ .flags.stack }}-east"},
			PersistentEnv: map[string]string{"EXPORTED": "yes"}, Stack: "dev",
			PrepareEnv: recordingPrepareEnv(base, &identities, nil),
		}
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{
			"{{ .env.BUILD_DIR }}/{{ .env.REGION }}/{{ .env.EXPORTED }}", "main.go",
		}}}
		vars := newFreshnessStepVars(t)
		got, err := RenderWorkflowFreshness(vars, step, env, declared)
		require.NoError(t, err, "the !literal RAW value is never rendered, so its missing key cannot fail")
		assert.Equal(t, []string{"base/step/dev-east/yes", "main.go"}, got.Inputs.Sources)
		assert.Equal(t, []string{""}, identities)
		_, hasStack := vars.Flags["stack"]
		assert.False(t, hasStack, "the stack is set on a copy, never on the shared variables")
	})

	t.Run("identity applies only when a pattern reads the environment", func(t *testing.T) {
		var identities []string
		env := &WorkflowFreshnessEnv{BaseEnv: base, Identity: "build", PrepareEnv: recordingPrepareEnv(base, &identities, nil)}
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.AWS_PROFILE }}.lock"}}}
		got, err := RenderWorkflowFreshness(newFreshnessStepVars(t), step, env, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"build.lock"}, got.Inputs.Sources)

		declared = freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .flags.stack }}.lock"}}}
		_, err = RenderWorkflowFreshness(newFreshnessStepVars(t), step, env, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"build", ""}, identities, "patterns that read no env value never prepare the identity")
	})

	t.Run("identity applies to an env read that a later render pass evaluates", func(t *testing.T) {
		var identities []string
		env := &WorkflowFreshnessEnv{BaseEnv: base, Identity: "build", PrepareEnv: recordingPrepareEnv(base, &identities, nil)}
		vars := newFreshnessStepVars(t)
		vars.SetTemplatePasses(3)
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{`{{ "{{ .env.AWS_PROFILE }}" }}.lock`}}}
		got, err := RenderWorkflowFreshness(vars, step, env, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"build.lock"}, got.Inputs.Sources, "the second pass reads the identity's AWS_PROFILE")
		assert.Equal(t, []string{"build"}, identities)

		// A pattern whose later passes read no env value still never authenticates.
		identities = nil
		declared = freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{`{{ "{{ .flags.stack }}" }}.lock`}}}
		_, err = RenderWorkflowFreshness(vars, step, env, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{""}, identities)
		assert.Equal(t, "build", env.Identity, "the caller's environment keeps the identity")
	})

	t.Run("an environment that cannot be prepared is a step error", func(t *testing.T) {
		var identities []string
		env := &WorkflowFreshnessEnv{BaseEnv: base, PrepareEnv: recordingPrepareEnv(base, &identities, errors.New("boom"))}
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.BUILD_DIR }}"}}}
		rendered, stepErr, fatalErr := RenderWorkflowStepFreshness(newFreshnessStepVars(t), step, env, declared)
		require.NoError(t, fatalErr)
		require.ErrorIs(t, stepErr, errUtils.ErrFreshnessEnvResolve)
		assert.Nil(t, rendered.Inputs)
	})

	t.Run("an env value that fails to render is a step error", func(t *testing.T) {
		var identities []string
		bad := &schema.WorkflowStep{Name: "build", Env: map[string]string{"BAD": "{{ .missing.key }}"}}
		env := &WorkflowFreshnessEnv{BaseEnv: base, PrepareEnv: recordingPrepareEnv(base, &identities, nil)}
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.BUILD_DIR }}"}}}
		_, stepErr, fatalErr := RenderWorkflowStepFreshness(newFreshnessStepVars(t), bad, env, declared)
		require.NoError(t, fatalErr)
		require.ErrorIs(t, stepErr, errUtils.ErrFreshnessEnvResolve)
		assert.Empty(t, identities, "the environment is not prepared from a partial layer")
	})

	t.Run("a pattern that fails to render is fatal", func(t *testing.T) {
		var identities []string
		env := &WorkflowFreshnessEnv{BaseEnv: base, PrepareEnv: recordingPrepareEnv(base, &identities, nil)}
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .missing.key }}"}}}
		_, stepErr, fatalErr := RenderWorkflowStepFreshness(newFreshnessStepVars(t), step, env, declared)
		require.NoError(t, stepErr)
		require.Error(t, fatalErr)
		assert.NotErrorIs(t, fatalErr, errUtils.ErrFreshnessEnvResolve)
	})

	t.Run("without variables only literal patterns pass", func(t *testing.T) {
		got, err := RenderWorkflowFreshness(nil, step, &WorkflowFreshnessEnv{}, freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}})
		require.NoError(t, err)
		assert.Equal(t, []string{"main.go"}, got.Inputs.Sources)
		_, err = RenderWorkflowFreshness(nil, step, &WorkflowFreshnessEnv{}, freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.X }}"}}})
		require.Error(t, err)
	})
}

func TestPrepareCommandImageFreshness_LoadComponent(t *testing.T) {
	loadErr := errors.New("component lookup failed")
	params := func(load func() (map[string]any, []string, error)) *CommandImageFreshnessParams {
		return &CommandImageFreshnessParams{
			AtmosConfig:   &schema.AtmosConfiguration{},
			Command:       &schema.Command{Name: "deploy"},
			Step:          &schema.Task{Name: "build"},
			StepName:      "build",
			StepVars:      newFreshnessStepVars(t),
			TemplateData:  func() map[string]any { return map[string]any{"Arguments": map[string]any{}} },
			LoadComponent: load,
			Artifacts:     &schema.Artifacts{Images: []string{"registry/app:{{ .Component.vars.tag }}"}},
		}
	}

	_, err := PrepareCommandImageFreshness(params(func() (map[string]any, []string, error) { return nil, nil, loadErr }))
	require.ErrorIs(t, err, loadErr, "a component that cannot load fails the lookup")

	// The When condition reads no image fact, so nothing is prepared and the component never loads.
	p := params(func() (map[string]any, []string, error) {
		t.Fatal("the component must not load when the condition ignores the image check")
		return nil, nil, nil
	})
	p.When = schema.MustCondition("!cel false")
	got, err := PrepareCommandImageFreshness(p)
	require.NoError(t, err)
	assert.Nil(t, got.TemplateData)
	assert.Equal(t, p.Artifacts, got.Artifacts)
}

func TestComputeStepFacts(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0o644))
	declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}}
	when := freshness.EffectiveWhen(schema.Condition{}, declared)
	id := freshness.StepIdentity{BaseDir: dir, StateDir: t.TempDir(), Scope: "test", StepName: "build"}
	checker := freshness.NewChecker()

	facts, err := ComputeStepFacts(checker, &declared, id, &StepFreshnessOptions{StepName: "build", When: when})
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "a step that never ran is stale")
	require.NoError(t, checker.RecordStepSuccess(declared, id))

	facts, err = ComputeStepFacts(checker, &declared, id, &StepFreshnessOptions{StepName: "build", When: when})
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "an unchanged source is fresh after a recorded success")
}

func TestStepRecord(t *testing.T) {
	// A test run inside an Atmos step would otherwise inherit that step's artifact locks.
	t.Setenv(freshness.ArtifactLocksEnv, "")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "out-exec"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "out-exec", "app"), []byte("built"), 0o600))
	declared := freshness.StepDeclarations{
		Inputs:    &schema.Inputs{Sources: []string{"main.go"}},
		Artifacts: &schema.Artifacts{Paths: []string{"{{ .env.BUILD_DIR }}/app"}},
	}
	id := freshness.StepIdentity{BaseDir: dir, StateDir: filepath.Join(dir, "state"), Scope: "test", StepName: "build"}
	checker := freshness.NewChecker()
	when := freshness.EffectiveWhen(schema.Condition{}, declared)

	t.Run("records the paths the step environment renders", func(t *testing.T) {
		vars := newFreshnessStepVars(t)
		vars.SetEnv("BUILD_DIR", "out-check")
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Vars: vars, Env: map[string]string{"BUILD_DIR": "out-exec"}, Declared: declared, ID: id,
		})
		require.NoError(t, err)
		require.Contains(t, record.Env(), freshness.ArtifactLocksEnv+"=")
		require.NoError(t, record.Finish(true))
		record.Release()

		rendered := declared
		rendered.Artifacts = &schema.Artifacts{Paths: []string{"out-exec/app"}}
		facts, err := checker.Compute(when, rendered, id)
		require.NoError(t, err)
		assert.False(t, facts.ChecksumChanged, "the record holds the artifact the step wrote")
	})

	t.Run("a failed step records nothing and releases its locks", func(t *testing.T) {
		stateDir := filepath.Join(dir, "state-failed")
		failID := id
		failID.StateDir = stateDir
		vars := newFreshnessStepVars(t)
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Vars: vars, Env: map[string]string{"BUILD_DIR": "out-exec"}, Declared: declared, ID: failID,
		})
		require.NoError(t, err)
		require.NoError(t, record.Finish(false))

		again, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Vars: vars, Env: map[string]string{"BUILD_DIR": "out-exec"}, Declared: declared, ID: failID,
		})
		require.NoError(t, err, "the locks were released")
		again.Release()
		rendered := declared
		rendered.Artifacts = &schema.Artifacts{Paths: []string{"out-exec/app"}}
		facts, err := checker.Compute(when, rendered, failID)
		require.NoError(t, err)
		assert.True(t, facts.ChecksumChanged, "no record was saved")
	})

	t.Run("a pattern that does not render leaves the step without a record", func(t *testing.T) {
		vars := newFreshnessStepVars(t)
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{Checker: checker, Vars: vars, Declared: declared, ID: id})
		require.NoError(t, err)
		assert.Empty(t, record.Env(), "no lock is taken")
		require.NoError(t, record.Finish(true))
	})

	t.Run("a bounded wait ends at the step's timeout and reports a step timeout", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-bound")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		step := &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Timeout: "20ms"}
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: schema.TaskTypeShell,
		})
		require.NoError(t, err)
		defer record.Release()

		// The run context has no deadline of its own, like a workflow's run context.
		runCtx, cancelRun := context.WithCancel(t.Context())
		defer cancelRun()
		ctx, release := record.Bound(runCtx)
		defer release()
		<-ctx.Done()
		require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded, "the bounded context ends with the deadline it derives from")
		require.ErrorIs(t, record.Wrap(errors.New("readiness wait ended")), errUtils.ErrStepTimeout)
		require.NoError(t, runCtx.Err(), "the run itself continues")
	})

	t.Run("a bounded wait still ends when the run is interrupted", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-bound-cancel")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		step := &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Timeout: "1h"}
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: schema.TaskTypeShell,
		})
		require.NoError(t, err)
		defer record.Release()

		runCtx, cancelRun := context.WithCancel(t.Context())
		ctx, release := record.Bound(runCtx)
		defer release()
		cancelRun()
		<-ctx.Done()
		cause := errors.New("readiness wait ended")
		assert.Equal(t, cause, record.Wrap(cause), "an interrupt is not a step timeout")
	})

	t.Run("a record without a timeout bounds nothing", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-bound-none")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		step := &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell}
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: schema.TaskTypeShell,
		})
		require.NoError(t, err)
		defer record.Release()

		parent := t.Context()
		ctx, release := record.Bound(parent)
		release()
		assert.Equal(t, parent, ctx)
	})

	t.Run("nil record is a no-op", func(t *testing.T) {
		var record *StepRecord
		bounded, release := record.Bound(t.Context())
		release()
		assert.Equal(t, t.Context(), bounded)
		assert.Empty(t, record.Env())
		require.NoError(t, record.Finish(true))
		record.Release()
		parent := t.Context()
		assert.Equal(t, parent, record.Context(parent))
		cause := errors.New("failed")
		assert.Equal(t, cause, record.Wrap(cause))
		env := []string{"A=1"}
		assert.Equal(t, env, record.WithEnv(env))
	})

	t.Run("the step's timeout bounds the wait for an artifact lock", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-timeout")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		holder, err := BeginStepRecord(t.Context(), &StepRecordParams{Checker: checker, Declared: literal, ID: lockID})
		require.NoError(t, err)
		defer holder.Release()

		step := &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Timeout: "50ms"}
		_, err = BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: schema.TaskTypeShell,
		})
		require.ErrorIs(t, err, errUtils.ErrStepTimeout, "the lock wait counts against the step's timeout")
		require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactLock)
	})

	t.Run("one deadline covers the lock wait and the step's work", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-deadline")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		step := &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Timeout: "20ms"}
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: schema.TaskTypeShell,
		})
		require.NoError(t, err)
		defer record.Release()

		ctx := record.Context(t.Context())
		_, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline, "the work runs under the deadline that started before the lock")
		<-ctx.Done()
		require.ErrorIs(t, record.Wrap(errors.New("killed")), errUtils.ErrStepTimeout)

		base := make([]string, 1, 4)
		base[0] = "A=1"
		withLock := record.WithEnv(base)
		require.Len(t, withLock, 2)
		assert.Equal(t, "A=1", withLock[0])
		assert.Equal(t, record.Env(), withLock[1], "a child process inherits the step's artifact locks")
		assert.Equal(t, []string{"A=1"}, base[:1:1], "the caller's slice is unchanged")
		assert.Equal(t, "", base[:2][1], "the entry is not written into the caller's spare capacity")
	})

	t.Run("a step type whose timeout is not a deadline starts none", func(t *testing.T) {
		lockID := id
		lockID.StateDir = filepath.Join(dir, "state-sleep")
		literal := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out-exec/app"}}}
		step := &schema.WorkflowStep{Name: "pause", Type: "sleep", Timeout: "20ms"}
		record, err := BeginStepRecord(t.Context(), &StepRecordParams{
			Checker: checker, Declared: literal, ID: lockID, Step: step, StepType: "sleep",
		})
		require.NoError(t, err)
		defer record.Release()
		parent := t.Context()
		assert.Equal(t, parent, record.Context(parent))
	})
}

func TestBeginStepDeadline(t *testing.T) {
	t.Run("no deadline without a timeout or for a type that gives timeout another meaning", func(t *testing.T) {
		for _, tc := range []struct {
			step     *schema.WorkflowStep
			stepType string
		}{
			{step: nil, stepType: schema.TaskTypeShell},
			{step: &schema.WorkflowStep{Name: "build"}, stepType: schema.TaskTypeShell},
			{step: &schema.WorkflowStep{Name: "pause", Timeout: "5s"}, stepType: "sleep"},
		} {
			record, err := BeginStepDeadline(t.Context(), tc.step, tc.stepType, nil)
			require.NoError(t, err)
			assert.Nil(t, record)
		}
	})

	t.Run("the deadline bounds a wait run before the work and is reported as a step timeout", func(t *testing.T) {
		record, err := BeginStepDeadline(t.Context(), &schema.WorkflowStep{Name: "build", Type: schema.TaskTypeShell, Timeout: "20ms"}, schema.TaskTypeShell, nil)
		require.NoError(t, err)
		require.NotNil(t, record)
		defer record.Release()

		assert.Empty(t, record.Env(), "a deadline-only record holds no artifact lock")
		ctx, release := record.Bound(t.Context())
		defer release()
		<-ctx.Done()
		require.ErrorIs(t, record.Wrap(ctx.Err()), errUtils.ErrStepTimeout)
		require.NoError(t, record.Finish(true), "a deadline-only record saves nothing")
	})

	t.Run("an invalid timeout fails before the step runs", func(t *testing.T) {
		_, err := BeginStepDeadline(t.Context(), &schema.WorkflowStep{Name: "build", Timeout: "soon"}, schema.TaskTypeShell, nil)
		require.ErrorIs(t, err, errUtils.ErrStepTimeoutInvalid)
	})
}
