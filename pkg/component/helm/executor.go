package helm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/cloud/kube"
	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/component/helm/operation"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/dependencies"
	"github.com/cloudposse/atmos/pkg/hooks"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/manifest"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/recovery"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
	"github.com/cloudposse/atmos/pkg/schema"
	tfgenerate "github.com/cloudposse/atmos/pkg/terraform/generate"
	"github.com/cloudposse/atmos/pkg/ui"
	u "github.com/cloudposse/atmos/pkg/utils"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Diff flag keys (as stored in ExecutionContext.Flags) and the special baseline
// selector value for the live deployed release.
const (
	flagAgainst      = "against"
	flagFromManifest = "from-manifest"
	flagContext      = "context"
	againstRelease   = "release"
)

// Single-component operation results used by the operator to distinguish a
// successful Helm action from a disabled component.
const (
	OperationResultFileFlag = operation.OperationResultFileFlag
	OperationCompleted      = operation.OperationCompleted
	OperationSkipped        = operation.OperationSkipped
	operationResultFileMode = 0o600
)

// Seams for testing.
var (
	initCliConfig                    = cfg.InitCliConfig
	setupComponentAuthForCLI         = e.SetupComponentAuthForCLI
	processStacks                    = e.ProcessStacks
	executeDescribeStacks            = e.ExecuteDescribeStacks
	executeAffectedWithRepoPath      = e.ExecuteDescribeAffectedWithTargetRepoPath
	executeAffectedWithRefClone      = e.ExecuteDescribeAffectedWithTargetRefClone
	executeAffectedWithRefCheckout   = e.ExecuteDescribeAffectedWithTargetRefCheckout
	executeGraph                     = component.ExecuteGraph
	affectedHelmComponentsFunc       = affectedHelmComponents
	provisionAndResolveComponentPath = func(ctx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentType, fallbackComponentPath string) (string, bool, error) {
		return component.ProvisionAndResolveComponentPath(ctx, provisioner.OutputWriters{}, atmosConfig, info, componentType, fallbackComponentPath)
	}
	dependenciesForComponent = dependencies.ForComponent
	getHooks                 = hooks.GetHooks
	runCIHooks               = hooks.RunCIHooks
	renderChartManifest      = renderManifest
	applyHelmRelease         = applyRelease
	deleteHelmRelease        = deleteRelease
	newHelmApplyProgress     = newHelmOperationProgress
	setupRepositories        = setupHelmRepositories
	// writeStatusLine emits human-readable apply/delete status on the UI channel (stderr) via the ui
	// layer - not data.Write (stdout), which is reserved for pipeable command data. See
	// docs/io-and-ui-output.md. ui.Success renders markdown inline (backticks, `((muted))`).
	writeStatusLine = ui.Success
)

// renderTimeout bounds a single chart render/locate (which may download remote charts).
const renderTimeout = 5 * time.Minute

// Execute runs a single Helm component operation.
func Execute(ctx *component.ExecutionContext, operation Operation) error {
	defer perf.Track(ctx.AtmosConfig, "helm.ExecuteOperation")()

	info := ctx.ConfigAndStacksInfo
	info.ComponentType = cfg.HelmComponentType
	if info.SubCommand == "" {
		info.SubCommand = ctx.SubCommand
	}
	if info.SubCommand == "" {
		info.SubCommand = string(operation)
	}
	info.CliArgs = []string{cfg.HelmComponentType, info.SubCommand}

	atmosConfig, err := initCliConfig(info, true)
	if err != nil {
		return err
	}
	normalizeGlobalConfig(&atmosConfig)

	if info.All || info.Affected || len(info.Tags) > 0 || len(info.Labels) > 0 {
		return executeBulk(ctx, &atmosConfig, &info, operation)
	}

	return executeSingle(ctx, &atmosConfig, &info, operation)
}

// executeSingle runs the operation for a single Helm component (the non-bulk path).
func executeSingle(
	ctx *component.ExecutionContext,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	operation Operation,
) error {
	if err := processStacksWithAuth(atmosConfig, info, operation, ctx.Flags); err != nil {
		return err
	}
	if !info.ComponentIsEnabled {
		log.Info("Component is not enabled and skipped", "component", info.ComponentFromArg)
		return writeOperationResult(ctx.Flags, OperationSkipped)
	}

	if err := (&ComponentProvider{}).ValidateComponent(info.ComponentSection); err != nil {
		return err
	}

	componentPath, err := resolveComponentPath(ctx.GoContext(), atmosConfig, info)
	if err != nil {
		return err
	}

	if err := renderInputTemplates(atmosConfig, info.ComponentSection); err != nil {
		return err
	}

	if operation != OperationValues {
		if err := maybeAutoGenerateFiles(atmosConfig, info, componentPath); err != nil {
			return err
		}
	}

	// Snapshot governing policies and Native CI before component environment overrides.
	hookSet, err := getHooks(atmosConfig, info)
	if err != nil {
		return err
	}
	tenv, err := dependenciesForComponent(atmosConfig, cfg.HelmComponentType, info.StackSection, info.ComponentSection)
	if err != nil {
		return err
	}
	restoreEnvironment, err := setupExecutionEnvironment(info, operation, ctx.Flags, tenv.EnvVars())
	if err != nil {
		return err
	}
	defer restoreEnvironment()

	if err := runWithPreparedHooks(ctx, atmosConfig, info, operation, componentPath, hookSet); err != nil {
		return err
	}
	return writeOperationResult(ctx.Flags, OperationCompleted)
}

func writeOperationResult(flags map[string]any, outcome string) error {
	path, ok := flags[OperationResultFileFlag].(string)
	if !ok {
		return nil
	}
	if err := os.WriteFile(path, []byte(outcome), operationResultFileMode); err != nil {
		return fmt.Errorf("%w: write operation result: %w", errUtils.ErrHelmReleaseOperation, err)
	}
	return nil
}

// setupExecutionEnvironment composes component, toolchain, auth, and endpoint-guard
// environment changes and returns one restore function in reverse application order.
func setupExecutionEnvironment(
	info *schema.ConfigAndStacksInfo,
	operation Operation,
	flags map[string]any,
	toolchainEnv []string,
) (func(), error) {
	envRestore := applyEnvironment(info.ComponentEnvSection, toolchainEnv)
	internalEnvRestore := func() {}
	authEnvRestore := func() {}
	guardEnvRestore := func() {}
	restore := func() {
		guardEnvRestore()
		authEnvRestore()
		internalEnvRestore()
		envRestore()
	}

	guarded, err := requireIdentityForOperation(info, operation, flags)
	if err != nil {
		restore()
		return nil, err
	}
	if guarded {
		internalEnvRestore = clearEnvironment(kube.ExpectedServerEnv, kube.EndpointGuardEnv)
	}
	resolvedAuthEnvRestore, err := applyAuthEnvironment(info)
	if err != nil {
		restore()
		return nil, err
	}
	authEnvRestore = resolvedAuthEnvRestore
	if guarded {
		if os.Getenv(kube.ExpectedServerEnv) == "" { //nolint:forbidigo // Integration environment was just applied to this process.
			restore()
			return nil, fmt.Errorf("%w: the selected identity did not provision a GKE endpoint", errUtils.ErrKubernetesIdentityRequired)
		}
		guardEnvRestore = applyEnvironment(map[string]any{kube.EndpointGuardEnv: "true"}, nil)
	}

	return restore, nil
}

// runWithHooks runs the before/after hooks around chart rendering and the operation.
func runWithHooks(
	ctx *component.ExecutionContext,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	operation Operation,
	componentPath string,
) error {
	return runWithPreparedHooks(ctx, atmosConfig, info, operation, componentPath, nil)
}

//nolint:revive // argument-limit: existing executor arguments plus a pre-environment hook snapshot.
func runWithPreparedHooks(ctx *component.ExecutionContext, atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo, operation Operation, componentPath string, hookSet *hooks.Hooks,
) error {
	if err := ctx.GoContext().Err(); err != nil {
		return err
	}

	// Build and validate the chart spec -- including CLI value overrides --
	// before running any before-hooks. Hooks can have side effects (git
	// operations, external commands), so a malformed --set/--values must abort
	// the operation before those side effects run, not after.
	spec, err := prepareChartSpec(ctx, atmosConfig, info, operation, componentPath)
	if err != nil {
		return err
	}
	// Callers without a pre-environment snapshot resolve hooks only after validation.
	if hookSet == nil {
		hookSet, err = getHooks(atmosConfig, info)
		if err != nil {
			return err
		}
	}

	before, after := eventsFor(info.SubCommand, operation)
	if err := hookSet.RunAll(before, atmosConfig, info, nil, nil); err != nil {
		return err
	}

	if err := ctx.GoContext().Err(); err != nil {
		return err
	}
	if operationUsesRenderedChart(operation) && (spec.RepoURL == "" || spec.DependencyUpdate) {
		spec.recovery, err = recovery.New(info, "helm", string(operation))
		if err != nil {
			return err
		}
		if err := setupRepositoriesWithRecovery(ctx.GoContext(), spec.Repositories, spec.recovery); err != nil {
			return err
		}
	}

	summary, opErr := runOperation(ctx, atmosConfig, info, operation, spec)
	if opErr != nil {
		hookSet.SetOutcome(hooks.Outcome{Status: hooks.RunFailure, Err: opErr, ExitCode: errUtils.GetExitCode(opErr)})
	}
	// Report the overall gate only after mandatory hooks finish. The operation's
	// summary remains intact: a post-apply failure does not undo the completed apply.
	gateErr := errors.Join(opErr, hookSet.RunAll(after, atmosConfig, info, nil, nil))
	if collector := helmBulkCollector(ctx); collector != nil {
		collector.setSummary(info, summary, gateErr)
	} else {
		runHelmCIHook(helmCIHookParams{
			ctx:         ctx,
			atmosConfig: atmosConfig,
			info:        info,
			event:       after,
			summary:     summary,
			commandErr:  gateErr,
		})
	}
	return gateErr
}

// prepareChartSpec applies and validates operation-specific flags before hooks run.
func prepareChartSpec(
	ctx *component.ExecutionContext, atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo, operation Operation, componentPath string,
) (*chartSpec, error) {
	spec, err := buildChartSpec(atmosConfig, info, componentPath, ctx.Flags)
	if err != nil {
		return nil, err
	}
	if spec.Values, err = applyValueOverrides(spec.Values, ctx.Flags); err != nil {
		return nil, err
	}
	if spec.ReleaseName == "" {
		return nil, errUtils.ErrHelmReleaseNameRequired
	}
	if namespace, ok := ctx.Flags["namespace"].(string); ok && namespace != "" {
		spec.Namespace = namespace
	}
	if dependencyUpdate, ok := ctx.Flags[cfg.HelmDependencyUpdateSectionName].(bool); ok {
		spec.DependencyUpdate = dependencyUpdate
	}
	if operation == OperationApply {
		spec.LifecycleFlags = ctx.Flags
		if digest, ok := ctx.Flags[RequireReviewDigestFlag].(string); ok {
			if !validReviewDigest(digest) {
				return nil, fmt.Errorf("%w: --%s requires a SHA-256 digest", errUtils.ErrInvalidConfig, RequireReviewDigestFlag)
			}
			spec.review = newReleaseReview(spec, digest)
		}
	}
	if operation == OperationDelete {
		spec.Lifecycle, err = resolveReleaseLifecycleWithFlags(spec.Release, releaseOperationDelete, ctx.Flags)
		if err != nil {
			return nil, err
		}
		reportResolvedLifecycle(spec.Lifecycle)
	}
	return spec, nil
}

// runOperation dispatches to the requested Helm operation.
func runOperation(
	ctx *component.ExecutionContext,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	operation Operation,
	spec *chartSpec,
) (map[string]any, error) {
	runner, err := recovery.New(info, "helm", string(operation))
	if err != nil {
		return nil, err
	}
	spec.recovery = runner
	summary := helmSummary(info, spec, ctx.Flags)
	switch operation {
	case OperationTemplate:
		objects, err := runTemplate(ctx, atmosConfig, info, spec)
		addObjectsToSummary(summary, objects)
		return summary, err
	case OperationDiff:
		diffText, err := runDiff(ctx.GoContext(), atmosConfig, info, ctx.Flags, spec)
		summary["diff"] = diffText
		return summary, err
	case OperationValues:
		return summary, u.PrintAsYAML(atmosConfig, spec.Values)
	case OperationApply:
		applySummary, err := deliverApply(ctx.GoContext(), atmosConfig, info, ctx.Flags, spec)
		mergeSummary(summary, applySummary)
		emitOperationStatus(OperationApply, summary, err)
		return summary, err
	case OperationDelete:
		progress := newHelmOperationProgress(info, spec, string(OperationDelete), info.DryRun)
		progress.start()
		progress.resolved(releaseOperationDelete, spec.Lifecycle)
		err := deleteHelmRelease(ctx.GoContext(), spec, info.DryRun)
		progress.finish(err)
		summary["release"] = lifecycleSummary(releaseOperationDelete, spec.Lifecycle.Policy)
		emitOperationStatus(OperationDelete, summary, err)
		return summary, err
	default:
		return summary, fmt.Errorf("%w: %q", errUtils.ErrHelmUnsupportedOperation, operation)
	}
}

func operationUsesRenderedChart(operation Operation) bool {
	switch operation {
	case OperationTemplate, OperationDiff, OperationApply:
		return true
	default:
		return false
	}
}

func emitLifecycleWarnings(warnings []lifecycleWarning) {
	for _, warning := range warnings {
		ui.Warningf("%s (field: %s, code: %s)", warning.Message, warning.Field, warning.Code)
	}
}

func reportResolvedLifecycle(resolution releaseLifecycleResolution) {
	emitLifecycleWarnings(resolution.Warnings)
	reason := "configured"
	for _, warning := range resolution.Warnings {
		if warning.Code == warningWaitDerived {
			reason = warning.Message
			break
		}
	}
	policy := resolution.Policy
	log.Debug(
		"Resolved Helm release lifecycle",
		"operation", policy.Operation,
		"wait_strategy", policy.WaitStrategy,
		"wait_strategy_reason", reason,
		"wait_jobs", policy.WaitForJobs,
		"on_failure", policy.OnFailure,
		"timeout", policy.Timeout,
		"timeout_field", resolution.TimeoutField,
	)
}

// runTemplate renders the chart and writes the manifests per the render options.
func runTemplate(ctx *component.ExecutionContext, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, spec *chartSpec) ([]*unstructured.Unstructured, error) {
	objects, err := renderObjects(ctx.GoContext(), spec)
	if err != nil {
		return nil, err
	}
	options := resolveRenderOptions(ctx.Flags, info.ComponentSection)
	options.AtmosConfig = atmosConfig
	if err := manifest.WriteObjects(objects, options); err != nil {
		return objects, err
	}
	return objects, nil
}

// runDiff renders the chart client-side (no cluster) and computes a unified diff
// against a baseline. The baseline source is selected by flags: a local file
// (--from-manifest), the git deployment-repo provision target (--against=target),
// or the currently deployed release (default; the only path that needs a cluster).
// The diff is written to the data channel (secrets are redacted) and returned for
// the CI job summary.
func runDiff(
	callerCtx context.Context,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	flags map[string]any,
	spec *chartSpec,
) (string, error) {
	ctx, cancel := context.WithTimeout(callerCtx, renderTimeout)
	defer cancel()

	baseline, desired, err := diffManifests(ctx, atmosConfig, info, flags, spec)
	if err != nil {
		return "", err
	}

	diffText, _, err := unifiedDiff(baseline, desired, spec.Namespace, diffContextFromFlags(flags))
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(diffText) == "" {
		_ = data.Writeln("No changes. The rendered chart matches the baseline.")
	} else {
		_ = data.Write(colorizeUnifiedDiff(diffText))
	}
	return diffText, nil
}

// resolveDiffBaseline resolves the "current" manifest to diff against based on the
// flags, in precedence order: --from-manifest (file), --against=target (GitOps),
// otherwise the deployed release.
func resolveDiffBaseline(
	ctx context.Context,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	flags map[string]any,
	spec *chartSpec,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if path := flagString(flags, flagFromManifest); path != "" {
		content, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("%w: %w", errUtils.ErrHelmBaselineRead, err)
		}
		return string(content), nil
	}

	against := flagString(flags, flagAgainst)
	if against != "" && against != againstRelease {
		return fetchTargetBaseline(ctx, atmosConfig, info, against)
	}

	return getDeployedManifest(spec.ReleaseName, spec.Namespace, spec.recovery)
}

// fetchTargetBaseline reads the current manifests from a non-cluster provision
// target (e.g. the git deployment repository) so a render can be diffed against
// the live GitOps state offline. The value is "target" (the default/selected
// target) or "target:<name>".
func fetchTargetBaseline(callerCtx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, against string) (string, error) {
	targetName := ""
	if _, name, ok := strings.Cut(against, ":"); ok {
		targetName = name
	}

	provisionSection, _ := info.ComponentSection["provision"].(map[string]any)
	selected, err := target.SelectTarget(provisionSection, targetName)
	if err != nil {
		return "", err
	}
	if selected.Kind == target.KindKubernetes {
		return "", fmt.Errorf("%w: --against=target requires a non-cluster provision target such as a git deployment repository", errUtils.ErrHelmDiffFailed)
	}

	ctx, cancel := context.WithTimeout(callerCtx, deliveryTimeout)
	defer cancel()

	artifact, err := target.Fetch(ctx, selected.Kind, &target.FetchInput{
		AtmosConfig:  atmosConfig,
		TargetName:   selected.Name,
		TargetConfig: selected.Config,
		EnvProvider:  authManagerFor(info),
	})
	if err != nil {
		return "", err
	}
	return joinManifests(artifact.Files), nil
}

// joinManifests concatenates artifact file contents (sorted by path) into a single
// multi-document manifest string suitable for diffing.
func joinManifests(files map[string][]byte) string {
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, key := range keys {
		content := strings.TrimSpace(string(files[key]))
		if content == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n---\n")
		}
		b.WriteString(content)
	}
	return b.String()
}

func flagString(flags map[string]any, key string) string {
	value, _ := flags[key].(string)
	return value
}

func diffContextFromFlags(flags map[string]any) int {
	if n, ok := flags[flagContext].(int); ok {
		return n
	}
	return 0
}

// renderObjects renders the chart to manifest objects (client-side, no cluster).
func renderObjects(callerCtx context.Context, spec *chartSpec) ([]*unstructured.Unstructured, error) {
	ctx, cancel := context.WithTimeout(callerCtx, renderTimeout)
	defer cancel()

	rendered, err := renderChartManifest(ctx, spec)
	if err != nil {
		return nil, err
	}
	objects, err := manifest.DecodeObjects([]byte(rendered))
	if err != nil {
		return nil, err
	}
	if len(objects) == 0 {
		return nil, fmt.Errorf("%w: chart %q rendered no objects", errUtils.ErrHelmRenderFailed, spec.Chart)
	}
	return objects, nil
}

func normalizeGlobalConfig(atmosConfig *schema.AtmosConfiguration) {
	if atmosConfig.Components.Helm.BasePath == "" {
		atmosConfig.Components.Helm.BasePath = DefaultConfig().BasePath
	}
}

// processStacksWithAuth resolves component auth settings before full stack processing.
func processStacksWithAuth(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	operation Operation,
	flags map[string]any,
) error {
	var authManager auth.AuthManager
	if hasExplicitIdentity(info) {
		var err error
		authManager, err = setupComponentAuthForCLI(atmosConfig, info)
		if err != nil {
			return err
		}
	} else if operationContactsCluster(operation, flags) {
		// Discover the effective component auth block without evaluating templates or
		// YAML functions. This lets disabled components short-circuit before auth and lets
		// the opt-in guard fail closed before the full processing pass.
		discovered, err := processStacks(atmosConfig, *info, true, false, false, nil, nil)
		if err != nil {
			return err
		}
		*info = discovered
		required, err := requireIdentityForOperation(info, operation, flags)
		if err != nil {
			return err
		}
		if required {
			if info.AuthDisabled || info.Identity == cfg.IdentityFlagDisabledValue {
				return errUtils.ErrKubernetesIdentityRequired
			}
		}
		if info.ComponentIsEnabled {
			// Resolve a stack default identity for every live cluster operation, even when
			// the component does not opt into require_identity. With no configured auth,
			// this returns a nil manager and preserves ambient KUBECONFIG behavior.
			authManager, err = setupComponentAuthForCLI(atmosConfig, info)
			if err != nil {
				return err
			}
		}
	}

	processedInfo, err := processStacks(atmosConfig, *info, true, true, true, nil, authManager)
	if err != nil {
		return err
	}

	*info = processedInfo
	required, err := requireIdentityForOperation(info, operation, flags)
	if err != nil {
		return err
	}
	if !required {
		return nil
	}
	if authManager == nil || info.Identity == "" {
		return errUtils.ErrKubernetesIdentityRequired
	}
	return nil
}

// hasExplicitIdentity reports whether the invocation selected an identity directly.
func hasExplicitIdentity(info *schema.ConfigAndStacksInfo) bool {
	return info != nil && !info.AuthDisabled && info.Identity != "" && info.Identity != cfg.IdentityFlagDisabledValue
}

// shouldSetupComponentAuth reports whether a command may need component auth before
// full stack processing. Live diff/apply/delete operations resolve a stack default;
// an explicit identity also applies to offline operations such as template.
func shouldSetupComponentAuth(info *schema.ConfigAndStacksInfo, operation Operation) bool {
	return hasExplicitIdentity(info) || operationRequiresCluster(operation)
}

// operationRequiresCluster reports whether an operation can contact Kubernetes.
// Diff baselines are refined by operationContactsCluster once flags are available.
func operationRequiresCluster(operation Operation) bool {
	switch operation {
	case OperationApply, OperationDiff, OperationDelete:
		return true
	default:
		return false
	}
}

// requireIdentityForOperation reports whether this Helm path must fail closed.
func requireIdentityForOperation(info *schema.ConfigAndStacksInfo, operation Operation, flags map[string]any) (bool, error) {
	if !operationContactsCluster(operation, flags) || info == nil || !info.ComponentIsEnabled {
		return false, nil
	}
	if info.ComponentAuthSection == nil {
		return false, nil
	}
	value, exists := info.ComponentAuthSection["require_identity"]
	if !exists {
		return false, nil
	}
	required, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("%w: auth.require_identity must be a boolean, got %T", errUtils.ErrInvalidComponentAuth, value)
	}
	return required, nil
}

// operationContactsCluster reports whether the selected operation and baseline
// need Kubernetes API access. Template and explicitly offline diff baselines do not.
func operationContactsCluster(operation Operation, flags map[string]any) bool {
	if !operationRequiresCluster(operation) {
		return false
	}
	switch operation {
	case OperationApply, OperationDelete:
		return true
	case OperationDiff:
		if flagString(flags, flagFromManifest) != "" {
			return false
		}
		against := flagString(flags, flagAgainst)
		return against == "" || against == againstRelease
	default:
		return false
	}
}

func resolveComponentPath(ctx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (string, error) {
	initialPath, err := u.GetComponentPath(atmosConfig, cfg.HelmComponentType, info.ComponentFolderPrefix, info.FinalComponent)
	if err != nil {
		return "", errors.Join(errUtils.ErrPathResolution, fmt.Errorf("component path: %w", err))
	}

	provisionCtx, cancel := context.WithTimeout(ctx, renderTimeout)
	defer cancel()
	path, _, err := provisionAndResolveComponentPath(provisionCtx, atmosConfig, info, cfg.HelmComponentType, initialPath)
	return path, err
}

func maybeAutoGenerateFiles(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentPath string) error {
	if !atmosConfig.Components.Helm.AutoGenerateFiles {
		return nil
	}

	generateSection := tfgenerate.GetGenerateSectionFromComponent(info.ComponentSection)
	if generateSection == nil {
		return nil
	}

	if err := os.MkdirAll(componentPath, dirPerm); err != nil {
		return fmt.Errorf("failed to create Helm component directory: %w", err)
	}

	templateContext := tfgenerate.BuildTemplateContext(info)
	_, err := tfgenerate.GenerateFiles(generateSection, componentPath, templateContext, tfgenerate.GenerateConfig{})
	return err
}

func eventsFor(command string, operation Operation) (hooks.HookEvent, hooks.HookEvent) {
	if command == "deploy" {
		return hooks.BeforeHelmDeploy, hooks.AfterHelmDeploy
	}
	switch operation {
	case OperationTemplate:
		return hooks.BeforeHelmTemplate, hooks.AfterHelmTemplate
	case OperationDiff:
		return hooks.BeforeHelmDiff, hooks.AfterHelmDiff
	case OperationApply:
		return hooks.BeforeHelmApply, hooks.AfterHelmApply
	case OperationDelete:
		return hooks.BeforeHelmDelete, hooks.AfterHelmDelete
	default:
		return hooks.HookEvent(""), hooks.HookEvent("")
	}
}

// helmCIHookParams bundles the inputs for running a CI hook around a Helm operation.
type helmCIHookParams struct {
	ctx         *component.ExecutionContext
	atmosConfig *schema.AtmosConfiguration
	info        *schema.ConfigAndStacksInfo
	event       hooks.HookEvent
	summary     map[string]any
	commandErr  error
}

func runHelmCIHook(p helmCIHookParams) {
	if p.event == "" {
		return
	}
	summary := p.summary
	if summary == nil {
		summary = map[string]any{}
	}
	if err := runCIHooks(&hooks.RunCIHooksOptions{
		Event:        p.event,
		AtmosConfig:  p.atmosConfig,
		Info:         p.info,
		ForceCIMode:  helmCIModeEnabled(p.ctx.Flags),
		CommandError: p.commandErr,
		ExitCode:     errUtils.GetExitCode(p.commandErr),
		Aggregate:    summary,
	}); err != nil {
		log.Warn("CI hook execution failed", "component", p.info.ComponentFromArg, "error", err)
	}
}

// emitOperationStatus prints a human-readable status line for a completed cluster operation so
// apply/delete do not succeed silently. It writes only for apply/delete and only on success; the
// template/diff operations already produce their own output. See docs/fixes/2026-08-14-native-helm-ux-fixes.md.
func emitOperationStatus(operation Operation, summary map[string]any, opErr error) {
	if opErr != nil {
		return
	}
	msg := formatOperationStatus(operation, summary)
	if msg == "" {
		return
	}
	writeStatusLine(msg)
}

// displayPath renders an absolute path relative to the current working directory for
// display in status messages. Local chart paths are always resolved to absolute
// internally (see resolveLocalChart) so Helm's loader works regardless of invoking
// directory, but an absolute path is noisy in a terminal message -- fall back to the
// original path whenever the working directory or relative path can't be determined.
func displayPath(path string) string {
	if path == "" || !filepath.IsAbs(path) {
		return path
	}
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(wd, path)
	if err != nil {
		return path
	}
	return rel
}

// formatOperationStatus builds the one-line status message for apply/delete from the operation
// summary. It returns an empty string for operations that need no status line (template, diff).
func formatOperationStatus(operation Operation, summary map[string]any) string {
	release, _ := summary["release_name"].(string)
	namespace, _ := summary["namespace"].(string)
	switch operation {
	case OperationApply:
		msg := fmt.Sprintf("Applied Helm release `%s` to namespace `%s`", release, namespace)
		if chart, ok := summary["chart"].(string); ok && chart != "" {
			msg += fmt.Sprintf(" (chart `%s`)", displayPath(chart))
		}
		return msg
	case OperationDelete:
		return fmt.Sprintf("Deleted Helm release `%s` from namespace `%s`", release, namespace)
	default:
		return ""
	}
}

func helmSummary(info *schema.ConfigAndStacksInfo, spec *chartSpec, flags map[string]any) map[string]any {
	target := "kubernetes"
	if value, ok := flags["target"].(string); ok && value != "" {
		target = value
	}
	return map[string]any{
		"component":         info.ComponentFromArg,
		"stack":             info.Stack,
		"command":           info.SubCommand,
		"chart":             spec.Chart,
		"release_name":      spec.ReleaseName,
		"namespace":         spec.Namespace,
		"target":            target,
		"dependency_update": spec.DependencyUpdate,
	}
}

func mergeSummary(dst, src map[string]any) {
	for key, value := range src {
		dst[key] = value
	}
}

func addObjectsToSummary(summary map[string]any, objects []*unstructured.Unstructured) {
	if len(objects) == 0 {
		return
	}
	kinds := make(map[string]struct{})
	for _, obj := range objects {
		if obj == nil {
			continue
		}
		if kind := obj.GetKind(); kind != "" {
			kinds[kind] = struct{}{}
		}
	}
	list := make([]string, 0, len(kinds))
	for kind := range kinds {
		list = append(list, kind)
	}
	sort.Strings(list)
	summary["object_count"] = len(objects)
	summary["object_kinds"] = list
}

func helmCIModeEnabled(flags map[string]any) bool {
	if value, ok := flags["ci"].(bool); ok && value {
		return true
	}
	return ciEnvEnabled("ATMOS_CI") || ciEnvEnabled("CI")
}

func ciEnvEnabled(key string) bool {
	//nolint:forbidigo // Standard CI env vars (ATMOS_CI/CI), read directly for CI auto-detection.
	value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return value != "" && value != "false" && value != "0" && value != "no"
}

func applyEnvironment(componentEnv map[string]any, toolchainEnv []string) func() {
	original := make(map[string]*string)
	setEnv := func(key, value string) {
		if _, ok := original[key]; !ok {
			if existing, exists := os.LookupEnv(key); exists {
				existingCopy := existing
				original[key] = &existingCopy
			} else {
				original[key] = nil
			}
		}
		_ = os.Setenv(key, value)
	}

	for key, value := range componentEnv {
		setEnv(key, fmt.Sprintf("%v", value))
	}
	for _, item := range toolchainEnv {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			setEnv(key, value)
		}
	}

	return func() {
		for key, value := range original {
			if value == nil {
				_ = os.Unsetenv(key)
			} else {
				_ = os.Setenv(key, *value)
			}
		}
	}
}

// clearEnvironment removes keys and returns a function that restores their prior values.
func clearEnvironment(keys ...string) func() {
	original := make(map[string]*string, len(keys))
	for _, key := range keys {
		if value, exists := os.LookupEnv(key); exists {
			valueCopy := value
			original[key] = &valueCopy
		} else {
			original[key] = nil
		}
		_ = os.Unsetenv(key)
	}
	return func() {
		for key, value := range original {
			if value == nil {
				_ = os.Unsetenv(key)
			} else {
				_ = os.Setenv(key, *value)
			}
		}
	}
}
