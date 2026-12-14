# Atmos Certified Specialist - Kubernetes (ACS-K8S-001) - Practice Exam 4 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 fixture: q0121 -->

The platform team wants the `ingress-routes` Kubernetes component in `staging` to use a pinned kubectl build, so
it adds `command` to the component:

```yaml
components:
  kubernetes:
    ingress-routes:
      command: /usr/local/bin/kubectl-1.31
      provider: kubectl
      paths:
        - routes
```

What does `atmos validate stacks` report?

- a) Success, and `atmos kubernetes apply` later runs the pinned kubectl binary for this component
- **b) An error: `command` is not an allowed key on a kubernetes component** <-
- c) Success, because `command` is accepted on every component type and only ignored here
- d) An error, because `provider: kubectl` must name the full path of the kubectl binary

> **Explanation:** Kubernetes components have no `command` key, so schema validation fails with
> `additionalProperties 'command' not allowed`. Atmos renders and applies manifests through Go libraries and never
> runs a kubectl or kustomize binary for these components, so there is nothing to pin. The key is not silently
> ignored, and `provider` names a manifest behavior (`kubectl` or `kustomize`), not a binary path.

---

### Question 2
<!-- objective: 5.1 -->

An engineer wants to preview a kubeconfig change before writing it:

```shell
atmos aws eks update-kubeconfig --integration=prod/eks --dry-run
```

The `prod-admin` identity behind the integration also has an auto-provisioned `aws/ecr` integration. Which
statement describes this dry run?

- a) It runs offline: it neither authenticates the identity nor calls the EKS API
- b) It skips the kubeconfig write, but the identity's ECR login still runs during authentication
- c) It prints the whole kubeconfig file as it would look after the merge, other users included
- **d) It authenticates and describes the cluster, then prints only the entries it would add** <-

> **Explanation:** On the Go SDK paths, a dry run still authenticates the identity and calls EKS to read the cluster
> endpoint and certificate, but it skips the identity's auto-provisioned integrations, so no ECR login runs, and it
> writes no file. It prints only the cluster, context and user entries it would merge, not the rest of the
> kubeconfig, so other users' credentials never reach the terminal.

---

### Question 3
<!-- objective: 3.1 -->

The stack adds a second instance of the `checkout` Helm component for a canary rollout:

```yaml
components:
  helm:
    checkout-canary:
      metadata:
        component: checkout
        inherits:
          - checkout
      values:
        canary: true
```

Neither component sets `name`, and the chart's `Chart.yaml` has `name: shop-checkout`. Which Helm release does
`atmos helm apply checkout-canary -s prod` install or upgrade?

- **a) `checkout-canary`, the component name given on the command line** <-
- b) `checkout`, the component folder selected by `metadata.component`
- c) `shop-checkout`, the chart name from `Chart.yaml`
- d) `prod-checkout-canary`, the stack name plus the component name

> **Explanation:** Without a `name` field, the release name is the last path segment of the component name passed to
> the command, here `checkout-canary`. `metadata.component` selects the component folder, not the release, the
> chart's own name is not used, and the stack name is not added. Set `name` to pin the release when a component
> instance is renamed or cloned.

---

### Question 4
<!-- objective: 6.1 fixture: q0124 -->

The `web` Kubernetes component in `staging` renders a ConfigMap and a Service and has no `render` section. A CI job
runs:

```shell
atmos kubernetes render web -s staging --output-dir rendered
```

What does the job find?

- a) One file per object in `rendered`, such as `ConfigMap-web-settings.yaml` and `Service-web.yaml`
- **b) A single `rendered/manifest.yaml` file that holds both objects as a multi-document stream** <-
- c) One file per object, numbered in render order, such as `001_v1_ConfigMap_web_web-settings.yaml`
- d) An error, because `--output-dir` is valid only when `--split` is also given

> **Explanation:** Without `--split`, `--output-dir` writes one `manifest.yaml` in that directory. Adding `--split`
> writes one file per object, named with a three-digit sequence in render order followed by the API version, kind,
> namespace and name, as in the numbered option; plain kind and name file names are never used. `--output-dir` works
> alone, and it is `--split` that requires `--output-dir`.

---

### Question 5
<!-- objective: 3.2 -->

The native Helm component `svc` keeps a chart inside its component folder:

```text
components/helm/svc/
  charts/app/Chart.yaml
  charts/app/templates/deployment.yaml
```

The stack sets `chart: charts/app`, with no leading `./`, and no `repository` or `repositories`. Which chart does
`atmos helm template svc -s dev` render?

- a) None: without a leading `./`, `charts/app` is read as chart `app` in a repository named `charts`
- **b) The local chart in `components/helm/svc/charts/app`, because that path exists in the component folder** <-
- c) The chart at `charts/app` relative to the directory the command runs from, not the component folder
- d) None: a chart in a subfolder needs `chart: .` plus a `values_files` entry for that folder

> **Explanation:** A relative `chart` is resolved against the component directory, and Atmos treats it as local when
> it starts with `.` or when the path exists there, so `charts/app` renders the chart in
> `components/helm/svc/charts/app` without a `./` prefix. A `repo/chart` reference is assumed only when no such path
> exists. The working directory is not the base for relative charts, and `values_files` has nothing to do with
> locating the chart.

---

### Question 6
<!-- objective: 3.2 -->

The local chart of the `portal` Helm component declares a library chart in its `Chart.yaml`:

```yaml
dependencies:
  - name: common
    version: 2.x.x
    repository: https://charts.example.com/library
```

The chart's `charts/` folder is empty. What happens with `atmos helm diff portal -s dev`?

- a) Atmos downloads `common` before every diff, so nothing needs preparing
- b) The diff renders without `common`, because missing library charts are skipped
- c) It fails; `atmos helm values portal -s dev --dependency-update` fetches it
- **d) It fails fast; rerun with `--dependency-update` or run `helm dependency build` first** <-

> **Explanation:** Atmos checks the declared dependencies before rendering and stops with a hint to run
> `helm dependency build` or pass `--dependency-update`. That flag fetches missing dependencies, which can contact the
> dependency repositories and writes into the chart's `charts/` folder and lock file. Nothing is fetched by default,
> a missing library chart is an error rather than skipped, and `atmos helm values` has no `--dependency-update` flag.

---

### Question 7
<!-- objective: 5.2 -->

Two teams own AKS clusters that are both named `aks-main`, in different subscriptions. With no `auth.realm` and no
`--alias`, an engineer runs `atmos azure aks update-kubeconfig` for both clusters into the same kubeconfig. Which
statement is correct?

- **a) Each context is named after the cluster's ARM resource ID, so both entries are kept** <-
- b) Both contexts are named `aks-main`, so the second write replaces the first one
- c) Contexts are named `<resource group>/aks-main`, so they collide when the groups match
- d) The second run fails, because a kubeconfig cannot hold two clusters with one name

> **Explanation:** The default context name is the cluster's full ARM resource ID, which includes the subscription,
> and the exec user name includes the subscription ID too, so same-named clusters in different subscriptions get
> separate entries. Neither the bare cluster name nor a resource-group form is the default, so nothing is overwritten
> and nothing fails. `--alias` replaces the context name when a shorter one is wanted.

---

### Question 8
<!-- objective: 2.1 fixture: q0128 -->

`atmos.yaml` sets `components.helmfile.command: helmfile`, and the `cert-manager` component sets
`command: /usr/local/bin/helmfile-0.169`. To try a new Helmfile release once, an engineer runs:

```shell
atmos helmfile diff cert-manager -s qa --command=/opt/tools/helmfile-1.1
```

Which executable runs, and what changes afterwards?

- a) `/usr/local/bin/helmfile-0.169`, because the component's `command` wins over flags
- **b) `/opt/tools/helmfile-1.1` for this run only; the configured values stay as they were** <-
- c) `/opt/tools/helmfile-1.1`, and it becomes the default for later runs as well
- d) Both are tried: the flag value first, then the component's `command` if missing

> **Explanation:** `--command` selects the executable for one invocation and overrides both the `atmos.yaml` setting
> and the component's `command`, including inherited or templated values. It does not change any configuration, and
> Atmos does not fall back to another executable. `--helmfile-command` is a compatibility alias, and the two flags
> cannot be combined in one run.

---

### Question 9
<!-- objective: 1.2 fixture: q0129 -->

`atmos.yaml` turns on file generation for Terraform and says nothing about it for Kubernetes:

```yaml
components:
  terraform:
    base_path: "components/terraform"
    auto_generate_files: true
  kubernetes:
    base_path: "components/kubernetes"
```

The `dev` stack defines the Kubernetes component `namespaces` with a `generate` section that holds the inline
manifest `ns.yaml`, and `paths: [ns.yaml]`. The component folder has no `ns.yaml`. What does
`atmos kubernetes render namespaces -s dev` do?

- a) Writes `ns.yaml` into the component folder and renders it, because the Terraform switch enables generation for every component type
- b) Renders the inline `generate` content without writing a file, because render never touches the component folder
- **c) Fails with `failed to stat Kubernetes path "ns.yaml"`, because Kubernetes file generation is off by default** <-
- d) Renders nothing and exits 0, because a missing path is skipped with a warning

> **Explanation:** `auto_generate_files` is a per-type switch that defaults to `false`, and the Terraform setting does
> not apply to Kubernetes components. With `components.kubernetes.auto_generate_files` unset, Atmos does not write the
> `generate` files before render, so the listed path does not exist and render fails with
> `failed to stat Kubernetes path "ns.yaml"`. Setting `components.kubernetes.auto_generate_files: true` makes Atmos
> write `ns.yaml` into the component folder before render, diff, apply, deploy and delete. Render never treats
> `generate` content as a manifest by itself, and a missing path is an error, not a warning.

---

### Question 10
<!-- objective: 4.1 -->

The `feature-flags` Kubernetes component used to render two ConfigMaps, `flags` and `legacy-flags`. A pull request
deletes `legacy-flags` from its `manifests`, and the pipeline runs `atmos kubernetes diff` and then
`atmos kubernetes apply` for the component. What happens to the live `legacy-flags` ConfigMap?

- a) Apply deletes it, because objects that are no longer rendered are pruned like `kubectl apply --prune`
- b) Diff reports it as a pending deletion, and the following apply removes it from the cluster
- **c) It stays in the cluster; diff does not mention it and apply leaves it alone** <-
- d) It stays until the next `atmos kubernetes delete`, which removes every object Atmos ever applied

> **Explanation:** Native Kubernetes components have no pruning or inventory: apply patches only the objects rendered
> now, and diff compares only those objects, so a removed object is neither reported nor deleted. `delete` also
> renders the current manifests and deletes those objects by name and namespace, so it would not touch
> `legacy-flags` either. Delete the object with Atmos while it is still in the manifests, or remove it by hand.

---

### Question 11
<!-- objective: 4.2 fixture: q0131 -->

The Kubernetes component `catalog-sync` (`provider: kubectl`) sets:

```yaml
paths:
  - manifests
  - extra/standalone.yaml.tmpl
```

Each file below, relative to the component folder, holds one valid ConfigMap. Which TWO files' ConfigMaps appear in
the output of `atmos kubernetes render catalog-sync -s dev`? (Select TWO)

- **a) `extra/standalone.yaml.tmpl`** <-
- b) `manifests/legacy.yaml.tmpl`
- **c) `manifests/flags.YML`** <-
- d) `manifests/readme.txt`
- e) `manifests/.git/stray.yaml`

> **Explanation:** A file listed directly in `paths` is loaded whatever its extension, so `extra/standalone.yaml.tmpl`
> is included. Inside a listed directory, Atmos walks for `.yaml`, `.yml` and `.json` files and matches the extension
> case-insensitively, so `flags.YML` is included. Only the last extension counts during the walk, so
> `legacy.yaml.tmpl` and `readme.txt` are skipped, and `.git` directories are skipped entirely.

---

### Question 12
<!-- objective: 6.2 fixture: q0132 -->

A new EKS integration was added to `atmos.yaml`:

```yaml
auth:
  integrations:
    prod/eks:
      kind: aws/eks
      via:
        identity: prod-platform
      spec:
        cluster:
          name: prod-main
          kubeconfig:
            update: overwrite
```

The spec has no `region`, and `overwrite` is not a valid update mode. What does `atmos auth validate` report?

- a) An error for the missing `region`, which every `aws/eks` integration needs
- **b) That the configuration is valid; the errors appear only when the integration runs** <-
- c) An error that the `update` mode must be `merge`, `replace` or `error`
- d) Valid without `--stack`, but `atmos auth validate --stack prod` reports both errors

> **Explanation:** `atmos auth validate`, with or without `--stack`, checks logs, providers, identities and identity
> chains, but not `auth.integrations`. A missing `region`, an invalid `update` mode, an unknown kind or a
> `via.identity` that does not exist surface only when the integration runs: during login, auto-provisioning or an
> `--integration` command. Both problems are real errors at that point, which is why the other options look
> plausible.

---

### Question 13
<!-- objective: 2.2 -->

A Helmfile component sets these vars, expecting Helm to roll back failed upgrades:

```yaml
components:
  helmfile:
    payments:
      vars:
        atomic: true
        wait: true
        replicas: 3
```

Its `helmfile.yaml` maps only `replicaCount: {{ .Values.replicas }}` into the release values. What effect do `atomic`
and `wait` have on `atmos helmfile apply payments -s prod`?

- **a) None until `helmfile.yaml` uses them, for example `atomic: {{ .Values.atomic }}`** <-
- b) Atmos adds `--atomic` and `--wait` to the Helmfile command for this component
- c) Each release receives them as chart values, and Helm treats them as upgrade flags
- d) Atmos moves them to `settings`, where Helmfile reads release options by itself

> **Explanation:** Atmos writes the component's `vars` to a varfile and passes it to Helmfile with
> `--state-values-file`, so they exist only as `.Values` in `helmfile.yaml` and reach a release only where the
> template maps them. Atmos does not turn any var into a Helmfile or Helm flag, unmapped values are not passed to the
> charts, and nothing from `settings` is written to the varfile.

---

### Question 14
<!-- objective: 3.3 fixture: q0134 -->

The stack sets `values.workers: 2` on the Helm component `queue-worker`, and `hotfix.yaml` contains `workers: 9`. An
engineer runs:

```shell
atmos helm values queue-worker -s prod -f hotfix.yaml --set workers=4 --set-json 'workers=6'
```

Which `workers` value is printed?

- a) `6`, because the flag given last on the command line wins
- b) `9`, because values files override the `--set` style flags
- c) `2`, because stack values take precedence over runtime overrides
- **d) `4`, because `--set` is applied after `--set-json` in any order** <-

> **Explanation:** Runtime overrides are layered over the stack values in Helm's fixed order: `-f` files, then
> `--set-json`, then `--set`, then `--set-string`, `--set-file` and `--set-literal`. Their position on the command line
> does not matter, so `--set workers=4` beats both `--set-json` and the file. The stack values are the base that every
> runtime override replaces.

---

### Question 15
<!-- objective: 4.1 fixture: q0135 -->

The component `session-cache` renders a Namespace `cache` and then a ConfigMap named `Session_Cache`, which is not a
valid Kubernetes object name. `atmos kubernetes render session-cache -s qa` printed both objects without an error.
The engineer then runs `atmos kubernetes apply session-cache -s qa`. What happens?

- **a) Apply fails on the ConfigMap name before anything is sent to the cluster** <-
- b) The Namespace is created, and then the API server rejects the ConfigMap
- c) Both objects are applied, because render has already accepted them
- d) Apply sends both objects and reports the API server error as a warning

> **Explanation:** Apply and deploy run the same offline structural checks as `atmos kubernetes validate` before they
> contact the cluster or deliver to a provision target, so the invalid name stops the run and the Namespace is not
> created either. Render only builds and prints the manifests, which is why it succeeded. Nothing reaches the API
> server, so there is no server error to downgrade.

---

### Question 16
<!-- objective: 5.3 fixture: q0136 -->

An engineer writes kubeconfig exec entries by hand for two GKE clusters in different projects and regions, both
accessed with the Atmos identity `gke-deployer`. Which arguments should each entry pass to `atmos gcp gke token`?

- a) `--cluster-name` and `--location`, as each token is scoped to one cluster
- b) `--project` and `--cluster-name`, to match the token to the cluster's project
- c) `--stack`, so Atmos picks the identity from the component's `auth` section
- **d) The same `--identity gke-deployer` for both, as the command has no cluster flags** <-

> **Explanation:** `atmos gcp gke token` accepts only `-i/--identity`, because a GCP access token is not tied to one
> cluster; the endpoint and certificate come from the kubeconfig cluster entry. It has no cluster, project, location
> or stack flags. Without `--identity`, it uses `ATMOS_IDENTITY` or the only configured identity.

---

### Question 17
<!-- objective: 3.3 fixture: q0137 -->

A release engineer wants the merged chart values of every Helm component in stack `dev` for a review. Which statement
about `atmos helm values` is correct?

- **a) It takes one component at a time; it has no `--all` or selector flags** <-
- b) `atmos helm values --all -s dev` prints the values of every Helm component
- c) `atmos helm values -s dev --tags review` prints the values of tagged components
- d) `atmos helm values -s dev --affected` prints values only for changed components

> **Explanation:** `atmos helm values` emits a single pipeable YAML document, so it takes exactly one component plus
> `--stack` and the value-override flags (`-f`, `--set` and its variants). It has no `--all`, `--affected`, `--tags`
> or `--labels`, unlike `atmos helm template` or `atmos helm apply`, so a review across components calls it once per
> component.

---

### Question 18
<!-- objective: 5.4 -->

An engineer's shell has `KUBECONFIG=/home/dev/.kube/work.yaml`. The identity `dev-admin` has an EKS integration that
writes Atmos's kubeconfig. The engineer runs `atmos auth exec --identity dev-admin -- kubectl config get-contexts`.
What is `KUBECONFIG` in the kubectl process?

- a) Only the Atmos kubeconfig path, because Atmos replaces the existing value
- **b) `/home/dev/.kube/work.yaml`, then the Atmos kubeconfig path appended to it** <-
- c) The Atmos kubeconfig path first, then `/home/dev/.kube/work.yaml` after it
- d) `/home/dev/.kube/work.yaml` unchanged; only `KUBE_CONFIG_PATH` gets the Atmos path

> **Explanation:** `atmos auth exec` and `atmos auth shell` start from the current environment, and kubeconfig
> integrations add their path to `KUBECONFIG` and `KUBE_CONFIG_PATH` with the OS path-list separator, skipping
> duplicates. The existing value stays first and the Atmos path is appended, so nothing is replaced or reordered.
> `atmos auth env` prints only the identity's own variables, so its `KUBECONFIG` holds only the integration paths.

---

### Question 19
<!-- objective: 3.2 -->

Which TWO `chart` settings are valid ways for a native Helm component to use a remote chart? (Select TWO)

- **a) `chart: oci://ghcr.io/acme/charts/app` with `version: "1.2.3"`** <-
- b) `chart: ingress-nginx` with only a `repositories` entry named `ingress-nginx`
- **c) `chart: ingress-nginx` with `repository: https://kubernetes.github.io/ingress-nginx`** <-
- d) `chart: acme/charts/app` with a `repositories` entry named `acme/charts`
- e) `chart: git::https://github.com/acme/charts//app?ref=v1.0.0`

> **Explanation:** An `oci://` reference with a `version`, and a bare chart name with an explicit `repository` URL,
> are both documented remote sources. A bare name is not looked up in `repositories` (only `repo/chart` references
> are), repository names cannot contain `/`, and a go-getter `git::` URL is not a Helm chart reference. To use a chart
> from Git, fetch it into the component folder with `source` or vendoring and set `chart: .`.

---

### Question 20
<!-- objective: 1.3 fixture: q0140 -->

A stack manifest has a top-level `helm:` section with defaults for every native Helm component in the stack. Which
THREE keys can that section contain? (Select THREE)

- **a) `values`, for chart values shared by every Helm component** <-
- b) `namespace`, for the namespace that every release installs into
- **c) `release`, for lifecycle settings such as the timeout** <-
- d) `chart`, for a chart that components use unless they set their own
- **e) `repositories`, for chart repositories every component can use** <-
- f) `values_files`, for values files that every component loads first

> **Explanation:** The type-level `helm` section accepts `values`, `release` and `repositories`, among other keys such
> as `vars`, `env` and `plugins`, and every Helm component in the stack inherits them. `namespace`, `chart` and
> `values_files` are per-component fields, so `atmos validate stacks` rejects them under `helm:` with
> `additionalProperties ... not allowed`; set them on an abstract base component and use `metadata.inherits` instead.

---

### Question 21
<!-- objective: 1.2 fixture: q0141 -->

`atmos.yaml` contains:

```yaml
env:
  TRACE_LEVEL: warn
  TEAM: sre
```

The `uat` stack manifest contains:

```yaml
kubernetes:
  env:
    TRACE_LEVEL: verbose
components:
  helm:
    billing:
      chart: oci://registry.example.com/charts/billing
      version: "2.0.1"
  kubernetes:
    frontend:
      env:
        TEAM: web
```

The `frontend` component also defines its manifests. Which `env` does `atmos describe component` show for each
component?

- a) `billing`: empty; `frontend`: `TEAM: web`, `TRACE_LEVEL: verbose`
- b) `billing`: `TEAM: sre`, `TRACE_LEVEL: verbose`; `frontend`: `TEAM: web`, `TRACE_LEVEL: verbose`
- **c) `billing`: `TEAM: sre`, `TRACE_LEVEL: warn`; `frontend`: `TEAM: web`, `TRACE_LEVEL: verbose`** <-
- d) `billing`: `TEAM: sre`, `TRACE_LEVEL: warn`; `frontend`: `TEAM: sre`, `TRACE_LEVEL: warn`

> **Explanation:** The `env` section of `atmos.yaml` is the lowest layer of every component's `env`, native Helm and
> Kubernetes components included, and the stack, type-level and component `env` override it key by key.
> `kubernetes.env` applies only to Kubernetes components, so `billing` keeps `warn`, while `frontend` gets `verbose`
> from `kubernetes.env` and `web` from its own `env`. The global layer neither skips these types nor overrides
> component values.

---

### Question 22
<!-- objective: 2.2 -->

In stack `prod`, the Helmfile component `ingress-internal` sets `metadata.component: ingress`, and
`components.helmfile.base_path` is `components/helmfile`. Where does `atmos helmfile apply ingress-internal -s prod`
write the varfile that it passes to Helmfile?

- **a) `components/helmfile/ingress/prod-ingress-internal.helmfile.vars.yaml`** <-
- b) `components/helmfile/ingress/prod-ingress.helmfile.vars.yaml`
- c) `components/helmfile/ingress-internal/prod-ingress-internal.helmfile.vars.yaml`
- d) `./prod-ingress-internal.helmfile.vars.json` in the current directory

> **Explanation:** The varfile is named `<stack>-<component instance>.helmfile.vars.yaml` and is written into the
> component's folder, which `metadata.component` selects. Because the instance name is part of the file name,
> instances that share the `ingress` folder do not overwrite each other. The file is YAML, not JSON, and only
> `atmos helmfile generate varfile` with `--file` writes to a path you choose.

---

### Question 23
<!-- objective: 3.4 fixture: q0143 -->

The Helm component `db-migrate` sets:

```yaml
release:
  timeout: 30m
  wait:
    jobs: true
```

The component sets no other `release` keys. What does `atmos helm values db-migrate -s staging` do?

- a) It prints the values; the wait settings are checked only when `atmos helm apply` runs
- b) It prints the values, and Atmos switches the wait strategy to `watcher` for the Jobs
- **c) It fails, because waiting for Jobs requires a `watcher` or `legacy` wait strategy** <-
- d) It fails, because `wait.jobs` is accepted only under `release.install` and `release.upgrade`

> **Explanation:** The default wait strategy is `hookOnly`, and `wait.jobs: true` needs `watcher` or `legacy`. Atmos
> decodes and validates the whole `release` tree before any operation, even the offline `values` and `template`
> commands, so they fail with `helm wait_for_jobs requires watcher or legacy wait strategy`. Atmos promotes
> `hookOnly` to `watcher` only for an `on_failure` recovery policy, and `release.wait` is valid at the release
> level.

---

### Question 24
<!-- objective: 1.3 fixture: q0144 -->

A team wants Atmos to deploy a Fluent Bit chart that it keeps in a component folder, and writes:

```yaml
components:
  kubernetes:
    logging:
      provider: helm
      paths:
        - charts/fluent-bit
```

What does `atmos validate stacks` report?

- a) Success: the `helm` provider renders the chart it finds under `paths`
- b) Success: an unknown provider falls back to `kubectl` and reads the files as raw YAML
- **c) An error: `provider` must be either `kubectl` or `kustomize`** <-
- d) An error: `provider: helm` also needs a `chart` key on the component

> **Explanation:** A kubernetes component's `provider` is restricted to `kubectl` and `kustomize`, so validation fails
> with `value must be one of "kubectl", "kustomize"`. There is no fallback provider and no `chart` key on this
> component type. To deploy a Helm chart, use a native `helm` component or a Helmfile component instead.

---

### Question 25
<!-- objective: 1.3 fixture: q0145 -->

The `prod` stack manifest contains:

```yaml
hooks:
  record-change:
    events: [after.helm.apply, after.kubernetes.apply]
    kind: command
    command: echo
kubernetes:
  hooks:
    smoke-test:
      events: [after.kubernetes.apply]
      kind: command
      command: echo
```

The stack also defines the Helm component `redis` and the Kubernetes component `quotas`, neither with hooks of its
own. Which hooks does each component get?

- a) `redis`: `record-change` and `smoke-test`; `quotas`: `record-change` and `smoke-test`
- b) `redis`: `record-change`; `quotas`: only `smoke-test`, which replaces the root hooks
- **c) `redis`: `record-change`; `quotas`: `record-change` and `smoke-test`** <-
- d) None: hooks are read only from the `hooks` section of each component

> **Explanation:** Root-level `hooks` apply to every component in the stack, and the type-level `kubernetes.hooks`
> adds hooks for Kubernetes components only, merged with the root ones. So `quotas` has both hooks and `redis` has
> only `record-change`, even though both types deploy to Kubernetes. Hooks do not have to be declared on each
> component.

---

### Question 26
<!-- objective: 1.4 -->

A CI job must deploy only the components that a pull request changed. The repository has native Helm components and
Helmfile components. Which statement is correct?

- a) `atmos helmfile apply --affected` deploys the changed Helmfile components
- **b) `atmos helm apply --affected` works; Helmfile commands take one component per run** <-
- c) `atmos helmfile apply --all -s prod` deploys every Helmfile component
- d) Native Helm needs Helmfile for affected runs, so convert the components

> **Explanation:** Bulk and affected selection (`--all`, `--affected`, `--include-dependents`, `--tags`, `--labels`)
> is built into the `atmos helm` and `atmos kubernetes` commands. `atmos helmfile` commands take one component and
> `--stack`, so a job that deploys only changed Helmfile components must build the list itself, for example from
> `atmos describe affected`. Native Helm does not depend on Helmfile for this.

---

### Question 27
<!-- objective: 2.3 -->

`atmos.yaml` contains:

```yaml
components:
  helmfile:
    use_eks: true
    kubeconfig_path: /dev/shm
    cluster_name_template: "{{ .vars.namespace }}-{{ .vars.stage }}-{{ .settings.cluster_suffix }}"
```

The `prometheus` component in stack `prod` has `vars.namespace: acme`, `vars.stage: prod` and
`settings.cluster_suffix: blue`. No `--cluster-name` flag and no `cluster_name` are set. Which EKS cluster name does
Atmos use?

- **a) `acme-prod-blue`, rendered from the component's vars and settings** <-
- b) `acme-prod-`, because the template can read `vars` but not `settings`
- c) The template text itself, because Go templates work only in stack manifests
- d) An error, because `cluster_name_template` accepts only `{namespace}`-style tokens

> **Explanation:** `cluster_name_template` is a Go template rendered with the component's full section, so it can
> read `.vars` and `.settings` alike. The `{namespace}`-style tokens belong to the deprecated `cluster_name_pattern`
> and are not expanded inside the template. With no `--cluster-name` flag and no `cluster_name`, the template sets
> the name.

---

### Question 28
<!-- objective: 2.4 fixture: q0148 -->

Which THREE statements about Helmfile component sources are true? (Select THREE)

- **a) `atmos helmfile source describe` prints the `source` block without downloading anything** <-
- **b) `atmos.yaml` `components.helmfile.source.ttl` sets the default TTL of Helmfile sources** <-
- **c) `atmos list sources` shows Helmfile sources next to Terraform ones, with a Type column** <-
- d) `ttl: "0s"` in a component's `source` turns off automatic re-pulling for that component
- e) `atmos helmfile source list --stack dev` adds a Stack column to the table it prints
- f) `atmos helmfile source list` shows only the components whose source was already pulled

> **Explanation:** `source describe` reads the `source` configuration from the stack manifests and prints it, and a
> `ttl` under `components.helmfile.source` applies to Helmfile sources that do not set their own. `atmos list
> sources` covers Terraform, Helmfile and Packer sources with a Type column. A `ttl` of `0s` means always re-pull,
> `--stack` removes the Stack column rather than adding it, and `source list` scans the stack configuration, not the
> downloaded folders.

---

### Question 29
<!-- objective: 5.4 -->

Atmos's kubeconfig holds two contexts for the EKS cluster `prod-main`, written by two integrations with the aliases
`prod-admin` and `prod-readonly`, each for its own identity. The engineer runs
`atmos auth logout --identity prod-admin`. What happens to the kubeconfig?

- a) Atmos deletes the whole kubeconfig file, because Atmos manages that file
- **b) The `prod-admin` context and user go; the cluster entry stays for `prod-readonly`** <-
- c) Both contexts, both users and the cluster entry go, because they share the cluster
- d) Nothing changes, because only `update-kubeconfig` removes kubeconfig entries

> **Explanation:** On logout, each kubeconfig integration linked to the identity removes the contexts it wrote, then
> the cluster and users that no remaining context references, and it leaves entries whose exec plugin authenticates
> as another identity alone. The cluster entry stays because the `prod-readonly` context still uses it, and the file
> is deleted only when nothing is left in it. A cleanup failure is reported but does not stop the rest of the logout.

---

### Question 30
<!-- objective: 3.4 fixture: q0150 -->

A team turns on `force_conflicts` for the native Helm component `api`, so that upgrades can take over fields that
another field manager owns. Each `release` block below is tried alone. Which one does Atmos reject before it loads
the chart, for example in `atmos helm values api -s dev`?

- a) `release: {server_side_apply: auto, force_conflicts: true}`
- b) `release: {upgrade: {force_conflicts: true}}`
- **c) `release: {force_conflicts: true, upgrade: {server_side_apply: false}}`** <-
- d) `release: {install: {server_side_apply: false}, upgrade: {force_conflicts: true}}`

> **Explanation:** Helm refuses `force_conflicts` when server-side apply is turned off, and Atmos checks that rule
> for the install and the upgrade settings separately when it decodes the `release` tree. The release-level
> `force_conflicts: true` reaches the upgrade, where `server_side_apply: false` turns server-side apply off, so the
> command fails with `helm force_conflicts requires server-side apply to be enabled`. In the last block the two
> settings belong to different operations, and `auto` is resolved against the previous release only at apply time,
> so neither of those is rejected early.

---

### Question 31
<!-- objective: 1.4 -->

A Kubernetes component has this hook, and the pull request pipeline runs `atmos kubernetes plan web -s prod`:

```yaml
hooks:
  policy-check:
    events: [before.kubernetes.diff]
    kind: command
    command: ./scripts/check-policy.sh
```

What happens to the hook?

- a) It does not run, because `plan` fires only hooks that list `before.kubernetes.plan`
- b) Validation fails, because `plan` is not a Kubernetes hook event
- c) It runs only if `before.kubernetes.plan` is also listed in its `events`
- **d) It runs, because the `plan` and `diff` events are normalized to one event** <-

> **Explanation:** Kubernetes hook events are normalized for matching: `plan` maps to `diff` and `deploy` maps to
> `apply`, on both the declared and the emitted side. A hook that lists either spelling fires for both commands, so
> there is no need to list both. `before.kubernetes.plan` and `after.kubernetes.plan` are valid events too.

---

### Question 32
<!-- objective: 6.2 -->

A hand-written kubeconfig entry runs `atmos aws eks token --cluster-name prod-main --region us-east-1` without
`--identity`. `atmos.yaml` defines three identities, one marked `default: true`, and kubectl's environment has no
`ATMOS_IDENTITY`. What happens when kubectl calls the command?

- a) It authenticates with the identity that is marked `default: true`
- b) It prompts in the terminal so the user can pick one of the identities
- **c) It fails with `no identity specified and no default identity found`** <-
- d) It reuses the identity of the most recent `atmos auth login` in that shell

> **Explanation:** The token command takes the identity from `--identity`, then `ATMOS_IDENTITY`, then the only
> configured identity; it does not read `default: true` and it does not prompt. With three identities and neither
> source set, it stops with that error. Entries that Atmos writes always pass `--identity`, so this error shows up
> with hand-written entries like this one.

---

### Question 33
<!-- objective: 2.3 -->

A team upgrades Atmos with this legacy `atmos.yaml`, which relied on the old `use_eks` default:

```yaml
components:
  helmfile:
    kubeconfig_path: /dev/shm
    helm_aws_profile_pattern: "{namespace}-{tenant}-gbl-{stage}-helm"
    cluster_name_pattern: "{namespace}-{tenant}-{environment}-{stage}-eks-cluster"
```

Which TWO changes move it to the recommended configuration? (Select TWO)

- **a) Add `use_eks: true`, because the default is now `false`** <-
- **b) Replace `cluster_name_pattern` with `cluster_name_template` using `{{ .vars.* }}` references** <-
- c) Remove both deprecated keys before upgrading, because they now fail validation
- d) Replace `helm_aws_profile_pattern` with the new `aws_profile_template` key
- e) Drop `kubeconfig_path`, because identity login writes to `~/.kube/config`

> **Explanation:** `use_eks` now defaults to `false`, so a configuration that relied on the old default must set it,
> and `cluster_name_template` with Go template references replaces the token-based `cluster_name_pattern`. The
> deprecated keys still work and only log a warning, `helm_aws_profile_pattern` is replaced by the `--identity` flag
> rather than a new key, and `kubeconfig_path` is still required with `use_eks: true`.

---

### Question 34
<!-- objective: 4.2 fixture: q0154 -->

The Kubernetes component `ledger` in stack `prod` (`vars.stage: prod`) sets:

```yaml
provider: kubectl
paths:
  - "config/{{ .vars.stage }}"
manifests:
  - apiVersion: v1
    kind: ConfigMap
    metadata:
      name: "ledger-inline-{{ .vars.stage }}"
```

The file `config/prod/settings.yaml` in the component folder holds a ConfigMap with
`environment: "{{ .vars.stage }}"` under `data`. What does `atmos kubernetes render ledger -s prod` show for that
`environment` value?

- a) `prod`, because files under `paths` are templated with the component's vars
- b) Nothing: rendering fails, as templates are allowed only in inline manifests
- c) An empty string, because templates in files cannot read the stack `vars`
- **d) The literal `{{ .vars.stage }}`, while the path and the inline name are rendered** <-

> **Explanation:** Atmos renders Go templates in the component's `paths`, `manifests`, `render` and `provision`
> values, so the path becomes `config/prod` and the inline name becomes `ledger-inline-prod`. The content of manifest
> files loaded from `paths` is read as is, so the template text in the file stays literal. To inject stack values,
> put the object or the templated part in inline `manifests`, use a templated path to pick an overlay, or use
> Kustomize.

---

### Question 35
<!-- objective: 2.4 fixture: q0155 -->

`catalog/reloader/defaults.yaml` defines an abstract Helmfile component:

```yaml
reloader/defaults:
  metadata:
    type: abstract
  source:
    uri: github.com/acme-example/helmfiles//releases/reloader
    version: 2.0.0
    included_paths: ["*.yaml", "values/**"]
```

The `dev` and `prod` stacks import it and define `reloader` with `metadata.inherits: [reloader/defaults]`. Only `dev`
also sets `source: {version: 2.1.0-rc.1}`. What does `atmos describe component reloader` show for `source`?

- **a) In `dev`, the base `uri` and `included_paths` with `2.1.0-rc.1`; `prod` keeps `2.0.0`** <-
- b) In `dev`, only `version: 2.1.0-rc.1`, because the child's `source` replaces the base map
- c) `2.1.0-rc.1` in both stacks, because a source version is set once per component name
- d) An error in `dev`, because a `source` override must repeat the `uri` with the version

> **Explanation:** The `source` map deep-merges through imports and inheritance like other sections, so `dev` keeps
> the inherited `uri` and `included_paths` and changes only the version, while `prod` keeps `2.0.0`. A
> per-environment version override needs only `source.version`, and each stack resolves its own value.

---

### Question 36
<!-- objective: 6.1 fixture: q0156 -->

The Kubernetes component `inventory` in stack `dev` inherits from this abstract component and sets only
`vars.cluster: dev`:

```yaml
inventory/defaults:
  metadata:
    type: abstract
  provider: kustomize
  paths:
    - "overlays/{{ .vars.cluster }}"
  vars:
    team: warehouse
    cluster: base
```

`overlays/dev` is a Kustomize overlay that builds the ConfigMap `inventory-settings`. Which TWO does
`atmos describe component inventory -s dev --format json` show? (Select TWO)

- **a) `"paths": ["overlays/dev"]`** <-
- b) `"paths": ["overlays/{{ .vars.cluster }}"]`
- **c) `"team": "warehouse"` under `vars`** <-
- d) `"cluster": "base"` under `vars`
- e) A `manifests` list with the `inventory-settings` ConfigMap

> **Explanation:** Describe resolves stack templates in `paths` with the merged vars, so the path is `overlays/dev`,
> and the inherited `team` is kept while the component's own `cluster: dev` overrides `base`. Describe never loads
> manifest files or runs Kustomize, so no rendered objects appear in its output; `atmos kubernetes render` shows the
> ConfigMap.

---

### Question 37
<!-- objective: 5.4 -->

An engineer's shell exports `ATMOS_IDENTITY=prod-readonly`, and kubectl uses a context that Atmos wrote for the
identity `prod-admin` through its EKS integration. Which identity does the token come from when kubectl runs?

- a) `prod-readonly`, because the shell's `ATMOS_IDENTITY` overrides the kubeconfig entry
- **b) `prod-admin`, because the entry passes `--identity` and sets its own `ATMOS_IDENTITY`** <-
- c) Neither: the token command prompts for a choice, as two identities could apply
- d) `prod-readonly` first, then `prod-admin` when the read-only role cannot list pods

> **Explanation:** The exec entry that Atmos writes runs `atmos aws eks token` with `--identity=prod-admin` in its
> arguments and `ATMOS_IDENTITY=prod-admin` plus `ATMOS_CHDIR` in its own env, with `interactiveMode: Never`. The
> shell's value therefore does not change the identity, and there is no prompt or fallback. Two identities for the
> same cluster get separate user entries.

---

### Question 38
<!-- objective: 2.5 fixture: q0158 -->

The Helmfile component `orders-api` needs the reader endpoint of the Terraform component `aurora` in the same stack,
which is not a secret. Its `helmfile.yaml` reads `{{ .Values.db_host }}`. Which configuration provides the value?

- a) Write `db_host: !terraform.state aurora reader_endpoint` in `helmfile.yaml`
- b) Set `settings.db_host: !terraform.state aurora reader_endpoint` so the chart can read it
- c) Copy the output into a store first, because Helmfile components cannot read Terraform outputs
- **d) Set `vars.db_host: !terraform.state aurora reader_endpoint` on the Helmfile component** <-

> **Explanation:** YAML functions such as `!terraform.state` run in stack manifests, so Atmos resolves the output in
> the component's `vars` before it writes the varfile, and `helmfile.yaml` reads it as `.Values.db_host`. Helmfile
> never sees Atmos YAML functions, `settings` are not written to the varfile, and no store is needed for a Terraform
> output.

---

### Question 39
<!-- objective: 4.3 -->

The component `payments` delivers with a `kind: git` target that manages the path `clusters/prod/payments` in the
`deployments` repository, one file per object. A release removes a CronJob from the component's manifests, and the
pipeline runs `atmos kubernetes deploy payments -s prod --target deployment-repo`. What does the delivery do?

- a) Writes the new files over the old ones; the CronJob's file stays until someone deletes it
- b) Commits every changed file in the cloned repository, including files outside that path
- c) Opens a pull request, because git targets never push to the deployment branch directly
- **d) Replaces the managed path, so the CronJob file is removed, and commits only that path** <-

> **Explanation:** A git target clones or fast-forwards the repository, deletes the managed `path`, writes the
> freshly rendered manifests there and commits only that path, with `Atmos-Stack` and `Atmos-Component` trailers,
> before it pushes. Removed objects therefore disappear from the repository. Delivery goes through a pull request
> only when `pull_request.enabled` is set; otherwise it pushes to the configured branch.

---

### Question 40
<!-- objective: 4.3 -->

`git.repositories.deployments.uri` is `https://gitlab.com/acme/deployments.git`, and a Kubernetes git target that
uses it sets `pull_request.enabled: true`. What happens on `atmos kubernetes deploy` to that target?

- **a) It fails before any Git operation, because the forge cannot be detected from the URI** <-
- b) It pushes the head branch and then fails to open the pull request on GitLab
- c) It works once `pull_request.provider: gitlab` is added to the target
- d) It opens the pull request with the token from `GITHUB_TOKEN` or `GH_TOKEN`

> **Explanation:** Atmos detects the forge from the repository `uri`, over HTTPS or SSH, and supports GitHub
> (including GitHub Enterprise Server) and Azure DevOps. It resolves the forge before any Git operation, so a GitLab
> URI fails without leaving a pushed branch behind. There is no `pull_request.provider` key, and the `GITHUB_TOKEN`
> style variables are used only for GitHub.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b | 2 | d | 3 | a |
| 4 | b | 5 | b | 6 | d |
| 7 | a | 8 | b | 9 | c |
| 10 | c | 11 | a,c | 12 | b |
| 13 | a | 14 | d | 15 | a |
| 16 | d | 17 | a | 18 | b |
| 19 | a,c | 20 | a,c,e | 21 | c |
| 22 | a | 23 | c | 24 | c |
| 25 | c | 26 | b | 27 | a |
| 28 | a,b,c | 29 | b | 30 | c |
| 31 | d | 32 | c | 33 | a,b |
| 34 | d | 35 | a | 36 | a,c |
| 37 | b | 38 | d | 39 | d |
| 40 | a | | | | |
