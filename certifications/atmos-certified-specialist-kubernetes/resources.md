# Resources

Study links for the Atmos Certified Specialist - Kubernetes (ACS-K8S-001), organized by exam domain in the same order
as the exam guide. Each domain lists the atmos.tools docs pages first, then runnable examples from the Atmos
repository, then the GitHub sources behind the behavior. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It
assumes the Associate material plus Kubernetes and Helm basics, so the links here go deeper: the `helmfile`, `helm` and
`kubernetes` component types, Helmfile varfiles and EKS settings, native Helm values and release lifecycle, manifest
rendering and GitOps delivery, cluster access on EKS, AKS and GKE, and the offline commands that show what will reach a
cluster. Native Helm and native Kubernetes are marked experimental in this version. When a docs page and your own
`atmos` run disagree, trust the run and check the source; the study notes describe the binary's behavior.

## General

Refresh the Associate material first, then use the three component pages and the three command references as the
backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Atmos Certified Specialist - CI/CD & Automation resources](/certifications/atmos-certified-specialist-cicd-automation/resources) -
  optional background on affected detection, native CI and hooks that Kubernetes pipelines build on.
- [Atmos Certified Specialist - Security & Identity resources](/certifications/atmos-certified-specialist-security-identity/resources) -
  optional background on Atmos Auth providers, identities and secrets.
- [Components overview](/components/components-overview) - every component type Atmos supports and how they share the
  stack model.
- [Stack component types](/stacks/components) - the stack sections of each component type.
- [helm usage](/cli/commands/helm/usage) - the native Helm command family.
- [kubernetes usage](/cli/commands/kubernetes/usage) - the native Kubernetes command family.
- [helmfile usage](/cli/commands/helmfile/usage) - the Helmfile integration.
- [EKS kubeconfig authentication](/tutorials/eks-kubeconfig-authentication) - the end-to-end guide to cluster
  integrations, kubeconfig management and tokens.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.
- [Environment variables](/cli/environment-variables) - every `ATMOS_*` variable, including the Helmfile and Auth ones.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - condensed, task-focused references for each Atmos subsystem.
- [atmos-helm skill](/ai/skills/atmos-helm), [atmos-helmfile skill](/ai/skills/atmos-helmfile) and
  [atmos-kubernetes skill](/ai/skills/atmos-kubernetes) - condensed references for the three component types.

## 1. Kubernetes components in stacks

### Docs

- [Helmfile components](/components/helmfile) - what a Helmfile component is, when to keep it, and the helm-diff
  plugin requirement.
- [Helm components](/components/helm) - native Helm components and how they relate to Helmfile.
- [Kubernetes components](/components/kubernetes) - raw manifests and Kustomize overlays as components.
- [Helmfile configuration](/cli/configuration/components/helmfile) - `components.helmfile` in `atmos.yaml`: command,
  base path, EKS settings.
- [Helm configuration](/cli/configuration/components/helm) - `components.helm`: base path, `auto_generate_files` and
  global repositories; why release policy belongs in stacks.
- [Kubernetes configuration](/cli/configuration/components/kubernetes) - `components.kubernetes`: base path, default
  provider and `auto_generate_files`.
- [Profiles](/cli/configuration/profiles) - switching `atmos.yaml` settings such as chart repositories per environment.
- [Global environment variables](/cli/configuration/env) - the `atmos.yaml` `env` section as the lowest `env` layer.
- [Helmfile stack configuration](/stacks/components/helmfile) - sections, type-level defaults and values handling for
  Helmfile components.
- [Helm stack configuration](/stacks/components/helm) - chart fields, values, type-level defaults and overrides, plugins
  and release lifecycle.
- [Kubernetes stack configuration](/stacks/components/kubernetes) - providers, paths, manifests, render output,
  delivery targets, auth, CI summaries, hooks and bulk runs.
- [Global (stack-wide) metadata](/stacks/components/component-metadata#global-stack-wide-metadata) - the allowlisted
  root-level `metadata` fields and their precedence.
- [List merge strategy](/cli/configuration/settings#list-merge-strategy) - why `paths`, `plugins` and `repositories`
  lists replace by default.
- [`!unset`](/functions/yaml/unset) - removing an inherited key, compared with setting it to `null`.
- [Generate](/stacks/generate) - the `generate` section that `auto_generate_files` writes.
- [Hooks](/stacks/hooks) - hook kinds, events and scoping.
- [Component dependencies](/stacks/dependencies/components) - `dependencies.components` ordering for `--all` and
  `--affected` runs.
- [describe affected](/cli/commands/describe/affected) - the change detection behind `--affected`.
- [Native CI](/ci) - `ci.enabled`, job summaries and summary templates.

### Examples

- [helm](/examples/helm) - a native Helm component with a local chart that needs no credentials.
- [kubernetes](/examples/kubernetes) - kubernetes components with `provider: kubectl` against a local k3s emulator.
- [kustomize](/examples/kustomize) - kubernetes components with `provider: kustomize`.
- [demo-helmfile](/examples/demo-helmfile) - Helmfile components with stack inheritance against a local k3s emulator.
- [stack-lifecycle](/examples/stack-lifecycle) - a Terraform, Helm and Kubernetes dependency chain run in order.
- [config-profiles](/examples/config-profiles) - profiles that override `atmos.yaml` settings locally and in CI.

### GitHub sources

- [pkg/datafetcher/schema/atmos/manifest/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/atmos/manifest/1.0.json) -
  the stack manifest schema: the accepted component and type-level keys for `helm`, `helmfile` and `kubernetes`.
- [internal/exec/stack_processor_process_stacks.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_process_stacks.go) -
  how root-level and type-level sections reach each component type.
- [internal/exec/stack_processor_merge.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_merge.go) -
  merge order of values, release, plugins, repositories and the Helmfile command.
- [pkg/component/graph.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/graph.go) - selection flags and
  the dependency graph for native bulk runs.
- [pkg/component/kubernetes/executor_bulk.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/executor_bulk.go) -
  `--all` and `--affected` for kubernetes components.
- [pkg/ci/plugins/helm/plugin.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/plugins/helm/plugin.go) and
  [pkg/ci/plugins/kubernetes/plugin.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/plugins/kubernetes/plugin.go) -
  native CI summaries and their template keys.
- [pkg/hooks/events/event.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/events/event.go) - Kubernetes
  hook events and their normalization.

## 2. Helmfile with Atmos

### Docs

- [helmfile usage](/cli/commands/helmfile/usage) - command syntax, path-based resolution, `--global-options`, `--` and
  the flags Atmos consumes.
- [Executable override](/cli/commands/helmfile/usage#executable-override) - `--command` and its compatibility alias.
- [helmfile generate varfile](/cli/commands/helmfile/generate-varfile) - the varfile name, location and `-f`.
- [helmfile template](/cli/commands/helmfile/template) - rendering to stdout or delivering to a provision target.
- [Values handling](/stacks/components/helmfile#values-handling) - how `vars` become `.Values` in `helmfile.yaml`.
- [Cluster name precedence](/cli/configuration/components/helmfile#cluster-name-precedence) - `--cluster-name`,
  `cluster_name`, `cluster_name_template` and the deprecated pattern.
- [AWS authentication precedence](/cli/configuration/components/helmfile#aws-authentication-precedence) - `--identity`
  versus `helm_aws_profile_pattern`.
- [EKS integration](/cli/configuration/components/helmfile#eks-integration) - what Atmos runs before Helmfile when
  `use_eks` is on.
- [Migration from legacy configuration](/cli/configuration/components/helmfile#migration-from-legacy-configuration) -
  moving from the deprecated patterns to templates and identities.
- [helmfile source](/cli/commands/helmfile/source) - just-in-time provisioning, `version`, `included_paths` and `ttl`.
- [source pull](/cli/commands/helmfile/source/pull), [source list](/cli/commands/helmfile/source/list),
  [source describe](/cli/commands/helmfile/source/describe) and
  [source delete](/cli/commands/helmfile/source/delete) - the source subcommands.
- [list sources](/cli/commands/list/sources) - sources of every component type in one table.
- [Passing secrets securely](/stacks/components/helmfile#passing-secrets-securely) - why secrets go in `env` and are
  read with `requiredEnv`.
- [Best practices](/stacks/components/helmfile#best-practices) - the documented Helmfile component practices.
- [Passing secrets to components](/cli/configuration/secrets#passing-secrets-to-components) - how secrets reach each
  component type.
- [`!secret`](/functions/yaml/secret) and [`!terraform.state`](/functions/yaml/terraform.state) - YAML functions that
  Atmos resolves before writing the varfile or the environment.
- [OPA validation](/validation/opa) - policies that run before the varfile is written.
- [helm plugin](/cli/commands/helm/plugin) - plugin spec syntax used by Helmfile `plugins`.

### Examples

- [demo-helmfile](/examples/demo-helmfile) - Helmfile components wired to a local cluster with the `!emulator`
  function.
- [emulator-k8s](/examples/emulator-k8s) - a Helm release through Helmfile against a local k3s emulator with an
  emulator identity.

### GitHub sources

- [internal/exec/helmfile.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/helmfile.go) - the Helmfile
  run: checks, policies, varfile, environment, EKS step, plugins and cleanup.
- [internal/exec/helmfile_preview.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/helmfile_preview.go) -
  `--dry-run` and the command line Atmos builds.
- [internal/exec/helmfile_generate_varfile.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/helmfile_generate_varfile.go) -
  `atmos helmfile generate varfile`.
- [internal/exec/helmfile_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/helmfile_utils.go) -
  the `use_eks` configuration checks.
- [pkg/helmfile/cluster.go](https://github.com/cloudposse/atmos/blob/main/pkg/helmfile/cluster.go) and
  [pkg/helmfile/auth.go](https://github.com/cloudposse/atmos/blob/main/pkg/helmfile/auth.go) - cluster name and AWS
  authentication precedence.
- [pkg/helmfile/template.go](https://github.com/cloudposse/atmos/blob/main/pkg/helmfile/template.go) - `--target`
  delivery for `atmos helmfile template`.
- [cmd/helmfile/helmfile.go](https://github.com/cloudposse/atmos/blob/main/cmd/helmfile/helmfile.go) and
  [cmd/helmfile/apply.go](https://github.com/cloudposse/atmos/blob/main/cmd/helmfile/apply.go) - the Atmos flags and
  the `deploy` alias.
- [pkg/component/resolver.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/resolver.go) - path-based
  component resolution and ambiguous matches.
- [pkg/provisioner/source](https://github.com/cloudposse/atmos/tree/main/pkg/provisioner/source) - source provisioning,
  target directories, `?ref=` handling and the delete guard.

## 3. Helm with Atmos

### Docs

- [helm usage](/cli/commands/helm/usage) - render, preview, install and delete; chart sources; values; provision targets.
- [helm template](/cli/commands/helm/template) - client-side rendering, capabilities and output options.
- [helm diff](/cli/commands/helm/diff) and [helm plan](/cli/commands/helm/plan) - baselines and CRD handling.
- [Diff baselines](/cli/commands/helm/diff#baselines) - `--from-manifest`, `--against` and the deployed release.
- [helm apply](/cli/commands/helm/apply) and [helm deploy](/cli/commands/helm/deploy) - install or upgrade, lifecycle
  flags and provision targets.
- [helm delete](/cli/commands/helm/delete) - uninstall and its own lifecycle flags.
- [helm values](/cli/commands/helm/values) - the offline values view.
- [helm repo list](/cli/commands/helm/repo-list) - repository associations per component.
- [helm plugin](/cli/commands/helm/plugin) - installing Helm CLI plugins and the plugin spec syntax.
- [Chart sources](/cli/commands/helm/usage#chart-sources) - local, repository and OCI references.
- [Helm repositories](/cli/configuration/components/helm#helm-repositories) - global repositories and how they merge
  with component entries.
- [Runtime value overrides](/cli/commands/helm/usage#runtime-value-overrides) - `-f` and the `--set` family, and their
  precedence.
- [Type-level defaults and overrides](/stacks/components/helm#type-level-defaults-and-overrides) - `helm.values` and
  `helm.overrides`.
- [Release lifecycle](/stacks/components/helm#release-lifecycle) - the `release` tree, defaults and merge order.
- [Provision targets](/cli/commands/helm/usage#provision-targets) - delivering rendered charts to a Git deployment
  repository.
- [Provisioning](/stacks/components/provision) - the shared `provision` section.

### Examples

- [helm](/examples/helm) - render, preview and inspect values of a local chart without a cluster.
- [stack-lifecycle](/examples/stack-lifecycle) - a Helm component ordered after Terraform with `dependencies.components`.

### GitHub sources

- [cmd/helm/helm.go](https://github.com/cloudposse/atmos/blob/main/cmd/helm/helm.go) - subcommands, aliases and which
  flags each operation registers.
- [cmd/helm/repo.go](https://github.com/cloudposse/atmos/blob/main/cmd/helm/repo.go) - `atmos helm repo list`.
- [pkg/component/helm/values.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/values.go) - values
  layering, release name, namespace and path resolution.
- [pkg/component/helm/chart.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/chart.go) - chart
  loading, repository isolation, OCI references and dependencies.
- [pkg/component/helm/repository.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/repository.go) -
  repository setup before chart operations.
- [pkg/component/helm/executor.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/executor.go) - which
  operations load the chart, set up repositories and contact the cluster.
- [pkg/component/helm/lifecycle.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/lifecycle.go) -
  release policy defaults, derived wait strategy and failure policies.
- [pkg/component/helm/capabilities.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/capabilities.go) -
  `kube_version` and `api_versions`.
- [pkg/component/helm/provision.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/provision.go) and
  [pkg/provisioner/target/resolve.go](https://github.com/cloudposse/atmos/blob/main/pkg/provisioner/target/resolve.go) -
  target selection and lifecycle with external targets.
- [pkg/helm/plugin](https://github.com/cloudposse/atmos/tree/main/pkg/helm/plugin) - plugin specs, the catalog and the
  managed install directory.
- [internal/exec/describe_affected_components.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected_components.go) -
  `values_files` changes in affected detection.

## 4. Kubernetes manifests and GitOps delivery

### Docs

- [kubernetes usage](/cli/commands/kubernetes/usage) - the command family, providers, auth and bulk runs.
- [kubernetes render](/cli/commands/kubernetes/render) - output to stdout, files and split directories.
- [kubernetes validate](/cli/commands/kubernetes/validate) - offline checks, `--server`, and `validate: false`.
- [Kustomize config objects](/cli/commands/kubernetes/validate#kustomize-config-objects) - the two kinds exempt from
  the name check.
- [kubernetes plan](/cli/commands/kubernetes/plan) and [kubernetes diff](/cli/commands/kubernetes/diff) - server-side
  dry-run comparison.
- [kubernetes apply](/cli/commands/kubernetes/apply) and [kubernetes deploy](/cli/commands/kubernetes/deploy) -
  server-side apply and provision targets.
- [File vs. directory delivery](/cli/commands/kubernetes/deploy#file-vs-directory-delivery-split) - how `split` is
  inferred from the target path.
- [kubernetes delete](/cli/commands/kubernetes/delete) - what delete removes and what it reports.
- [Providers](/stacks/components/kubernetes#providers) and
  [Paths and manifests](/stacks/components/kubernetes#paths-and-manifests) - where objects come from.
- [Render output](/stacks/components/kubernetes#render-output) - `render.output.path` and `split`.
- [Delivery targets](/stacks/components/kubernetes#delivery-targets) - `kind: git` delivery to a deployment repository.
- [Publishing through a pull request](/stacks/components/kubernetes#publishing-through-a-pull-request) - head branches,
  forges and tokens.
- [Generating a Kustomize component for GitOps](/stacks/components/kubernetes#generating-a-kustomize-component-for-gitops) -
  injecting Terraform-derived values into an existing overlay.
- [Git configuration](/cli/configuration/git) - `git.repositories`, the managed deployment repository checkouts.
- [git usage](/cli/commands/git/usage) - inspecting the managed repositories.

### Examples

- [kubernetes](/examples/kubernetes) - render, validate, plan and apply plain manifests on a local cluster.
- [kustomize](/examples/kustomize) - Kustomize overlays built in-process.
- [local-gitops](/examples/local-gitops) - a full GitOps round trip on a laptop: render, push to a Git server emulator,
  Flux applies to k3s.
- [gitops](/examples/gitops) - the managed deployment repository operations behind git delivery.

### GitHub sources

- [cmd/kubernetes/kubernetes.go](https://github.com/cloudposse/atmos/blob/main/cmd/kubernetes/kubernetes.go) -
  subcommands, aliases and flags such as `--target` and the render output flags.
- [pkg/component/kubernetes/manifest.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/manifest.go) -
  loading inline manifests, paths, directory walks and Kustomize roots.
- [pkg/component/kubernetes/render.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/render.go) -
  render output, split file names and flag overrides.
- [pkg/component/kubernetes/validate.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/validate.go) -
  structural checks, the Kustomize exemption and `validate: false`.
- [pkg/component/kubernetes/client.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/client.go) -
  server-side apply, diff, delete and namespace defaulting.
- [pkg/component/kubernetes/diff.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/kubernetes/diff.go) -
  Secret handling in diffs.
- [pkg/provisioner/target/git/git.go](https://github.com/cloudposse/atmos/blob/main/pkg/provisioner/target/git/git.go) -
  git delivery: path checks, split inference, commit and push.
- [pkg/provisioner/target/git/pull_request.go](https://github.com/cloudposse/atmos/blob/main/pkg/provisioner/target/git/pull_request.go) -
  pull request delivery and the default head branch.

## 5. Cluster access (EKS, AKS, GKE)

### Docs

- [aws eks](/cli/commands/aws/eks) - the EKS command group.
- [aws eks update-kubeconfig](/cli/commands/aws/eks/update-kubeconfig) - the legacy and Go SDK modes, overrides and
  `--dry-run`.
- [aws eks token](/cli/commands/aws/eks-token) - how the EKS bearer token is built and which identity it uses.
- [azure aks](/cli/commands/azure/aks) - the AKS command group.
- [azure aks update-kubeconfig](/cli/commands/azure/aks/update-kubeconfig) - integration and identity modes, flags and
  context names.
- [azure aks token](/cli/commands/azure/azure-aks-token) - the AKS exec credential and the server application ID.
- [gcp gke](/cli/commands/gcp/gke) - the `gcp/gke` integration, naming, and the `require_identity` guard.
- [gcp gke token](/cli/commands/gcp/gke/token) - the GKE exec credential and identity selection.
- [Auth configuration](/cli/configuration/auth) - providers, identities and the
  [integrations](/cli/configuration/auth#integrations) section.
- [Stack auth](/stacks/auth) - component-level auth configuration in stack manifests.
- [Kubernetes component auth](/stacks/components/kubernetes#auth) - ambient identities for local clusters and EKS
  integrations.
- [Update modes](/tutorials/eks-kubeconfig-authentication#update-modes),
  [Context names](/tutorials/eks-kubeconfig-authentication#context-names) and
  [File permissions](/tutorials/eks-kubeconfig-authentication#file-permissions) - kubeconfig management details.
- [KUBECONFIG environment variable](/tutorials/eks-kubeconfig-authentication#kubeconfig-environment-variable) - how
  integrations contribute `KUBECONFIG` and `KUBE_CONFIG_PATH`.
- [Auto-provisioning](/tutorials/eks-kubeconfig-authentication#auto-provisioning) and
  [Cleanup](/tutorials/eks-kubeconfig-authentication#cleanup) - when integrations run and what logout removes.
- [auth login](/cli/commands/auth/login), [auth logout](/cli/commands/auth/logout),
  [auth exec](/cli/commands/auth/exec), [auth shell](/cli/commands/auth/shell) and [auth env](/cli/commands/auth/env) -
  the commands that run integrations or expose their environment.

### Examples

- [emulator-k8s](/examples/emulator-k8s) - an identity that exports `KUBECONFIG` for a local cluster with no
  kubeconfig to manage.
- [kubernetes](/examples/kubernetes) - a local cluster reached through an injected `KUBECONFIG`.

### GitHub sources

- [cmd/aws/eks](https://github.com/cloudposse/atmos/tree/main/cmd/aws/eks) - `update-kubeconfig` modes, the SDK path,
  dry run and `atmos aws eks token`.
- [internal/exec/aws_eks_update_kubeconfig.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/aws_eks_update_kubeconfig.go) -
  the legacy `aws` CLI path.
- [cmd/azure/aks](https://github.com/cloudposse/atmos/tree/main/cmd/azure/aks) and
  [cmd/gcp/gke](https://github.com/cloudposse/atmos/tree/main/cmd/gcp/gke) - the AKS and GKE commands.
- [pkg/auth/integrations](https://github.com/cloudposse/atmos/tree/main/pkg/auth/integrations) - the `aws/eks`,
  `azure/aks` and `gcp/gke` integrations.
- [pkg/auth/cloud/kube](https://github.com/cloudposse/atmos/tree/main/pkg/auth/cloud/kube) - kubeconfig writes, update
  modes, permissions, context names and logout cleanup.
- [pkg/auth/cloud/aws/eks.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/cloud/aws/eks.go) - the EKS token
  and the exec entry.
- [pkg/auth/manager_integrations.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/manager_integrations.go) -
  auto-provisioning, explicit runs and per-process de-duplication.
- [pkg/auth/manager_environment.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/manager_environment.go) -
  how `KUBECONFIG` and `KUBE_CONFIG_PATH` are composed.

## 6. Troubleshooting

### Docs

- [describe component](/cli/commands/describe/component) - the merged stack configuration, with provenance.
- [describe config](/cli/commands/describe/config) - the merged `atmos.yaml`, to confirm which settings were honored.
- [helm values](/cli/commands/helm/values), [helm template](/cli/commands/helm/template),
  [kubernetes render](/cli/commands/kubernetes/render) and
  [helmfile generate varfile](/cli/commands/helmfile/generate-varfile) - the offline views of values and manifests.
- [validate stacks](/cli/commands/validate/stacks) - what schema validation of stack manifests catches.
- [auth validate](/cli/commands/auth/validate) - what Auth configuration validation checks.
- [list components](/cli/commands/list/components) - a quick check that a component is where you expect it.
- [Common errors](/troubleshoot/errors) - frequent errors and how to resolve them.
- [Debugging](/troubleshoot/debugging) - tracing configuration, templates and functions before blaming the tool.
- [Troubleshooting EKS access](/tutorials/eks-kubeconfig-authentication#troubleshooting) - expired tokens, missing
  clusters, kubeconfig conflicts and permission errors.

### Examples

- [helm](/examples/helm) and [kustomize](/examples/kustomize) - practice `atmos helm values`, `atmos helm template` and
  `atmos kubernetes render` without a cluster.

### GitHub sources

- [pkg/component/helm/executor.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/helm/executor.go) - the
  missing-chart error and the GKE endpoint guard.
- [pkg/auth/validation/validator.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/validation/validator.go) -
  what `atmos auth validate` checks.
- [pkg/auth/cloud/kube/config.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/cloud/kube/config.go) -
  kubeconfig path expansion, file mode and conflict errors.
- [cmd/root_chdir_kube_exec.go](https://github.com/cloudposse/atmos/blob/main/cmd/root_chdir_kube_exec.go) - the
  tolerated missing `ATMOS_CHDIR` for token commands.
