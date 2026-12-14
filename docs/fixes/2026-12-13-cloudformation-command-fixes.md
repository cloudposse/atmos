# Fix: CloudFormation command, schema, and documentation fixes

**Date:** 2026-12-13

## Summary

A set of fixes for the `aws/cloudformation` component type and the commands around it: hook
events, bulk ordering and output, StackSet template packaging, timeouts, target authentication,
selector validation, source listing, backend safety, `validate component`, and the stack manifest
schema. Documentation was corrected where it described behavior Atmos does not have.

## Context

Running the CloudFormation commands against their documentation showed several places where the
two disagreed. Some were code bugs (StackSet templates over the inline size limit always failed,
`validate component` could not find CloudFormation components, hooks without events ran on verbs
that have no lifecycle events), some were schema gaps (`validate stacks` rejected documented
configuration such as `tags: !labels` and accepted a zero or negative `timeout`), and some were
documentation that overstated or misdescribed behavior.

## Changes

- Hooks with no `events` no longer run on CloudFormation verbs that have no lifecycle events
  (`render`, `fmt`, `changeset list`, `changeset delete`), where they previously ran twice
  (`pkg/component/aws/cloudformation/executor.go`).
- `logs --follow` is no longer cut off by the component `timeout`; a single `logs` pass, `watch`,
  and every other remote operation stay bounded by it. The timeout behavior of `watch` and
  `logs --follow` is now documented.
- `stackset delete --all` (and `--affected`) deletes in reverse dependency order, like `delete`
  (`pkg/component/aws/cloudformation/executor_bulk.go`).
- `atmos list sources` includes `aws/cloudformation` components and skips abstract components, the
  same way `atmos aws cloudformation source list` does (`cmd/list/sources.go`).
- `atmos aws cloudformation source list` and `source describe` render Go templates in source
  fields, and `source list` skips abstract components (`pkg/provisioner/source/cmd`).
- `stackset create` and `stackset update` package templates larger than 51,200 bytes to the
  configured S3 packaging target and send a `TemplateURL`, the same way stack changesets do
  (`pkg/component/aws/cloudformation/stackset_packaging.go`).
- YAML functions that need authentication or other components (such as
  `!aws.cloudformation.output` and `!terraform.output`) are rejected in `metadata.tags` and
  `metadata.labels` instead of being evaluated, except when `describe.settings.eager_evaluation`
  is `true`, in which case Atmos skips this validation and evaluates the selectors like other
  values. The check missed function values that carry YAML
  source-position information (`pkg/tags/selector.go`).
- `backend delete` checks `--force` before authenticating; the `--force` help states that it is
  required and that there is no prompt. The `backend create` help describes the prompt before
  defaults are reapplied to an existing bucket.
- Backend dry runs render Go templates in the target configuration, so the printed bucket name is
  the real name. YAML functions and template functions that read live data (`atmos.Component`,
  `atmos.Store`) are not evaluated in a dry run, which makes no network calls.
- `backend describe` documentation states that a missing bucket is reported with exit code 0.
- `validate component` finds components of every native type: `terraform`, `helmfile`, `packer`,
  `helm`, `kubernetes`, and `aws/cloudformation` (`internal/exec/validate_component.go`).
- Help and docs for `diff`, `plan`, `apply`, and `changeset execute` no longer say a changeset may
  be reused; each run creates a new one.
- `describe affected` reports a component as affected when its `timeout` changes
  (`internal/exec/describe_affected_components.go`).
- `render --all` separates templates: `---` between YAML templates, a newline between consecutive
  JSON templates (`pkg/component/aws/cloudformation/render_stream.go`).
- `logs --chart` prefixes rows with the stack name only when events span more than one stack.
- Dry-run target authentication fails when `auth.identity` names an identity that is not defined
  (`pkg/auth/target_validate.go`).
- Stack manifest schema (both copies under `pkg/datafetcher/schema/` and the test fixture copy
  under `tests/fixtures/schemas/`):
  - CloudFormation `tags` accepts number and boolean values and YAML functions such as `!labels`
    and `!include`.
  - CloudFormation `timeout` (stack root, `aws/cloudformation` defaults, component, and settings
    locations) must be a positive duration in Atmos duration syntax; Go templates and YAML
    functions are still accepted and checked after evaluation.
  - `source.uri` and `provision.targets.<name>.kind` are no longer required in a single manifest,
    so a partial override need not repeat them. The merged configuration is still validated at
    runtime: a source without `uri` is treated as no source, and a target without a `kind` fails
    with a clear error when it is used.
- Documentation: removing `stack_policy` does not remove the policy already on a stack (with an
  allow-all example), `output --flatten` has no effect on CloudFormation Outputs, and the StackSet
  packaging behavior is described.
- Help screengrab casts regenerated for the changed commands.

## Validation

- Reproduced each code issue with a scratch project and a binary built from `main` before the
  change, then re-ran the same commands with a binary built from this change (`list sources`,
  `validate component`, `aws cloudformation source list`, `list components` with an output
  function in `metadata.tags`, and `validate stacks` with zero, negative, unparsable, and valid
  timeouts, `tags: !labels`, scalar tag values, and partial source and target overrides).
- Ran `validate stacks` with both binaries in every fixture and example project that configures
  CloudFormation, sources, targets, or timeouts (131 projects): no verdict changed.
- New and updated unit tests in `pkg/component/aws/cloudformation`, `pkg/auth`, `pkg/tags`,
  `internal/exec`, `cmd/list`, `cmd/aws/cloudformation/backend`, `pkg/provisioner/source/cmd`, and
  `pkg/datafetcher`. The new schema tests were confirmed to fail against the previous schema copies.
- `go test` with coverage on the changed packages and their direct importers: all pass, and the
  changed and added non-test Go lines are fully covered.
- `go build ./...`, `go vet`, and `gofumpt -l` on the changed packages and files. `golangci-lint`
  was not run.

## Follow-ups

Existing gaps, not changed here:

- `describe affected` does not compare the CloudFormation `region` field.
- The `stack-config` schema copy does not model `source` on Terraform components.
