# Cross-Account Terraform State Reads Abort `atmos describe stacks`

**Date:** 2026-07-28 (narrowed 2026-12-02) **Severity:** High — in a multi-account
repository, an unfiltered `atmos describe stacks` aborts with an S3 `AccessDenied` reading
another account's state bucket
**Issue:** https://github.com/cloudposse/atmos/issues/2566 **PR:**
https://github.com/cloudposse/atmos/pull/2820

______________________________________________________________________

## Scope

The issue names two command families. Only one still fails on `main`:

- **`atmos list stacks` / `list components` / `list instances`: already fixed.** Since
  deferred authentication (#3212), YAML functions in `list` commands are evaluated only
  when an output column needs them, and authentication is deferred per target. Listing a
  repository whose state backends cannot be read succeeds without reading any state. This
  fix does not touch `cmd/list`.
- **`atmos describe stacks`: fixed here.** Resolving values is this command's job, so it
  does read every `!terraform.state` in every stack. A read the backend refuses still exited
  1, even in the default `--error-mode=warn`.

## Symptom

```console
$ atmos describe stacks
Error: failed to read Terraform state for component `global` in stack `dev`
  in YAML function: `!terraform.state global data_bucket_name`
  operation error S3: GetObject, ... StatusCode: 403, api error AccessDenied
```

## Root Cause

`--error-mode=warn` substitutes `(computed)` for a value it cannot resolve, but only for
the failures `isRecoverableInWarnMode` (`internal/exec/yaml_func_terraform_state.go`)
accepts: `ErrTerraformStateNotProvisioned` and `ErrTerraformOutputNotFound`.
`deferred.CanRecover` adds `ErrAuthenticationUnavailable`, but only while deferred
authentication is active, and only for credentials that could not be produced at all. A
backend that answers 403 to valid credentials matched neither, so it aborted the command.

## Per-stack identities

With deferred authentication, a `!terraform.state` read authenticates with the **target**
stack's default identity, not the caller's. When each stack declares its own identity, the
#2566 layout already resolves on `main`: `TestDescribeStacksCrossAccountState_PerStackIdentity`
(`internal/exec/describe_stacks_cross_account_state_test.go`) runs an unfiltered describe
against a fake S3 endpoint that serves each bucket only to its own account's key, and the
cross-account value resolves in both `warn` and `strict` mode.

Degradation is for the remaining case: the current environment cannot read the backend at
all, for example because no identity is declared for that account, or the operator's role
has no access to it.

## Fix

### 1. Backends classify access failures (allow-list)

A new sentinel, `ErrTerraformStateInaccessible`, is attached at the backend read, and only
to failures on an allow-list of conditions that are expected in a multi-account layout:

| Backend | Classified as inaccessible                                                                                                                                                                                                           |
|---------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| S3      | API error code `AccessDenied`/`AccessDeniedException`/`Forbidden`/`AllAccessDisabled`, any HTTP 403 (including a refused `sts:AssumeRole`), anything `autherrors.Normalize` marks `ErrAuthenticationUnavailable` (expired or invalid token, empty static credentials), and a named AWS profile that is not configured on this machine |
| azurerm | HTTP 403 (already `ErrAzurePermissionDenied`)                                                                                                                                                                                      |

Everything else keeps its existing chain and stays fatal in every error mode: throttling,
network errors, a wrong region, an SSE-C mismatch, a corrupt state file
(`ErrProcessTerraformStateFile`), an unsupported `backend_type`, a YQ expression that fails
against retrieved state (`ErrEvaluateTerraformBackendVariable`, returned after the read), and
a credential chain that finds nothing at all (for example "no EC2 IMDS role found", which
the SDK does not model as a typed error). A missing S3 bucket was already treated as "not
provisioned" on `main`.

S3 also stops retrying a classified access failure. The answer cannot change between
attempts, and the 1 s + 2 s + 4 s backoff otherwise added 7 seconds per unreadable stack.
The Azure backend already returned its 403 immediately.

### 2. One policy, edition-gated

`canDegradeValue` (`internal/exec/deferred_templates.go`) still delegates to
`deferred.CanRecover`. The callback it passes, `isRecoverableInWarnMode(atmosConfig, err)`,
now also accepts `ErrTerraformStateInaccessible` when
`edition.BehaviorChanged(atmosConfig.Edition, "yaml_functions.terraform_state.degrade_inaccessible")`
is true. There is no parallel recovery path.

`warn` is the default error mode for `describe stacks`, so this changes what existing runs
do: one that failed now exits 0 with `(computed)` values. The journal entry in
`pkg/edition/journal.yaml` keeps the old behavior for projects pinned before it.
`isRecoverableTerraformError`, which gates the YQ `//` default operator, is unchanged, so a
literal fallback never hides an access failure.

### 3. Static-output sentinel

A `static` remote-state backend that does not declare the requested output is now tagged
`ErrStaticRemoteStateOutputMissing` (still wrapped by `ErrReadTerraformState`). Its outputs
are written in the manifest, so a missing key is a typo, distinct from the recoverable
`ErrTerraformOutputNotFound`.

### 4. Hints

When an unfiltered `describe stacks` fails on an inaccessible backend, which now happens only
under `--error-mode=strict` or with an earlier edition pin, the error carries hints that
apply to that case: run with `--error-mode=warn` (which also overrides a strict `describe.error_mode` in `atmos.yaml`), or move the `edition` pin; narrow with
`--stack` (which limits evaluation but cannot stop a `!terraform.state` reaching another
account); `--skip terraform.state`; or `--process-functions=false`. A scoped run and any
failure that is not an access failure get the error back unchanged.

## Tests

- `pkg/auth/cloud/aws/autherrors/access_test.go`: the AWS allow-list (`IsAccessFailure`) and
  its negative cases. The AWS SDK matching lives there, because `internal/terraform_backend`
  may not import the AWS SDK config package (depguard `provider-agnostic-auth`).
- `internal/terraform_backend/terraform_backend_s3_access_test.go`: tagging and fail-fast.
- `internal/exec/yaml_func_terraform_state_inaccessible_test.go`: the classifier on both
  edition paths, and warn/strict through `ProcessCustomYamlTags*`.
- `internal/exec/describe_stacks_cross_account_state_test.go`: an end-to-end unfiltered
  describe with per-stack identities, an inaccessible account in warn mode, strict mode, an
  earlier edition, and a value the stack merger defers (resolved after the main pass).
- `internal/exec/describe_stacks_yaml_function_hints_test.go` and
  `pkg/component/terraform/state_static_output_test.go`.

## Not covered

`!terraform.output` runs `terraform output` as a subprocess and wraps any failure in
`ErrTerraformOutputFailed`, which also covers a missing binary, HCL errors, and timeouts.
It is not degraded. GCS reads are not classified yet; a 403 there stays fatal.
