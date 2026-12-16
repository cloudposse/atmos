# Fix: Helm, Kubernetes, and Helmfile component consistency fixes

**Date:** 2026-12-14

## Summary

A set of fixes for native Helm, native Kubernetes, and Helmfile components:

- Configuration defaults, schemas, and environment variables now match how the components actually behave.
- Validation now catches configuration that every command would otherwise reject at runtime.
- Bulk and render output behave predictably.
- Component paths resolve the same way in every command.

Default changes are gated by the configuration edition.

## Context

- With `components.helm`, `components.kubernetes`, or `components.helmfile` left out of `atmos.yaml`, components
  resolved at the project root instead of `components/<type>`. The documentation says `components/<type>`.
- Stack schemas rejected valid stack configuration:
  - `values: null`
  - type-level `helm.create_namespace`
  - type-level `kubernetes.command`, `dependencies`, `provision`, and similar keys
  - component-level `kubernetes` overrides
- Stack schemas also accepted keys that have no effect, such as `helmfile.overrides.providers`.
- Several runtime checks ran only when a command executed:
  - Helm `release.wait.jobs` without a waiting strategy
  - `components.kubernetes.provider`
  - a missing Helmfile component directory, plus Helmfile validation policies on `--dry-run`
- Root-level `hooks:` and `helmfile.hooks:` never reached Helmfile components.
- Path-based component resolution picked the first matching component type, not the most specific one, when base paths are nested.
- `describe affected` resolved Helm `values_files` differently from the Helm runtime, so changes to some values files were missed.

## Changes

- **Component base path defaults.**
  - `pkg/config/load.go` and `pkg/config/default.go` now default `components.helmfile.base_path`, `components.helm.base_path`, and `components.kubernetes.base_path` to `components/helmfile`, `components/helm`, and `components/kubernetes`.
  - The change is gated by `KindValue` entries dated `2026-12-14` in `pkg/edition/journal.yaml`. Earlier `edition:` pins keep the project root for Helm and Kubernetes. For Helmfile they leave `base_path` empty when `atmos.yaml` exists, so Helmfile commands require an explicit `base_path`; with no `atmos.yaml` the built-in `components/helmfile` default is kept. The defaults snapshot is regenerated.
- **Helmfile honors `provision.default`.**
  - `internal/exec/helmfile_checks.go` (`selectHelmfileTarget`) applies the stack's default provision target to `apply`, `sync`, and `deploy` when no `--target` is given.
  - This is behind the `components.helmfile.provision_default_target` `KindBehavior` entry dated `2026-12-14`. An explicit `--target` works for every subcommand.
- **Helmfile `--dry-run` checks.**
  - `checkHelmfilePreviewComponent` now reports a missing component directory (unless the component has a `source`).
  - It also runs the component's validation policies, matching a real run.
- **Helmfile hooks.** `internal/exec/stack_processor_process_stacks.go` merges root-level `hooks:` with `helmfile.hooks:` and passes the result to Helmfile components, as it already did for Terraform, Kubernetes, and Helm. A non-map `helmfile.hooks` is rejected with `ErrInvalidHooksSection`.
  - This is behind the `components.helmfile.inherit_hooks` `KindBehavior` entry dated `2026-12-16` (`resolveGlobalAndHelmfileHooks` in `internal/exec/stack_processor_helmfile_hooks.go`). Earlier `edition:` pins keep only the hooks declared on the component, so a root-level hook with a Helmfile event does not start running on upgrade.
- **Type-level `helm.render`.** Added to the lifecycle keys a stack-level `helm:` section applies to every Helm component.
- **Schemas** (`pkg/datafetcher/schema/atmos/manifest/1.0.json`, `pkg/datafetcher/schema/stacks/stack-config/1.0.json`, and the same changes in the test fixture copy `tests/fixtures/schemas/atmos/atmos-manifest/1.0/atmos-manifest.json`):
  - Helm `values` accepts `null`.
  - Type-level `helm.create_namespace` is accepted.
  - Type-level `kubernetes` accepts `command`, `dependencies`, `source`, `provision`, `validate`, and (stack config) `auth`.
  - Kubernetes components accept `overrides` through a new `kubernetes_overrides` definition.
  - `helmfile.overrides` uses a new `helmfile_overrides` definition that rejects Terraform-only keys such as `providers`.
  - The Helm plugin example version is now a real version.
- **Unused Helm plugin settings.** Removed the `plugins` fields from `components.helm` and `components.helmfile` in `atmos.yaml` (`pkg/schema/schema.go`), which nothing read, and regenerated `pkg/datafetcher/schema/atmos/config/1.0.json`.
- **Kubernetes provider is validated at load.**
  - `validateKubernetesProvider` in `pkg/config/load.go` rejects any `components.kubernetes.provider` other than `kubectl` or `kustomize` with the new `ErrInvalidKubernetesProvider`.
  - The atmos config schema now lists the allowed values.
- **Helmfile cluster name environment variables.** `ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME` and `ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME_TEMPLATE` are now bound (`pkg/config/environment.go`).
- **`describe component` paths.** `component_info.component_path` is now set for Kubernetes and Helm components (`constructNativeComponentWorkingDir` in `internal/exec/path_utils.go`).
- **Render output.**
  - `--output` together with `--output-dir` now fails with a mutually-exclusive error for `helm` and `kubernetes` render, instead of silently dropping one.
  - Manifests written to stdout start with a `---` document separator, so output from several components concatenates into valid multi-document YAML (`pkg/component/kubernetes/render.go`, `pkg/manifest/render.go`).
- **Kubernetes bulk delete order.** `kubernetes delete --all`/`--affected` now runs in reverse dependency order (`pkg/component/kubernetes/executor_bulk.go`), and the help text of `helm` and `kubernetes` delete says so.
- **Abstract components.** `helm apply` and `kubernetes apply` refuse a component with `metadata.type: abstract` (`ErrAbstractComponentCantBeProvisioned`). Read-only operations still work.
- **Kustomization files under `provider: kubectl`.** Atmos warns and suggests `provider: kustomize` when a manifest directory contains a kustomization file (`pkg/component/kubernetes/manifest.go`).
- **Helm release policy in `validate stacks`.**
  - The Helm provider's `ValidateComponent` now also decodes the `release` lifecycle policy. For example, `release.wait.jobs: true` without a `watcher` or `legacy` strategy fails.
  - `validate stacks` runs the registered Helm and Kubernetes provider checks on every merged component (`internal/exec/validate_stacks_components.go`).
  - It skips abstract components and components whose checked fields still hold Go templates or YAML functions.
  - The unchanged schema download helpers of `validate stacks` moved to `internal/exec/validate_stacks_schema_source.go` to keep `validate_stacks.go` small.
- **Nested component base paths.** `ExtractComponentInfoFromPath` (`pkg/utils/component_reverse_path_utils.go`) now picks the matching component type with the deepest base path (selection is inline; no new helper). For example, `components/helmfile/app` resolves to Helmfile even when the Terraform base path is `components` or `.`. A path that is exactly one type's base directory can still resolve as a component of another type.
- **Shared Helm values file resolution.** New package `pkg/helm/valuesfile` (`Resolve`) holds the rules Helm uses to find local charts and values files. The Helm runtime and `describe affected` (`helmValuesFileChanged`) both call it, so a values file referenced relative to the current directory is now watched correctly.
- **Legacy `aws eks update-kubeconfig` with `--stack`.** The CLI configuration is now loaded before resolving the component, instead of using an empty configuration (`internal/exec/aws_eks_update_kubeconfig.go`).
- **Documentation:**
  - base path defaults and edition notes
  - Helmfile `kubeconfig_path` behavior with and without `use_eks`
  - `--target` on Helmfile
  - GKE-only scope of `require_identity`
  - local chart and CWD resolution
  - the kustomization warning
  - the new environment variables
  - hook scopes
  - `validate stacks` component checks
  - abstract apply guard
  - `describe component` `component_info`
  - reverse delete order

## Validation

- `go build ./...` passed.
- `gofumpt -l` on all changed and new Go files reported nothing.
- `go vet` passed on every touched package.
- New tests were run red before the fix and green after, among them:
  - `TestLoadConfigComponentBasePathDefaults`, `TestLoadConfigKubernetesProvider`
  - `TestProcessEnvVars_HelmfileClusterName`
  - `TestHelmKubernetesHelmfileSectionSchemas`
  - `TestProcessStackConfig_HelmfileInheritsGlobalAndTypeHooks`, `TestProcessStackConfig_HelmfileHooksInvalidType`, `TestProcessStackConfig_HelmfileHookInheritanceEditionGate`
  - `TestExtractComponentInfoFromPath_NestedBasePaths`
  - `TestValidateStacksRejectsHelmWaitJobsWithoutWaitStrategy`
  - `TestProcessHelmComponentsIndexed_ValuesFilesResolvedLikeRuntime`
  - `TestExecuteBulkDeleteRunsInReverseDependencyOrder`
  - `TestResolveRenderOptionsRejectsOutputAndOutputDirFlags`
  - `TestRenderObjectsStdoutStreamsConcatenateAsMultiDocumentYAML`
  - `TestExecuteRefusesToApplyAbstractComponent`
  - `TestDescribeComponentReportsNativeComponentPath`
  - `TestExecuteAwsEksUpdateKubeconfig_ExplicitStackLoadsConfig`
  - `TestExecuteHelmfile_DryRunRejectsMissingComponentDirectory`
- Negative-path tests cover:
  - earlier edition pins
  - explicit values
  - hooks from other component types
  - valid release policies
  - component-relative values files
  - non-nested base paths

## Follow-ups

- Set the real pull request URL (and, if needed, the release date) on the new `pkg/edition/journal.yaml` entries before merging.
- Regenerate the help recordings whose text changed. The `--all` and `--affected` flag descriptions now say "reverse dependency order" for:
  - `atmos kubernetes delete --help` (alias `destroy`), recorded in `atmos-kubernetes-delete--help.cast`;
  - `atmos helm delete --help` (alias `destroy`), which has no recording yet.
