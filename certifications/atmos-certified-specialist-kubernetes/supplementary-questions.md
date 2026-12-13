# Atmos Certified Specialist - Kubernetes (ACS-K8S-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as render output overrides, inline manifests and multi-document entries, the Helmfile
command line Atmos builds, EKS token generation, provision targets for `helmfile template`, deleting objects whose
CRD is gone, quoted Kubernetes versions, the inputs of `atmos helm values`, chart repositories across profiles and
stack levels, AKS integration fields, values inheritance and a misspelled component type, all under the `2026-12`
edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 2.5 -->

A platform team is building a catalog of Helmfile components that several environments will share. Which TWO
practices do the Atmos docs for Helmfile components recommend? (Select TWO)

- **a) Keep explicit chart versions in the catalog defaults and override one only where an environment needs it** <-
- b) Combine every service into one Helmfile component so that a single `sync` deploys the whole platform
- c) Leave chart versions unset so that each environment picks up the newest chart on every run
- **d) Set `atomic: true` so that a failed deployment rolls back on its own** <-
- e) Place each component below its infrastructure in the stack file instead of declaring dependencies

> **Explanation:** The docs recommend centralized, explicitly pinned chart versions in catalog defaults, overridden
> only when necessary, and `atomic: true` so that a failed release is rolled back automatically. They advise separate
> Helmfile components for distinct services rather than one combined component, explicit versions rather than
> floating ones for reproducible deployments, and `dependencies.components` rather than file position to deploy a
> release after its infrastructure.

---

### Question 2
<!-- objective: 6.1 fixture: q0162 -->

The `gateway` component of type `kubernetes` sets a default render output:

```yaml
components:
  kubernetes:
    gateway:
      render:
        output:
          path: "out/{{ .vars.stage }}/gateway"
          split: true
```

A reviewer wants a single file to attach to a ticket and runs
`atmos kubernetes render gateway -s dev --output review.yaml`. What happens?

- a) The manifests print to stdout, because `render.output` applies only to bulk `--all` runs
- b) The flag is ignored, and `out/dev/gateway` gets one file per object as configured
- c) The command fails, because `--output` cannot be combined with a configured `split: true`
- **d) Atmos writes every object to `review.yaml` as one multi-document file and skips `out/dev/gateway`** <-

> **Explanation:** Output flags override the component's `render.output` for that run: a non-empty `--output`
> replaces the configured path and clears the configured `split`, so Atmos writes one multi-document file and reports
> that it rendered the objects to `review.yaml`. The configured output is used for every single-component render,
> not only for `--all`, the flag is not ignored, and no split error occurs because `--output` turns split off.

---

### Question 3
<!-- objective: 1.1 fixture: q0163 -->

A team deploys the `storefront` chart with a native `helm` component in each stage. They also need a ResourceQuota
named after the stage (`shop-quota-dev` in `dev`), which the chart does not create. The object must be defined
inline in the stack manifest, with no extra files. Which approach meets these requirements?

- **a) A `kubernetes` component whose inline `manifests` entry names the object `shop-quota-{{ .vars.stage }}`** <-
- b) A `manifests` list next to `chart` on the `helm` component, which Atmos appends to the chart output
- c) A `kubernetes` component with the object in a YAML file in its folder, since inline objects are rejected
- d) A `kubernetes` component with inline `manifests` and a fixed name, as templates stay literal there

> **Explanation:** Only `kubernetes` components accept inline objects in a `manifests` list, and their values are
> processed with the stack's templates, so the name becomes `shop-quota-dev`. A `helm` component has no `manifests`
> key: `atmos validate stacks` reports that the property is not allowed. Inline objects are supported, so a file is
> not needed, and the template in the name is rendered rather than kept literally.

---

### Question 4
<!-- objective: 2.1 -->

An engineer runs this command:

```bash
atmos helmfile diff ingress -s dev --global-options="--no-color --namespace=edge" -- --context 3
```

Which `helmfile` command line does Atmos execute? `<varfile>` stands for the varfile that Atmos generates for the
component.

- a) `helmfile --state-values-file <varfile> diff --no-color --namespace=edge --context 3`
- b) `helmfile diff --state-values-file <varfile> --context 3 --no-color --namespace=edge`
- **c) `helmfile --state-values-file <varfile> --no-color --namespace=edge diff --context 3`** <-
- d) `helmfile --state-values-file <varfile> "--no-color --namespace=edge" diff --context 3`

> **Explanation:** Atmos puts the varfile first, then the global options, then the subcommand, then the native
> arguments that follow `--`. The quoted `--global-options` value is split on spaces into separate options and
> inserted before the subcommand, not appended after it like the native arguments, and it is not passed as a single
> quoted argument.

---

### Question 5
<!-- objective: 5.1 -->

A kubeconfig user entry runs `atmos aws eks token --cluster-name prod-eks --region us-east-2 --identity prod-admin`
to get credentials. The developer's shell also exports `AWS_PROFILE=legacy-admin`. How does Atmos produce the token?

- **a) It presigns an STS request with the identity's credentials and ignores the `AWS_PROFILE` in the shell** <-
- b) It requests a token from the EKS API with the identity's credentials and prints it as an ExecCredential
- c) It signs with the `legacy-admin` profile, because an exported `AWS_PROFILE` wins over `--identity`
- d) It first re-runs the identity's `aws/eks` integration, which rewrites the kubeconfig entry, then signs

> **Explanation:** The command authenticates the identity with integrations skipped, exports its credentials into the
> Atmos process and unsets `AWS_PROFILE`, then presigns an STS `GetCallerIdentity` request bound to the cluster by
> the `x-k8s-aws-id` header and encodes it as a `k8s-aws-v1.` token. It makes no EKS API call, the shell's profile
> is not used, and no integration runs, so the kubeconfig is not rewritten while kubectl asks for a token.

---

### Question 6
<!-- objective: 2.2 -->

A Helmfile component is configured with two provision targets:

```yaml
components:
  helmfile:
    echo:
      provision:
        default: cluster
        targets:
          cluster:
            kind: kubernetes
          gitops:
            kind: git
            repository: deployments
            path: "apps/{{ .vars.stage }}/echo"
```

CI runs `atmos helmfile template echo -s dev --target gitops`. What happens?

- a) Atmos forwards `--target gitops` to `helmfile template`, which writes the output to a `gitops` folder
- **b) Atmos runs `helmfile template`, captures the rendered manifests and delivers them to the `gitops` Git target** <-
- c) Atmos renders the manifests and applies them to the cluster, because `provision.default` is `cluster`
- d) Atmos ignores `--target`, because provision targets apply only to `atmos helm` and `atmos kubernetes`

> **Explanation:** `--target` is an Atmos flag: Atmos removes it from the arguments it passes to Helmfile, runs
> `helmfile template` with the generated varfile, captures the output and delivers it to the selected Git target.
> Without `--target`, or with the cluster target, the rendered manifests go to stdout: `helmfile template` never
> applies anything to a cluster. Helmfile components support provision targets for this command too.

---

### Question 7
<!-- objective: 4.1 -->

An operator's CRD was removed from the cluster by hand. The team then runs
`atmos kubernetes delete operator-config -s dev`. The rendered manifests contain two custom resources of that CRD's
kind, a ConfigMap that someone already deleted, and a Deployment that still exists. What does Atmos report?

- a) It fails on the first custom resource, because its kind can no longer be mapped to a resource
- b) It fails on the ConfigMap, because deleting an object that does not exist returns an error
- **c) It reports the custom resources and the ConfigMap as `not-found` and deletes the Deployment** <-
- d) It runs `kubectl delete --ignore-not-found`, so the missing objects are skipped without output

> **Explanation:** Delete resolves each object through discovery and a RESTMapper and deletes it with the Kubernetes
> dynamic client. An object that no longer exists is reported as `not-found`, and so is an object whose kind the
> cluster no longer serves, which Atmos confirms through discovery before treating the mapping error as not-found.
> Neither case fails the run, and the command does not need the `kubectl` binary.

---

### Question 8
<!-- objective: 3.1 fixture: q0168 -->

A `helm` component sets the Kubernetes version that its chart sees when it is rendered client-side:

```yaml
components:
  helm:
    ledger:
      chart: .
      namespace: finance
      kube_version: 1.30
```

What does Atmos do with this value?

- a) It converts the number back to the string `"1.30"` and renders the chart against Kubernetes 1.30
- b) It accepts the value with a warning, and the chart renders against Helm's built-in Kubernetes version
- c) It keeps the value as written and checks it only when `atmos helm apply` reaches the cluster
- **d) It reads the number `1.3`, which `validate stacks` and the Helm commands reject** <-

> **Explanation:** An unquoted `1.30` is a YAML number, so the merged configuration holds `1.3`. The stack schema
> requires a string, and the Helm commands refuse the value with an error that asks for a quoted string such as
> `"1.30.0"`. Atmos does not convert the number back, it does not fall back to the default with a warning, and the
> value is checked before any cluster operation.

---

### Question 9
<!-- objective: 3.3 fixture: q0169 -->

The local chart of the native `helm` component `checkout` has its own `values.yaml` with `chartDefault: from-chart`.
The stack `dev` contains:

```yaml
helm:
  values:
    cluster: shared-east
components:
  helm:
    checkout:
      chart: .
      values_files:
        - tuning.yaml
      vars:
        team: payments
      env:
        CHECKOUT_MODE: canary
```

Which THREE inputs appear in the output of `atmos helm values checkout -s dev -f hotfix.yaml`? (Select THREE)

- **a) The keys from `tuning.yaml`, listed in `values_files`** <-
- b) `chartDefault: from-chart` from the chart's own `values.yaml`
- **c) `cluster: shared-east` from the stack-level `helm.values`** <-
- d) `team: payments` from the component's `vars`
- **e) The keys from `hotfix.yaml`, passed with `-f`** <-
- f) `CHECKOUT_MODE: canary` from the component's `env`

> **Explanation:** `atmos helm values` prints the values Atmos passes to Helm: the `values_files`, the merged
> `values` (including stack-level `helm.values` defaults) and any invocation overrides such as `-f`. It never loads
> the chart, so the chart's own `values.yaml` defaults are not shown. `vars` are template context rather than chart
> values, and `env` is exported to the process environment.

---

### Question 10
<!-- objective: 4.2 fixture: q0170 -->

A `kubernetes` component `feature-flags` declares these inline manifests:

```yaml
manifests:
  - |
    apiVersion: v1
    kind: ConfigMap
    metadata: {name: flags-alpha}
    ---
    apiVersion: v1
    kind: ConfigMap
    metadata: {name: flags-beta}
  - apiVersion: v1
    kind: List
    items:
      - {apiVersion: v1, kind: ConfigMap, metadata: {name: flags-gamma}}
      - {apiVersion: v1, kind: Secret, metadata: {name: flags-delta}}
```

How many objects does `atmos kubernetes validate feature-flags -s dev` report?

- **a) Four: both documents of the string entry, plus each of the two items of the `List`** <-
- b) Three: the first document of the string entry and the two `List` items
- c) Three: both documents of the string entry and the `List` as one object
- d) None: validation fails, because each `manifests` entry must be a YAML map

> **Explanation:** A string entry is decoded document by document, so both ConfigMaps become objects, and an object of
> kind `List` is expanded into its items. The render output keeps that order: `flags-alpha`, `flags-beta`,
> `flags-gamma`, `flags-delta`. Extra documents in a string are not dropped, the `List` is not passed on as one
> object, and string entries are valid next to map entries.

---

### Question 11
<!-- objective: 1.2 fixture: q0171 -->

`atmos.yaml` declares two chart repositories, and the `ci` profile points one of them at an internal mirror:

```yaml
# atmos.yaml
components:
  helm:
    repositories:
      - {name: grafana, url: "https://grafana.github.io/helm-charts"}
      - {name: jetstack, url: "https://charts.jetstack.io"}
# profiles/ci/atmos.yaml
components:
  helm:
    repositories:
      - {name: grafana, url: "https://charts-proxy.corp.example.com/grafana"}
```

Which repositories are configured when a CI job runs Atmos with `--profile ci`?

- **a) Only `grafana` at the mirror URL; `jetstack` is gone while the profile is active** <-
- b) `grafana` at the mirror URL and `jetstack`, because list entries are merged by `name`
- c) `grafana` at both URLs and `jetstack`, because the profile list is appended to the base list
- d) Both public entries, because a profile can change `auth` but not `components.helm` settings

> **Explanation:** A profile is merged over the base configuration, and a list in the profile replaces the base list
> as a whole, so `describe config --profile ci` shows only the mirror entry. Entries are not merged by `name` or
> appended, so any repository the profile does not repeat is gone while the profile is active. A profile can override
> `components.helm` like other `atmos.yaml` sections.

---

### Question 12
<!-- objective: 3.2 fixture: q0172 -->

Chart repositories are declared at three levels:

```yaml
# atmos.yaml
components:
  helm:
    repositories:
      - {name: bitnami, url: "https://charts.bitnami.com/bitnami"}
# stacks/deploy/dev.yaml
helm:
  repositories:
    - {name: platform, url: "https://charts.platform.example.com"}
components:
  helm:
    metrics:
      chart: vendor-mirror/victoria-metrics
      repositories:
        - {name: vendor-mirror, url: "https://mirror.example.net/charts"}
```

What does `atmos describe component metrics -s dev --format json --query .repositories` show?

- a) `platform` and `vendor-mirror`, because the component list is appended to the stack-level list
- b) `bitnami`, `platform` and `vendor-mirror`, because all three levels are merged by name
- **c) Only `vendor-mirror`, because a component's own list replaces the stack-level `helm` list** <-
- d) An error, because `repositories` is valid only in `atmos.yaml`, not in a stack manifest

> **Explanation:** Stack-level `helm.repositories` is a default for the stack's helm components and merges like other
> lists, so a component with its own list replaces it; a component without one keeps `platform`. Repositories from
> `atmos.yaml` never appear in `describe component`: Atmos merges them by name only when a command runs, and they
> show in `describe config`. A stack-level `repositories` list passes `validate stacks`.

---

### Question 13
<!-- objective: 5.2 -->

A team adds this integration to `atmos.yaml`:

```yaml
auth:
  integrations:
    staging/aks:
      kind: azure/aks
      via:
        identity: azure-staging
      spec:
        cluster:
          name: staging-aks
          location: westeurope
```

`atmos azure aks update-kubeconfig --integration=staging/aks` fails. Which change fixes the integration?

- a) Add `subscription_id` under `spec.cluster`, because every AKS integration requires one
- **b) Add `resource_group` under `spec.cluster`, which AKS requires with `name`** <-
- c) Rename `location` to `region`, because AKS integrations read the cluster region from `region`
- d) Move `name` and `location` from `spec.cluster` up to `spec`, where AKS integrations read them

> **Explanation:** An `azure/aks` integration requires `spec.cluster.name` and `spec.cluster.resource_group`, and
> without the resource group it fails with an error that the integration has no `resource_group` configured.
> `subscription_id` is an optional override that defaults to the identity's subscription, `region` belongs to EKS
> clusters, and the cluster fields live under `spec.cluster`.

---

### Question 14
<!-- objective: 1.3 fixture: q0174 -->

The stack `prod` imports a catalog file (chart settings are omitted here):

```yaml
# stacks/catalog/worker.yaml
components:
  helm:
    worker/defaults:
      metadata: {type: abstract}
      values:
        queue: default
        resources: {limits: {memory: 512Mi}}
# stacks/deploy/prod.yaml
helm:
  values:
    region: us-east-2
    queue: shared-pool
    resources: {requests: {cpu: 250m}}
components:
  helm:
    worker:
      metadata: {inherits: [worker/defaults]}
      values:
        resources: {limits: {memory: 1Gi}}
```

What are the merged `values` of `worker` in `prod`?

- a) `{queue: shared-pool, region: us-east-2, resources: {limits: {memory: 1Gi}, requests: {cpu: 250m}}}`
- b) `{queue: default, region: us-east-2, resources: {limits: {memory: 1Gi}}}`
- c) `{queue: default, resources: {limits: {memory: 1Gi}}}`
- **d) `{queue: default, region: us-east-2, resources: {limits: {memory: 1Gi}, requests: {cpu: 250m}}}`** <-

> **Explanation:** Helm `values` deep-merge from the lowest to the highest layer: the stack-level `helm.values`, then
> the base components in `metadata.inherits`, then the component's own `values`. The base's `queue` therefore beats
> the stack-level `shared-pool`, `region` and `requests` survive from the lowest layer, and the component's
> `limits.memory` overrides the base. Nested maps merge key by key, so no layer replaces a whole map.

---

### Question 15
<!-- objective: 6.2 fixture: q0175 -->

A stack manifest contains this component:

```yaml
vars:
  stage: staging
components:
  helmfiles:
    cert-manager:
      vars:
        installCRDs: true
```

`atmos describe component cert-manager -s staging` reports that it could not find the component in the stack.
Which statement describes how Atmos treats this manifest?

- a) `atmos validate stacks` fails with an error that `helmfiles` is not a known component type
- **b) `atmos validate stacks` passes, and `atmos list components` reports that no components were found** <-
- c) `atmos list components` shows `cert-manager` under an unknown component type named `helmfiles`
- d) Atmos maps `helmfiles` to the `helmfile` type, so the error comes from a missing component folder

> **Explanation:** A misspelled type key is not reported: the stack passes validation, `list components` finds
> nothing, and `describe component` fails with "Could not find the component cert-manager in the stack staging". The
> key is not mapped to `helmfile` and not listed as an unknown type. When a component that is in the manifest
> "does not exist", check the component type key first.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a,d    | 2 | d      | 3 | a      |
| 4 | c      | 5 | a      | 6 | b      |
| 7 | c      | 8 | d      | 9 | a,c,e  |
| 10 | a     | 11 | a     | 12 | c     |
| 13 | b     | 14 | d     | 15 | b     |
