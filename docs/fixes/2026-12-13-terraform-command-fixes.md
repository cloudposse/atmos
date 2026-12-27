# Fix: Terraform `clean`, `generate varfile`, `describe stacks` workspace, `migrate list` and overrides schema

**Date:** 2026-12-13

## Summary

A set of Terraform command fixes: `terraform clean` without a component now removes planfiles, removes
`backend.tf.json` when the project generates it, and honors `--skip-lock-file`, as the single-component path
does (files a component declares in its `generate` section are still removed only by a single-component
clean), `terraform generate varfile` honors `--dry-run` and resolves path arguments such
as `.` to the stack component, `describe stacks` reports the same Terraform workspace as plan and apply for
derived components, `terraform migrate list` reports the same history key and workspace that `migrate plan`
and `migrate apply` use, and the stack manifest schemas accept `overrides.provision` and `overrides.flags`.
The unused `terraform clean --everything` flag is marked deprecated, and the documented default of
`auto_generate_backend_file` is corrected.

## Context

- `terraform clean` with no component built its own file list: it never included planfiles or
  `backend.tf.json`, and it always deleted `.terraform.lock.hcl` even with `--skip-lock-file`.
- `terraform clean` only logged a file or folder it failed to delete and still exited 0, so callers saw
  success while an artifact (for example a planfile) stayed on disk.
- `terraform clean --everything` was parsed and passed along but never read: local state is already
  part of the default deletion, after the confirmation prompt (the stack's workspace state for a
  component and stack, or the whole `terraform.tfstate.d` directory when no component is given).
- `terraform generate varfile` never passed the inherited `--dry-run` flag to varfile generation, so a dry
  run still wrote the file. Its component argument also skipped the shared path resolver, so `.` inside
  a component folder resolved to the folder name instead of the Atmos component in the stack that uses
  that folder (for example `vpc-dev` with `metadata.component: vpc`).
- `describe stacks` built the Terraform workspace without the component identity (`Context.Component` and
  `Context.BaseComponent`), so a derived component reported the bare stack name while plan and apply select
  `<stack>-<component>`. Anything reading the workspace from `describe stacks` saw the wrong value.
- `terraform migrate list` built the history key from the Atmos component name and the `describe stacks`
  workspace, while `migrate plan` and `migrate apply` use the Terraform component (the last segment of the
  component folder) and the processed workspace. For derived or namespaced components the list showed a
  history key that no migration run reads or writes.
- Stack processing merges `overrides.provision` (all provisioned component types) and `overrides.flags`
  (Terraform), but the overrides definition in the manifest schemas did not list them, so schema
  validation rejected manifests that work.
- The docs listed `auto_generate_backend_file` with default `true`, but that default only applies when Atmos
  runs with no `atmos.yaml`; with an `atmos.yaml` that omits the key, the value is `false`.

## Changes

- `pkg/terraform/clean/clean.go`: the all-components file list now includes `*.planfile`, includes
  `backend.tf.json` when `components.terraform.auto_generate_backend_file` is enabled, and keeps
  `.terraform.lock.hcl` when `--skip-lock-file` is set. Files from a component's `generate` section are not
  in this list: without a component there is no `generate` section to read them from.
- `pkg/terraform/clean/deleter.go`, `pkg/terraform/clean/clean.go`: deletion failures are joined and returned
  (wrapped in `ErrCleanDeletePath`, aliased as `clean.ErrDeletePath`), so the command exits with an error when a collected path is left behind. A
  path that is already gone (removed with a parent folder earlier in the same clean, such as a stack folder
  under `terraform.tfstate.d`) counts as deleted, a path that disappears during the deletion also counts as deleted, a path that cannot be inspected
  is returned as a failure wrapped in `ErrCleanInspectPath` (it used to reach a nil dereference in `DeletePath`), and a collected path that is itself a symbolic link is still not deleted: it is skipped
  with a warning instead of failing the clean.
- `cmd/terraform/clean.go`, `pkg/terraform/clean/clean.go`, `website/docs/cli/commands/terraform/terraform-clean.mdx`:
  `--everything` is documented as deprecated with no effect (behavior unchanged; the flag is still accepted).
  The `--everything` example is removed from the command's usage examples and the `--help` screengrab cast is
  regenerated.
  The docs also list what an all-components clean deletes.
- `pkg/terraform/options.go`, `pkg/component/terraform/generate_varfile.go`, `cmd/terraform/generate/varfile.go`,
  `cmd/terraform/varfile.go`: `VarfileOptions.DryRun` carries the inherited `--dry-run` flag; a dry run
  resolves the component and reports the path without writing the varfile. This applies to
  `terraform generate varfile` and to the deprecated `terraform varfile` and `terraform write varfile`.
- `cmd/terraform/generate/varfile.go`, `cmd/terraform/varfile.go`, `cmd/terraform/shared/execution.go`: a
  path-style component argument is resolved with the same resolver as plan and apply
  (`shared.ResolveComponentArgument`, built on `shared.ResolveComponentPath`) before generation. This applies
  to `terraform generate varfile` and to the deprecated `terraform varfile` and `terraform write varfile`.
- `pkg/component/resolver.go`: a component key that equals the folder name no longer matches when its
  `component` or `metadata.component` points to a different folder (`./vpc` and `vpc/` count as `vpc`).
  A declared folder that is still an unrendered template is kept as a match; it is recognized by the
  component's own `settings.templates.settings.delimiters` (an explicitly empty list selects `{{ }}`), else the
  project's `templates.settings.delimiters`.
- `internal/exec/describe_stacks_workspace.go`, `internal/exec/describe_stacks_component_processor.go`:
  `describe stacks` sets the component identity on the workspace context, so derived components report
  the workspace plan and apply select (including `terraform_workspace_pattern` component tokens).
- `cmd/terraform/migrate/migrate_history.go`, `migrate.go`, `migrate_list.go`: one history builder
  (`tfmigrateHistoryNames`) serves plan, apply and list; the list rebuilds the Terraform component and
  workspace from the described component the same way stack processing does.
- `pkg/datafetcher/schema/atmos/manifest/1.0.json`, `pkg/datafetcher/schema/stacks/stack-config/1.0.json`,
  `tests/fixtures/schemas/atmos/atmos-manifest/1.0/atmos-manifest.json`: the overrides definition accepts
  `provision` in every copy, and `flags` in the copies that define Terraform execution flags.
  `website/docs/stacks/overrides.mdx` documents both.
- `website/docs/cli/configuration/components/terraform.mdx`: `auto_generate_backend_file` documents the real
  default (`false` when `atmos.yaml` omits the key, `true` only without any `atmos.yaml`).
- `website/docs/cli/commands/terraform/terraform-migrate.mdx`, `terraform-migrate-list.mdx`,
  `generate/varfile.mdx`: describe the history key component, path arguments, and `--dry-run`.

## Validation

- Reproduced each code bug with a failing test before the fix: `TestInitializeFilesToClear` (new
  all-components cases), `TestExecuteGenerateVarfile_DryRun`, `TestVarfileCmd_ResolvesCurrentDirectoryToStackComponent`,
  `TestExecuteVarfileGeneration_ResolvesPathArgument` (deprecated handlers),
  `TestVarfileCmd_DryRunDoesNotWriteVarfile`, `TestDescribeStacksWorkspaceMatchesProcessStacks`,
  `TestTfmigrateListRowMatchesPlanHistory`, `TestManifestSchema_OverridesProvision`, `TestManifestSchema_OverridesFlags`.
- `pkg/terraform/clean/deleter_errors_test.go`: a simulated deletion failure is returned (from a collected
  file and from `TF_DATA_DIR`) while other files are still deleted; an already-removed path and a symbolic link
  do not fail the clean; a successful clean returns nil. The existing deleter tests now assert no error.
- `TestFindComponentMatches_TemplatedFolderKeepsDirectKeyMatch` and
  `TestFindComponentMatchesWithDelims_CustomDelimiters`: templated folders match with the default, project and
  component-level delimiters, including an explicitly empty component list that resets to `{{ }}`; `{{ }}` under a custom pair and a plain differing folder are rejected.
- Negative-path tests: plain component names are not path-resolved, a path outside the component folders
  fails without writing, non-derived components keep the stack-name workspace, explicit
  `metadata.terraform_workspace` still wins, invalid `overrides.provision`/`overrides.flags` values are rejected.
- `TestDescribeStacks_NameTemplateWorkspace` and `TestDescribeStacks_NamePatternWorkspace` expected the old
  describe-stacks workspace for a derived component; updated to the value `describe component` reports for
  the same fixtures (`prod-ue2-vpc`, `my-explicit-stack-vpc`, `dev-uw2-vpc`).
- Verified with a built binary that `components.terraform.auto_generate_backend_file` is `false` with a
  minimal `atmos.yaml` and `true` without one.
- `go build ./...`; `go test` for the touched packages and their importers; `go test ./tests -run
  'TestCLICommands/(atmos_stacks_with_relative_paths|secrets-masking_describe_stacks)'` (snapshots unchanged);
  `gofumpt -l` on changed files; `go vet` on changed packages. `golangci-lint` was not run locally; CI lint is
  the first lint pass for this change.

## Follow-ups

None.
