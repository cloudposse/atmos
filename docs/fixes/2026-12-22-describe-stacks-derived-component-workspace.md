# Fix: `describe stacks` reports the real Terraform workspace for derived components

**Date:** 2026-12-22

## Summary

`atmos describe stacks` reported `workspace: <stack>` for a Terraform component whose `metadata.component`
names a different component, while `describe component` and `terraform` commands use `<stack>-<component>`.
For example, `vpc-blue` with `metadata.component: vpc` in stack `dev` was reported as `dev` but planned and
applied in `dev-vpc-blue`. `describe stacks` now reports the same workspace that Terraform selects.

## Context

The workspace name comes from `naming.Resolver.BuildTerraformWorkspace`, which appends the component name when
the naming context has a base component. Single-component commands fill that context in
`ProcessStackContextPrefix` (`Context.Component` and `Context.BaseComponent`). The describe stacks processor
built its own context from the stack name resolution and never set either field, so every component looked like
a plain one. The same empty context made `{component}` and `{base-component}` resolve to empty strings in
`metadata.terraform_workspace_pattern`, and templates rendered by `describe stacks` saw the wrong
`{{ .workspace }}`. The bug reproduces on release 1.235.1.

## Changes

- `internal/exec/describe_stacks_component_processor.go`: after resolving the stack name, set
  `info.Context.Component` to the component name and `info.Context.BaseComponent` to the base component from
  `ProcessComponentMetadata`, matching `describe component`.
- `internal/exec/describe_stacks_workspace_test.go`: table-driven test of the workspace `describe stacks`
  reports for a plain component, a derived component, a base component in a subfolder, `metadata.component`
  naming the component itself, a `metadata.terraform_workspace` override, and a
  `metadata.terraform_workspace_pattern` using `{component}` and `{base-component}`.
- `internal/exec/stack_manifest_name_test.go`: `TestDescribeStacks_NameTemplateWorkspace` and
  `TestDescribeStacks_NamePatternWorkspace` asserted the old value. Their fixtures set
  `metadata.component: mock` on `vpc`, and `atmos terraform plan vpc --dry-run` (1.235.1 and this branch)
  selects `prod-ue2-vpc`, `my-explicit-stack-vpc`, and `dev-uw2-vpc`, so the expectations now match.

## Validation

- New test failed before the fix (3 of 6 cases: `dev` instead of `dev-vpc-blue` and `dev-vpc`, `-` instead of
  `vpc-blue-vpc`) and passes after it.
- `go build ./...` passed.
- `go test -short ./internal/exec/` passed after the expectation update (the first run failed only the two
  stale assertions above).
- `go test -short ./pkg/naming/... ./pkg/describe/... ./pkg/spacelift/... ./pkg/atlantis/... ./pkg/component/...`
  passed.
- `go test ./tests -run 'TestCLICommands/.*([Dd]escribe|[Ll]ist|[Ss]tack|[Ww]orkspace).*'`: all passed except
  `atmos_auth_list`, whose snapshot expects an active cached session for `mock-identity-2` on the local machine;
  it is unrelated to this change. No snapshot changed.
- Manual check with a built binary: for `vpc`, `vpc-blue` (`metadata.component: vpc`), `vpc-green`
  (`metadata.terraform_workspace`), and `vpc-prod` (`metadata.component: prod/vpc`), `describe stacks` now
  reports `dev`, `dev-vpc-blue`, `custom-green`, and `dev-vpc-prod`, the same values as `describe component`.
  A `{{ .workspace }}` template in `vars` renders `dev-vpc-blue` instead of `dev`.

## Follow-ups

None. No consumer of `describe stacks` output reads `workspace` (`terraform clean`, list commands, describe
affected, AI tools); Spacelift computes its own workspace and was not affected.
