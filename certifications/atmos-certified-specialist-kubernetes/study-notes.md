# Study Notes

These notes teach the 22 objectives of the Atmos Certified Specialist - Kubernetes (ACS-K8S-001), domain by domain
and in objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material and Kubernetes
and Helm basics are assumed: when a section needs a basic fact, it gets a one-line reminder and the notes move on to
what a Kubernetes delivery owner must get right - which component type fits, where values and manifests come from and
where they go, what a field does and its default, what a command does and does not do, and the order things run in.
Native Helm (`atmos helm`) and native Kubernetes (`atmos kubernetes`) are marked experimental in this version; the notes
describe their documented behavior. Where a docs page and the binary disagree, these notes describe what the binary
and its source do. Read the linked docs pages for each section, and try the offline checks (`atmos validate stacks`,
`atmos describe component --format json --query ...`, `atmos describe config`, `atmos helm values`,
`atmos kubernetes render`, `atmos kubernetes validate` and `--help=all`) on the [helm](/examples/helm),
[kubernetes](/examples/kubernetes) and [kustomize](/examples/kustomize) examples.

## 1. Kubernetes components in stacks (20%)

### 1.1 Choosing between `helmfile`, `helm` and `kubernetes`

Atmos has three component types that deliver to Kubernetes. They differ in what actually runs:

| Type | What runs | Binary needed | Where the workload is described |
|---|---|---|---|
| `helmfile` | The external `helmfile` executable (`components.helmfile.command`, default `helmfile`); Atmos passes the subcommand, arguments and native flags through | `helmfile` (and `helm`, which Helmfile calls) | `helmfile.yaml` in the component folder; the stack passes `vars` |
| `helm` | The Helm Go SDK, in-process: render, install, upgrade, uninstall | None (no `helm`, no `helmfile`) | `chart`, `version`, `values`, `values_files` in the stack |
| `kubernetes` | Kubernetes Go clients; `provider: kustomize` builds overlays with the Kustomize Go API | None (no `kubectl`, no `kustomize`) | Files under `paths`, inline `manifests` in the stack |

The provider names of a `kubernetes` component (`kubectl`, `kustomize`) describe manifest behavior, not a binary.
Atmos never shells out to `kubectl apply` or `kustomize build`, and a `kubernetes` component has no `command` key:
`atmos validate stacks` rejects it (`additionalProperties 'command' not allowed`). Helmfile and native Helm components
do accept `command`.

**Which one to pick.** The docs recommend native `helm` components for most new chart deployments. Native Helm already
covers stack-based values and inheritance, secrets, `dependencies` ordering for `--all` and `--affected` runs, hooks,
provision targets, native CI summaries and `oci://` charts. Keep a Helmfile component when the team relies on
Helmfile-specific orchestration:

- several releases in one Helmfile state file, ordered and filtered with Helmfile `needs` and selectors;
- Helmfile environments that parameterize the deployment;
- Helmfile's own hooks and its Kustomize integration.

Use a `kubernetes` component for plain manifests and Kustomize overlays. It is the only type that takes inline
Kubernetes objects in the stack manifest (`manifests`); a native `helm` component cannot add objects next to its chart
(`additionalProperties 'manifests' not allowed`).

**Kustomize with `helmCharts`.** The Kustomize build inside Atmos runs without Helm chart inflation and there is no
option to enable it. An overlay whose `kustomization.yaml` uses the `helmCharts` field fails to render
(`... HelmChartInflationGenerator ... must specify --enable-helm`), and putting a `helm` binary on `PATH` does not
change that. Deploy the chart as a native `helm` component and keep the `kubernetes` component for the plain overlay.

**Where chart values live.**

| Type | Chart values | What `vars` do |
|---|---|---|
| `helm` | The `values` map **is** the chart values (merged through imports, base components and overrides) | Template context only, for example `stage: "{{ .vars.stage }}"` inside `values`; vars never reach the chart |
| `helmfile` | Written in `helmfile.yaml`; the stack has no `chart` or `values` keys (both rejected by `validate stacks`) | Written to the varfile; `helmfile.yaml` reads them as `.Values.<name>` |
| `kubernetes` | Not a chart: objects in files or inline `manifests` | Template context for `manifests`, `paths`, `render` and `provision` |

A native helm component with only `vars: {replicas: 3}` gives the chart no `replicas` value.

**helm-diff.** `atmos helmfile diff`, `apply` and `deploy` call Helmfile, which calls `helm diff`, so they need the
helm-diff plugin: declare it on the component (`plugins: [diff@v3.15.10]`, Atmos installs it) or install it yourself.
When a Helmfile component declares no `plugins`, Atmos installs nothing and uses whatever is installed.
`atmos helmfile sync` does not need helm-diff. Native `atmos helm diff` embeds the helm-diff library, so there is no
plugin to install: a CI image with no Helm plugins runs `atmos helm diff` but fails `atmos helmfile diff` unless the
plugin is declared.

**GitOps delivery of a rendered chart.** To render a chart and commit the manifests to a deployment repository that
Argo CD or Flux reconciles, use a native `helm` component with a `kind: git` provision target and
`atmos helm deploy <component> -s <stack> --target <name>`. `atmos helmfile apply` has no `--target` flag (an unknown
flag is passed to Helmfile); only `atmos helmfile template --target` hands rendered output to a non-cluster target
(see 2.2). A `kubernetes` component has no `chart` field.

See [Helmfile components](/components/helmfile), [Helm components](/components/helm),
[Kubernetes components](/components/kubernetes) and [Components overview](/components/components-overview).

### 1.2 The component types in `atmos.yaml`

Each type has its own block under `components` in `atmos.yaml`. Only these keys are read; anything else is silently
dropped (it does not appear in `atmos describe config` and `validate stacks` still passes):

| Block | Keys Atmos honors | Silently dropped (examples) |
|---|---|---|
| `components.helmfile` | `command`, `base_path`, `use_eks`, `kubeconfig_path`, `cluster_name`, `cluster_name_template`, deprecated `cluster_name_pattern` and `helm_aws_profile_pattern`, `source.ttl` | `repositories` (Helmfile repositories belong in `helmfile.yaml`) |
| `components.helm` | `base_path`, `auto_generate_files`, `repositories` | `release` (lifecycle policy is stack configuration), `namespace` (a per-component stack field) |
| `components.kubernetes` | `base_path`, `provider`, `auto_generate_files` | `command` (there is no executable) |

```yaml
# atmos.yaml
base_path: "./platform"
components:
  helm:
    base_path: components/helm
    auto_generate_files: true
    repositories:
      - name: ingress-nginx
        url: https://kubernetes.github.io/ingress-nginx
  kubernetes:
    base_path: components/kubernetes
    provider: kustomize
```

**Base paths.** A relative `components.helm.base_path` or `components.kubernetes.base_path` is resolved from the Atmos
`base_path`, not from the directory you run Atmos in and not from the stack manifest folder. The component folder under
it is the `metadata.component` value, or the instance name when `metadata.component` is not set. With the config above,
an instance `green` with `metadata.component: storefront` and `chart: .` renders the chart in
`platform/components/helm/storefront`. Set every base path explicitly.

**Release policy is not an `atmos.yaml` setting.** A `release:` block under `components.helm` is dropped without an
error (`describe config --query .components.helm.release` is `null`). Put lifecycle defaults in the stack top-level
`helm.release` so they follow imports, inheritance and per-environment overrides (see 3.4).

**`components.kubernetes.provider`** is a runtime fallback, used only when the merged stack configuration of the
component sets no `provider`; the built-in fallback is `kubectl`. A `provider` on the component or the stack type-level
`kubernetes` section wins. `describe component` does not show the `atmos.yaml` fallback: a component that inherits it
shows `.provider` as `null`.

**`auto_generate_files`** is per type and defaults to `false`:

- `components.kubernetes.auto_generate_files: true` writes the files of a component's `generate` section into the
  component folder (creating it) before render, diff, apply, deploy and delete, so `paths: [ns.yaml]` can point to a
  generated manifest. With the default `false` the file is not written and the same render fails
  (`failed to stat Kubernetes path "ns.yaml"`).
- `components.helm.auto_generate_files: true` does the same before `template`, `diff`/`plan`, `apply`/`deploy` and
  `delete`, so a generated file can be listed in `values_files`. With `false`, the run fails with
  `failed to read Helm values file "<name>"`.
- Enabling `components.terraform.auto_generate_files` does not enable it for the other types.

**Global chart repositories and profiles.** `components.helm.repositories` declares reusable repositories for every
native helm component. An [Atmos profile](/cli/configuration/profiles) can switch them for one environment, for example
an internal mirror in CI, but a profile's list **replaces** the base list as a whole: entries are not merged by
`name`, so a base repository that the profile does not repeat is gone while the profile is active. Pass the profile
after the subcommand: `atmos describe config --profile ci --format json --query .components.helm.repositories`.

**The top-level `env` of `atmos.yaml`** is the lowest layer of every component's `env`, native helm and kubernetes
components included. The stack root `env`, the type-level `helm.env` / `kubernetes.env` and the component `env`
override it key by key, and `kubernetes.env` does not reach helm components.

See [Helmfile configuration](/cli/configuration/components/helmfile),
[Helm configuration](/cli/configuration/components/helm) and
[Kubernetes configuration](/cli/configuration/components/kubernetes).

### 1.3 Sections, type-level defaults, overrides and inheritance

All three types use the common sections (`metadata`, `vars`, `env`, `settings`, `dependencies`, `hooks`) plus their
own. The stack top-level `helm:`, `kubernetes:` and `helmfile:` sections hold type-level defaults for every component of
that type in the stack, including components that come from imported manifests.

**Type-level keys that `validate stacks` accepts** (the ones worth remembering):

| Section | Accepted | Rejected (`additionalProperties '<key>' not allowed`) |
|---|---|---|
| `kubernetes:` | `vars`, `env`, `settings`, `auth`, `provider`, `paths`, `manifests`, `render`, `hooks`, `generate`, `locals` | `overrides`, `command`, `values` |
| `helm:` | `values`, `overrides`, `release`, `repositories`, `plugins`, `provision` | `namespace`, `chart`, `values_files` |

For a per-component field such as `chart`, `namespace` or `values_files`, put it on an abstract base component and use
`metadata.inherits`.

**Native helm `values` merge order** (lowest first): stack `helm.values`, base components from `metadata.inherits`,
the component's own `values`. Nested maps merge key by key, so a component that sets one key keeps the rest:

```yaml
helm:
  values:
    cluster: shared
    image: {registry: registry.example.com}
components:
  helm:
    api/defaults:
      metadata: {type: abstract}
      chart: oci://registry.example.com/charts/api
      version: "2.3.0"
      values:
        image: {tag: "2.3.0"}
        replicaCount: 1
    api:
      metadata:
        inherits: [api/defaults]
      values:
        replicaCount: 4   # result: cluster, image.registry, image.tag kept
```

`helm.overrides.values` is the opposite of `helm.values`: it is applied after inheritance and component `overrides`,
including for components from imported catalogs, so it beats every component value (see 3.3).

**`chart` is required but can be inherited.** Every concrete helm component needs a `chart`, and an abstract base can
set `chart` and `version` once for all its children. The check runs on the merged component when a helm command runs
(including `atmos helm values`), so a component that ends up with no chart fails with
`helm component is missing a 'chart' reference`. There is no fallback to a chart named after the component, and
`validate stacks` does not catch it.

**`null` versus `!unset` in helm `values`.** `key: null` keeps the key with a null value, and Helm treats a null value
as "remove the chart's default". `key: !unset` deletes the key from the Atmos values while merging, so the chart's own
`values.yaml` default applies again. `atmos helm values` prints `resources: null` for the first and no `resources` key
for the second.

**Kubernetes `provider`, `paths` and `manifests`** inherit from the stack `kubernetes:` section and from base
components, but lists follow `settings.list_merge_strategy` (default `replace`): a `paths` list set at a more specific
level replaces the inherited one instead of appending. A component-level `provider` overrides the type-level one.
`provider` must be `kubectl` or `kustomize`; anything else (for example `helm`) fails `validate stacks` with
`value must be one of "kubectl", "kustomize"`.

**`render` deep-merges.** The stack `kubernetes.render` section is merged with each component's `render`, and templates
in it are resolved per component:

```yaml
kubernetes:
  render:
    output: {split: true}
components:
  kubernetes:
    storefront:
      render:
        output:
          path: "out/{{ .vars.stage }}/storefront"   # split: true is kept
```

**Root-level sections that reach these types:**

| Root-level section | Reaches |
|---|---|
| `generate` | Terraform, native helm and kubernetes components; not Helmfile (Helmfile components have no `generate`) |
| `hooks` | Merged with type-level `kubernetes.hooks` for kubernetes components; helm components get the root hooks but not `kubernetes.hooks` |
| `metadata` | Every component of the stack, native helm and kubernetes included, as a default (allowlisted fields only) |

**Stack-wide `metadata`.** A root-level `metadata` block may set only `labels`, `tags`, `custom`, `enabled`, `locked`
(plus the Terraform workspace patterns). It is deep-merged as a default into every component's `metadata`, and a base
component chain and the component's own `metadata` win over it. One root `metadata.labels.team: payments` makes all
components of the stack selectable with `--labels team=payments`, except a component that sets its own `team` label.

See [Helmfile stack configuration](/stacks/components/helmfile), [Helm stack configuration](/stacks/components/helm),
[Kubernetes stack configuration](/stacks/components/kubernetes), [Global (stack-wide) metadata](/stacks/components/component-metadata#global-stack-wide-metadata) and
[`!unset`](/functions/yaml/unset).

### 1.4 Bulk runs, affected runs, CI summaries and hooks

**Selection flags.** Native `atmos helm` and `atmos kubernetes` operations accept `--all`, `--affected`,
`--include-dependents`, `--tags` and `--labels`. These flags replace the component argument:

- naming a component and passing a selection flag is rejected before anything runs
  (`component argument cannot be used with --all, --affected, --tags, or --labels`);
- `--tags` and `--labels` narrow an `--all` or `--affected` selection; they do not add to it;
- `--all` and `--affected` are mutually exclusive.

`atmos helmfile` has none of these: its commands take one component and `--stack` (plus options such as `--ci`,
`--dry-run`, `--global-options`, `--command`, `--identity` and `--redirect-stderr`). A CI job that must run only changed
Helmfile components builds its list elsewhere, for example from `atmos describe affected`.

**Affected runs for kubernetes.** `atmos kubernetes <op> --affected` selects the changed kubernetes components, always
adds their dependencies (prerequisites), and runs everything in dependency order. Downstream dependents are added only
with `--include-dependents`. The kubernetes commands have no `--include-dependencies` flag because dependencies are
always included. Affected detection takes the same base flags as `atmos describe affected` (`--base`, `--ref`,
`--sha`, `--repo-path`, `--clone-target-ref`, ...).

**How bulk runs execute.** Native kubernetes and helm bulk runs execute the selected components one at a time in
topological order and stop at the first failure: the error is returned and no later component starts. Abstract
components and components with `metadata.enabled: false` are not part of the graph.

**Runtime value overrides in bulk.** `-f`, `--set` and the other value flags combined with a selection apply the same
override to **every** matched release; there is no per-component targeting, and nothing is written back to stack
configuration. `atmos helm apply --all --set image.tag=x` sets `image.tag` on every selected chart. Malformed overrides
are rejected before any before-hook or repository setup runs.

**Native CI summaries.** With `ci.enabled: true` in a supported CI provider (or `--ci`), the commands write a Markdown
job summary. Helm, Kubernetes and Helmfile support is summary-only: no output variables, statuses, PR comments or
artifacts.

- Kubernetes `plan`/`diff` summaries show created, changed and no-change counts and a collapsible **Kubernetes Diff**
  block. `Secret` objects are left out of that diff block entirely, because the summary is not masked and Secret data
  would land there in plaintext.
- Summary templates are keyed by canonical command names. Helm: `template`/`render` use `ci.templates.helm.template`,
  `diff`/`plan` use `ci.templates.helm.diff`, `apply`/`deploy` use `ci.templates.helm.apply`, `delete`/`destroy` use
  `ci.templates.helm.delete`. Helmfile `sync` and `deploy` use `ci.templates.helmfile.apply`.
- `ci.templates` has no `kubernetes` key: kubernetes summaries use one built-in template.

**Hooks.** Kubernetes hook events are dotted (`before.kubernetes.render`, `after.kubernetes.apply`, ...). For matching,
`deploy` normalizes to `apply` and `plan` normalizes to `diff`, so either spelling matches the equivalent operation: a
hook on `after.kubernetes.apply` also fires on `atmos kubernetes deploy`, and `before.kubernetes.diff` fires on
`atmos kubernetes plan`.

```yaml
components:
  kubernetes:
    storefront:
      hooks:
        announce:
          events: [after.kubernetes.apply]   # also fires on deploy
          kind: command
          command: echo
          args: ["storefront rolled out"]
```

See [Kubernetes bulk and affected runs](/stacks/components/kubernetes#bulk-and-affected-runs),
[kubernetes usage](/cli/commands/kubernetes/usage), [helm usage](/cli/commands/helm/usage),
[helmfile usage](/cli/commands/helmfile/usage) and [Hooks](/stacks/hooks).

## 2. Helmfile with Atmos (20%)

### 2.1 Running `atmos helmfile` commands

```shell
atmos helmfile <subcommand> <component> -s <stack> [atmos flags] [-- native helmfile args]
```

**The executable.** The Helmfile binary is resolved in increasing precedence:

1. `components.helmfile.command` in `atmos.yaml` (default `helmfile`)
2. the stack type-level `helmfile.command`
3. the base component's `command`
4. the component's own `command`
5. `overrides.command`
6. the `--command` flag, for this invocation only

`--command` takes a single executable (its own arguments go after `--`) and beats every configured value, including
inherited and templated ones. It does not change any configuration. `--helmfile-command` is a compatibility alias that
cannot be combined with `--command`.

**The command line Atmos builds:**

```text
helmfile --state-values-file <varfile> <global options> <subcommand> <native args>
```

`--global-options` takes one quoted, space-separated string and is inserted **before** the subcommand; everything after
`--` (and any unknown native flag) is appended after the subcommand. For example,
`atmos helmfile diff gateway -s qa --global-options="--no-color --namespace=edge" -- --context 3` runs
`helmfile --state-values-file qa-gateway.helmfile.vars.yaml --no-color --namespace=edge diff --context 3`.

**`deploy` is an alias of `apply`.** `atmos helmfile deploy` runs `helmfile apply` (and fires the apply hook events);
`sync` is a separate subcommand, and Helmfile itself has no `deploy` subcommand.

**Path-based resolution.** Instead of a component name you can pass a path such as `.`, `./components/helmfile/edge`
or an absolute path. Atmos maps it to the component in the given stack whose name **or** whose `metadata.component`
equals the folder below the Helmfile base path. A folder used only by the instance `edge-blue`
(`metadata.component: edge`) resolves to `edge-blue`. The path must be inside the configured base path and `--stack`
is required. When more than one component references the folder, the path is ambiguous: in a non-interactive run (CI)
it fails with `ambiguous component path` and exit code 2, listing every match - abstract components that set the same
`metadata.component` count too. Pass the exact component name instead.

**`--dry-run`** previews the invocation. Atmos still processes the stack (templates, YAML functions, `metadata` checks,
the EKS cluster name when `use_eks` is on), then prints `Dry run: helmfile --state-values-file <varfile> <subcommand> ...`
(and the `aws eks update-kubeconfig` command when `use_eks` is on) and stops. It does not authenticate, install tools or
plugins, provision sources, run hooks, write the varfile or run Helmfile. `--dry-run` is an Atmos flag, not forwarded to
Helmfile.

**What Atmos checks before running:**

| Condition | Effect |
|---|---|
| `metadata.type: abstract` | `sync`, `apply` and `deploy` are refused; `diff` and `template` still run |
| `metadata.locked: true` | `sync`, `apply`, `deploy`, `destroy` and `delete` are refused; read-only commands such as `diff` run |
| `metadata.enabled: false` | Logged as skipped; the command returns success |
| `--ci` | Stripped by Atmos and used to force native CI summaries; never passed to Helmfile |

Atmos runs only the requested subcommand (plus `aws eks update-kubeconfig` when `use_eks` is on, and plugin installs);
it does not run `helmfile repos` first.

See [helmfile usage](/cli/commands/helmfile/usage) and
[Executable override](/cli/commands/helmfile/usage#executable-override).

### 2.2 Varfiles, values and environment variables

**The varfile.** Atmos hands the stack `vars` to Helmfile only as a state values file. It is YAML, named
`<stack>-<component instance>.helmfile.vars.yaml` (with the folder prefix of `metadata.component` inserted when the
component lives in a subfolder), and written into the component folder (the `metadata.component` directory). Instance
`gateway-public` with `metadata.component: gateway` in stack `qa` gets
`components/helmfile/gateway/qa-gateway-public.helmfile.vars.yaml`, so instances that share a folder do not overwrite
each other.

**Only `vars` are written.** `settings`, `metadata` and `env` never reach the varfile. In `helmfile.yaml` the vars are
`.Values.<name>` and reach a release only where the template maps them:

```yaml
# components/helmfile/gateway/helmfile.yaml
releases:
  - name: gateway
    chart: ingress-nginx/ingress-nginx
    version: {{ .Values.chart_version | quote }}
    atomic: {{ .Values.atomic }}
    values:
      - controller:
          replicaCount: {{ .Values.replicas }}
```

Atmos does not turn vars such as `atomic`, `wait` or `timeout` into Helmfile or Helm flags; the only argument it adds is
`--state-values-file`.

**`atmos helmfile generate varfile <component> -s <stack>`** writes the fully resolved `vars` (templates and YAML
functions such as `!terraform.state` already evaluated) without running Helmfile and without cluster access - it never
runs `aws eks update-kubeconfig`, so it needs no `use_eks`, kubeconfig or cluster name. It is the way to see the exact
`.Values` a release will get.

- `-f <file>` writes exactly to that path, resolved against the current working directory; it does not create missing
  parent directories. Without `-f` the file goes to the component folder with the generated name.
- It needs a component name: a path such as `.` is not resolved here.
- Atmos writes the YAML itself; it does not call `helmfile write-values`.

**`atmos helmfile template <component> -s <stack>`** runs `helmfile template` with the generated varfile and writes the
manifests to stdout. Only with `--target <name>` naming a non-cluster target in the component's `provision.targets`
(for example `kind: git`) does Atmos capture the output and deliver it there. `provision.default` is not consulted when
`--target` is omitted, `--target` is never forwarded to Helmfile, and an unknown target name fails.

**The Helmfile process environment:**

| Variable | Set when |
|---|---|
| `STACK` | Always: the stack name |
| `ATMOS_BASE_PATH`, `ATMOS_CLI_CONFIG_PATH` | Always, so an exec in `helmfile.yaml` can call Atmos against the same project |
| The component's merged `env` (with `helmfile.env` defaults) | Always |
| `NAMESPACE`, `TENANT`, `ENVIRONMENT`, `STAGE`, `REGION` | From the component's `vars`, **only when the variable is not already set** in the environment Atmos started with |
| `KUBECONFIG` | Only from the Helmfile EKS integration or kubeconfig settings; Atmos never defaults it to `~/.kube/config` |
| `HELM_PLUGINS` | Only when the component declares `plugins`; points to the Atmos-managed plugins directory |
| `HELM_DIFF_COLOR=true` | When Atmos's color decision for stdout is "on" and `HELM_DIFF_COLOR` is not set anywhere |

Vars are not exported as environment variables. Because of the "only when not set" rule, a CI runner that exports
`STAGE=prod` globally makes `{{ env "STAGE" }}` in `helmfile.yaml` read `prod` even for the `qa` stack.

`HELM_DIFF_COLOR` exists because Helmfile pipes helm-diff output, so helm-diff would see a pipe and drop colors. Atmos
honors `NO_COLOR`, `--no-color` and `--force-color` and checks the stdout color profile, so it does not add the
variable when stdout is redirected. Any explicit setting (`atmos.yaml` `env`, component `env` or the parent
environment, even an empty value) wins.

See [helmfile generate varfile](/cli/commands/helmfile/generate-varfile),
[helmfile template](/cli/commands/helmfile/template) and
[Values handling](/stacks/components/helmfile#values-handling).

### 2.3 Helmfile on EKS

**`use_eks` is opt-in.** `components.helmfile.use_eks` defaults to `false` and `kubeconfig_path` to empty, so by
default Atmos does not touch the kubeconfig and Helmfile uses the existing one - the setup for AKS, GKE, k3s and any
other non-EKS cluster. Atmos does not detect EKS from `vars.region`; EKS users set `use_eks: true`.

```yaml
# atmos.yaml
components:
  helmfile:
    base_path: components/helmfile
    use_eks: true
    kubeconfig_path: /dev/shm
    cluster_name_template: "{{ .vars.namespace }}-{{ .vars.environment }}-{{ .vars.stage }}-eks"
```

**With `use_eks: true`:**

1. `kubeconfig_path` is required. Atmos checks it after processing the stack and before any `aws` or `helmfile` call,
   and fails with `helmfile kubeconfig path is required` when it is empty; it does not fall back to `~/.kube/config`.
   The docs recommend `/dev/shm`, so the generated kubeconfig stays in shared memory instead of on disk.
2. The cluster name is resolved in this order, stopping at the first one set: the `--cluster-name` flag,
   `cluster_name`, `cluster_name_template`, then the deprecated `cluster_name_pattern` (with a deprecation warning).
   With both `cluster_name: shared-eks` and a template configured, every stack connects to `shared-eks` unless
   `--cluster-name` is passed. If none is set, the run fails with `helmfile cluster name is required`.
3. AWS authentication uses an Atmos identity selected with `--identity` first and the deprecated
   `helm_aws_profile_pattern` second. With an identity, Atmos adds no `--profile` and sets no `AWS_PROFILE` from the
   pattern, even if the pattern is still configured. With only the pattern, Atmos runs
   `aws --profile <expanded pattern> eks update-kubeconfig ...` and exports that `AWS_PROFILE` to Helmfile. With
   neither, the run fails (`helmfile AWS authentication is required: use --identity flag or configure helm_aws_profile_pattern`).
4. Atmos runs `aws eks update-kubeconfig --name=<cluster> --region=<vars.region> --kubeconfig=<kubeconfig_path>/<stack>-kubecfg`
   in the component folder, then runs Helmfile with `KUBECONFIG` pointing at that per-stack file (for stack
   `core-ue1-prod`: `/dev/shm/core-ue1-prod-kubecfg`). The region comes from the component's `vars.region`.

**`cluster_name_template`** is a Go template rendered at run time against the component's full section, so it can use
`.vars` and `.settings` values. The `{namespace}`-style tokens belong only to the deprecated `cluster_name_pattern`; in
the template they stay literal.

**Migrating a legacy configuration** (`helm_aws_profile_pattern`, `cluster_name_pattern`, and reliance on the old
`use_eks` default):

| Legacy | Recommended |
|---|---|
| `use_eks` omitted (used to default on) | `use_eks: true` set explicitly |
| `cluster_name_pattern: "{namespace}-{stage}-eks"` | `cluster_name_template: "{{ .vars.namespace }}-{{ .vars.stage }}-eks"` |
| `helm_aws_profile_pattern` | The `--identity` flag (an Atmos Auth identity) |
| `kubeconfig_path` | Still required with `use_eks: true` |

The deprecated keys still work and log a deprecation warning; they do not fail validation.

See [Helmfile configuration](/cli/configuration/components/helmfile),
[Cluster name precedence](/cli/configuration/components/helmfile#cluster-name-precedence),
[AWS authentication precedence](/cli/configuration/components/helmfile#aws-authentication-precedence) and
[Migration from legacy configuration](/cli/configuration/components/helmfile#migration-from-legacy-configuration).

### 2.4 Remote sources with `atmos helmfile source`

A Helmfile component can declare a `source` (a go-getter URI with an optional `version`, `included_paths` and `ttl`).
It is provisioned **just in time**: `atmos helmfile <subcommand>` and `atmos helmfile generate varfile` download the
source when the component's target directory is missing or empty, before Helmfile runs. There is no separate vendor
step. Read-only commands do not download anything: `atmos describe component`, `atmos list sources`,
`atmos helmfile source list` and `atmos helmfile source describe` only read the stack configuration.

```yaml
components:
  helmfile:
    cert-manager/defaults:
      metadata: {type: abstract}
      source:
        uri: github.com/acme/helmfiles//releases/cert-manager
        version: 1.4.0
        included_paths: ["*.yaml"]
    cert-manager:
      metadata:
        inherits: [cert-manager/defaults]
      source:
        version: 1.5.0      # uri and included_paths are inherited
```

`source` deep-merges through inheritance like other sections, so a per-environment version override needs only
`source.version`.

**Where the source lands.** `source pull`, just-in-time provisioning and `source delete` target the directory the
component runs from: `components/helmfile/<metadata.component>` (the base component folder, not the instance name),
unless `working_directory` or `provision.workdir.enabled` places it elsewhere. An absolute `metadata.component`, or one
that climbs out of the components directory, is rejected.

**`version` and `?ref=`.** Atmos appends `source.version` to the URI as `?ref=<version>` (or `&ref=` when the URI already
has a query) only when the URI has no `ref`. If `uri` already ends in `?ref=1.4.0`, a separate `version: 1.5.0` is not
used for the download, even though `source list` shows `1.5.0`. Use either the URI ref or `version`, not both.

**The `source` subcommands:**

| Command | Behavior |
|---|---|
| `source pull` | Downloads the source; an existing non-empty directory is left untouched (reported as existing); `--force` re-downloads |
| `source list` | Lists sources from the stack configuration; with `--stack` the Stack column is omitted |
| `source describe` | Prints the `source` block from the stack configuration; downloads nothing |
| `source delete` | Removes only a directory Atmos provisioned (see below); in a non-interactive run it requires `--force` |

`source delete` refuses unless the directory carries the provenance record `.atmos/source.json` (written by
`source pull` or just-in-time provisioning), the component has a `source`, and the directory is not the local folder of
another component without a `source`. A missing directory only produces a warning. A directory vendored by an older
Atmos version has no record: re-provision it with `source pull --force` or delete it by hand.

**TTL.** `components.helmfile.source.ttl` in `atmos.yaml` sets a default TTL for Helmfile sources that do not set their
own `ttl`. `ttl: "0s"` means always re-pull, not never. `atmos list sources` lists Helmfile sources next to Terraform
and Packer ones, with a Type column.

See [helmfile source](/cli/commands/helmfile/source), [source pull](/cli/commands/helmfile/source/pull),
[source list](/cli/commands/helmfile/source/list), [source describe](/cli/commands/helmfile/source/describe) and
[source delete](/cli/commands/helmfile/source/delete).

### 2.5 Secrets, Terraform outputs and practices

**Non-secret Terraform outputs** go in the Helmfile component's `vars` through a YAML function. Atmos resolves it before
writing the varfile; `helmfile.yaml` reads `.Values`:

```yaml
components:
  helmfile:
    gateway:
      vars:
        api_endpoint: !terraform.state eks-core cluster_endpoint   # .Values.api_endpoint
```

YAML functions are processed by Atmos in stack manifests; writing `!terraform.state` inside `helmfile.yaml` does
nothing, and values put in `settings` never reach the varfile.

**Secrets go in `env`, never in `vars`.** During `atmos helmfile <cmd>` Atmos writes the resolved `vars` to the component
folder as a **world-readable (`0644`) plaintext** YAML file before Helmfile starts. It deletes the file only after
Helmfile exits successfully and leaves it in place when Helmfile fails; `atmos helmfile generate varfile` never deletes
what it writes. Unlike Terraform, there is no partitioning of secret-bearing vars off disk for Helmfile, even for a
`sensitive = true` output, and output masking does not change the file. Values in `env` are injected only into the
Helmfile process and never written to disk:

```yaml
components:
  helmfile:
    orders:
      env:
        DB_PASSWORD: !terraform.state orders-db master_password   # or !secret
      vars:
        chart_version: "3.1.0"                                     # non-secret only
```

```yaml
# components/helmfile/orders/helmfile.yaml
releases:
  - name: orders
    values:
      - database:
          password: {{ requiredEnv "DB_PASSWORD" | quote }}
```

`{{ .Values.DB_PASSWORD }}` would not work: env values are never merged into the varfile.

**Policies run before the varfile is written.** `settings.validation` policies (OPA or JSON Schema) on a Helmfile
component run on every `atmos helmfile <subcommand>`, not only in `atmos validate component`, and the varfile is written
only after they pass. An OPA rule that rejects secret-looking keys in `vars` therefore stops the run before any
plaintext file with the secret exists. `atmos validate stacks` checks manifests, not component policies, so it does not
catch the secret.

**Plugins.** When a Helmfile component (or its type-level `helmfile.plugins` defaults) declares `plugins`, Atmos installs
the resolved plugins into an Atmos-managed directory before running Helmfile and exports `HELM_PLUGINS` pointing there.
No manual `helm plugin install` is needed on the runner.

**Documented practices:**

- Pin explicit chart versions and keep them in catalog defaults; override only where an environment needs another version.
- Set `atomic: true` so a failed deployment rolls back (map it into the release in `helmfile.yaml`).
- Declare `dependencies.components` so Helmfile components deploy after their infrastructure; Atmos does not order by
  position in the stack file.
- Create separate Helmfile components for distinct services instead of one component that deploys everything.

See [Passing secrets securely](/stacks/components/helmfile#passing-secrets-securely),
[Best practices](/stacks/components/helmfile#best-practices), [Secrets](/cli/configuration/secrets) and
[OPA validation](/validation/opa).

## 3. Helm with Atmos (20%)

### 3.1 The native Helm lifecycle

| Command | What it does | Needs a cluster |
|---|---|---|
| `atmos helm template` (alias `render`) | Renders the chart client-side with the Helm Go SDK, like `helm template` | No (but see repositories in 3.2) |
| `atmos helm diff` / `plan` | Unified diff against one baseline, through the embedded helm-diff library | Only for the default deployed-release baseline |
| `atmos helm values` | Prints the final values as masked YAML | No |
| `atmos helm apply` / `deploy` | Installs or upgrades the release (`upgrade --install` semantics), or delivers to a provision target | Yes, for cluster delivery |
| `atmos helm delete` (alias `destroy`) | Uninstalls the release | Yes |

**The release name.** Without a `name:` field, the release name is the last path segment of the Atmos component name
given on the command line - not `metadata.component`, not the chart name, and without the stack name. Instance
`web-blue` with `metadata.component: web` installs release `web-blue`. Renaming or cloning an instance therefore
targets a different release unless `name:` pins it.

**Namespaces.** An unset `namespace` installs into `default`. `create_namespace` defaults to `true`, so `apply` creates
the namespace on install. Set `create_namespace: false` when another component owns the namespace (labels, quotas,
NetworkPolicies) or the identity running `atmos helm apply` is scoped to one namespace and cannot create namespaces.
`describe component` shows `create_namespace` only when it is set; the `true` default is applied at execution.

**Diff baselines.** `atmos helm diff` picks exactly one baseline by precedence:

1. `--from-manifest=<file>`: a local file; fully offline.
2. `--against=target[:<name>]`: the manifests in a non-cluster provision target (a git deployment repository); a
   target with `kind: kubernetes`, including the implicit `cluster` target, is rejected.
3. The deployed release (no flag, or `--against=release`): reads the cluster and resolves cluster auth.

`atmos helm diff` never uses `provision.default` as its baseline on its own; you ask for a target with `--against`.

**CRDs and hooks.** `atmos helm template` output includes the CRDs from the chart's `crds/` directory and chart hook
resources (for example a `pre-upgrade` Job), like `helm template`. A release diff against an existing release omits
`crds/` CRDs, because Helm never upgrades them; for a release that does not exist yet it shows the `crds/` CRDs that are
missing from the cluster. CRDs defined under `templates/` are ordinary objects and do show in the diff.

**Install versus upgrade.** `apply`/`deploy` looks up the release history in the cluster first and only then validates
operation-specific flags:

| Flag | First install | Upgrade |
|---|---|---|
| `--on-failure` | `uninstall` or `keep` (`rollback` rejected) | `rollback` or `keep` (`uninstall` rejected) |
| `--history-max`, `--cleanup-on-failure` | Error: requires an upgrade operation | Accepted |
| `--skip-crds` | Accepted | Error |

**`atmos helm apply --dry-run` is not offline.** It still resolves the release in the cluster (the install-or-upgrade
lookup) and runs Helm with a server-side dry run, so it needs cluster access and credentials; it only avoids persisting
the release or creating resources. The offline previews are `atmos helm template` and
`atmos helm diff --from-manifest`. `atmos helm delete --dry-run` also reads the release from the cluster.

**Capabilities for client-side renders.** For `template`, `diff`/`plan` and delivery to an external target, the chart
sees:

- `kube_version` as `.Capabilities.KubeVersion` (and its `kubeVersion` constraint check). It must be a **quoted string**:
  unquoted `kube_version: 1.30` is a YAML number (it describes as `1.3`), `validate stacks` rejects it
  (`expected string, but got number`) and `atmos helm template` refuses it. Write `"1.30.0"`.
- `api_versions` as extra `.Capabilities.APIVersions`. Objects gated on `.Capabilities.APIVersions.Has "<api>"` are
  **silently omitted** unless that API is listed. `--api-versions` **replaces** the component's list for the run; it
  does not add to it. Cluster installs and upgrades ignore both and use the live API server.

**`atmos helm delete` flags.** Delete has its own lifecycle flags `--wait[=strategy]`, `--timeout` and `--no-hooks`
(plus the global `--dry-run`). It does not register `--on-failure` (install and upgrade only), `--history-max` (upgrade
retention) or `--dependency-update` (delete never loads the chart).

**Running without a cluster.** For a component with a local chart, no configured repositories, and a runner with no
kubeconfig: `atmos helm template` and `atmos helm diff --from-manifest current.yaml` work; plain `atmos helm diff`,
`atmos helm apply --dry-run` and `atmos helm delete --dry-run` need the cluster.

See [helm usage](/cli/commands/helm/usage), [helm template](/cli/commands/helm/template),
[helm diff](/cli/commands/helm/diff), [helm plan](/cli/commands/helm/plan), [helm apply](/cli/commands/helm/apply),
[helm deploy](/cli/commands/helm/deploy) and [helm delete](/cli/commands/helm/delete).

### 3.2 Chart sources: local, repositories and OCI

The `chart` field accepts:

| Form | Example | How it resolves |
|---|---|---|
| Local | `chart: .`, `chart: ./charts/app`, `chart: charts/app`, an absolute path | Relative to the component directory (`<components.helm.base_path>/<component folder>`), never the working directory |
| Repository reference | `chart: ingress-nginx/ingress-nginx` | `name/chart`, resolved against the merged `repositories` |
| Bare name plus URL | `chart: ingress-nginx` with `repository: https://kubernetes.github.io/ingress-nginx` | The explicit HTTP repository URL |
| OCI | `chart: oci://ghcr.io/acme/charts/app` with `version: "1.2.3"` | Passed through to Helm's registry client; `version` selects the tag |

A reference is local when it starts with `.` or when the path exists under the component directory, so
`chart: charts/app` (no `./`) renders the local chart at `components/helm/<component>/charts/app`. `chart: .` is the
component directory, not the project root.

Forms that do **not** work:

- A bare `chart: ingress-nginx` with only a `repositories` entry named `ingress-nginx`: bare names are not looked up in
  `repositories` (only `name/chart` references are), and Helm fails.
- A repository name that contains `/`: rejected, because references split on the first `/`.
- `chart: git::https://...`: go-getter syntax is not a chart reference; fetch the chart into the component directory
  (`source:` or vendoring) and use `chart: .`.

**Repository lists merge like other lists.** Stack-level `helm.repositories` is a type-level default; a component that
declares its own `repositories` list **replaces** it under the default `list_merge_strategy: replace`. Repositories from
`atmos.yaml` `components.helm.repositories` never appear in `describe component`; they are merged with the component
entries **by name** at execution time, and a component entry with the same `name` overrides the global one.

**Repository setup before chart operations.** Before `template`, `diff`/`plan` and `apply`/`deploy`, Atmos adds every
merged repository (all global ones plus the component's) to its Helm repository config and downloads each index, even
when the chart is local or `oci://` and uses none of them. One unreachable repository therefore fails the command. A
component with an explicit `repository:` URL skips this setup unless `--dependency-update` is passed. `values` and
`delete` never set up repositories.

**Isolation from your workstation.** Native Helm does not read or change your global Helm repository setup. Unless
`HELM_REPOSITORY_CONFIG` or `HELM_REPOSITORY_CACHE` is set, Atmos points Helm at an Atmos-managed XDG location
(`<XDG config home>/atmos/helm/repositories.yaml` and `<XDG cache home>/atmos/helm/repository`). A stale entry in
`~/.config/helm/repositories.yaml` cannot break chart resolution, and `helm repo add` is neither needed nor affected.
Setting either variable opts back into that specific Helm path.

**OCI credentials.** An `oci://` chart bypasses `repositories` entirely, so the `username`, `password` and TLS fields
of a `repositories` entry are never applied to it (those entries are HTTP chart repositories). Registry credentials come
from Helm's registry client: the Helm registry config file (`HELM_REGISTRY_CONFIG`, as written by
`helm registry login`), with a fallback to the Docker credential store. The Atmos repository isolation does not cover
the registry config.

**Chart dependencies.** If `Chart.yaml` declares dependencies missing from `charts/`, `template`, `diff` and `apply` fail
fast with a hint to run `helm dependency build` or pass `--dependency-update`. That flag fetches them (it may contact
dependency repositories and writes into the chart's `charts/` directory and lock file); Atmos never fetches them on its
own. It exists on `template`, `diff`/`plan` and `apply`/`deploy`, not on `values` or `delete`.

**`atmos helm repo list`** reads only stack configuration (no indexes, no cluster) and prints one row per repository per
helm component:

| Row | Meaning |
|---|---|
| `source: global` | An `atmos.yaml` repository; listed on every helm component |
| `source: component` | A component or type-level entry; one with the same `name` replaces the global row |
| `name: direct`, `source: direct` | An explicit `repository:` URL (`used: true`) |

`used` is `true` only when the chart reference starts with that repository name as `name/...`; it is `false` for local
and `oci://` charts. It says nothing about reachability.

See [Chart sources](/cli/commands/helm/usage#chart-sources), [Helm repositories](/cli/configuration/components/helm#helm-repositories)
and [helm repo list](/cli/commands/helm/repo-list).

### 3.3 Resolving values

**The layers, lowest first:**

1. `values_files`, in listed order (a later file beats an earlier one);
2. the merged inline `values` map, which already contains the stack-level `helm.values` defaults, inherited values and
   the component's own values;
3. stack-level `helm.overrides.values` and component `overrides` (merged into the inline map during stack processing);
4. runtime overrides in Helm's fixed order: CLI `-f/--values` files (in order), then `--set-json`, `--set`,
   `--set-string`, `--set-file`, `--set-literal`.

Two consequences that surprise people:

- A key in stack-level `helm.values` beats the same key inside a component's `values_files`, because files sit below the
  whole inline map.
- The position of a flag on the command line does not matter: `--set replicas=3 --set-json 'replicas=8'` gives `3`,
  and `--set-string replicas=4 --set replicas=5` gives `"4"`.

**Type-level overrides.** `helm.overrides.values` is applied after inheritance and component overrides, including for
components from imported catalogs, so it beats every component value:

```yaml
# stacks/deploy/qa.yaml
import: [catalog/storefront]     # storefront sets values.tier: qa
helm:
  values: {cluster: shared}      # lowest layer
  overrides:
    values: {tier: production}   # wins over the catalog and over this file
components:
  helm:
    storefront:
      values: {tier: staging}    # still loses to helm.overrides
```

**`values_files` paths.** An entry that starts with `.` or exists under the component directory is resolved against the
component directory, so it works from any working directory. Any other relative entry is read relative to the process
working directory: `values_files: [values/qa.yaml]` (a repository-root path) works from the repository root but fails
from a subdirectory. Prefer component-relative paths. Absolute paths are passed through.

**Affected detection.** `describe affected` (and so `atmos helm apply --affected`) marks a native helm component
affected when any file listed in its `values_files` changed, even outside `components/helm` (for example under
`stacks/values/`). The reason is `stack.values_files`. Only the components that list the file are affected.

**`atmos helm values <component> -s <stack>`** prints the final Atmos-side values as masked YAML on stdout (pipeable). It
never loads the chart, never sets up or downloads repositories, never resolves cluster auth and skips
`auto_generate_files`, so it runs offline in CI even for `oci://` and `repo/name` charts.

| In the output | Not in the output |
|---|---|
| Keys from the component's `values_files` | Defaults from the chart's own `values.yaml` (the chart is not loaded) |
| Stack-level `helm.values` defaults | The component's `vars` (template context only) |
| Inline and inherited `values`, overrides | The component's `env` (process environment, not values) |
| Runtime `-f` and `--set*` overrides | |

It takes exactly one component and only `-s/--stack` plus the value-override flags (`-f`, `--set`, `--set-string`,
`--set-file`, `--set-json`, `--set-literal`). There is no `--all`, `--affected`, `--tags` or `--labels`, because it
emits one YAML document.

See [Values](/cli/commands/helm/usage#values), [Runtime value overrides](/cli/commands/helm/usage#runtime-value-overrides),
[helm values](/cli/commands/helm/values) and [Type-level defaults and overrides](/stacks/components/helm#type-level-defaults-and-overrides).

### 3.4 Release lifecycle, provision targets and Helm CLI plugins

**The `release` tree** controls cluster-backed `apply`, `deploy` and `delete`. It is deep-merged from stack-level
`helm.release` (defaults), then base components (abstract ones included), then the concrete component; Atmos then
overlays the selected `install`, `upgrade` or `delete` section, and explicit CLI flags win last. A base's
`timeout: 20m` beats a stack-level `helm.release.timeout: 10m`, and a component `release` block adds to the inherited
tree instead of replacing it.

| Field | Default | Notes |
|---|---|---|
| `wait.strategy` | `hookOnly` | `hookOnly`, `watcher` or `legacy`; `hookOnly` does not wait for ordinary chart resources |
| `wait.jobs` | `false` | Requires `watcher` or `legacy` |
| `timeout` | `0s` during migration (warns) | Per-operation `install.timeout`, `upgrade.timeout`, `delete.timeout` override it |
| `history.max` | `10` | Upgrade only; `0` means unlimited, negative values are rejected |
| `chart_hooks` | `true` | Helm chart hooks, not Atmos `hooks:` |
| `install.crds` | `create` | `create` or `skip` |
| `install.on_failure` | `keep` | `uninstall` or `keep` |
| `upgrade.on_failure` | `keep` | `rollback` or `keep` |
| `upgrade.cleanup_on_failure` | `false` | Removes resources a failed upgrade created |
| `server_side_apply`, `force_conflicts` | Helm default, `false` | `force_conflicts` needs server-side apply |

```yaml
helm:
  release:
    wait: {strategy: watcher}
    timeout: 15m
components:
  helm:
    rollout-policy:
      metadata: {type: abstract}
      release:
        upgrade: {on_failure: rollback}
    checkout:
      metadata:
        inherits: [rollout-policy]
      chart: ./charts/checkout
      release:
        install: {on_failure: uninstall}
```

**Derived and validated rules:**

- When the selected operation's `on_failure` is a recovery action (`uninstall` on install, `rollback` on upgrade) and
  the strategy is still `hookOnly`, Atmos uses `watcher` for that run and warns, because recovery needs readiness to
  detect failure.
- `wait.jobs: true` without `watcher` or `legacy` is an error, and it surfaces early: the whole `release` tree is
  decoded for every operation, so even offline `atmos helm values` and `atmos helm template` fail
  (`helm wait_for_jobs requires watcher or legacy wait strategy`), while `atmos validate stacks` passes. There is no
  automatic promotion for this case.
- The schema checks enums and shapes: `install.on_failure: rollback`, `delete.wait.jobs` and `history.max: -1` fail
  `validate stacks`; `upgrade.on_failure: rollback` and `install.crds: skip` pass.
- In `--all`/`--affected` runs, a successful helm node gates its dependents on resource readiness only with `watcher` or
  `legacy`; with `hookOnly` it does not. A failed node stays failed, so its dependents do not start.

**Provision targets.** `apply`/`deploy` pick a target by precedence: `--target`, then `provision.default`, then the
implicit target named `cluster` (`kind: kubernetes`), which needs no definition under `provision.targets`. A named target
that is not defined (other than `cluster`) fails with `provision target not found`, and a defined target without
`kind` fails. A stack-level `helm.provision` block is a type-level default for every helm component.

```yaml
helm:
  provision:
    default: deploy-repo
    targets:
      deploy-repo:
        kind: git
        repository: deployments          # git.repositories.<name> in atmos.yaml
        path: "clusters/{{ .vars.stage }}/apps"
```

**Lifecycle policy applies only to direct cluster delivery.** When `apply`/`deploy` delivers to an external target (for
example `kind: git`), the stored `release` settings are ignored and the summary reports the release as not applied with
reason `external_target`. Passing an explicit lifecycle flag (`--wait`, `--timeout`, `--on-failure`, `--history-max`,
`--server-side-apply`, ...) together with an external target is an error, not a promise that Atmos waited for a GitOps
sync or rolled back a commit.

**Helm CLI plugins.** `plugins` are inherited in increasing precedence: stack-level `helm.plugins`, base components,
the component's own `plugins`, combined with the effective `settings.list_merge_strategy`. Under the default `replace`,
a component list replaces the inherited one and `plugins: []` clears it; under `append` the lists combine and an empty
list adds nothing. `helm.plugins` applies only to helm components (`helmfile.plugins` to helmfile components).

Native operations (`atmos helm template`, `diff`, `apply`, `delete`) use the Helm Go SDK and never install or run CLI
plugins, even if the component declares them. Declared plugins are installed into the Atmos-managed `HELM_PLUGINS`
directory (under the toolchain install path, not your Helm plugin folder) only when a `helmfile` component runs or when
`atmos helm plugin install --component <c> --stack <s>` is used; plugin commands need a `helm` binary. A plugin spec is
an alias (`diff`, `secrets`, `git`, `s3`, `unittest`), `owner/repo` or a full URL, pinned to a concrete tag or `latest`;
semver ranges such as `diff@3.9.x` are rejected.

See [Release lifecycle](/stacks/components/helm#release-lifecycle), [Provision targets](/cli/commands/helm/usage#provision-targets)
and [helm plugin](/cli/commands/helm/plugin).

## 4. Kubernetes manifests and GitOps delivery (15%)

### 4.1 The `atmos kubernetes` commands

`atmos kubernetes` (alias `atmos k8s`) has the subcommands `render`, `validate`, `diff`, `plan`, `apply`, `deploy` and
`delete`, plus `destroy` as an alias of `delete` (also what `atmos stack destroy` uses for kubernetes components). There
is no `template` (that is `atmos helm template`) and no `sync` (a Helmfile verb).

| Command | What it does | Contacts the API server |
|---|---|---|
| `render` | Prints or writes the final objects | No |
| `validate` | Offline structural checks; `--server` adds a server-side dry run | Only with `--server` |
| `diff` / `plan` | Server-side dry-run apply, reads the live object, reports `create`, `changed` or `no-change` | Yes |
| `apply` / `deploy` | Server-side apply of every object, or delivery to a provision target | Yes for cluster delivery; not for a `kind: git` target |
| `delete` | Deletes the rendered objects by name and namespace | Yes |

**`plan` is an alias of `diff`** in v1. It writes no plan file, and a later `apply` re-renders the current stack
configuration; nothing reviewed in the plan is pinned. `deploy` is the alias of `apply`.

**What `diff` compares.** The server-side dry-run result (so server defaults are included) is compared with the live
object after stripping server-managed noise: `metadata.creationTimestamp`, `generation`, `managedFields`,
`resourceVersion`, `uid` and the whole `status`. An object whose only differences are in `status` or `managedFields` is
`no-change`; a changed spec field such as an image tag is `changed` with a unified diff. Labels and annotations are
compared. A Secret prints only its action line, never a diff body.

**How `apply` writes.** Every object is sent as a server-side apply patch with field manager `atmos` and `force: true`.
A field owned by another manager is taken over instead of failing with a conflict.

**No pruning.** When an object is removed from `manifests` or `paths`, `apply` leaves the live object in the cluster,
`diff` says nothing about it (it only iterates over rendered objects), and `delete` only deletes what renders now. To
remove such an object, run `atmos kubernetes delete` while it is still in the manifests, or delete it by hand.

**`delete`** resolves each object's kind through discovery and deletes it by name and namespace. An object that no
longer exists is reported as `not-found` (not an error), and so is an object whose kind the cluster no longer serves
(for example after its CRD was removed).

**`validate`:**

- Without `--server` it is offline: every object must have `apiVersion` and `kind`, a present `metadata.name` that is a
  valid DNS-1123 subdomain, and a non-empty group, version and kind. All invalid objects are reported in one run, and
  the command exits non-zero if any fails. Spec fields are not checked against the API schema, so a mistyped spec field
  passes offline.
- `--server` sends each object as a server-side dry-run apply, evaluated independently against the cluster's current
  state. A set that creates a Namespace and also puts objects into it reports the dependent objects as invalid
  (`namespaces "<name>" not found`) even though a real `apply` succeeds. Apply the namespace first, or validate without
  `--server`, then re-run.
- `apply` and `deploy` run the same offline checks automatically before anything is sent to the cluster or a provision
  target, so a malformed manifest is rejected before the first object is applied. `render` does not run them: an object
  named `Bad_Name` renders fine.
- Component-level `validate: false` (a top-level component key, not under `settings`) turns off the offline checks in
  both places: `atmos kubernetes validate` warns and exits 0 with every object skipped, and the apply gate is skipped.
  It does not affect `validate --server`. The key must be a YAML boolean (see 4.2).

See [kubernetes usage](/cli/commands/kubernetes/usage), [render](/cli/commands/kubernetes/render),
[validate](/cli/commands/kubernetes/validate), [plan](/cli/commands/kubernetes/plan), [diff](/cli/commands/kubernetes/diff),
[apply](/cli/commands/kubernetes/apply), [deploy](/cli/commands/kubernetes/deploy) and
[delete](/cli/commands/kubernetes/delete).

### 4.2 Manifest paths, providers and render output

**Where objects come from:**

| Configuration | Objects loaded |
|---|---|
| `manifests` only | Only the inline objects; the component folder is not read and need not exist |
| `paths` only | The listed files and directories |
| Both | Inline `manifests` first, then each `paths` entry in listed order |
| Neither | The whole component directory is walked; a missing directory is an error |

```yaml
components:
  kubernetes:
    team-space:
      provider: kubectl
      manifests:
        - apiVersion: v1
          kind: Namespace
          metadata:
            name: "team-{{ .vars.stage }}"
        - |
          apiVersion: v1
          kind: ConfigMap
          metadata: {name: quota-a}
          ---
          apiVersion: v1
          kind: ConfigMap
          metadata: {name: quota-b}
```

One `manifests` entry can yield several objects: a string entry may hold several `---`-separated documents, and an
object of kind `List` (inline or in a file) is expanded into its `items`.

**Paths.** `paths` entries are relative to the component directory (`components.kubernetes.base_path` plus
`metadata.component`), not to the stack manifest. A relative path that climbs out with `..` is rejected
(`manifest path escapes the component directory`); an absolute path is accepted as is. Directories are walked
recursively, files sorted by path. During a directory walk:

- files ending in `.yaml`, `.yml` or `.json` are loaded, matched case-insensitively (`app.YAML` counts);
- only the last extension counts, so `cm.yaml.tmpl` and `notes.txt` are skipped;
- `.git` directories are skipped.

A file listed directly in `paths` is loaded whatever its extension.

**Templates.** Go templates are rendered in the component's stack values: `manifests`, `paths`, `render` and
`provision`. The content of files loaded from `paths` is read as is, so `{{ .vars.stage }}` inside a file stays
literal. To inject stack values, use inline `manifests`, template the `paths` entry to pick an overlay
(`paths: ["overlays/{{ .vars.stage }}"]`), or use Kustomize.

**Providers.** Only `provider: kustomize` treats a directory that contains `kustomization.yaml` (or `kustomization.yml`
or `Kustomization`) as a Kustomize root and builds it with the Kustomize Go API. With `provider: kubectl` the same
directory is only walked for YAML files, so the overlay is not built and its transformations (namespace, patches, name
prefixes) are not applied. A single file in `paths` is always loaded as plain manifests, even under `kustomize`.

**The `validate` key** must be a YAML boolean. A quoted `validate: "false"` fails `atmos validate stacks`
(`expected boolean, but got string`), and at run time `atmos kubernetes validate`, `apply` and `deploy` fail closed
(`component 'validate' must be a boolean`) instead of ignoring it. `render` does not read the key.

**Render output (`render.output`):**

| Setting | Result |
|---|---|
| `split: true` | `path` is a directory with one YAML file per object |
| `split: false` or unset | `path` is one multi-document YAML file |

The block is inherited and templated with the inheriting component's vars, so an abstract base can set
`path: "rendered/{{ .vars.cluster }}/app"` and each child writes to its own folder.

See [Providers](/stacks/components/kubernetes#providers), [Paths and manifests](/stacks/components/kubernetes#paths-and-manifests),
[Render output](/stacks/components/kubernetes#render-output) and
[Kubernetes configuration](/cli/configuration/components/kubernetes).

### 4.3 GitOps delivery

`apply` and `deploy` deliver the rendered manifests to a target. A component declares named targets under
`provision.targets` and selects one with `--target` or `provision.default`; without either it applies to the cluster.
Only `apply` and `deploy` accept `--target`: `render` writes to stdout or local files, `diff` compares with the live
cluster, and `delete` only removes objects from the cluster, never files from a repository.

```yaml
# atmos.yaml
git:
  repositories:
    fleet:
      uri: https://github.com/acme/fleet.git
      branch: main
```

```yaml
components:
  kubernetes:
    edge-proxy:
      provision:
        targets:
          fleet-repo:
            kind: git
            repository: fleet
            path: "clusters/{{ .vars.stage }}/edge-proxy"
            pull_request:
              enabled: true
```

```shell
atmos kubernetes deploy edge-proxy -s qa --target fleet-repo
```

**What a `kind: git` delivery does:**

1. Clones the referenced `git.repositories.<name>` (or fetches and fast-forwards the existing workdir).
2. Deletes the managed `path` and writes the freshly rendered manifests there, so files of removed objects disappear.
3. Commits only that path, with provenance trailers `Atmos-Stack` and `Atmos-Component`, and pushes.
4. Re-delivering identical manifests creates no commit and pushes nothing.

A git delivery does not create a Kubernetes client, so it needs no reachable API server.

**The target `path`** is relative to the root of the deployment repository's checkout - not the Atmos project, the
current directory or the component folder. Each delivery owns that path exclusively, so it must name a subdirectory or
a file: an empty path, or one that resolves to the repository root (`.`, `./`, `a/..`), is rejected, and a path that
climbs out of the repository with `..` is rejected too, before anything is deleted or written.

**File versus directory (`split`).** When `split` is unset, Atmos looks at the last segment of `path`: a name ending in
`.yaml`, `.yml` or `.json` (case-insensitive, for example `kustomization.yaml`) means `split: false`, one multi-document
file written to exactly that path; anything else means `split: true`, a directory with one file per object. An explicit
`split` always wins, and a non-boolean `split` fails closed.

**Pull requests.** With `pull_request.enabled: true`, Atmos commits to a head branch, pushes it, and opens or updates a
pull request into the base branch; the base branch is never pushed.

- The head defaults to `atmos/<target>/<stack>/<component>` (a `/` inside a segment becomes `-`) and must differ from
  the base, which is the repository's `branch` or else the remote's default branch.
- If the head branch already exists on the remote (an earlier pull request is still open), Atmos checks it out and adds
  the delivery as another commit, so the same pull request updates in place. It never force-pushes, and an identical
  re-delivery still reconciles an existing pull request.
- The forge is detected from the repository `uri` (HTTPS or SSH): GitHub (including GitHub Enterprise Server through
  `GITHUB_SERVER_URL`) or Azure DevOps. There is no `provider` key. Any other URI, such as a GitLab URL, fails before
  any Git operation, so no branch is pushed without a pull request.
- The API token comes from the environment: GitHub `ATMOS_CI_GITHUB_TOKEN`, `ATMOS_PRO_GITHUB_TOKEN` (set by a
  `github/sts` identity), `GITHUB_TOKEN` or `GH_TOKEN`; Azure DevOps `AZURE_DEVOPS_EXT_PAT`.

**Generating a Kustomize component.** A common pattern renders a Kustomize `Component` (a patch that carries a
Terraform-derived value) and commits it as an exact `kustomization.yaml` that a hand-written overlay includes. The
object needs no `metadata.name`: offline validation and the apply gate exempt exactly
`kustomize.config.k8s.io/v1beta1` `Kustomization` and `kustomize.config.k8s.io/v1alpha1` `Component`. A `Component`
with any other apiVersion still requires a name, a name that is given must still be DNS-1123 valid, and the
group/version/kind check still applies. No `validate: false` is needed.

See [Delivery targets](/stacks/components/kubernetes#delivery-targets),
[Publishing through a pull request](/stacks/components/kubernetes#publishing-through-a-pull-request),
[Generating a Kustomize component](/stacks/components/kubernetes#generating-a-kustomize-component-for-gitops),
[File vs. directory delivery](/cli/commands/kubernetes/deploy#file-vs-directory-delivery-split) and
[Git configuration](/cli/configuration/git).

## 5. Cluster access: EKS, AKS and GKE (15%)

### 5.1 EKS: `atmos aws eks update-kubeconfig` and `atmos aws eks token`

`update-kubeconfig` has two engines. The **legacy path** runs the external `aws` CLI (resolved through the toolchain);
the **Go SDK path** authenticates through Atmos Auth and writes the kubeconfig itself.

| Invocation | Engine | Notes |
|---|---|---|
| `update-kubeconfig <component> -s <stack>` | Legacy `aws` CLI | Looks the component up as Terraform first, then Helmfile; runs in that component folder; region from `vars.region` unless `--region` |
| `update-kubeconfig --name <c> --profile <p>` or `--role-arn <arn>` | Legacy `aws` CLI | No stack context needed; exactly one of `--profile` or `--role-arn` (both is an error) |
| `update-kubeconfig --integration <name>` | Go SDK | Runs a named `aws/eks` integration (see 5.4) |
| `update-kubeconfig --name <c> --region <r> --identity <id>` | Go SDK | Only without `--stack`, `--profile` or `--role-arn`; a `--profile` sends it back to the legacy path |

**Per-run overrides.** With `--integration`, `--kubeconfig` and `--alias` are applied to a copy of the integration's
`spec.cluster` settings for that run. `atmos.yaml` is not changed and the integration's other kubeconfig settings
(`mode`, `update`) are kept; the next `atmos auth login` writes to the configured path again.

**The direct SDK path** (`--name --identity`) always merges into the default Atmos kubeconfig
`~/.config/atmos/kube/config` unless `--kubeconfig` is passed. It cannot select `replace` or `error`; those exist only in
an integration's `spec.cluster.kubeconfig.update`.

**`--dry-run` on the SDK paths** still authenticates the identity and calls EKS DescribeCluster, but it skips the
identity's other integrations (no ECR login), writes no file and prints only the cluster, context and user entries it
would add. It is not an offline check.

**Context names.** The EKS context is named after the cluster ARN. Only an explicit realm (`auth.realm` or
`ATMOS_AUTH_REALM`) prefixes it as `<realm>/<cluster ARN>`; a realm Atmos derives automatically changes nothing. An
`alias` replaces the context name entirely.

**`atmos aws eks token --cluster-name <c> --region <r>`** is the exec plugin behind the kubeconfig. It builds the bearer
token locally: it exports the identity's credentials into its own process, unsets `AWS_PROFILE`, and presigns an STS
GetCallerIdentity request bound to the cluster through the `x-k8s-aws-id` header. The token is `k8s-aws-v1.` plus the
base64url-encoded URL, returned as a short-lived ExecCredential. It makes no EKS API call, runs no integrations and
needs no `aws` binary.

See [aws eks](/cli/commands/aws/eks), [update-kubeconfig](/cli/commands/aws/eks/update-kubeconfig),
[aws eks token](/cli/commands/aws/eks-token) and the
[EKS kubeconfig tutorial](/tutorials/eks-kubeconfig-authentication).

### 5.2 AKS: `atmos azure aks update-kubeconfig` and `atmos azure aks token`

`atmos azure aks update-kubeconfig` has two modes, both through the Go SDK and Atmos Auth:

```shell
atmos azure aks update-kubeconfig --integration dev/aks
atmos azure aks update-kubeconfig --cluster-name aks-qa --resource-group rg-qa --identity azure-qa
```

- It accepts `--integration`, `--cluster-name`, `--resource-group`, `-i/--identity`, `--subscription-id`, `--kubeconfig`
  and `--alias`. It has no `--dry-run` (EKS only), no `--region` (AKS clusters are addressed by resource group), no
  `--role-arn`, no `--stack`, and no positional component.
- Without `--integration` it needs all three of `--cluster-name`, `--resource-group` and `--identity`; a call without
  `--identity` fails before Atmos contacts Azure.
- `--subscription-id` is optional: when omitted, Atmos uses the authenticated identity's subscription. The `azure/aks`
  integration behaves the same: `spec.cluster.subscription_id` overrides, otherwise the identity's subscription.
- An `azure/aks` integration requires `spec.cluster.name` and `spec.cluster.resource_group`
  (`integration '<name>' has no resource_group configured`).

**Context and user names.** The default context name is the cluster's full ARM resource ID
(`/subscriptions/<sub>/resourceGroups/<rg>/providers/Microsoft.ContainerService/managedClusters/<name>`), and the exec
user name includes the subscription id, so same-named clusters in different subscriptions get separate entries.
`--alias` replaces the context name.

**`atmos azure aks token`** requests a token for `<server-id>/.default`. Its `--server-id` flag (an internal kubeconfig
exec setting) is written into the exec entry by `update-kubeconfig` from the cluster's credentials; without it the token
command falls back to the well-known AKS server application. When the cluster expects a non-default server application,
Atmos warns that the identity's token may not be accepted. No `kubelogin` is involved.

**Logout and ambiguous entries.** On logout cleanup, an `azure/aks` integration without `subscription_id` finds its
cluster entry by resource-ID suffix. If two entries match (same resource group and name in different subscriptions), it
cannot tell which one it owns; cleanup logs this at debug level and leaves all entries in place instead of failing the
logout. Set `subscription_id` to disambiguate.

See [azure aks](/cli/commands/azure/aks), [aks update-kubeconfig](/cli/commands/azure/aks/update-kubeconfig) and
[azure aks token](/cli/commands/azure/azure-aks-token).

### 5.3 GKE: the `gcp/gke` integration and `atmos gcp gke token`

`atmos gcp gke` has only one subcommand, `token`; there is no `atmos gcp gke update-kubeconfig`. GKE kubeconfig entries
are written by a `gcp/gke` integration when its identity authenticates (for example `atmos auth login`). Atmos calls the
GKE API with the identity's access token and writes only the API endpoint, cluster CA, context and an exec entry that
runs `atmos gcp gke token --identity=<name>` - no `gcloud` and no `gke-gcloud-auth-plugin`.

```yaml
auth:
  integrations:
    qa-gke:
      kind: gcp/gke
      via:
        identity: gcp-qa
      spec:
        cluster:
          name: shop-qa
          project_id: acme-shop-qa
          location: europe-west1      # region, or a zone for zonal clusters
```

- `spec.cluster.name`, `project_id` and `location` are required; `location` is a region for regional clusters or a zone
  for zonal ones.
- Without an alias, the context is named after the cluster resource name,
  `projects/<project>/locations/<location>/clusters/<name>`.
- `atmos gcp gke token` accepts only `-i/--identity`: a GCP access token is not cluster-specific, so there are no
  cluster, project or location flags. The identity is the flag, then `ATMOS_IDENTITY`, then the only configured
  identity; an identity that returns non-GCP credentials fails.

**The GKE endpoint guard.** `auth.require_identity: true` on a native helm component is an opt-in guard for GKE. For
operations that contact the cluster (`apply`, `delete`, `diff` against the release) Atmos requires a resolved identity
and refuses the mutation unless the identity's integrations provisioned the expected GKE endpoint
(`the selected identity did not provision a GKE endpoint`); only a `gcp/gke` integration provides it. `template` and
`diff --from-manifest` are not guarded, and the value must be a YAML boolean.

See [gcp gke](/cli/commands/gcp/gke) and [gcp gke token](/cli/commands/gcp/gke/token).

### 5.4 Connecting cluster access to Atmos Auth

A cluster integration (`aws/eks`, `azure/aks`, `gcp/gke`) is declared under `auth.integrations` in `atmos.yaml` and
linked to an identity with `via.identity`. It runs on **every authentication** of that identity - `atmos auth login`
and any command run with the identity, such as `atmos terraform plan vpc -s qa --identity qa-admin`, also from cached
credentials - and writes the kubeconfig as a side effect. `atmos aws eks token` authenticates with integrations
skipped; `atmos auth validate` and `atmos describe config` never authenticate.

```yaml
# atmos.yaml
auth:
  integrations:
    qa/eks:
      kind: aws/eks
      via:
        identity: qa-admin
      spec:
        cluster:
          name: shop-qa
          region: us-east-2
          alias: shop-qa
          kubeconfig:
            path: "${HOME}/.kube/atmos-qa"
            update: merge     # merge | replace | error
            mode: "0600"
```

**Running one integration explicitly.** `atmos aws eks update-kubeconfig --integration <name>` runs the integration even
when it has `auto_provision: false`, and returns its errors (auto-provisioning during login only logs them). It
authenticates the integration's `via.identity` with that identity's other integrations skipped. An integration bound
only by `via.provider` cannot be run this way (`has no identity configured`).

**Environment.** Kubeconfig integrations contribute `KUBECONFIG` and `KUBE_CONFIG_PATH` (the latter for Terraform's
Kubernetes provider) to the identity's environment, including integrations with `auto_provision: false`. Atmos joins
paths with the OS path-list separator and removes duplicates. `atmos auth exec` and `atmos auth shell` start from the
current process environment, so an existing `KUBECONFIG` stays first and the Atmos kubeconfig is appended;
`atmos auth env` prints only the identity's variables.

**`current-context`.** Every kubeconfig write by an integration or `update-kubeconfig` sets `current-context` to the
context just written, even in `merge` mode. When several cluster integrations run in one login, the last one becomes
current: select clusters with `kubectl --context <name>`, or give each integration an `alias`.

**The exec entry** runs bare `atmos` from `PATH` with `--identity=<name>` in its arguments and `ATMOS_IDENTITY=<name>`
and `ATMOS_CHDIR=<repository directory at write time>` in its env (plus `ATMOS_AUTH_REALM` for an explicit realm), with
`interactiveMode: Never`. A different `ATMOS_IDENTITY` exported in your shell does not change which identity kubectl
uses, and two identities for the same cluster get two separate user entries.

**De-duplication.** Within one Atmos process, auto-provisioned integrations are de-duplicated by target, not by name:
for kubeconfig integrations the key covers the cluster, alias, identity and kubeconfig path, mode and update (plus an
explicit realm); for ECR, the account and region. A target that already ran is skipped on later authentications in the
same process; a failed one is retried.

**Logout.** `atmos auth logout` asks each kubeconfig integration linked to the identity to remove only what it owns:
the contexts it wrote, then clusters and users that no remaining context references. Entries whose exec plugin
authenticates as a different identity are left alone, `current-context` is cleared if it pointed at a removed context,
and the file is deleted only when nothing is left. A cleanup failure does not stop the rest of the logout; the logout is
reported as partial.

**Clusters without a cloud API.** For a local cluster such as k3s, Atmos Auth has nothing to provision: use an `ambient`
identity (no provider) and point the component at the cluster with its `env.KUBECONFIG`. Integrations are declared in
`atmos.yaml` `auth.integrations`, and an `aws/eks` integration only serves EKS clusters.

```yaml
auth:
  identities:
    laptop:
      kind: ambient
components:
  kubernetes:
    demo-app:
      env:
        KUBECONFIG: /home/dev/.kube/k3s.yaml
```

See [Auth configuration](/cli/configuration/auth), [Stack auth](/stacks/auth),
[Kubernetes auth](/stacks/components/kubernetes#auth) and the
[EKS kubeconfig tutorial](/tutorials/eks-kubeconfig-authentication).

## 6. Troubleshooting (10%)

### 6.1 Inspecting rendered values and manifests

Pick the command by what you need to see. All of these run without a cluster:

| Question | Command | What it shows |
|---|---|---|
| Which objects will a kubernetes component send? | `atmos kubernetes render <c> -s <s>` | The final objects, after Kustomize and inline manifests |
| Which objects will a chart produce? | `atmos helm template <c> -s <s>` | The rendered chart, CRDs and hooks included |
| Which values reach the chart? | `atmos helm values <c> -s <s>` | The merged values map (no manifests, no chart defaults) |
| Which `.Values` will Helmfile get? | `atmos helmfile generate varfile <c> -s <s>` | The resolved `vars` in the varfile (no manifests) |
| How did the stack configuration merge? | `atmos describe component <c> -s <s>` | The merged stack sections as configured |

**`describe component` is not a render.** For a kubernetes component it shows `paths` and inline `manifests` after
templates and inheritance (`paths: ["overlays/qa"]`, inherited `vars`), but it never loads files or runs Kustomize, so
`.manifests` stays `null` for a component that uses only `paths`. For a helm component with `values_files`, it shows the
inline `values` and the list of file names but does not load the files, so its `.values` is not what the chart receives;
`atmos helm values` reads the files and merges them.

**`render` re-serializes.** Every object is decoded and written again: keys come out in alphabetical order (`apiVersion`,
`data`, `kind`, `metadata`), comments are dropped and quoting is normalized (`'two'` becomes `two`, while a
numeric-looking string stays quoted as `"1"`). A byte-level comparison with hand-written files, such as those already in
a GitOps repository, shows reordering noise: compare parsed objects instead.

**Order.** The render order is the order `apply` sends objects: inline `manifests` first, then each `paths` entry in
listed order, with the files of a directory sorted by path. Atmos does not move Namespaces or CRDs first the way Helm
does, so render shows whether a Namespace comes before the objects that need it.

**Namespaces.** Render does not fill in a namespace: a namespaced object without `metadata.namespace` renders without
one (unless a Kustomize overlay sets it). The namespace is decided only when Atmos talks to the cluster: the current
kubeconfig context's namespace, else `default`.

**Secrets.** `render` writes every object, Secrets included, with their `data` and `stringData`; only Atmos's generic
output masking applies. `diff`/`plan` print only a Secret's action line, never a diff body, in the terminal and in the
CI summary.

**Render output options:**

| Invocation | Writes |
|---|---|
| `render <c> -s <s>` | One multi-document stream to stdout (or to `render.output.path` when the component configures it) |
| `--output <file>` | One multi-document file |
| `--output-dir <dir>` | `<dir>/manifest.yaml` (for a component without `render.output`) |
| `--output-dir <dir> --split` | One file per object: a 3-digit sequence plus group, version, kind, namespace and name, for example `001_v1_ConfigMap_shop-qa_app-config.yaml` |
| `--split` alone | Error: `--split requires --output-dir` |

`--output` and `--output-dir` are refused with `--all`/`--affected`. When a component configures `render.output.path`,
render writes there and prints only `rendered N Kubernetes object(s) to <path>` on stderr. A non-empty `--output` or
`--output-dir` replaces the configured path for that run, and `--output` also clears a configured `split: true`.

See [helm values](/cli/commands/helm/values), [helm template](/cli/commands/helm/template),
[kubernetes render](/cli/commands/kubernetes/render), [helmfile generate varfile](/cli/commands/helmfile/generate-varfile)
and [describe component](/cli/commands/describe/component).

### 6.2 Diagnosing common errors

**What `atmos validate stacks` catches and what it does not:**

| Reported | Not reported (fails later, or never) |
|---|---|
| Helm `namespace: 5` (a number; quote it) | A helm component with no `chart` (fails when a helm command runs) |
| `auth.require_identity: "true"` (must be a boolean) | Kubernetes `paths` that do not exist (fails at render) |
| A Helmfile `auth` written as a string | Helm `values_files` that do not exist (fails at render or `helm values`) |
| Unquoted `kube_version: 1.30` | `release.wait.jobs: true` without `watcher`/`legacy` (fails even in `helm values`) |
| `validate: "false"` (must be a boolean) | Unknown keys in `atmos.yaml` component blocks (silently dropped) |
| A kubernetes `provider` other than `kubectl`/`kustomize` | |
| `command` on a kubernetes component; `manifests` on a helm component; `values` or `chart` on a Helmfile component | |

**A component that "does not exist".** A misspelled type key such as `components: helmfiles:` is ignored silently:
`atmos validate stacks` passes, `atmos list components` shows nothing, and only `atmos describe component` fails with
`Could not find the component ... in the stack ...`. Check the type key first.

**`atmos auth validate` does not check integrations.** With or without `--stack`, it checks logs, providers,
identities and identity chains. An integration with an unknown kind, a missing EKS `region`, an invalid `update` mode or
a `via.identity` that does not exist still reports `Authentication configuration is valid`; such errors surface only
when the integration runs (login, auto-provisioning, `--integration`).

**Kubeconfig paths.** Atmos expands `$VAR` and `${VAR}` and a leading `~` in a kubeconfig path (integration
`spec.cluster.kubeconfig.path` or `--kubeconfig`). `$HOME` and `${HOME}` always resolve through the OS home directory,
also on Windows. Any other unset variable is an error (`unresolved environment variable(s) [...] in kubeconfig path`)
instead of silently writing to a wrong path.

**Kubeconfig permissions.** `spec.cluster.kubeconfig.mode` is an octal string (default `"0600"`). Atmos enforces it on
every write, also when nothing changed, so a kubeconfig a user changed to `0640` goes back to `0600` at the next login;
set `mode: "0640"` to keep group read. A value that is not octal (for example `"rw-r--r--"`) fails when the integration
runs (`invalid kubeconfig mode`). The mode is not enforced on Windows.

**`update: error` conflicts.** With `spec.cluster.kubeconfig.update: error`, a write fails when the kubeconfig already
holds a cluster, context or user of the same name with different content (an entry from another tool, or another
identity's alias). Re-running the same integration is not an error: identical entries pass, and only a different
`ATMOS_CHDIR` exec value is ignored. `replace` overwrites the whole file with only this cluster.

**Token command errors:**

- `atmos aws eks token` picks the identity from `--identity`, then `ATMOS_IDENTITY`, then the only configured identity.
  It does not read `default: true`, so with several identities and neither the flag nor the variable it fails with
  `no identity specified and no default identity found`. Entries written by Atmos always pass `--identity`; the error
  shows up with hand-written exec entries.
- If the `ATMOS_CHDIR` directory recorded in an exec entry no longer exists (the repository moved), only the three token
  commands (`aws eks token`, `azure aks token`, `gcp gke token`) tolerate it: they warn and run from the current
  directory. Any other command with a missing chdir fails. Re-run `atmos auth login` from the new location.

**AKS invocations that fail before Azure is contacted:** `update-kubeconfig --cluster-name <c> --resource-group <rg>`
without `--identity`, and `update-kubeconfig <component> -s <stack>` (no positional component, no `--stack`). With
`--integration`, or with all three direct-mode flags, Atmos authenticates and calls Azure.

**Other errors and their causes:**

| Error | Cause and fix |
|---|---|
| `helm component is missing a 'chart' reference` | No `chart` after inheritance; set it on the component or its abstract base |
| `... is not a valid chart repository or cannot be reached` | One of the merged repositories is unreachable; every repository is set up before template, diff and apply |
| `helm wait_for_jobs requires watcher or legacy wait strategy` | `release.wait.jobs: true` without a matching `wait.strategy` |
| `failed to read Helm values file "<f>"` | A `values_files` entry relative to the wrong directory, or a generated file with `auto_generate_files` off |
| `failed to stat Kubernetes path "<p>"` | A `paths` entry that does not exist (or a `generate` file not written) |
| `manifest path escapes the component directory` | A relative `paths` entry with `..` |
| `ambiguous component path` (exit 2) | A Helmfile path argument matches more than one component; use the component name |
| `helmfile kubeconfig path is required` / `helmfile cluster name is required` | `use_eks: true` without `kubeconfig_path` / without a cluster name source |
| `namespaces "<name>" not found` from `validate --server` | The Namespace is in the same set; apply it first or validate offline |

**General approach** (from the debugging guide): inspect `atmos describe config` from the same directory, profile and
environment as the failing command; trace a value with `atmos describe component <c> -s <s> --provenance`; isolate
template and function processing with `--process-templates=false` and `--process-functions=false`; then run the
offline render commands from 6.1 before anything touches a cluster.

See [Common errors](/troubleshoot/errors), [Debugging](/troubleshoot/debugging),
[helm usage](/cli/commands/helm/usage), [kubernetes usage](/cli/commands/kubernetes/usage) and
[Helmfile configuration](/cli/configuration/components/helmfile).

## Key Concepts Cheat Sheet

### Component types

| Concept | Remember |
|---|---|
| `helmfile` | External `helmfile` binary; `vars` become `.Values` through a varfile; no `chart`, `values`, `generate` |
| `helm` | Helm Go SDK, no binaries; `values` is the chart values; `vars` are template context only |
| `kubernetes` | Go clients, no `kubectl`/`kustomize`; no `command`; only type with inline `manifests` |
| Prefer | Native `helm` for new charts; Helmfile for state files with `needs`/selectors, environments, Helmfile hooks |
| Kustomize `helmCharts` | Not supported (no enable-helm); use a `helm` component |
| helm-diff | Helmfile `diff`/`apply`/`deploy` need the plugin; native `atmos helm diff` embeds it |
| GitOps chart delivery | Native helm `provision.targets` + `atmos helm deploy --target` |
| `atmos.yaml` unknown keys | Dropped silently (`components.helm.release`, `components.kubernetes.command`) |
| Base paths | Relative to Atmos `base_path`; folder is `metadata.component` |
| Profile repositories | Replace the base list, not merged by name |
| `auto_generate_files` | Per type, default `false` |
| `atmos.yaml` `env` | Lowest `env` layer for every type |

### Stacks

| Concept | Remember |
|---|---|
| Helm `values` order | `helm.values`, bases, component, then `helm.overrides.values` on top |
| Lists (`paths`, `plugins`, `repositories`) | Replace by default (`list_merge_strategy`) |
| `chart` | Required on the merged component; inheritable from an abstract base |
| `null` vs `!unset` | Null removes the chart default; `!unset` restores it |
| Type-level `kubernetes:` | No `overrides`, `command`, `values` |
| Type-level `helm:` | No `namespace`, `chart`, `values_files` |
| Root `generate` | Terraform, helm, kubernetes; not Helmfile |
| Root `metadata` | `labels`, `tags`, `custom`, `enabled`, `locked`; component wins |
| `kubernetes.hooks` | Merged with root hooks; does not reach helm |
| Hook events | `deploy` matches `apply`, `plan` matches `diff` |

### Bulk and CI

| Concept | Remember |
|---|---|
| Selection flags | Replace the component argument; tags/labels narrow; `--all` and `--affected` exclusive |
| Helmfile | No `--all`/`--affected`/`--tags`/`--labels` |
| Kubernetes `--affected` | Dependencies always added; dependents with `--include-dependents` |
| Bulk execution | Sequential, topological, stops at first failure; skips abstract and disabled |
| Value overrides in bulk | Same override on every matched release |
| CI | Summary-only; Secrets omitted from the Kubernetes Diff block |
| CI templates | `helm.diff` for plan, `helm.template` for render, `helmfile.apply` for sync/deploy; no `kubernetes` key |

### Helmfile

| Concept | Remember |
|---|---|
| Executable precedence | `atmos.yaml`, `helmfile.command`, base, component, `overrides.command`, `--command` |
| Command line | `helmfile --state-values-file <f> <global options> <sub> <native args>` |
| `deploy` | Alias of `apply` (not `sync`) |
| Path argument | Matches name or `metadata.component`; needs `--stack`; ambiguous exits 2 in CI |
| `--dry-run` | Prints the command; no auth, plugins, sources, hooks, varfile or Helmfile |
| Varfile | `<stack>-<instance>.helmfile.vars.yaml`, YAML, `0644`, in the component folder; kept on failure |
| Env | `STACK`, `ATMOS_BASE_PATH`, merged `env`; context vars only if unset |
| `use_eks` | Default `false`; then `kubeconfig_path` required |
| Cluster name | `--cluster-name`, `cluster_name`, `cluster_name_template`, `cluster_name_pattern` |
| AWS auth | `--identity`, then `helm_aws_profile_pattern`; neither is an error |
| Sources | Just in time; `metadata.component` folder; `?ref=` only if absent; `ttl: 0s` always re-pulls |
| Secrets | `env` plus `requiredEnv`, never `vars` |

### Helm

| Concept | Remember |
|---|---|
| Release name | Last segment of the component name, unless `name:` |
| Namespace | Default `default`; `create_namespace` default `true` |
| `diff` baseline | `--from-manifest`, `--against=target`, deployed release |
| `apply --dry-run` | Needs the cluster (server-side dry run) |
| `kube_version` | Quoted string |
| `--api-versions` | Replaces `api_versions`; missing APIs silently omit objects |
| Repositories | All merged repos set up before template/diff/apply; `values` and `delete` skip |
| Repository config | Atmos XDG location unless `HELM_REPOSITORY_CONFIG`/`HELM_REPOSITORY_CACHE` |
| OCI credentials | Helm registry config, Docker fallback; not `repositories` |
| Values order | `values_files`, inline (with `helm.values`), CLI `-f`, `--set-json`, `--set`, `--set-string`, `--set-file`, `--set-literal` |
| `helm values` | Offline; no chart defaults, no `vars`, no `env`; one component |
| `values_files` change | Affected with reason `stack.values_files` |
| Release defaults | `hookOnly`, `history.max: 10`, `on_failure: keep`, `install.crds: create` |
| Recovery on failure | Derives `watcher` from `hookOnly` with a warning |
| `wait.jobs` | Needs `watcher`/`legacy`; fails even `helm values` |
| Target precedence | `--target`, `provision.default`, implicit `cluster` |
| External target | Lifecycle ignored; lifecycle flags are an error |
| Plugins | Never run by native operations; `atmos helm plugin install --component`; no `3.9.x` |

### Kubernetes

| Concept | Remember |
|---|---|
| Aliases | `k8s`; `plan` = `diff`; `deploy` = `apply`; `destroy` = `delete` |
| Diff noise stripped | `status`, `managedFields`, `resourceVersion`, `uid`, `generation`, `creationTimestamp` |
| Apply | Server-side apply, manager `atmos`, force |
| Pruning | None |
| `validate` | Offline structural; `--server` per object dry run; gate before apply |
| `validate: false` | Skips offline checks and the apply gate; not `--server`; must be boolean |
| Sources of objects | Inline first, then `paths` in order; directories sorted by path |
| Directory walk | `.yaml`/`.yml`/`.json` any case; last extension only; skips `.git` |
| Templates | In stack values only, never inside `paths` files |
| `kubectl` provider | Does not build `kustomization.yaml` |
| `render.output` | `split: true` directory, else one file |
| `--target` | `apply` and `deploy` only |
| Git target `path` | Relative to the deployment repo root; not empty or root; no `..` |
| `split` inference | `.yaml`/`.yml`/`.json` file name means one file |
| PR head | `atmos/<target>/<stack>/<component>`; updates in place; no force-push |
| Forge | GitHub or Azure DevOps from the `uri`; others fail first |
| Nameless objects | Only `Kustomization` v1beta1 and `Component` v1alpha1 |

### Cluster access

| Concept | Remember |
|---|---|
| EKS legacy path | Component and stack, or `--name` with `--profile`/`--role-arn`; runs `aws` |
| EKS SDK path | `--integration`, or `--name --region --identity` without stack/profile/role |
| Direct SDK kubeconfig | Merges into `~/.config/atmos/kube/config` |
| `--integration` overrides | `--kubeconfig`, `--alias` per run; `atmos.yaml` unchanged |
| EKS `--dry-run` | Authenticates and calls DescribeCluster; writes nothing |
| `aws eks token` | Local STS presign, unsets `AWS_PROFILE`, no integrations |
| Context names | EKS ARN; AKS ARM resource ID; GKE `projects/.../clusters/<name>`; alias replaces |
| AKS | `--subscription-id` optional; integration needs `name` and `resource_group`; no `--dry-run`/`--region`/`--stack` |
| AKS token | `<server-id>/.default` |
| GKE | Only `token`; integration needs `name`, `project_id`, `location` |
| `require_identity` | GKE endpoint guard; live helm operations only; boolean |
| Integrations run | On every authentication of the identity; not on `eks token`, `auth validate` |
| Env | `KUBECONFIG` and `KUBE_CONFIG_PATH`; existing `KUBECONFIG` first in `auth exec`/`shell` |
| `current-context` | Always set to the last written context |
| Exec entry | Bare `atmos`, `--identity`, `ATMOS_CHDIR`, `interactiveMode: Never` |
| Local clusters | `ambient` identity plus component `env.KUBECONFIG` |
| `auth validate` | Does not check integrations |
| Kubeconfig mode | Octal, default `"0600"`, enforced on every write |
| `update: error` | Fails only on differing same-name entries |
