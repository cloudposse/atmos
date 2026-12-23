# Fix: workflow steps no longer share another step's credentials or login state

**Date:** 2026-12-23

## Summary

Two problems with how workflow steps share auth state:

- A step with an `identity` wrote its credential environment into the step executor's shared
  variables. A later step without an identity only added its own values on top, so it kept the
  earlier step's credential variables. A script step could launch with them.
- Children of a `parallel` or matrix step prepare their credentials at the same time on one
  shared auth manager. The manager keeps the chain it is authenticating as its own state, so two
  children logging in with different identities could switch that chain under each other. The
  login could fail, or work against a chain other than the one the child selected.

Now each step's environment replaces the previous step's, and steps prepare credentials one at a
time.

## Context

Found in review of #3885, which gives more workflows an auth manager. Both problems already exist
on `main` for any workflow where a step or the command line selects an identity.

## Changes

- `internal/exec/workflow_utils.go`:
  - `prepareExtendedStepExecutor` always replaces the executor's environment with the step's own.
    `prepareStepEnvironment` already returns a complete environment for every step (base,
    workflow, persistent env-step and step values, plus the step identity's credentials).
  - `prepareStepEnvironment` holds `stepCredentialMu` while it checks cached credentials,
    authenticates and prepares the identity's environment. Steps without an identity don't take
    the lock.
- `internal/exec/workflow_shared_auth_test.go`: an identity-free step after an identity step does
  not keep its credentials, and concurrent credential preparation never overlaps. Both tests fail
  without the fix.
