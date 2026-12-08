package hooks

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v2"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci"
	_ "github.com/cloudposse/atmos/pkg/ci/plugins/cloudformation" // Register cloudformation CI plugin.
	_ "github.com/cloudposse/atmos/pkg/ci/plugins/helm"           // Register helm CI plugin.
	_ "github.com/cloudposse/atmos/pkg/ci/plugins/helmfile"       // Register helmfile CI plugin.
	_ "github.com/cloudposse/atmos/pkg/ci/plugins/kubernetes"     // Register kubernetes CI plugin.
	_ "github.com/cloudposse/atmos/pkg/ci/plugins/terraform"      // Register terraform CI plugin.
	_ "github.com/cloudposse/atmos/pkg/ci/providers/generic"      // Register generic CI provider.
	_ "github.com/cloudposse/atmos/pkg/ci/providers/gitea"
	_ "github.com/cloudposse/atmos/pkg/ci/providers/github" // Register GitHub Actions CI provider.
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependencies"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	u "github.com/cloudposse/atmos/pkg/utils"
)

var errRenderedHookNotMap = errors.New("rendered hook is not a map")

// logKeyStatus is the structured-log/template key for a hook's lifecycle outcome status.
const logKeyStatus = "status"

// runHookLogGroup is a test seam for wrapping each lifecycle hook in CI log
// group markers without making hooks tests depend on the active CI provider.
//
//nolint:gochecknoglobals // test seam for CI log grouping.
var runHookLogGroup = ci.Group

type Hooks struct {
	config *schema.AtmosConfiguration
	info   *schema.ConfigAndStacksInfo
	items  map[string]Hook

	// sections is the full component section returned by
	// ExecuteDescribeComponent during GetHooks. We hold onto it because
	// preflight needs dependencies.tools, which is sibling to `hooks` in
	// the same section — and info.ComponentSection isn't necessarily
	// populated by the time RunAll fires for terraform/helmfile callers.
	sections map[string]any

	// preflightDone preserves the legacy "already checked" marker for tests.
	preflightDone bool
	// preflightedKeys tracks the runnable hook filter used for each preflight.
	// Preflight only verifies hooks that can run for the current event, status,
	// and CI state, so a Hooks instance reused across different outcomes must
	// not skip checks when the runnable hook set changes.
	preflightedKeys map[hookPreflightKey]bool
	// toolchainPATH is the PATH fragment containing toolchain-installed
	// binary directories. Populated by preflight; consumed by CommandEngine.
	toolchainPATH string
	stdout        io.Writer
	stderr        io.Writer

	// outcome is the lifecycle operation result (success/failure) for the next
	// RunAll, set by SetOutcome. Zero value defaults to success.
	outcome Outcome
	// operationEnv carries extra ATMOS_* variables for repo-level operations
	// built by NewOperationHooks. Nil for component hooks.
	operationEnv map[string]string
	// operation marks hooks built by NewOperationHooks (no component dependencies section).
	operation    bool
	policyBundle *policy.Bundle
	policyCI     *policy.CISnapshot
}

// sortedHookNames returns the hook names in lexical order. Execution, preflight, and
// verification all iterate in this order so a run is deterministic.
func (h *Hooks) sortedHookNames() []string {
	names := make([]string, 0, len(h.items))
	for name := range h.items {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (h Hooks) HasHooks() bool {
	return len(h.items) > 0 || h.policyBundle != nil
}

func GetHooks(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*Hooks, error) {
	return getGovernedHooks(atmosConfig, info)
}

func getComponentHooks(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*Hooks, error) {
	if info.ComponentFromArg == "" || info.Stack == "" {
		return &Hooks{
			config: atmosConfig,
			info:   info,
			items:  nil,
		}, nil
	}

	// ProcessYamlFunctions must be false here. GetHooks runs in PreRunE before
	// auth credentials are provisioned (AuthManager is nil). YAML functions like
	// !terraform.state need AWS credentials to read S3 state — processing them
	// here would fail. The hooks section itself is static config (event names,
	// commands, store names) and does not use YAML functions.
	sections, err := e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
		AtmosConfig:   atmosConfig,
		Component:     info.ComponentFromArg,
		Stack:         info.Stack,
		ComponentType: info.ComponentType,
		// Hook discovery only needs static hook metadata; avoid template rendering
		// here to prevent pre-auth side effects during command preflight.
		ProcessTemplates:     false,
		ProcessYamlFunctions: false,
		Skip:                 []string{},
		AuthManager:          nil,
	})
	if err != nil {
		return &Hooks{}, err
	}

	hooksSection, ok := sections["hooks"].(map[string]any)
	if !ok {
		// No hooks defined or wrong type, return empty hooks.
		return &Hooks{
			config:   atmosConfig,
			info:     info,
			items:    nil,
			sections: sections,
		}, nil
	}

	yamlData, err := yaml.Marshal(hooksSection)
	if err != nil {
		return &Hooks{}, fmt.Errorf("failed to marshal hooksSection: %w", err)
	}

	var items map[string]Hook
	err = yaml.Unmarshal(yamlData, &items)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal to Hooks: %w", err)
	}

	if err := ValidateEvents(atmosConfig.Edition, items); err != nil {
		return nil, err
	}

	hooks := Hooks{
		config:   atmosConfig,
		info:     info,
		items:    items,
		sections: sections,
	}

	return &hooks, nil
}

// SetOutcome records the lifecycle operation outcome (success/failure) for the
// next RunAll. Hooks are filtered by their `when` against this status, and the
// outcome is exposed to engines (env vars, template context). A zero value (or
// not calling this) defaults to a successful outcome, preserving the original
// behavior where after-* hooks fired only on success.
func (h *Hooks) SetOutcome(outcome Outcome) {
	h.outcome = outcome
}

func (h *Hooks) RunAll(event HookEvent, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, cmd *cobra.Command, args []string) error {
	defer perf.Track(atmosConfig, "hooks.Hooks.RunAll")()

	if err := h.validateEvents(atmosConfig); err != nil {
		return err
	}

	outcome := h.outcome
	if outcome.Status == "" {
		outcome.Status = RunSuccess
	}
	if err := h.runPolicyHooks(&hookRunContext{event: event, atmosConfig: atmosConfig, info: info, cmd: cmd, args: args, outcome: outcome, operationEnv: h.operationEnv}); err != nil {
		return err
	}

	log.Debug("Running hooks", "count", len(h.items), logKeyStatus, outcome.Status)
	skipPredicate := NewSkipPredicate(ResolveSkipHooks(cmd))
	filter := hookFilter{
		event:         event.Normalize(),
		skipPredicate: skipPredicate,
		status:        outcome.Status,
		isCI:          telemetry.IsCI(),
		stack:         info.Stack,
		component:     info.ComponentFromArg,
	}

	// Preflight runs once per command lifecycle: install component
	// dependencies up front and verify every hook's binary resolves before
	// any terraform action runs. Failures here surface BEFORE terraform —
	// users find out their hook is misconfigured before plan/apply takes
	// time, not after. The outcome status is threaded through so a hook that
	// won't run for this outcome (e.g. a success-only hook on the failure
	// path) doesn't fail preflight and block the hooks that should run.
	if err := h.preflight(atmosConfig, info, filter); err != nil {
		return err
	}

	runCtx := hookRunContext{
		event:       event,
		atmosConfig: atmosConfig,
		info:        info,
		cmd:         cmd,
		args:        args,
		filter:      filter,
		outcome:     outcome,

		operationEnv: h.operationEnv,
	}
	for _, name := range h.sortedHookNames() {
		hook := h.items[name]
		if err := h.runHookIfMatch(name, &hook, &runCtx); err != nil {
			return err
		}
	}
	return nil
}

type hookRunContext struct {
	event       HookEvent
	atmosConfig *schema.AtmosConfiguration
	info        *schema.ConfigAndStacksInfo
	cmd         *cobra.Command
	args        []string
	filter      hookFilter
	outcome     Outcome
	// operationEnv mirrors Hooks.operationEnv so policy-selected hooks, which run on a
	// separate trusted Hooks value, still receive the operation variables.
	operationEnv map[string]string
}

func (h *Hooks) runHookIfMatch(name string, hook *Hook, ctx *hookRunContext) error {
	if !hook.MatchesEvent(ctx.filter.event) {
		log.Debug("Skipping hook, event not in hook events list", "hook", name, "event", ctx.event, "hook_events", hook.Events)
		return nil
	}

	if ctx.filter.skipPredicate(name) {
		log.Info("Skipping hook (--skip-hooks)", "hook", name, "kind", hook.Kind)
		return nil
	}

	// Filter by the operation outcome. Default (when: success) runs only on
	// success, so existing hooks keep their behavior; when: failure / always
	// opt into running after a failed operation.
	runs, err := hook.RunsWhenE(ctx.filter.conditionContext(name))
	if err != nil {
		return err
	}
	if !runs {
		log.Debug("Skipping hook, status does not match `when`", "hook", name, "when", hook.When, logKeyStatus, ctx.outcome.Status)
		return nil
	}

	// CI commands are deprecated — use RunCIHooks instead, which automatically
	// triggers CI actions based on component provider bindings.
	if isDeprecatedCIKind(hook.Kind) {
		log.Debug("CI hook command deprecated, use RunCIHooks instead", "kind", hook.Kind)
		return nil
	}

	kind, ok := GetKind(hook.Kind)
	if !ok {
		return unknownHookKindError(name, hook.Kind)
	}

	// A dry run executes nothing with side effects. Step kinds run each step in its own dry-run
	// mode (see runHookStep); any other kind is only reported.
	if ctx.info != nil && ctx.info.DryRun && !isStepEngine(kind) {
		previewHook(name, hook.Kind, ctx.event)
		return nil
	}

	executionHook, err := h.resolveHookForExecution(name, hook, ctx.atmosConfig, ctx.info, ctx.outcome)
	if err != nil {
		return err
	}

	return h.runResolvedHook(name, kind, executionHook, ctx)
}

func (h *Hooks) runResolvedHook(name string, kind *Kind, executionHook *Hook, ctx *hookRunContext) error {
	depth, err := enterHook(name, ctx.event)
	if err != nil {
		return err
	}
	pin := editionPin(ctx.atmosConfig)
	if ctx.atmosConfig == nil {
		pin = editionPin(h.config)
	}
	resolved, err := kind.ResolveDefaultsFor(executionHook, ctx.event, pin)
	if err != nil {
		return err
	}
	execCtx := &ExecContext{
		DryRun:        ctx.info != nil && ctx.info.DryRun,
		HookDepth:     depth,
		Hook:          resolved,
		Kind:          kind,
		Event:         ctx.event,
		AtmosConfig:   ctx.atmosConfig,
		Info:          h.withRootModule(ctx.info),
		Cmd:           ctx.cmd,
		Args:          ctx.args,
		HookName:      name,
		Outcome:       ctx.outcome,
		OperationEnv:  ctx.operationEnv,
		ToolchainPATH: h.toolchainPATH,
		Stdout:        h.stdout,
		Stderr:        h.stderr,
	}
	return runHookLogGroup(ctx.atmosConfig, ci.DimensionPhase, hookLogGroupLabel(name, ctx.event), func() error {
		_, err := kind.Engine.Run(execCtx)
		return err
	})
}

func hookLogGroupLabel(name string, event HookEvent) string {
	return fmt.Sprintf("hook %s (%s)", name, event.Normalize())
}

// resolveHookForExecution renders a hook's fields at execution time. GetHooks
// deliberately skips template and YAML-function processing during discovery
// (it runs pre-auth in PreRunE), so the raw hook may still contain `{{ }}`
// templates and `!`-prefixed YAML functions. This re-fetches the raw hook
// section, processes its values, and unmarshals the result into a typed Hook.
// If the raw section is unavailable it returns the original hook unchanged.
func (h *Hooks) resolveHookForExecution(name string, hook *Hook, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, outcome Outcome) (*Hook, error) {
	rawHook, ok := h.rawHookSection(name)
	if !ok {
		return hook, nil
	}

	stackInfo := h.executionStackInfo(info)
	// Expose the operation outcome to the hook's templates (e.g. `{{ .status }}`
	// in a step's `with:` message). Component/stack are already in the section
	// (`{{ .atmos_component }}`, `{{ .stack }}`).
	stackInfo.ComponentSection = withOutcomeTemplateData(stackInfo.ComponentSection, outcome)
	// Step-backed hooks render their payload immediately before each step, not
	// when the hook starts. This allows an earlier type: env item to provide
	// values to {{ .env.* }} in a later item while leaving the envelope's
	// lifecycle fields eagerly resolved.
	rawForEnvelope := make(map[string]any, len(rawHook))
	for key, value := range rawHook {
		rawForEnvelope[key] = value
	}
	rawWith, hasWith := rawForEnvelope["with"]
	deferWith := hook.Kind == stepKindName || hook.Kind == stepsKindName
	if deferWith {
		delete(rawForEnvelope, "with")
	}

	processed, err := processHookExecutionValue(atmosConfig, rawForEnvelope, stackInfo)
	if err != nil {
		return nil, fmt.Errorf("failed to render hook %q: %w", name, err)
	}

	processedHook, ok := processed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: hook %q expected map, got %T", errRenderedHookNotMap, name, processed)
	}
	if deferWith && hasWith {
		processedHook["with"] = rawWith
	}

	yamlData, err := yaml.Marshal(processedHook)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal rendered hook %q: %w", name, err)
	}

	var rendered Hook
	if err := yaml.Unmarshal(yamlData, &rendered); err != nil {
		return nil, fmt.Errorf("failed to unmarshal rendered hook %q: %w", name, err)
	}
	rendered.stepTemplateInfo = stackInfo
	return &rendered, nil
}

// rawHookSection returns the untyped, unrendered hook map for the named hook
// from the component section captured during GetHooks. The second return value
// is false when no sections were captured or the named hook is absent.
func (h *Hooks) rawHookSection(name string) (map[string]any, bool) {
	if h == nil || h.sections == nil {
		return nil, false
	}
	hooksSection, ok := h.sections["hooks"].(map[string]any)
	if !ok {
		return nil, false
	}
	rawHook, ok := hooksSection[name].(map[string]any)
	return rawHook, ok
}

// withRootModule returns info with FinalComponent set to the component's root
// module (the `component` section, i.e. metadata.component) when the caller left
// it empty. Hook working directories derive from FinalComponent: without it they
// fall back to the component instance name, which names a directory only when the
// instance and its root module happen to share a name. The multi-component
// dispatcher passes only the instance name. The caller's struct is not mutated.
func (h *Hooks) withRootModule(info *schema.ConfigAndStacksInfo) *schema.ConfigAndStacksInfo {
	if info == nil || info.FinalComponent != "" {
		return info
	}
	rootModule, ok := h.sections["component"].(string)
	if !ok || rootModule == "" {
		return info
	}
	resolved := *info
	resolved.FinalComponent = rootModule
	return &resolved
}

// executionStackInfo returns a copy of info with the component, settings, vars,
// and hooks sections populated from the sections captured in GetHooks. These
// sections feed template evaluation (e.g. `.settings`, `.vars`) and may not be
// populated on the info passed by terraform/helmfile callers, so we backfill
// any that are missing without mutating the caller's struct.
func (h *Hooks) executionStackInfo(info *schema.ConfigAndStacksInfo) *schema.ConfigAndStacksInfo {
	if info == nil {
		info = h.info
	}
	if info == nil {
		info = &schema.ConfigAndStacksInfo{}
	}

	stackInfo := *info
	if stackInfo.ComponentSection == nil {
		stackInfo.ComponentSection = h.sections
	}
	if stackInfo.ComponentSettingsSection == nil {
		if settings, ok := h.sections["settings"].(map[string]any); ok {
			stackInfo.ComponentSettingsSection = settings
		}
	}
	if stackInfo.ComponentVarsSection == nil {
		if vars, ok := h.sections["vars"].(map[string]any); ok {
			stackInfo.ComponentVarsSection = vars
		}
	}
	if stackInfo.ComponentHooksSection == nil {
		if hooks, ok := h.sections["hooks"].(map[string]any); ok {
			stackInfo.ComponentHooksSection = hooks
		}
	}
	return &stackInfo
}

// withOutcomeTemplateData returns a shallow copy of the component section with
// the lifecycle outcome injected as top-level template keys (`status`,
// `exit_code`, `error`). The copy avoids mutating the captured sections shared
// across lifecycle events. A nil section yields a map with just the outcome keys.
func withOutcomeTemplateData(section map[string]any, outcome Outcome) map[string]any {
	// Size the map from a single len() — CodeQL's allocation-size-overflow rule
	// flags `len(section)+N`. The map grows as needed for the outcome keys.
	augmented := make(map[string]any, len(section))
	for k, v := range section {
		augmented[k] = v
	}
	augmented[logKeyStatus] = string(outcome.Status)
	augmented["exit_code"] = outcome.ExitCode
	if outcome.Err != nil {
		augmented["error"] = outcome.Err.Error()
	} else {
		augmented["error"] = ""
	}
	return augmented
}

// hookTemplateName labels hook templates in render errors.
const hookTemplateName = "hook"

// hookRenderer renders hook values with one resolved delimiter pair, so the envelope and every step
// payload of a hook invocation detect and parse templates the same way.
type hookRenderer struct {
	atmosConfig *schema.AtmosConfiguration
	delims      delimiters.Delimiters
}

// processHookExecutionValue renders a hook value with the step delimiters that atmosConfig selects
// (see delimiters.ForSteps). Invalid edition pins and delimiter lists are returned as errors.
func processHookExecutionValue(atmosConfig *schema.AtmosConfiguration, value any, info *schema.ConfigAndStacksInfo) (any, error) {
	delims, err := delimiters.ForSteps(atmosConfig)
	if err != nil {
		return nil, err
	}
	return hookRenderer{atmosConfig: atmosConfig, delims: delims}.value(value, info)
}

// value recursively renders a hook value, dispatching on its
// dynamic type. Strings are run through template/YAML-function processing; slices
// and maps are walked element by element; all other scalars are returned as-is.
func (r hookRenderer) value(value any, info *schema.ConfigAndStacksInfo) (any, error) {
	switch v := value.(type) {
	case string:
		return r.str(v, info)
	case []any:
		return r.slice(v, info)
	case map[string]any:
		return r.stringMap(v, info)
	case map[any]any:
		return r.anyMap(v, info)
	default:
		return value, nil
	}
}

// slice renders each element of a slice and returns a new
// slice of the processed values, preserving order.
func (r hookRenderer) slice(values []any, info *schema.ConfigAndStacksInfo) ([]any, error) {
	result := make([]any, 0, len(values))
	for _, item := range values {
		processed, err := r.value(item, info)
		if err != nil {
			return nil, err
		}
		result = append(result, processed)
	}
	return result, nil
}

// stringMap renders both the keys and values of a
// string-keyed map. Keys are rendered too because hook fields like `outputs`
// use templated keys (e.g. `"{{ .vars.stage }}_label"`). Values of the fields a
// step payload lists in `literal_fields` (written with !literal) are kept exactly
// as written.
func (r hookRenderer) stringMap(values map[string]any, info *schema.ConfigAndStacksInfo) (map[string]any, error) {
	literal := schema.LiteralFieldsFromValue(values[schema.LiteralFieldsKey])
	result := make(map[string]any, len(values))
	for key, item := range values {
		stringKey, err := r.mapKey(key, info)
		if err != nil {
			return nil, err
		}
		processedValue, err := r.mapItem(key, item, literal, info)
		if err != nil {
			return nil, err
		}
		result[stringKey] = processedValue
	}
	return result, nil
}

// anyMap renders an `any`-keyed map (as produced by YAML
// unmarshalling) and normalizes it to a string-keyed map, stringifying and
// rendering each key. It honors `literal_fields` like hookRenderer.stringMap.
func (r hookRenderer) anyMap(values map[any]any, info *schema.ConfigAndStacksInfo) (map[string]any, error) {
	literal := schema.LiteralFieldsFromValue(values[schema.LiteralFieldsKey])
	result := make(map[string]any, len(values))
	for key, item := range values {
		stringKey, err := r.mapKey(fmt.Sprint(key), info)
		if err != nil {
			return nil, err
		}
		processedValue, err := r.mapItem(fmt.Sprint(key), item, literal, info)
		if err != nil {
			return nil, err
		}
		result[stringKey] = processedValue
	}
	return result, nil
}

// mapItem renders one map value, except that a field listed in literal is
// returned as written, and in an `env` map each value listed as `env.NAME` is returned as written.
func (r hookRenderer) mapItem(key string, item any, literal []string, info *schema.ConfigAndStacksInfo) (any, error) {
	if len(literal) == 0 {
		return r.value(item, info)
	}
	if slices.Contains(literal, key) {
		return item, nil
	}
	if key == schema.StepKeyEnv {
		return r.env(item, literal, info)
	}
	return r.value(item, info)
}

// env renders the values of a step `env` map, keeping the values listed as
// `env.NAME` in literal as written. Any other shape of value is rendered normally.
func (r hookRenderer) env(item any, literal []string, info *schema.ConfigAndStacksInfo) (any, error) {
	entries := map[string]any{}
	switch env := item.(type) {
	case map[string]any:
		entries = env
	case map[any]any:
		for name, value := range env {
			entries[fmt.Sprint(name)] = value
		}
	default:
		return r.value(item, info)
	}
	result := make(map[string]any, len(entries))
	for name, value := range entries {
		if schema.IsLiteralEnvName(literal, name) {
			result[name] = value
			continue
		}
		processed, err := r.value(value, info)
		if err != nil {
			return nil, err
		}
		result[name] = processed
	}
	return result, nil
}

// mapKey renders a map key and coerces the result back to a
// string. A rendered key that is not a string is stringified with fmt.Sprint so
// it can still serve as a map key.
func (r hookRenderer) mapKey(key string, info *schema.ConfigAndStacksInfo) (string, error) {
	processedKey, err := r.str(key, info)
	if err != nil {
		return "", err
	}
	if stringKey, ok := processedKey.(string); ok {
		return stringKey, nil
	}
	return fmt.Sprint(processedKey), nil
}

// str renders a single string value. A `!`-prefixed value
// is evaluated as a YAML function; a value containing the template left delimiter (`{{` by default) is rendered as a Go
// template against the component section; anything else is returned unchanged.
func (r hookRenderer) str(value string, info *schema.ConfigAndStacksInfo) (any, error) {
	trimmed := strings.TrimSpace(value)
	strict, err := u.ExplicitYAMLTags(r.atmosConfig)
	if err != nil {
		return nil, err
	}
	_, tagged := yamlsource.Decode(value)
	if tagged || yamlsource.Embedded(value) || (!strict && strings.HasPrefix(trimmed, "!")) {
		return r.yamlFunction(value, info)
	}

	if r.delims.Contains(value) {
		var tmplData any = map[string]any{}
		if info != nil && info.ComponentSection != nil {
			tmplData = info.ComponentSection
		}
		rendered, err := e.ProcessStepTmpl(r.atmosConfig, hookTemplateName, value, tmplData, r.delims)
		if err != nil {
			return nil, err
		}
		// The section can hold a YAML function that hasn't run yet, so rendering can produce one.
		if _, renderedTagged := yamlsource.Decode(rendered); renderedTagged || yamlsource.Embedded(rendered) {
			return r.yamlFunction(rendered, info)
		}
		return rendered, nil
	}

	return value, nil
}

// yamlFunction evaluates a `!`-prefixed YAML function (e.g.
// `!template`, `!store`) via the component YAML processor. When the function
// yields a non-string (slice/map), the result is processed recursively; when it
// yields a changed string, that string is re-processed so a `!template` that
// expands to a template is also rendered. An unchanged string is
// returned as-is to avoid infinite recursion.
func (r hookRenderer) yamlFunction(value string, info *schema.ConfigAndStacksInfo) (any, error) {
	stack := ""
	if info != nil {
		stack = info.Stack
	}
	processor := e.NewComponentYAMLProcessor(r.atmosConfig, stack, nil, nil, info)
	processed, err := processor.ProcessYAMLFunctionString(value)
	if err != nil {
		return nil, err
	}
	processedString, ok := processed.(string)
	if !ok {
		return r.value(processed, info)
	}
	if processedString == value {
		return processedString, nil
	}
	return r.str(processedString, info)
}

// ResolveSkipHooks returns the effective --skip-hooks value. It prefers the
// Cobra flag when explicitly set, because before-* hooks run in PreRunE —
// before the flag is bound to Viper in RunE (see pkg/flags/standard.go
// BindFlagsToViper) — so viper.GetString would miss the CLI value there (it
// only sees ATMOS_SKIP_HOOKS / the default). Reading the parsed Cobra flag
// makes skipping symmetric across before-* and after-* events. Falling back to
// Viper preserves env-var support and the nil-cmd path used by tests.
func ResolveSkipHooks(cmd *cobra.Command) string {
	if cmd != nil {
		if f := cmd.Flags().Lookup("skip-hooks"); f != nil && f.Changed {
			return f.Value.String()
		}
	}
	return viper.GetString("skip-hooks")
}

// NewSkipPredicate builds the per-hook skip decision from the value of the
// --skip-hooks flag / ATMOS_SKIP_HOOKS env. Empty / "false" runs all hooks;
// "*" / "true" (set when --skip-hooks is passed without a value) skips
// everything; a comma-separated list skips only the named hooks.
func NewSkipPredicate(raw string) func(string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "false") {
		return func(string) bool { return false }
	}
	if raw == "*" || strings.EqualFold(raw, "true") {
		return func(string) bool { return true }
	}
	names := make(map[string]struct{})
	for _, n := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			names[trimmed] = struct{}{}
		}
	}
	return func(name string) bool {
		_, ok := names[name]
		return ok
	}
}

type hookFilter struct {
	event         HookEvent
	skipPredicate func(string) bool
	status        RunStatus
	isCI          bool
	stack         string
	component     string
}

type hookPreflightKey struct {
	event  HookEvent
	status RunStatus
	isCI   bool
}

func (f *hookFilter) conditionContext(hookName string) schema.ConditionContext {
	return schema.ConditionContext{
		CI:        f.isCI,
		Status:    string(f.status),
		Stack:     f.stack,
		Component: f.component,
		Hook:      hookName,
		Event:     string(f.event),
	}
}

func (f hookFilter) preflightKey() hookPreflightKey {
	return hookPreflightKey{
		event:  f.event,
		status: f.status,
		isCI:   f.isCI,
	}
}

// preflight installs the component's declared tool dependencies and
// verifies every hook's command resolves on the resulting PATH. Runs once
// per Hooks instance — subsequent lifecycle events reuse the cached PATH.
// Failures use the error builder so the user sees a friendly message and
// a hint pointing at dependencies.tools.
func (h *Hooks) preflight(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, filter hookFilter) error {
	defer perf.Track(atmosConfig, "hooks.Hooks.preflight")()

	if h.preflightAlreadyDone(filter) {
		return nil
	}
	h.markPreflightDone(filter)

	if len(h.items) == 0 || atmosConfig == nil || info == nil {
		return nil
	}
	hasHooks, err := h.hasUnskippedHooks(&filter)
	if err != nil {
		return err
	}
	if !hasHooks {
		return nil
	}

	deps, err := h.resolveDeps(atmosConfig, info)
	if err != nil {
		return err
	}
	if err := h.installDeps(atmosConfig, info, deps); err != nil {
		return err
	}
	return h.verifyAllBinaries(filter)
}

// preflightAlreadyDone reports whether preflight checks already ran for this
// runnable hook filter. The legacy preflightDone marker covers tests that set
// it directly; preflightedKeys scopes checks per event, status, and CI state.
func (h *Hooks) preflightAlreadyDone(filter hookFilter) bool {
	if h.preflightDone && len(h.preflightedKeys) == 0 {
		return true
	}
	return h.preflightedKeys != nil && h.preflightedKeys[filter.preflightKey()]
}

func (h *Hooks) markPreflightDone(filter hookFilter) {
	h.preflightDone = true
	if h.preflightedKeys == nil {
		h.preflightedKeys = make(map[hookPreflightKey]bool)
	}
	h.preflightedKeys[filter.preflightKey()] = true
}

func (h *Hooks) hasUnskippedHooks(filter *hookFilter) (bool, error) {
	for _, name := range h.sortedHookNames() {
		hook := h.items[name]
		if !hook.MatchesEvent(filter.event) {
			continue
		}
		runs, err := hook.RunsWhenE(filter.conditionContext(name))
		if err != nil {
			return false, err
		}
		if !runs {
			continue
		}
		if filter.skipPredicate == nil || !filter.skipPredicate(name) {
			return true, nil
		}
	}
	return false, nil
}

// resolveDeps walks the global → component-type → component-instance
// scopes (the same scopes ansible/custom-commands use) and returns the
// merged tool dependency map. We pass the section captured in GetHooks
// because info.ComponentSection isn't necessarily populated by the time
// RunAll fires for terraform callers.
func (h *Hooks) resolveDeps(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (map[string]string, error) {
	componentSection := h.sections
	if componentSection == nil {
		componentSection = info.ComponentSection
	}
	stackSection := info.StackSection
	if stackSection == nil {
		stackSection = componentSection
	}

	resolver := dependencies.NewResolver(atmosConfig)
	componentType := info.ComponentType
	if componentType == "" {
		componentType = cfg.TerraformComponentType
	}
	deps, err := resolver.ResolveComponentDependencies(
		componentType,
		stackSection,
		componentSection,
	)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrDependencyResolution).
			WithCause(err).
			WithExplanation("Failed to resolve component dependencies for hooks").
			WithHint("Check that dependencies.tools in your stack manifest names valid registry entries").
			Err()
	}
	return deps, nil
}

// installDeps installs the hooks' explicit tool dependencies and updates
// h.toolchainPATH to point at the pinned versions. Tools from the project's
// .tool-versions manifest join the PATH only if they are already installed;
// hooks never download manifest tools, and explicit dependencies win by identity.
func (h *Hooks) installDeps(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, deps map[string]string) error {
	if len(deps) > 0 {
		log.Debug(
			"Installing hook dependencies",
			"component", info.ComponentFromArg,
			"stack", info.Stack,
			"tools", deps,
		)
	}
	env, err := dependencies.ForDependencies(atmosConfig, deps)
	if err != nil {
		return errUtils.Build(errUtils.ErrToolInstall).
			WithCause(err).
			WithExplanationf("Failed to install dependencies for hooks on component %q", info.ComponentFromArg).
			WithHint("Run `atmos toolchain install <tool>@<version>` manually to diagnose").
			Err()
	}
	h.toolchainPATH = env.PATH()
	return nil
}

// verifyAllBinaries checks every hook's command resolves on the
// toolchain-augmented PATH so failures surface before the operation runs.
// Store-kind hooks have no Command and are skipped naturally. Hooks that
// won't run for the current outcome status (per their `when`) are skipped so
// an unrelated hook's misconfiguration cannot block the hooks that do run
// (e.g. a success-only hook with a missing binary must not fail the failure path).
func (h *Hooks) verifyAllBinaries(filter hookFilter) error {
	for _, name := range h.sortedHookNames() {
		if filter.skipPredicate != nil && filter.skipPredicate(name) {
			continue
		}
		hook := h.items[name]
		if !hook.MatchesEvent(filter.event) {
			continue
		}
		runs, err := hook.RunsWhenE(filter.conditionContext(name))
		if err != nil {
			return err
		}
		if !runs {
			continue
		}
		if err := h.verifyHookBinary(name, &hook); err != nil {
			return err
		}
	}
	return nil
}

// verifyHookBinary verifies a single hook's configuration and runtime
// requirement: the hook's own on_failure literal (if set) must be a valid
// value; step-kind hooks need a registered step type; command-backed kinds
// need their command on PATH. Returns nil for hooks with nothing further to
// verify (deprecated CI kinds, no command).
func (h *Hooks) verifyHookBinary(name string, hook *Hook) error {
	if err := verifyOnFailureValue(name, hook); err != nil {
		return err
	}
	if isDeprecatedCIKind(hook.Kind) {
		return nil
	}
	kind, ok := GetKind(hook.Kind)
	if !ok {
		return unknownHookKindError(name, hook.Kind)
	}
	// Step-kind hooks have no Command to resolve on PATH; instead verify the
	// named step type is registered so a typo fails before the operation runs
	// rather than mid-lifecycle.
	if hook.Kind == stepKindName {
		return verifyStepHookType(name, hook.Type)
	}
	if hook.Kind == stepsKindName {
		return verifyStepsHookTypes(name, hook)
	}
	resolved := kind.ResolveDefaults(hook)
	if resolved.Command == "" {
		return nil
	}
	if err := verifyCommandAvailable(resolved.Command, h.toolchainPATH); err != nil {
		// The cause already wraps ErrCommandNotFound with the command name, so
		// build on it directly instead of stacking a second sentinel prefix.
		builder := errUtils.Build(err).
			WithExplanationf("Hook %q (kind %s) requires %q, which is not installed and not on PATH", name, hook.Kind, resolved.Command)
		if !h.operation {
			// Component hooks can auto-install pinned tools from the component's dependencies.
			builder = builder.WithHintf("Declare `%s: \"<version>\"` in the component's dependencies.tools to auto-install it before the command runs", resolved.Command)
		}
		return builder.
			WithHintf("Install %s so it appears on PATH", resolved.Command).
			WithContext("hook", name).
			WithContext("kind", hook.Kind).
			WithContext("command", resolved.Command).
			Err()
	}
	return nil
}

// verifyCommandAvailable returns nil if `name` resolves to an executable
// on the supplied toolchain PATH or on the process PATH. The same logic
// runs at hook-exec time inside exec.LookPath, but doing it here at
// preflight surfaces the failure before terraform.
func verifyCommandAvailable(name, toolchainPATH string) error {
	if name == "" {
		return nil
	}
	_, err := resolveBinaryOnPath(name, toolchainPATH)
	return err
}

// unknownHookKindError builds the hard error for a hook whose kind is not
// registered. There is no reasonable "skip and continue" behavior for a kind
// Atmos has never heard of: the hook's author almost certainly made a typo,
// and silently no-op'ing it would let a state-affecting hook (e.g.
// kind: tfmigrate) simply never run with no signal to the user.
func unknownHookKindError(name, kind string) error {
	return errUtils.Build(errUtils.ErrUnknownHookKind).
		WithExplanationf("Hook %q uses kind %q, which is not registered", name, kind).
		WithHintf("Valid kinds: %s", strings.Join(ListKinds(), ", ")).
		WithContext("hook", name).
		WithContext("kind", kind).
		Err()
}

// verifyOnFailureValue checks a hook's own on_failure literal, if set, is one
// of the values the stack manifest schema allows. Empty is valid (falls back
// to the kind's default, then "warn"). Checked here at preflight - before any
// terraform operation runs - rather than only inside applyOnFailure's runtime
// switch, so a typo (e.g. "waarn") is caught immediately instead of silently
// behaving like "warn" only if and when the hook happens to fail.
func verifyOnFailureValue(name string, hook *Hook) error {
	switch hook.OnFailure {
	case "", OnFailureWarn, OnFailureFail, OnFailureIgnore:
		return nil
	default:
		return errUtils.Build(errUtils.ErrInvalidHookOnFailure).
			WithExplanationf("Hook %q has on_failure: %q, which is not a valid value", name, hook.OnFailure).
			WithHintf("Use one of: %s, %s, %s", OnFailureWarn, OnFailureFail, OnFailureIgnore).
			WithContext("hook", name).
			WithContext("on_failure", hook.OnFailure).
			Err()
	}
}

// isDeprecatedCIKind reports whether the given kind name was one of the
// pre-deprecation `ci.*` hook commands. These continue to parse but no-op;
// modern CI handling lives in RunCIHooks (driven by component provider bindings).
func isDeprecatedCIKind(kind string) bool {
	switch kind {
	case "ci.check", "ci.output", "ci.summary", "ci.upload", "ci.download":
		return true
	}
	return false
}

// RunCIHooksOptions configures a RunCIHooks invocation.
type RunCIHooksOptions struct {
	// Event is the hook event (e.g., "after.terraform.deploy").
	Event HookEvent

	// AtmosConfig is the Atmos configuration.
	AtmosConfig *schema.AtmosConfiguration

	// Info contains component and stack information.
	Info *schema.ConfigAndStacksInfo

	// Output is the captured command output to process.
	Output string

	// ForceCIMode forces CI mode even when environment detection fails (--ci flag).
	ForceCIMode bool

	// CommandError is the error from the command execution, if any (nil on success).
	CommandError error

	// ExitCode is the exit code from the command execution. This is the
	// authoritative signal plugins use to determine success/failure and (for
	// `terraform plan` with -detailed-exitcode) change detection. Pass 0 on success.
	ExitCode int

	// Aggregate carries command-specific aggregate result data for hook events
	// that summarize more than one component.
	Aggregate any
}

// RunCIHooks executes CI actions based on provider bindings.
// This is called automatically during command execution if CI is enabled.
func RunCIHooks(opts *RunCIHooksOptions) error {
	defer perf.Track(opts.AtmosConfig, "hooks.RunCIHooks")()

	log.Debug("Running CI hooks", "event", opts.Event, "force_ci", opts.ForceCIMode)

	// ci.enabled in atmos.yaml is the authority — if not set or false, CI is off.
	// The --ci flag / ATMOS_CI env var only controls provider fallback (generic vs auto-detect),
	// it cannot override a disabled config.
	if opts.AtmosConfig != nil && !opts.AtmosConfig.CI.Enabled {
		log.Debug("CI integration disabled in config (ci.enabled is not true)")
		return nil
	}

	// Skip CI hooks entirely on local runs unless the user explicitly forced CI mode.
	// This avoids performing CI-specific setup
	// when no CI provider is actually available.
	forceCIMode := opts.ForceCIMode || ci.ResolveMode(false)
	if !forceCIMode {
		log.Debug("Skipping CI hooks because no CI provider was detected and CI mode was not forced")
		return nil
	}

	// Execute CI actions based on provider bindings.
	return ci.Execute(ci.ExecuteOptions{
		Event:        string(opts.Event),
		AtmosConfig:  opts.AtmosConfig,
		Info:         opts.Info,
		Output:       opts.Output,
		ForceCIMode:  forceCIMode,
		CommandError: opts.CommandError,
		ExitCode:     opts.ExitCode,
		Aggregate:    opts.Aggregate,
		// Lets a planfile store's own identity authenticate when the component
		// run has no auth manager.
		PlanfileAuthManagerFactory: newPlanfileAuthManager,
	})
}

// newPlanfileAuthManager builds the auth manager for planfile store identities.
// It does not log in: an identity is authenticated when the store first uses it.
func newPlanfileAuthManager(atmosConfig *schema.AtmosConfiguration) (authtypes.AuthManager, error) {
	return auth.NewDefaultManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
}

// RunPerComponentHooksOptions configures a RunPerComponentHooks invocation for
// one resolved component/stack node in a multi-component (bulk) Terraform run,
// or for Helmfile's single-component execution.
type RunPerComponentHooksOptions struct {
	// Event is the hook event (e.g., "before.terraform.apply", "after.terraform.apply").
	Event HookEvent

	// AtmosConfig is the Atmos configuration, already initialized for this component.
	AtmosConfig *schema.AtmosConfiguration

	// Info is the fully resolved component/stack info for this node (Component,
	// ComponentFromArg, and Stack already set to this node's values).
	Info *schema.ConfigAndStacksInfo

	// Cmd is the cobra command in effect, used for --skip-hooks resolution
	// (ResolveSkipHooks) exactly as the single-component Terraform path does.
	Cmd *cobra.Command

	// Args is the CLI args threaded through to hook engines that read them.
	// Optional; nil is safe.
	Args []string

	// Outcome is the lifecycle outcome (success/failure) used to filter `when:`
	// and expose status to hook engines. Zero value defaults to success.
	Outcome Outcome

	// Stdout and Stderr receive hook subprocess output. Nil preserves the
	// process streams used by single-component execution.
	Stdout io.Writer
	Stderr io.Writer
}

// RunPerComponentHooks resolves and runs one component's user-defined hooks
// (the `hooks:` stack section) for a single lifecycle event. It is the exact
// GetHooks + SetOutcome + RunAll sequence used by the single-component
// Terraform CLI path (runUserHooks in cmd/terraform/utils.go), parameterized
// so it can be called once per graph node — both before and after that node's
// execution — from bulk Terraform/Helmfile dispatch. The returned error
// already reflects each hook's on_failure resolution (fail returns non-nil;
// warn/ignore already resolve to nil inside RunAll) — callers must not
// swallow it.
func RunPerComponentHooks(opts *RunPerComponentHooksOptions) error {
	if opts == nil || opts.Info == nil {
		return nil
	}
	defer perf.Track(opts.AtmosConfig, "hooks.RunPerComponentHooks")()

	hooksForComponent, err := GetHooks(opts.AtmosConfig, opts.Info)
	if err != nil {
		return err
	}
	if hooksForComponent == nil || !hooksForComponent.HasHooks() {
		return nil
	}

	hooksForComponent.SetOutcome(opts.Outcome)
	hooksForComponent.stdout = opts.Stdout
	hooksForComponent.stderr = opts.Stderr
	log.Debug("Running hooks", "event", opts.Event, logKeyStatus, opts.Outcome.Status,
		"component", opts.Info.ComponentFromArg, "stack", opts.Info.Stack)
	return hooksForComponent.RunAll(opts.Event, opts.AtmosConfig, opts.Info, opts.Cmd, opts.Args)
}
