package cloudformation

import (
	"context"
	"errors"
	"fmt"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/hooks"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/recovery"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Seams for testing.
var (
	initCliConfig                    = cfg.InitCliConfig
	processStacks                    = e.ProcessStacks
	setupComponentAuthForCLI         = e.SetupComponentAuthForCLI
	propagateAuth                    = e.PropagateAuth
	provisionAndResolveComponentPath = component.ProvisionAndResolveComponentPath
	getHooks                         = hooks.GetHooks
)

// opContext bundles the request-scoped values threaded through the operation
// dispatch, keeping each function's own argument list short.
type opContext struct {
	// RequestedIdentity preserves CLI/env precedence before component default selection.
	RequestedIdentity string
	Ctx               context.Context
	AtmosConfig       *schema.AtmosConfiguration
	Info              *schema.ConfigAndStacksInfo
	Flags             map[string]any
}

// Execute runs a single aws/cloudformation component operation.
func Execute(ctx *component.ExecutionContext, operation Operation) error {
	defer perf.Track(ctx.AtmosConfig, "cloudformation.ExecuteOperation")()

	info := ctx.ConfigAndStacksInfo
	info.ComponentType = cfg.CloudFormationComponentType
	if info.SubCommand == "" {
		info.SubCommand = ctx.SubCommand
	}
	if info.SubCommand == "" {
		info.SubCommand = string(operation)
	}
	info.CliArgs = []string{cfg.CloudFormationComponentType, info.SubCommand}

	atmosConfig, err := initCliConfig(info, true)
	if err != nil {
		return err
	}

	if info.All || info.Affected || len(info.Tags) > 0 || len(info.Labels) > 0 {
		return executeBulk(ctx, &atmosConfig, &info, operation)
	}
	return executeSingle(ctx, &atmosConfig, &info, operation)
}

// executeSingle runs the operation for a single component (the non-bulk path).
func executeSingle(ctx *component.ExecutionContext, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, operation Operation) error {
	atmosConfig = configForComponentExecution(atmosConfig, info)
	discovered, err := processStacks(atmosConfig, *info, true, !info.DryRun, !info.DryRun, nil, nil)
	if err != nil {
		return err
	}
	*info = discovered
	if !info.ComponentIsEnabled {
		log.Info("Component is not enabled and skipped", "component", info.ComponentFromArg)
		return nil
	}

	if err := validateComponentOperation(info, operation); err != nil {
		return err
	}

	// Resolve static config before any authentication, provisioning or hooks.
	if info.DryRun {
		return validateDryRun(atmosConfig, info, ctx.Flags, operation)
	}
	if err := (&ComponentProvider{}).ValidateComponent(info.ComponentSection); err != nil {
		return err
	}

	if !operationsSkippingAuth[operation] {
		authManager, err := setupComponentAuthForCLI(atmosConfig, info)
		if err != nil {
			return err
		}
		propagateAuth(info, authManager)
	}

	spec, componentPath, err := prepareStackSpec(ctx.GoContext(), atmosConfig, info, operation)
	if err != nil {
		return err
	}

	return runWithHooks(ctx, atmosConfig, info, operation, preparedStack{spec: spec, componentPath: componentPath})
}

// configForComponentExecution isolates lazy authentication from the shared configuration.
func configForComponentExecution(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) *schema.AtmosConfiguration {
	// Stack evaluation can read secrets before the CloudFormation client is
	// authenticated. Bind each lookup lazily to its component/store identity;
	// never install credentials on a shared configuration or unused backend.
	localConfig := *atmosConfig
	if !info.DryRun && !authdeferred.IsDeferred(localConfig.AuthManager) {
		localConfig.AuthManager = authdeferred.NewManager(authdeferred.AuthOptions{
			Config: &localConfig, Disabled: cfg.NormalizeIdentityValue(info.Identity) == cfg.IdentityFlagDisabledValue,
		})
	}
	return &localConfig
}

// operationsMutatingStack identifies operations that cannot run on locked components.
// Diff remains available because previewing a change does not deploy it.
var operationsMutatingStack = map[Operation]bool{
	OperationApply:            true,
	OperationDelete:           true,
	OperationChangesetExecute: true,
	OperationStackSetCreate:   true,
	OperationStackSetUpdate:   true,
	OperationStackSetDelete:   true,
}

// validateComponentOperation enforces metadata restrictions before execution side effects.
func validateComponentOperation(info *schema.ConfigAndStacksInfo, operation Operation) error {
	if info.ComponentIsAbstract && operation != OperationRender {
		return fmt.Errorf("%w: abstract component %q cannot be provisioned", errUtils.ErrInvalidSpecificAwsCloudFormationComponent, info.ComponentFromArg)
	}
	if info.ComponentIsLocked && operationsMutatingStack[operation] {
		return fmt.Errorf("%w: component %q is locked", errUtils.ErrInvalidSpecificAwsCloudFormationComponent, info.ComponentFromArg)
	}
	return nil
}

// operationsSkippingAuth are operations that never call the CloudFormation API
// and so need no active identity: render (client-side template rendering) and
// fmt (a local YAML round-trip, no different from running it against a file
// with a text editor).
var operationsSkippingAuth = map[Operation]bool{
	OperationRender: true,
	OperationFmt:    true,
}

// operationsSkippingTemplateLoad are operations that act on a deployed stack by
// name/ID (delete, output, explicit changeset execute/list/delete, drift, get)
// and never send a local template to CloudFormation, so resolving the
// component's on-disk path (including JIT source provisioning) and loading the
// template file from disk would be pure overhead. Named execution still loads
// a configured stack policy to protect the current update.
var operationsSkippingTemplateLoad = map[Operation]bool{
	OperationDelete:            true,
	OperationOutput:            true,
	OperationChangesetExecute:  true,
	OperationChangesetList:     true,
	OperationChangesetDelete:   true,
	OperationDriftDetect:       true,
	OperationDriftDescribe:     true,
	OperationGetTemplate:       true,
	OperationGetPolicy:         true,
	OperationStackSetDelete:    true,
	OperationStackSetInstances: true,
	OperationTree:              true,
	OperationLogs:              true,
	OperationWatch:             true,
}

// operationsSkippingStackPolicyLoad are operations that load a template (so
// they're not in operationsSkippingTemplateLoad) but never consume
// spec.StackPolicyBody: fmt only round-trips the template file, and
// changeset-create's createChangeSet call has no stack-policy parameter
// (CreateChangeSet/ExecuteChangeSet don't support one — see setStackPolicy's
// doc comment). Apply and explicit changeset execution read
// StackPolicyBody, so a missing or unreadable stack_policy file must not
// block either of these.
var operationsSkippingStackPolicyLoad = map[Operation]bool{
	OperationFmt:             true,
	OperationChangesetCreate: true,
}

// prepareStackSpec validates the spec and provisions its source before hooks run.
// Template and policy files are read later so before hooks can generate them.
func prepareStackSpec(ctx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, operation Operation) (*stackSpec, string, error) {
	spec, err := buildStackSpec(info.ComponentSection)
	if err != nil {
		return nil, "", err
	}
	spec.withAtmosIdentity(info)
	if operationsSkippingTemplateLoad[operation] && (operation != OperationChangesetExecute || spec.StackPolicyFile == "") {
		return spec, "", nil
	}
	componentPath, err := prepareComponentFiles(ctx, atmosConfig, info)
	return spec, componentPath, err
}

// loadStackFiles reads the artifacts after successful before hooks. Named changeset
// execution consumes only the policy; its reviewed template is already stored by AWS.
func loadStackFiles(componentPath string, spec *stackSpec, operation Operation) error {
	if operationsSkippingTemplateLoad[operation] {
		if operation == OperationChangesetExecute && spec.StackPolicyFile != "" {
			var err error
			spec.StackPolicyBody, err = loadStackPolicyBody(componentPath, spec)
			return err
		}
		return nil
	}
	if err := resolveTemplateBody(componentPath, spec); err != nil {
		return err
	}
	registerNoEchoValues(spec.TemplateBody, spec)
	if operationsSkippingStackPolicyLoad[operation] {
		return nil
	}
	var err error
	spec.StackPolicyBody, err = loadStackPolicyBody(componentPath, spec)
	return err
}

// preparedStack pairs a validated spec with the directory provisioned before hooks.
type preparedStack struct {
	spec          *stackSpec
	componentPath string
}

// runWithHooks runs the before/after hooks around the operation. The Native CI
// summary hook (runCIHook) fires on both success and failure — mirroring
// Kubernetes's runWithHooks — since a job summary describing a failed
// operation is exactly as useful as one describing a successful one.
func runWithHooks(ctx *component.ExecutionContext, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, operation Operation, prepared preparedStack) error {
	before, after := eventsFor(operation)
	ciParams := ciHookParams{event: after, flags: ctx.Flags, atmosConfig: atmosConfig, info: info}
	// Dispatch exactly once, including setup failures, without running user after-hooks on early returns.
	defer func() { runCIHook(ciParams) }()
	hookSet, err := getHooks(atmosConfig, info)
	if err != nil {
		ciParams.commandErr = err
		return err
	}
	if err := runHookEvent(hookSet, before, atmosConfig, info); err != nil {
		ciParams.commandErr = err
		return err
	}

	spec := prepared.spec
	if err := loadStackFiles(prepared.componentPath, spec, operation); err != nil {
		ciParams.commandErr = err
		return err
	}

	octx := &opContext{Ctx: ctx.GoContext(), AtmosConfig: atmosConfig, Info: info, Flags: ctx.Flags, RequestedIdentity: ctx.ConfigAndStacksInfo.Identity}
	summary, opErr := runOperation(octx, operation, spec)

	// The outcome status describes the CloudFormation operation, not the
	// after-hooks: a failed apply must let `when: failure`/`always` hooks run
	// and see the right status, mirroring runUserHooks in cmd/terraform/utils.go.
	outcome := hooks.Outcome{Status: hooks.RunSuccess}
	if opErr != nil {
		outcome = hooks.Outcome{Status: hooks.RunFailure, Err: opErr, ExitCode: errUtils.GetExitCode(opErr)}
	}
	hookSet.SetOutcome(outcome)

	// User-defined `hooks:` blocks run first, then the CI summary dispatch —
	// matching the ordering Kubernetes's executor uses between its own
	// user-hook and CI-hook calls. The CI hook is fire-and-forget (errors are
	// logged, not returned; see runCIHook), so it never masks opErr or the
	// after-hooks error below.
	afterErr := runHookEvent(hookSet, after, atmosConfig, info)
	// opErr takes precedence in the command return below, but the CI summary
	// retains both failures. An after-hook-only failure must not report success.
	ciParams.summary = summary
	ciParams.commandErr = errors.Join(opErr, afterErr)

	// The underlying operation's own error takes priority: a failed apply is
	// the more actionable/severe failure than a problem in a user-defined
	// after-hook, and callers (exit code, CI status) should see it first.
	if opErr != nil {
		return opErr
	}
	return afterErr
}

// runHookEvent runs the user hooks for one lifecycle event. Operations without
// lifecycle events (render, fmt, changeset list/delete, and the observability
// verbs) map to an empty event; RunAll would treat it as matching every hook
// that declares no `events:`, so those hooks would run before and after a verb
// that documents no hooks at all.
func runHookEvent(hookSet *hooks.Hooks, event hooks.HookEvent, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	if event == "" {
		return nil
	}
	return hookSet.RunAll(event, atmosConfig, info, nil, nil)
}

// eventsFor maps an Operation to its before/after hook events.
func eventsFor(operation Operation) (hooks.HookEvent, hooks.HookEvent) {
	switch operation {
	case OperationDiff:
		return hooks.BeforeAwsCloudFormationDiff, hooks.AfterAwsCloudFormationDiff
	case OperationApply:
		return hooks.BeforeAwsCloudFormationApply, hooks.AfterAwsCloudFormationApply
	case OperationDelete:
		return hooks.BeforeAwsCloudFormationDelete, hooks.AfterAwsCloudFormationDelete
	case OperationDriftDetect:
		return hooks.BeforeAwsCloudFormationDriftDetect, hooks.AfterAwsCloudFormationDriftDetect
	case OperationDriftDescribe:
		return hooks.BeforeAwsCloudFormationDriftDescribe, hooks.AfterAwsCloudFormationDriftDescribe
	case OperationChangesetCreate:
		return hooks.BeforeAwsCloudFormationChangesetCreate, hooks.AfterAwsCloudFormationChangesetCreate
	case OperationChangesetExecute:
		return hooks.BeforeAwsCloudFormationChangesetExecute, hooks.AfterAwsCloudFormationChangesetExecute
	default:
		return hooks.HookEvent(""), hooks.HookEvent("")
	}
}

// operationHandler runs one mutating/read operation against an already-built
// CloudFormationClient and stackSpec.
type operationHandler func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error)

// operationHandlers maps every non-render Operation to its handler. A map
// dispatch keeps runOperation a flat lookup instead of a long switch.
var operationHandlers = map[Operation]operationHandler{
	OperationValidate: runValidate,
	OperationDiff:     runDiff,
	OperationApply:    runApply,
	OperationDelete: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runDelete(octx.Ctx, client, octx.Flags, spec, summary)
	},
	OperationOutput:          runOutputOperation,
	OperationChangesetCreate: runChangesetCreate,
	OperationChangesetExecute: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runChangesetExecute(octx.Ctx, client, spec, changesetNameFlag(octx.Flags), summary)
	},
	OperationChangesetList: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runChangesetList(octx.Ctx, client, spec, summary)
	},
	OperationChangesetDelete: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runChangesetDelete(octx.Ctx, client, spec, changesetNameFlag(octx.Flags), summary)
	},
	OperationDriftDetect: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		failOnDrift, _ := octx.Flags["fail-on-drift"].(bool)
		return runDriftDetect(octx.Ctx, client, spec.StackName, failOnDrift, summary)
	},
	OperationDriftDescribe: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runDriftDescribe(octx.Ctx, client, spec.StackName, summary)
	},
	OperationGetTemplate: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runGetTemplate(octx.Ctx, client, spec.StackName, octx.Flags, summary)
	},
	OperationGetPolicy: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runGetPolicy(octx.Ctx, client, spec.StackName, summary)
	},
	OperationStackSetCreate: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		ssCfg, err := prepareStackSetTemplate(octx, spec, summary)
		if err != nil {
			return summary, err
		}
		return runStackSetCreate(octx.Ctx, client, spec, ssCfg, summary)
	},
	OperationStackSetUpdate: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		ssCfg, err := prepareStackSetTemplate(octx, spec, summary)
		if err != nil {
			return summary, err
		}
		return runStackSetUpdate(octx.Ctx, client, spec, ssCfg, summary)
	},
	OperationStackSetDelete: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runStackSetDelete(octx.Ctx, client, spec.StackName, summary)
	},
	OperationStackSetInstances: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runStackSetInstances(octx.Ctx, client, spec.StackName, summary)
	},
	OperationTree: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runTree(octx.Ctx, client, spec.StackName, summary)
	},
	OperationLogs: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		chart, _ := octx.Flags["chart"].(bool)
		follow, _ := octx.Flags["follow"].(bool)
		return runLogs(octx.Ctx, client, spec.StackName, logsOptions{Chart: chart, Follow: follow}, summary)
	},
	OperationWatch: func(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
		return runWatch(octx.Ctx, client, spec.StackName, summary)
	},
}

// resolveStackSetTargetFromContext resolves the `kind: aws/stackset` provision
// target for stackset create/update, reading provision.targets from the
// component section and the --target flag the same way deliverApply does.
func resolveStackSetTargetFromContext(octx *opContext) (*stackSetConfig, error) {
	provisionSection, _ := octx.Info.ComponentSection[cfg.ProvisionSectionName].(map[string]any)
	flagTarget, _ := octx.Flags[targetKey].(string)
	ssCfg, err := resolveStackSetTarget(provisionSection, flagTarget)
	if err != nil {
		return nil, err
	}
	// A permission_model typo fails here, locally, instead of at the AWS API. This
	// is the real-run path only: dry-run resolves the target without rendering
	// templates, so it validates a deferred permission_model itself.
	if err := validateStackSetPermissionModel(ssCfg.Name, ssCfg.PermissionModel); err != nil {
		return nil, err
	}
	return ssCfg, nil
}

// changesetNameFlag extracts the required --changeset-name flag value.
func changesetNameFlag(flags map[string]any) string {
	name, _ := flags["changeset-name"].(string)
	return name
}

// runOperation dispatches to the requested aws/cloudformation operation.
func runOperation(octx *opContext, operation Operation, spec *stackSpec) (map[string]any, error) {
	summary := map[string]any{"stack_name": spec.StackName}

	if operation == OperationRender {
		summary["template"] = spec.TemplateBody
		return summary, writeRenderedTemplate(octx.Flags, spec.TemplateBody)
	}

	// Even diff/validate can write remote changesets or packaged templates.
	// Stop before confirmation and client creation for every dry-run operation.
	if octx.Info.DryRun {
		return summary, nil
	}

	if operation == OperationFmt {
		return runFmt(spec, octx.Flags, summary)
	}

	// apply asks only after its changeset is created and previewed (see
	// deployDirect), and only when it deploys a stack: publish-only and external
	// deliveries change no stack and never ask.
	if operation != OperationApply {
		if err := requireConfirmation(operation, spec.StackName, octx.Flags); err != nil {
			return summary, err
		}
	}

	client, err := clientForOperation(octx, operation)
	if err != nil {
		return summary, err
	}
	return runRemoteOperation(octx, operation, client, spec, summary)
}

// runRemoteOperation dispatches an operation after confirmation and client setup.
func runRemoteOperation(octx *opContext, operation Operation, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
	runner, err := recovery.New(octx.Info, "aws/cloudformation", string(operation))
	if err != nil {
		return summary, err
	}
	if runner != nil {
		client = &recoveryClient{CloudFormationClient: client, runner: runner}
	}

	handler, ok := operationHandlers[operation]
	if !ok {
		return summary, fmt.Errorf("%w: %q", errUtils.ErrInvalidSpecificAwsCloudFormationComponent, operation)
	}
	if spec.Timeout > 0 && operationHonorsTimeout(operation, octx.Flags) {
		bounded := *octx
		var cancel context.CancelFunc
		bounded.Ctx, cancel = context.WithTimeout(octx.Ctx, spec.Timeout)
		defer cancel()
		return handler(&bounded, client, spec, summary)
	}
	return handler(octx, client, spec, summary)
}

// operationHonorsTimeout reports whether the configured component timeout bounds
// the operation. `logs --follow` streams until the user interrupts it, so a
// deadline would only end an open-ended stream at an arbitrary point. Every other
// operation, including watch, finishes on its own and is bounded.
func operationHonorsTimeout(operation Operation, flags map[string]any) bool {
	if operation != OperationLogs {
		return true
	}
	follow, _ := flags["follow"].(bool)
	return !follow
}

// runDiff creates a changeset, renders the predicted changes, then deletes the
// changeset — diff/plan is a preview, and unlike changeset create (an explicit,
// named, reusable artifact the user asked to keep), a diff's changeset has no
// reason to outlive the command: leaving it would silently accumulate an AWS
// object (against the account's changeset quota) on every single diff run.
func runDiff(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
	if err := prepareTemplateForAPI(octx, spec, summary); err != nil {
		return summary, err
	}
	result, err := createChangeSet(octx.Ctx, client, spec)
	if err != nil {
		return summary, joinCleanupError(err, discardChangeSet(octx.Ctx, client, spec.StackName, result))
	}
	summary["changeset_id"] = result.ChangeSetID
	summary["changeset_name"] = result.ChangeSetName
	summary["no_op"] = result.NoOp
	summary["changes"] = result.Changes
	renderErr := renderDiffSummary(spec.StackName, result)

	// Preserve both rendering and cleanup failures for the caller.
	return summary, joinCleanupError(renderErr, discardChangeSet(octx.Ctx, client, spec.StackName, result))
}

// renderDiffSummary writes the changeset's predicted resource changes to the
// data channel (stdout), one line per resource — the `plan`/`diff` counterpart
// to renderOutputsSummary, without which those verbs produce no visible output
// at all despite successfully creating and describing the changeset.
func renderDiffSummary(stackName string, result *changeSetResult) error {
	if err := data.Writeln(diffSummaryText(stackName, result)); err != nil {
		return fmt.Errorf("write CloudFormation diff summary: %w", err)
	}
	return nil
}

// runApply executes the changeset (creating or updating the stack) and renders
// the end-of-deploy Outputs summary — the same view the standalone `output` verb
// renders, per the PRD's direct response to the #1 Rain-user complaint.
//
// The stack-policy/termination-protection/outputs follow-up steps below only
// run when deliverApply actually performed a direct stack deploy, signaled by
// a non-nil result. The other two outcomes of deliverApply — a `kind: aws/s3`
// target selected directly (publish-only: template uploaded, no stack
// touched) and any other kind (e.g. `kind: git`, delivered via the generic
// target registry) — never create or touch a CloudFormation stack, so there
// is nothing for these stack-scoped calls to act on; running them anyway
// previously crashed with a raw "Stack does not exist" AWS error that had
// nothing to do with what the user actually asked for. A non-nil result is a
// reliable signal for this: it is populated exclusively by deployDirect's
// changeset flow (see waitForChangeSet), which always returns a non-nil
// result on every success path (including the no-op case), and any error
// from that path is already handled by the err != nil check above.
func runApply(octx *opContext, client CloudFormationClient, spec *stackSpec, summary map[string]any) (map[string]any, error) {
	deploySummary, result, err := deliverApply(octx, client, spec)
	for k, v := range deploySummary {
		summary[k] = v
	}
	// Preserve the reviewed changeset even when confirmation, execution or event
	// polling failed. CI reports the planned changes alongside the operation error.
	if result != nil {
		summary["changeset_id"] = result.ChangeSetID
		summary["changeset_name"] = result.ChangeSetName
		summary["changes"] = result.Changes
		// A failed computation does not establish whether the stack has changes.
		if result.Status == cfntypes.ChangeSetStatusCreateComplete || result.NoOp {
			summary["no_op"] = result.NoOp
		}
		if result.StackStatus != "" {
			summary["final_status"] = string(result.StackStatus)
		}
	}
	if err != nil {
		return summary, err
	}
	if result == nil {
		// Publish-only (aws/s3) or external-target (e.g. git) delivery: no
		// direct stack deploy happened.
		return summary, nil
	}
	if err := applyPostDeployPolicy(octx, client, spec, result); err != nil {
		return summary, err
	}

	if err := applyTerminationProtection(octx.Ctx, client, spec); err != nil {
		return summary, err
	}

	return runOutput(octx.Ctx, client, spec.StackName, octx.Flags, summary)
}

// applyPostDeployPolicy sets policies for new stacks and no-op deployments.
func applyPostDeployPolicy(octx *opContext, client CloudFormationClient, spec *stackSpec, result *changeSetResult) error {
	if spec.StackPolicyBody != "" && (result.NoOp || result.ChangeSetType == cfntypes.ChangeSetTypeCreate) {
		return setStackPolicy(octx.Ctx, client, spec)
	}
	return nil
}

// deleteOptionsFromFlags builds deleteOptions from the command's flags.
func deleteOptionsFromFlags(flags map[string]any) deleteOptions {
	opts := deleteOptions{}
	if v, ok := flags["retain-resources"].([]string); ok {
		opts.RetainResources = v
	}
	if v, ok := flags["disable-termination-protection"].(bool); ok {
		opts.DisableTerminationProtection = v
	}
	return opts
}
