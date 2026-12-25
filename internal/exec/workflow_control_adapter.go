package exec

import (
	"context"
	"strings"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/ci"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/scheduler"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/workflow"
)

type workflowControlContext struct {
	// stepExecutor is the workflow run's step executor (see newWorkflowStepExecutor).
	stepExecutor        *stepPkg.StepExecutor
	atmosConfig         schema.AtmosConfiguration
	workflowDefinition  *schema.WorkflowDefinition
	dryRun              bool
	commandLineStack    string
	commandLineTags     []string
	commandLineLabels   string
	commandLineIdentity string
	baseEnv             []string
	persistentEnv       map[string]string
	authManager         auth.AuthManager
	// componentAuthManager is the auth manager component lookups use (see componentAuthManager).
	componentAuthManager auth.AuthManager
}

func executeWorkflowControlStep(ctx context.Context, control *workflowControlContext, parent *schema.WorkflowStep) error {
	vars := workflowControlVariables(control)
	childExecutor := &workflow.ControlCommandExecutor{
		ScriptSteps:         stepPkg.NewAutomationLibrary(vars, control.workflowDefinition),
		InstallTools:        stepPkg.ScriptToolInstaller(&control.atmosConfig),
		CI:                  ci.NewReporter(&control.atmosConfig),
		DryRun:              control.dryRun,
		ScriptComponent:     stepPkg.ScriptComponentRef(vars),
		ScriptFlags:         vars.ScriptFlags(),
		ScriptArguments:     vars.ScriptArguments(),
		ResolveComponent:    stepPkg.ScriptComponentResolver(vars),
		WorkflowDefinition:  control.workflowDefinition,
		BasePath:            control.atmosConfig.BasePath,
		ProjectRoot:         stepPkg.ScriptProjectRoot(control.atmosConfig.BasePathAbsolute, control.atmosConfig.BasePath),
		BaseEnv:             control.baseEnv,
		CommandLineStack:    control.commandLineStack,
		CommandLineTags:     control.commandLineTags,
		CommandLineLabels:   control.commandLineLabels,
		CommandLineIdentity: control.commandLineIdentity,
		PrepareEnv: func(childCtx context.Context, baseEnv []string, identity string, stepName string, workflowEnv map[string]string, stepEnv map[string]string) ([]string, error) {
			// The child's context, so a fail-fast cancel of the group ends a credential wait.
			envCtx := auth.WithCredentialEnvironmentDefaults(childCtx, control.atmosConfig.Env)
			return prepareStepEnvironment(envCtx, baseEnv, identity, stepName, control.authManager, workflowEnv, control.persistentEnv, stepEnv, true)
		},
		RunCommand: func(request *workflow.ControlCommandRequest) error {
			return ExecuteShellCommand(
				control.atmosConfig,
				request.Program,
				request.Args,
				request.Dir,
				nil,
				control.dryRun || request.DryRun,
				"",
				WithProcessContext(request.Context),
				WithEnvironment(request.Env),
				WithProcessStreams(request.Streams),
				WithStdoutCapture(request.Stdout),
				WithStderrCapture(request.Stderr),
			)
		},
	}
	return workflow.ExecuteControlStep(ctx, parent, childExecutor.Execute, workflow.ControlExecutionOptions{
		TemplateData: workflowControlTemplateData(control.stepExecutor),
		// Children render with the workflow's renderer and pass count, like sequential steps.
		RenderTemplate: workflowControlRender(control.stepExecutor),
		Delimiters:     vars.TemplateDelimiters(),
		StoreResult:    storeWorkflowControlResult(control.stepExecutor),
	})
}

// workflowControlVariables returns the workflow run's step variables with component resolution
// installed, so embedded script children can use `components.get` even when no earlier extended
// step configured the executor.
func workflowControlVariables(control *workflowControlContext) *stepPkg.Variables {
	vars := control.stepExecutor.Variables()
	if vars.AtmosConfig == nil {
		vars.SetAtmosConfig(&control.atmosConfig)
	}
	vars.SetScriptComponentInfoResolver(ScriptComponentInfoResolver(vars.AtmosConfig, control.componentAuthManager))
	return vars
}

// workflowControlTemplateData returns the TemplateData callback for a control step's children: the
// workflow run's step template data.
func workflowControlTemplateData(executor *stepPkg.StepExecutor) func(string, map[string]string) map[string]any {
	return func(string, map[string]string) map[string]any {
		return executor.Variables().TemplateData()
	}
}

// storeWorkflowControlResult returns the StoreResult callback that records a control child's
// result in the workflow run's step results.
func storeWorkflowControlResult(executor *stepPkg.StepExecutor) func(*scheduler.Result) {
	return func(result *scheduler.Result) {
		executor.Variables().Set(result.NodeID, workflowControlStepResult(result))
	}
}

// workflowControlStepResult converts a control child's scheduler result into a step result.
func workflowControlStepResult(result *scheduler.Result) *stepPkg.StepResult {
	stepResult := stepPkg.NewStepResult("")
	if controlResult, ok := result.Value.(*workflow.ControlResult); ok && controlResult != nil {
		stepResult = stepPkg.NewStepResult(strings.TrimSpace(controlResult.Stdout)).
			WithMetadata("stdout", controlResult.Stdout).
			WithMetadata("stderr", controlResult.Stderr).
			WithMetadata("status", string(result.Status)).
			WithMetadata("canceled", controlResult.Canceled)
		if controlResult.Value != nil {
			stepResult.Value = *controlResult.Value
		}
		if controlResult.Err != nil {
			stepResult.WithError(controlResult.Err.Error())
		}
	}
	if result.Status == scheduler.StatusSkipped {
		stepResult.WithSkipped()
	}
	return stepResult
}

// workflowControlRender renders a control child's template field with the workflow's own
// renderer and pass count, the same way a sequential workflow step is rendered.
func workflowControlRender(executor *stepPkg.StepExecutor) func(string, string, map[string]any) (string, error) {
	return func(name, input string, data map[string]any) (string, error) {
		return executor.Variables().ResolveWithData(name, input, data)
	}
}
