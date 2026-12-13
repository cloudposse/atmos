# Atmos Certified Specialist - Kubernetes (ACS-K8S-001) - Practice Exam 3 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 3.1 -->

A CI runner has no kubeconfig and no cloud credentials. The native Helm component `app` uses a local chart
(`chart: .`), and no `repositories` are configured in `atmos.yaml` or in the stacks. Which TWO commands can run
successfully on this runner? (Select TWO)

- **a) `atmos helm template app -s dev`** <-
- b) `atmos helm plan app -s dev`
- **c) `atmos helm diff app -s dev --from-manifest current.yaml`** <-
- d) `atmos helm delete app -s dev --dry-run`
- e) `atmos helm diff app -s dev --against=release`

> **Explanation:** `template` renders the chart client-side with the Helm SDK, and a diff with `--from-manifest`
> compares the render against a local baseline file, so neither contacts a cluster. `plan` is an alias of `diff`,
> and without a baseline flag, or with `--against=release`, the baseline is the deployed release read from the
> cluster. A delete dry run still counts as a cluster operation, because Helm reads the release from the cluster to
> preview the uninstall.

---

### Question 2
<!-- objective: 5.1 -->

An engineer must add a kubeconfig entry for the EKS cluster `ops-eks` from a folder that has no `atmos.yaml`. They
use the AWS CLI path of `atmos aws eks update-kubeconfig`: no component, no stack and no Atmos identity. Which
invocation works?

- a) `atmos aws eks update-kubeconfig --name=ops-eks --profile=ops --role-arn=arn:aws:iam::111111111111:role/eks-admin`
- b) `atmos aws eks update-kubeconfig --name=ops-eks --region=us-east-2`
- **c) `atmos aws eks update-kubeconfig --name=ops-eks --role-arn=arn:aws:iam::111111111111:role/eks-admin`** <-
- d) `atmos aws eks update-kubeconfig --profile=ops --region=us-east-2 --alias=ops`

> **Explanation:** Without a component and stack, the command runs without the `atmos.yaml` context only when it
> gets the cluster `--name` plus exactly one of `--profile` or `--role-arn`. Passing both is rejected with "either
> `profile` or `role-arn` can be specified, but not both", so the role cannot be assumed from the profile. A cluster
> name without a profile or role, or a profile without a cluster name, is incomplete, so Atmos falls back to
> resolving the settings from a component and stack, which this folder does not have.

---

### Question 3
<!-- objective: 1.1 fixture: q0083 -->

Stack `dev` sets `vars.stage: dev` and defines this native Helm component:

```yaml
components:
  helm:
    api:
      chart: oci://ghcr.io/acme/charts/api
      version: 1.4.0
      vars:
        replicaCount: 3
      values:
        image:
          tag: "2.1.0"
        environment: "{{ .vars.stage }}"
```

Which values does the chart receive?

- **a) `image.tag: 2.1.0` and `environment: dev`, but no `replicaCount`** <-
- b) `image.tag: 2.1.0`, `environment: dev` and `replicaCount: 3`, because `vars` are merged into the values like a Helmfile varfile
- c) `image.tag: 2.1.0`, `replicaCount: 3` and the literal string `{{ .vars.stage }}` as `environment`
- d) No values, because inline `values` are used only when a file in `values_files` refers to them

> **Explanation:** For a native Helm component the `values` map is exactly what the chart gets as its values, merged
> through imports, base components and overrides. `vars` only feed stack template rendering, which is why
> `{{ .vars.stage }}` inside `values` becomes `dev`, but `replicaCount` set under `vars` never reaches the chart. That
> differs from Helmfile, where `vars` are what `helmfile.yaml` reads as `.Values`. Inline `values` are passed
> directly; `values_files` only layers files underneath them.

---

### Question 4
<!-- objective: 1.2 fixture: q0084 -->

To give every native Helm release a 15-minute timeout and keep five revisions, a platform team adds this to
`atmos.yaml`:

```yaml
components:
  helm:
    base_path: "components/helm"
    release:
      timeout: 15m
      history:
        max: 5
```

What is the effect?

- a) It becomes a project-wide default that a stack's `helm.release` section can override
- **b) None: Atmos drops the block, and release policy belongs in the stack's `helm.release` section** <-
- c) Atmos refuses to load `atmos.yaml` and reports an unknown `release` key
- d) `atmos validate stacks` fails until the block is moved under `components.helm.settings`

> **Explanation:** The `components.helm` settings in `atmos.yaml` are `base_path`, `auto_generate_files` and
> `repositories`; a `release` block there is silently dropped, so `describe config` does not show it and
> `validate stacks` still passes. Release lifecycle fields are stack configuration (the top-level `helm.release`
> section, an abstract base or a component), so they follow imports, inheritance and environment overrides. There
> is no project-wide default to override, no load error and no `settings` location for them.

---

### Question 5
<!-- objective: 1.2 -->

A native Helm component lists `generated-values.yaml` in `values_files`, and its `generate` section defines that
file from stack templates. `atmos helm template web -s dev` fails with
`failed to read Helm values file "generated-values.yaml"`. What fixes it?

- a) Move the `generate` section into the stack's top-level `helm:` section so it applies before rendering
- b) Run the command from the component folder, because Atmos writes `generate` files into the current directory
- c) Set `auto_generate_files: true` on the component in the stack, next to its `generate` section
- **d) Set `components.helm.auto_generate_files: true` in `atmos.yaml`** <-

> **Explanation:** Writing the `generate` files of native Helm components is off by default and is turned on by
> `components.helm.auto_generate_files: true` in `atmos.yaml`. Then `template`, `diff`, `apply` and `delete` write
> the files into the component directory, creating it if needed, before the chart is rendered, so `values_files`
> can read them. The switch is not a stack key, so neither a component-level key nor moving `generate` turns it on,
> and the files go to the component directory, not the working directory.

---

### Question 6
<!-- objective: 2.1 fixture: q0086 -->

Stack `dev` defines these Helmfile components, and `components/helmfile/gateway/` holds the `helmfile.yaml`:

```yaml
components:
  helmfile:
    gateway/defaults:
      metadata:
        type: abstract
        component: gateway
    gateway:
      metadata:
        inherits: [gateway/defaults]
    gateway-internal:
      metadata:
        component: gateway
        inherits: [gateway/defaults]
```

A CI job runs `atmos helmfile diff ./components/helmfile/gateway -s dev`. What happens?

- a) Atmos runs the diff for `gateway`, because its name matches the folder name
- b) Atmos runs the diff for `gateway` and `gateway-internal` and skips the abstract base
- **c) The command fails as an ambiguous component path and lists all three components** <-
- d) Atmos runs the diff once for every component that uses the folder, one after another

> **Explanation:** A path argument resolves to the component folder `gateway`, and every component in the stack that
> uses that folder matches: `gateway` itself, `gateway-internal` through `metadata.component`, and the abstract
> `gateway/defaults`. With more than one match a non-interactive run fails with "ambiguous component path", lists
> the matches and suggests the exact component name. A name equal to the folder is not preferred, abstract
> components are not filtered out, and Atmos never runs the command for every match.

---

### Question 7
<!-- objective: 5.2 fixture: q0087 -->

A kubeconfig entry written by `atmos azure aks update-kubeconfig` runs `atmos azure aks token` with
`--server-id 6dae42f8-4368-4678-94ff-3960e28e3630`. What does `--server-id` do?

- **a) It names the AKS AAD server application that the identity's token must be scoped to** <-
- b) It sets the Azure Resource Manager scope `https://management.azure.com/.default` for the token
- c) It passes the `server_id` value that each AKS integration must set in `atmos.yaml`
- d) It tells `kubelogin` which AAD application to request the token from

> **Explanation:** Azure AD tokens are scope-bound, so the token for the cluster must be issued for its AAD server
> application. `update-kubeconfig` writes the server ID from the cluster's credentials into the exec entry, with the
> well-known AKS server application `6dae42f8-...` as the default, and warns when a cluster expects a different one
> because the identity's token may not be accepted. The ARM scope belongs to the identity's primary token, there is
> no `server_id` setting in `atmos.yaml`, and Atmos returns the token itself without `kubelogin`.

---

### Question 8
<!-- objective: 2.2 -->

From the project root, a CI step runs `atmos helmfile generate varfile web -s dev -f build/web-values.yaml`. The
`build` folder does not exist yet. What happens?

- **a) The command fails: `-f` is used as given, relative to the working directory, and missing folders are not created** <-
- b) Atmos creates `build/` inside `components/helmfile/web` and writes the file there
- c) Atmos creates `build/` in the project root and writes `web-values.yaml` into it
- d) Atmos ignores `-f`, because the varfile name is always derived from the stack and component

> **Explanation:** `-f` names the exact file to write: it is not joined with the component folder, so a relative path
> resolves from where Atmos runs, and Atmos writes the file directly without creating parent directories, so the
> command fails with "no such file or directory". The component folder and the generated file name are used only
> when `-f` is omitted.

---

### Question 9
<!-- objective: 5.2 fixture: q0089 -->

Which THREE flags does `atmos azure aks update-kubeconfig` accept? (Select THREE)

- **a) `--alias`** <-
- b) `--dry-run`
- **c) `--subscription-id`** <-
- d) `--region`
- **e) `--kubeconfig`** <-
- f) `--role-arn`

> **Explanation:** The AKS command takes `--cluster-name`, `--resource-group`, `--subscription-id`, `--identity`,
> `--integration`, `--kubeconfig` and `--alias`. `--dry-run` exists only on the EKS command, AKS clusters are
> addressed by resource group rather than region, and `--role-arn` is an AWS option of the legacy EKS path.

---

### Question 10
<!-- objective: 6.1 fixture: q0090 -->

Kubernetes component `billing` has a ConfigMap and a Secret whose `stringData` holds a database password. A
reviewer compares what `atmos kubernetes render` and `atmos kubernetes diff` print for it. Which statement is
correct?

- a) `render` leaves the Secret out of its output, and `diff` prints the Secret's data base64-encoded
- **b) `render` prints the Secret with its `stringData`, and `diff` prints only the Secret's action line** <-
- c) `render` replaces the Secret values with a placeholder, and `diff` prints the full Secret change
- d) `render` and `diff` both print the Secret in full, because neither treats Secrets specially

> **Explanation:** `render` writes every object as is, Secrets included, with their data; only Atmos's generic
> output masking applies, so treat render output as sensitive. `diff` and `plan` deliberately omit the diff body
> of Secret objects and show only the `create` or `changed` line, so their data never reaches the terminal or the
> CI job summary.

---

### Question 11
<!-- objective: 4.1 -->

The field `data.mode` of a ConfigMap was last set by a controller with its own field manager. What happens to that
field when `atmos kubernetes apply` sends the ConfigMap with a different `data.mode`?

- **a) Atmos takes the field over, because it uses server-side apply with force as the `atmos` field manager** <-
- b) The apply fails with a field-manager conflict until the controller gives up the field
- c) Atmos uses client-side apply and records a `last-applied-configuration` annotation
- d) Atmos applies as the `kubectl` field manager, so the controller and Atmos share the field

> **Explanation:** Atmos sends each object through the dynamic client as a server-side apply patch with the field
> manager `atmos` and `force: true`. A field owned by another manager is therefore taken over instead of failing
> with a conflict, and `atmos` becomes its manager. Atmos does not use client-side apply or the last-applied
> annotation, and its field manager is `atmos`, not `kubectl`.

---

### Question 12
<!-- objective: 2.2 -->

In Helmfile component `app`, `vars.cluster_endpoint` uses `!terraform.state eks cluster_endpoint`. An engineer who
can read the Terraform state but has no cluster access wants to see the exact `.Values` that `helmfile.yaml` gets
in `dev`. What does `atmos helmfile generate varfile app -s dev` do?

- a) It writes the raw `!terraform.state` tag into the file for Helmfile to resolve at run time
- b) It first runs `aws eks update-kubeconfig`, so it needs EKS access
- **c) It writes the resolved `vars`, endpoint value included, without Helmfile or cluster access** <-
- d) It runs `helmfile write-values` for the component and saves the output of Helmfile

> **Explanation:** `generate varfile` evaluates templates and YAML functions such as `!terraform.state` while it
> processes the stack, then writes the resulting `vars` as YAML itself. It never runs Helmfile and has no EKS step,
> so `use_eks`, the kubeconfig settings and a cluster name do not matter, which makes it the way to see the values a
> release will get. The tag is not left for Helmfile, nothing refreshes a kubeconfig, and there is no
> `helmfile write-values` call.

---

### Question 13
<!-- objective: 2.3 -->

`atmos.yaml` sets `components.helmfile.use_eks: true`, `cluster_name: shared-eks` and
`cluster_name_template: "{{ .vars.tenant }}-{{ .vars.stage }}-eks"`. Which cluster does
`atmos helmfile apply ingress -s acme-prod` connect to when `--cluster-name` is not passed?

- a) `acme-prod-eks`, because the template is more specific than the fixed name
- **b) `shared-eks`, because `cluster_name` is checked before `cluster_name_template`** <-
- c) None, because setting both keys is rejected as conflicting configuration
- d) `acme-prod-eks`, because `cluster_name` is used only when the template renders empty

> **Explanation:** With `use_eks: true` Atmos takes the first cluster name source that is set: the `--cluster-name`
> flag, then `cluster_name`, then `cluster_name_template`, then the deprecated `cluster_name_pattern`. A fixed
> `cluster_name` therefore wins over the template in every stack, and only the flag overrides it. Setting both keys
> is allowed (the first match wins), and `cluster_name` is not a fallback for an empty template.

---

### Question 14
<!-- objective: 5.4 -->

`atmos.yaml` links an `aws/eks` integration, with the default `auto_provision`, to the identity `dev-admin` through
`via.identity`. Which TWO commands write the EKS kubeconfig entry as a side effect? (Select TWO)

- **a) `atmos auth login --identity dev-admin`** <-
- b) `atmos aws eks token --cluster-name dev --region us-east-2 --identity dev-admin`
- **c) `atmos terraform plan vpc -s dev --identity dev-admin`** <-
- d) `atmos auth validate`
- e) `atmos describe config`

> **Explanation:** Auto-provisioned integrations run whenever their identity authenticates, so both the login and any
> command that authenticates `dev-admin`, such as this Terraform plan, write the kubeconfig entry. The EKS token
> command authenticates with integrations skipped, so it never rewrites the kubeconfig while kubectl is asking for
> a token. `auth validate` only checks the configuration and `describe config` only reads it; neither one
> authenticates.

---

### Question 15
<!-- objective: 4.1 fixture: q0095 -->

The folder `components/kubernetes/legacy/` holds a ConfigMap named `Legacy_Settings`. Stack `dev` has:

```yaml
components:
  kubernetes:
    legacy: {}
    legacy-relaxed:
      metadata:
        component: legacy
      validate: false
```

Which statement describes `legacy-relaxed`?

- a) `atmos kubernetes validate legacy-relaxed -s dev` still fails, because the key only removes the apply gate
- b) `atmos kubernetes validate legacy-relaxed -s dev --server` also skips the dry run against the cluster
- c) Nothing changes, because the switch belongs under `settings.validation` of the component
- **d) `validate` warns that structural validation was skipped and exits 0, and `apply` skips its gate** <-

> **Explanation:** `validate: false` is a top-level component key that turns off Atmos's offline structural checks in
> both places they run: `atmos kubernetes validate` prints a warning, marks the objects skipped and exits 0, and
> `apply` and `deploy` skip their automatic pre-apply gate. It does not affect `--server`, which still runs the
> server-side dry run against the live cluster. `legacy`, without the key, fails because `Legacy_Settings` is not a
> valid DNS-1123 name.

---

### Question 16
<!-- objective: 1.3 fixture: q0096 -->

Stack `dev` contains:

```yaml
kubernetes:
  provider: kustomize
  paths: [base]
components:
  kubernetes:
    api/defaults:
      metadata: {type: abstract}
      paths: [overlays/shared, overlays/staging]
    api:
      metadata: {inherits: [api/defaults]}
      paths: [overlays/hotfix]
    api-worker:
      metadata: {inherits: [api/defaults]}
    docs-site:
      provider: kubectl
```

With the default list merge strategy, what are the effective `paths` and the `provider` of `docs-site`?

- a) `api`: `[base, overlays/shared, overlays/staging, overlays/hotfix]`; `api-worker`: `[base, overlays/shared, overlays/staging]`; `docs-site`: `[base]` with `kubectl`
- b) `api`: `[overlays/hotfix]`; `api-worker`: `[overlays/shared, overlays/staging]`; `docs-site`: `[base]` with `kustomize`
- c) `api`: `[overlays/shared, overlays/staging, overlays/hotfix]`; `api-worker`: `[overlays/shared, overlays/staging]`; `docs-site`: `[]` with `kubectl`
- **d) `api`: `[overlays/hotfix]`; `api-worker`: `[overlays/shared, overlays/staging]`; `docs-site`: `[base]` with `kubectl`** <-

> **Explanation:** Kubernetes `provider`, `paths` and `manifests` inherit from the top-level `kubernetes:` section and
> from base components, and under the default `settings.list_merge_strategy: replace` a list set at a more specific
> level replaces the inherited list. `api` keeps only its own path, `api-worker` gets the base component's list and
> `docs-site` keeps the type-level `[base]`. A component-level `provider` overrides the type-level `kustomize`, so
> `docs-site` uses `kubectl`; lists are not appended across levels.

---

### Question 17
<!-- objective: 2.4 -->

Helmfile component `ingress-nginx` sets `source` with a Git URI and a `version`, and
`components/helmfile/ingress-nginx/` does not exist yet. Which statement is correct?

- a) Helmfile commands fail until `atmos vendor pull` downloads the source into the folder
- b) `atmos describe component ingress-nginx -s dev` downloads the source so it can show the files
- c) `atmos helmfile generate varfile ingress-nginx -s dev` skips the download, because it only writes values
- **d) `atmos helmfile diff ingress-nginx -s dev` downloads the source into the folder, then runs Helmfile** <-

> **Explanation:** Components with a `source` are provisioned just in time: every `atmos helmfile` subcommand, and also
> `generate varfile`, downloads the source when the target directory is missing or empty and then continues, with
> no separate vendor step. Read-only commands such as `describe component`, `list sources` and
> `atmos helmfile source list` or `describe` only read the stack configuration and download nothing.

---

### Question 18
<!-- objective: 6.1 fixture: q0098 -->

Component `shop` uses `provider: kubectl`. Its folder has `workloads/web.yaml` (Service `web`),
`workloads/api.yaml` (ConfigMap `api-config`) and `namespaces/shop.yaml` (Namespace `shop`). The stack sets:

```yaml
components:
  kubernetes:
    shop:
      provider: kubectl
      paths: [workloads, namespaces]
      manifests:
        - apiVersion: v1
          kind: ConfigMap
          metadata:
            name: bootstrap-flags
            namespace: shop
```

In which order does `atmos kubernetes render shop -s dev` print the objects, which is also the order `apply` sends
them?

- a) Namespace `shop`, ConfigMap `bootstrap-flags`, ConfigMap `api-config`, Service `web`
- **b) ConfigMap `bootstrap-flags`, ConfigMap `api-config`, Service `web`, Namespace `shop`** <-
- c) ConfigMap `api-config`, Service `web`, Namespace `shop`, ConfigMap `bootstrap-flags`
- d) ConfigMap `bootstrap-flags`, Service `web`, ConfigMap `api-config`, Namespace `shop`

> **Explanation:** Atmos loads the inline `manifests` first, then each `paths` entry in the listed order, with the
> files of a directory sorted by path, so `api.yaml` comes before `web.yaml` and the `namespaces` folder comes last.
> It does not reorder by kind the way Helm does, so the Namespace is not moved to the front; render shows that it
> would arrive after the objects that need it, which is a reason to list `namespaces` first. Paths are not loaded
> before inline manifests, and files are not taken in the order they were created.

---

### Question 19
<!-- objective: 1.2 fixture: q0099 -->

An `atmos.yaml` sets the keys below. Which THREE does Atmos honor, while the others are silently dropped?
(Select THREE)

- **a) `components.helm.repositories`** <-
- b) `components.kubernetes.command`
- **c) `components.kubernetes.auto_generate_files`** <-
- d) `components.helm.namespace`
- e) `components.helmfile.repositories`
- **f) `components.helmfile.cluster_name_template`** <-

> **Explanation:** `describe config` shows Helm `repositories`, Kubernetes `auto_generate_files` and Helmfile
> `cluster_name_template`, which Atmos reads. Native Kubernetes runs through Go clients, so it has no `command` to
> set; the Helm namespace is a per-component stack field; and Helmfile repositories belong in `helmfile.yaml`,
> because reusable repositories exist only for native Helm. The dropped keys are absent from `describe config`, and
> `validate stacks` still passes.

---

### Question 20
<!-- objective: 4.1 fixture: q0100 -->

Which TWO commands does Atmos accept for the Kubernetes component `quotas` in stack `dev`? (Select TWO)

- **a) `atmos k8s render quotas -s dev`** <-
- b) `atmos kubernetes template quotas -s dev`
- **c) `atmos kubernetes destroy quotas -s dev`** <-
- d) `atmos kubernetes sync quotas -s dev`
- e) `atmos kubernetes remove quotas -s dev`

> **Explanation:** `k8s` is an alias of the `atmos kubernetes` command group, and `destroy` is an alias of
> `atmos kubernetes delete`. The group's subcommands are render, validate, diff, plan, apply, deploy and delete:
> `template` is the native Helm verb (Kubernetes uses `render`), `sync` is a Helmfile verb, and there is no `remove`.

---

### Question 21
<!-- objective: 2.4 -->

The Helmfile component `ingress-nginx` has a `source`, and its folder `components/helmfile/ingress-nginx/` was
vendored by an older Atmos version. `atmos helmfile source delete ingress-nginx -s dev --force` refuses to delete
the folder. What is the reason, and the documented way forward?

- a) `source delete` removes only folders of components without `source`, so remove `source` first
- b) `source delete` removes only empty folders and only warns about a folder that still has files
- **c) The folder has no `.atmos/source.json` record; re-provision it with `source pull --force` or delete it by hand** <-
- d) A source folder can be deleted only after `atmos helmfile destroy` removes the releases it deployed

> **Explanation:** `source delete` removes only a directory that Atmos provisioned, which it recognizes by the
> provenance record `.atmos/source.json` that `source pull` and just-in-time provisioning write. A folder vendored
> by an earlier version has no record, so the command refuses; `source pull --force` re-provisions it and adds the
> record, or the folder can be deleted by hand. The command requires the component to have a `source`, a missing
> folder only produces a warning, and nothing requires destroying the releases first.

---

### Question 22
<!-- objective: 3.1 -->

A team wants a pre-merge preview of a native Helm release on a runner that has no cluster credentials, and proposes
`atmos helm apply app -s prod --dry-run`. Which statement is correct?

- a) It works, because `--dry-run` renders the chart client-side exactly like `atmos helm template`
- b) It works if `--identity` is omitted, because a dry run skips identity and auth resolution
- **c) A dry run still needs the cluster; use `atmos helm template` or `diff --from-manifest`** <-
- d) It works, but it saves a release record that must be deleted afterwards

> **Explanation:** `apply --dry-run` is not an offline preview: Atmos still looks up the release in the cluster to
> choose between install and upgrade and runs Helm with the server-side dry-run strategy, so it needs cluster access
> and credentials. It only avoids persisting release state and creating resources. The offline previews are
> `atmos helm template` and `atmos helm diff --from-manifest`; apply counts as a cluster operation with or without
> a dry run.

---

### Question 23
<!-- objective: 4.2 fixture: q0103 -->

The folder `components/kubernetes/tenants/` contains `legacy.yaml` with one ConfigMap. Stack `dev` defines:

```yaml
components:
  kubernetes:
    tenants:
      manifests:
        - apiVersion: v1
          kind: Namespace
          metadata:
            name: tenants
        - apiVersion: v1
          kind: ConfigMap
          metadata:
            name: tenant-map
            namespace: tenants
```

Which objects does `atmos kubernetes validate tenants -s dev` check?

- **a) The two inline objects only; `legacy.yaml` is not read** <-
- b) All three objects, the inline manifests first and then `legacy.yaml`
- c) Only `legacy.yaml`, because files in the component folder replace inline `manifests`
- d) None, because inline `manifests` cannot be combined with a component folder

> **Explanation:** When a component sets inline `manifests` and no `paths`, Atmos loads only the inline objects and
> does not walk the component directory; it walks the whole directory only when neither is set. Inline objects are
> not added to the files of the folder, those files do not replace them, and a component with only inline
> manifests does not even need a folder.

---

### Question 24
<!-- objective: 1.3 fixture: q0104 -->

The local chart in `components/helm/api` has `resources.limits.memory: 256Mi` in its `values.yaml`. Stack `dev`
defines:

```yaml
components:
  helm:
    api/defaults:
      metadata: {type: abstract, component: api}
      chart: .
      values:
        resources: {limits: {memory: 512Mi}}
    api-null:
      metadata: {component: api, inherits: [api/defaults]}
      values:
        resources: null
    api-unset:
      metadata: {component: api, inherits: [api/defaults]}
      values:
        resources: !unset
```

What `resources` does the chart see for each release?

- **a) `api-null`: none at all; `api-unset`: the chart default `256Mi`** <-
- b) `api-null`: the inherited `512Mi`; `api-unset`: none at all
- c) None for both, because `!unset` also removes the chart's own default
- d) `api-null`: the chart default `256Mi`; `api-unset`: the inherited `512Mi`, because `!unset` works only in Terraform `vars`

> **Explanation:** `resources: null` keeps the key with a null value (`atmos helm values` prints `resources: null`),
> and Helm treats a null user value as "remove the chart default". `!unset` deletes the key during the Atmos merge,
> so it is absent from `atmos helm values` and Helm falls back to the default in the chart's `values.yaml`. The null
> is not ignored by the merge, `!unset` does not touch the chart default, and it works in Helm `values`.

---

### Question 25
<!-- objective: 4.3 -->

A team wants the rendered manifests of component `argocd` to replace the whole content of their deployment
repository, so they set the git target's `path: "."`. What does
`atmos kubernetes apply argocd -s prod --target deployment-repo` do?

- a) It replaces the repository root with the manifests and pushes the commit to the configured branch
- b) It writes the manifests into the directory Atmos runs from, because `path` is resolved from there
- c) It writes the manifests into the component directory of `argocd`, which `.` refers to
- **d) It fails before deleting or writing anything, because the path must name a subdirectory or a file** <-

> **Explanation:** A git target's `path` is relative to the root of the managed deployment repository checkout, and
> each delivery owns that path: Atmos deletes it and writes the new manifests there. To protect the repository, an
> empty path or one that resolves to the root (`.`, `./`, `a/..`) is rejected, and so is a path that climbs out
> with `..`, before anything is deleted or written. The path is resolved neither from the current directory nor
> from the component directory.

---

### Question 26
<!-- objective: 5.3 fixture: q0106 -->

A team that uses `atmos aws eks update-kubeconfig` for EKS now needs kubeconfig entries for a GKE cluster. How does
Atmos write them?

- a) With `atmos gcp gke update-kubeconfig --cluster-name <name> --identity <name>`, the GKE form of the EKS command
- b) Atmos runs `gcloud container clusters get-credentials` with the identity's access token
- **c) A `gcp/gke` integration linked to the identity writes the entry when the identity authenticates** <-
- d) Atmos writes an entry whose exec plugin is `gke-gcloud-auth-plugin`, which must be installed

> **Explanation:** `atmos gcp gke` has a single subcommand, `token`. Kubeconfig entries come from a `gcp/gke` auth
> integration: when its identity authenticates, for example with `atmos auth login` or a command that selects the
> identity, Atmos calls the GKE API and writes the endpoint, the CA, a context and an exec entry that runs
> `atmos gcp gke token --identity=<name>`. There is no `update-kubeconfig` for GKE, no `gcloud` call and no
> `gke-gcloud-auth-plugin` dependency.

---

### Question 27
<!-- objective: 3.4 fixture: q0107 -->

Each block below is tested alone on a native Helm component. Which TWO pass `atmos validate stacks`? (Select TWO)

- **a) `release: {upgrade: {on_failure: rollback}}`** <-
- b) `release: {install: {on_failure: rollback}}`
- **c) `release: {install: {crds: skip}}`** <-
- d) `release: {delete: {wait: {jobs: true}}}`
- e) `release: {history: {max: -1}}`

> **Explanation:** An upgrade failure accepts `rollback` or `keep`, and `install.crds` accepts `create` or `skip`.
> An install failure accepts only `uninstall` or `keep`, the delete `wait` block accepts only `strategy` (waiting
> for Jobs is an install and upgrade setting), and `history.max` has a minimum of 0, where 0, not -1, means
> unlimited history.

---

### Question 28
<!-- objective: 1.4 fixture: q0108 -->

In stack `dev`, Kubernetes component `ns-core` has `metadata.tags: [platform]` and `app-config` has
`metadata.tags: [app]`. A CI job must validate only the components tagged `app`. Which statement is correct?

- **a) `atmos kubernetes validate --all --tags app -s dev` validates only `app-config`** <-
- b) `atmos kubernetes validate app-config --tags app -s dev` validates `app-config` because it has the tag
- c) `atmos kubernetes validate --all --tags app -s dev` validates every component, the tagged ones first
- d) `atmos kubernetes validate --all --affected --tags app -s dev` validates the tagged union of both selections

> **Explanation:** Selection flags replace the component argument, and `--tags` or `--labels` narrow an `--all` or
> `--affected` selection, so `--all --tags app` validates only `app-config`. Naming a component together with a
> selection flag is rejected before anything runs ("component argument cannot be used with --all, --affected,
> --tags, or --labels"), and `--all` with `--affected` is rejected as mutually exclusive. Tags never widen a
> selection.

---

### Question 29
<!-- objective: 4.3 -->

A git target has `pull_request.enabled: true` and no `pull_request.branch`. The pull request of an earlier delivery
for the same target, stack and component is still open when the next `atmos kubernetes deploy` runs with changed
manifests. What happens?

- **a) Atmos adds a commit to the existing head branch, and the open pull request updates in place** <-
- b) Atmos opens a second pull request from a new branch named after the delivery time
- c) Atmos resets the head branch from the base branch and force-pushes the new delivery
- d) Atmos pushes the new commit straight to the base branch while the pull request is open

> **Explanation:** The default head branch is deterministic, `atmos/<target>/<stack>/<component>`. When it already
> exists on the remote, Atmos checks it out and adds the new delivery as another commit, so the same pull request
> updates in place. Atmos never force-pushes, never pushes the base branch when pull requests are enabled, and does
> not create timestamped branches.

---

### Question 30
<!-- objective: 3.1 fixture: q0110 -->

The identity that runs `atmos helm apply` for component `ledger` may only manage resources in the namespace
`payments`, which a platform component creates. First installs fail because the identity cannot create namespaces.
Which change fixes this?

- a) None in Atmos: like the Helm CLI, Atmos never creates namespaces, so the error comes from the chart
- **b) Set `create_namespace: false` on the component** <-
- c) Remove `namespace` from the component, so the release installs into a namespace named after the stack
- d) Pass `--create-namespace=false` to `atmos helm apply` on each run

> **Explanation:** `create_namespace` defaults to `true`, so an install creates the target namespace; set to `false`,
> the release installs into the existing namespace and needs no permission to create one. The default is not
> `false` as in the Helm CLI, an unset `namespace` means `default` rather than a namespace named after the stack, and
> `atmos helm apply` has no `--create-namespace` flag, because this is a component setting.

---

### Question 31
<!-- objective: 2.5 fixture: q0111 -->

Stack `dev` defines this Helmfile component, and the OPA policy rejects any `vars` key that contains `token`:

```yaml
components:
  helmfile:
    checkout:
      settings:
        validation:
          deny-plaintext-secrets:
            schema_type: opa
            schema_path: deny-plaintext-secrets.rego
      vars:
        replicas: 2
        api_token: tok-dev-0001
```

What happens when `atmos helmfile apply checkout -s dev` runs?

- a) Helmfile runs, because policies are evaluated only by `atmos validate component`
- **b) The policy fails before Atmos writes the varfile, so the token never lands in a plaintext file** <-
- c) Atmos writes the varfile, then evaluates the policy and stops, which leaves the token on disk
- d) `atmos validate stacks` rejects the stack first, so the Helmfile command never starts

> **Explanation:** `atmos helmfile <subcommand>` evaluates the component's `settings.validation` policies on every
> run, and only after they pass does it write the plaintext varfile. With the policy failing on `vars.api_token`, the
> run stops before any varfile with the token exists, and the fix is to pass the value through `env`. Stack
> validation checks the manifests, not component policies, so `validate stacks` passes here.

---

### Question 32
<!-- objective: 3.2 -->

Component `api` uses `chart: oci://registry.acme.example/charts/api` with `version: 4.1.0`, and the registry
requires a login. Where does Atmos get the credentials for the pull?

- a) From a `repositories` entry with an `oci://` URL plus `username` and `password`
- **b) From Helm's registry credentials (`helm registry login`), with Docker credentials as the fallback** <-
- c) From `components.helm.registries` in `atmos.yaml`, keyed by registry host
- d) Nowhere, because OCI charts must be public and `version` is ignored for `oci://` references

> **Explanation:** An `oci://` reference bypasses `repositories` resolution, so the basic-auth and TLS fields of a
> repository entry, which describes an HTTP chart repository, never apply to it. Helm's registry client reads the
> registry config that `helm registry login` writes (`HELM_REGISTRY_CONFIG`) and falls back to the Docker
> credential store. `atmos.yaml` has no `registries` setting, and `version` selects the OCI tag.

---

### Question 33
<!-- objective: 6.2 -->

A developer ran `chmod 0640` on the kubeconfig that an `aws/eks` integration writes, so that a monitoring group can
read it. After the next `atmos auth login`, with no cluster changes, the file is `0600` again. How do they keep
group read access?

- a) Run `chmod` once more, because Atmos sets the mode only when it creates the file
- b) Set `mode: rw-r-----` under `spec.cluster.kubeconfig` of the integration
- c) Set `update: error`, so that Atmos stops rewriting a kubeconfig that has not changed
- **d) Set `mode: "0640"` under `spec.cluster.kubeconfig` of the integration** <-

> **Explanation:** `spec.cluster.kubeconfig.mode` is an octal string that defaults to `"0600"`, and Atmos enforces it
> on every write and also on a no-op login when nothing changed, so a manual `chmod` is reverted. Setting `"0640"`
> keeps group read access. A symbolic value is not octal and makes the integration fail with an invalid mode, and
> the update mode controls how entries are merged, not file permissions.

---

### Question 34
<!-- objective: 6.2 -->

An EKS integration sets `spec.cluster.kubeconfig.update: error`. When does writing the kubeconfig fail?

- a) Whenever the file already has an entry for this cluster, including one this integration wrote before
- b) Whenever the file has entries for any other cluster, because `error` requires a dedicated file
- **c) When an entry with the same name but different settings exists, for example from another tool** <-
- d) Only when the kubeconfig file does not exist yet, because `error` never creates a file

> **Explanation:** `error` mode fails only when the kubeconfig already has a cluster, context or user of the same
> name with different content, such as an entry that another tool or another identity's alias wrote. Re-running the
> same integration is not an error: identical entries pass, and only a different `ATMOS_CHDIR` value in the exec
> entry is ignored. Overwriting the whole file with only this cluster is what `replace` does.

---

### Question 35
<!-- objective: 3.3 fixture: q0115 -->

`stacks/catalog/worker.yaml` and `stacks/deploy/dev.yaml`, which imports it:

```yaml
components:
  helm:
    worker:
      chart: oci://ghcr.io/acme/charts/worker
      values: {replicaCount: 4, tier: batch}
      overrides:
        values: {image: {tag: "2.3"}}
```

```yaml
import: [catalog/worker]
helm:
  values: {region: eu-west-1, replicaCount: 1}
  overrides:
    values: {tier: critical}
components:
  helm:
    worker:
      values: {tier: standard}
```

What does `atmos describe component worker -s dev` show as `values`?

- **a) `{image: {tag: "2.3"}, region: eu-west-1, replicaCount: 4, tier: critical}`** <-
- b) `{image: {tag: "2.3"}, region: eu-west-1, replicaCount: 4, tier: standard}`
- c) `{image: {tag: "2.3"}, region: eu-west-1, replicaCount: 1, tier: critical}`
- d) `{region: eu-west-1, replicaCount: 4, tier: standard}`

> **Explanation:** Stack-level `helm.overrides.values` is applied after component inheritance and component
> `overrides`, also to components defined in imported catalogs, so `tier: critical` beats both `batch` and the
> stack's own `standard`. Plain `helm.values` is only a default under the component values, so `replicaCount: 4`
> survives and `region` is added. The component's own `overrides.values` still contributes `image.tag`.

---

### Question 36
<!-- objective: 1.4 -->

With native CI enabled, a team wants a custom job summary for `atmos helm plan` runs. Which template key do they
override?

- a) `ci.templates.helm.plan`
- b) `ci.templates.helm.template`
- c) `ci.templates.kubernetes.plan`
- **d) `ci.templates.helm.diff`** <-

> **Explanation:** Native CI summary templates are keyed by canonical command names, and `plan` uses the `diff`
> template, just as `render` uses `template`, `deploy` uses `apply` and `destroy` uses `delete`. There is no `plan`
> key for Helm, the `template` key covers `template` and `render` runs, and `ci.templates` has no `kubernetes`
> section, because Kubernetes summaries use one built-in template.

---

### Question 37
<!-- objective: 2.5 -->

Helmfile component `ingress` declares `plugins: [diff@v3.15.10]`, and the CI runner has no Helm plugins installed.
What happens when `atmos helmfile diff ingress -s dev` runs?

- a) Atmos fails, because it only checks that the plugins are already installed
- b) Atmos installs the plugin into the default Helm plugins folder and leaves `HELM_PLUGINS` unset
- **c) Atmos installs it into a managed folder and points `HELM_PLUGINS` there for the Helmfile process** <-
- d) Nothing, because Helmfile component plugins are installed only by `atmos helm plugin install`

> **Explanation:** Before running Helmfile, Atmos resolves the component's `plugins` (type-level defaults, base
> components, then the component), installs them into an Atmos-managed plugins directory and exports
> `HELM_PLUGINS` pointing there, because Helmfile shells out to `helm`, which needs helm-diff for `diff` and
> `apply`. No manual plugin installation is needed, Atmos does not merely check for existing plugins, and it does
> not use the default Helm plugins folder.

---

### Question 38
<!-- objective: 3.3 -->

Native Helm component `web` lists a values file under `stacks/values/` in its `values_files`. A pull request
changes only that file. What does `atmos helm apply --affected` do with `web`?

- a) It skips `web`, because only changes under `components/helm` or in stack manifests count
- b) It applies every Helm component in the repository, because a values file changed
- c) It skips `web` unless the values file is moved inside the component folder
- **d) It applies `web`, which is marked affected with the reason `stack.values_files`** <-

> **Explanation:** `describe affected`, which `--affected` relies on, marks a native Helm component affected when any
> file listed in its `values_files` changed between the compared refs, even when the file lives outside the Helm
> component base path, and records the reason `stack.values_files`. Only components that list the file are
> affected, and the file does not need to be inside the component folder.

---

### Question 39
<!-- objective: 3.4 -->

A native Helm component sets only `release.upgrade.on_failure: rollback` and no wait settings. What happens when
`atmos helm apply` upgrades the release?

- a) The stack is rejected, because `rollback` requires an explicit `release.wait.strategy`
- **b) Atmos derives the `watcher` wait strategy for that run and prints a warning saying so** <-
- c) Nothing special, because the default strategy is already `watcher`, so readiness is always checked
- d) Atmos keeps `hookOnly`, so a failed rollout is never detected and the rollback never runs

> **Explanation:** The default wait strategy is `hookOnly`, which does not wait for ordinary chart resources. A
> recovery action (`uninstall` on install, `rollback` on upgrade) needs readiness to detect a failure, so when the
> effective strategy is still `hookOnly`, Atmos derives `watcher` for that run and emits a warning. The combination
> is not rejected, and the default strategy is not `watcher`.

---

### Question 40
<!-- objective: 5.4 -->

Integration `dev/eks/sandbox` has `kind: aws/eks`, `via.identity: dev-admin` and `auto_provision: false`. The
identity `dev-admin` also has auto-provisioned ECR and EKS integrations. What does
`atmos aws eks update-kubeconfig --integration=dev/eks/sandbox` do?

- a) It fails, because an integration with `auto_provision: false` cannot be run on demand
- **b) It authenticates `dev-admin` and runs only `dev/eks/sandbox`, returning any error it hits** <-
- c) It authenticates `dev-admin` and runs all of the identity's integrations, then `dev/eks/sandbox`
- d) It runs `dev/eks/sandbox` with the provider credentials directly, without authenticating an identity

> **Explanation:** `--integration` runs the named integration even when `auto_provision` is `false`. It authenticates
> the integration's `via.identity` with the identity's other integrations skipped, so no ECR login or other
> kubeconfig write happens, and unlike login-time auto-provisioning it returns the integration's errors. The path
> needs a `via.identity`: an integration bound only to a provider fails with "has no identity configured".

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | a,c | 11 | a | 21 | c | 31 | b |
| 2 | c | 12 | c | 22 | c | 32 | b |
| 3 | a | 13 | b | 23 | a | 33 | d |
| 4 | b | 14 | a,c | 24 | a | 34 | c |
| 5 | d | 15 | d | 25 | d | 35 | a |
| 6 | c | 16 | d | 26 | c | 36 | d |
| 7 | a | 17 | d | 27 | a,c | 37 | c |
| 8 | a | 18 | b | 28 | a | 38 | d |
| 9 | a,c,e | 19 | a,c,f | 29 | a | 39 | b |
| 10 | b | 20 | a,c | 30 | b | 40 | b |
