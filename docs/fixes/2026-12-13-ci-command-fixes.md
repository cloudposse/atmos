# Fix: CI, affected, and list command correctness fixes

**Date:** 2026-12-13

## Summary

A set of fixes across `describe affected`, `list affected`, `list instances`, the CI hooks, and
`atmos ci validate`. Affected detection now sees changes to local Terraform modules outside the
components base path and works against repositories without a Git remote. `list affected` accepts the
same `--columns` forms as the other list commands, glob-matches `--stack`, rejects `--repo-path` with
Git comparison flags, and only offers the formats it renders. A planfile that cannot be stored now
fails `terraform plan`, the documented plan output variables are written, the matrix of
`list instances` leaves out components that are never deployed, and several configuration values are
honored or validated as documented.

## Context

- The indexed affected-detection path matched module patterns only against changed files under the
  Terraform components base path, so a module referenced as `../../modules/label` never matched.
- `GetRepoInfo` returned an empty `RepoInfo` (including the local worktree path) for a repository
  without remotes, so `describe affected --repo-path` against such a target compared the wrong trees and
  reported nothing.
- `list affected` had its own column parser that only accepted `Name={{ template }}`, matched
  `--stack` exactly while its help promised a glob, did not apply the `--repo-path` conflict rule of
  `describe affected`, and shared a `--format` flag whose help listed `tree` and `matrix`.
- The terraform CI plugin treats a planfile upload failure as fatal, but `ci.Execute` and the
  terraform command downgraded every hook error except an invalid API URL to a warning.
- The CI docs list `has_additions`, `has_destructions`, `plan_summary`, and `artifact_key` as plan
  outputs, but the plugin did not write them.
- Priority planfile store selection treated an `aws/s3` store whose `identity` is a generic `ambient`
  identity as unavailable, although the docs present `ambient` as an AWS-capable store identity.
- actionlint only discovers `.github/actionlint.yaml` inside a Git checkout.
- An unknown `ci.comments.behavior` was only reported as a warning when a comment was posted.
- `--upload-status` required an explicit `settings.pro.enabled: true`, while the docs and the
  instance inventory treat a present `settings.pro` block as enabled.

## Changes

- `internal/exec/describe_affected_utils_optimized.go`: `areTerraformComponentModulesChangedIndexed`
  matches module patterns against all changed files, so local modules outside the Terraform base path
  mark the component affected.
- `pkg/list/column/spec.go` (new): shared `ParseSpec`/`ParseSpecs` for `--columns` (simple field names
  and `Name=template`, with bare field values wrapped in a template; an empty name is rejected).
  `cmd/list` and `list affected` both use it. Field segments accept Unicode letters. `list affected` keeps
  a bare word that is not an affected field as literal text (`Reason=manual` renders `manual`) through
  `ParseSpecsForFields`.
- `cmd/list/affected_flags.go` (new): `list affected` has its own `--format` flag with `table`, `json`,
  `yaml`, `csv`, and `tsv` in its help and shell completion.
- `pkg/list/list_affected_scope.go` (new): `list affected --stack` accepts a glob; a glob computes all
  stacks, keeps the matching affected components, and prunes dependents in non-matching stacks. An
  invalid pattern is an `ErrInvalidFlag` error. `--repo-path` combined with `--ref`, `--sha`,
  `--ssh-key`, or `--ssh-key-password` returns `ErrRepoPathConflict` before any work is done.
- `cmd/markdown/atmos_describe_affected_usage.md`: the usage examples use `--base` instead of the
  deprecated, hidden `--ref`/`--sha`.
- `pkg/git/git.go`: `GetRepoInfo` always sets `LocalRepoPath`, `LocalWorktree`, and
  `LocalWorktreePath`; only the remote fields stay empty when there is no remote.
- `pkg/ci/executor.go`: new `IsFatalHookError` (invalid API URL or `ErrPlanfileUploadFailed`);
  `ci.Execute` returns such errors. `cmd/terraform/utils.go` fails the single-component plan and the
  per-node graph run on them; the aggregate path already returned hook errors.
- `pkg/ci/plugins/terraform/plan_outputs.go` (new): plan runs write `has_additions` and
  `has_destructions` (replacements count toward both), `plan_summary` (the plan summary line), and
  `artifact_key` (when planfile storage is configured and a key can be built).
- `pkg/list/extract/matrix.go`: `list instances --format=matrix` skips abstract components and
  components with `metadata.enabled: false`.
- `pkg/ci/planfile_availability.go`: during priority selection, an `aws/s3` store whose `identity` is
  a generic `ambient` identity is available when the default AWS credential chain resolves.
- `pkg/ci/validate/githubactions/actionlint.go`: passes `.github/actionlint.yaml` or
  `.github/actionlint.yml` under the validated root to actionlint explicitly when no config file was
  requested, so the configuration also applies outside a Git checkout.
- `pkg/schema/ci_comments.go` (new), `pkg/config/load.go`, `pkg/schema/schema.go`: an unknown
  `ci.comments.behavior` fails configuration loading with `ErrInvalidCICommentsBehavior`, and the JSON
  schema lists the allowed values.
- `pkg/pro/settings.go` (new), `internal/exec/pro.go`, `pkg/list/list_instances.go`: `--upload-status`
  uses the same `settings.pro` rule as the instance inventory (present block is enabled unless
  `enabled: false`), gated by the `pro.upload_status.block_enabled` edition behavior so pinned
  projects keep requiring `enabled: true`.
- Docs: `list affected`, `list instances`, CI output variables, CI comments, planfile storage store
  identity, and `settings.pro.enabled`.

- Help screengrab casts regenerated for `atmos list affected` and `atmos describe affected`, and
  the `describe affected` usage examples re-indented.

## Validation

- `go build ./...`.
- `go test` for `./pkg/list/...`, `./pkg/ci/...`, `./pkg/git/`, `./pkg/pro/`, `./pkg/schema/`,
  `./pkg/config/...`, `./pkg/edition/...`, `./pkg/component/terraform/`, `./cmd/list/`,
  `./cmd/terraform/...`, and `./internal/exec/`.
- `go test ./tests -run 'TestDescribeAffectedGreenfieldBase|TestDescribeAffectedInclude|TestDescribeAffectedSelectors'`.
- New tests were run against the unfixed code first where practical (module outside base path,
  `GetRepoInfo` without remotes, matrix filtering, generic ambient availability, actionlint config
  outside a Git checkout) and failed before the fix.
- `go generate ./pkg/config/schema` and the schema drift test.
- `gofumpt -l` and `go vet` on the changed packages.
- `golangci-lint` was not run in this environment.

## Follow-ups

- Re-date the `pro.upload_status.block_enabled` journal entry to the merge date if the pull request
  merges after 2026-12-14.
