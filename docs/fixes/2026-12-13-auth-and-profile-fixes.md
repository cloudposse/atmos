# Fix: Auth validation, kubeconfig integrations, component auth sections and `--profile` parsing

**Date:** 2026-12-13

## Summary

A set of fixes to Atmos Auth and global flag parsing:

- `atmos auth validate` now reports identities without a required `via`, identities of the wrong kind on an
  `aws/saml` provider, and integrations with a missing kind or missing required `spec` fields.
- `atmos aws eks update-kubeconfig --integration` and `atmos azure aks update-kubeconfig --integration` run only
  integrations of their own kind, and their direct (`--identity`) paths honor the `KUBECONFIG` and
  `ATMOS_KUBECONFIG` environment variables bound to `--kubeconfig`.
- `atmos auth console` accepts identities that use the `azure/interactive` provider.
- The `auth` section of `describe component` includes the `atmos.yaml` auth config for every component type,
  and no longer shows the realm Atmos derives from the `atmos.yaml` path.
- `atmos --profile <name> <command>` works when the profile is named like a root command (for example `ci`).
- Documentation for the default auth realm, `auth.logs.file`, and the `auth shell` / `auth user` help text now
  matches the implementation.

## Context

- `auth validate` only checked `via` when one was present, so an `aws/assume-role` identity without `via` passed
  validation and failed at login with "identity has no via configuration". The documented rule that an
  `aws/saml` provider must be followed by an `aws/assume-role` identity was not checked at all, and
  `auth.integrations` entries were never validated, so an `azure/aks` integration without
  `spec.cluster.resource_group` passed and failed only when it ran.
- `update-kubeconfig --integration <name>` checked the integration kind only with `--dry-run`. Without it, any
  integration ran, so naming an `aws/ecr` integration performed an ECR login. The direct path read
  `--kubeconfig` from the raw flag, so the documented environment bindings applied only to `--integration`.
- `getConsoleProvider` listed every Azure provider kind except `azure/interactive`, the recommended human flow.
- The stack processor merged the `atmos.yaml` auth config into the component `auth` section only for Terraform
  components; other types showed stack-level identities only. Runtime authentication was not affected (it
  merges `atmos.yaml` auth for every type). The merged section also carried the path-derived realm, which
  `describe component` showed as a machine-specific hash and which, written into a Terraform component's auth
  section, was then read back as an explicitly configured realm when the component ran.
- The value preprocessor for optional-value flags never folds a root command name into a preceding flag
  (`--pager terraform plan` keeps `terraform` as the command). That made `--profile ci terraform plan` resolve
  the `ci` command group and fail with "Unknown command `terraform` for `atmos ci`".
- The docs described the default realm as empty (no isolation), but `pkg/config` derives a realm from the
  `atmos.yaml` directory path. `auth.logs.file` was documented as a separate auth log file, but nothing writes
  to it; auth logs go to the main Atmos log destination.

## Changes

- `pkg/auth/validation/validator.go`: identities without `via` must be a standalone kind
  (`types.IsStandaloneIdentityKind`, the same rule login uses); identities with `via.provider` pointing at an
  `aws/saml` provider must be `aws/assume-role`; every integration is checked for a registered kind and built
  with its constructor, which validates the kind's required `spec` fields without side effects. Unknown
  identity kinds are reported before `via` problems.
- `pkg/auth/integrations/kind.go`: new `RequireKind` helper and `ErrIntegrationWrongKind` sentinel.
  `cmd/aws/eks` and `cmd/azure/aks` call it before executing `--integration` (and the EKS dry run uses it too).
- `cmd/aws/eks/update_kubeconfig.go`, `cmd/azure/aks/update_kubeconfig.go`: the direct path reads `--kubeconfig`
  through Viper, like the integration path, so `ATMOS_KUBECONFIG` / `KUBECONFIG` apply. The AWS CLI path of
  `aws eks update-kubeconfig` is unchanged (it passes only an explicit `--kubeconfig`); its docs now say so.
- `cmd/auth/console.go`: `azure/interactive` uses the Azure portal URL generator.
- `pkg/auth/component_auth_section.go` (`GlobalAuthSectionForComponents`): builds the `atmos.yaml` auth map for
  the stack processor and drops a realm that was not configured explicitly.
  `internal/exec/stack_processor_merge.go` runs the `atmos.yaml` auth merge for every component type.
- `pkg/flags/preprocess/nooptdefval.go`, `pkg/flags/registry.go`, `cmd/root.go`: new `WithCommandValueMatcher`
  option. Before the command, a root command name after an optional-value flag is the flag's value when the
  next token is another root command that the first one (a non-runnable command group) has no subcommand for.
- `cmd/auth/shell.go`, `cmd/auth/user/user.go`: help text says which AWS variables `auth shell` sets (keys are not
  exported) and that `auth user` stores credentials in the configured keyring backend.
- Docs: `website/docs/stacks/auth.mdx` (path-derived default realm and storage paths),
  `website/docs/cli/configuration/auth/logs.mdx` (`file` is not used; auth logs follow `logs.file`),
  `website/docs/cli/commands/auth/auth-validate.mdx` (what is checked),
  `website/docs/cli/configuration/auth/providers.mdx` (SAML rule is validated),
  `website/docs/cli/commands/aws/eks/update-kubeconfig.mdx` and
  `website/docs/cli/commands/azure/aks/update-kubeconfig.mdx` (kind check, environment bindings).
  `pkg/auth/realm/realm.go`, `pkg/schema/schema_auth.go` and `docs/prd/auth-realm-architecture.md` now describe
  the derived realm instead of an empty or required one.

## Validation

- `go build ./...`
- `go test -short ./internal/exec/` and `go test -short ./cmd/` (full packages)
- `go test ./tests -run TestCLICommands`: only `atmos_auth_merging` changed (the derived realm is no longer in
  the component `auth` section); its snapshot was regenerated with `-regenerate-snapshots`. The two
  `atmos terraform -version/-help passthrough` cases failed locally because of the local `tfenv` setup, unrelated
  to this change.
- `go test -short ./pkg/flags/... ./pkg/auth/ ./pkg/auth/validation/ ./pkg/auth/integrations/... ./pkg/auth/realm/ ./cmd/auth/... ./cmd/aws/... ./cmd/azure/... ./errors/ ./pkg/schema/`
- New tests: `TestValidateAuthConfig_IdentityRequiresVia`, `TestValidateAuthConfig_SAMLProviderRequiresAssumeRole`,
  `TestValidateAuthConfig_Integrations`, `TestRequireKind`,
  `TestExecuteEKSUpdateKubeconfigViaIntegration_RejectsOtherKinds`,
  `TestUpdateKubeconfig_DirectPathHonorsKubeconfigEnv`, `TestUpdateKubeconfig_DirectPathFlagBeatsKubeconfigEnv`,
  `TestExecuteAKSUpdateKubeconfigViaIntegration_RejectsOtherKinds`,
  `TestUpdateKubeconfigCmd_RunE_DirectBranchHonorsKubeconfigEnv`, the `Azure interactive provider` case of the
  console provider test, `TestGlobalAuthSectionForComponents`,
  `TestMergeComponentConfigurations_GlobalAuthForEveryComponentType`, `TestMergeComponentConfigurations_NoGlobalAuth`,
  `TestNoOptDefValPreprocessor_WithCommandValueMatcher`, `TestPreprocessNoOptDefValFlags_ProfileNamedLikeCommand`,
  `TestRootCommandNameIsFlagValue`.
- Reproduced `atmos --profile ci version` failing with "Unknown command `version` for `atmos ci`" on a build of
  the base branch before the fix.

## Follow-ups

None.
