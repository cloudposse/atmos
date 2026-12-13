# Atmos Certified Architect - Professional (ACAP-001) - Practice Exam 4 - Full Exam Simulation (65 Questions)

## Exam Information

- **Time Limit:** 150 minutes
- **Passing Score:** 750/1000
- **Question Count:** 65
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

A platform team is moving 40 stacks to a component catalog under `stacks/catalog/vpc/`, with a `defaults.yaml` and
several feature manifests. Which TWO are benefits that the Configuration Catalog pattern documents? (Select TWO)

- a) Atmos merges every manifest under `stacks/catalog/` into each stack, so top-level stacks need no `import` list
- **b) The component's defaults are written once and reach every environment through hierarchical imports** <-
- c) Each feature manifest in the catalog becomes its own stack, so a feature ships without editing any top-level stack
- **d) A new feature is a new catalog manifest, imported only by the stacks that need it** <-
- e) The catalog folder must mirror `components/terraform`, because Atmos finds the module folder from the catalog path

> **Explanation:** The catalog keeps the defaults in one place and reuses them through imports, and a feature is
> enabled by adding a manifest to the catalog and importing it where it is needed. Atmos never imports the catalog
> on its own, so stacks still list their imports. Catalog manifests are imported fragments, not stacks. Mirroring
> `components/terraform` is a convention that makes files easy to find; the module folder comes from the component
> name or `metadata.component`.

---

### Question 2
<!-- objective: 3.3 fixture: q0197 -->

The `prod` stack sets fixed and templated workspace names for two components:

```yaml
vars:
  stage: prod
components:
  terraform:
    eks:
      metadata:
        terraform_workspace: team/eks
    dns:
      metadata:
        terraform_workspace_template: "{{ .vars.stage }}/dns"
```

Which Terraform workspaces does Atmos select for `eks` and `dns`?

- **a) `team-eks` and `prod-dns`** <-
- b) `team/eks` and `prod/dns`, exactly as written in the manifest
- c) `team/eks` for `eks`, and `prod-dns` for `dns` because only templates are normalized
- d) None, because `validate stacks` rejects a workspace name that contains `/`

> **Explanation:** Atmos replaces every `/` with `-` in the final workspace name, whichever setting produced it, so
> the fixed name becomes `team-eks` and the rendered template becomes `prod-dns`. The names are not used as written,
> the normalization is not limited to templates, and a slash in the setting is not a validation error.

---

### Question 3
<!-- objective: 2.3 fixture: q0198 -->

`stacks/deploy/prod.yaml` imports `catalog/vpc` and then `teams/data`. Both catalogs give their component the same
store hook:

```yaml
# stacks/catalog/rds.yaml (catalog/vpc.yaml is the same for vpc, with outputs {vpc_id: .vpc_id})
components:
  terraform:
    rds:
      hooks:
        publish:
          events: [after.terraform.apply]
          kind: store
          name: shared/ssm
          outputs: {endpoint: .endpoint}
```

```yaml
# stacks/teams/data.yaml
import: [catalog/rds]
terraform:
  overrides:
    hooks:
      publish: {name: data/ssm}
```

What does `atmos describe component` show for the `publish` hook of each component in `prod`?

- a) `rds` has only `name: data/ssm`, because an override replaces the whole hook definition
- b) Both hooks write to `data/ssm`, because hooks in `overrides` reach every component of the stack
- c) Both keep `shared/ssm`, because a hook defined on the component itself outranks an override
- **d) `rds` writes to `data/ssm` with its events and outputs kept, and `vpc` keeps `shared/ssm`** <-

> **Explanation:** Hook definitions merge by hook name across levels, so the team override changes only `name` and
> `rds` keeps the catalog's `events`, `kind` and `outputs`. The override is scoped to `teams/data.yaml` and its
> imports, so `vpc`, imported by the stack itself, keeps `shared/ssm`. An override does not replace the whole hook,
> it does not leak to other manifests' components, and it has the highest priority, above the component's own hooks.

---

### Question 4
<!-- objective: 4.4 fixture: q0199 -->

In the `dev` stack, a Terraform component and a Helmfile release both depend on the Terraform `vpc`:

```yaml
components:
  terraform:
    vpc: {}
    eks:
      dependencies:
        components: [{name: vpc}]
  helmfile:
    ingress:
      dependencies:
        components: [{name: vpc, kind: terraform}]
```

What does `atmos describe dependents vpc -s dev --format json` return?

- a) Only `eks`, because `describe dependents` reports dependents of the producer's own type
- b) `eks` and `ingress`, both reported with `component_type: terraform` like the producer
- **c) `eks` with `component_type: terraform`, and `ingress` with `component_type: helmfile`** <-
- d) An error, because a Helmfile release cannot declare a dependency on a Terraform component

> **Explanation:** A dependency with `kind: terraform` binds the Helmfile release to the Terraform `vpc`, and
> `describe dependents` lists every dependent across component types, each with its own `component_type` and
> `component_path`. The command is not limited to the producer's type, a dependent keeps its own type in the output,
> and cross-type dependencies are a supported design.

---

### Question 5
<!-- objective: 7.3 -->

`atmos doctor --fix` repaired three manifests. Review shows that one repair is not wanted. What does doctor provide
for recovering that file?

- a) A Git stash it created before the first write, which `git stash pop` restores in one step
- b) A `.bak` copy next to each repaired file, kept until the next successful `doctor --fix` run
- c) An automatic rollback of all three files, because a multi-file run is applied as one transaction
- **d) The original under `doctor/backups/<run-id>` in the Atmos XDG data folder, with hashes in `manifest.json`** <-

> **Explanation:** Doctor saves exact originals in its backup folder with a `manifest.json` that records each path,
> permission mode and before/after SHA-256; to recover, check the current file against `after_sha256` and copy the
> `.original` back. Doctor never changes Git state, it does not write backup files next to the project files, and a
> multi-file run is not a transaction, although each single replacement is atomic.

---

### Question 6
<!-- objective: 6.3 -->

A GitHub Actions job runs `atmos describe affected --format=matrix` with `ci.enabled: true` in `atmos.yaml`. The
deploy job must be skipped when no component is affected. Which condition is reliable?

- **a) Skip when the `count` output is `0`** <-
- b) Skip when the `matrix` output equals an empty string `''`
- c) Skip when the step exits with code 1, which Atmos returns for an empty result
- d) Skip when `$GITHUB_OUTPUT` is empty, because Atmos writes nothing when nothing changed

> **Explanation:** With `--format=matrix` and CI enabled, Atmos writes `matrix=` and `count=` to `$GITHUB_OUTPUT`,
> and an empty result is the matrix `{"include":[]}`, so the docs tell you to test `count`. The matrix is never an
> empty string, an empty result is not an error exit, and the two outputs are written even when nothing is affected.

---

### Question 7
<!-- objective: 5.1 -->

A team deploys every component continuously from trunk. They must now run PostgreSQL 15 in dev and staging for six
weeks while prod stays on PostgreSQL 13. What do the version-management docs prescribe?

- **a) Planned divergence for the database only, such as a `database/v2` folder with a stable `metadata.name`** <-
- b) Release tracks for every component, so that the whole repository runs a prod track and a beta track
- c) A long-lived Git branch that holds the PostgreSQL 15 change and deploys dev and staging from that branch
- d) Operational divergence in the pipeline, which keeps prod behind until staging approves the change

> **Explanation:** Continuous deployment accepts only short operational divergence that converges by itself, so a
> weeks-long migration gets planned divergence for that one component: a versioned folder used by dev and staging,
> a stable `metadata.name` for the state key, and a convergence timeline. The other components stay trunk-based, so
> release tracks for everything are not needed. Long-lived branches hide what runs where, and operational
> divergence converges within hours, not weeks.

---

### Question 8
<!-- objective: 1.6 -->

A reviewer objects to a new root module that exposes 60 input variables "in case someone needs them". Which reason
do the Atmos component best practices give for avoiding this?

- a) Atmos refuses to generate a varfile above a fixed variable count
- b) Every unused variable is passed to Terraform as a `TF_VAR_` environment variable and slows down each plan
- c) Each input variable must also be declared in `settings.validation`, so the stack schema grows with it
- **d) A variable is easy to add to a root module later, but hard to remove once stacks set it** <-

> **Explanation:** The best practices warn against over-parameterization: too many parameters make a component hard
> to test and document, and a parameter can always be added later but is hard to remove once consumers use it.
> Atmos has no variable-count limit for varfiles, ordinary variables go into the varfile rather than `TF_VAR_`
> variables, and `settings.validation` does not require a declaration per variable.

---

### Question 9
<!-- objective: 3.1 -->

State in an S3 backend is encrypted with SSE-C (customer-provided keys). Consumers read outputs from it with
`!terraform.state`. What lets Atmos decrypt that state?

- a) `backend.s3.kms_key_id` with the key ARN, which Atmos uses to ask KMS to decrypt each state object
- **b) `backend.s3.sse_customer_key` with the base64 key, or `AWS_SSE_CUSTOMER_KEY`; the attribute wins** <-
- c) Nothing extra, because S3 decrypts SSE-C objects for any caller that has `s3:GetObject`
- d) Only `AWS_SSE_CUSTOMER_KEY`, because Atmos leaves the `sse_customer_key` attribute to Terraform

> **Explanation:** When `!terraform.state` reads S3 directly, Atmos uses `sse_customer_key`, a base64-encoded 32-byte
> key, which can also come from `AWS_SSE_CUSTOMER_KEY`; the backend attribute takes precedence. A KMS key ARN is for
> SSE-KMS, not customer-provided keys. S3 cannot decrypt SSE-C objects without the key in the request, and Atmos does
> read the attribute itself, which is why it overrides the environment variable.

---

### Question 10
<!-- objective: 2.5 fixture: q0205 -->

The `dev` stack manifest defines locals at the file level and in two components:

```yaml
locals:
  prefix: acme-dev
vars:
  stage: dev
components:
  terraform:
    vpc/base:
      metadata:
        type: abstract
      locals: {tier: standard, nat: single}
    vpc:
      metadata:
        component: vpc
        inherits: [vpc/base]
      locals: {tier: critical}
```

What do `atmos describe locals vpc -s dev` and `atmos describe locals -s dev` show?

- a) The same result for both: `prefix`, `tier: critical` and `nat: single`
- b) For `vpc`, `prefix`, `tier: standard` and `nat: single`; for the stack, only `prefix`
- **c) For `vpc`, `prefix`, `tier: critical` and `nat: single`; for the stack, only `prefix`** <-
- d) For `vpc`, only `tier: critical`; for the stack, `prefix`, `tier` and `nat`

> **Explanation:** With a component argument, `describe locals` shows the merged locals available to that
> component: the file-level `prefix` plus the component locals, including those inherited from its base, with the
> component's own `tier` winning. Without a component it shows only the locals declared at the file level. Component
> locals do inherit from the base through `metadata.inherits`, the base value does not win, and component locals are
> not reported as stack-level locals.

---

### Question 11
<!-- objective: 4.1 fixture: q0206 -->

`app` needs the same `region` as `network` in each stack. A teammate writes
`region: '{{ (atmos.Component "network" .stack).vars.region }}'`. On a CI runner, `describe` now fails with
`failed to get terraform outputs: terraform init failed`. What is the recommended fix?

- **a) Share `region` through a common import or an inherited base, not through `atmos.Component`** <-
- b) Read it with `!terraform.state network region`, which returns vars without Terraform
- c) Pass `--process-functions=false`, so that `atmos.Component` skips the output lookup
- d) Read `.settings.region` instead, which `atmos.Component` returns without loading outputs

> **Explanation:** `atmos.Component` loads Terraform outputs eagerly, even when the template reads only `.vars` or
> `.settings`, so the docs recommend shared variables through imports or inheritance for reusable configuration.
> `!terraform.state` reads outputs from state, not configuration. `--process-functions` controls YAML functions, not
> the template function, and switching to `.settings` still triggers the output lookup.

---

### Question 12
<!-- objective: 3.6 -->

A team uses the HCP Terraform `cloud` integration with Terraform CLI 1.9. A plan fails with
`Error: Run variables are currently not supported`. A colleague proposes setting
`components.terraform.plan.skip_planfile: true`. What should the architect answer?

- a) Set it, because HCP Terraform rejects saved plans from every Terraform CLI version
- b) Set it only for `apply`, because the error is raised when `apply` reads the planfile
- **c) It will not help: the error concerns how variables reach the remote run, not the planfile** <-
- d) Move the state to the `http` backend, which accepts run variables and saved plans

> **Explanation:** HCP Terraform supports saved remote plans with Terraform CLI 1.6 and later, and the docs state that
> this error concerns variable delivery, so skipping the planfile does not fix it. Skipping planfiles is meant for
> legacy remote-execution setups that reject `-out`. The error is not raised by `apply` reading a planfile, and the
> `http` backend embeds credentials in planfiles, so the docs advise against planfiles with it.

---

### Question 13
<!-- objective: 1.1 fixture: q0208 -->

Two archetype manifests, `catalog/bucket/static-site.yaml` and `catalog/bucket/audit-logs.yaml`, each import
`catalog/bucket/defaults` (which sets `versioning: true`). `audit-logs` sets `versioning: false` on its abstract
`bucket/audit-logs`. The `prod` stack imports both archetypes and defines `site-assets` (inherits
`bucket/static-site`) and `audit-trail` (inherits `bucket/audit-logs`). What is the result?

- a) `validate stacks` fails with a duplicate component error, because `defaults` is imported twice
- b) Validation passes, but `audit-trail` has `versioning: true`, because the second import of the defaults wins
- **c) Validation passes; `site-assets` has `versioning: true` and `audit-trail` has `versioning: false`** <-
- d) Validation passes only if one archetype drops its import, because a stack may import a file only once

> **Explanation:** Several archetypes may import the same defaults; the repeated import defines identical
> configuration, so there is no duplicate-component error and validation passes. Each real component then inherits
> its own archetype, so only `audit-trail` gets `versioning: false`. A repeated import does not re-apply the
> defaults over the archetype, and importing the same file through two paths is allowed.

---

### Question 14
<!-- objective: 7.1 -->

A company wants to adopt Atmos for a 400-resource monolithic root module. A lead insists that the module must first
be split into smaller components. What do the Atmos migration docs say?

- **a) Adopt Atmos with the module as it is; splitting it is a separate change with its own state migration plan** <-
- b) Split it first, because Atmos generates a backend only for root modules that hold one service each
- c) Split it with `atmos doctor --fix`, which proposes one component per group of related resources
- d) Keep it whole, because Atmos cannot run a root module that configures more than one provider

> **Explanation:** Adopting Atmos needs no rewrite or decomposition: point Atmos at the existing module, keep its
> backend and workspace, and treat decomposition as a later improvement, since changing resource addresses or state
> boundaries needs its own migration plan and Atmos does no automated refactoring. Backend generation does not
> depend on module size, doctor repairs Atmos configuration rather than Terraform code, and root modules with several
> providers are supported.

---

### Question 15
<!-- objective: 6.4 -->

Several `dev` components read values that `prod` publishes to SSM, for example
`vpc_id: !store prod/ssm prod vpc vpc_id`. The CI job that runs `atmos describe affected` uses a role that can read
only the `dev` parameters. What happens?

- a) Atmos skips the unreadable reference and marks the component affected as a precaution
- b) The command succeeds, because `describe affected` compares configuration without evaluating YAML functions
- c) The command succeeds, and the `prod` value resolves to `null` until the role can read it
- **d) The command fails, because it needs access to every store that the `dev` stacks reference** <-

> **Explanation:** `describe affected` must read every store that the stacks reference, so a CI role scoped to `dev`
> fails when `dev` stacks read `prod` values. This is the blast-radius cost of cross-environment lookups: the CI
> role needs read access wherever the stacks point. Atmos does not skip unreadable references, it does evaluate the
> functions while describing, and an access failure is an error, not a `null` value.

---

### Question 16
<!-- objective: 5.2 fixture: q0211 -->

The local source folder `src/eks` holds `main.tf`, `variables.tf`, `README.md`, `modules/node-group/main.tf` and
`examples/complete/main.tf`. `vendor.yaml` declares:

```yaml
spec:
  sources:
    - component: eks
      source: ./src/eks
      version: 1.0.0
      targets: [components/terraform/eks]
      included_paths: ["*.tf"]
      excluded_paths: ["**/examples/**"]
```

Which files does `atmos vendor pull` write to `components/terraform/eks`?

- a) `main.tf`, `variables.tf` and `modules/node-group/main.tf`, because `*` also matches across folders
- b) Every file except those under `examples/`, because only `excluded_paths` removes files
- **c) Only `main.tf` and `variables.tf`** <-
- d) Every `.tf` file, including `examples/complete/main.tf`, because an include wins over an exclude

> **Explanation:** In vendor globs, `*` matches within one path segment, so `*.tf` selects only the top-level `.tf`
> files, and `**` is needed to match across folders, as the exclusion does. `README.md` matches no included pattern,
> and the exclusion would also drop anything under `examples/`. A single `*` does not cross folders, `included_paths`
> does limit the copied files, and an exclusion is never overridden by an inclusion.

---

### Question 17
<!-- objective: 2.1 fixture: q0212 -->

The `prod` stack defines these components under `components.terraform`, two abstract bases and a component that
inherits both:

```yaml
cluster/base:
  metadata: {type: abstract}
  vars:
    tags: {team: core, cost_center: "100"}
    zones: [a, b, c]
cluster/hardened:
  metadata: {type: abstract}
  vars:
    tags: {team: security, compliance: pci}
    zones: [a]
cluster:
  metadata:
    component: cluster
    inherits: [cluster/base, cluster/hardened]
```

Which TWO statements describe the `vars` of `cluster`? (Select TWO)

- **a) `tags` is `{team: security, cost_center: "100", compliance: pci}`** <-
- b) `tags` is `{team: security, compliance: pci}`, because the later base replaces the map
- c) `tags.team` is `core`, because the first base in `inherits` wins a conflicting key
- d) `zones` is `[a, b, c]`, because a list set by an earlier base is kept
- **e) `zones` is `[a]`** <-

> **Explanation:** Bases are merged in the order of `inherits`, so maps deep-merge key by key with the later base
> winning conflicts (`team: security`) while `cost_center` survives, and a list from a later base replaces the
> earlier list entirely. The later map does not replace the whole map, the first base does not win, and the earlier
> list is not kept.

---

### Question 18
<!-- objective: 4.2 -->

`atmos.yaml` defines two stores. `prod/ssm` sets `identity: prod-reader`; `shared/ssm` sets no identity. A
developer runs `atmos describe stacks --identity dev-admin`, and the stacks read both stores with `!store`. Which
identities do the two stores use?

- a) `dev-admin` for both, because an explicit `--identity` replaces the identity a store declares
- b) `prod-reader` for `prod/ssm`, and no identity for `shared/ssm`, because `--identity` reaches only state reads
- **c) `prod-reader` for `prod/ssm`, and the selected `dev-admin` for `shared/ssm`** <-
- d) `dev-admin` for `prod/ssm`, and the default identity for `shared/ssm`

> **Explanation:** A store can bind its own Atmos Auth identity, and an explicit `--identity` or `ATMOS_IDENTITY`
> applies only to stores that declare none, exactly as at deploy time, so describe and deploy return the same
> values. The explicit identity does not replace a store's own identity, it is not limited to state reads, and a
> store without an identity uses the selected one rather than the default.

---

### Question 19
<!-- objective: 3.2 -->

A stack's S3 backend sets a root-level `role_arn` for account `999999999999` and enables
`provision.backend.enabled: true`. The bucket should be created in that account, but the provisioner creates it in
the account of the caller. What is the fix?

- **a) Put the role under `assume_role.role_arn`, and allow `sts:AssumeRole` on it for the caller** <-
- b) Add `provision.backend.role_arn`, because the provisioner reads its role from the `provision` block
- c) Set `bucket_namespace: account-regional`, so that the bucket is created in the role's own account
- d) Run `atmos terraform backend create`, which honors the root `role_arn`

> **Explanation:** For cross-account creation the S3 provisioner reads only the nested `assume_role.role_arn`; the
> root-level `role_arn` is the role Terraform uses to access state, and the provisioning identity also needs
> `sts:AssumeRole` on the nested role. There is no `provision.backend.role_arn` key, `bucket_namespace` controls the
> bucket namespace sent to `CreateBucket` rather than the account, and the manual command uses the same provisioner.

---

### Question 20
<!-- objective: 1.2 -->

A team follows the Multi-Region pattern: each region has its own top-level stack file that imports shared catalog
defaults. As more stages are added, `region`, `environment` and `availability_zones` repeat in every stage's region
file. What does the pattern recommend?

- a) Merge all regions into one stack file with a `regions` list in `vars`, one entry per region
- b) Set `environment` to the full region name, so the stack name itself carries the region
- c) Move the region values into `catalog/vpc/defaults.yaml`, since every region file imports it
- **d) Extract `region`, `environment` and the zones into region mixins that each region file imports** <-

> **Explanation:** As a multi-region layout grows, the docs move `region`, `environment` and the zones into region
> mixins, so each stage's region file imports one mixin. A region is a separate top-level stack file, not a list
> entry, `environment` holds a short code such as `ue2` to keep stack names short, and the shared catalog defaults
> are the same for every region, so they cannot hold region-specific values.

---

### Question 21
<!-- objective: 7.4 -->

`atmos validate stacks` passes, but `atmos describe component vpc -s dev` fails while resolving one value. What is
the documented next step to find the failing stage?

- a) None in Atmos: validation already proved that referenced outputs exist, so the fault is in Terraform
- b) Deploy with `--process-functions=false` while the function is fixed
- c) Run `atmos validate component vpc -s dev`, which evaluates each function in turn and names the failing one
- **d) Re-run describe with templates, then functions, then both disabled, and compare the results** <-

> **Explanation:** The debugging guide compares the resolved component with `--process-templates=false`,
> `--process-functions=false` and both, which isolates whether a template or a YAML function fails. Stack validation
> checks configuration only and does not prove that remote resources, credentials or outputs exist. The two flags
> are diagnostic controls for describe, not a way to make an invalid deployment valid, and component validation runs
> policies rather than stepping through functions.

---

### Question 22
<!-- objective: 3.5 -->

A team runs `atmos terraform migrate apply vpc -s plat-ue2-dev` to move resources with `tfmigrate`. The component
keeps its state in an S3 backend and has no `.tfmigrate.hcl`. Which THREE does Atmos do for the component before or
while `tfmigrate` runs? (Select THREE)

- a) Skips Atmos Auth for the component, because `tfmigrate` reads credentials from its own configuration
- **b) Runs the usual init unless `--skip-init` is set, then selects the component's Terraform workspace** <-
- c) Writes a default `tfmigrate` config that keeps the migration history in a local file in the component
- **d) Passes the generated varfile to the internal plans of `tfmigrate` through `TF_CLI_ARGS_plan`** <-
- e) Removes the generated varfile first, so `tfmigrate` plans the component without any input variables
- **f) Sets `TFMIGRATE_EXEC_PATH` to the resolved Terraform or OpenTofu binary, unless it is already set** <-

> **Explanation:** Atmos prepares the component like any Terraform command, including authentication, init unless
> `--skip-init` and workspace selection, then routes the varfile into `tfmigrate`'s plans with `TF_CLI_ARGS_plan` and
> points `TFMIGRATE_EXEC_PATH` at the resolved binary. It does authenticate the configured identity, its default
> config reuses the component's backend as history storage rather than a local file, and it passes the varfile
> instead of removing it.

---

### Question 23
<!-- objective: 1.4 -->

The inline-configuration docs list a "just one place" benefit for both fully inline configuration and inline
customization of imported defaults. What does each approach keep in one place?

- a) Fully inline keeps each component's defaults in one shared file; inline customization keeps a whole stack in one manifest
- **b) Fully inline keeps a stack's components in its manifest; inline customization keeps each component's defaults in one file** <-
- c) Both keep every component's full definition in one catalog file that each stack manifest imports and uses without changes
- d) Fully inline keeps every stack in one shared manifest; inline customization keeps all stack changes in one `overrides` section

> **Explanation:** With fully inline configuration, each stack manifest defines all of its components, so one file
> shows what is provisioned in that stack and where, at the cost of repeating definitions when there are several
> stacks. With inline customization, the defaults of each component live in one shared defaults manifest that the
> stacks import, and each stack changes a few values inline. Fully inline uses no imports and still has one manifest
> per stack, and neither approach depends on an `overrides` section.

---

### Question 24
<!-- objective: 2.4 -->

A platform team publishes its stack library as the OCI artifact `ghcr.io/acme/stack-lib:v2.0.0`, which keeps every
manifest under `stacks/`. Its `stacks/catalog/vpc.yaml` imports `catalog/vpc/defaults` from the same artifact, and
consumers keep the default `stacks.base_path: stacks`. Which import lets that nested import resolve inside the artifact?

- **a) `path: oci://ghcr.io/acme/stack-lib:v2.0.0//stacks/catalog/vpc.yaml` with `nested_imports: remote`** <-
- b) `path: oci://ghcr.io/acme/stack-lib:v2.0.0//catalog/vpc.yaml` with `nested_imports: remote`
- c) A plain `oci://ghcr.io/acme/stack-lib:v2.0.0//stacks/catalog/vpc.yaml` entry, since OCI imports stay remote
- d) `path: oci://ghcr.io/acme/stack-lib:v2.0.0//stacks/catalog/vpc.yaml` with `nested_imports: local`

> **Explanation:** With `nested_imports: remote`, Atmos infers the library's stack base path from the import path,
> so the `//` part must include the base path (`stacks` by default, or the configured `stacks.base_path`); the nested
> `catalog/vpc/defaults` then resolves from `stacks/` in the same artifact. Without `stacks/` in the path, Atmos fails
> with "could not infer the remote stack base path". A plain string import, like `nested_imports: local`, resolves
> nested imports from the consuming repository's own stack base path.

---

### Question 25
<!-- objective: 4.3 fixture: q0220 -->

While moving a legacy catalog to the current schema, a teammate adds the preferred key to an existing entry in the
`dev` stack and keeps the old one:

```yaml
components:
  terraform:
    vpc: {}
    network: {}
    app:
      dependencies:
        components:
          - name: network
            component: vpc
```

What does `atmos list dependencies app -s dev` do?

- a) It lists `app` depending on `network`, because `name` replaces the legacy key
- **b) It fails, because `name` and its legacy alias `component` name different targets** <-
- c) It lists `app` depending on `vpc`, because the legacy `component` key is read first
- d) It lists `app` depending on both `network` and `vpc`, one edge for each key

> **Explanation:** `component` is the older alias of `name` in `dependencies.components` and still parses on its own,
> but an entry that sets both to different values is a configuration error, so building the dependency graph fails
> and names the entry. Neither key silently wins, and one entry never produces two edges; keep only `name` with the
> intended target.

---

### Question 26
<!-- objective: 6.1 fixture: q0221 -->

Developers authenticate through AWS IAM Identity Center, and CI must use GitHub OIDC. All identities in `atmos.yaml`
use `via.provider: acme-corp`. Which design lets the same identities work in both places without changes?

- a) A second set of identities, such as `deployer-ci`, that reach AWS through a `github/oidc` provider
- **b) A `ci` profile whose `auth.yaml` redefines `acme-corp` as `github/oidc`, used with `--profile ci`** <-
- c) `ATMOS_IDENTITY=github/oidc` in CI, which switches the provider kind of the selected identity
- d) A second provider `acme-corp-ci`, listed with `acme-corp` under `via.providers` and tried in order

> **Explanation:** Profiles can redefine a provider under the same name, so identities that reference `acme-corp`
> stay unchanged while the CI profile makes that provider a GitHub OIDC provider. A second identity set duplicates
> every identity, `ATMOS_IDENTITY` selects an identity by name rather than changing a provider's kind, and an
> identity takes a single `via.provider`, not a list.

---

### Question 27
<!-- objective: 5.3 -->

A team runs `atmos vendor clean` for all components. One lock-owned file, `components/terraform/vpc/main.tf`, was
edited by hand after the last pull. What happens?

- a) Atmos deletes every unmodified lock-owned file and keeps only the edited `main.tf`
- **b) Atmos deletes nothing, names the edited file, and waits for `--force` or a narrower selection** <-
- c) Atmos deletes all lock-owned files, the edited one included, and removes their lock entries
- d) Atmos skips the `vpc` component and deletes the lock-owned files of every other component

> **Explanation:** One modified lock-owned file blocks the whole run: no file is deleted, not even unmodified files
> of other components, until you pass `--force` or narrow the scope with `--component`. The edited file is not
> silently skipped while the rest is removed, clean never deletes a modified file without `--force`, and lock
> entries are kept unless `--prune-lock` is given.

---

### Question 28
<!-- objective: 1.2 -->

A company runs AWS, Azure and GCP. A different team owns each cloud, and each cloud has its own CI/CD pipelines
and access controls. Which repository layout do the Multi-Cloud docs describe as the most common?

- a) One repository with `stacks/aws`, `stacks/azure` and `stacks/gcp` trees, one tree per team
- b) One repository whose `stacks/orgs` tree maps every cloud onto AWS-style organizations and accounts
- c) One repository per environment, such as dev, staging and prod, each holding all three clouds
- **d) A dedicated infrastructure repository per cloud, each following its cloud's native hierarchy** <-

> **Explanation:** A dedicated repository per cloud is the most common choice, especially when different teams own
> the clouds or each has its own pipelines and access controls, and each repository follows its cloud's native
> hierarchy. A single repository with per-cloud trees suits one team that manages several clouds or needs
> cross-cloud coordination. Forcing every cloud into AWS-style folders, or splitting repositories by environment,
> is not what the pattern describes.

---

### Question 29
<!-- objective: 3.6 -->

The `api` component sets `db_password: !secret db_password`, backed by a store marked `secret: true`. Which TWO
statements describe how Atmos handles this variable? (Select TWO)

- a) The generated varfile holds the value encrypted, and Terraform decrypts it with the store's key
- **b) During plan and apply, Terraform receives it as `TF_VAR_db_password`, not through the varfile** <-
- c) `atmos terraform generate varfile` writes a masked placeholder, so the file lists every variable
- d) The variable reaches Terraform only when `--with-secrets` is passed to `atmos terraform apply`
- **e) `atmos terraform generate varfile` omits it with a warning unless `--with-secrets` is passed** <-

> **Explanation:** Secret-bearing variables are kept out of the generated varfile and delivered as `TF_VAR_`
> environment variables, so plaintext secrets never touch disk, and `generate varfile` leaves them out with a warning
> unless `--with-secrets` or `ATMOS_WITH_SECRETS` is set. The varfile holds no encrypted or masked copy, and
> deployment does not need `--with-secrets` because the environment variable carries the value.

---

### Question 30
<!-- objective: 2.3 -->

A team manifest has a global `overrides.providers` block. Its imports define two Terraform components and one
Helmfile component. Which components does the providers override change?

- a) All three, because a global `overrides` section reaches every component type in the file's scope
- b) None, because providers can be overridden only under `terraform.overrides`
- **c) Only the two Terraform components** <-
- d) Only components defined inline in the team manifest, not those that its imports define

> **Explanation:** Global `overrides.providers` applies only to Terraform components, because only Terraform
> components have a `providers` section. It is a valid global override, so it is not limited to
> `terraform.overrides`, and like every override it reaches the components defined in the manifest and in its
> imports, not only the inline ones.

---

### Question 31
<!-- objective: 4.2 -->

An older store definition uses `type: aws-ssm-parameter-store`. During a migration, a teammate adds
`kind: aws/asm` to the same store and keeps `type`. Which backend does the store use?

- a) SSM Parameter Store, because the legacy `type` is read first for backward compatibility
- b) None, because `validate` rejects a store that sets both `type` and `kind`
- **c) Secrets Manager, because `kind` takes precedence when both fields are set** <-
- d) Both, because Atmos writes to SSM and mirrors each value into Secrets Manager

> **Explanation:** New store definitions should use `kind`; the legacy `type` is still accepted, and when both are set
> `kind` takes precedence, so the store becomes `aws/asm`. The legacy field is not read first, setting both is not
> an error, and a store has exactly one backend.

---

### Question 32
<!-- objective: 7.4 -->

A CI job runs `atmos describe stacks --heatmap` and must keep the performance result as a build artifact. What
does Atmos produce without a TTY, and how is it captured?

- a) The interactive heatmap, which blocks the job until someone presses a key
- **b) A static summary on stderr, captured with `2>heatmap.txt` or `2>&1 | tee`** <-
- c) A static summary on stdout, captured with `>heatmap.txt` next to the command's own output
- d) Nothing, because `--heatmap` is ignored when no TTY is attached to the process

> **Explanation:** Without a TTY, `--heatmap` prints a static summary instead of the interactive view, and it goes to
> stderr, which the docs capture with `2>file` or `2>&1 | tee`. The interactive view needs a terminal and is not
> started in CI, stdout stays reserved for the command's data, and the flag is not ignored.

---

### Question 33
<!-- objective: 3.4 -->

AWS providers are configured from the stacks. A `dev` plan once ran against the `prod` account because a developer
had the wrong credentials active. Which documented provider practice prevents a repeat?

- a) `default_tags.tags.Environment` per stack, which makes the provider refuse an account without that tag
- b) A provider version pin in the stack's `providers` section, which ties each stack to one account
- c) A `profile` per stack instead of `assume_role`, so that each stack names its own credentials
- **d) `allowed_account_ids` (or `forbidden_account_ids`) on the provider in each account's stack configuration** <-

> **Explanation:** The provider best practices restrict account access with `allowed_account_ids` (or
> `forbidden_account_ids`), so Terraform refuses to run against the wrong account. Default tags label resources but
> do not check the account, provider versions belong to the Terraform code and say nothing about accounts, and the
> practices prefer assumed roles over long-lived profile credentials.

---

### Question 34
<!-- objective: 1.6 -->

Two business units deploy the same `rds` component. One must enforce encryption and deletion protection; the other
has different rules. Where do the Atmos stack best practices put these policies?

- a) In `validation` blocks of the `rds` variables, so that the rules travel with the module code
- b) In two forks of the `rds` component, one per business unit, each with its own built-in checks
- c) In one JSON Schema for all manifests in `atmos.yaml`, which every component must pass
- **d) In OPA or JSON Schema validation declared in the stack configuration of each business unit** <-

> **Explanation:** The best practices apply OPA or JSON Schema validation inside the stack configuration, so the same
> component can be validated differently depending on where it is used. Rules in the module code apply the same way
> everywhere, forking the component duplicates code to vary a policy, and one project-wide schema cannot express
> different rules for the two business units.

---

### Question 35
<!-- objective: 2.1 fixture: q0230 -->

`catalog/size/large` defines the abstract `size/large` with `instance_class: db.r6g.2xlarge`, and `catalog/env/prod`
defines the abstract `env/prod` with `instance_class: db.r6g.large`. The `prod` stack is:

```yaml
import:
  - catalog/size/large
  - catalog/env/prod
vars:
  stage: prod
components:
  terraform:
    db:
      metadata:
        inherits: [env/prod, size/large]
```

What is `instance_class` for `db`?

- a) `db.r6g.large`, because `catalog/env/prod` is imported last
- b) `db.r6g.large`, because the first entry in `inherits` has the highest priority
- **c) `db.r6g.2xlarge`** <-
- d) An error, because two bases of one component set the same variable

> **Explanation:** Precedence among bases comes from the order of `metadata.inherits`, where a later entry wins, not
> from the order of the imports that define them, so `size/large` wins. Import order does not decide between bases,
> the first entry has the lowest priority rather than the highest, and two bases may set the same variable.

---

### Question 36
<!-- objective: 4.4 fixture: q0231 -->

In the `dev` stack, `api` and `worker` both declare a dependency on `vpc`. `api` inherits from an abstract
`app/base` that sets `settings.spacelift.workspace_enabled: true`; `worker` sets no Spacelift settings, and the
project has no Atlantis configuration. Which statement matches `atmos describe dependents vpc -s dev`?

- **a) Both are listed, with `stack_slug` values `dev-api` and `dev-worker`; only `api` has `spacelift_stack`** <-
- b) Both have `spacelift_stack`, because Atmos derives it from `stack_slug` for every dependent
- c) Only `worker` is listed, because a component that inherits from an abstract base is left out
- d) `api` has `spacelift_stack`, and `worker` has `atlantis_project: dev-worker` in its place

> **Explanation:** `spacelift_stack` appears only for a dependent whose `settings.spacelift.workspace_enabled` is true,
> directly or through inheritance, and `stack_slug` is the stack and component joined with a dash. It is not derived
> for every dependent, only abstract components themselves are left out (not components that inherit from them), and
> `atlantis_project` appears only when `settings.atlantis` is configured.

---

### Question 37
<!-- objective: 6.3 -->

`atmos describe affected --include-dependents` reports `vpc` with `included_in_dependents: false` and `eks` with
`included_in_dependents: true`, because `eks` appears in the `dependents` of `vpc`. How should the pipeline use this
flag?

- a) Skip `vpc`, because `included_in_dependents: false` means that no other component depends on it
- **b) Start a job for `vpc` only, and let `eks` run from its dependents in dependency order** <-
- c) Run `vpc` and `eks` as parallel jobs, since the flag is only informational
- d) Skip `eks` entirely, because `included_in_dependents: true` means that `eks` itself did not change

> **Explanation:** `included_in_dependents: true` means the component already appears in the dependents tree of
> another affected component, so the pipeline can skip a separate job for it and trigger only the root, letting the
> dependents run in dependency order. A `false` value says the component is not inside another affected component's
> dependents, not that nothing depends on it. Running both in parallel loses the ordering, and the flag says nothing
> about whether `eks` itself changed.

---

### Question 38
<!-- objective: 1.2 -->

A repository uses the Organizational Hierarchy pattern with
`name_template: "{{.vars.tenant}}-{{.vars.stage}}-{{.vars.layer}}"`. The `plat` tenant has `dev`, `staging` and
`prod` stage folders, each with a `_defaults.yaml` and layer files. How is a new `qa` account added?

- a) List `qa` as a new stage in `plat/_defaults.yaml`, so that every existing layer file is rendered for it
- b) Add `plat/dev/qa.yaml` as a new layer file, so that the account inherits the `dev` defaults
- c) Copy the `dev` layer files into `plat/` and set `stage: qa` in each one, sharing the tenant defaults
- **d) Create a `plat/qa/` folder with its own `_defaults.yaml` and the layer files the account needs** <-

> **Explanation:** In this pattern a new account is a new stage folder with its own `_defaults.yaml`, which imports the
> tenant defaults, plus its layer files, so existing accounts are not changed. Tenant defaults do not generate
> stages, a file inside `plat/dev/` is a layer of the `dev` account, and loose layer files in the tenant folder
> break the folder-per-account structure that the pattern depends on.

---

### Question 39
<!-- objective: 3.3 -->

The `dev` stack configures HCP Terraform:

```yaml
terraform:
  backend_type: cloud
  backend:
    cloud:
      organization: acme
      workspaces:
        name: "acme-{terraform_workspace}"
```

What does Atmos write to `backend.tf.json` for `vpc` and for a derived `vpc/x` (`metadata.component: vpc`)?

- a) A `terraform.backend.cloud` block, with the name left as `acme-{terraform_workspace}` for Terraform to fill in
- b) A `terraform.cloud` block, with the name `acme-dev` for both `vpc` and `vpc/x`
- **c) A `terraform.cloud` block, with the name `acme-dev` for `vpc` and `acme-dev-vpc-x` for `vpc/x`** <-
- d) A `terraform.backend.cloud` block, with the name `acme-dev` for `vpc` and `acme-dev-vpc-x` for `vpc/x`

> **Explanation:** For `backend_type: cloud`, Atmos writes a `terraform.cloud` block instead of `terraform.backend`
> and replaces `{terraform_workspace}` with the computed workspace, which is the stack name for a plain component and
> includes the instance name for a derived one. Terraform does not fill in the token itself, and the derived
> instance does not share the plain component's workspace.

---

### Question 40
<!-- objective: 5.2 fixture: q0235 -->

`vendor.yaml` imports `vendor/network.yaml`, and `vendor/network.yaml` must import `vendor/data.yaml`, which sits in
the same folder. Which import entry in `vendor/network.yaml` works?

- **a) `- vendor/data.yaml`** <-
- b) `- data.yaml`, because vendor import paths resolve from the folder of the importing file
- c) `- ./data.yaml`, because a leading `./` makes a vendor import path relative to its file
- d) `- ../vendor/data.yaml`, because nested imports resolve from the folder of the root manifest

> **Explanation:** Vendor import paths are resolved from the Atmos base path, not from the importing file, so the
> entry is `vendor/data.yaml` even inside `vendor/network.yaml`. The forms `data.yaml`, `./data.yaml` and
> `../vendor/data.yaml` are all looked up from the base path and do not find the manifest. Local source paths inside
> an imported manifest are different: they are relative to that manifest's own folder.

---

### Question 41
<!-- objective: 7.2 -->

A project pins `edition: "2026-09"`. The team is upgrading the Atmos binary to the newest release. What is the
safe upgrade workflow that the editions docs describe?

- a) Remove the pin before the upgrade, so that the new binary's defaults can be tested right away
- b) Upgrade the binary and the pin in one change, because a pin older than the binary is rejected
- c) Run `atmos doctor --fix`, which moves the pin to the binary's release date and migrates settings
- **d) Keep the pin, review with `atmos list editions --from=2026-09`, then move it with `atmos config set edition`** <-

> **Explanation:** A pin keeps the pre-change defaults when the binary is upgraded, so the team can upgrade first,
> review the journaled changes with `atmos list editions --from=<pin>` or `atmos describe edition`, and then advance
> the pin with `atmos config set edition <date>`. Removing the pin adopts every default change at once, an older pin
> is valid on a newer binary, and doctor does not move the edition pin.

---

### Question 42
<!-- objective: 4.1 fixture: q0237 -->

`vpc` declares mocks, and its real local state has `config = { a = 1 }`, `subnet_ids = ["subnet-real"]` and no
`vpc_id` output:

```yaml
vpc:
  mocks:
    config: {a: 0, b: 2}
    subnet_ids: [subnet-mock-1, subnet-mock-2]
    vpc_id: vpc-mock
```

`app` reads all three with `!terraform.state`. What does `atmos describe component app -s dev --use-mocks` show?

- a) `config: {a: 0, b: 2}`, the two mock subnets and `vpc_id: vpc-mock`
- b) `config: {a: 1}`, `[subnet-real]` and `vpc_id: null`, because the component is provisioned
- c) `config: {a: 1, b: 2}`, `[subnet-real, subnet-mock-2]` and `vpc_id: vpc-mock`
- **d) `config: {a: 1, b: 2}`, `[subnet-real]` and `vpc_id: vpc-mock`** <-

> **Explanation:** In the default fallback mode the real values win and mocks are deep-merged under them: a map
> output gains the missing mock keys, a real list or scalar replaces the mock wholesale, and an output missing from
> state comes from the mock. Mocks do not replace real values unless the mode is `always`, a provisioned component
> still uses mocks for missing outputs, and lists are never merged element by element.

---

### Question 43
<!-- objective: 2.6 fixture: q0238 -->

The `dev` stack manifest has a root-level `generate` section that writes `context.json`, and it defines the
Terraform component `vpc` and the Helmfile component `ingress`. Which components get the `context.json` definition?

- a) Both, because a root-level section applies to every component type in the stack
- **b) Only `vpc`** <-
- c) Only `ingress`, because Terraform components read files only from `terraform.generate`
- d) Neither, because `validate stacks` rejects a `generate` section at the root of a manifest

> **Explanation:** The root-level `generate` section of a stack manifest applies to Terraform components only, so
> `vpc` gets the file definition and the Helmfile component gets no `generate` section. It does not reach every
> component type, Terraform components do receive root-level definitions, and the section is valid at the root.

---

### Question 44
<!-- objective: 3.7 -->

A provider imports Terraform Stacks HCL. The `prod` deployment is imported into the Atmos stack `production` with a
`tfdeploy://` import, and Atmos should run it with local state. The `staging` deployment still runs in HCP Terraform.
What configuration is needed?

- a) None, because importing a deployment already lets Atmos plan and apply its components
- **b) `production` under `tfdeploy.managed_stacks` with a local state directory, and `staging` left out** <-
- c) `prod`, the HCL deployment name, under `tfdeploy.managed_stacks`, and `staging` left out
- d) Both `production` and `staging` under `managed_stacks`, so that Atmos takes over the HCP state on import

> **Explanation:** Discovery or import grants inventory only; to run a component, its final Atmos stack name goes
> under the supplying provider's `managed_stacks` with a state destination. A deployment that HCP Terraform still
> runs stays out, because importing HCL brings declarations, not state. Keys are Atmos stack names, not HCL
> deployment names, and importing does not move state out of HCP Terraform.

---

### Question 45
<!-- objective: 1.6 -->

A single `tgw-attachments` component configures 12 AWS provider aliases to attach VPCs in 12 accounts to a central
Transit Gateway. Every change plans all 12 accounts. What do the component best practices recommend?

- a) Keep one component and generate the 12 aliases from the stack's `providers` section
- b) Move the aliases into a child module, so that the root module declares only one provider
- c) Use one provider whose `assume_role` is templated per resource instead of 12 aliases
- **d) Hub and spoke: each spoke is its own component, usually with one provider for itself and one for the hub** <-

> **Explanation:** The best practices limit providers to one or two per component and recommend hub and spoke, where
> each spoke has its own lifecycle and usually two providers, the current context and the hub. Generating the
> aliases from stacks or hiding them in a child module keeps the same blast radius, and a Terraform provider
> configuration cannot change per resource.

---

### Question 46
<!-- objective: 5.1 -->

A platform team compares two release-track layouts: track-first (`prod/vpc`, `prod/rds`) and tracks per component
(`vpc/prod`, `rds/prod`). Which TWO statements match the release-tracks docs? (Select TWO)

- **a) Track-first promotes components together, but a rollback covers the track and one broken component can block it** <-
- b) Track-first lets each component move through the tracks at its own pace, without affecting the other components
- **c) Tracks per component roll back one component, but can produce version combinations never tested together** <-
- d) Tracks per component is the simpler model, because there are fewer tracks to manage
- e) Mixing both conventions is recommended, so that each team can keep the layout it prefers

> **Explanation:** Track-first gives cohesive, tested-together promotion, but its rollback scope is the whole track
> and a problem in one component can hold back the track. Tracks per component give a single-component rollback
> scope and independent pace, at the risk of untested combinations and more tracks to manage. The docs say to choose
> one convention and apply it consistently, never mixing them.

---

### Question 47
<!-- objective: 1.5 -->

A team creates an IRSA instance per application by importing one Go-template catalog manifest many times with
context, so that each import generates `eks/iam-role/<app>`. Which limitation of this catalog template approach do
the docs note?

- a) Each templated import creates a separate stack, so that one stack can hold only one instance
- b) All generated instances share one Terraform workspace, so that their state files collide
- **c) The generated component names are hard to know without reading the template, and consistency suffers** <-
- d) Templated imports are rendered only by `terraform` commands, so `describe` cannot show the instances

> **Explanation:** Because the components are generated, their names are not obvious without working through the
> template, and the power of Go templating makes stack configs harder to maintain and less consistent, so the docs
> prefer the inheritance model and point to the Component Catalog or Archetypes. The imports add components to the
> same stack, each instance gets its own workspace, and `describe` renders the templated imports.

---

### Question 48
<!-- objective: 3.6 -->

A CI job runs `atmos terraform plan vpc -s prod` and then `atmos terraform apply vpc -s prod --from-plan`, which
succeeds. A retry step then runs the same `apply --from-plan` again. What happens?

- **a) It finds no planfile, because a successful apply deletes the default planfile and the varfile** <-
- b) It applies the same saved plan again, and Terraform rejects it as stale
- c) It applies the saved plan again as a no-op, because Atmos keeps planfiles until the next plan
- d) It applies the saved plan again, because Atmos deletes the default planfile only after `destroy`

> **Explanation:** After a successful `apply` or `destroy` that used the default planfile, Atmos deletes that planfile,
> and a successful `apply` also deletes the varfile, so a second bare `apply --from-plan` has no file to read. The
> plan is not kept for reuse, so neither a stale-plan error nor a no-op apply occurs, and the cleanup is not limited
> to `destroy`.

---

### Question 49
<!-- objective: 4.1 -->

A CI job that has no access to the secret store runs `atmos describe component app -s dev --skip=secret`. `app`
sets `endpoint: !terraform.state db endpoint`, and `db` sets `password: !secret db_password`. What happens?

- a) `--skip` applies only to `app`, so evaluating `db` for the lookup fails on its `!secret`
- **b) `!secret` is also left unevaluated in `db`, and the `!terraform.state` lookup still runs** <-
- c) The `!terraform.state` lookup is skipped too, because it reads a component with a skipped function
- d) Atmos skips evaluating `db` entirely and returns `null` for `endpoint`

> **Explanation:** The caller's `--skip` list also applies while Atmos evaluates the referenced component, so
> `!secret` stays unevaluated in `db`, but it does not skip the Terraform lookup itself, which needs
> `--skip=terraform.state`. The skip is not limited to the described component, and neither the lookup nor the
> referenced component is dropped.

---

### Question 50
<!-- objective: 2.6 -->

A platform team shares `versions.mixin.tf` across 30 components. The files must never drift, the required provider
version must vary per stack, and the HCL should stay in a real `.tf` file for editor support. Which approach fits?

- a) Scaffold templates, which rewrite the committed files before every Terraform run
- b) Vendoring from a shared repository, with each stack pinning its own version of the file
- c) `generate` blocks that read the `.tf` file with `!include`, which inserts the file as text
- **d) `generate` blocks in a catalog default that read the `.tf` file with `!include.raw`** <-

> **Explanation:** `generate` blocks are the choice when files must be impossible to drift and may vary per stack,
> because Atmos regenerates them before Terraform runs, and `!include.raw` inserts a `.tf` file as a string. Scaffold
> creates editable committed files, vendoring pulls committed files pinned per source rather than per stack, and
> `!include` parses a `.tf` file as HCL instead of returning its text.

---

### Question 51
<!-- objective: 6.1 -->

A hub-spoke component uses AWS provider aliases that reference the profiles `plat-prod` and `plat-staging`. In CI
with OIDC, only the primary identity's profile is written, so the aliases fail. What is the fix?

- **a) Mark `plat-prod` and `plat-staging` `required: true`, so they are written as secondary profiles** <-
- b) Mark all three identities `default: true`, so that each one sets `AWS_PROFILE` for its own alias
- c) Pass `--identity=plat-prod,plat-staging`, which authenticates several primary identities at once
- d) Mark them `required: true`, so that any failure of theirs stops the run before Terraform starts

> **Explanation:** Required identities are authenticated automatically as secondaries and written to the shared
> credentials file, while the default identity stays the primary that sets `AWS_PROFILE`. Only one identity may be
> the default, `--identity` replaces only the primary, and a failure of a non-primary required identity logs a
> warning instead of stopping the run.

---

### Question 52
<!-- objective: 7.1 -->

A team has decided to move each Terraform workspace of a legacy root module to its own S3 backend while adopting
Atmos. Which THREE steps belong to the documented procedure? (Select THREE)

- **a) Select the workspace and save its state to a file with `terraform state pull`** <-
- b) Delete the old workspaces first, so that `init` does not offer to copy their state
- c) Copy the state objects with `aws s3 cp` and let Atmos discover the new keys on the next plan
- **d) Set the new backend in the stack, run `atmos terraform init`, then `terraform state push`** <-
- **e) Confirm that `atmos terraform plan` shows no changes, trying the move in dev first** <-
- f) Run `atmos terraform migrate apply` with a `state mv` for every resource in the module

> **Explanation:** The documented sequence per workspace is to pull its state to a file, point the stack at the new
> backend, initialize with Atmos and push the state, then confirm a plan with no changes, testing in dev first.
> Deleting workspaces first loses state, copying objects by hand bypasses Terraform's state handling, and
> `state mv` moves resources between addresses rather than between backends.

---

### Question 53
<!-- objective: 3.1 -->

An auditor without cloud credentials runs `atmos terraform backend describe vpc --stack dev`. The stack sets
`bucket: "acme-{{ .vars.stage }}-tfstate"` in its S3 backend. What does the command show?

- a) An authentication error, because the command reads the backend settings from the bucket
- b) The merged backend with the bucket rendered as `acme-dev-tfstate`
- **c) The merged backend with the bucket shown as `acme-{{ .vars.stage }}-tfstate`** <-
- d) The merged backend plus a bucket check, which fails because no credentials are available

> **Explanation:** `backend list` and `backend describe` read the merged stack configuration without authenticating,
> running Terraform or checking that storage exists, and they leave Go templates and YAML functions unevaluated, so
> the bucket appears as configured. Use `describe component` for rendered values.

---

### Question 54
<!-- objective: 1.1 fixture: q0249 -->

`catalog/vpc/defaults.yaml` sets `enabled: true` and `nat_gateways: 3` for `vpc`, and the archetype
`catalog/vpc/disabled.yaml` sets only `enabled: false`. The `sandbox` stack imports the defaults and then the
disabled archetype; the `prod` stack imports only the defaults. What is the result?

- a) `vpc` is removed from the `sandbox` stack, and `prod` is unchanged
- **b) `sandbox` keeps `vpc` with `enabled: false` and `nat_gateways: 3`, and `prod` keeps `enabled: true`** <-
- c) `sandbox` has `enabled: true`, because the defaults are imported first and win
- d) Both stacks get `enabled: false`, because the archetype changes the shared `vpc` definition

> **Explanation:** The archetype is merged after the defaults in the one stack that imports it, so `vpc` stays in
> `sandbox` with its variable turned off and the other defaults kept, and other stacks are untouched. A variable does
> not remove the component from the stack, a later import wins over an earlier one, and an import affects only the
> stacks that list it.

---

### Question 55
<!-- objective: 2.4 -->

A stack imports `git::https://github.com/acme/infra.git//stacks/orgs/acme/_defaults.yaml?ref=v1.2.0` with
`nested_imports: remote`. That remote file imports `catalog/_defaults` with no `nested_imports` key and
`mixins/local-ext` with `nested_imports: local`. Where does Atmos resolve the two nested imports?

- a) Both from the local `stacks.base_path`, because an import without the key defaults to `local`
- b) Both from the remote repository, because a remote file cannot switch its imports back to local
- **c) `catalog/_defaults` from the remote stack base path, and `mixins/local-ext` from the local one** <-
- d) `catalog/_defaults` from the local stack base path, and `mixins/local-ext` from the remote one

> **Explanation:** An import without `nested_imports` inherits the mode of the file that contains it, so inside a file
> imported with `remote` it stays remote and resolves from `stacks/` in the same Git source, while
> `nested_imports: local` switches back to the consuming repository's `stacks.base_path`. The default `local` applies
> to imports in the consuming repository's own manifests, and a nested import can switch back to local.

---

### Question 56
<!-- objective: 4.1 fixture: q0251 -->

A CI job inspects configuration with `atmos describe component`, and the runner has no Terraform binary. The
producer `net` uses an S3 backend. Which TWO statements are true? (Select TWO)

- a) `!terraform.state net vpc_id` fails, because Atmos must run `terraform init` before reading any state
- **b) `!terraform.state net vpc_id` resolves, because Atmos reads the state from the backend itself** <-
- c) `!terraform.output net vpc_id` resolves, because Atmos falls back to a state read without Terraform
- **d) `!terraform.output net vpc_id` fails, because Atmos runs `terraform init` and `terraform output`** <-
- e) Both functions resolve, because `describe` reads outputs from the planfile saved by the last plan

> **Explanation:** `!terraform.state` reads outputs directly from supported backends (local, S3, GCS, azurerm or
> static) without Terraform, while `!terraform.output` on a component without a static remote-state backend runs
> `terraform init` and `terraform output`, so it fails without the binary. `!terraform.state` needs no init,
> `!terraform.output` does not fall back to a direct state read, and neither function reads planfiles.

---

### Question 57
<!-- objective: 3.2 -->

A stack uses the `azurerm` backend with `provision.backend.enabled: true`. Where does the provisioner take the Azure
location and subscription from, and what does it create for state locking?

- a) Location from `backend.location`, subscription from the identity, and a lock table in the storage account
- **b) Location from the active identity, subscription from `backend.subscription_id` or the identity, no lock resource** <-
- c) Location and subscription from the `backend` block only, and a separate container for lock blobs
- d) Location from the identity, subscription from the identity only, and a Cosmos DB table for locks

> **Explanation:** `location` is not a valid `azurerm` backend argument, so the location comes from the active Azure
> identity (or an existing resource group), and the subscription comes from `backend.subscription_id` when set,
> otherwise from the identity. No lock resource is created because blob leases serialize state writes. There is no
> lock table, lock container or Cosmos DB table.

---

### Question 58
<!-- objective: 1.6 -->

A team insists that every root module must be fully generic. A niche component for one partner integration now has
40 feature flags and very complex configuration. What do the component best practices say?

- **a) Aim for about 80% generic single-purpose components, and accept about 20% specialized ones** <-
- b) Treat root modules like child modules, so that specialized behavior always goes behind flags
- c) Specialize every component per environment, so that no component needs feature flags
- d) Split each flag into its own single-resource component, so that each one stays generic

> **Explanation:** The best practices warn against treating components like child modules: make about 80% of the
> infrastructure reusable with generic single-purpose components and accept that the remaining 20% may be
> specialized, rather than forcing generic components that radically complicate configuration. Specializing
> everything loses reuse, and single-resource components are another anti-pattern.

---

### Question 59
<!-- objective: 6.2 -->

`terraform.plan` policies are loaded for a project. Which THREE statements are true? (Select THREE)

- a) A direct `atmos terraform destroy` is checked against current state and runs if no rule denies it
- **b) A plain `atmos terraform apply` without a saved plan fails closed** <-
- **c) `components.terraform.plan.skip_planfile: true` is not supported** <-
- d) A dry run evaluates the plan and reports violations without changing anything
- e) A policy failure becomes a success when a Native CI exit-code mapping allows that step to fail
- **f) A nonempty `TF_CLI_ARGS_plan` in the environment is rejected** <-

> **Explanation:** With plan policies, implicit `apply`/`deploy` and direct `destroy` fail closed, so you plan and then
> apply the saved plan (or plan with `-destroy` first), remote-only planning with `skip_planfile` is unsupported, and
> nonempty `TF_CLI_ARGS` variables are rejected. A dry run does not extract or evaluate the plan, and policy failures
> are never converted to success by CI exit-code mappings.

---

### Question 60
<!-- objective: 5.3 -->

`vendor.yaml` imports `vendor/networking.yaml`, which declares `vpc` with `version: 1.2.0` and a Git source whose
`ref` is `{{.Version}}`. A second source, `dns`, sets `version: "{{ .Env.DNS_VERSION }}"`. Both repositories have
newer tags. What does `atmos vendor update` do?

- **a) Updates `vpc` in `vendor/networking.yaml` with its `ref` template intact, and skips and reports `dns`** <-
- b) Writes both new versions into the root `vendor.yaml`, which overrides the imported manifest
- c) Updates `vpc` in `vendor/networking.yaml` and writes the tag into the URL over `{{.Version}}`
- d) Updates `vpc` in `vendor/networking.yaml` and replaces the `dns` template with the new version

> **Explanation:** `vendor update` writes each new version into the file that declares the source, imported manifests
> included, and preserves comments, anchors and `{{.Version}}` templates in source URLs. Sources whose version is
> templated, like `dns`, are skipped and reported. It does not write overrides into the root manifest, and it does
> not replace templates with literal values.

---

### Question 61
<!-- objective: 7.2 fixture: q0256 -->

After a teammate adds `edition: 2026-09-14` to `atmos.yaml`, every command fails with
`invalid edition: expected YYYY, YYYY-MM, or YYYY-MM-DD`. What is the cause?

- a) `2026-09-14` is not a date in the edition journal, and a pin must match a journal entry
- **b) YAML reads the unquoted value as a timestamp, so it must be written as `"2026-09-14"`** <-
- c) Day precision is not allowed in a pin, so the value must be shortened to the month
- d) The pin is older than the oldest edition that the installed binary still supports

> **Explanation:** An unquoted full date is a YAML timestamp, not a string, and Atmos rejects it, so the edition must
> be quoted. Pins do not have to match journal dates (the anchor works as a date), `YYYY-MM-DD` is one of the three
> accepted forms, and the quoted value works with the same binary.

---

### Question 62
<!-- objective: 4.3 fixture: q0257 -->

During a migration, the `dev` stack still declares a dependency in the legacy form:

```yaml
components:
  terraform:
    vpc: {}
    app:
      settings:
        depends_on:
          network:
            component: vpc
```

What do `atmos validate stacks` and `atmos list dependencies app -s dev` show?

- a) Validation fails with a schema error, and no edge exists until the entry is migrated
- b) Validation passes without output, and `list dependencies` ignores the legacy entry
- **c) Validation passes with a deprecation warning that names the file and line, and `app` depends on `vpc`** <-
- d) Validation passes with a deprecation warning, but the edge is dropped until the entry is migrated

> **Explanation:** The legacy `settings.depends_on` map (and the same map placed directly on the component) still
> creates dependency edges, and `validate stacks` prints a non-failing warning with the file and line for each use,
> naming `dependencies.components` as the replacement. The legacy form is not a schema error, the warning is printed,
> and no edge is dropped.

---

### Question 63
<!-- objective: 2.2 -->

A team wants the catalog base `rds/defaults` never to be deployed on its own, so it sets `metadata.enabled: false` on
it instead of `type: abstract`. Every stack defines `rds` with `metadata.inherits: [rds/defaults]` and does not set
`enabled`, and the project keeps the default `stacks.inherit.metadata: true`. What is the consequence?

- **a) Every inheriting `rds` is disabled as well, because `metadata.enabled` is inherited** <-
- b) Only `rds/defaults` is disabled, because a base's `metadata` never reaches derived components
- c) `rds` stays enabled, because `enabled` is one of the metadata fields that are not inherited
- d) Validation fails, because a component that others inherit must set `type: abstract`

> **Explanation:** With metadata inheritance on, every metadata field except `inherits` and `type` flows from the
> base, so `enabled: false` disables every `rds` that does not set `enabled: true` itself. The way to keep a blueprint
> from being deployed is `type: abstract`, which is not inherited. A base's metadata does reach derived components,
> `enabled` is not one of the excluded fields, and inheriting from a real component is valid.

---

### Question 64
<!-- objective: 3.4 fixture: q0259 -->

The `prod` stack sets providers at two levels:

```yaml
terraform:
  providers:
    aws.usw2: {region: us-west-2}
    google:
      - {project: acme-shared}
      - {alias: second, project: acme-data}
components:
  terraform:
    net:
      providers:
        aws.usw2:
          assume_role: {role_arn: "arn:aws:iam::222222222222:role/net"}
        google:
          - {project: acme-net}
```

Which TWO statements describe the merged `providers` of `net`? (Select TWO)

- **a) `aws.usw2` has `region: us-west-2` and the component's `assume_role`** <-
- b) `aws.usw2` has only the component's `assume_role`, because an alias key replaces the inherited block
- c) `google` has all three blocks, because provider lists are appended across levels
- **d) `google` has only `{project: acme-net}`, so the `second` alias block is gone** <-
- e) `google` has `acme-net` and the `second` alias, because list items are merged by their `alias`

> **Explanation:** Dot-notation alias keys such as `aws.usw2` are ordinary map keys, so they deep-merge across levels
> and the component adds `assume_role` to the inherited block. The list form is replaced as a whole by the
> lower-level list, which drops the inherited alias block unless `list_merge_strategy` is changed. Lists are not
> appended or merged by alias by default.

---

### Question 65
<!-- objective: 1.3 -->

A team migrating from Terragrunt has state in the workspace `prod-us-east-1-vpc`. Its new
`name_template: "{{.vars.tenant}}-{{.vars.environment}}-{{.vars.stage}}"` would name that stack `acme-ue1-prod`, and
the other stacks must keep their template names. How does the team keep the existing state without migrating it?

- a) Accept the template name and move the state into the new workspace with `atmos terraform migrate`
- **b) Set `name: prod-us-east-1-vpc` in that top-level stack manifest** <-
- c) Change `name_template` to `"{{.vars.stage}}-{{.vars.region}}-vpc"` for the whole project
- d) Set `vars.stage: prod-us-east-1-vpc`, so that the template renders the old workspace name

> **Explanation:** The stack-level `name` overrides `name_template` for that one stack, so Atmos uses the existing
> workspace without a state migration; the docs keep `name_template` for new projects and reserve `name` for
> migrations, legacy stacks and acquisitions. Renaming and migrating state is the costly path the docs avoid,
> changing the template renames every stack, and the template would render `acme-ue1-prod-us-east-1-vpc`.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b,d    | 2 | a      | 3 | d      |
| 4 | c      | 5 | d      | 6 | a      |
| 7 | a      | 8 | d      | 9 | b      |
| 10 | c      | 11 | a      | 12 | c      |
| 13 | c      | 14 | a      | 15 | d      |
| 16 | c      | 17 | a,e    | 18 | c      |
| 19 | a      | 20 | d      | 21 | d      |
| 22 | b,d,f  | 23 | b      | 24 | a      |
| 25 | b      | 26 | b      | 27 | b      |
| 28 | d      | 29 | b,e    | 30 | c      |
| 31 | c      | 32 | b      | 33 | d      |
| 34 | d      | 35 | c      | 36 | a      |
| 37 | b      | 38 | d      | 39 | c      |
| 40 | a      | 41 | d      | 42 | d      |
| 43 | b      | 44 | b      | 45 | d      |
| 46 | a,c    | 47 | c      | 48 | a      |
| 49 | b      | 50 | d      | 51 | a      |
| 52 | a,d,e  | 53 | c      | 54 | b      |
| 55 | c      | 56 | b,d    | 57 | b      |
| 58 | a      | 59 | b,c,f  | 60 | a      |
| 61 | b      | 62 | c      | 63 | a      |
| 64 | a,d    | 65 | b      |
