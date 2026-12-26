# Fix: workflow steps no longer share another step's credentials, login state or step executor

**Date:** 2026-12-23

## Summary

Three problems with how workflow steps share state:

- A step with an `identity` wrote its credential environment into the step executor's shared
  variables, for subprocesses and for templates (`.env`). A later step without an identity only
  added its own values on top, so it kept the earlier step's credential variables. A script step
  could launch with them, and any step could render them through `.env` into its env values or
  command, which render before the step's own environment is prepared.
- Children of a `parallel` or matrix step prepare their credentials at the same time on one
  shared auth manager. The manager keeps the chain it is authenticating as its own state, so two
  children logging in with different identities could switch that chain under each other. The
  login could fail, or work against a chain other than the one the child selected.
- Every workflow run used one process-wide step executor, and each run reset it when it started.
  A workflow's `dependencies.workflows` run after the dependent has set up its executor, so the
  dependent's later steps read the dependency's executor: `{{ .steps.first.value }}` rendered the
  dependency's `first` step, and its step environment came from the dependency's last step.
  Sibling dependency workflows that run at the same time shared it too.

Now each step's environment replaces the previous step's for subprocesses and templates, steps
prepare credentials one at a time on each auth manager, and each workflow run has its own step
executor.

## Context

Found in review of #3885, which gives more workflows an auth manager. All three problems already
exist on `main`.

## Changes

- `pkg/runner/step/variables.go`: new `Variables.ResetEnv` and `Variables.ReplaceEnv` replace
  the process and template environments together. Values an env step published only for
  templates (`export: false`) stay in templates: `ResetEnv` keeps them above the base
  environment, and with `ReplaceEnv` a key the step environment sets wins for that step only.
- `pkg/workflow/step_credentials.go` (moved from `internal/exec/workflow_utils.go`, which keeps a
  thin `prepareStepEnvironment` adapter): `PrepareStepEnvironment` builds the step environment.
  The cache check, login and environment preparation for an identity run for one step at a time
  on each auth manager (`credentialSlots` in `credential_slots.go`), so steps on different
  managers, such as separate workflow runs, never wait on each other. Auth managers are pointers;
  a manager that is not one shares a fallback slot with any other such manager. A step waiting for the slot
  stops when its context ends. Steps without an identity don't wait.
- `pkg/workflow/control_executor.go`: `ControlEnvironmentFunc` takes the child's context, and the
  workflow and custom command adapters prepare a `parallel` or matrix child's environment with it,
  so a fail-fast cancel of the group ends the child's wait for credentials. A child canceled that
  way counts as canceled in the group summary (`canceled: true` in its result); its stored
  `status` stays `failed`, as for a child canceled while its command runs. A step canceled while
  it waited for the slot stops before logging in.
- `internal/exec/workflow_utils.go`:
  - Each step starts by resetting the run's environment to the base environment and persistent
    env-step values (`ResetEnv`, `stepEnvironmentMap`) before anything renders, so its freshness
    declarations, env values and command render without the previous step's environment. The
    command renderer still overlays the step's own environment, its identity's credentials
    included.
  - `prepareExtendedStepExecutor` always replaces the executor's environment with the step's own
    (`ReplaceEnv`). `prepareStepEnvironment` already returns a complete environment for every step
    (base, workflow, persistent env-step and step values, plus the step identity's credentials).
  - The package-level `stepExecutorState` and `ResetStepExecutorState` are gone. `ExecuteWorkflow`
    creates its executor with `newWorkflowStepExecutor` and passes it to `executeExtendedStep` and
    `prepareExtendedStepExecutor` (`extendedStepOptions.Executor`).
- `internal/exec/workflow_command_templating.go`: the command and env resolvers take the run's
  executor.
- `internal/exec/workflow_control_adapter.go`: `parallel` and matrix children read and store
  results through the run's executor (`workflowControlContext.stepExecutor`).
- `internal/exec/workflow_shared_auth_test.go`: an identity-free step after an identity step does
  not keep its credentials in the process or template environment, and a workflow whose earlier
  step set a value renders the next step's env value, command and freshness declarations without
  it while an env step's value stays available, above a base value with the same key. All fail
  without the fix.
- `pkg/workflow/step_credentials_test.go`: concurrent steps each get the identity they logged in
  as from a manager that prepares the environment from its own login state, waiting up to a
  second for the other logins (fails when preparation runs outside the slot), a canceled step
  stops before logging in whether or not the slot is free, a step on one manager does not wait for
  a step on another (fails with one shared slot), and the moved environment precedence tests.
  `credential_slots_test.go`: each pointer manager has its own slot key, and other managers share
  the fallback slot without panicking. `control_executor_test.go` and `workflow_shared_auth_test.go`: a child's environment is
  prepared with the child's context.
- `pkg/runner/step/variables_replace_env_test.go`: `ReplaceEnv` and `ResetEnv` drop earlier
  values and keep template-only values (above the base for `ResetEnv`), isolated between a clone
  and its parent in both directions.
- `internal/exec/workflow_dependency_adapter_test.go`: a dependent and its dependency both define
  step `first`; the dependent's next step renders its own value, and the two runs have separate
  executors. Fails without the fix (renders `from-build`).
- `internal/exec/workflow_step_executor_test.go` and the other workflow tests: tests capture a
  run's executor through `workflowStepExecutorCreated`, a hook that is nil outside tests.

## Validation

- `go build ./...` passed.
- `go test -short ./internal/exec/ ./pkg/workflow/... ./pkg/runner/... ./pkg/env/` passed.
- `go test -race -short` passed for the dependency, control, shared-auth and extended step tests
  in `internal/exec` and the credential tests in `pkg/workflow`.

## Follow-ups

None.
