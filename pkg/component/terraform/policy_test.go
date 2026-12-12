package terraform

import (
	bytes "bytes"
	context "context"
	json "encoding/json"
	os "os"
	osexec "os/exec"
	filepath "path/filepath"
	strings "strings"
	testing "testing"
	time "time"

	errUtils "github.com/cloudposse/atmos/errors"
	policy "github.com/cloudposse/atmos/pkg/policy"
	planfile "github.com/cloudposse/atmos/pkg/policy/planfile"
	process "github.com/cloudposse/atmos/pkg/process"
	schema "github.com/cloudposse/atmos/pkg/schema"
	require "github.com/stretchr/testify/require"
)

const testTerraformPolicyManifest = `apiVersion: atmos/v1
kind: Policy
metadata: { name: platform }
spec:
  policies:
    no-delete:
      on: terraform.plan
      action: deny
      rule: "has(input.resource_changes) && input.resource_changes.exists(r, 'delete' in r.change.actions)"
`

func TestTerraformPolicyLoading(t *testing.T) {
	t.Setenv("ATMOS_POLICY_DIR", "")
	info := schema.ConfigAndStacksInfo{SubCommand: "plan"}
	gate, err := loadTerraformPlanPolicy(&info)
	require.NoError(t, err)
	require.Nil(t, gate)
	directory := t.TempDir()
	t.Setenv("ATMOS_POLICY_DIR", directory)
	_, err = loadTerraformPlanPolicy(&info)
	require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
	// Loading happens before Atmos config resolution, even without a usable stack.
	require.ErrorIs(t, testExecutor(t).services.ExecuteTerraform(info), errUtils.ErrPolicyInvalid)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "policy.yaml"), []byte(testTerraformPolicyManifest), 0o600))
	gate, err = loadTerraformPlanPolicy(&info)
	require.NoError(t, err)
	require.Len(t, gate.Rules, 1)
	for _, command := range []string{"plan", "apply", "deploy", "destroy"} {
		require.True(t, governedTerraformCommand(command))
	}
	for _, command := range []string{"show", "output", "init", "state list"} {
		info.SubCommand = command
		gate, err = loadTerraformPlanPolicy(&info)
		require.NoError(t, err)
		require.Nil(t, gate)
	}
	info = schema.ConfigAndStacksInfo{SubCommand: "plan", NeedHelp: true}
	gate, err = loadTerraformPlanPolicy(&info)
	require.NoError(t, err)
	require.Nil(t, gate)
}

func TestTerraformPolicyRequiresSavedPlan(t *testing.T) {
	gate := &planfile.Guard{}
	for _, command := range []string{"apply", "deploy", "destroy"} {
		info := schema.ConfigAndStacksInfo{SubCommand: command}
		require.ErrorIs(t, validateTerraformPolicyOperation(&info, gate), errUtils.ErrPolicyPlan)
		require.NoError(t, validateTerraformPolicyOperation(&info, nil))
		info.UseTerraformPlan = true
		if command != "destroy" {
			require.NoError(t, validateTerraformPolicyOperation(&info, gate))
		}
	}
	require.Error(t, validateTerraformPolicyCommand(&schema.ConfigAndStacksInfo{SubCommand: "apply -auto-approve"}))
	require.NoError(t, validateTerraformPolicyCommand(&schema.ConfigAndStacksInfo{SubCommand: "state list"}))
}

func TestTerragruntPlanRejectsOnlyMatchingPolicy(t *testing.T) {
	info := schema.ConfigAndStacksInfo{SubCommand: "plan", ComponentFromArg: "app", Stack: "dev", ComponentSection: schema.AtmosSectionMapType{"metadata": map[string]any{"labels": map[string]any{"stage": "dev"}}}}
	newGate := func() *planfile.Guard {
		return &planfile.Guard{Rules: []policy.Rule{{ID: "platform/protect", Match: &policy.Selector{Labels: map[string]string{"stage": "prod"}}}}}
	}
	gate, err := bindTerraformPolicy(newGate(), &info)
	require.NoError(t, err)
	require.NoError(t, rejectTerragruntPlanPolicy(&info, gate))
	info.ComponentSection["metadata"] = map[string]any{"labels": map[string]any{"stage": "prod"}}
	gate, err = bindTerraformPolicy(newGate(), &info)
	require.NoError(t, err)
	require.ErrorIs(t, rejectTerragruntPlanPolicy(&info, gate), errUtils.ErrPolicyPlan)
}

func TestTerraformPolicyAttachments(t *testing.T) {
	info := schema.ConfigAndStacksInfo{
		SubCommand: "apply", ComponentFromArg: "app", Stack: "dev",
		ComponentSection: schema.AtmosSectionMapType{"metadata": map[string]any{"labels": map[string]any{"stage": "dev"}}},
	}
	newGate := func() *planfile.Guard {
		return &planfile.Guard{Rules: []policy.Rule{{ID: "platform/protect", Match: &policy.Selector{Labels: map[string]string{"stage": "prod"}}}}}
	}
	gate, err := bindTerraformPolicy(newGate(), &info)
	require.NoError(t, err)
	require.Nil(t, gate, "nonmatching instances must not inherit saved-plan restrictions")
	info.ComponentSection["metadata"] = map[string]any{"labels": map[string]any{"stage": "prod"}}
	_, err = bindTerraformPolicy(newGate(), &info)
	require.ErrorIs(t, err, errUtils.ErrPolicyPlan, "matching instances require an explicit saved plan")
	info.UseTerraformPlan = true
	gate, err = bindTerraformPolicy(newGate(), &info)
	require.NoError(t, err)
	require.Equal(t, "platform/protect", gate.Rules[0].ID)
	require.Equal(t, "app", gate.Subject.Name)
	require.Equal(t, "prod", gate.Subject.Metadata.Labels["stage"])
	info.ComponentSection["metadata"] = map[string]any{"labels": map[string]any{"stage": 42}}
	_, err = bindTerraformPolicy(newGate(), &info)
	require.ErrorIs(t, err, errUtils.ErrPolicyInputInvalid)
	info.ComponentSection["metadata"] = map[string]any{"labels": map[string]any{"stage": "{{ .vars.stage }}"}}
	_, err = bindTerraformPolicy(newGate(), &info)
	require.ErrorIs(t, err, errUtils.ErrPolicyInputUnavailable)
}

func TestTerraformPolicyInvocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	config := schema.AtmosConfiguration{Env: map[string]string{"GLOBAL": "set"}}
	info := schema.ConfigAndStacksInfo{Command: "/trusted/terraform", ComponentEnvList: []string{"COMPONENT=set"}}
	actual, invocation := terraformPolicyInvocation(&config, &info, []string{"plan"}, "component", []ShellCommandOption{
		WithEnvironment([]string{"SANITIZED=set"}), WithProcessContext(ctx),
	})
	require.Same(t, ctx, actual)
	require.Contains(t, invocation.Env, "GLOBAL=set")
	require.Contains(t, invocation.Env, "COMPONENT=set")
	require.Contains(t, invocation.Env, "SANITIZED=set")
	require.Contains(t, invocation.Env, "TF_LOG_PATH=")
	require.Equal(t, "/trusted/terraform", invocation.Command)
	actual, invocation = terraformPolicyInvocation(&config, &info, nil, "", nil)
	require.NotNil(t, actual)
	require.NotEmpty(t, invocation.Env)
}

func TestTerraformPolicyDryRunAndNoGate(t *testing.T) {
	var explanations []policy.Explanation
	done := policy.BeginExplanation(func(event policy.Explanation) { explanations = append(explanations, event) }, nil)
	defer done()

	config := schema.AtmosConfiguration{}
	info := schema.ConfigAndStacksInfo{SubCommand: "plan", DryRun: true}
	require.NoError(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, []string{"plan", "-out=p"}, t.TempDir(), false, nil))
	// An incomplete Guard would error if dry-run accidentally called extraction/evaluation.
	require.NoError(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, []string{"plan", "-out=p"}, t.TempDir(), false, &planfile.Guard{}))
	require.Contains(t, explanations, policy.Explanation{Kind: policy.TerraformPlan, Status: "unavailable in dry-run: no saved plan evaluated"})
	info.SubCommand = "apply"
	require.Error(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, []string{"apply"}, t.TempDir(), false, &planfile.Guard{}))
}

func TestTerraformPolicyRetryRequiresGate(t *testing.T) {
	config := schema.AtmosConfiguration{}
	config.CI.Enabled = true
	config.Components.Terraform.CI.ExitCodes = map[int]bool{0: true, 1: true, 2: true}
	info := schema.ConfigAndStacksInfo{SubCommand: "plan"}
	// An unconfigured guard must fail before launching a subprocess, including
	// the smart-init recovery retry. CI success mappings must not swallow it.
	err := testExecutor(t).retryMainCommand(&config, &info, []string{"plan", "-out=approved.plan"}, t.TempDir(), false, &planfile.Guard{})
	require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
}

// Exercise actual Terraform binary plans without cloud credentials or providers.
// Skip only when Terraform is not installed; unit tests cover the same failure contracts.
func TestTerraformPolicyRealPlanAndApply(t *testing.T) {
	terraform, err := osexec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform executable not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "main.tf"), []byte(`resource "terraform_data" "test" {
  input = sensitive("policy-test-secret")
}`), 0o600))
	result := process.DefaultRunner{}.Run(ctx, process.TaskSpec{Command: terraform, Args: []string{"init", "-input=false", "-no-color"}, Dir: directory})
	require.NoError(t, result.Err)
	var engine policy.Engine
	require.NoError(t, engine.Register(policy.CELEngine, &policy.CEL{}))
	gate := &planfile.Guard{Engine: &engine, Show: process.DefaultRunner{}, Rules: []policy.Rule{{
		ID: "no-delete", On: policy.TerraformPlan, Engine: policy.CELEngine,
		Expression: `has(input.resource_changes) && input.resource_changes.exists(r, 'delete' in r.change.actions)`,
		Effects:    policy.Effects{Deny: true},
	}}}
	config := schema.AtmosConfiguration{}
	config.CI.Enabled = true
	// Even a permissive remapping must not swallow a policy denial.
	config.Components.Terraform.CI.ExitCodes = map[int]bool{0: true, 1: true, 2: true}
	info := schema.ConfigAndStacksInfo{SubCommand: "plan", Command: terraform}
	var captured bytes.Buffer
	opts := []ShellCommandOption{WithStdoutOverride(&captured), WithStdoutCapture(&captured), WithProcessContext(ctx)}
	args := []string{"plan", "-input=false", "-no-color", "-detailed-exitcode", "-out=approved.plan"}
	require.NoError(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, args, directory, false, gate, opts...))
	require.FileExists(t, filepath.Join(directory, "approved.plan"))
	require.NotContains(t, captured.String(), "policy-test-secret")
	require.NotContains(t, captured.String(), `"format_version"`)
	info.SubCommand = "apply"
	info.UseTerraformPlan = true
	require.NoError(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, []string{"apply", "-no-color", "approved.plan"}, directory, false, gate, opts...))
	require.FileExists(t, filepath.Join(directory, "terraform.tfstate"))
	// A fresh no-change plan must still be evaluated and pass.
	info.SubCommand = "plan"
	require.NoError(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, args, directory, false, gate, opts...))
	// A destroy plan is denied even though Terraform itself exits successfully (2).
	args = append(args, "-destroy")
	require.ErrorIs(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, args, directory, false, gate, opts...), errUtils.ErrPolicyDenied)
	// Changed governing policy is re-evaluated before consuming a previously accepted plan.
	gate.Rules[0].Expression = "true"
	info.SubCommand = "apply"
	require.ErrorIs(t, testExecutor(t).executeGovernedTerraformCommand(&config, &info, []string{"apply", "approved.plan"}, directory, false, gate, opts...), errUtils.ErrPolicyDenied)
	// Smart-init retries must retain the same governing gate and reject a saved
	// artifact under the changed policy rather than taking the ungoverned path.
	require.ErrorIs(t, testExecutor(t).retryMainCommand(&config, &info, []string{"apply", "approved.plan"}, directory, false, gate, opts...), errUtils.ErrPolicyDenied)
	files, err := filepath.Glob(filepath.Join(directory, ".atmos-*"))
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestStarlarkTerraformPolicyRegistration(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("ATMOS_POLICY_DIR", directory)
	document := strings.Replace(testTerraformPolicyManifest,
		`rule: "has(input.resource_changes) && input.resource_changes.exists(r, 'delete' in r.change.actions)"`,
		"engine: starlark\n      rule: return True", 1)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "guard.yaml"), []byte(document), 0o600))
	gate, err := loadTerraformPlanPolicy(&schema.ConfigAndStacksInfo{SubCommand: "plan"})
	require.NoError(t, err)
	require.NotNil(t, gate)
	decision, err := gate.Engine.Evaluate(t.Context(), &policy.Request{
		Kind: policy.TerraformPlan, Input: json.RawMessage(`{"format_version":"1.2","planned_values":{}}`),
	}, gate.Rules)
	require.NoError(t, err)
	require.ErrorIs(t, policy.EnforceDecision(decision), errUtils.ErrPolicyDenied)
}

func TestTerraformPolicyPublishesGitHubOutput(t *testing.T) {
	config, info, execCtx, _, path := planFixture(t)
	directory := t.TempDir()
	t.Setenv("ATMOS_POLICY_DIR", directory)
	manifest := strings.Replace(testTerraformPolicyManifest, "action: deny", "action: set_outputs\n      outputs: {environment: prod-destroy}", 1)
	manifest = strings.Replace(manifest, "has(input.resource_changes) && input.resource_changes.exists(r, 'delete' in r.change.actions)", "has(input.planned_values)", 1)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "policy.yaml"), []byte(manifest), 0o600))
	guard, err := loadTerraformPlanPolicy(info)
	require.NoError(t, err)
	guard.Show = newPlanShowRunner(t)
	t.Setenv("GITHUB_ACTIONS", "true")
	output := filepath.Join(directory, "github-output")
	t.Setenv("GITHUB_OUTPUT", output)
	config.CI.Enabled = true
	shell := newShellFixture(t, func(call *shellCall) error {
		return os.WriteFile(plannedOutputPath(execCtx.componentPath, call.args), []byte("reviewed"), 0o600)
	})
	executor := testExecutor(t)
	executor.services.ExecuteShellCommand = shell.mock.Execute
	t.Run("enabled", func(t *testing.T) {
		require.NoError(t, executor.executeGovernedTerraformCommand(config, info, []string{"plan", "-out=" + path}, execCtx.componentPath, false, guard))
		data, err := os.ReadFile(output)
		require.NoError(t, err)
		require.Equal(t, "environment=prod-destroy\n", string(data))
	})

	t.Run("missing destination", func(t *testing.T) {
		t.Setenv("GITHUB_OUTPUT", "")
		planPath := filepath.Join(execCtx.componentPath, "missing-destination.plan")
		err := executor.executeGovernedTerraformCommand(config, info, []string{"plan", "-out=" + planPath}, execCtx.componentPath, false, guard)
		require.ErrorIs(t, err, errUtils.ErrPolicyPlan)
		require.ErrorContains(t, err, "configure an output destination")
		require.NoFileExists(t, planPath)
	})

	t.Run("disabled", func(t *testing.T) {
		t.Setenv("ATMOS_CI_OUTPUT", "")
		config.CI.Output.Enabled = new(false)
		outputPath := filepath.Join(directory, "disabled-output")
		t.Setenv("GITHUB_OUTPUT", outputPath)
		planPath := filepath.Join(execCtx.componentPath, "disabled.plan")
		err := executor.executeGovernedTerraformCommand(config, info, []string{"plan", "-out=" + planPath}, execCtx.componentPath, false, guard)
		require.ErrorIs(t, err, errUtils.ErrPolicyPlan)
		require.ErrorContains(t, err, `enable CI outputs to publish policy output "environment"`)
		require.NoFileExists(t, outputPath)
		require.NoFileExists(t, planPath)
	})
}
