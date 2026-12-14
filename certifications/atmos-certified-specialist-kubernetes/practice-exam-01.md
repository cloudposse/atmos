# Atmos Certified Specialist - Kubernetes (ACS-K8S-001) - Practice Exam 1 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 6.1 fixture: q0001 -->

The `api` kubernetes component in the `dev` stack sets `paths: [manifests]`, and
`components/kubernetes/api/manifests/config.yaml` contains:

```yaml
# Runtime settings for the api service.
metadata:
  name: api-config
data:
  retries: "3"
  mode: 'fast'
kind: ConfigMap
apiVersion: v1
```

A reviewer compares the output of `atmos kubernetes render api -s dev` byte by byte with this file. What does
render print?

- a) The file exactly as written, with the comment line and the original key order
- b) The original key order with the comment dropped and `retries: 3` written as a number
- c) Keys sorted alphabetically, the comment kept, and `mode: 'fast'` still single-quoted
- **d) Keys sorted alphabetically, the comment dropped, `mode: fast` unquoted and `retries: "3"` still quoted** <-

> **Explanation:** Render decodes every object and serializes it again, so keys come out in alphabetical order
> (`apiVersion`, `data`, `kind`, `metadata`), comments are lost and quoting is normalized, while a string that looks
> like a number keeps its quotes so it stays a string. Render does not copy the file text, so neither the comment nor
> the original order survives, and `"3"` is not turned into a number. Compare parsed objects, not bytes, when checking
> render output against hand-written files.

---

### Question 2
<!-- objective: 4.1 -->

A team wants a Terraform-style review gate for the `app` kubernetes component: run
`atmos kubernetes plan app -s prod` in a pull request, then apply exactly what was reviewed after the merge. What
does `plan` do in this version?

- a) It saves a plan file that a later `atmos kubernetes apply` reads and applies unchanged
- b) It runs `kubectl diff` against the cluster and stores the result in the job summary
- c) It is the alias of `atmos kubernetes deploy`, so it applies after printing the diff
- **d) It is the alias of `diff` and saves nothing for `apply` to reuse** <-

> **Explanation:** In v1, `plan` runs the same operation as `diff`: render, server-side dry-run apply, read the live
> objects and report what would be created or changed. No plan file is written, so a later `apply` renders the current
> stack configuration again. Neither command runs `kubectl diff` or needs the kubectl binary, and `deploy` is the alias
> of `apply`, not of `plan`.

---

### Question 3
<!-- objective: 3.1 -->

A GitOps producer job runs:

```bash
atmos helm diff web -s prod --from-manifest last-release.yaml --against=target:deployment-repo
```

Which baseline does Atmos compare the freshly rendered chart against?

- a) The manifests in the `deployment-repo` target, because `--against` outranks a local file
- **b) Only the local `last-release.yaml` file, and the run needs no cluster or Git access** <-
- c) The deployed release, because combining two baseline flags falls back to the default
- d) None, because `--from-manifest` and `--against` are rejected as mutually exclusive

> **Explanation:** Diff picks exactly one baseline by precedence: `--from-manifest`, then `--against`, then the
> deployed release. The local file therefore wins, and that mode is fully offline. The two flags are not rejected
> together, `--against` does not outrank the file, and the deployed release is used only when no flag selects another
> baseline.

---

### Question 4
<!-- objective: 2.1 fixture: q0004 -->

`atmos.yaml` sets `components.helmfile.command: /opt/bin/helmfile`. The `dev` stack contains:

```yaml
helmfile:
  command: helmfile-0.170
components:
  helmfile:
    ingress:
      vars:
        replicas: 2
    api:
      command: /usr/local/bin/helmfile-1.1
```

Which executable does Atmos resolve for `ingress` and for `api` in `dev` when no `--command` flag is given?

- a) `/opt/bin/helmfile` for both, because the `atmos.yaml` setting is applied last
- **b) `helmfile-0.170` for `ingress` and `/usr/local/bin/helmfile-1.1` for `api`** <-
- c) `/opt/bin/helmfile` for `ingress` and `/usr/local/bin/helmfile-1.1` for `api`
- d) `helmfile-0.170` for both, since the stack-level section beats components

> **Explanation:** The command resolves from the lowest to the highest layer: `atmos.yaml`, the stack-level
> `helmfile.command`, base components, the component's own `command`, then `overrides.command`. `ingress` takes the
> stack-level value and `api` its own. The `atmos.yaml` value is the lowest layer, the stack-level section is not
> skipped, and a component's own `command` beats the stack-level default.

---

### Question 5
<!-- objective: 1.1 fixture: q0005 -->

The logging team has a Kustomize overlay whose `kustomization.yaml` pulls the Loki chart through `helmCharts`, and
they want Atmos to deploy it with values that vary by stack. They try a kubernetes component with
`provider: kustomize`, and `atmos kubernetes render logging -s dev` fails with `must specify --enable-helm`. What
should they do?

- **a) Deploy the chart as a native helm component with its values in the stack** <-
- b) Install the `helm` binary on PATH so the kustomize provider can inflate the chart
- c) Switch to `provider: kubectl`, which renders the chart from the `helmCharts` entry
- d) Add `--enable-helm` after `--` so Atmos passes it on to the Kustomize build step

> **Explanation:** Atmos builds Kustomize roots in-process with the Kustomize Go API and without Helm chart
> inflation, so an overlay with `helmCharts` fails before anything is downloaded. Charts belong in native helm
> components, whose `values` are merged through stacks. Atmos runs no `helm` or `kustomize` binary for kubernetes
> components and has no option that enables inflation, and the kubectl provider loads plain manifests rather than
> rendering charts.

---

### Question 6
<!-- objective: 5.1 -->

`atmos.yaml` defines the `aws/eks` integration `dev/eks`, whose `spec.cluster.kubeconfig` sets
`path: ~/.config/atmos/kube/dev`, `mode: "0600"` and `update: replace`. An engineer runs:

```bash
atmos aws eks update-kubeconfig --integration dev/eks --kubeconfig /tmp/dev-kube --alias dev
```

What is the result?

- a) Both flags are ignored, because `--integration` always uses the stored integration settings
- b) Atmos writes `/tmp/dev-kube` and saves the new path and alias into the integration in `atmos.yaml`
- c) Atmos writes `/tmp/dev-kube`, but `mode` and `update` fall back to their defaults for this run
- **d) This run writes `/tmp/dev-kube` with context `dev` and keeps the configured `mode` and `update`** <-

> **Explanation:** On the integration path, `--kubeconfig` and `--alias` override `spec.cluster.kubeconfig.path` and
> `spec.cluster.alias` for that run only. Atmos applies them to a copy of the integration config, so the other
> kubeconfig settings are kept and nothing is written back to `atmos.yaml`. The next `atmos auth login` writes to the
> configured path again.

---

### Question 7
<!-- objective: 2.1 fixture: q0007 -->

A runbook tells operators to run `atmos helmfile deploy ingress -s prod`. Which Helmfile operation does this run?

- a) `helmfile sync`, because Atmos maps deploy to a full reconcile of every release
- **b) `helmfile apply`, because `deploy` is an alias of the `apply` subcommand** <-
- c) Helmfile's own `deploy` subcommand, which Atmos passes through unchanged
- d) `helmfile diff` followed by `helmfile sync`, run as two separate processes

> **Explanation:** `deploy` is an alias of `atmos helmfile apply`, so Atmos runs `helmfile apply` and fires the apply
> hook events. `sync` is a separate subcommand, Helmfile has no `deploy` subcommand that could be passed through, and
> the alias does not start a diff process followed by a sync process.

---

### Question 8
<!-- objective: 5.1 -->

An `aws/eks` integration writes the cluster `arn:aws:eks:us-east-1:111111111111:cluster/prod` and sets no `alias`.
`atmos.yaml` sets `auth.realm: payments`. What is the name of the kubeconfig context?

- a) `payments/prod`, the realm joined to the short cluster name
- b) `arn:aws:eks:us-east-1:111111111111:cluster/prod`, since realms affect only user names
- **c) `payments/arn:aws:eks:us-east-1:111111111111:cluster/prod`, because an explicit realm prefixes it** <-
- d) `payments-arn:aws:eks:us-east-1:111111111111:cluster/prod`, joined with a hyphen

> **Explanation:** Without an alias, the context is named after the cluster ARN, and an explicit realm (`auth.realm` or
> `ATMOS_AUTH_REALM`) is put in front of it with a `/`. The realm changes the user name too, so it does not affect user
> names only, and the short cluster name is never the default. A realm that Atmos derives on its own leaves the bare
> ARN, and an `alias` replaces the whole name.

---

### Question 9
<!-- objective: 1.1 fixture: q0009 -->

An engineer new to Atmos writes this Helmfile component:

```yaml
components:
  helmfile:
    metrics:
      chart: prometheus-community/kube-state-metrics
      values:
        replicas: 2
```

What happens, and where do the chart and its values belong?

- a) It works: Atmos passes `chart` to Helmfile and merges `values` into the release values
- b) It works for `values`, but `chart` is ignored, since Helmfile reads the chart from `vars.chart`
- c) Only `chart` is rejected by `atmos validate stacks`; it belongs in `settings.helmfile.chart`
- **d) `validate stacks` rejects both keys; releases go in `helmfile.yaml`, which reads `vars` as `.Values`** <-

> **Explanation:** A helmfile component has no `chart` or `values` section, so the schema rejects both
> (`additionalProperties 'values', 'chart' not allowed`). Releases, charts and chart values are defined in the
> component's `helmfile.yaml`, and the stack passes data through `vars`, which Helmfile reads as `.Values.<name>`.
> There is no `vars.chart` or `settings.helmfile.chart` convention that selects a chart.

---

### Question 10
<!-- objective: 2.2 -->

An engineer runs `atmos helmfile diff ingress -s dev` in a color terminal and gets colored helm-diff output, but the
same command with stdout redirected to a file writes plain text. Neither `atmos.yaml`, the component `env` nor the
shell sets `HELM_DIFF_COLOR`. Which statement explains this?

- a) Atmos always exports `HELM_DIFF_COLOR=true`, and Helmfile strips colors when writing to a file
- **b) Atmos adds `HELM_DIFF_COLOR=true` only when its own color decision for stdout is on** <-
- c) helm-diff detects the terminal itself, because Helmfile hands it the real stdout unchanged
- d) Atmos sets `HELM_DIFF_COLOR=false` for files and overrides any user value

> **Explanation:** Helmfile pipes helm-diff's output, so helm-diff cannot see the terminal. Atmos adds
> `HELM_DIFF_COLOR=true` to the Helmfile process when its color decision for stdout is on (it honors `NO_COLOR` and
> `--force-color`) and the variable is not already set in the `atmos.yaml` `env`, the component `env` or the parent
> environment. A redirected stdout turns that decision off, and a value the user sets, even an empty one, is never
> overwritten.

---

### Question 11
<!-- objective: 1.2 fixture: q0011 -->

`atmos.yaml` contains:

```yaml
components:
  helmfile:
    base_path: components/helmfile
    use_eks: false
```

To turn on the EKS step in one CI job only, the job exports `ATMOS_COMPONENTS_HELMFILE_USE_EKS=yes` and
`ATMOS_COMPONENTS_HELMFILE_KUBECONFIG_PATH=/dev/shm`. What happens when the job runs
`atmos helmfile diff ingress -s dev --identity ci-deployer`?

- a) The EKS step is on, because any non-empty value turns the setting on
- **b) Atmos stops with an invalid configuration error, since `yes` is not a boolean** <-
- c) Nothing changes, because `atmos.yaml` takes precedence over environment variables
- d) The value is ignored with a warning, and `use_eks` stays `false` from `atmos.yaml`

> **Explanation:** `ATMOS_COMPONENTS_HELMFILE_USE_EKS` overrides the `atmos.yaml` value and is parsed as a boolean,
> so values such as `true`, `TRUE` or `1` would turn the EKS step on. `yes` does not parse, so loading the
> configuration fails with `invalid configuration: ATMOS_COMPONENTS_HELMFILE_USE_EKS` before the command does
> anything. The value is neither treated as truthy nor ignored, and environment variables override `atmos.yaml`
> rather than the reverse.

---

### Question 12
<!-- objective: 4.1 -->

A laptop has no kubeconfig and no route to any cluster. Which TWO `atmos kubernetes` commands need a reachable
Kubernetes API server? (Select TWO)

- **a) `atmos kubernetes diff web -s prod`** <-
- b) `atmos kubernetes render web -s prod`
- c) `atmos kubernetes validate web -s prod`
- **d) `atmos kubernetes delete web -s prod`** <-
- e) `atmos kubernetes apply web -s prod --target deployment-repo`, where the target has `kind: git`

> **Explanation:** Diff sends each object through a server-side dry-run apply and reads the live object, and delete
> looks up the resource mappings and deletes the objects, so both contact the API server. Render and validate without
> `--server` work offline. Apply to a `kind: git` target clones, commits and pushes the rendered manifests instead of
> creating a Kubernetes client.

---

### Question 13
<!-- objective: 3.1 -->

The `monitoring` helm component sets:

```yaml
api_versions:
  - monitoring.coreos.com/v1
  - monitoring.coreos.com/v1/ServiceMonitor
```

Its chart renders a ServiceMonitor only when `.Capabilities.APIVersions.Has "monitoring.coreos.com/v1/ServiceMonitor"`
is true. What does `atmos helm template monitoring -s dev --api-versions policy.acme.io/v1` render?

- a) The ServiceMonitor, because the flag adds `policy.acme.io/v1` to the component's own list
- **b) No ServiceMonitor, because the flag replaces the component's `api_versions` for this run** <-
- c) An error, because the chart checks for an API that is missing from the capabilities
- d) The ServiceMonitor, because `template` reads the API versions from the live cluster

> **Explanation:** `--api-versions` replaces the component's `api_versions` list instead of extending it, so the
> ServiceMonitor API is no longer reported and the gated object is silently left out; a missing API does not raise an
> error. `template` renders client-side with only the configured or passed capabilities. Installs and upgrades against
> a cluster are the operations that use the live server's capabilities.

---

### Question 14
<!-- objective: 5.2 -->

An `azure/aks` integration names the cluster `core` in the resource group `platform` and sets no `subscription_id`.
The kubeconfig holds entries for two clusters with that name and resource group in different subscriptions. What
happens to them on `atmos auth logout`?

- a) Logout fails with an ambiguity error until `subscription_id` is added
- b) Atmos removes both entries, since each matches the resource group and name
- **c) Atmos cannot tell which entry it owns, logs that at debug level and removes neither** <-
- d) Atmos removes the first matching entry it finds and keeps the other one

> **Explanation:** Without `subscription_id`, cleanup matches kubeconfig entries by the resource-ID suffix, and two
> matches are ambiguous ("set subscription_id to disambiguate"). Cleanup is best effort, so it logs this at debug level
> and leaves the entries in place instead of failing the logout. It never guesses by deleting the first match or every
> match.

---

### Question 15
<!-- objective: 3.1 fixture: q0015 -->

An engineer is about to uninstall a release with `atmos helm delete api -s prod`. Which THREE flags does the delete
command accept? (Select THREE)

- **a) `--wait=watcher`** <-
- b) `--on-failure=keep`
- **c) `--timeout=10m`** <-
- d) `--history-max=5`
- **e) `--no-hooks`** <-
- f) `--dependency-update`

> **Explanation:** Delete registers its own `--wait` strategy, a `--timeout` for the uninstall and `--no-hooks`.
> `--on-failure` and `--history-max` are install and upgrade settings registered only on `apply` and `deploy`, and
> `--dependency-update` is not registered on `delete`, because uninstalling never loads the chart.

---

### Question 16
<!-- objective: 1.3 fixture: q0016 -->

`stacks/catalog/api.yaml` contains:

```yaml
components:
  helm:
    api/defaults:
      metadata:
        type: abstract
      chart: oci://ghcr.io/acme/charts/api
      version: "2.3.0"
      values:
        replicaCount: 3
```

The `dev` stack imports it and defines `api`, with `metadata.inherits: [api/defaults]` and
`values.image.tag: "2.3.1"`, and `api-worker`, with only `values.replicaCount: 1`. What do
`atmos helm values api -s dev` and `atmos helm values api-worker -s dev` do?

- a) Both fail, because `chart` and `version` are not inherited and must be repeated
- **b) `api` prints `replicaCount: 3` and the tag; `api-worker` fails without a chart** <-
- c) Both succeed, because `helm values` never needs a chart reference to merge values
- d) `api` succeeds, and `api-worker` uses a chart named after itself

> **Explanation:** `chart` and `version` are inherited like other sections, so `api` gets the base chart and the merged
> values. Every concrete helm component must end up with a `chart`, and the check runs for every helm command,
> including `values`, so `api-worker` fails with `helm component is missing a 'chart' reference`. Atmos never derives a
> chart from the component name.

---

### Question 17
<!-- objective: 2.3 fixture: q0017 -->

`atmos.yaml` sets `components.helmfile.use_eks: true`, `kubeconfig_path: /dev/shm` and `cluster_name: plat-eks`. It
has no `auth` section and no `helm_aws_profile_pattern`. The CI runner exports `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`. What happens on `atmos helmfile diff ingress -s dev`?

- a) It runs `aws eks update-kubeconfig` with the runner's keys from the default AWS chain
- b) It skips the EKS step and runs Helmfile against the current `KUBECONFIG` context
- c) It runs `aws eks update-kubeconfig --profile default`, since no pattern is set
- **d) It fails before running `aws`, asking for `--identity` or `helm_aws_profile_pattern`** <-

> **Explanation:** With `use_eks: true`, Atmos takes AWS authentication from the `--identity` flag first and the
> deprecated `helm_aws_profile_pattern` second. With neither, it stops with `helmfile AWS authentication is required`
> before it runs `aws eks update-kubeconfig` or Helmfile. It does not fall back to the default AWS credential chain
> or a `default` profile, and it does not skip the EKS step while `use_eks` is on.

---

### Question 18
<!-- objective: 3.2 -->

`atmos.yaml` lists two entries under `components.helm.repositories`: `bitnami` and `acme-internal`, whose host is down
today. The `api` component uses `chart: oci://ghcr.io/acme/charts/api` and sets no `repository`.
`atmos helm template api -s dev` fails with "is not a valid chart repository or cannot be reached". Why?

- a) Atmos routes OCI charts through the first configured repository
- b) The OCI registry rejected the request, and Atmos reports it with a repository message
- **c) Before `template`, Atmos adds and refreshes every merged repository, used or not** <-
- d) `template` reads the deployed release first, which records `acme-internal` as its source

> **Explanation:** Before `template`, `diff` and `apply`, Atmos sets up every merged repository (global and component
> entries) and downloads each index, even when the chart is local or `oci://` and uses none of them, so one unreachable
> repository fails the command. Only a component with an explicit `repository:` URL skips this step, unless
> `--dependency-update` is passed, and `values` and `delete` never set up repositories. OCI charts are not routed
> through a repository, and `template` does not read a deployed release.

---

### Question 19
<!-- objective: 6.1 fixture: q0019 -->

The `web` helm component sets `values_files: [values/prod.yaml]` and `values: {replicaCount: 2}`. The file sets
`replicaCount: 6` and `resources.limits.cpu: 500m`. `atmos describe component web -s dev` shows `values` as only
`replicaCount: 2`. Which statement is correct?

- a) The file is also ignored at deploy time, because describe shows the final chart values
- b) Describe lists the contents of `values/prod.yaml` under a separate `values_files` map
- **c) `atmos helm values web -s dev` shows the merged result: `replicaCount: 2` and the CPU limit** <-
- d) The chart receives `replicaCount: 6`, because `values_files` are layered on top of `values`

> **Explanation:** Describe shows the inline `values` and the list of `values_files` names, but it does not load the
> files. `atmos helm values` reads them and merges the files first and the inline values on top, which is what the
> chart receives: `replicaCount: 2` plus the CPU limit from the file. The file is not ignored, and it is layered under
> the inline values, not over them.

---

### Question 20
<!-- objective: 3.2 -->

`atmos.yaml` declares the global repositories `bitnami` (`https://charts.bitnami.com/bitnami`) and `internal`
(`https://charts.acme.example.com`). The `cache` component sets `chart: bitnami/redis` and
`repositories: [{name: internal, url: https://mirror.acme.example.com/charts}]`. Which rows does
`atmos helm repo list cache -s dev` show?

- a) Three rows: `bitnami` and `internal` from `global`, plus `internal` from `component`
- b) Two rows, with `internal` showing the global URL, since global entries win
- **c) Two rows: `bitnami` (`global`, used) and `internal` (`component`, mirror URL, not used)** <-
- d) Only `bitnami`, because `repo list` hides repositories that the chart does not use

> **Explanation:** Every global repository appears on each helm component as `source: global`, and a component entry
> with the same name replaces that row, shown as `source: component` with its own URL. `used` is `true` only when the
> chart reference starts with that repository name, so `bitnami/redis` uses `bitnami` but not `internal`. Unused
> repositories are still listed, and the command only reads the stack configuration.

---

### Question 21
<!-- objective: 5.3 -->

A GKE helm component sets `auth.require_identity: true`, with a default identity and a `gcp/gke` integration in its
`auth` block. Which statement describes this guard?

- **a) Cluster operations resolve the default identity without `--identity` and stop if no GKE endpoint was provisioned** <-
- b) It also guards `atmos helm template`, so offline renders need a GKE login first
- c) It is turned on by default for every helm component that has a `gcp/gke` integration
- d) It also guards `atmos helm diff --from-manifest`, because every diff reads the cluster

> **Explanation:** With the guard on, operations that contact the cluster (apply, delete and a diff against the
> deployed release) resolve the component's default identity even when `--identity` is omitted, and Atmos refuses to
> run when that identity did not provision a GKE endpoint; it also checks that the effective endpoint matches the one
> GKE returned. `template` and `diff --from-manifest` do not contact the cluster, so they are not guarded, and the
> guard is off unless the component sets it.

---

### Question 22
<!-- objective: 2.2 -->

`atmos helmfile apply ingress -s dev` runs with no Atmos identity and `use_eks: false`. Which THREE are present in
the environment of the `helmfile` process? (Select THREE)

- **a) `STACK`, set to the stack name** <-
- **b) `ATMOS_BASE_PATH` and `ATMOS_CLI_CONFIG_PATH`, so `helmfile.yaml` can call Atmos for the same project** <-
- **c) The component's merged `env` section, including type-level `helmfile.env` defaults** <-
- d) Each var exported as an upper-case variable, for example `replicas` as `REPLICAS`
- e) `HELMFILE_ENVIRONMENT`, set to the stack name so Helmfile selects a matching environment
- f) `HELM_PLUGINS`, set to the default Helm plugins folder on every run

> **Explanation:** Atmos passes the stack name as `STACK`, the absolute base path and the CLI config path, so that exec
> calls in `helmfile.yaml` reach the same project, and the component's merged `env`. Vars go only into the varfile
> passed with `--state-values-file`, not into environment variables. Atmos sets no `HELMFILE_ENVIRONMENT`, and it sets
> `HELM_PLUGINS` only when the component declares `plugins`, pointing at the Atmos-managed plugins directory.

---

### Question 23
<!-- objective: 3.3 fixture: q0023 -->

A CI job has no cluster credentials and no access to chart repositories or registries. It must print the final values
of the `gateway` component (`chart: acme/gateway`) and the `billing` component
(`chart: oci://registry.acme.invalid/charts/billing`) for review. What does `atmos helm values` do in this job?

- a) It fails until `helm registry login` and repository access let it resolve each chart
- b) It needs a kubeconfig, because it starts from the values of the deployed release
- **c) It prints the merged values offline, without loading either chart** <-
- d) It prints the values to stderr, so they cannot be piped into another tool

> **Explanation:** `atmos helm values` merges stack values, `values_files` and runtime overrides and writes masked YAML
> to stdout. It never loads the chart, sets up repositories or resolves cluster auth, so it runs offline for repository
> and OCI charts alike. It does not read the deployed release, and its output goes to the data channel, which can be
> piped.

---

### Question 24
<!-- objective: 4.1 fixture: q0024 -->

The `shop` kubernetes component renders three objects: a Deployment `shop` whose spec contains the misspelled field
`replica: 3`, a ConfigMap named `Shop_Config` and a Secret named `shop.Creds`. The machine has no kubeconfig. What
does `atmos kubernetes validate shop -s dev` report?

- a) Only `ConfigMap/Shop_Config`, because validation stops at the first invalid object
- b) All three, including the unknown `replica` field in the Deployment
- c) An error that a kubeconfig is required to look up the object kinds before validating
- **d) Invalid names for the ConfigMap and the Secret, while the Deployment passes** <-

> **Explanation:** Offline validation renders the component and checks each object for `apiVersion`, `kind`, a
> DNS-1123 `metadata.name` and a resolvable group/version/kind, and it reports every failure in one run. `Shop_Config`
> and `shop.Creds` contain characters a DNS-1123 name cannot have. Spec fields are not checked against the API schema
> offline, so the misspelled field passes; only `--server` would catch it, and offline validation needs no kubeconfig.

---

### Question 25
<!-- objective: 1.3 fixture: q0025 -->

The `dev` stack contains:

```yaml
kubernetes:
  render:
    output:
      split: true
components:
  kubernetes:
    web:
      paths: [manifests]
      render:
        output:
          path: "out/{{ .vars.stage }}/web"
```

`manifests` holds a ConfigMap and a Service. What does `atmos kubernetes render web -s dev` do?

- **a) It writes one file per object into the `out/dev/web` directory** <-
- b) It writes one multi-document file `out/dev/web`, since the component `render` replaces the stack one
- c) It writes one file per object under a folder literally named `out/{{ .vars.stage }}/web`
- d) It prints both objects to stdout, since a stack-level `render` is read only by `--all` runs

> **Explanation:** The stack-level `kubernetes.render` section is deep-merged with each component's `render`, so `web`
> gets `split: true` from the stack and its own `path`, and the template in the path resolves with the component's
> vars. With `split: true`, `path` is a directory with one file per object. The component block does not replace the
> stack block, and the stack defaults also apply to single-component runs.

---

### Question 26
<!-- objective: 5.1 -->

Which TWO commands run the external `aws` CLI? (Select TWO)

- **a) `atmos aws eks update-kubeconfig --name prod --role-arn arn:aws:iam::111111111111:role/ops`** <-
- b) `atmos aws eks update-kubeconfig --integration dev/eks`
- **c) `atmos aws eks update-kubeconfig --name prod --profile ops --identity prod-admin`** <-
- d) `atmos aws eks update-kubeconfig --name prod --region us-east-2 --identity prod-admin`
- e) `atmos aws eks token --cluster-name prod --region us-east-2 --identity prod-admin`

> **Explanation:** A cluster name with a `--role-arn` or a `--profile` takes the legacy path, which runs
> `aws eks update-kubeconfig`, and the profile disables the Go SDK shortcut even when `--identity` is set.
> `--integration`, and `--name` with `--identity` and no stack, profile or role ARN, authenticate through Atmos Auth
> and use the Go SDK. `atmos aws eks token` presigns the STS request in-process without any `aws` binary.

---

### Question 27
<!-- objective: 2.3 -->

A team is moving Helmfile EKS access from `helm_aws_profile_pattern` to Atmos Auth. With `use_eks: true` and the
pattern still in `atmos.yaml`, they run `atmos helmfile diff ingress -s prod --identity prod-admin`. How does Atmos
authenticate the EKS step?

- a) With the pattern profile, because the per-stack pattern is more specific than a flag
- **b) With the identity, adding no `--profile` and setting no `AWS_PROFILE` from the pattern** <-
- c) With the identity for Helmfile, while `aws eks update-kubeconfig` still gets the pattern's `--profile`
- d) It fails, because `--identity` and `helm_aws_profile_pattern` cannot both be configured

> **Explanation:** With `use_eks: true`, `--identity` has the highest precedence, and the deprecated
> `helm_aws_profile_pattern` is used only without it. With an identity, neither the `aws eks update-kubeconfig` call
> nor the Helmfile process gets anything from the pattern: no `--profile` argument and no pattern `AWS_PROFILE`.
> Having both configured is not an error; the pattern is simply ignored while `--identity` is given.

---

### Question 28
<!-- objective: 1.1 -->

The docs recommend native helm components for most new chart deployments. Which TWO needs are reasons to keep a
Helmfile component? (Select TWO)

- **a) Several releases in one state file are ordered and filtered with Helmfile `needs` and selectors** <-
- **b) The deployment is parameterized with Helmfile environments** <-
- c) Chart values must vary per stack and inherit through imports and `metadata.inherits`
- d) Components must run in dependency order in `--all` and `--affected` runs, with CI job summaries
- e) Charts are pulled from an OCI registry with `oci://` references

> **Explanation:** The docs keep Helmfile for its own orchestration features: multi-release state files, selectors,
> `needs`, Helmfile environments, hooks and Kustomize integration. Native helm components already merge stack-based
> `values` through imports and inheritance, order components with `dependencies` in bulk runs with native CI
> summaries, and accept `oci://` chart references.

---

### Question 29
<!-- objective: 6.2 -->

The `ci/eks` integration sets `spec.cluster.kubeconfig.path: "${KUBE_DIR}/dev"`. On a CI runner where `KUBE_DIR` is
not set, a job runs `atmos aws eks update-kubeconfig --integration ci/eks`. What happens?

- a) The variable expands to an empty string, and Atmos writes the kubeconfig to `/dev`
- b) Atmos writes to a folder literally named `${KUBE_DIR}` under the working directory
- **c) It fails with an "unresolved environment variable(s)" error for the kubeconfig path** <-
- d) Atmos ignores the path and falls back to the default `~/.config/atmos/kube/config` file

> **Explanation:** Atmos expands `$VAR` and `${VAR}` in kubeconfig paths and reports any unset variable as an error
> (`unresolved environment variable(s) [KUBE_DIR] in kubeconfig path`) instead of writing to an unintended location.
> `$HOME` and `${HOME}` always resolve through the OS home directory, and a leading `~` is expanded too. There is no
> silent empty expansion, no literal folder and no fallback to the default path.

---

### Question 30
<!-- objective: 3.3 -->

`atmos helm apply --all --tags web -s prod --set image.tag=2026.12.1` matches the `storefront`, `checkout` and
`search` components. What does the `--set` override do?

- **a) It sets `image.tag` on all three releases and leaves the stack files unchanged** <-
- b) It applies only to the first component in dependency order; the others keep their values
- c) It updates `image.tag` in each matched stack manifest so that later runs stay consistent
- d) It is rejected, because `--set` needs a single component

> **Explanation:** With a bulk selection, runtime value overrides are applied identically to every matched release;
> there is no per-component targeting. Overrides never modify component or stack configuration. They compose with
> `--all`, `--affected`, `--tags` and `--labels` for `template`, `diff`/`plan` and `apply`/`deploy`; only `values`
> takes exactly one component.

---

### Question 31
<!-- objective: 4.2 fixture: q0031 -->

The `cart` component sets `provider: kustomize` and `paths: [overlays/prod, extra/pdb.yaml]`. `overlays/prod`
holds a `kustomization.yaml` that sets `namespace: cart-prod` and `namePrefix: prod-` for the ConfigMap
`cart-settings`, and `extra/pdb.yaml` is a PodDisruptionBudget named `cart-pdb`. What does
`atmos kubernetes render cart -s prod` produce?

- **a) The ConfigMap `prod-cart-settings` in `cart-prod`, and `cart-pdb` as written** <-
- b) An error unless the `kustomize` binary is on PATH, because the provider shells out to it
- c) Both objects with the `prod-` prefix, because every path is built as a Kustomize root
- d) Both objects in the `cart-prod` namespace from the overlay

> **Explanation:** With `provider: kustomize`, a directory that contains a Kustomize file is built as a Kustomize root
> through the Kustomize Go API, so its namespace and name prefix apply to the overlay's resources. A path to a single
> file is loaded as a plain manifest, so the PodDisruptionBudget keeps its name and gets no namespace. No `kustomize`
> or `kubectl` binary is needed.

---

### Question 32
<!-- objective: 1.4 -->

In `dev`, the kubernetes component `web` depends on `config`, and `monitor` depends on `web`. A pull request changes
only `web`. Which components does `atmos kubernetes apply --affected --base origin/main` process?

- **a) `config` and then `web`, because the dependencies of affected components are always added** <-
- b) Only `web`, unless `--include-dependencies` is passed as well
- c) `config`, `web` and `monitor`, because dependents are included by default
- d) `web` and then `monitor`, because affected components run before their dependents

> **Explanation:** `--affected` selects the changed kubernetes components, always adds their dependencies and runs
> everything in dependency order. Downstream dependents such as `monitor` are added only with `--include-dependents`,
> and the kubernetes commands have no `--include-dependencies` flag, because dependencies are always included.

---

### Question 33
<!-- objective: 3.4 -->

The `api` helm component sets `release.upgrade.on_failure: rollback` and `provision.default: deployment-repo`, a
`kind: git` target. What happens with `atmos helm apply api -s prod`, and with the same command plus `--wait`?

- **a) The stored release policy is bypassed and reported as not applied; adding `--wait` makes the command fail** <-
- b) Atmos commits the manifests and then waits for the GitOps controller to report the release ready
- c) A failed sync later reverts the Git commit, because `on_failure: rollback` also covers Git targets
- d) Release settings and lifecycle flags are silently ignored, so `--wait` is accepted with no effect

> **Explanation:** Release lifecycle policy applies only to direct delivery to the cluster. For an external target,
> the stored `release` settings are bypassed and the summary reports the release as not applied with the reason
> `external_target`, and an explicit lifecycle flag such as `--wait` together with an external target is an error.
> Atmos never waits for a GitOps sync or reverts a commit.

---

### Question 34
<!-- objective: 4.2 fixture: q0034 -->

`stacks/catalog/app.yaml` defines the abstract `app/defaults` with `vars.cluster: base` and:

```yaml
render:
  output:
    path: "gitops/{{ .vars.cluster }}/app"
    split: true
```

In the `staging` stack, `app` inherits from it and sets `vars.cluster: east-1`. Its manifests are a ConfigMap and a
ServiceAccount. Where does `atmos kubernetes render app -s staging` write them?

- **a) One file per object in the `gitops/east-1/app` directory** <-
- b) One multi-document file named `gitops/east-1/app`, since `path` always names a file
- c) One file per object in `gitops/base/app`, since templates use the abstract component's vars
- d) To stdout, because `render.output` is used only when `--output-dir` is also passed

> **Explanation:** An inherited `render.output` block is templated with the inheriting component's vars, so the path
> becomes `gitops/east-1/app`. With `split: true`, `path` is a directory with one YAML file per object; without it,
> `path` is a single multi-document file. The component setting applies to a plain `render` run without flags.

---

### Question 35
<!-- objective: 4.3 fixture: q0035 -->

The `argocd-apps` kubernetes component has a `kind: git` target `deployment-repo` under `provision.targets`. Which
TWO commands accept `--target deployment-repo` to deliver the rendered manifests there? (Select TWO)

- **a) `atmos kubernetes apply argocd-apps -s dev --target deployment-repo`** <-
- b) `atmos kubernetes render argocd-apps -s dev --target deployment-repo --output out.yaml`
- c) `atmos kubernetes diff argocd-apps -s dev --target deployment-repo`
- **d) `atmos kubernetes deploy argocd-apps -s dev --target deployment-repo`** <-
- e) `atmos kubernetes delete argocd-apps -s dev --target deployment-repo`

> **Explanation:** Only `apply` and its alias `deploy` register `--target`, which selects a `provision.targets` entry
> and defaults to `provision.default`, otherwise the cluster. Render writes only to stdout or local files and rejects
> the flag (`unknown flag --target`), diff always compares with the live cluster, and delete only removes objects from
> the cluster.

---

### Question 36
<!-- objective: 5.4 -->

One identity login auto-provisions two `aws/eks` integrations, `dev/eks/east` and `dev/eks/west`, into the same
kubeconfig with `update: merge`. Before the login, the file's `current-context` was `minikube`. What is the
`current-context` afterwards?

- **a) The context of whichever integration wrote its entry last** <-
- b) `minikube`, because merge mode never changes the user's current context
- c) `minikube`, because Atmos never writes `current-context` in any update mode
- d) The context of the first integration, because later writes only add entries

> **Explanation:** Every kubeconfig write by an Atmos cluster integration sets `current-context` to the context it
> just wrote, in merge mode too. With several integrations in one login, the last write wins, so select clusters with
> `kubectl --context <name>` (shorter with an `alias`) instead of relying on the current context.

---

### Question 37
<!-- objective: 2.4 fixture: q0037 -->

The `dev` stack defines two Helmfile components with the same `source` and `metadata.component: gateway`:
`gateway-public` and `gateway-internal`. Neither sets `working_directory` or `provision.workdir`. Where does
`atmos helmfile source pull gateway-public --stack dev` put the source?

- a) In `components/helmfile/gateway-public`, a folder named after the instance
- b) In `.workdir/helmfile/dev-gateway-public`, because sources are always isolated per instance
- c) In a temporary folder that Atmos removes after the next Helmfile run finishes
- **d) In `components/helmfile/gateway`, the folder of the base component both instances run from** <-

> **Explanation:** `source pull`, just-in-time provisioning and `source delete` all target the directory the component
> runs from: `components/helmfile/<metadata.component>`, not the instance name. A per-instance workdir is used only
> when `provision.workdir.enabled` or `working_directory` places the component elsewhere, and the pulled source stays
> in place for later runs.

---

### Question 38
<!-- objective: 6.2 -->

An engineer deleted a Git worktree from which `atmos auth login` had written an EKS kubeconfig entry. The exec entry
still passes `ATMOS_CHDIR` with the old path. What happens when `kubectl` calls `atmos aws eks token`, and what is
the fix?

- a) kubectl fails with a missing-directory error; delete the kubeconfig file and log in again
- b) Every Atmos command ignores a missing `ATMOS_CHDIR`, so no action is needed at all
- **c) The token command warns and runs from the current directory; re-run `atmos auth login` from the repository** <-
- d) Atmos recreates the deleted directory and runs from it; run `git worktree prune` once

> **Explanation:** Only the token commands (`aws eks token`, `azure aks token` and `gcp gke token`) tolerate a missing
> `ATMOS_CHDIR`: they warn and run from the current directory. Any other Atmos command started with that `ATMOS_CHDIR`
> fails because the directory does not exist. Re-running the login or the integration from the repository updates the
> exec entry.

---

### Question 39
<!-- objective: 1.4 fixture: q0039 -->

The `dev` and `prod` stacks both define the Kubernetes component `api-config`, and `dev` also defines
`ledger-config`. A nightly CI job without a TTY runs `atmos kubernetes validate --all` with no `--stack` flag. What
does the command validate?

- a) Nothing: `--all` requires `--stack`, so the command fails with a usage error
- b) Only the components of `dev`, the first stack in alphabetical order
- c) Nothing: it asks for a stack, and the prompt fails because CI has no TTY
- **d) All three instances: `api-config` in both stacks and `ledger-config` in `dev`** <-

> **Explanation:** `--all` selects every Kubernetes component in every stack and processes them in dependency
> order, and `--stack` is the optional way to scope the run to one stack. Without it, the job validates
> `api-config` in `dev` and in `prod` plus `ledger-config`. No stack is required, none is picked by name order, and
> no prompt is shown.

---

### Question 40
<!-- objective: 2.5 fixture: q0040 -->

The Terraform component `database` declares its `admin_password` output with `sensitive = true`. The `orders`
Helmfile component sets:

```yaml
vars:
  db_password: !terraform.state database admin_password
```

What happens to the password on `atmos helmfile apply orders -s dev`?

- a) Atmos masks it in the varfile, so `.Values.db_password` holds a placeholder in `helmfile.yaml`
- **b) It is written in plaintext to the varfile, as Helmfile vars are never kept off disk** <-
- c) Atmos moves it out of the varfile into the Helmfile environment as `TF_VAR_db_password`
- d) Atmos drops it from the varfile and logs a warning that the Terraform output is sensitive

> **Explanation:** Atmos resolves `!terraform.state` while processing the stack and writes the component's `vars`
> as a plaintext, world-readable varfile for Helmfile. Unlike Terraform, Helmfile gets no off-disk partitioning of
> secret-bearing values, so the `sensitive` flag changes nothing: the value is not masked, dropped or moved to the
> environment. Secrets for Helmfile belong in `env`, which is never written to the varfile.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | d | 2 | d | 3 | b |
| 4 | b | 5 | a | 6 | d |
| 7 | b | 8 | c | 9 | d |
| 10 | b | 11 | b | 12 | a,d |
| 13 | b | 14 | c | 15 | a,c,e |
| 16 | b | 17 | d | 18 | c |
| 19 | c | 20 | c | 21 | a |
| 22 | a,b,c | 23 | c | 24 | d |
| 25 | a | 26 | a,c | 27 | b |
| 28 | a,b | 29 | c | 30 | a |
| 31 | a | 32 | a | 33 | a |
| 34 | a | 35 | a,d | 36 | a |
| 37 | d | 38 | c | 39 | d |
| 40 | b |   |        |   |        |
