# Atmos Certified Architect - Professional (ACAP-001) - Supplementary Questions (20 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as stack names that collapse through imports, import conditions and labels, `null` and
`!unset` across bases, derived component state and files, backend and provisioning precedence, dependency types,
vendor import order and migration findings, all under the `2026-12` edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.3 fixture: q0261 -->

The `stacks` section of the project's `atmos.yaml` is:

```yaml
stacks:
  base_path: stacks
  included_paths:
    - "orgs/**/*"
  excluded_paths:
    - "**/_defaults.yaml"
  name_template: "{{ .vars.tenant }}-{{ .vars.stage }}"
```

To give the tenant a friendly name, an engineer adds `name: acme-platform` to `orgs/acme/_defaults.yaml`. The
manifests `orgs/acme/dev.yaml` (`stage: dev`) and `orgs/acme/prod.yaml` (`stage: prod`) both import that file, and
each defines `vpc` with its own `cidr_block`. What happens?

- a) Nothing changes, as `name` is read from the top-level manifest only, so the stacks stay `acme-dev` and `acme-prod`
- **b) Both manifests become the stack `acme-platform`, and `validate stacks` flags the two different `vpc` definitions** <-
- c) Both manifests become the stack `acme-platform`, and `vpc` takes the `cidr_block` of `prod.yaml`, the last file read
- d) `atmos validate stacks` fails at once, because `name` is not allowed in a file matched by `excluded_paths`

> **Explanation:** Atmos reads the stack-level `name` after the imports are merged into the manifest, so a `name` in a
> shared `_defaults` file is inherited by every manifest that imports it, and both manifests resolve to the stack
> `acme-platform`. Because `vpc` has different configuration in the two top-level manifests, Atmos reports a duplicate
> component configuration rather than merging them in file order. An excluded file may still hold `name` without an
> error, so keep `name` in top-level manifests only.

---

### Question 2
<!-- objective: 3.7 fixture: q0262 -->

The project discovers native HCL manifests with the pattern `deploy/**/*.atmos.hcl`. A team writes this manifest:

```hcl
stack "dev" {
  vars { stage = "dev" }
  components {
    terraform {
      api {
        vars {
          team    = upper("core")
          labels  = atmos::append(["private"])
          raw     = atmos::literal("{{ keep }}")
          service = "svc-${atmos::literal("api")}"
        }
      }
    }
  }
}
```

`atmos validate stacks` fails to load the manifest. Which field causes the error?

- a) `team`, because pure HCL functions such as `upper` are not evaluated in stack manifests
- **b) `service`, because an Atmos call cannot be used inside a string interpolation** <-
- c) `raw`, because the `{{ keep }}` argument is rendered as a Go template while the manifest loads
- d) `labels`, because `atmos::append` takes a YAML sequence and rejects an HCL list

> **Explanation:** In native HCL an Atmos function is written `atmos::<name>` and must be an entire value, a whole list
> element or a whole object field, so it can be resolved during stack processing; inside `"svc-${...}"` it is an
> unknown function when the manifest loads. Pure functions such as `upper` do run at load time, `atmos::literal` keeps
> `{{ keep }}` as text, and functions that take a YAML sequence accept the matching HCL list.

---

### Question 3
<!-- objective: 2.4 fixture: q0263 -->

Two imported files set stack-wide labels:

```yaml
# catalog/base.yaml
metadata:
  labels:
    pci: false
    tier: gold
# mixins/canary.yaml (it also sets vars for the app component)
metadata:
  labels:
    canary: true
```

The top-level manifest `deploy/prod.yaml` is:

```yaml
import:
  - catalog/base
  - path: mixins/pci
    when: !cel labels.pci == true
  - path: mixins/gold
    when: !cel labels.tier == "gold"
  - path: mixins/canary
    when: !cel has(labels.canary) && labels.canary == true
vars:
  stage: prod
metadata:
  labels:
    pci: true
```

In `prod`, the `pci` and `gold` mixins are imported and the `canary` mixin is not. Which THREE statements explain this
result? (Select THREE)

- **a) The labels of `prod.yaml` take part in its own import conditions, even with `metadata` written after `import`** <-
- b) Import conditions run after every import is merged, so the order of the entries in the list does not matter
- **c) A label declared inside a file cannot satisfy the condition that decides whether that same file is imported** <-
- d) The `has()` function is not available in `!cel` import conditions, so the `canary` condition is always false
- **e) The `tier` label set by `catalog/base` is visible to the condition of the later `mixins/gold` entry** <-
- f) Labels set by an imported file win over the same labels set in the importing manifest's own `metadata`

> **Explanation:** Import conditions see the importing manifest's own stack-wide labels wherever `metadata` sits in the
> file, and those labels override imported ones, so `pci: true` selects the PCI mixin. Conditions run in declaration
> order, so the `tier` label from the earlier `catalog/base` import selects `mixins/gold`, while a file cannot switch
> itself on with a label it declares. `has()` is the documented guard for optional labels, entry order does matter,
> and imported labels do not win over the importing manifest.

---

### Question 4
<!-- objective: 4.4 fixture: q0264 -->

The stack `hub` defines `vpc`. The stack `dev` defines `app` with a templated cross-stack dependency:

```yaml
# deploy/dev.yaml
vars:
  stage: dev
  network_stage: hub
components:
  terraform:
    app:
      dependencies:
        components:
          - name: vpc
            stack: "{{ .vars.network_stage }}"
```

To speed up a CI job, an engineer adds `--process-templates=false` to both commands:

```bash
atmos describe dependents vpc -s hub --format json --process-templates=false
atmos list dependencies --process-templates=false
```

What does each command do?

- a) Both still report `app`, because dependency stack names are rendered even when templates are disabled
- b) Both fail with `dependency target not found`, naming the literal template text as the target stack
- c) `describe dependents` fails on the unrendered stack name, while `list dependencies` shows `app` with no edge
- **d) `describe dependents` prints an empty list, while `list dependencies` fails with `dependency target not found`** <-

> **Explanation:** With templates disabled, the `stack` of the dependency stays the literal `{{ .vars.network_stage }}`.
> `describe dependents` finds no dependent in `hub` and silently returns `[]`, while `list dependencies` builds the
> whole graph and fails because no stack has that literal name. Stack names in dependencies are not rendered on their
> own, and neither command keeps the edge, so templated cross-stack edges need templates enabled.

---

### Question 5
<!-- objective: 7.2 -->

The platform team wants engineers to run any patch release of Atmos 1.236, but to block 1.237.0 until it has been
reviewed. Which `version.constraint.require` value in `atmos.yaml` does that?

- a) `~>1.236`
- b) `>=1.236.0, <=1.237.0`
- **c) `~>1.236.0`** <-
- d) `1.236`

> **Explanation:** The pessimistic operator lets only the rightmost listed part grow, so `~>1.236.0` accepts 1.236.0
> and later 1.236.x releases but not 1.237.0. `~>1.236` accepts every release from 1.236.0 up to, but not including,
> 2.0.0, the range with `<=` includes 1.237.0 itself, and a bare `1.236` is an exact match for 1.236.0 that rejects
> the patch releases.

---

### Question 6
<!-- objective: 6.3 -->

`atmos.yaml` sets `ci.enabled: true`, and a GitHub Actions workflow runs `atmos describe affected` with no `--base`
flag on every `push` to `main`. A maintainer force-pushes `main`, replacing its last commit with three new commits that
touch different components. Which base does Atmos use for this run?

- a) The `before` SHA from the push event, so all three new commits are compared
- b) `git merge-base HEAD origin/main`, the fork point of the pushed commits
- c) The current tip of `origin/main`, so the run reports no affected components
- **d) `HEAD~1`, so only the changes of the last of the three commits are reported** <-

> **Explanation:** On a force-push the `before` commit from the event payload may no longer exist, so Atmos falls
> back to the parent of the checked-out commit (`HEAD~1`), and only the last commit's changes are reported; a wider
> comparison needs an explicit `--base`. The `before` SHA is the base for normal pushes only, the merge-base strategy
> belongs to open pull requests, and Atmos does not compare a push with the tip of the branch it just moved.

---

### Question 7
<!-- objective: 5.1 -->

Stacks set `source` on the `vpc` component. Workdir provisioning is not enabled and no TTL is set. The `dev` stack
pins `source.version: 1.450.0` and the `prod` stack pins `1.460.0`. `atmos terraform plan vpc -s dev` runs first and
downloads the code into `components/terraform/vpc`. Which code does a later `atmos terraform plan vpc -s prod` use?

- a) A separate copy of 1.460.0 that Atmos downloads into `components/terraform/vpc/1.460.0`
- b) A fresh download of 1.460.0 that replaces the dev copy, because the version differs
- **c) The 1.450.0 code in `components/terraform/vpc`, which is reused because the folder is not empty** <-
- d) None, because Atmos fails when two stacks pin different versions of one component

> **Explanation:** Without workdir provisioning, the source provisioner downloads into the shared component folder on
> first use and reuses it while it is non-empty, so `prod` runs against the 1.450.0 code. Version changes are detected
> only with `terraform.provision.workdir.enabled`, which gives each instance its own directory; otherwise
> `atmos terraform source pull vpc -s prod --force` refreshes the folder. No version-named folder is created, and
> different versions per stack are not an error.

---

### Question 8
<!-- objective: 1.1 fixture: q0268 -->

The `vpc` catalog has a defaults file, a region file and per-account overlays:

```yaml
# catalog/vpc/defaults.yaml sets nat_gateway_enabled and max_subnet_count for vpc
# catalog/vpc/euw1.yaml
import:
  - catalog/vpc/defaults
components:
  terraform:
    vpc:
      vars:
        availability_zones: [eu-west-1a, eu-west-1b]
# catalog/vpc/qa.yaml
components:
  terraform:
    vpc:
      vars:
        ipv4_primary_cidr_block: 10.30.0.0/18
```

The region mixin `mixins/region/eu-west-1` imports `catalog/vpc/euw1`. A new stack `orgs/acme/qa/eu-west-1.yaml`
imports only `catalog/vpc/qa` and sets the global vars `stage`, `environment` and `region`. What are the vars of `vpc`
in that stack?

- a) All of the defaults and zones too, because Atmos merges `catalog/vpc/defaults` under every `catalog/vpc/*` file
- b) None, because Atmos rejects a `vpc` that has no base component to inherit its defaults from
- **c) Only `ipv4_primary_cidr_block` from the overlay, plus the global vars that the stack itself sets** <-
- d) The defaults without the zones, because each catalog folder loads its `defaults.yaml` on its own

> **Explanation:** The per-account overlay does not import the defaults: they reach a stack only through the region
> mixin, which imports the region file, which imports the defaults. A stack that imports the overlay alone gets just the
> overlay's CIDR plus the global vars. Atmos never adds a folder's `defaults.yaml` by itself, and a component without
> a base is valid.

---

### Question 9
<!-- objective: 3.6 -->

The stack `plat-dev` defines the instance `vpc/blue` with `metadata.component: vpc`, next to a plain `vpc` instance.
Where does `atmos terraform plan vpc/blue -s plat-dev` write its varfile and planfile?

- **a) `plat-dev-blue.terraform.tfvars.json` and `plat-dev-blue.planfile` in `components/terraform/vpc`** <-
- b) `plat-dev-vpc-blue.terraform.tfvars.json` and `plat-dev-vpc-blue.planfile` in `components/terraform/vpc`
- c) `plat-dev-blue.terraform.tfvars.json` and `plat-dev-blue.planfile` in `components/terraform/vpc/blue`
- d) `plat-dev-vpc.terraform.tfvars.json` and `plat-dev-vpc.planfile`, the files of plain `vpc`

> **Explanation:** Atmos runs Terraform in the folder named by `metadata.component`, so both files go to
> `components/terraform/vpc`, and it names them from the stack and the last segment of the instance name. The full
> instance name appears in the workspace (`plat-dev-vpc-blue`), not in these file names. There is no per-instance
> subfolder, and the instance does not share the files of the plain `vpc` instance.

---

### Question 10
<!-- objective: 4.3 fixture: q0270 -->

The stack `dev` defines components of two types:

```yaml
components:
  terraform:
    net:
      vars:
        cidr_block: 10.0.0.0/16
  helmfile:
    net:
      vars:
        replicas: 2
    ingress:
      dependencies:
        components:
          - name: net
```

Which component does `ingress` depend on?

- **a) The Helmfile `net`, as `kind` defaults to the type of the declaring component** <-
- b) The Terraform `net`, as `kind` defaults to `terraform` for every dependency
- c) Both `net` components, as a dependency without `kind` matches every type
- d) Neither, as Atmos rejects the entry as ambiguous until `kind` is set

> **Explanation:** When `kind` is omitted, a component dependency binds to the type of the component that declares it,
> so the Helmfile `ingress` depends on the Helmfile `net` and the Terraform `net` has no dependents. To depend on the
> Terraform `net`, the entry needs `kind: terraform`. The default is not always `terraform`, one entry never matches
> several types, and the entry is not rejected.

---

### Question 11
<!-- objective: 2.1 fixture: q0271 -->

A catalog defines two traits, and the `prod` stack combines them:

```yaml
# stacks/catalog/api.yaml
components:
  terraform:
    svc/debug:
      metadata: {type: abstract}
      vars: {log_level: debug, sampling_rate: 0.5, memory: 512}
    svc/quiet:
      metadata: {type: abstract}
      vars:
        log_level: null
        sampling_rate: !unset
```

```yaml
# stacks/deploy/prod.yaml (imports catalog/api, sets vars.stage: prod)
components:
  terraform:
    api:
      metadata: {component: service, inherits: [svc/debug, svc/quiet]}
```

Besides `stage`, which vars does `atmos describe component api -s prod` show?

- a) `log_level: debug`, `sampling_rate: 0.5` and `memory: 512`, because a later base cannot remove earlier values
- b) Only `memory: 512`, as `null` and `!unset` both delete a key
- **c) `log_level: null` and `memory: 512`, while the `sampling_rate` key is gone entirely** <-
- d) `log_level: null`, `sampling_rate: 0.5` and `memory: 512`, because `!unset` works only in the component's own vars

> **Explanation:** Bases are merged in the order of `metadata.inherits`, so `svc/quiet` is applied after `svc/debug`.
> A `null` is a real value that replaces `debug` and keeps the key, `!unset` removes `sampling_rate` from the merged
> result, and `memory` survives untouched; with the order reversed, `svc/debug` would restore both values. A later
> base can remove earlier values, `null` does not delete a key, and `!unset` also works inside a base component.

---

### Question 12
<!-- objective: 3.1 fixture: q0272 -->

The stack `prod` defines `vpc` and sets an `s3` backend at the stack level:

```yaml
# deploy/prod.yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-prod-tfstate
```

`deploy/sandbox.yaml` has the same block with `bucket: acme-sandbox-tfstate`. A developer adds a component `bucket`
to `sandbox` with `backend_type: gcs` and no `backend` section of its own. Nothing in `prod.yaml` changes. What
does `atmos describe component vpc -s prod` do now?

- a) It succeeds, because Atmos resolves backends only for the stack that is being described
- b) It succeeds, and `bucket` gets an empty backend configuration with a warning
- **c) It fails with a `backend_type` mismatch error that names `bucket` in `deploy/sandbox`** <-
- d) It succeeds, and `bucket` falls back to the `s3` settings that it inherits from the stack

> **Explanation:** Atmos checks during stack processing that the resolved `backend_type` matches a key under the merged
> `backend` map. `gcs` matches nothing (only `s3` is configured), so the error stops processing for every stack, and
> the hint names the component and the manifest at fault. The check is not limited to the described stack, the
> backend is not left empty with a warning, and Atmos does not fall back to another backend type.

---

### Question 13
<!-- objective: 1.2 fixture: q0273 -->

An Organizational Hierarchy repository names its stacks `{{ .vars.tenant }}-{{ .vars.stage }}-{{ .vars.layer }}`.
Each stage folder has a `_defaults.yaml` that sets `tenant: acme` and the stage, plus layer files that set
`vars.layer`, such as `orgs/acme/dev/network.yaml` (defines `vpc`) and `orgs/acme/dev/data.yaml` (defines `rds`). For
shorter names, the team changes the template to:

```yaml
name_template: "{{ .vars.tenant }}-{{ .vars.stage }}"
```

Which TWO statements are true after the change? (Select TWO)

- **a) `vpc` and `rds` are both addressed with `-s acme-dev`, as the layer files of a stage form one stack** <-
- b) Each layer file stays a separate stack, because every top-level manifest is its own stack
- **c) It is safe only while no component is defined differently in two layer files of one stage** <-
- d) A component defined in two layer files is deep-merged in file order, so an overlap is harmless
- e) Atmos appends the layer file name to the stack name when two files render the same name

> **Explanation:** Without `layer` in the template, every layer file of a stage renders the same name, so the layer
> files of `dev` form the single stack `acme-dev`, and `vpc` and `rds` are both addressed there. The docs offer the
> shorter names only when each layer file defines different components, because a component defined differently in two
> top-level manifests of one stack fails validation instead of being merged. The files do not stay separate stacks, and
> Atmos never adds a file name to a stack name.

---

### Question 14
<!-- objective: 6.1 fixture: q0274 -->

`atmos.yaml` defines the identities `dev-reader` and `prod-deployer`, and neither is a default. The `worker` container
must run as `prod-deployer` by default, so the stack manifest `deploy/prod.yaml` sets it twice:

```yaml
vars:
  stage: prod
auth:
  identities:
    prod-deployer: {default: true}
container:
  auth:
    identities:
      prod-deployer: {default: true}
components:
  container:
    worker:
      image: registry.example.com/worker:1.4.0
```

What does this give `worker`?

- **a) No default identity; set it in `worker`'s own `auth` or in a base that `worker` inherits** <-
- b) `prod-deployer`, because top-level `auth` is merged into every component of the stack
- c) `prod-deployer`, because the `container:` section applies its `auth` to every container component
- d) An error, because the same default is declared at two levels of one stack

> **Explanation:** Top-level and component-type-level `auth` reach the built-in types such as Terraform and Helmfile,
> but `container` and `emulator` components do not receive stack-level `auth`, so neither block gives `worker` a
> default. The docs route it through the component's own `auth` or a base component inherited with
> `metadata.inherits`. Validation passes: the blocks are accepted, they just do not apply to containers.

---

### Question 15
<!-- objective: 7.3 -->

A stack manifest still uses the legacy dependency list, and no `dns` component exists anywhere in the stack:

```yaml
components:
  terraform:
    vpc:
      vars: { cidr_block: 10.6.0.0/16 }
    app:
      settings:
        depends_on:
          - component: vpc
          - component: dns
```

Which TWO statements describe what `atmos doctor` reports for this project? (Select TWO)

- **a) A plain `atmos doctor` run reports the legacy list as a fixable deprecation and exits 0** <-
- b) `atmos doctor --fix` drops the `dns` entry, because the migration keeps only targets that exist
- **c) `atmos doctor --fix --dry-run` reports that `app` requires a missing `dns`, and exits 1** <-
- d) `atmos doctor --fix` writes `required: false` for `dns`, to keep the legacy optional behavior
- e) `atmos doctor --dry-run` alone shows the proposed configuration and exits 0 without writing files

> **Explanation:** The repair moves `settings.depends_on` to `dependencies.components` and adopts required-dependency
> semantics, so a plain run shows only the fixable deprecation warning and exits 0, while `--fix --dry-run` validates
> the proposed configuration, reports the missing `dns` as an error and exits 1 without changing files. The migration
> neither drops entries nor makes them optional, and `--dry-run` without `--fix` is an invocation error.

---

### Question 16
<!-- objective: 5.2 fixture: q0276 -->

A project splits its vendor manifest into imports (the `source` and `targets` of each entry are omitted):

```yaml
# vendor.yaml
spec:
  imports:
    - vendor/observability
    - vendor/storage
  sources:
    - component: dns
# vendor/observability.yaml
spec:
  imports:
    - vendor/caching
  sources:
    - component: alarm
```

`vendor/caching.yaml` declares only the source `cache`, and `vendor/storage.yaml` declares only the source `bucket`.

In which order does `atmos vendor pull` process the sources?

- **a) `cache`, `alarm`, `bucket`, `dns`** <-
- b) `dns`, `alarm`, `cache`, `bucket`
- c) `alarm`, `cache`, `bucket`, `dns`
- d) `dns`, `alarm`, `bucket`, `cache`

> **Explanation:** Atmos processes imports depth-first: the sources of a nested import come before the sources of the
> manifest that imports it, and the root manifest's own sources come last. `caching` is processed inside
> `observability`, so the order is `cache`, `alarm`, then `bucket`, then `dns`. The root sources do not come first, and
> an importing manifest's sources never come before those of its own imports.

---

### Question 17
<!-- objective: 2.5 fixture: q0277 -->

The catalog file `catalog/cache.yaml` defines a file-level local and an abstract base:

```yaml
locals:
  version: "7.1"
components:
  terraform:
    cache/base:
      metadata:
        type: abstract
      locals:
        engine: redis
        engine_version: "{{ .locals.version }}"
```

The stack manifest `deploy/prod.yaml` imports `catalog/cache` and defines:

```yaml
components:
  terraform:
    sessions:
      metadata:
        component: cache
        inherits: [cache/base]
      vars:
        cluster_name: "sessions-{{ .locals.engine }}-{{ .locals.engine_version }}"
        family: "redis{{ .locals.version }}"
```

What do `cluster_name` and `family` resolve to for `sessions` in `prod`?

- a) An error, because locals stay in their own file and `prod.yaml` declares no locals at all
- **b) `sessions-redis-7.1` for `cluster_name`, and `redis<no value>` for `family`** <-
- c) `sessions-redis-7.1` and `redis7.1`, because importing a file also brings in its locals
- d) `sessions-redis-<no value>` and `redis<no value>`, because the base's locals are resolved in `prod.yaml`

> **Explanation:** Component-level locals are inherited through `metadata.inherits` even when the base is defined in an
> imported file, and the base's locals are resolved in the file that defines them, so `engine_version` is `7.1`. The
> catalog's file-level `version` does not cross the import, so `family` renders `<no value>`. Inheriting a base does
> not fail on file scoping, importing a file does not import its file-level locals, and the base's locals are not
> re-evaluated in the stack file.

---

### Question 18
<!-- objective: 4.1 fixture: q0278 -->

The stack `dev` uses a `local` backend. It defines `net`, an instance `ghost` with `metadata.component: net`, and a
consumer:

```yaml
app:
  vars:
    subnet_id: !terraform.state ghost .subnet_id
```

The `net` folder holds two state files: `terraform.tfstate.d/dev/terraform.tfstate` with `subnet_id` =
`subnet-0aaa1111`, and `terraform.tfstate.d/dev-ghost/terraform.tfstate` with `subnet_id` = `subnet-0bbb2222`. What does
`atmos describe component app -s dev` show for `subnet_id`?

- a) `subnet-0aaa1111`, because `ghost` shares the Terraform folder and state of `net`
- b) An error, because `!terraform.state` reads only components that have their own folder
- c) `subnet-0aaa1111`, because the local backend ignores workspaces for derived components
- **d) `subnet-0bbb2222`, read from the `dev-ghost` workspace state in the `net` folder** <-

> **Explanation:** `!terraform.state` resolves the full context of the named instance, including its workspace, which
> for `ghost` is `dev-ghost`. With a local backend Atmos reads `terraform.tfstate.d/<workspace>/terraform.tfstate` in
> the folder named by `metadata.component`, so it returns the value of `ghost`, not of `net`. Sharing a folder does not
> mean sharing state, and derived instances are valid targets.

---

### Question 19
<!-- objective: 3.2 fixture: q0279 -->

A catalog base enables backend provisioning:

```yaml
# catalog/vpc.yaml
components:
  terraform:
    vpc/defaults:
      metadata:
        type: abstract
      provision:
        backend:
          enabled: true
```

The `staging` stack opts out for the whole environment:

```yaml
# deploy/staging.yaml
import: [catalog/vpc]
terraform:
  provision:
    backend:
      enabled: false
components:
  terraform:
    vpc:
      metadata:
        inherits: [vpc/defaults]
```

Is backend provisioning enabled for `vpc` in `staging`?

- a) No, because the stack-level `terraform.provision` is applied after the base component
- **b) Yes, because an inherited base component ranks above the component-type defaults** <-
- c) No, because `provision` is not passed down through `metadata.inherits`
- d) No, because Atmos rejects the stack when `provision.backend.enabled` has two values

> **Explanation:** Component-type defaults such as `terraform.provision` rank below base components, so the base's
> `enabled: true` wins for `vpc`, while components without such a base, such as a plain `dns`, stay disabled. To opt
> `vpc` out, set `enabled: false` on the component itself. `provision` is inherited like other sections, and different
> values at different levels are merged, not rejected.

---

### Question 20
<!-- objective: 1.3 fixture: q0280 -->

An organization's hierarchy uses a custom variable, `account`, between `tenant` and `stage`. Instead of a name
template, an engineer configures:

```yaml
stacks:
  base_path: stacks
  included_paths:
    - "deploy/**/*"
  name_pattern: "{tenant}-{account}-{stage}"
```

`deploy/core/prod-gbl.yaml` and `deploy/core/prod-ue2.yaml` both set `tenant: core` and `stage: prod`, set `account` to
`prod-gbl` and `prod-ue2`, and each defines `vpc` with its own `cidr_block`. What happens?

- a) The stacks are `core-prod-gbl-prod` and `core-prod-ue2-prod`, as pattern tokens can name any var
- b) Atmos refuses to start, because `{account}` is not one of the tokens that a pattern supports
- c) The token is kept as literal text, so both files become the stack `core-{account}-prod`
- **d) `{account}` is skipped, so both files become the stack `core-prod` and their `vpc` collides** <-

> **Explanation:** A name pattern knows only `{namespace}`, `{tenant}`, `{environment}` and `{stage}`, and Atmos
> silently skips any other token, so both manifests resolve to `core-prod` and the two different `vpc` definitions fail
> validation as a duplicate. Custom hierarchy variables need `name_template`, such as
> `"{{ .vars.tenant }}-{{ .vars.account }}-{{ .vars.stage }}"`. The pattern does not read arbitrary vars, an unknown
> token is not a startup error, and it is not kept as literal text.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b      | 2 | b      | 3 | a,c,e  |
| 4 | d      | 5 | c      | 6 | d      |
| 7 | c      | 8 | c      | 9 | a      |
| 10 | a     | 11 | c     | 12 | c     |
| 13 | a,c   | 14 | a     | 15 | a,c   |
| 16 | a     | 17 | b     | 18 | d     |
| 19 | b     | 20 | d     |    |       |
