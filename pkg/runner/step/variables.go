package step

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"sort"
	"strings"
	"text/template"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/script"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

const (
	defaultTemplatePasses = 1
	protectedTemplateOpen = "\x00ATMOS_TMPL_OPEN\x00"
)

// TemplateRenderer renders one template pass with the provided data.
type TemplateRenderer func(name, input string, data any) (string, error)

type ComponentInfoResolver func(ctx context.Context, component, stack, componentType string) (*schema.ConfigAndStacksInfo, error)

// Variables holds step outputs accessible via Go templates.
type Variables struct {
	// Automation calls inherit nesting depth and terminal restrictions across embedded scripts.
	automationDepth    int
	automationParallel bool
	// Steps maps step names to their results.
	Steps map[string]*StepResult
	// Env contains environment variables.
	Env map[string]string
	// templateEnv contains the environment variables exposed to Go templates.
	// It is intentionally distinct from Env: an env step with export: false
	// updates templateEnv without changing the environment of later processes.
	templateEnv map[string]string
	// templateOnlyEnv holds the values SetTemplateEnv published (env steps), so ReplaceEnv and
	// ResetEnv keep them for templates across step environments.
	templateOnlyEnv map[string]string
	// Flags contains workflow command-line flags exposed to step templates.
	Flags map[string]string
	// OutputWriters routes subprocess output through component-scoped streams.
	OutputWriters OutputWriters
	// ResolveTestStep renders a test leaf with its execution-time hook facts.
	// It receives the branch-local Variables; implementations must not capture mutable parent state.
	ResolveTestStep     func(*schema.WorkflowStep, *Variables) (*schema.WorkflowStep, error)
	AtmosConfig         *schema.AtmosConfiguration
	ToolchainPATH       string
	componentInfo       ComponentInfoResolver
	scriptComponentInfo ComponentInfoResolver
	// ScriptHook supplies host-owned lifecycle facts to embedded script steps.
	ScriptHook *script.HookContext
	// ScriptArgs holds positional arguments supplied by the host. Embedded scripts read them as
	// ctx.args and shell steps as $1, $2, and "$@".
	ScriptArgs []string
	// HookStdin holds the standard input a Git hook received. The first shell step reads it as its
	// standard input. It is shared by every branch cloned from this Variables.
	HookStdin *HookStdin
	// PublishInfo carries an immutable component scope for named publishing targets.
	PublishInfo *schema.ConfigAndStacksInfo
	// componentWorkingDir is the effective on-disk working directory of the
	// hook's component (pkg/hooks.ComponentPath's return value), used only to
	// anchor a bare-relative (non-dot-prefixed) explicit step.WorkingDirectory
	// value in BaseHandler.resolveWorkingDirectory. Populated exclusively by
	// pkg/hooks (via SetComponentWorkingDirectory); workflows and custom
	// commands never set it, so bare-relative working_directory values there
	// keep resolving against the process cwd exactly as before this field
	// existed. Distinct from componentInfo/SetComponentInfoResolver above,
	// which is an unrelated lookup-by-name resolver for arbitrary components,
	// used only by tflint.go and populated only by workflows/custom commands.
	componentWorkingDir string
	templateRoots       map[string]any
	templateRenderer    TemplateRenderer
	templatePasses      int
	protectedRoots      map[string]struct{}
	// templateDelims is the delimiter pair step templates use for detection, multi-pass
	// rendering, and value protection. The zero value is the default "{{" and "}}".
	templateDelims delimiters.Delimiters
	// stageIndex tracks current stage position (1-indexed).
	stageIndex int
	// totalStages tracks total number of stage steps in workflow.
	totalStages int
	// artifacts holds the retained operation identities and the report collector of artifact steps.
	// It is shared by every Variables cloned from this one.
	artifacts *artifactSession
	// artifactScope numbers the artifact operations of a parallel branch. It is nil outside a branch,
	// where the session's root scope applies.
	artifactScope *artifactScope
}

// OutputWriters routes step subprocess output through component-scoped streams.
type OutputWriters struct {
	Stdout io.Writer
	Stderr io.Writer
}

// NewVariables creates a new Variables instance with OS environment pre-populated.
func NewVariables() *Variables {
	defer perf.Track(nil, "step.NewVariables")()

	v := &Variables{
		Steps:          make(map[string]*StepResult),
		Env:            make(map[string]string),
		templateEnv:    make(map[string]string),
		Flags:          make(map[string]string),
		templateRoots:  make(map[string]any),
		templatePasses: defaultTemplatePasses,
		artifacts:      newArtifactSession(),
	}
	// Pre-populate with OS environment variables.
	v.LoadOSEnv()
	return v
}

// LoadOSEnv populates the Env map with all OS environment variables.
func (v *Variables) LoadOSEnv() {
	defer perf.Track(nil, "step.Variables.LoadOSEnv")()

	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 {
			v.Env[parts[0]] = parts[1]
			v.templateEnv[parts[0]] = parts[1]
		}
	}
}

// Set stores a step result by name.
func (v *Variables) Set(name string, result *StepResult) {
	defer perf.Track(nil, "step.Variables.Set")()

	v.Steps[name] = result
}

// SetWithOutputs evaluates declared outputs and stores a step result by name.
func (v *Variables) SetWithOutputs(name string, result *StepResult, outputs map[string]string) error {
	defer perf.Track(nil, "step.Variables.SetWithOutputs")()

	if result == nil {
		return nil
	}
	if len(outputs) > 0 {
		evaluated, err := v.ResolveOutputs(outputs, result)
		if err != nil {
			return err
		}
		if result.Outputs == nil {
			result.Outputs = make(map[string]string)
		}
		for k, val := range evaluated {
			result.Outputs[k] = val
		}
	}
	v.Set(name, result)
	return nil
}

// EnvSlice returns the variable environment as a sorted slice of "KEY=VALUE"
// entries, suitable for use as a subprocess environment. The slice is the
// complete environment (it includes the inherited OS environment loaded by
// NewVariables plus any workflow/step/identity-resolved entries), so callers can
// hand it to a container runtime via container.EnvSetter to carry credentials
// materialized by auth integrations (e.g. DOCKER_CONFIG for ECR login).
func (v *Variables) EnvSlice() []string {
	defer perf.Track(nil, "step.Variables.EnvSlice")()

	keys := make([]string, 0, len(v.Env))
	for k := range v.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+v.Env[k])
	}
	return env
}

// EnsureBinaryInPath prepends the directory of binaryPath to the PATH variable
// unless it is already present, matching the existing key's casing (Windows
// uses "Path"). Command- or step-level env can override PATH entirely; calling
// this afterwards preserves the guarantee that a bare `atmos` in steps
// resolves to the running binary.
func (v *Variables) EnsureBinaryInPath(binaryPath string) {
	defer perf.Track(nil, "step.Variables.EnsureBinaryInPath")()

	updated := envpkg.EnsureBinaryInPath(v.EnvSlice(), binaryPath)
	pathValue := envpkg.GetPathFromEnvironment(updated)
	key := "PATH"
	for k := range v.Env {
		if strings.EqualFold(k, "PATH") {
			key = k
			break
		}
	}
	v.SetEnv(key, pathValue)
}

// GetValue returns a step's primary value.
func (v *Variables) GetValue(stepName string) (string, bool) {
	defer perf.Track(nil, "step.Variables.GetValue")()

	if result, ok := v.Steps[stepName]; ok {
		return result.Value, true
	}
	return "", false
}

// GetValues returns a step's multiple values.
func (v *Variables) GetValues(stepName string) ([]string, bool) {
	defer perf.Track(nil, "step.Variables.GetValues")()

	if result, ok := v.Steps[stepName]; ok {
		return result.Values, true
	}
	return nil, false
}

// SetEnv sets an environment variable.
func (v *Variables) SetEnv(key, value string) {
	defer perf.Track(nil, "step.Variables.SetEnv")()

	if v.Env == nil {
		v.Env = make(map[string]string)
	}
	if v.templateEnv == nil {
		v.templateEnv = make(map[string]string)
	}
	v.Env[key] = value
	v.templateEnv[key] = value
	delete(v.templateOnlyEnv, key)
}

// SetTemplateEnv stores an environment variable only for Go template
// resolution. It does not modify the environment supplied to subprocesses.
func (v *Variables) SetTemplateEnv(key, value string) {
	defer perf.Track(nil, "step.Variables.SetTemplateEnv")()

	if v.templateEnv == nil {
		v.templateEnv = make(map[string]string)
	}
	if v.templateOnlyEnv == nil {
		v.templateOnlyEnv = make(map[string]string)
	}
	v.templateEnv[key] = value
	v.templateOnlyEnv[key] = value
}

// ReplaceEnv sets a step's own environment, for both subprocesses and Go templates, so no value a
// previous step's environment set remains (for example, an earlier identity's credentials).
// Values env steps published with SetTemplateEnv stay available to templates; a key env sets wins
// for this step only, and the next ResetEnv restores the published value.
func (v *Variables) ReplaceEnv(env map[string]string) {
	defer perf.Track(nil, "step.Variables.ReplaceEnv")()

	v.setEnvironments(env, false)
}

// ResetEnv drops the previous step's environment before a new step renders anything: env (the
// base environment and persistent env-step values) becomes the environment for subprocesses and
// Go templates, with the values env steps published with SetTemplateEnv above it in templates.
func (v *Variables) ResetEnv(env map[string]string) {
	defer perf.Track(nil, "step.Variables.ResetEnv")()

	v.setEnvironments(env, true)
}

// setEnvironments replaces Env and templateEnv with env and adds the published template-only
// values to templateEnv: above env when publishedWin, otherwise only for keys env does not set.
func (v *Variables) setEnvironments(env map[string]string, publishedWin bool) {
	templateEnv := make(map[string]string, len(env)+len(v.templateOnlyEnv))
	maps.Copy(templateEnv, env)
	for key, value := range v.templateOnlyEnv {
		if _, set := env[key]; set && !publishedWin {
			continue
		}
		templateEnv[key] = value
	}
	v.Env = maps.Clone(env)
	if v.Env == nil {
		v.Env = make(map[string]string)
	}
	v.templateEnv = templateEnv
}

// SetProcessEnv stores an environment variable only for subprocess execution.
// It does not modify the environment exposed to Go templates.
func (v *Variables) SetProcessEnv(key, value string) {
	defer perf.Track(nil, "step.Variables.SetProcessEnv")()

	if v.Env == nil {
		v.Env = make(map[string]string)
	}
	v.Env[key] = value
}

// ScopeProcessEnv replaces the environment supplied to subprocesses with env ("KEY=value"
// entries, later entries winning) and returns a function that restores the previous one. It is
// used to run one step as an identity without leaking that identity's credentials into the steps
// that follow. The environment exposed to Go templates is not changed, so credentials are never
// readable from a template.
//
// The restore function does not discard what the step itself exported during the scope (the
// `env` step type sets variables for later steps through SetProcessEnv). When it runs, each key
// of the scoped environment is classified against env as it was at scope start:
//
//   - A key the step set or changed (absent from env, or holding a different value) is carried
//     into the restored environment with the step's value.
//   - A key the identity environment introduced or overrode, and the step did not touch, is
//     dropped: an identity key that was not in the previous environment disappears, and one that
//     was returns to its previous value.
//   - A key the identity environment omitted is restored from the previous environment.
//
// A step that writes a key with exactly the value the identity environment already holds cannot
// be told apart from an untouched key, so that write is not carried over.
func (v *Variables) ScopeProcessEnv(env []string) func() {
	defer perf.Track(nil, "step.Variables.ScopeProcessEnv")()

	previous := v.Env
	scoped := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, found := strings.Cut(entry, "=")
		if !found || key == "" {
			continue
		}
		scoped[key] = value
	}
	provided := maps.Clone(scoped)
	v.Env = scoped
	return func() { v.Env = restoreScopedEnv(previous, provided, v.Env) }
}

// restoreScopedEnv builds the environment that follows a scope: the previous environment plus the
// keys the step set or changed since the scope began, whose starting content was provided.
func restoreScopedEnv(previous, provided, current map[string]string) map[string]string {
	carried := make(map[string]string)
	for key, value := range current {
		if start, ok := provided[key]; !ok || start != value {
			carried[key] = value
		}
	}
	if previous == nil && len(carried) == 0 {
		return nil
	}
	restored := make(map[string]string, len(previous))
	maps.Copy(restored, previous)
	maps.Copy(restored, carried)
	return restored
}

// SetFlag sets a workflow flag variable.
func (v *Variables) SetFlag(key, value string) {
	defer perf.Track(nil, "step.Variables.SetFlag")()

	if v.Flags == nil {
		v.Flags = make(map[string]string)
	}
	v.Flags[key] = value
}

// SetAtmosConfig stores the active Atmos configuration for step handlers that
// need to respect process-level settings such as native CI summary controls.
func (v *Variables) SetAtmosConfig(config *schema.AtmosConfiguration) {
	defer perf.Track(nil, "step.Variables.SetAtmosConfig")()

	v.AtmosConfig = config
}

func (v *Variables) SetToolchainPATH(path string) {
	defer perf.Track(nil, "step.Variables.SetToolchainPATH")()

	v.ToolchainPATH = path
}

func (v *Variables) SetComponentInfoResolver(resolver ComponentInfoResolver) {
	defer perf.Track(nil, "step.Variables.SetComponentInfoResolver")()

	v.componentInfo = resolver
}

// SetComponentWorkingDirectory records the effective on-disk working
// directory of the current hook's component (pkg/hooks.ComponentPath(ctx)),
// used to anchor a bare-relative explicit step.WorkingDirectory value. Only
// pkg/hooks calls this.
func (v *Variables) SetComponentWorkingDirectory(path string) {
	defer perf.Track(nil, "step.Variables.SetComponentWorkingDirectory")()

	v.componentWorkingDir = path
}

func (v *Variables) ResolveComponentInfo(ctx context.Context, component, stack, componentType string) (*schema.ConfigAndStacksInfo, error) {
	defer perf.Track(nil, "step.Variables.ResolveComponentInfo")()

	if v.componentInfo != nil {
		return v.componentInfo(ctx, component, stack, componentType)
	}
	return &schema.ConfigAndStacksInfo{
		Stack:            stack,
		ComponentType:    componentType,
		ComponentFromArg: component,
		Component:        component,
		FinalComponent:   component,
	}, nil
}

// SetTemplateData sets extra root values exposed during template resolution.
func (v *Variables) SetTemplateData(data map[string]any) {
	defer perf.Track(nil, "step.Variables.SetTemplateData")()

	v.templateRoots = make(map[string]any, len(data))
	for key, value := range data {
		v.templateRoots[key] = value
	}
}

// SetTemplateRoot updates one root while preserving the other invocation inputs.
func (v *Variables) SetTemplateRoot(name string, value any) {
	defer perf.Track(nil, "step.Variables.SetTemplateRoot")()

	if v.templateRoots == nil {
		v.templateRoots = make(map[string]any)
	}
	v.templateRoots[name] = value
}

// SetTemplateRenderer sets the one-pass renderer used by Resolve.
func (v *Variables) SetTemplateRenderer(renderer TemplateRenderer) {
	defer perf.Track(nil, "step.Variables.SetTemplateRenderer")()

	v.templateRenderer = renderer
}

// SetTemplateDelimiters sets the delimiter pair that step templates use. The pair must match
// the one the template renderer parses with. The zero value selects the default "{{" and "}}".
func (v *Variables) SetTemplateDelimiters(d delimiters.Delimiters) {
	defer perf.Track(nil, "step.Variables.SetTemplateDelimiters")()

	v.templateDelims = d.Normalize()
}

// ApplyTemplateDelimiters resolves the effective step delimiters from config (see
// delimiters.ForSteps) and installs them. Hosts that render with the built-in renderer call it
// once per invocation; hosts that install their own renderer pass the same pair to it.
func (v *Variables) ApplyTemplateDelimiters(config *schema.AtmosConfiguration) error {
	defer perf.Track(config, "step.Variables.ApplyTemplateDelimiters")()

	d, err := delimiters.ForSteps(config)
	if err != nil {
		return err
	}
	v.SetTemplateDelimiters(d)
	return nil
}

// TemplateDelimiters returns the delimiter pair step templates use. A nil receiver reports the
// default pair.
func (v *Variables) TemplateDelimiters() delimiters.Delimiters {
	defer perf.Track(nil, "step.Variables.TemplateDelimiters")()

	if v == nil {
		return delimiters.Default()
	}
	return v.templateDelims.Normalize()
}

// SetTemplatePasses sets the maximum number of render passes used by Resolve.
func (v *Variables) SetTemplatePasses(passes int) {
	defer perf.Track(nil, "step.Variables.SetTemplatePasses")()

	if passes < 1 {
		passes = defaultTemplatePasses
	}
	v.templatePasses = passes
}

// ProtectTemplateRoots prevents template markers in selected roots from being
// re-evaluated during later render passes.
func (v *Variables) ProtectTemplateRoots(roots ...string) {
	defer perf.Track(nil, "step.Variables.ProtectTemplateRoots")()

	v.protectedRoots = make(map[string]struct{}, len(roots))
	for _, root := range roots {
		v.protectedRoots[root] = struct{}{}
	}
}

// templateData returns the data structure for Go template execution.
func (v *Variables) templateData() map[string]any {
	steps := make(map[string]any, len(v.Steps))
	for name, result := range v.Steps {
		stepData := map[string]any{
			"value":    result.Value,
			"values":   result.Values,
			"metadata": result.Metadata,
			"outputs":  result.Outputs,
			"skipped":  result.Skipped,
			"error":    result.Error,
		}
		for key, value := range result.Metadata {
			stepData[key] = value
		}
		steps[name] = stepData
	}
	data := map[string]any{
		"steps": steps,
		"Env":   v.templateEnv,
		"env":   v.templateEnv,
		"Flags": v.Flags,
		"flags": v.Flags,
	}
	for key, value := range v.templateRoots {
		data[key] = value
	}
	return data
}

// TemplateData returns the data structure used for Go template execution.
func (v *Variables) TemplateData() map[string]any {
	defer perf.Track(nil, "step.Variables.TemplateData")()

	return v.templateData()
}

func (v *Variables) outputTemplateData(result *StepResult) map[string]any {
	data := v.templateData()
	data["value"] = result.Value
	data["values"] = result.Values
	data["metadata"] = result.Metadata
	data["outputs"] = result.Outputs
	data["skipped"] = result.Skipped
	data["error"] = result.Error
	for key, value := range result.Metadata {
		data[key] = value
	}
	return data
}

// ResolveOutputs resolves a step's declared outputs against the current result
// and all previously stored step results.
func (v *Variables) ResolveOutputs(outputs map[string]string, result *StepResult) (map[string]string, error) {
	defer perf.Track(nil, "step.Variables.ResolveOutputs")()

	resolved := make(map[string]string, len(outputs))
	for key, value := range outputs {
		resolvedValue, err := v.resolveTemplate(fmt.Sprintf("step-output-%s", key), value, v.outputTemplateData(result))
		if err != nil {
			return nil, fmt.Errorf("failed to resolve output %s: %w", key, err)
		}
		resolved[key] = resolvedValue
	}
	return resolved, nil
}

// Resolve resolves Go templates in the given string using variable data.
func (v *Variables) Resolve(input string) (string, error) {
	defer perf.Track(nil, "step.Variables.Resolve")()

	if input == "" {
		return "", nil
	}

	return v.resolveTemplate("step", input, v.templateData())
}

// ResolveWith resolves Go templates in input using the current variable data
// with envOverlay merged on top of the persisted env for this call only. The
// overlay does not mutate the Variables' env, so a per-step environment does
// not leak into later steps' template context.
func (v *Variables) ResolveWith(input string, envOverlay map[string]string) (string, error) {
	defer perf.Track(nil, "step.Variables.ResolveWith")()

	if input == "" {
		return "", nil
	}
	data := v.templateData()
	if len(envOverlay) > 0 {
		merged := make(map[string]string, len(v.templateEnv))
		for key, value := range v.templateEnv {
			merged[key] = value
		}
		for key, value := range envOverlay {
			merged[key] = value
		}
		// templateData() returns a fresh map, so replacing these keys does not
		// affect v.Env.
		data["Env"] = merged
		data["env"] = merged
	}
	return v.resolveTemplate("step", input, data)
}

// ResolveWithFallback resolves templates using the current template environment
// first, then supplies values from envFallback only for keys that are not
// already present. This is useful for workflow-level environment rendering:
// an earlier env step must win over the initial process environment while
// global/base values remain available when no template value was assigned.
func (v *Variables) ResolveWithFallback(input string, envFallback map[string]string) (string, error) {
	defer perf.Track(nil, "step.Variables.ResolveWithFallback")()

	if input == "" {
		return "", nil
	}
	data := v.templateData()
	if len(envFallback) > 0 {
		merged := make(map[string]string, len(v.templateEnv))
		for key, value := range v.templateEnv {
			merged[key] = value
		}
		for key, value := range envFallback {
			if _, exists := merged[key]; !exists {
				merged[key] = value
			}
		}
		data["Env"] = merged
		data["env"] = merged
	}
	return v.resolveTemplate("step", input, data)
}

// ResolveEnvMap resolves Go templates in a map of environment variables.
func (v *Variables) ResolveEnvMap(envMap map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "step.Variables.ResolveEnvMap")()

	if envMap == nil {
		return nil, nil
	}

	result := make(map[string]string, len(envMap))
	for key, value := range envMap {
		resolved, err := v.Resolve(value)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve env var %s: %w", key, err)
		}
		result[key] = resolved
	}
	return result, nil
}

func (v *Variables) resolveTemplate(name, input string, data map[string]any) (string, error) {
	safeData := v.protectTemplateData(data)
	passes := v.templatePasses
	if passes < 1 {
		passes = defaultTemplatePasses
	}

	delims := v.TemplateDelimiters()
	result := input
	for pass := 0; pass < passes; pass++ {
		if pass > 0 && !delims.Contains(result) {
			break
		}
		processed, err := v.renderTemplatePass(fmt.Sprintf("%s-pass-%d", name, pass+1), result, safeData)
		if err != nil {
			return "", err
		}
		result = processed
		if processed == input || processed == "" {
			break
		}
		input = processed
	}
	return delims.Unprotect(result, protectedTemplateOpen), nil
}

func (v *Variables) renderTemplatePass(name, input string, data map[string]any) (string, error) {
	if v.templateRenderer != nil {
		return v.templateRenderer(name, input, data)
	}

	tmpl, err := v.TemplateDelimiters().Apply(template.New(name)).Parse(input)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}

func (v *Variables) protectTemplateData(data map[string]any) map[string]any {
	if len(v.protectedRoots) == 0 {
		return data
	}

	delims := v.TemplateDelimiters()
	out := make(map[string]any, len(data))
	for key, value := range data {
		if _, ok := v.protectedRoots[key]; ok {
			out[key] = protectTemplateValue(delims, value)
			continue
		}
		out[key] = value
	}
	return out
}

func protectTemplateValue(delims delimiters.Delimiters, value any) any {
	switch typed := value.(type) {
	case string:
		return delims.Protect(typed, protectedTemplateOpen)
	case map[string]string:
		out := make(map[string]string, len(typed))
		for key, value := range typed {
			out[key] = delims.Protect(value, protectedTemplateOpen)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, value := range typed {
			if str, ok := value.(string); ok {
				out[key] = delims.Protect(str, protectedTemplateOpen)
				continue
			}
			out[key] = value
		}
		return out
	case []string:
		out := make([]string, len(typed))
		for i, value := range typed {
			out[i] = delims.Protect(value, protectedTemplateOpen)
		}
		return out
	default:
		return value
	}
}
