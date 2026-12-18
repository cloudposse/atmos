package hooks

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	// Use yaml.v3 (not v2) so that WorkflowStep.UnmarshalYAML fires when decoding the
	// hook `with:` block — that custom unmarshaler owns the polymorphic `output`
	// and the container `action:`/`with:` keys, which yaml.v2 would silently skip.
	yaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/artifact/report"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// stepKindName is the discriminator for hooks that delegate to one step in the
// step registry (`kind: step`).
const stepKindName = "step"

// stepsKindName is the discriminator for hooks that delegate to an ordered list
// of registered steps (`kind: steps`).
const stepsKindName = "steps"

// init registers hook kinds that bridge component lifecycle hooks to the
// workflow/custom-command step registry (pkg/runner/step). `kind: step` runs
// one step; `kind: steps` runs an ordered list from `with:`. Their kind default
// on_failure is warn; before.* events override it to fail (see defaultOnFailure).
func init() {
	if err := RegisterKind(&Kind{
		Name:      stepKindName,
		Engine:    &stepEngine{},
		OnFailure: OnFailureWarn,
	}); err != nil {
		panic("failed to register built-in step kind: " + err.Error())
	}
	if err := RegisterKind(&Kind{
		Name:      stepsKindName,
		Engine:    &stepsEngine{},
		OnFailure: OnFailureWarn,
	}); err != nil {
		panic("failed to register built-in steps kind: " + err.Error())
	}
}

// stepEngine runs a registered step type as a hook. It builds a
// schema.WorkflowStep from the hook's `type:` and `with:` block, seeds the
// step's variable environment with the standard ATMOS_* variables plus the
// hook's `env:`, then executes the step through the same StepExecutor that
// workflows and custom commands use. Wrapper-level policy (`retry`, on_failure)
// is applied here, mirroring how pkg/runner/runner.go wraps step execution.
type stepEngine struct{}

// Run implements Engine.
func (stepEngine) Run(ctx *ExecContext) (*Output, error) {
	defer perf.Track(nil, "hooks.stepEngine.Run")()

	stepType := ctx.Hook.Type
	if stepType == "" {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("A hook with kind: step must set a step type").
			WithHint("Add a `type:` naming a registered step type (e.g. type: container)").
			Err()
	}
	if _, ok := runnerstep.Get(stepType); !ok {
		return nil, errUtils.Build(errUtils.ErrUnknownStepType).
			WithExplanationf("Hook step type %q is not a registered step type", stepType).
			WithHint("Run `atmos workflow` step types reference for the available types").
			WithContext("type", stepType).
			Err()
	}

	if _, err := ctx.stepDelimiters(); err != nil {
		return nil, err
	}
	vars := stepVariables(ctx)
	// A hook reuses the runner's artifact report: the step handler records the operation, and the
	// report is written once after the hook, so the hook output itself carries no second copy.
	defer vars.UseArtifactReport(ctx.AtmosConfig)()
	ws, err := stepFromHookWithVariables(ctx, vars)
	if err != nil {
		return nil, err
	}
	setDefaultStepWorkingDirectory(ctx, ws)
	ws.DryRun = ctx.DryRun
	policy := newHookStepPolicy(ctx)

	executor := runnerstep.NewStepExecutorWithVars(vars)
	runCtx := context.Background()
	if ctx.Stdout != nil || ctx.Stderr != nil {
		runCtx = runnerstep.WithOutputSuppressed(runCtx)
		executor.SetOutputWriters(runnerstep.OutputWriters{Stdout: ctx.Stdout, Stderr: ctx.Stderr})
	}

	var result *runnerstep.StepResult
	run := func(attemptCtx context.Context) error {
		r, runErr := runHookStep(&hookStepRun{runCtx: attemptCtx, ctx: ctx, vars: vars, policy: policy, step: ws, index: 0}, func(launchCtx context.Context) (*runnerstep.StepResult, error) {
			return executor.Execute(launchCtx, ws)
		})
		result = r
		return runErr
	}

	var runErr error
	switch {
	case ws.Retry == nil:
		// The step runs once. Its `timeout:` deadline starts here, so it also bounds applying
		// the step's identity, and the step's own error is returned as it is.
		runErr = runUnderStepDeadline(runCtx, ws, vars, run)
	case runnerstep.StepTimeoutBoundsRetries(effectiveStepType(ws.Type)):
		// One `timeout:` deadline bounds the whole step, retries and backoff included.
		runErr = runnerstep.RunWithStepRetry(runCtx, ws, vars, run)
	default:
		runErr = retry.Do(runCtx, ws.Retry, func() error { return run(runCtx) })
	}

	out := stepSummary(stepType, result, runErr)
	if runErr != nil {
		return out, ApplyOnFailure(ctx, runErr)
	}
	return out, nil
}

// runUnderStepDeadline runs fn under the step's `timeout:` deadline when the step type enforces
// it over its whole execution, so the deadline also bounds applying the step's identity. Other
// step types give `timeout:` their own meaning and run fn with ctx unchanged.
func runUnderStepDeadline(ctx context.Context, step *schema.WorkflowStep, vars *runnerstep.Variables, fn func(ctx context.Context) error) error {
	if !runnerstep.StepTimeoutBoundsRetries(effectiveStepType(step.Type)) {
		return fn(ctx)
	}
	return runnerstep.RunWithStepDeadline(ctx, step, vars, fn)
}

// effectiveStepType returns the type the executor runs for a step: a `kind: steps` child that
// omits `type:` is a shell step.
func effectiveStepType(stepType string) string {
	if strings.TrimSpace(stepType) == "" {
		return schema.TaskTypeShell
	}
	return stepType
}

// verifyStepHookType checks, at preflight, that a step-kind hook names a
// registered step type. It deliberately does not render or validate the
// `with:` block (which may still contain unrendered templates pre-auth); the
// engine validates the resolved step config at run time.
func verifyStepHookType(name, stepType string) error {
	if stepType == "" {
		return errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanationf("Hook %q (kind step) is missing a step type", name).
			WithHint("Add a `type:` naming a registered step type (e.g. type: container)").
			WithContext("hook", name).
			Err()
	}
	if _, ok := runnerstep.Get(stepType); !ok {
		return errUtils.Build(errUtils.ErrUnknownStepType).
			WithExplanationf("Hook %q references step type %q, which is not registered", name, stepType).
			WithContext("hook", name).
			WithContext("type", stepType).
			Err()
	}
	return nil
}

// StepFromHook builds a WorkflowStep from a step-kind hook. The `with:` block
// (already rendered by resolveHookForExecution) is round-tripped through YAML
// into the WorkflowStep — WorkflowStep is designed to unmarshal from YAML, so
// this reuses its tags and nested-struct decoding without a separate mapping.
func StepFromHook(hook *Hook) (*schema.WorkflowStep, error) {
	return stepFromHook(hook, "hook:"+hook.Type)
}

// StepFromHookNamed is StepFromHook for callers that know the hook's name (its key in the hooks
// map): a step that sets no `name:` of its own is labelled `hook:<hookName>` instead of
// `hook:<type>`, so run output identifies which hook ran.
func StepFromHookNamed(hookName string, hook *Hook) (*schema.WorkflowStep, error) {
	defer perf.Track(nil, "hooks.StepFromHookNamed")()

	return stepFromHook(hook, hookStepLabel(hookName, hook.Type))
}

// hookStepLabel returns the default step name for a hook: `hook:<hookName>`, falling back to
// `hook:<fallback>` when the hook name is unknown.
func hookStepLabel(hookName, fallback string) string {
	if hookName != "" {
		return "hook:" + hookName
	}
	return "hook:" + fallback
}

// stepFromHook decodes a step-kind hook into a WorkflowStep, labelling it defaultName when the
// `with:` block does not set a name.
func stepFromHook(hook *Hook, defaultName string) (*schema.WorkflowStep, error) {
	ws := &schema.WorkflowStep{}
	if hook.With != nil {
		data, err := yaml.Marshal(hook.With)
		if err != nil {
			return nil, errUtils.Build(errUtils.ErrInvalidConfig).
				WithCause(err).
				WithExplanation("Failed to encode the step hook `with:` block").
				Err()
		}
		if err := yaml.Unmarshal(data, ws); err != nil {
			return nil, errUtils.Build(errUtils.ErrInvalidConfig).
				WithCause(err).
				WithExplanation("Failed to decode the step hook `with:` block into a step").
				WithContext("type", hook.Type).
				Err()
		}
	}
	preserveGenericWith(ws, hook.With)
	// The envelope owns type and retry; they always win over anything in `with:`.
	ws.Type = hook.Type
	ws.Retry = hook.Retry
	if ws.Name == "" {
		ws.Name = defaultName
	}
	return ws, nil
}

// preserveGenericWith backfills ws.With from the hook's `with:` payload when
// the step's own YAML decode left it nil. StepFromHook and
// workflowStepFromHookPayload treat the hook's `with:` block as the step's
// own top-level YAML document rather than a nested `with:` key, so step
// types with flat WorkflowStep fields (archive, container, emulator, and
// others) decode correctly, but step types whose config lives entirely in
// the generic With map (store, tflint) have no flat fields to receive it and
// silently lose their whole configuration. Only backfills when the normal
// decode left With empty, so a step type that does define a real nested
// `with:` key of its own is left untouched.
func preserveGenericWith(ws *schema.WorkflowStep, payload any) {
	if ws.With != nil {
		return
	}
	if m, ok := payload.(map[string]any); ok {
		// script_source, script_source_sha256, and literal_fields are Atmos-recorded provenance,
		// not step parameters.
		ws.With = withoutScriptSource(m)
	}
}

// stepsEngine runs an ordered list of registered step types as a single hook.
// The hook envelope owns lifecycle concerns (`events`, `when`, `on_failure`,
// `retry`, `env`); `with:` is the ordered step payload.
type stepsEngine struct{}

// Run implements Engine.
func (stepsEngine) Run(ctx *ExecContext) (*Output, error) {
	defer perf.Track(nil, "hooks.stepsEngine.Run")()

	rawSteps, err := rawStepsFromHook(ctx.Hook)
	if err != nil {
		return nil, err
	}
	if _, err = ctx.stepDelimiters(); err != nil {
		return nil, err
	}

	// One report session spans every attempt of the hook, so the report is written once, after the
	// last attempt, and never by the hook output itself.
	artifactReport := report.NewSession(ctx.AtmosConfig)
	defer artifactReport.FlushAndLog()

	var lastResult *runnerstep.StepResult
	run := func() error {
		lastResult = nil
		// A retry is a fresh invocation of the step list. Neither template nor
		// process environment values from a failed attempt may leak into it.
		vars := stepVariables(ctx)
		vars.SetArtifactCollector(artifactReport)
		executor := runnerstep.NewStepExecutorWithVars(vars)
		runCtx := context.Background()
		if ctx.Stdout != nil || ctx.Stderr != nil {
			runCtx = runnerstep.WithOutputSuppressed(runCtx)
			executor.SetOutputWriters(runnerstep.OutputWriters{Stdout: ctx.Stdout, Stderr: ctx.Stderr})
		}
		policy := newHookStepPolicy(ctx)
		for i, rawStep := range rawSteps {
			step, resolveErr := workflowStepFromHookPayload(ctx, vars, rawStep)
			if resolveErr != nil {
				return resolveErr
			}
			setDefaultStepWorkingDirectory(ctx, step)
			step.DryRun = ctx.DryRun
			if step.Name == "" {
				step.Name = fmt.Sprintf("%s:%d", hookStepLabel(ctx.HookName, "steps"), i+1)
			}
			var result *runnerstep.StepResult
			runErr := runUnderStepDeadline(runCtx, step, vars, func(stepCtx context.Context) error {
				r, stepErr := runHookStep(&hookStepRun{runCtx: stepCtx, ctx: ctx, vars: vars, policy: policy, step: step, index: i}, func(launchCtx context.Context) (*runnerstep.StepResult, error) {
					return executor.Execute(launchCtx, step)
				})
				result = r
				return stepErr
			})
			if result != nil {
				lastResult = result
			}
			if runErr != nil {
				return runErr
			}
		}
		return nil
	}

	var runErr error
	if ctx.Hook.Retry != nil {
		runErr = retry.Do(context.Background(), ctx.Hook.Retry, run)
	} else {
		runErr = run()
	}

	out := stepsSummary(lastResult, runErr)
	if runErr != nil {
		return out, ApplyOnFailure(ctx, runErr)
	}
	return out, nil
}

// stepFromHookWithVariables resolves a single hook step just before it runs.
// This is distinct from StepFromHook, which remains the static decoder used by
// preflight and callers that do not have a running step environment.
func stepFromHookWithVariables(ctx *ExecContext, vars *runnerstep.Variables) (*schema.WorkflowStep, error) {
	ws, err := workflowStepFromHookPayload(ctx, vars, ctx.Hook.With)
	if err != nil {
		return nil, err
	}
	ws.Type = ctx.Hook.Type
	ws.Retry = ctx.Hook.Retry
	if ws.Name == "" {
		ws.Name = hookStepLabel(ctx.HookName, ctx.Hook.Type)
	}
	return ws, nil
}

// workflowStepFromHookPayload processes a raw step payload against the static
// hook template context plus the current step template environment, then
// decodes it through WorkflowStep's normal YAML unmarshaler.
func workflowStepFromHookPayload(ctx *ExecContext, vars *runnerstep.Variables, payload any) (*schema.WorkflowStep, error) {
	// raw is the payload before template rendering; script provenance is validated against it.
	raw := payload
	// Test children are rendered after matrix expansion and prior steps have results.
	// Rendering the entire tree here would evaluate .matrix/.steps before they exist.
	nested, deferred := deferredTestPayload(ctx, payload)
	if deferred != nil {
		payload = deferred
		vars.ResolveTestStep = func(s *schema.WorkflowStep, local *runnerstep.Variables) (*schema.WorkflowStep, error) {
			return resolveTestHookStep(ctx, s, local)
		}
	}
	processed, err := hookRendererFor(ctx, vars).value(payload, hookStepTemplateInfo(ctx, vars))
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to render a step hook payload").
			Err()
	}
	if deferred != nil {
		if m, ok := processed.(map[string]any); ok {
			m["steps"] = nested
		}
	}
	data, err := yaml.Marshal(processed)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to encode a rendered step hook payload").
			Err()
	}
	ws := &schema.WorkflowStep{}
	if err := yaml.Unmarshal(data, ws); err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to decode a rendered step hook payload into a step").
			Err()
	}
	preserveGenericWith(ws, processed)
	applyScriptSources(ctx.AtmosConfig, ws, raw)
	return ws, nil
}

func rawStepsFromHook(hook *Hook) ([]any, error) {
	if hook.With == nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("A hook with kind: steps must set `with:` to an ordered list of steps").
			WithHint("Add `with:` as a YAML list, e.g. `- type: emulator` followed by `- type: atmos`").
			Err()
	}
	data, err := yaml.Marshal(hook.With)
	if err != nil {
		return nil, err
	}
	var steps []any
	if err := yaml.Unmarshal(data, &steps); err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to decode the steps hook `with:` block into an ordered step list").
			Err()
	}
	if len(steps) == 0 {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("A hook with kind: steps must include at least one step in `with:`").
			Err()
	}
	return steps, nil
}

// hookRendererFor returns the renderer for a hook step payload. It renders with the delimiters the
// step variables use, so the payload and the step fields it produces share one pair.
func hookRendererFor(ctx *ExecContext, vars *runnerstep.Variables) hookRenderer {
	return hookRenderer{atmosConfig: ctx.AtmosConfig, delims: vars.TemplateDelimiters()}
}

func hookStepTemplateInfo(ctx *ExecContext, vars *runnerstep.Variables) *schema.ConfigAndStacksInfo {
	info := ctx.Info
	if ctx.Hook != nil && ctx.Hook.stepTemplateInfo != nil {
		info = ctx.Hook.stepTemplateInfo
	}
	if info == nil {
		info = &schema.ConfigAndStacksInfo{}
	}
	clone := *info
	section := make(map[string]any)
	for key, value := range info.ComponentSection {
		section[key] = value
	}
	templateData := vars.TemplateData()
	for key, value := range templateData {
		section[key] = value
	}
	clone.ComponentSection = section
	return &clone
}

// StepsFromHook builds an ordered list of WorkflowSteps from a steps-kind
// hook's `with:` block, round-tripped through YAML the same way
// StepFromHook does for a single step.
func StepsFromHook(hook *Hook) ([]schema.WorkflowStep, error) {
	if hook.With == nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("A hook with kind: steps must set `with:` to an ordered list of steps").
			WithHint("Add `with:` as a YAML list, e.g. `- type: emulator` followed by `- type: atmos`").
			Err()
	}

	data, err := yaml.Marshal(hook.With)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to encode the steps hook `with:` block").
			Err()
	}

	var steps []schema.WorkflowStep
	if err := yaml.Unmarshal(data, &steps); err != nil {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithCause(err).
			WithExplanation("Failed to decode the steps hook `with:` block into an ordered step list").
			Err()
	}
	if len(steps) == 0 {
		return nil, errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("A hook with kind: steps must include at least one step in `with:`").
			Err()
	}
	return steps, nil
}

func verifyStepsHookTypes(name string, hook *Hook) error {
	steps, err := StepsFromHook(hook)
	if err != nil {
		return err
	}
	for i := range steps {
		stepType := steps[i].Type
		if stepType == "" {
			stepType = "shell"
		}
		if _, ok := runnerstep.Get(stepType); !ok {
			return errUtils.Build(errUtils.ErrUnknownStepType).
				WithExplanationf("Hook %q step %d references step type %q, which is not registered", name, i+1, stepType).
				WithContext("hook", name).
				WithContext("type", stepType).
				Err()
		}
	}
	return nil
}

// stepVariables builds the step Variables for a kind: step/kind: steps lifecycle hook run: OS
// environment (via NewVariables' default), the standard ATMOS_* variables, the hook's own env:
// overrides, and the component working-directory anchor used by setDefaultStepWorkingDirectory
// and by any other relative step field.
func stepVariables(ctx *ExecContext) *runnerstep.Variables {
	vars := runnerstep.NewVariables()
	vars.SetAtmosConfig(ctx.AtmosConfig)
	// The engines resolved the delimiters (and surfaced any error) before building the variables,
	// so a failure here cannot occur; the default pair is the safe fallback for direct callers.
	if delims, err := ctx.stepDelimiters(); err == nil {
		vars.SetTemplateDelimiters(delims)
	}
	vars.PublishInfo = ctx.Info
	for k, v := range BuildAtmosEnv(ctx, "", "") {
		vars.SetEnv(k, v)
	}
	// The hook's own env: overrides/augments the ATMOS_* defaults, matching the
	// command kind where Hook.Env is layered on top of the standard variables.
	for k, v := range ctx.Hook.Env {
		vars.SetEnv(k, v)
	}
	// Anchor for a bare-relative explicit working_directory (see
	// isDotPrefixedWorkingDirectory in pkg/runner/step/handler_base.go). Uses
	// the same ComponentPath resolution setDefaultStepWorkingDirectory already
	// applies to an unset working_directory, so it stays compatible with
	// provisioned workdirs and metadata.component aliasing for free.
	vars.SetComponentWorkingDirectory(ComponentPath(ctx))
	vars.ScriptHook = scriptHookContext(ctx)
	// Lets `components.get` in a hook script look up components other than the hook's own.
	vars.SetScriptComponentInfoResolver(scriptComponentResolver(ctx))
	return vars
}

// AtmosStepType is the step type that re-invokes the atmos binary itself
// (pkg/runner/step.AtmosHandler). It must keep inheriting the ambient process
// working directory rather than defaulting to the component directory: the
// nested atmos process resolves its own atmos.yaml/stacks relative to that
// directory, and a component subdirectory won't necessarily contain (or sit
// under) the project's config root.
const AtmosStepType = "atmos"

// setDefaultStepWorkingDirectory gives lifecycle steps the same component directory as command
// hooks, anchoring at ComponentPath(ctx). See ApplyDefaultWorkingDirectory for the anchor-agnostic
// empty/bare/dot/absolute defaulting convention this delegates to.
func setDefaultStepWorkingDirectory(ctx *ExecContext, step *schema.WorkflowStep) {
	if step == nil {
		return
	}
	ApplyDefaultWorkingDirectory(step, ComponentPath(ctx))
	// Each child is a hook step too. Control groups execute children directly,
	// bypassing the sequential defaulting above.
	for i := range step.Steps {
		setDefaultStepWorkingDirectory(ctx, &step.Steps[i])
	}
}

// ApplyDefaultWorkingDirectory applies the shared empty/bare/dot/absolute working-directory
// defaulting convention (docs/prd/base-path-resolution-semantics.md) to step, anchoring an empty
// or bare-relative step.WorkingDirectory at anchorDir. An empty working_directory defaults to
// anchorDir outright. A non-empty, BARE value (no "./"/"../" prefix, not absolute -- e.g. "foo",
// "foo/bar") has no anchor of its own, so it's resolved relative to anchorDir too, rather than
// falling through to exec.Cmd.Dir's default of the ambient process CWD. A dot-prefixed value
// ("./foo", ".", "..", "../foo") is left as-is: exec.Cmd.Dir already resolves it against CWD,
// matching the "here means CWD" convention runtime sources use elsewhere. An absolute value is
// always left as-is. Steps of type: atmos are exempt: a nested atmos invocation must keep
// resolving its own atmos.yaml/stacks against the ambient process cwd.
func ApplyDefaultWorkingDirectory(step *schema.WorkflowStep, anchorDir string) {
	if step == nil || step.Type == AtmosStepType {
		return
	}
	if step.WorkingDirectory == "" {
		step.WorkingDirectory = anchorDir
		return
	}
	if IsBareRelativePath(step.WorkingDirectory) {
		step.WorkingDirectory = filepath.Join(anchorDir, step.WorkingDirectory)
	}
}

// IsBareRelativePath reports whether path is a BARE relative value -- not absolute, and not
// dot-prefixed ("./foo", "../foo", ".", "..") -- per the value classification in
// docs/prd/base-path-resolution-semantics.md.
func IsBareRelativePath(path string) bool {
	if filepath.IsAbs(path) {
		return false
	}
	sep := string(filepath.Separator)
	return path != "." && path != ".." &&
		!strings.HasPrefix(path, "./") && !strings.HasPrefix(path, "."+sep) &&
		!strings.HasPrefix(path, "../") && !strings.HasPrefix(path, ".."+sep)
}

// stepSummary builds a best-effort Output envelope for the step run. The step
// streams its own output to the terminal, so Body is left empty (no
// double-render); this Summary exists for run-page/PR consumers that key off
// status. Returns a non-nil Output even on error so callers can surface it.
func stepSummary(stepType string, result *runnerstep.StepResult, runErr error) *Output {
	summary := &Summary{Kind: stepKindName}
	switch {
	case runErr != nil:
		summary.Status = StatusFailure
		summary.Title = "step " + stepType + " failed"
	case result != nil && result.Skipped:
		summary.Status = StatusSuccess
		summary.Title = "step " + stepType + " skipped"
	default:
		summary.Status = StatusSuccess
		summary.Title = "step " + stepType + " ok"
	}
	log.Debug("Step hook finished", logKeyKind, stepKindName, "type", stepType, "status", summary.Status)
	return &Output{Summary: summary}
}

func stepsSummary(result *runnerstep.StepResult, runErr error) *Output {
	summary := &Summary{Kind: stepsKindName}
	switch {
	case runErr != nil:
		summary.Status = StatusFailure
		summary.Title = "steps failed"
	case result != nil && result.Skipped:
		summary.Status = StatusSuccess
		summary.Title = "steps skipped"
	default:
		summary.Status = StatusSuccess
		summary.Title = "steps ok"
	}
	log.Debug("Steps hook finished", logKeyKind, stepsKindName, "status", summary.Status)
	return &Output{Summary: summary}
}

// deferredTestPayload extracts test children without mutating the hook payload.
func deferredTestPayload(ctx *ExecContext, payload any) (any, map[string]any) {
	data, err := yaml.Marshal(payload)
	if err != nil {
		return nil, nil
	}
	var m map[string]any
	if yaml.Unmarshal(data, &m) != nil {
		return nil, nil
	}
	kind, _ := m["type"].(string)
	if kind != "test" && ctx.Hook.Type != "test" {
		return nil, nil
	}
	nested, ok := m["steps"]
	if !ok {
		return nil, nil
	}
	delete(m, "steps")
	return nested, m
}

// resolveTestHookStep applies hook YAML functions and templates to one expanded leaf.
func resolveTestHookStep(ctx *ExecContext, s *schema.WorkflowStep, vars *runnerstep.Variables) (*schema.WorkflowStep, error) {
	copy := *s
	copy.Steps = nil
	data, err := yaml.Marshal(&copy)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err = yaml.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	// LiteralFields has no YAML key, so put the markers back into the payload for the renderer
	// to skip the fields written with !literal.
	if len(copy.LiteralFields) > 0 {
		payload[schema.LiteralFieldsKey] = copy.LiteralFields
	}
	// Generic handler parameters are excluded from WorkflowStep's YAML fields.
	// Restore them before rendering so expanded matrix and hook variables apply.
	if copy.With != nil {
		payload["with"] = copy.With
	}
	rendered, err := hookRendererFor(ctx, vars).value(payload, hookStepTemplateInfo(ctx, vars))
	if err != nil {
		return nil, err
	}
	data, err = yaml.Marshal(rendered)
	if err != nil {
		return nil, err
	}
	var result schema.WorkflowStep
	if err = yaml.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	result.Steps = s.Steps
	result.DryRun = s.DryRun
	// ScriptSource and LiteralFields have no YAML key, so the round trip above drops them.
	result.ScriptSource = s.ScriptSource
	result.LiteralFields = s.LiteralFields
	return &result, nil
}
