# Atmos Certified Specialist - Kubernetes (ACS-K8S-001) - Practice Exam 2 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 4.1 -->

The kubernetes component `checkout` delivers a Deployment. Nothing in its manifests changed since the last
`atmos kubernetes apply`. Since then, the controller updated `status.readyReplicas`, and another field manager
added an entry to `metadata.managedFields`. What does `atmos kubernetes diff checkout -s prod` report for the
Deployment?

- a) `changed`, because the live `status` no longer matches the status of the desired object
- **b) `no-change`, and no unified diff is printed for the Deployment** <-
- c) `changed`, because server-defaulted fields missing from the rendered file always differ
- d) `changed`, because only `resourceVersion` and `uid` are removed before the comparison

> **Explanation:** Diff sends each object through a server-side dry-run apply and compares the result with the live
> object after removing server-managed noise: `creationTimestamp`, `generation`, `managedFields`, `resourceVersion`,
> `uid` and the whole `status`. Changes limited to those fields are reported as `no-change`, with no diff body. The
> desired side is the dry-run object, which already contains the server defaults, so defaulted fields do not show up
> as differences, and the list of removed fields is wider than `resourceVersion` and `uid`.

---

### Question 2
<!-- objective: 5.1 -->

The `prod-eks` cluster runs in `eu-west-1`, and AWS resolves that region from the configuration of the `prod-admin`
identity's session. An engineer runs `atmos aws eks update-kubeconfig --name prod-eks --identity prod-admin` without
`--region`. Which region does the token command written to the kubeconfig use?

- **a) `eu-west-1`, which Atmos reads from the cluster ARN that the describe call returns** <-
- b) None: the entry has no `--region`, so every `kubectl` call must resolve one itself
- c) `us-east-1`, the region Atmos writes whenever `--region` is not given
- d) None: the command fails, because the direct identity path requires `--region`

> **Explanation:** On the direct identity path Atmos describes the cluster with the Go SDK. When `--region` is
> omitted and AWS resolves a region from its configuration, Atmos takes the region from the returned cluster ARN
> and writes it into the token command's `--region` argument. The entry is not left without a region, no
> `us-east-1` fallback is assumed, and `--region` is optional on this path.

---

### Question 3
<!-- objective: 3.1 -->

A pipeline always runs `atmos helm deploy api -s dev --history-max 5`. It now runs against a new cluster, where
the release `api` does not exist yet. What happens?

- a) Atmos installs the release and ignores `--history-max` until the first upgrade
- **b) Atmos detects an install and fails, as `--history-max` needs an upgrade operation** <-
- c) Atmos installs the release and keeps at most five revisions from the first one on
- d) Atmos runs an upgrade with `--install` semantics, so the flag applies as usual

> **Explanation:** Apply and deploy look up the release history first, choose install or upgrade, and only then
> check the operation-specific flags. An explicit `--history-max` (like `--cleanup-on-failure`) on an install fails
> with an error saying it requires an upgrade operation. The flag is not ignored or applied to the install, and the
> install-or-upgrade decision is made before the flag check, not by running every deploy as an upgrade.

---

### Question 4
<!-- objective: 2.1 fixture: q0044 -->

`atmos.yaml` sets `components.helmfile.base_path: components/helmfile`. The `staging` stack contains:

```yaml
components:
  helmfile:
    gateway:
      vars:
        replicas: 2
    metrics-east:
      metadata:
        component: metrics
      vars:
        region: us-east-1
```

From the repository root, an engineer runs `atmos helmfile diff ./components/helmfile/metrics -s staging`.
Which Atmos component does the command run?

- **a) `metrics-east`, the only component in `staging` whose `metadata.component` is `metrics`** <-
- b) A component named `metrics`, so the command fails because `staging` does not define one
- c) None, because a path is accepted only as `.` when run from inside the component folder
- d) `metrics-east` in every stack that defines it, because a path replaces the stack filter

> **Explanation:** A path argument (`.`, `./x`, `../x` or an absolute path) is resolved to the component in the
> given stack whose name or `metadata.component` matches the folder under the Helmfile base path, so it resolves to
> `metrics-east`. The folder name is not used as the component name as is, relative paths other than `.` are
> supported, and the path still needs `--stack`, which limits the run to that one stack.

---

### Question 5
<!-- objective: 3.1 -->

The chart of the native helm component `operator` has a CRD in `crds/`, a ConfigMap in `templates/`, and a Job
in `templates/` annotated `helm.sh/hook: pre-upgrade`. The release is installed. An engineer edits the CRD file
and a ConfigMap value. Which statement is correct?

- a) `atmos helm template` omits the hook Job, because Helm stores hooks outside the release manifest
- **b) `atmos helm template` prints all three objects, and `atmos helm diff` does not show the CRD edit** <-
- c) `atmos helm diff` shows the CRD edit, because it compares against a full render of the chart
- d) `atmos helm diff` would also hide a CRD declared in `templates/`, as every CRD is install-only

> **Explanation:** Template output includes the `crds/` CRDs and the hook resources, which Atmos appends to the
> rendered manifest. A release diff against an existing release omits the `crds/` CRDs, because Helm installs them
> only once and never upgrades them. A CRD declared in `templates/` is managed by Helm like any other template and
> stays in the diff.

---

### Question 6
<!-- objective: 4.1 -->

On a first deploy, the kubernetes component `shop` creates the Namespace `shop` and a Deployment in it.
`atmos kubernetes validate shop -s dev --server` reports the Deployment as invalid with
`namespaces "shop" not found`. What should the team conclude?

- **a) The set can still be valid: create the namespace first, then re-run the `--server` check** <-
- b) Atmos sends the objects in file order, so moving the Namespace file first fixes the check
- c) A real `atmos kubernetes apply` fails the same way, so the namespace needs its own component
- d) Setting `validate: false` on `shop` makes the `--server` dry-run skip the namespace lookup

> **Explanation:** With `--server`, each object is a separate server-side dry-run against the state the cluster has
> persisted, so objects in a namespace created by the same set fail even though a real apply succeeds. The docs say
> to apply the namespace first, or validate without `--server`, and re-run `--server` once it exists. File order
> does not help, and `validate: false` turns off only the offline checks, not `--server`.

---

### Question 7
<!-- objective: 6.1 -->

The stack sets `vars.namespace: acme`. The kubernetes component `settings` renders a ConfigMap whose file has no
`metadata.namespace`, and `atmos kubernetes render settings -s dev` prints it without a namespace. Where will
`atmos kubernetes apply settings -s dev` create the ConfigMap?

- a) In `default`, because Atmos sends every namespaced object without a namespace there
- b) Nowhere, because apply rejects a namespaced object that has no `metadata.namespace`
- c) In `acme`, because Atmos fills a missing namespace from `vars.namespace` when applying
- **d) In the current kubeconfig context's namespace, or in `default` if the context has none** <-

> **Explanation:** Render does not add a namespace. When Atmos talks to the cluster, it sets the namespace of a
> namespaced object that has none to the namespace of the current kubeconfig context, and uses `default` only when
> the context sets no namespace. Apply does not reject such objects, and the `namespace` context variable in `vars`
> is not used as a Kubernetes namespace.

---

### Question 8
<!-- objective: 5.1 -->

The Atmos kubeconfig `~/.config/atmos/kube/config` already has contexts for two other clusters. An engineer runs
`atmos aws eks update-kubeconfig --name prod-eks --region us-east-2 --identity prod-admin` with no other flags,
and neither `KUBECONFIG` nor `ATMOS_KUBECONFIG` is set. What happens to the kubeconfig?

- a) The entries are written to `~/.kube/config`, the default file of the AWS CLI
- b) `~/.config/atmos/kube/config` is replaced so that it holds only `prod-eks` entries
- **c) The `prod-eks` entries are merged into `~/.config/atmos/kube/config`, keeping the others** <-
- d) The command fails, because the direct path needs an update mode such as `--update=merge`

> **Explanation:** With `--name` and `--identity` and no stack, profile or role ARN, Atmos takes the direct Go SDK
> path and always merges the cluster, context and user entries into the Atmos kubeconfig under the XDG config
> directory, unless `--kubeconfig` names another file. It does not write `~/.kube/config` by default, and it has no
> replace mode or update flag; `replace` and `error` exist only in an integration's `kubeconfig.update`.

---

### Question 9
<!-- objective: 1.1 -->

A CI image has the `helm` and `helmfile` binaries but no Helm plugins. The stack has the native helm component
`web` and the Helmfile component `ingress`, and neither declares `plugins`. Which statement is correct?

- **a) `atmos helm diff web` works, and `atmos helmfile diff ingress` fails until helm-diff is available** <-
- b) Both diff commands fail until the `helm-diff` plugin is installed in the CI image
- c) `atmos helmfile diff ingress` works, because Atmos installs helm-diff when no plugins are declared
- d) `atmos helmfile sync ingress` fails too, because every Helmfile run shells out to `helm diff`

> **Explanation:** Native `atmos helm diff` embeds the helm-diff library, so it needs no plugin. Helmfile `diff`,
> `apply` and `deploy` shell out to `helm diff` and need the plugin, either declared on the component (Atmos then
> installs it into a managed directory) or installed by hand. With no `plugins` declared, Atmos uses whatever is
> installed, and `helmfile sync` does not need helm-diff.

---

### Question 10
<!-- objective: 6.1 -->

Which TWO commands print the rendered Kubernetes objects, the YAML that would be sent to the cluster, without
contacting a cluster? (Select TWO)

- **a) `atmos kubernetes render web -s dev`** <-
- b) `atmos helm values api -s dev`
- c) `atmos describe component web -s dev`
- **d) `atmos helm template api -s dev`** <-
- e) `atmos helmfile generate varfile ingress -s dev`

> **Explanation:** Kubernetes render prints the final manifests of a kubernetes component, and helm template renders
> the chart in-process with the Helm Go SDK, both without a cluster. Helm values prints only the resolved values map,
> describe component prints the merged stack configuration (for a kubernetes component, its paths and inline
> manifests as configured), and generate varfile writes the component `vars` to a file.

---

### Question 11
<!-- objective: 2.1 -->

An engineer runs `atmos helmfile apply ingress -s prod --dry-run` to see what would happen. What does Atmos do?

- **a) Resolves the stack configuration, prints the `helmfile` command line it would run, and stops** <-
- b) Forwards `--dry-run` to Helmfile, which previews the release changes against the cluster
- c) Writes the varfile into the component folder so it can be inspected, then stops before Helmfile
- d) Pulls the component's remote `source` first, so that the preview reflects the downloaded files

> **Explanation:** `--dry-run` is an Atmos flag that previews the invocation. Atmos still processes the stack and its
> checks, prints `Dry run: helmfile --state-values-file ...` (and the `aws eks update-kubeconfig` command when
> `use_eks` is on), and stops. It is not passed to Helmfile, and the preview does not authenticate, provision
> sources, install plugins, run hooks or write the varfile; use `atmos helmfile generate varfile` to get the file.

---

### Question 12
<!-- objective: 3.2 -->

On a developer laptop, the developer's own Helm file `~/.config/helm/repositories.yaml` has a stale entry for
a server that no longer exists. `HELM_REPOSITORY_CONFIG` and `HELM_REPOSITORY_CACHE` are not set. The native
helm component `metrics` uses `chart: prometheus-community/prometheus`, declared in `components.helm.repositories`.
What is true for `atmos helm template metrics -s dev`?

- a) The stale entry breaks the render until the developer runs `helm repo remove` for it
- **b) Atmos uses its own repository config and cache, so the stale entry plays no part** <-
- c) Atmos first writes the declared repository into `~/.config/helm/repositories.yaml`
- d) The developer must first run `helm repo add prometheus-community <url>` on the laptop

> **Explanation:** Unless `HELM_REPOSITORY_CONFIG` or `HELM_REPOSITORY_CACHE` is set, native Helm points Helm at an
> Atmos-managed repository config and cache under the XDG directories, adds the declared repositories there itself,
> and never reads or changes the user's global Helm repositories. A stale global entry therefore cannot break chart
> resolution, nothing is written to the global file, and no manual `helm repo add` is needed.

---

### Question 13
<!-- objective: 2.2 -->

A CI runner exports `STAGE=prod` for every job. The `helmfile.yaml` of the Helmfile component `app` reads
`{{ env "STAGE" }}`, and the `dev` stack sets `vars.stage: dev`. What does Helmfile read for `STAGE` during
`atmos helmfile diff app -s dev` on that runner?

- a) `dev`, because Atmos always overwrites `STAGE` with the stack's `vars.stage`
- **b) `prod`, because Atmos sets `STAGE` from the vars only when it is not already set** <-
- c) `dev`, because Helmfile reads `STAGE` from `settings.context` in the varfile
- d) An empty string, because Atmos exports `STAGE` only when `use_eks` is enabled

> **Explanation:** Atmos exports `NAMESPACE`, `TENANT`, `ENVIRONMENT`, `STAGE` and `REGION` to Helmfile from the
> component's `vars`, but only for variables that are not already set in the environment Atmos started with, so the
> runner's `prod` wins. The values come from `vars`, not `settings.context`, and they are exported for every run, not
> only when `use_eks` is on.

---

### Question 14
<!-- objective: 3.3 fixture: q0054 -->

The `qa` stack contains the following, and `components/helm/api/values/common.yaml` sets `logLevel: debug`,
`replicaCount: 4` and `tier: backend`:

```yaml
helm:
  values:
    logLevel: info
components:
  helm:
    api:
      chart: oci://registry.example.com/charts/api
      values_files:
        - values/common.yaml
      values:
        replicaCount: 2
```

What does `atmos helm values api -s qa` print?

- a) `logLevel: debug`, `replicaCount: 4`, `tier: backend`
- **b) `logLevel: info`, `replicaCount: 2`, `tier: backend`** <-
- c) `logLevel: debug`, `replicaCount: 2`, `tier: backend`
- d) `logLevel: info`, `replicaCount: 4`, `tier: backend`

> **Explanation:** The `values_files` are layered underneath the merged inline `values`, and the inline map already
> includes the stack-level `helm.values` defaults, so both `logLevel: info` and `replicaCount: 2` beat the file.
> Keys found only in the file, such as `tier`, are kept. Values files do not override inline values, and stack-level
> `helm.values` is not a layer below the values files.

---

### Question 15
<!-- objective: 2.3 -->

`atmos.yaml` sets `components.helmfile.use_eks: true` and a `cluster_name_template`, but no `kubeconfig_path`,
and `ATMOS_COMPONENTS_HELMFILE_KUBECONFIG_PATH` is not set. What happens on `atmos helmfile diff ingress -s dev
--identity dev-admin`?

- a) Atmos writes the kubeconfig to `~/.kube/config`, as no other path is configured
- **b) Atmos fails before running `aws` or `helmfile`, saying the kubeconfig path is required** <-
- c) Atmos runs `aws eks update-kubeconfig`, which fails because `--kubeconfig` is empty
- d) Atmos writes the kubeconfig under `/dev/shm`, the default of `kubeconfig_path`

> **Explanation:** When `use_eks` is true, Atmos checks the Helmfile settings after processing the stack and before
> any `aws` or `helmfile` call, and fails when `kubeconfig_path` is empty. There is no fallback to `~/.kube/config`
> and no default value; `/dev/shm` is only the recommended setting, because files in shared memory are not persisted
> to disk.

---

### Question 16
<!-- objective: 1.1 -->

A team wants Atmos to render a Helm chart for each stack and commit the rendered manifests to a Git deployment
repository that Argo CD reconciles. The team has no Helmfile files and wants no extra binaries. Which setup do
the docs describe?

- a) A kubernetes component with `chart:` and `provider: kustomize`, delivered by `atmos kubernetes deploy --target`
- **b) A helm component with a `kind: git` entry in `provision.targets`, delivered by `atmos helm deploy --target`** <-
- c) A helm component delivered by `atmos helm diff --against=target`, which commits the manifests it compares
- d) A helm component whose git target is declared under `components.helm` in `atmos.yaml`, then `atmos helm apply`

> **Explanation:** Native helm components render charts in-process and can deliver the result to a provision target
> instead of the cluster: define a `kind: git` target in the component's `provision.targets` and run `atmos helm
> deploy` (or `apply`) with `--target`. Kubernetes components render plain manifests or Kustomize overlays and have
> no `chart` key, diff only compares against a baseline, and provision targets are stack configuration, not
> `atmos.yaml` settings.

---

### Question 17
<!-- objective: 2.3 -->

`atmos.yaml` sets `use_eks: true` and `kubeconfig_path: /dev/shm` for Helmfile. The stack name is `plat-ue1-prod`,
and the `ingress` component sets `vars.region: us-east-1`. Where does Atmos write the kubeconfig for
`atmos helmfile apply ingress -s plat-ue1-prod --identity prod-admin`, and which region does it use?

- a) It merges the entries into `~/.kube/config`, and Helmfile uses the current context there
- b) `/dev/shm/config`, a file shared by all stacks, with the region taken from `AWS_REGION`
- c) `/dev/shm/ingress-kubecfg`, one file per component, with the region from `vars.region`
- **d) `/dev/shm/plat-ue1-prod-kubecfg`, with the region taken from the component's `vars.region`** <-

> **Explanation:** Atmos runs `aws eks update-kubeconfig` with `--kubeconfig=<kubeconfig_path>/<stack>-kubecfg`
> and `--region` from the component's `vars.region`, then runs Helmfile with `KUBECONFIG` pointing at that file. The
> file name carries the stack name, not the component name, so it is neither shared between stacks nor merged into
> `~/.kube/config`, and the region does not come from `AWS_REGION`.

---

### Question 18
<!-- objective: 1.2 fixture: q0058 -->

`atmos.yaml` sets `components.kubernetes.provider: kustomize`. The `qa` stack contains:

```yaml
components:
  kubernetes:
    portal:
      paths:
        - overlays/qa
    legacy:
      provider: kubectl
      paths:
        - quota.yaml
```

What does `atmos describe component portal -s qa --format json --query .provider` print, and how is `portal`
rendered?

- a) `"kustomize"`, because the `atmos.yaml` provider is merged into the component's configuration
- b) `"kubectl"`, the built-in default, so `portal` is rendered without running Kustomize
- **c) `null`, and `atmos kubernetes render portal` still builds the overlay with Kustomize** <-
- d) `null`, and `atmos kubernetes render portal` fails because the component sets no provider

> **Explanation:** The `atmos.yaml` provider is a runtime fallback used only when the component's merged
> configuration sets no `provider`, so describe shows `null` while render uses Kustomize for `portal`. It is not
> merged into the component, the built-in `kubectl` default applies only when `atmos.yaml` sets no provider either,
> and a missing provider is never an error. A component's own `provider`, as on `legacy`, always wins.

---

### Question 19
<!-- objective: 2.1 -->

Which TWO statements describe what Atmos checks or does before it runs a `atmos helmfile` subcommand? (Select TWO)

- **a) With `metadata.type: abstract`, `sync`, `apply` and `deploy` are refused, while `diff` still runs** <-
- **b) With `metadata.locked: true`, `sync`, `apply` and `destroy` are refused, while `diff` still runs** <-
- c) The `--ci` flag is passed on to the `helmfile` binary after Atmos writes its own job summary
- d) A component with `metadata.enabled: false` makes the command fail with an error that names it
- e) Atmos runs `helmfile repos` before every subcommand so that all chart repositories are refreshed first

> **Explanation:** Abstract Helmfile components cannot be provisioned, so `sync`, `apply` and `deploy` are refused,
> and locked components refuse the modifying subcommands, while read-only commands such as `diff` run in both cases.
> Atmos strips `--ci` and uses it for its native CI mode, a disabled component is skipped with an info message and
> success, and Atmos runs only the requested subcommand (plus the EKS kubeconfig step and plugin installs when
> configured).

---

### Question 20
<!-- objective: 1.3 fixture: q0060 -->

A stack manifest sets defaults for every kubernetes component in its top-level `kubernetes:` section. Which TWO
keys does `atmos validate stacks` accept there? (Select TWO)

- **a) `provider: kustomize`** <-
- b) `namespace: storefront`
- **c) `render: {output: {split: true}}`** <-
- d) `values: {replicas: 2}`
- e) `chart: ./charts/storefront`

> **Explanation:** The type-level `kubernetes` section accepts the keys that make sense for every manifest
> component, among them `provider`, `render`, `vars`, `env`, `settings`, `paths` and `manifests`. Kubernetes
> components have no target namespace setting, and chart values and chart references belong to native helm
> components, so `atmos validate stacks` rejects `namespace`, `values` and `chart` there as additional properties.

---

### Question 21
<!-- objective: 1.1 -->

Which THREE statements correctly describe what each Kubernetes component type runs? (Select THREE)

- **a) A helmfile component runs the external `helmfile` executable and passes the subcommand and flags to it** <-
- b) A kubernetes component with `provider: kubectl` shells out to `kubectl apply` for each manifest
- **c) A native helm component installs and upgrades releases with the Helm Go SDK, without a `helm` binary** <-
- d) A native helm component generates a `helmfile.yaml` and runs Helmfile behind the scenes
- **e) A kubernetes component with `provider: kustomize` builds overlays through the Kustomize Go API** <-
- f) A helmfile component renders its releases with the Helm Go SDK, which makes the `helmfile` binary optional

> **Explanation:** Helmfile components run the `helmfile` command (configurable in `atmos.yaml`) and pass arguments
> through to it, so the binary is required. Native helm components render, install, upgrade and uninstall releases
> in-process with the Helm Go SDK, without generating a helmfile. Kubernetes components use Kubernetes Go clients and
> the Kustomize Go API; the provider names describe the manifest behavior, and Atmos never runs `kubectl`.

---

### Question 22
<!-- objective: 1.3 fixture: q0062 -->

The `uat` stack manifest defines a native helm component `api`, a kubernetes component `web` and a Helmfile
component `ingress`, plus this root-level section:

```yaml
generate:
  build-info.json:
    stage: "{{ .vars.stage }}"
```

Which components get the `build-info.json` entry in their `generate` section?

- a) None of them, because a root-level `generate` section applies to Terraform components only
- b) All three, because the root-level section is merged into every component type in the stack
- c) Only `api`, because kubernetes components take `generate` only from a `kubernetes.generate` block
- **d) `api` and `web`, while the Helmfile component `ingress` gets no `generate` section at all** <-

> **Explanation:** The root-level `generate` section is merged into native helm and kubernetes components (as well as
> Terraform components), so `api` and `web` both get the entry with `stage: uat`. Helmfile components have no
> `generate` section, so `ingress` shows `null`. Kubernetes components merge the root-level and type-level sections
> rather than reading only `kubernetes.generate`.

---

### Question 23
<!-- objective: 1.3 fixture: q0063 -->

The `ops` stack manifest contains:

```yaml
metadata:
  labels:
    owner: billing
components:
  helm:
    ledger:
      chart: oci://registry.example.com/charts/ledger
  kubernetes:
    quota:
      manifests: [{apiVersion: v1, kind: Namespace, metadata: {name: billing}}]
    audit:
      metadata:
        labels:
          owner: security
      manifests: [{apiVersion: v1, kind: Namespace, metadata: {name: audit}}]
```

What does `atmos kubernetes validate --all --labels owner=billing -s ops` validate?

- a) Nothing, because `metadata` is component-only and the stack fails to load
- b) The objects of `quota` and `audit`, because the stack-wide label overrides `audit`'s own label
- c) Nothing, because root-level `metadata` is merged only into Terraform components
- **d) Only the objects of `quota`; `audit` keeps `owner: security`, and `ledger` is not a kubernetes component** <-

> **Explanation:** Root-level `metadata` may set allowlisted fields such as `labels`, and it is deep-merged as a
> default into every component of the stack, native helm and kubernetes components included. A component's own
> `metadata` wins, so `audit` keeps `owner: security`, and the kubernetes bulk command selects only kubernetes
> components, so only `quota` matches. The section is valid, and it is not limited to Terraform components.

---

### Question 24
<!-- objective: 2.4 -->

A Helmfile component uses a remote source:

```yaml
source:
  uri: github.com/acme/helmfiles//releases/redis?ref=2.0.0
  version: 2.1.0
```

Which ref does `atmos helmfile source pull` download?

- a) `2.1.0`, because `version` replaces any `ref` that is already in the URI
- b) None, because Atmos rejects a source that sets both a `ref` and a `version`
- **c) `2.0.0`, because `version` is appended only to a URI without a `ref`** <-
- d) `2.1.0`, because Atmos appends `&ref=2.1.0` and the last `ref` wins

> **Explanation:** Atmos adds `version` to the URI as `?ref=<version>` (or `&ref=` when there is already a query)
> only when the URI contains no `ref`, so the `2.0.0` in the URI is used. There is no validation error for setting
> both, and nothing is appended here. Use either the string form with `?ref=` in the URI or the map form with
> `version`, not both.

---

### Question 25
<!-- objective: 4.2 fixture: q0065 -->

`atmos.yaml` sets `components.kubernetes.base_path: components/kubernetes`. The folder `components/kubernetes/api`
has `manifests/service-account.yaml` and `manifests/rbac/role.yaml`, and a sibling folder
`components/kubernetes/shared` has `limits.yaml`. The `dev` stack sets:

```yaml
components:
  kubernetes:
    api:
      paths:
        - manifests
        - ../shared/limits.yaml
```

What does `atmos kubernetes render api -s dev` do?

- a) Renders all three objects, because `../shared/limits.yaml` is still inside the base path
- b) Fails, because `paths` are read relative to the stack manifest, where `manifests` is missing
- **c) Fails, because the relative path `../shared/limits.yaml` escapes the component directory** <-
- d) Renders the service account and the limits, because directories are read one level deep

> **Explanation:** Entries in `paths` are resolved against the component directory, and a relative path that climbs
> out of it with `..` is rejected with "manifest path escapes the component directory", even when it stays under the
> base path. Paths are not relative to the stack manifest, and a directory entry is walked recursively, so
> `rbac/role.yaml` would be included once the bad entry is removed.

---

### Question 26
<!-- objective: 4.2 fixture: q0066 -->

To skip the offline checks for vendor objects, an engineer sets `validate: "false"` (quoted) on the kubernetes
component `vendor-crs`. What happens?

- a) The string is read as `false`, so Atmos skips the offline checks for `vendor-crs`
- b) The non-boolean value is ignored, so validation stays on as if the key were absent
- **c) `atmos validate stacks` reports a type error, and `atmos kubernetes validate` fails on it too** <-
- d) Only `atmos validate stacks` reports it, while `atmos kubernetes apply` validates as usual

> **Explanation:** `validate` must be a YAML boolean. `atmos validate stacks` reports "expected boolean, but got
> string", and `atmos kubernetes validate`, `apply` and `deploy` fail closed with "component 'validate' must be a
> boolean" instead of guessing. The string is neither coerced nor ignored, and the runtime commands do not rely on
> `validate stacks` to catch it.

---

### Question 27
<!-- objective: 4.3 -->

A kubernetes component has two git delivery targets, and neither sets `split`:

```yaml
provision:
  targets:
    fleet:
      kind: git
      repository: deployments
      path: clusters/dev/web
    overlay:
      kind: git
      repository: deployments
      path: overlays/dev/kustomization.yaml
```

What does `atmos kubernetes deploy` write for each target?

- a) A directory for both; `overlay` creates a folder named `kustomization.yaml` with one file per object
- b) One multi-document file for both, named `clusters/dev/web/manifest.yaml` and `overlays/dev/kustomization.yaml`
- c) A layout chosen from the rendered kinds: a single file when a `Kustomization` object is present
- **d) One file per object under `clusters/dev/web`, and one multi-document file at `overlays/dev/kustomization.yaml`** <-

> **Explanation:** When `split` is unset, Atmos infers it from the last segment of `path`: a name ending in `.yaml`,
> `.yml` or `.json` (any case) means a single multi-document file written to exactly that path, and anything else
> means a directory with one generated file per object. The rendered object kinds play no part, and an explicit
> `split` always wins over the inference.

---

### Question 28
<!-- objective: 3.3 -->

A native helm component in `components/helm/api` sets `values_files: [values/dev.yaml]`, meaning the file at
`<repo>/values/dev.yaml`. `atmos helm template api -s dev` works from the repository root but fails from a
subdirectory with `failed to read Helm values file "values/dev.yaml"`. Which change makes it work from any
directory?

- **a) Write the entry relative to the component directory, such as `../../../values/dev.yaml`** <-
- b) Write the entry relative to the folder of the stack manifest that declares `values_files`
- c) Nothing in the stack: Atmos resolves repository-root paths against the Atmos base path
- d) Make `components.helm.base_path` absolute so that every relative entry resolves under it

> **Explanation:** An entry that starts with `.` or exists under the component directory is resolved against the
> component directory, so it works from anywhere. Any other relative entry is passed through and read relative to
> the process working directory, which is why the repository-root path fails from a subdirectory. Entries are not
> relative to the stack manifest or the base path, and an absolute base path does not change how this entry is read.

---

### Question 29
<!-- objective: 5.2 -->

An engineer runs `atmos azure aks update-kubeconfig --cluster-name aks-dev --resource-group rg-dev --identity
dev-sub` without `--subscription-id`. Which subscription does Atmos use to describe the cluster?

- **a) The subscription of the authenticated Atmos identity `dev-sub`** <-
- b) None, because `--subscription-id` is required in identity mode
- c) The default subscription of the Azure CLI, as shown by `az account show`
- d) Each subscription the identity can access, searched in turn for the cluster

> **Explanation:** `--subscription-id` is optional; when it is omitted, Atmos uses the subscription from the
> authenticated identity's Azure credentials, and an `azure/aks` integration falls back the same way when
> `spec.cluster.subscription_id` is not set. The command does not ask the Azure CLI, and it does not search
> subscriptions for the cluster.

---

### Question 30
<!-- objective: 1.4 -->

In the `dev` stack, `config` depends on `ns`, `web` depends on `config`, and `metrics` has no dependencies. During
`atmos kubernetes apply --all -s dev`, the apply of `config` fails. What happens next?

- a) Atmos skips `web`, keeps going with `metrics`, and exits non-zero once the run is over
- b) Atmos lets `metrics` finish, because components of one dependency level run in parallel
- **c) Atmos returns the `config` error at once and starts no further component** <-
- d) Atmos deletes the `ns` objects it already applied, then exits with a non-zero status

> **Explanation:** Native kubernetes and helm bulk runs execute the selected components one at a time in
> topological order and stop at the first failure, so no component starts after `config` fails, wherever `metrics`
> falls in the order. They do not keep going with independent components, they do not run a dependency level in
> parallel, and they do not roll back the components that were already applied.

---

### Question 31
<!-- objective: 2.5 -->

Atmos deletes the Helmfile varfile after a run. Why do the docs still say never to put secrets in a Helmfile
component's `vars`?

- a) The varfile is private (`0600`), but Helmfile copies it into its world-readable cache
- b) Atmos removes the varfile in every case, but the values show up in the Helmfile command line
- **c) The plaintext `0644` varfile stays in the component folder when Helmfile fails** <-
- d) Atmos sends the vars on stdin, and Helmfile writes them to a temporary file of its own

> **Explanation:** Atmos writes the resolved `vars` as a world-readable (`0644`) plaintext YAML file in the component
> folder, passes it with `--state-values-file`, and deletes it only after Helmfile exits successfully; on failure the
> file stays, and `generate varfile` never deletes its file. The file is not private, the command line carries only
> the file path, and the vars are not sent on stdin. Secrets belong in `env`.

---

### Question 32
<!-- objective: 5.3 -->

A `gcp/gke` integration must target the zonal cluster `ci-pool` in project `acme-build`, zone `us-east1-b`.
Which `spec.cluster` block is complete and correct?

- a)
```yaml
cluster:
  name: ci-pool
  project_id: acme-build
  region: us-east1
```
- b)
```yaml
cluster:
  name: ci-pool
  project_id: acme-build
  location: us-east1
```
- c)
```yaml
cluster:
  name: ci-pool
  location: us-east1-b
```
- **d)** <-
```yaml
cluster:
  name: ci-pool
  project_id: acme-build
  location: us-east1-b
```

> **Explanation:** A GKE integration requires `name`, `project_id` and `location`, where `location` is the region of a
> regional cluster or the zone of a zonal cluster; Atmos addresses
> `projects/<project>/locations/<location>/clusters/<name>`. `region` is the EKS key, a region does not address a
> zonal cluster, and `project_id` is not taken from the provider.

---

### Question 33
<!-- objective: 3.4 fixture: q0073 -->

The `prod` stack imports an abstract base and defines a native helm component that inherits from it:

```yaml
helm:
  release:
    timeout: 5m
    wait:
      strategy: watcher
components:
  helm:
    release-defaults:          # from the imported catalog
      metadata: {type: abstract}
      release: {timeout: 15m, upgrade: {on_failure: rollback}}
    checkout:
      metadata: {inherits: [release-defaults]}
      release: {install: {on_failure: keep}}
```

What is the merged `release` section of `checkout` in `prod`?

- a) `{install: {on_failure: keep}, timeout: 5m, upgrade: {on_failure: rollback}, wait: {strategy: watcher}}`
- b) `{install: {on_failure: keep}, timeout: 15m}`
- c) `{install: {on_failure: keep}, timeout: 15m, upgrade: {on_failure: rollback}}`
- **d) `{install: {on_failure: keep}, timeout: 15m, upgrade: {on_failure: rollback}, wait: {strategy: watcher}}`** <-

> **Explanation:** The `release` tree is deep-merged from the stack-level `helm.release` defaults, then the base
> components, then the component itself, so the base's `15m` beats the stack-level `5m` while `wait` and `upgrade`
> are kept. The component's own `release` block is merged rather than replacing the inherited tree, and the
> stack-level defaults also reach components that set their own `release`.

---

### Question 34
<!-- objective: 5.4 fixture: q0074 -->

A team runs kubernetes components against a local k3s cluster in `local` and against EKS in `prod`. Which setup
follows the docs?

- **a) k3s: an `ambient` identity and the component's `env.KUBECONFIG`; EKS: an `aws/eks` integration via the identity** <-
- b) k3s and EKS: one `aws/eks` integration each, since that kind writes a kubeconfig for any API endpoint
- c) k3s: an `ambient` identity that must name a provider in `via.provider`; EKS: an `aws/eks` integration
- d) k3s: `components.kubernetes.kubeconfig_path` in `atmos.yaml`; EKS: an `aws/eks` integration via the identity

> **Explanation:** For a local cluster there is no cloud API to call, so an `ambient` identity passes the existing
> environment through and the component's `env.KUBECONFIG` points at the cluster. For EKS, an `aws/eks` integration
> linked to the identity with `via.identity` writes and exports the kubeconfig. An EKS integration describes an EKS
> cluster through the AWS API, ambient identities need no provider, and `components.kubernetes` has no
> `kubeconfig_path` setting.

---

### Question 35
<!-- objective: 6.2 -->

The `azure/aks` integration `dev/aks` (with `via.identity: dev-sub`) is configured correctly. Which TWO
invocations fail before Atmos contacts Azure? (Select TWO)

- a) `atmos azure aks update-kubeconfig --integration dev/aks`
- **b) `atmos azure aks update-kubeconfig --cluster-name aks-dev --resource-group rg-dev`** <-
- c) `atmos azure aks update-kubeconfig --cluster-name aks-dev --resource-group rg-dev --identity dev-sub`
- **d) `atmos azure aks update-kubeconfig aks -s dev`** <-
- e) `atmos azure aks update-kubeconfig --integration dev/aks --kubeconfig /tmp/aks.yaml`

> **Explanation:** Without `--integration`, the command needs `--cluster-name`, `--resource-group` and `--identity`
> together, and otherwise fails with "specify --integration, or --cluster-name, --resource-group, and --identity".
> It takes no positional component and has no `--stack` flag. The integration form, the full direct form and an
> integration with a `--kubeconfig` override all authenticate and call Azure.

---

### Question 36
<!-- objective: 5.4 -->

`atmos.yaml` defines the GKE integration `prod-gke`, and a component `auth` block adds `prod-gke-copy` with the
same cluster, identity and kubeconfig settings. Both link to the identity `prod-deployer` and auto-provision.
In one `atmos helm apply --all -s prod`, five components each authenticate `prod-deployer`. How often is the
kubeconfig provisioned?

- **a) Once for the run; a failed attempt is dropped from the cache, so the next authentication retries it** <-
- b) Twice, once for each integration name, because Atmos deduplicates integrations by their names
- c) Five times, because each authentication of the identity runs all its linked integrations again
- d) Once for the run; a failed attempt stays cached, so it is not retried until the next Atmos run

> **Explanation:** Auto-provisioned integrations run at most once per process for each target, and for kubeconfig
> integrations the key is the cluster plus the identity, alias and kubeconfig settings, not the integration name,
> so the two entries collapse into one. A failed run removes its key, so a later authentication in the same process
> tries again.

---

### Question 37
<!-- objective: 3.4 fixture: q0077 -->

The `qa` stack contains:

```yaml
helm:
  provision:
    default: gitops-repo
    targets:
      gitops-repo: {kind: git, repository: fleet, path: "envs/{{ .vars.stage }}/apps"}
components:
  helm:
    catalog:
      chart: oci://registry.example.com/charts/catalog
    catalog-direct:
      metadata: {component: catalog}
      chart: oci://registry.example.com/charts/catalog
      provision: {default: cluster}
```

Which statement is correct?

- a) `provision.default` beats the flag, so `atmos helm deploy catalog -s qa --target cluster` still commits to Git
- **b) `catalog` delivers to `gitops-repo` by default, and `catalog-direct` installs into the cluster** <-
- c) `catalog-direct` fails with "provision target not found", because no target is named `cluster`
- d) `atmos helm diff catalog -s qa` compares against `gitops-repo`, because it is the default target

> **Explanation:** Apply and deploy pick the target by `--target`, then `provision.default`, then the implicit
> `cluster` target (`kind: kubernetes`), which needs no definition. The stack-level `helm.provision` block is a
> default for every helm component, so `catalog` commits to `gitops-repo`. The flag wins over the default, and diff
> compares against the deployed release unless `--against` selects a target.

---

### Question 38
<!-- objective: 4.3 fixture: q0078 -->

A kubernetes component generates a Kustomize `Component` for a GitOps repository:

```yaml
manifests:
  - apiVersion: kustomize.config.k8s.io/v1alpha1
    kind: Component
    patches:
      - path: replicas.yaml
```

The object has no `metadata.name`. What does the team need for `atmos kubernetes validate` and the
apply/deploy gate to accept it?

- a) `validate: false` on the component, because the gate requires `metadata.name` on every object
- b) Nothing, and the same holds for a `Component` at `apiVersion: kustomize.config.k8s.io/v1beta1`
- c) Nothing, because objects of kind `Component` skip every offline check, including the kind check
- **d) Nothing extra: this exact `apiVersion` and `kind` pair needs no name, and validation stays on** <-

> **Explanation:** Offline validation exempts exactly two pairs from the `metadata.name` requirement:
> `kustomize.config.k8s.io/v1beta1` `Kustomization` and `kustomize.config.k8s.io/v1alpha1` `Component`. A
> `Component` at another apiVersion still needs a name, a given name must still be DNS-1123 valid, and the
> group/version/kind check still applies, so no `validate: false` is needed and only the name check is skipped.

---

### Question 39
<!-- objective: 6.2 fixture: q0079 -->

A reviewer tries six mistakes one at a time, each in an otherwise valid copy of the same stack. For which THREE
does `atmos validate stacks` fail? (Select THREE)

- **a) The helm component `web` sets `namespace: 2024` without quotes** <-
- b) The helm component `admin` pins `version: "9.9.9"`, which its chart registry does not publish
- **c) The helm component `worker` sets `auth.require_identity: "yes"`** <-
- d) The kubernetes component `jobs` lists `paths: [cron/not-there]`, a folder that does not exist
- **e) The Helmfile component `ingress` sets `auth: platform-admin` as a plain string** <-
- f) The helm component `admin` lists `values_files: [overrides/missing.yaml]`, a file that does not exist

> **Explanation:** Stack validation checks types and section shapes: an unquoted number where `namespace` must be a
> string, a string where `require_identity` must be a boolean, and an `auth` section that is a string instead of a
> map. It works offline, so a chart version is checked against the registry only when a helm command pulls the
> chart, and `paths` and `values_files` are not checked for existence until the component is rendered.

---

### Question 40
<!-- objective: 3.4 -->

The Helmfile component `ingress` declares `plugins: [diff@3.15.x]`. What happens when Atmos installs the
component's plugins?

- a) Atmos installs the newest 3.15 patch release of helm-diff that it can find
- b) Atmos accepts the entry but ignores the version and installs the latest release
- **c) Atmos rejects the entry; use a concrete tag such as `diff@v3.15.10`, or `latest`** <-
- d) Atmos rejects the entry, because built-in aliases such as `diff` take no version

> **Explanation:** A plugin spec is an alias (`diff`, `secrets`, `git`, `s3`, `unittest`), an `owner/repo` or a full
> URL, optionally pinned with `@version`, and the version must be a concrete tag or `latest`. Semver constraints such
> as `3.15.x` are rejected, so they neither track patch releases nor fall back to the latest release, and aliases do
> accept a pinned version.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | b | 2 | a | 3 | b | 4 | a |
| 5 | b | 6 | a | 7 | d | 8 | c |
| 9 | a | 10 | a,d | 11 | a | 12 | b |
| 13 | b | 14 | b | 15 | b | 16 | b |
| 17 | d | 18 | c | 19 | a,b | 20 | a,c |
| 21 | a,c,e | 22 | d | 23 | d | 24 | c |
| 25 | c | 26 | c | 27 | d | 28 | a |
| 29 | a | 30 | c | 31 | c | 32 | d |
| 33 | d | 34 | a | 35 | b,d | 36 | a |
| 37 | b | 38 | d | 39 | a,c,e | 40 | c |
