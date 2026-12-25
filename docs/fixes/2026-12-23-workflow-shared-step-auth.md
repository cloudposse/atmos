# Fix: workflow steps no longer share another step's credentials, login state or step executor

**Date:** 2026-12-23

## Summary

Three problems with how workflow steps share state:

- A step with an `identity` wrote its credential environment into the step executor's shared
  variables. A later step without an identity only added its own values on top, so it kept the
  earlier step's credential variables. A script step could launch with them.
- Children of a `parallel` or matrix step prepare their credentials at the same time on one
  shared auth manager. The manager keeps the chain it is authenticating as its own state, so two
  children logging in with different identities could switch that chain under each other. The
  login could fail, or work against a chain other than the one the child selected.
- Every workflow run used one process-wide step executor, and each run reset it when it started.
  A workflow's `dependencies.workflows` run after the dependent has set up its executor, so the
  dependent's later steps read the dependency's executor: `{{ .steps.first.value }}` rendered the
  dependency's `first` step, and its step environment came from the dependency's last step.
  Sibling dependency workflows that run at the same time shared it too.

Now each step's environment replaces the previous step's, steps prepare credentials one at a
time, and each workflow run has its own step executor.

## Context

Found in review of #3885, which gives more workflows an auth manager. All three problems already
exist on `main`.

## Changes

- `internal/exec/workflow_utils.go`:
  - `prepareExtendedStepExecutor` always replaces the executor's environment with the step's own.
    `prepareStepEnvironment` already returns a complete environment for every step (base,
    workflow, persistent env-step and step values, plus the step identity's credentials).
  - `prepareStepEnvironment` holds `stepCredentialMu` while it checks cached credentials,
    authenticates and prepares the identity's environment. Steps without an identity don't take
    the lock.
  - The package-level `stepExecutorState` and `ResetStepExecutorState` are gone. `ExecuteWorkflow`
    creates its executor with `newWorkflowStepExecutor` and passes it to `executeExtendedStep` and
    `prepareExtendedStepExecutor` (`extendedStepOptions.Executor`).
- `internal/exec/workflow_command_templating.go`: the command and env resolvers take the run's
  executor.
- `internal/exec/workflow_control_adapter.go`: `parallel` and matrix children read and store
  results through the run's executor (`workflowControlContext.stepExecutor`).
- `internal/exec/workflow_shared_auth_test.go`: an identity-free step after an identity step does
  not keep its credentials, and concurrent credential preparation never overlaps. Both tests fail
  without the fix.
- `internal/exec/workflow_dependency_adapter_test.go`: a dependent and its dependency both define
  step `first`; the dependent's next step renders its own value, and the two runs have separate
  executors. Fails without the fix (renders `from-build`).
- `internal/exec/workflow_step_executor_test.go` and the other workflow tests: tests capture a
  run's executor through `workflowStepExecutorCreated`, a hook that is nil outside tests.

## Validation

- `go build ./...` passed.
- `go test -short ./internal/exec/ ./pkg/workflow/... ./pkg/runner/...` passed.
- `go test -race -short ./internal/exec/` for the dependency, control, shared-auth and extended
  step tests passed.

## Follow-ups

None.
