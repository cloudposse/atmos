# Atmos Certified Architect - Professional (ACAP-001) - Practice Exam 1 - Full Exam Simulation (65 Questions)

## Exam Information

- **Time Limit:** 150 minutes
- **Passing Score:** 750/1000
- **Question Count:** 65
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.2 fixture: q0001 -->

The stack name template is `{{.vars.tenant}}-{{.vars.stage}}-{{.vars.layer}}`, and `stacks/orgs/acme/plat/dev/_defaults.yaml`
sets `tenant: plat` and `stage: dev`. Two layer files in that folder both import the same `rds` catalog defaults:

```yaml
# stacks/orgs/acme/plat/dev/data.yaml
import:
  - orgs/acme/plat/dev/_defaults
  - catalog/rds/defaults
vars:
  layer: data
components:
  terraform:
    rds:
      vars:
        instance_class: db.t3.small
```

`reporting.yaml` has the same imports, sets `layer: reporting` and does not touch `rds`. What does Atmos build from
these two files?

- a) One `rds` deployment in a `plat-dev` stack, with `db.t3.small` merged from `data.yaml`
- b) A validation error, because `rds` is defined in two manifests of one stage folder
- c) One `rds` deployment, with whichever layer file Atmos loads last setting `instance_class`
- **d) Two deployments, in `plat-dev-data` and `plat-dev-reporting`, each with its own workspace** <-

> **Explanation:** Because the layer is part of the name template, each layer file is its own top-level stack, so
> `rds` becomes two independent deployments with different settings and the workspaces `plat-dev-data` and
> `plat-dev-reporting`. There is no shared `plat-dev` stack to merge into, defining one component in two different
> stacks is not a duplication error, and load order does not matter because the two files never merge together.

---

### Question 2
<!-- objective: 3.6 -->

An engineer runs `atmos terraform clean vpc -s dev --force` with no other flags. The `vpc` component is also deployed
to `staging` and `prod`, and in this sandbox every stack keeps local state. Which THREE does the command delete?
(Select THREE)

- a) The varfile Atmos generated for the `staging` stack
- **b) The `.terraform` folder in the component folder** <-
- **c) The varfile and planfile Atmos generated for `dev`** <-
- d) The local state under `terraform.tfstate.d/` for `prod`
- e) The shared provider plugin cache under `~/.cache/atmos`
- **f) The `.terraform.lock.hcl` file in the component folder** <-

> **Explanation:** With a component and a stack, clean removes the component's `.terraform` folder, the lock file
> (unless `--skip-lock-file` is passed), the varfile and planfile of that one stack, and that stack's local state
> under `terraform.tfstate.d/`. The varfiles and local state of the other stacks stay in place, and the shared plugin
> cache is cleaned only with `--cache`.

---

### Question 3
<!-- objective: 4.2 -->

The `vpc` component publishes its outputs to the store `ssm/prod` with a `kind: store` hook. A DNS zone ID is
written to the same store by an external system under the literal key `/shared/dns/zone-id`. The `eks` component
needs both values. Which pair of functions should it use?

- a) `!store` for both, passing `/shared/dns/zone-id` as the component argument
- b) `!store.get` for the VPC ID, and `!store` for the zone ID
- **c) `!store` for the VPC ID, and `!store.get` for the zone ID** <-
- d) `!store.get` for both, reading the VPC ID from the bare output key `vpc_id`

> **Explanation:** A store hook writes each output under the `prefix/stack/component/key` layout, which is exactly the
> key `!store` builds from its store, stack, component and key arguments. `!store.get` uses the key as given, which
> fits a value an external system wrote. Swapping the two breaks both lookups, a literal key is not a component name,
> and hook-written keys are not bare output names.

---

### Question 4
<!-- objective: 2.5 fixture: q0004 -->

The shell running Atmos has `LOG_FORMAT=text` set. The `dev` stack manifest contains:

```yaml
vars:
  stage: dev
env:
  LOG_FORMAT: json
locals:
  log_format: "{{ .env.LOG_FORMAT }}"
components:
  terraform:
    api:
      vars:
        log_format: "{{ .locals.log_format }}"
```

What does `atmos describe component api -s dev` show for `log_format`?

- **a) `json`, from the `env` section of the same manifest** <-
- b) `text`, from the operating-system environment of the shell
- c) An empty string, because `.env` is not available to locals
- d) An error, because locals cannot reference the `env` section

> **Explanation:** Inside locals, `.env` reads the `env` section defined in the same manifest, not the process
> environment, so the local resolves to `json`. To read an operating-system variable, a local would use the `!env`
> function instead. Locals can read `settings`, `vars` and `env` from their own file, so neither the empty value nor
> the error happens.

---

### Question 5
<!-- objective: 7.1 -->

A company adopts Atmos on an existing repository whose root modules live in `infra/tf/<name>`. The stacks will call
the networking component `vpc`, but its folder is `infra/tf/network-core`. Following the native Terraform migration
guide, what should the team do?

- **a) Point `components.terraform.base_path` at `infra/tf` and set `metadata.component: network-core` for `vpc`** <-
- b) Move every root module into `components/terraform`, because Atmos discovers only that folder
- c) Vendor the modules into `components/terraform` with a local `vendor.yaml`, then delete the originals
- d) Rename the `network-core` folder to `vpc`, because a stack component name must match its folder

> **Explanation:** The guide keeps root modules where they are, points `components.terraform.base_path` at their
> directory, and uses `metadata.component` where a stack component name differs from the module path. Consolidating
> into `components/terraform` is optional, so neither moving nor vendoring the modules is a prerequisite, and the
> component name does not have to match the folder name.

---

### Question 6
<!-- objective: 6.1 fixture: q0006 -->

`atmos.yaml` defines two `aws/permission-set` identities, `staging-deployer` (with `default: true`) and
`prod-deployer`. The `prod` stack manifest adds this at the top level, while the `staging` manifest has no `auth`:

```yaml
auth:
  identities:
    prod-deployer:
      default: true
```

Which default identity do the Terraform components of each stack use?

- a) `prod-deployer` in both stacks, because stack-level `auth` replaces the global default
- b) `staging-deployer` in both stacks, because the `atmos.yaml` default outranks stack manifests
- **c) `prod-deployer` in `prod`, and `staging-deployer` in `staging`** <-
- d) A conflict in `prod` between two defaults, so Atmos prompts or fails there

> **Explanation:** Top-level stack `auth` is merged into every component of that stack and supersedes the
> `atmos.yaml` default there, while stacks without it keep the global default. This lets one run span stacks in
> different accounts. The setting is scoped to its stack rather than global, it outranks the `atmos.yaml` default,
> and the two defaults are at different levels, so they do not conflict.

---

### Question 7
<!-- objective: 5.1 -->

A team adopts folder-based versioning (`components/terraform/vpc/v1`, `vpc/v2`), and each stack selects a folder with
`metadata.component`. Which TWO are costs of this pattern that the docs call out? (Select TWO)

- a) Each environment must move to a new folder at the same time as the others
- **b) Security fixes must be applied to every version folder still in use** <-
- c) Atmos refuses to keep more than two version folders of one component
- d) Rolling back to an older folder needs a fresh vendor pull of that version
- **e) Git history shows when a version merged, not which version runs where** <-

> **Explanation:** Duplicated version folders mean bug and security fixes must be applied to each live version, and
> Git records when code merged rather than which version is deployed in each environment. Environments switch folders
> at their own pace, Atmos sets no limit on version folders, and rollback is switching `metadata.component` back to
> the old folder, which is still in the repository.

---

### Question 8
<!-- objective: 1.6 -->

A `buckets` root module reads `buckets.yaml` with `yamldecode` and creates 140 S3 buckets with `for_each`. Plans are
slow, and one bad edit can touch every bucket. What do the Atmos component best practices recommend?

- a) Split `buckets.yaml` into one file per team, still read by the same module
- b) Move the bucket list from the file into a stack variable so Atmos tracks it
- **c) Make the module manage one bucket and declare one component instance per bucket** <-
- d) Keep the module, and run `-target` per bucket from a CI matrix to narrow each plan

> **Explanation:** A factory inside a component builds a massive state with a wide blast radius, so the docs make the
> stack configuration the factory and the component the product, with one instance per bucket. Splitting the file or
> moving the list into a variable keeps one large state, and per-resource targeting works around the design instead of
> fixing it. A moderate `for_each` over a small group of resources is still acceptable.

---

### Question 9
<!-- objective: 3.2 -->

Security requires the Terraform state bucket to use a customer-managed KMS key, a lifecycle rule for old versions, and
cross-region replication. The platform team wants `provision.backend` to bootstrap the bucket. What is the documented
way to meet these requirements?

- a) Add `kms_key_id`, `lifecycle` and `replication` keys under `provision.backend`
- b) Set `provision.backend.s3.encryption: kms` to switch the provisioner off AES-256
- c) Enable `provision.backend` with `dynamodb_table` so it creates the full backend stack
- **d) Manage those features in Terraform, by importing the bucket or using tfstate-backend** <-

> **Explanation:** The S3 provisioner applies fixed settings (versioning, AES-256 with AWS-managed keys, all public
> access blocks and Atmos tags, native S3 locking) and offers no options for KMS keys, lifecycle rules or replication.
> The docs point to importing the bucket into Terraform or using the `terraform-aws-tfstate-backend` module for those.
> There are no KMS, lifecycle or replication keys to add, and the provisioner never creates a DynamoDB table.

---

### Question 10
<!-- objective: 2.2 fixture: q0010 -->

`atmos.yaml` sets `stacks.inherit.metadata: false`. A catalog defines `vpc/base` as an abstract component with
`metadata.component: vpc` and `vars.nat_gateway_count: 2`. The `dev` stack defines:

```yaml
components:
  terraform:
    vpc-east:
      metadata:
        inherits:
          - vpc/base
```

Which Terraform folder does `vpc-east` run, and what is its `nat_gateway_count`?

- a) Folder `vpc`, with `nat_gateway_count` 2 inherited from the base
- b) Folder `vpc-east`, with no `nat_gateway_count`, since inheritance is off
- c) Folder `vpc`, with no `nat_gateway_count`, since only metadata is inherited
- **d) Folder `vpc-east`, and `nat_gateway_count` is still 2** <-

> **Explanation:** With metadata inheritance turned off, `vpc-east` does not receive `metadata.component` from its
> base, so it resolves to a folder named after itself. The setting affects only `metadata`, so `vars` such as
> `nat_gateway_count` are still inherited. With the default (`true`), the component would have run the `vpc` folder.

---

### Question 11
<!-- objective: 4.2 -->

The store `gha` has `kind: github/actions` and no prefix. Store hooks in the `dev` and `prod` stacks both write the key
`db_password`. Which statement about this design is correct?

- a) Atmos keeps one secret per stack and component, such as `DEV_RDS_DB_PASSWORD`
- **b) Both stacks write the same repository secret, `DB_PASSWORD`, and overwrite each other** <-
- c) A laptop with `GITHUB_TOKEN` set can read the value back through the GitHub API
- d) A runner can read the value even when the job does not map the secret into `env`

> **Explanation:** GitHub Actions secret names are flat and repository-wide: a key is uppercased (with an optional
> prefix), so the same key from any stack or component is the same secret. The API never returns secret values, so
> reads work only inside a runner, and only when the job maps the secret into `env` under that uppercased name.
> Atmos does not add stack or component names to the secret.

---

### Question 12
<!-- objective: 3.7 fixture: q0012 -->

`stacks.included_paths` is `["deploy/**/*"]`. A team adds the native HCL manifest `stacks/deploy/prod.atmos.hcl`,
but `atmos list stacks` still shows only the YAML stack `dev`. What fixes it?

- a) Rename the file to `prod.hcl`, the suffix Atmos detects as an HCL manifest
- b) Replace the existing pattern with one that matches only `*.atmos.hcl` files
- c) Move the file to `stacks/hcl/`, the folder Atmos scans for HCL manifests
- **d) Keep the existing pattern, and add a second pattern ending in `*.atmos.hcl`** <-

> **Explanation:** Native HCL manifests use the `*.atmos.hcl` suffix and are found only through an explicit
> `included_paths` pattern for that suffix, so the YAML pattern stays and the HCL pattern is added. Replacing the YAML
> pattern would drop the YAML stacks, a plain `.hcl` file is not loaded, and there is no special HCL folder.

---

### Question 13
<!-- objective: 1.6 -->

Why do the Atmos component best practices recommend keeping each component's state separate per region?

- a) A backend bucket can only hold state for resources in its own region
- b) Atmos derives the workspace from the region, so mixed regions fail to plan
- c) Terraform cannot configure providers for more than one region per module
- **d) So a regional outage does not block managing other regions** <-

> **Explanation:** The recommendation is about disaster recovery: if one region's state is unavailable, you can still
> manage infrastructure in the others. A backend can store state for any region's resources, the default workspace
> comes from the stack name, and Terraform supports several regions through provider aliases.

---

### Question 14
<!-- objective: 7.4 -->

A CI job sets `ATMOS_DIAGNOSTICS_ENABLED=true` to capture execution events for a failing `terraform plan`, but no JSONL
file appears anywhere. `atmos.yaml` has no `diagnostics` section. What is missing?

- **a) `ATMOS_DIAGNOSTICS_FILE`, because an empty path disables capture** <-
- b) `ATMOS_DIAGNOSTICS_INCLUDE_OUTPUT=true`, without which no events are written
- c) `--logs-level=Debug`, because diagnostic events are emitted only at debug level
- d) Nothing; events go to `.atmos/diagnostics.jsonl` in the home folder by default

> **Explanation:** Capture needs both `enabled` and a non-empty `file` (or the two environment variables), and the
> file defaults to empty, which disables capture even when enabled is true. Including subprocess output is optional,
> diagnostics do not depend on the log level, and there is no default file location.

---

### Question 15
<!-- objective: 6.4 -->

The `eks` component needs the `vpc_id` output of `vpc`. An Argo CD plugin that runs outside Atmos needs the same value.
Which design follows the docs?

- a) Publish `vpc_id` to a store with a hook, and have both consumers read the store
- **b) `eks` reads `!terraform.state`, and a `kind: store` hook publishes for Argo CD** <-
- c) Both read the value with `!terraform.output`, run by Argo CD through Atmos
- d) `eks` reads the store with `!store`, and Argo CD reads the Terraform state file

> **Explanation:** For a Terraform consumer, the docs prefer `!terraform.state`: it needs no store configuration,
> avoids store latency and cannot fall out of step with state. Stores are for consumers outside Terraform, so the
> producer publishes explicitly with a store hook. Routing the Terraform consumer through a store adds latency and
> drift risk, and asking an external tool to run Atmos or read raw state couples it to the Terraform internals.

---

### Question 16
<!-- objective: 5.2 fixture: q0016 -->

A vendor manifest has this source:

```yaml
- component: vpc
  source: "sources/vpc"
  version: "1.323.4"
  targets:
    - "components/terraform/{{ .Component }}/{{ (slice (splitList \".\" .Version) 0 2) | join \".\" }}"
```

The team vendors `1.323.4`, later bumps `version` to `1.323.7`, and then to `1.324.0`. Where do the three versions
land under `components/terraform`?

- **a) `vpc/1.323`, `vpc/1.323` again, then `vpc/1.324`** <-
- b) `vpc/1.323.4`, `vpc/1.323.7`, then `vpc/1.324.0`
- c) `vpc/1`, `vpc/1` again, then `vpc/1` again
- d) `vpc/1.323`, `vpc/1.323.7`, then `vpc/1.324`

> **Explanation:** Targets accept Go templates with Sprig functions, and this one keeps the first two parts of the
> version, so patch releases reuse one folder and a minor bump creates a new one. Keeping the full version would need
> plain `{{ .Version }}`, and slicing to one part would give a major-only folder.

---

### Question 17
<!-- objective: 2.3 fixture: q0017 -->

The catalog `catalog/vpc.yaml` defines the abstract `vpc/base` with `vars.flow_logs_enabled: false`, and a real `vpc`
that inherits it. Two stacks import the catalog:

```yaml
# deploy/staging.yaml
import: [catalog/vpc]
vars:
  stage: staging
  flow_logs_enabled: true
```

```yaml
# deploy/prod.yaml
import: [catalog/vpc]
vars:
  stage: prod
terraform:
  overrides:
    vars:
      flow_logs_enabled: true
```

What is `flow_logs_enabled` for `vpc` in each stack?

- a) `true` in both stacks, because stack-level values beat catalog values
- b) `false` in both stacks, because inherited base values beat stack-level values
- **c) `false` in `staging`, and `true` in `prod`** <-
- d) `true` in `staging`, and `false` in `prod`

> **Explanation:** Global `vars` have lower priority than the vars inherited from a base component, so the base value
> wins in `staging`. `overrides.vars` has the highest priority of all, above inherited and component vars, so `prod`
> gets `true`. Stack-level global vars do not always win, and inherited values do not beat overrides.

---

### Question 18
<!-- objective: 4.1 fixture: q0018 -->

A brownfield network is not managed by Atmos. The `prod` stack contains:

```yaml
components:
  terraform:
    legacy-network:
      remote_state_backend_type: static
      remote_state_backend:
        static:
          vpc_id: vpc-0a1b2c3d
          subnets: [subnet-111, subnet-222]
    eks:
      vars:
        vpc_id: !terraform.state legacy-network vpc_id
        first_subnet: !terraform.output legacy-network .subnets[0]
```

What does `atmos describe component eks -s prod` show for the two variables?

- **a) `vpc-0a1b2c3d` and `subnet-111`, both read from the static map** <-
- b) `vpc-0a1b2c3d`, while `!terraform.output` fails because Terraform must run
- c) Both fail, because `legacy-network` has no backend configured to read
- d) Both resolve to null, because `legacy-network` was never applied

> **Explanation:** With `remote_state_backend_type: static`, both `!terraform.state` and `!terraform.output` return
> values from the `remote_state_backend.static` map, including YQ paths such as `.subnets[0]`. No backend, state file
> or Terraform run is involved, which is why this is the documented way to feed values from unmanaged infrastructure.

---

### Question 19
<!-- objective: 1.4 -->

Which situation do the docs give as a good fit for fully inline component configuration, defined in the stack
manifest with no catalog imports?

- **a) A component that exists in only one stack, such as a bastion host used only in `dev`** <-
- b) A `vpc` deployed with nearly identical settings to `dev`, `staging` and `prod`
- c) Twenty accounts that should share the same `eks` defaults and versions
- d) A component whose Kubernetes version is upgraded one cluster at a time

> **Explanation:** Inline configuration suits a very simple structure, testing, or a component that exists in only
> one stack. Once the same component appears in several stacks, the definitions repeat and are not DRY, so shared
> defaults belong in a catalog, and per-cluster upgrades are handled with partial configuration and version mixins.

---

### Question 20
<!-- objective: 3.3 -->

For which TWO naming needs is `metadata.terraform_workspace_template` the documented choice over
`terraform_workspace_pattern` and `terraform_workspace`? (Select TWO)

- a) Joining the `{tenant}` and `{stage}` tokens with a dash
- **b) Upper-casing a suffix taken from a stack variable** <-
- c) Keeping one fixed name, `legacy-prod`, from before Atmos
- **d) Choosing the name with a condition on the stage** <-
- e) Using the stack name, as Atmos does by default

> **Explanation:** The template takes Go templates with Sprig, Gomplate and Atmos functions, which is what case
> changes and conditional logic need. Plain token replacement fits `terraform_workspace_pattern`, one fixed name fits
> `terraform_workspace`, and the stack-name default needs no setting at all.

---

### Question 21
<!-- objective: 7.1 -->

A root module that ran on plain Terraform workspaces has `count = terraform.workspace == "prod" ? 1 : 0` on a
monitoring instance, and picks `instance_type` from the workspace name in `locals`. What does the Atmos workspace
migration guide tell you to do with this logic?

- a) Leave the code as is, since Atmos sets `terraform.workspace` to the stage
- b) Move the conditions into a `metadata.terraform_workspace_template` expression
- **c) Turn each check into an input variable whose value each stack sets in `vars`** <-
- d) Read the workspace in each stack with `!env TF_WORKSPACE` and pass it as a variable

> **Explanation:** The guide converts workspace conditionals into input variables, with each environment's values in
> its stack `vars`, and its checklist starts by auditing every `terraform.workspace` reference. Atmos does not set the
> workspace to the stage, a workspace template only names the workspace, and reading the workspace from the
> environment keeps the hidden coupling the migration removes.

---

### Question 22
<!-- objective: 3.4 -->

A stack sets `providers.aws` to a list with a default block and a block with `alias: uswest2`. The root module only
declares `provider "aws" {}`, and one resource sets `provider = aws.uswest2`. Terraform fails because the aliased
provider is not declared. What fixes it?

- a) Write the providers as a map keyed by alias, not a list
- b) Move the aliased block into `terraform.providers` so it reaches every component
- **c) Declare `provider "aws" { alias = "uswest2" }` in the root module** <-
- d) Run `atmos terraform generate files` before `plan` to write the aliased provider

> **Explanation:** The generated `providers_override.tf.json` uses Terraform override-file semantics, so it can only
> change providers the module already declares. The module must declare every provider configuration it uses,
> aliases included. A different shape, scope or generation step still produces an override with nothing to override.

---

### Question 23
<!-- objective: 1.5 fixture: q0023 -->

Resources are named `{namespace}-{tenant}-{environment}-{stage}-{name}`. A catalog defines the abstract `vpc/defaults`
with `metadata.component: vpc` and `vars.name: vpc`. The `plat-dev` stack adds two instances:

```yaml
components:
  terraform:
    vpc/blue:
      metadata:
        component: vpc
        inherits: [vpc/defaults]
      vars:
        ipv4_primary_cidr_block: 10.9.0.0/18
    vpc/green:
      metadata:
        component: vpc
        inherits: [vpc/defaults]
      vars:
        ipv4_primary_cidr_block: 10.10.0.0/18
```

Which statement is correct?

- a) The instances share one workspace, so applying `vpc/green` replaces `vpc/blue`
- b) Atmos sets `name` to the instance name, giving `vpc-blue` and `vpc-green`
- **c) The state is separate, but both get `name: vpc`, so resource names collide** <-
- d) Validation fails, because two instances of `vpc` inherit the same `name`

> **Explanation:** Each instance gets its own workspace (`plat-dev-vpc-blue`, `plat-dev-vpc-green`), so the state is
> separate, but neither sets `name`, so both inherit `vpc` and build the same resource names. Each instance must set
> its own `name`. Atmos does not derive `name` from the instance, and identical inherited values are not a validation
> error.

---

### Question 24
<!-- objective: 2.2 -->

`catalog/eks/base.yaml` holds an abstract `eks/base`. Twelve stacks import it, and each has two real components that
inherit from it. A pull request changes only `node_group_size` in `eks/base`. What does `atmos describe affected`
report?

- a) `eks/base` once per importing stack, since it is the component that changed
- b) Nothing, because abstract components are never provisioned
- c) Only components whose Terraform folder changed in the pull request
- **d) All 24 inheriting components, but never `eks/base` itself** <-

> **Explanation:** Abstract components are never listed, but every real component that inherits the base has a
> changed merged `vars` section, so all of them, in every importing stack, are affected. That is the blast radius of
> editing a catalog base. Folder changes are only one of the triggers, and an abstract change does propagate.

---

### Question 25
<!-- objective: 4.3 -->

The `orders-lambda` component must be marked affected when its handler code under `src/handlers/orders/` or the
shared file `config/limits.json` changes. Both live outside the component folder. Which configuration does this?

- a) Add both paths to `describe.affected.sections` in `atmos.yaml`
- **b) List the folder in `dependencies.folders` and the file in `dependencies.files`** <-
- c) Add `dependencies.components` entries whose `name` is each path
- d) Pin both paths with versions under `dependencies.tools`

> **Explanation:** The sibling keys `dependencies.files` and `dependencies.folders` watch external paths, with folders
> matching their recursive contents. `describe.affected.sections` lists configuration sections to compare, entries
> under `dependencies.components` name other components, and `dependencies.tools` pins CLI tool versions.

---

### Question 26
<!-- objective: 6.2 fixture: q0026 -->

The `prod` stack attaches an OPA policy to `vpc` that denies `map_public_ip_on_launch: true` in `prod`:

```yaml
components:
  terraform:
    vpc:
      settings:
        validation:
          no-public-ips:
            schema_type: opa
            schema_path: vpc/public-ip.rego
      vars:
        map_public_ip_on_launch: true
```

The CI gate runs only `atmos validate stacks`. What happens to this pull request?

- a) `atmos validate stacks` fails, because it evaluates every component policy
- b) `atmos validate stacks` fails only if the policy file is under `schemas.opa`
- **c) `atmos validate stacks` passes, and the policy fails at `validate component`** <-
- d) Both commands pass, because OPA policies run only during `terraform apply`

> **Explanation:** `validate stacks` checks YAML, imports, the manifest schema and duplicate definitions, but it does
> not evaluate component policies. Policies in `settings.validation` run with `atmos validate component` and before
> Terraform provisioning, so a gate that only validates stacks misses them. They are not limited to apply.

---

### Question 27
<!-- objective: 5.3 -->

`vpc` is pinned at `1.323.0`. `atmos vendor update` must stay within 1.x, skip the bad release `1.2.3` and the whole
`1.5` series, and ignore release candidates. Which source entry does this?

- a)
```yaml
- component: vpc
  version: "^1.0.0"
  excluded_versions: ["1.2.3", "1.5.*"]
  no_prereleases: true
```
- b)
```yaml
- component: vpc
  version: "1.323.0"
  constraints:
    range: "^1.0.0"
    exclude: ["1.2.3", "1.5.*"]
    prereleases: false
```
- c)
```yaml
- component: vpc
  version: "1.323.0"
  version_constraints:
    version: "^1.0.0"
    excluded_versions: ["1.2.3", "1.5.*"]
    no_prereleases: true
```
- **d)** <-
```yaml
- component: vpc
  version: "1.323.0"
  constraints:
    version: "^1.0.0"
    excluded_versions: ["1.2.3", "1.5.*"]
    no_prereleases: true
```

> **Explanation:** Update eligibility lives under `constraints`, with `version` as a semver range,
> `excluded_versions` for exact values or wildcard series, and `no_prereleases`. The top-level `version` is the pinned
> version itself, not a range, and the other blocks use key names that the constraints section does not have.

---

### Question 28
<!-- objective: 1.2 -->

A team lays out Azure stacks with the Multi-Cloud pattern. Which THREE statements match the documented directory
layout? (Select THREE)

- **a) Only the top folder, `management-groups/`, is named after a resource type** <-
- b) Each subscription folder gets a `resource-groups/` level above its locations
- c) Every level is named after its type, as in `subscriptions/dev/locations/eastus`
- **d) Resource groups are set in component `vars`, because components create them** <-
- e) Each location must be a directory from the start, so it can be split later
- **f) A location file such as `eastus.yaml` can later become a directory** <-

> **Explanation:** The tree mirrors management groups, subscriptions and locations, and only the top folder names a
> resource type, with positions below it telling you the kind. Resource groups are not directories because Terraform
> components create them, so they are set in `vars`. A location starts as a file and becomes a directory only when it
> grows.

---

### Question 29
<!-- objective: 3.1 -->

A new platform runs Terraform 1.11 and OpenTofu 1.9 against S3 state. Which locking setup do the Atmos backend docs
recommend?

- a) `dynamodb_table` in `backend.s3`, with a table that `provision.backend` creates
- b) `dynamodb_table` in `backend.s3`, with `use_lockfile: false` for compatibility
- c) No locking key, because Atmos serializes runs against the same state by itself
- **d) `use_lockfile: true` in `backend.s3`, with no DynamoDB table** <-

> **Explanation:** Native S3 locking with `use_lockfile: true` works on Terraform 1.10+ and OpenTofu 1.8+, and the docs
> recommend it over DynamoDB, which is the legacy option for older Terraform. The backend provisioner creates no
> DynamoDB table, and Atmos does not lock state itself.

---

### Question 30
<!-- objective: 4.3 fixture: q0030 -->

`atmos.yaml` does not set `settings.list_merge_strategy`. The catalog `catalog/db.yaml` defines `kms`, `vpc` and a
`db` that depends on `kms`. The `prod` stack imports it and adds:

```yaml
components:
  terraform:
    db:
      dependencies:
        components:
          - name: vpc
```

What dependency graph does `prod` have?

- a) `db` depends on both `kms` and `vpc`, catalog entries first
- **b) `db` depends only on `vpc` in `prod`, and `kms` is left with no dependents** <-
- c) `db` depends only on `kms`, because the catalog defined it first
- d) Validation fails, because the two manifests declare different lists

> **Explanation:** `dependencies.components` is a list, and lists use replace merge by default, so the stack's list
> replaces the catalog's and `kms` loses its dependent. Keeping both edges would need
> `settings.list_merge_strategy: append`. The later manifest wins, and different lists are merged, not rejected.

---

### Question 31
<!-- objective: 2.3 -->

Each tenant stack imports only `blueprints/saas-tenant`, which sets `cidr_block` and `instance_type` in the component
`vars` of `vpc` and `eks`. Tenants need their own values, and a reviewer suggests `overrides`. What do the docs
recommend?

- a) Use `overrides.vars`, since an importing file never beats its imported blueprint
- b) Set them as global `vars` in the tenant stack, which outrank component `vars`
- c) Copy the blueprint into each tenant folder and edit the copy per tenant
- **d) Set them in each tenant stack under the same component `vars` keys, without overrides** <-

> **Explanation:** With one blueprint per stack and no competing manifests, plain `vars` at the same scope level is
> enough, because the importing file is merged after its imports. Overrides are for stacks that combine several team
> or layer manifests and for file-scoped changes to sections such as `env` or `hooks`. Global vars rank below
> component vars, and copying the blueprint defeats its purpose.

---

### Question 32
<!-- objective: 7.3 -->

A CI job should show which repairs `atmos doctor` would make, without changing any project file. Which command does
this?

- a) `atmos doctor --dry-run`
- **b) `atmos doctor --fix --dry-run`** <-
- c) `atmos doctor --fix --fail-on=none`
- d) `atmos doctor --list-checks --fix`

> **Explanation:** `--dry-run` stages and verifies repairs without writing project files or backups, but it requires
> `--fix`; alone it is an invocation error that exits 2. `--fix` with a different failure threshold still writes the
> repairs, and `--list-checks` rejects other doctor flags.

---

### Question 33
<!-- objective: 3.5 -->

A pipeline runs `atmos terraform migrate apply vpc -s prod --migration 001_rename.hcl` on every merge. The first run
moved the resources, and later runs fail because the source address no longer exists. What do the docs recommend for
CI?

- a) Run `atmos terraform migrate plan` first, so apply skips migrations already done
- b) Keep `--migration` and add a component-local `.tfmigrate.hcl` with local history
- **c) Omit `--migration`, so tfmigrate runs history mode with durable storage** <-
- d) Add `--force`, so tfmigrate ignores state addresses that already moved

> **Explanation:** Single-file migrations are not idempotent: a rerun fails once a `state mv` source or a `state rm`
> address has changed. For automation the docs use history mode, which runs when `--migration` is omitted and records
> applied migrations in durable storage. A plan does not mark migrations as done, a single-file run is still a
> single-file run, and there is no force flag that skips moved addresses.

---

### Question 34
<!-- objective: 1.6 -->

A reviewer finds stack manifests that use `{{ range }}` to generate ten components and `{{ if eq .vars.stage "prod" }}`
blocks to switch settings. What do the stack best practices recommend?

- a) Move the loops and conditions into `locals`, where templates are file-scoped
- **b) Keep templates to simple interpolation, and use inheritance instead of logic** <-
- c) Keep them, but enable `templates.settings.sprig` so they stay portable
- d) Replace the template blocks with `!exec` calls to a generator script

> **Explanation:** The docs treat stack templates as an escape hatch: variable interpolation is fine, but complex
> logic, conditionals and loops make configuration hard to follow, and inheritance is preferred. Moving the logic into
> locals keeps it in templates, a function setting does not reduce the complexity, and a generator script hides it
> further.

---

### Question 35
<!-- objective: 4.4 fixture: q0035 -->

In the `dev` stack, `app` depends on `eks`, and `eks` depends on `vpc`. Before changing `vpc`, an engineer runs
`atmos list dependencies -s dev --direction reverse`. What does the tree show under `vpc`?

- a) `(none)`, because `vpc` does not depend on any component
- **b) `eks`, with `app` nested under it, and no direction labels** <-
- c) A `required by` branch with `eks` only, and a `depends on` branch
- d) `eks` and `app` side by side under a `depends on` label

> **Explanation:** The reverse direction shows only dependents, nested by level, and with a single direction the
> subtree hangs directly under the component without the `depends on` and `required by` labels of the default view.
> An empty result is what the forward direction shows for `vpc`, and both labels appear only when both directions are
> shown.

---

### Question 36
<!-- objective: 2.1 fixture: q0036 -->

The `prod` stack defines these components:

```yaml
components:
  terraform:
    rds/sizing:
      metadata: {type: abstract}
      vars: {instance_class: db.t3.small}
    rds/hardened:
      metadata: {type: abstract}
      vars: {instance_class: db.r6g.large, backup_retention_days: 7}
    rds/compliance:
      metadata: {type: abstract, inherits: [rds/sizing]}
      vars: {backup_retention_days: 35}
    rds:
      metadata: {component: rds, inherits: [rds/hardened, rds/compliance]}
```

What are `instance_class` and `backup_retention_days` for `rds`?

- a) `db.r6g.large` and `35`
- **b) `db.t3.small` and `35`** <-
- c) `db.r6g.large` and `7`
- d) `db.t3.small` and `7`

> **Explanation:** Each entry in `metadata.inherits` is merged together with its whole ancestor chain, in list order.
> `rds/hardened` is applied first, then `rds/sizing` (the base of `rds/compliance`), then `rds/compliance`, so an
> ancestor of a later entry overrides an earlier direct base. That makes `instance_class` `db.t3.small` and the
> retention `35`.

---

### Question 37
<!-- objective: 6.3 -->

A platform team triggers CI from `atmos describe affected`. Which TWO statements about the sections it compares are
correct? (Select TWO)

- a) A `locals` edit that changes a rendered var is ignored, as locals are skipped
- b) An `overrides.vars` edit is ignored even when it changes the merged `vars`
- **c) A change only to a component's `hooks` triggers nothing by default** <-
- **d) A custom `describe.affected.sections` list replaces the defaults, but `metadata` and `settings` are always compared** <-
- e) Adding `hooks` to `describe.affected.sections` reports changes as `component.hooks`

> **Explanation:** Hooks are execution-time behavior and are not compared unless added to `describe.affected.sections`,
> where they report as `stack.hooks`. A custom list replaces the defaults, while `metadata` and `settings` are always
> evaluated. Locals and overrides are skipped only because their effect already shows in the merged sections they
> change, so such edits are still detected.

---

### Question 38
<!-- objective: 3.4 fixture: q0038 -->

The provider settings for `vpc` in the `prod` stack come from three files:

```yaml
# deploy/acme/_defaults.yaml (imported first)
terraform:
  providers:
    aws:
      region: us-east-1
      default_tags: {tags: {Org: acme}}
```

```yaml
# catalog/vpc.yaml
components:
  terraform:
    vpc/base:
      metadata: {type: abstract}
      providers: {aws: {region: eu-west-1}}
    vpc:
      metadata: {component: vpc, inherits: [vpc/base]}
      providers: {aws: {default_tags: {tags: {Team: network}}}}
```

The `prod` manifest itself sets `terraform.providers.aws.assume_role.role_arn`. What is in the final `aws` provider?

- a) Region `us-east-1`, the `assume_role`, and tags `Org` and `Team`
- b) Region `eu-west-1`, no `assume_role`, and only the `Team` tag
- c) Region `eu-west-1`, the `assume_role`, and only the `Team` tag
- **d) Region `eu-west-1`, the `assume_role`, and tags `Org` and `Team`** <-

> **Explanation:** Providers deep-merge from the stack-level `terraform.providers` sections, then the base component,
> then the component itself. The base's region beats the organization's, the stack-level `assume_role` survives
> because nothing replaces it, and `default_tags.tags` merges key by key. Component providers do not replace the
> stack-level block as a whole.

---

### Question 39
<!-- objective: 1.4 fixture: q0039 -->

Every stack imports `catalog/eks/cluster/defaults` (which sets `node_groups`) plus one version mixin,
`catalog/eks/cluster/mixins/k8s-1-30` or `k8s-1-31`, each setting `cluster_kubernetes_version` and addon versions. All
stacks use `k8s-1-30` today. The team changes only the `staging` stack's mixin import to `k8s-1-31`. What is the
result?

- **a) Only `staging` gets 1.31 and its addon versions, and `node_groups` stay the same everywhere** <-
- b) Every stack gets 1.31, because the mixins merge into one shared component
- c) `staging` gets 1.31, but its `node_groups` reset, as the mixin replaces `vars`
- d) `staging` keeps 1.30, because the first imported version mixin wins

> **Explanation:** With partial component configuration, each top-level stack deep-merges the shared defaults and its
> own mixin, so switching one stack's import upgrades only that cluster. Deep merge keeps `node_groups` from the
> defaults, other stacks keep their own imports, and the later import wins over the earlier one.

---

### Question 40
<!-- objective: 5.3 -->

A CI gate must fail when someone hand-edits vendored files under `components/terraform`, and the runner has no network
access. Which command fits?

- **a) `atmos vendor verify`** <-
- b) `atmos vendor update --check`
- c) `atmos vendor diff --component vpc`
- d) `atmos vendor get vpc`

> **Explanation:** `vendor verify` compares files on disk with `vendor.lock.yaml`, never fetches anything, and exits
> non-zero on drift. `vendor update --check` looks upstream for newer versions and never inspects local files, the
> diff command compares upstream versions, and `vendor get` only prints a pinned version.

---

### Question 41
<!-- objective: 7.2 -->

`atmos.yaml` sets `version.constraint.require: ">=1.236.0"` with `enforcement: fatal`. A developer on Atmos 1.235.1
runs a command with `ATMOS_VERSION_ENFORCEMENT=warn`. What happens?

- a) Atmos exits with code 1, because `atmos.yaml` outranks the environment
- **b) Atmos prints a warning and runs the command** <-
- c) Atmos skips the version check without printing anything
- d) Atmos exits with code 1, unless a stack also sets a constraint

> **Explanation:** The environment variable has the highest precedence, then `version.constraint.enforcement` in
> `atmos.yaml`, then the default `fatal`. With `warn`, Atmos reports the unmet constraint and continues. Skipping the
> check silently is what `silent` does, and stacks do not carry version constraints.

---

### Question 42
<!-- objective: 4.2 -->

`vpc` has a `kind: store` hook with no `events` list that writes `vpc_id` to `ssm/prod`. After
`atmos terraform destroy vpc -s prod`, `!store ssm/prod vpc vpc_id` in another component still returns the old ID.
Which statement is correct?

- **a) Destroy never removes stored values, and listing `events` keeps the hook out of destroy** <-
- b) The hook deleted the key on destroy, and `!store` returned a cached copy
- c) A hook with no `events` runs only after apply, so destroy never reached the store
- d) The hook wrote `null` on destroy, and `!store` fell back to the old value

> **Explanation:** A store hook without `events` also runs on the destroy events, but destroy never removes values
> already written, so `!store` keeps returning a value for infrastructure that is gone. Listing events explicitly,
> such as `after.terraform.apply`, keeps the hook out of destroy runs. Missing outputs are skipped with a warning, not
> written as null or deleted.

---

### Question 43
<!-- objective: 2.4 -->

Forty CI jobs per pull request import a catalog from
`git::https://github.com/acme/catalog.git//stacks?ref=v4.2.0`, and every job clones it again. How do the docs suggest
reducing the clones?

- **a) Set a long `ttl` and cache `~/.cache/atmos/stack-imports` between runs** <-
- b) Nothing; Atmos already reuses clones across runs for one day by default
- c) Set `ttl: 0s`, which tells Atmos to keep the clone for the whole job
- d) Add `nested_imports: remote` so all jobs share one clone of the catalog

> **Explanation:** Each unique remote import is fetched at most once per invocation and refreshed on the next one by
> default. A `ttl` (per import or `imports.ttl`) plus a CI cache of the stack-imports directory reuses the clone
> across runs, and an immutable tag can take a long `ttl`. `0s` means always re-fetch, and `nested_imports` controls
> where nested imports resolve.

---

### Question 44
<!-- objective: 3.1 fixture: q0044 -->

The `prod` stack (stack name `prod`) defines two plain components, `vpc` and `eks`, and this stack-wide backend:

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-prod-tfstate
      region: us-east-1
      key: terraform.tfstate
      workspace_key_prefix: platform
```

Where in the bucket do the two components keep their state?

- a) `vpc/prod/terraform.tfstate` and `eks/prod/terraform.tfstate`, as Atmos prefixes per component
- b) `platform/prod-vpc/terraform.tfstate` and `platform/prod-eks/terraform.tfstate`
- **c) Both at `platform/prod/terraform.tfstate`, so the two states collide** <-
- d) Nowhere yet, since `validate stacks` rejects a stack-level `workspace_key_prefix`

> **Explanation:** An explicit `workspace_key_prefix` beats the automatic per-component prefix for every component
> that inherits it, and components that are not derived instances use the stack name as their workspace. Both
> therefore resolve to the same path. Only a per-component prefix, or none, keeps them apart, and the setting is valid
> at stack level.

---

### Question 45
<!-- objective: 1.1 -->

A SaaS team keeps `catalog/s3-bucket/logging.yaml`, a pre-configured logging variant of the bucket component, and
`blueprints/tenant.yaml`, which bundles `vpc`, `eks` and `rds` for every tenant. What are these two files in the
Atmos abstraction ladder?

- a) A blueprint and an archetype
- **b) An archetype and a blueprint** <-
- c) A mixin and a catalog
- d) A catalog and a layer

> **Explanation:** A catalog holds defaults for one component, an archetype is a pre-configured variant of one
> component, and a blueprint composes several components into a deployment type. The logging variant answers how one
> component is configured, and the tenant bundle answers which components make up a deployment.

---

### Question 46
<!-- objective: 6.1 -->

CI runners are EKS pods with IRSA, and jobs run non-interactively without long-lived keys. Terraform must run with
the role `arn:aws:iam::999999999999:role/deployer` in another account. Which identity design fits?

- a) An `aws/permission-set` identity through an `aws/iam-identity-center` provider
- b) An `aws/user` identity with access keys stored in the runner's keyring
- c) An `aws/assume-role` identity that clears env vars and reads IMDS directly
- **d) An `aws/ambient` base, and an `aws/assume-role` with `via.identity` on it** <-

> **Explanation:** `aws/ambient` uses the SDK default credential chain and, unlike other identity kinds, does not clear
> credential variables or disable IMDS, so it picks up the pod's IRSA credentials. Chaining `aws/assume-role` from it
> reaches the other account. Identity Center needs an interactive login, an IAM user means long-lived keys, and an
> assume-role identity needs a source to chain from.

---

### Question 47
<!-- objective: 3.6 -->

An engineer runs `atmos terraform apply --all -s prod` and presses Ctrl-C once while the `eks` component is in the
middle of its apply. Several components of `prod` have not started yet. What does Atmos do?

- **a) It waits while Terraform stops `eks` gracefully and releases the lock, starts no other component, then exits 130** <-
- b) It kills Terraform and its child processes at once, so `eks` can be left holding a stale state lock
- c) It waits for `eks` to finish, applies the remaining components in order, then exits with status 130
- d) It ignores the signal until every component in `prod` has been applied, then exits with status 1

> **Explanation:** On the first signal Atmos lets Terraform stop the way it does when run directly: it waits for
> Terraform to finish or taint the in-flight resource, write state and release the state lock, and then exits with
> status 130 for SIGINT. In a multi-component run such as `--all`, no new components start after that first signal.
> Only a second signal makes Atmos terminate Terraform and its child processes at once, which can lose state.

---

### Question 48
<!-- objective: 1.1 fixture: q0048 -->

`catalog/rds/defaults.yaml` sets `metadata.component: rds` and the vars `engine: postgres`, `storage_encrypted: true`
and `multi_az: false`. The archetype and the stack are:

```yaml
# catalog/rds/ha.yaml
import:
  - catalog/rds/defaults
components:
  terraform:
    rds:
      vars:
        multi_az: true
        backup_retention_period: 14
```

```yaml
# deploy/prod.yaml
import:
  - catalog/rds/ha
vars:
  stage: prod
```

Which vars does `rds` get in `prod`?

- a) Only `multi_az` and `backup_retention_period`, as the stack skips the defaults
- **b) All four: `engine`, `storage_encrypted`, `multi_az: true` and the retention** <-
- c) All four, but `multi_az` is `false`, because the defaults are merged last
- d) An error, because the stack must import `catalog/rds/defaults` itself

> **Explanation:** The archetype imports the component's catalog defaults itself, so any stack that imports only the
> archetype gets the defaults plus the archetype values. The archetype is merged after its own import, so its
> `multi_az: true` wins, and the stack does not need to list the defaults import.

---

### Question 49
<!-- objective: 2.1 fixture: q0049 -->

`atmos.yaml` keeps the default list merge strategy. The `prod` stack contains:

```yaml
vars:
  stage: prod
components:
  terraform:
    trait/size:
      metadata:
        type: abstract
      vars:
        instance_class: db.r6g.large
        log_exports: [postgresql]
    trait/logging:
      metadata:
        type: abstract
      vars:
        log_exports: !append [upgrade]
    trait/hardening:
      metadata:
        type: abstract
      vars:
        instance_class: db.r6g.xlarge
    rds:
      metadata:
        component: rds
        inherits: [trait/logging, trait/size, trait/hardening]
```

What are `log_exports` and `instance_class` for `rds` in `prod`?

- **a) `log_exports: [postgresql]` and `instance_class: db.r6g.xlarge`** <-
- b) `log_exports: [postgresql, upgrade]` and `instance_class: db.r6g.xlarge`
- c) `log_exports: [upgrade]` and `instance_class: db.r6g.xlarge`
- d) `log_exports: [postgresql, upgrade]` and `instance_class: db.r6g.large`

> **Explanation:** The bases in `metadata.inherits` merge in list order, and `!append` adds to the list built so far
> at that point of the merge. The logging trait comes first, so its entry is appended to nothing, and the plain list
> of the size trait then replaces the result under the default replace strategy. The hardening trait is merged last,
> so its `instance_class` wins, and listing the logging trait after the size trait would have kept both log exports.

---

### Question 50
<!-- objective: 4.1 -->

Why do the docs recommend `!terraform.state` over the `remote-state` Terraform module for most cases? (Select THREE)

- a) It supports conditional lookups with `count` and `for_each`
- **b) It needs no provider initialization, so it is faster** <-
- **c) Dependencies stay visible in the stack configuration** <-
- d) It reads outputs even when the backend cannot be reached
- e) It returns outputs before the producer is first applied
- **f) It needs no extra Terraform code in the consumer** <-

> **Explanation:** The function skips provider initialization, keeps the dependency visible in stack YAML, and needs
> no Terraform code. Conditional lookups with `count` or `for_each` are the reason to keep the module. Neither
> approach can read a backend it cannot reach, and neither has outputs before the producer is applied.

---

### Question 51
<!-- objective: 5.1 -->

A team uses the Continuous Version Deployment strategy: every environment references the same component path on
trunk. What decides when `prod` receives a merged change, and how is a bad change rolled back?

- a) Per-environment version pins in `vendor.yaml`, and rollback by re-pinning
- **b) CI/CD approval gates, and rollback by reverting the commit and re-running** <-
- c) Release-track folders promoted by PR, and rollback by moving the track back
- d) Feature flags in stack `vars`, and rollback by turning the flag off in `prod`

> **Explanation:** In this strategy, merging to trunk declares intent to deploy everywhere, CI/CD gates control when
> each environment gets the change, and the plan for every environment is visible right after merge. Rollback is a
> revert plus a pipeline run. Version pins and release tracks belong to other strategies, and runtime flags are an
> application pattern.

---

### Question 52
<!-- objective: 7.2 fixture: q0052 -->

The edition journal records that the default of `vendor.max_concurrency` changed from `1` to `4` on `2026-09-15`.
Project A pins `edition: "2026-09"` and project B pins `edition: "2026-09-14"`. Neither sets the key. What does
`atmos describe config` show for `vendor.max_concurrency`?

- a) `1` for both pins, because `"2026-09"` resolves to September 1
- b) `4` for both pins, because a pin only freezes changes made before it
- c) `1` for `"2026-09"`, and `4` for `"2026-09-14"`
- **d) `4` for `"2026-09"`, and `1` for `"2026-09-14"`** <-

> **Explanation:** A partial date rounds to the end of its period, so `"2026-09"` resolves to September 30 and includes
> the change of September 15, while a full date pins exactly that day and keeps the earlier value. A pin keeps the
> pre-change values of changes made after it, not before it.

---

### Question 53
<!-- objective: 1.3 -->

Which TWO practices does the `_defaults.yaml` pattern recommend? (Select TWO)

- **a) Each child `_defaults.yaml` imports its parent's defaults explicitly** <-
- b) Rely on Atmos loading `_defaults.yaml` from every parent folder
- c) Repeat every organization value at each level to keep files standalone
- d) Mix `_defaults.yaml` and `defaults.yaml` to show which team owns a level
- **e) List parent defaults before child defaults or mixins in imports** <-

> **Explanation:** Atmos gives `_defaults.yaml` no special meaning, so each level imports its parent explicitly, and
> parent defaults are imported before child defaults or mixins. The pattern also says to override only what changes at
> each level and to keep one naming convention, so repeating every value and mixing names go against it.

---

### Question 54
<!-- objective: 3.3 fixture: q0054 -->

In the stack `plat-dev`, the instance `vpc/2` (with `metadata.component: vpc`) is renamed to `vpc/secondary`, with no
other change. The S3 backend generates `workspace_key_prefix` automatically. What happens on the next plan?

- a) Nothing changes, because the workspace comes from `metadata.component`
- b) The prefix becomes `vpc/secondary`, while the workspace stays `plat-dev-vpc-2`
- **c) The workspace becomes `plat-dev-vpc-secondary`, so the old state is orphaned** <-
- d) Atmos moves the state to the new workspace before running the plan

> **Explanation:** A derived instance's workspace joins the stack name and the instance name, so renaming it changes
> the workspace, while the prefix still comes from `metadata.component` (`vpc`). Terraform then looks under
> `vpc/plat-dev-vpc-secondary/`, and the old state under `vpc/plat-dev-vpc-2/` is left behind. Atmos does not move
> state on a rename.

---

### Question 55
<!-- objective: 2.6 -->

A component defines this `generate` section:

```yaml
generate:
  locals.tf:
    locals:
      region: us-east-1
  agent.cfg:
    interval: 30
  NOTES.md: |
    Stack: {{ .atmos_stack }}
```

Which TWO statements about the generated files are correct? (Select TWO)

- a) `agent.cfg` is written as YAML, the default for unknown extensions
- **b) `agent.cfg` is written as JSON, since `.cfg` is not a known format** <-
- c) `locals.tf` is written as JSON, as Atmos writes every map as JSON
- **d) `NOTES.md` is rendered as a Go template and written as text** <-
- e) `NOTES.md` is written as-is, because only map values are templated

> **Explanation:** A map value is serialized by the file extension: HCL for `.tf` and `.hcl`, JSON for `.json`, YAML for
> `.yaml` and `.yml`, and JSON for any other extension. A string value is rendered as a Go template and written as
> it is, so the stack name lands in the file.

---

### Question 56
<!-- objective: 4.4 fixture: q0056 -->

Two stack manifests declare dependencies on `vpc` in the `shared` stack:

```yaml
# deploy/shared.yaml
vars: {stage: shared}
components:
  terraform:
    vpc: {vars: {cidr_block: 10.0.0.0/16}}
    dns: {dependencies: {components: [{name: vpc}]}}
```

```yaml
# deploy/prod.yaml
vars: {stage: prod}
components:
  terraform:
    app: {dependencies: {components: [{name: vpc, stack: shared}]}}
```

What does `atmos describe dependents vpc -s shared` return?

- **a) `dns` in `shared` and `app` in `prod`** <-
- b) Only `dns`, because `-s shared` limits the search to that stack
- c) Only `app`, because same-stack dependents appear only in `list dependencies`
- d) Nothing, because `app` names `vpc` in another stack, which is invalid

> **Explanation:** Dependents include components in other stacks that name the producer with `stack:`, so the result
> holds `dns` in `shared` and `app` in `prod`. The blast radius of a shared producer can cross stacks and accounts. The
> stack flag selects the producer instance, not the search scope, and cross-stack entries are valid.

---

### Question 57
<!-- objective: 3.6 -->

An engineer runs `atmos terraform plan app -s prod`, then edits `instance_count` in the `prod` stack manifest, and then
runs `atmos terraform apply app -s prod --from-plan`. What does the apply do?

- a) Atmos writes a new varfile, and Terraform rejects the saved plan as stale
- b) Atmos passes the new varfile with `-var-file`, and Terraform merges it in
- c) Atmos detects the changed vars and runs a fresh plan before applying
- **d) It applies the saved plan, and the edit takes effect only after a new plan** <-

> **Explanation:** When apply uses a saved plan, Atmos neither writes nor passes the varfile, because the values are
> already in the plan. The edit therefore has no effect on this apply. Atmos does not re-plan on its own, and
> Terraform does not merge variables into a saved plan.

---

### Question 58
<!-- objective: 1.2 -->

A startup expects to grow into dozens of accounts across clouds, but today runs `dev`, `staging` and `prod` in one
region. Which stack organization do the docs recommend starting with?

- a) Organizational Hierarchy, to avoid a migration once accounts multiply
- **b) Basic, then evolving through Multi-Region and beyond as needs grow** <-
- c) Multi-Cloud, since it is a superset of every other organization
- d) Layered, because Basic stacks cannot be migrated to other patterns

> **Explanation:** The documented progression is Basic, then Multi-Region, then Multi-Cloud, then Organizational
> Hierarchy, and the docs say to start with Basic even when enterprise scale is expected, migrating later. Starting
> with the most complex pattern is what they advise against, and Basic stacks can evolve into the other patterns.

---

### Question 59
<!-- objective: 5.2 fixture: q0059 -->

`vendor.yaml` imports `vendor/networking.yaml`. Each file has one source:

```yaml
# vendor.yaml
- component: vpc
  version: "2.1.0"
  targets: ["components/terraform/vpc/v2"]
```

```yaml
# vendor/networking.yaml
- component: vpc
  version: "1.8.0"
  targets: ["components/terraform/vpc/v1"]
```

What does `atmos vendor pull --component vpc` do?

- **a) Fails with a duplicate component error, even though the targets differ** <-
- b) Pulls both versions, because each entry writes to a different target
- c) Pulls only `2.1.0`, because the importing manifest's entry wins
- d) Pulls only `1.8.0`, because imported entries load last and win

> **Explanation:** Component names must be unique across a vendor manifest and all of its imports, and a duplicate
> fails the pull, whatever the targets. To vendor two versions of one upstream, give the sources distinct names.
> Neither entry silently wins.

---

### Question 60
<!-- objective: 6.3 fixture: q0060 -->

From one pull request, a pipeline needs the full affected set uploaded to Atmos Pro and a matrix of only the
`networking`-tagged components. What works?

- a) One step, `atmos describe affected --upload --tags networking`
- b) One step with `--upload`, plus `ATMOS_TAGS=networking` to filter the upload
- **c) Two steps: one with `--upload` alone, and one with `--tags networking`** <-
- d) One step, `atmos describe affected --upload --flatten --tags networking`

> **Explanation:** `--upload` always sends the complete, unfiltered and unflattened affected set, so explicit
> `--tags`, `--labels` or `--flatten` flags are rejected with it, and environment-only selectors are ignored with a
> warning. The upload and the filtered matrix run as separate `describe affected` steps.

---

### Question 61
<!-- objective: 7.4 -->

An engineer wants a heap profile of one slow `atmos describe stacks` run, written to a file. Which TWO flags are
needed? (Select TWO)

- **a) `--profile-file=heap.pprof`** <-
- b) `--profile=heap`
- c) `--profiler-enabled`
- **d) `--profile-type=heap`** <-
- e) `--profiler-port=6060`

> **Explanation:** File-based profiling uses `--profile-file` for the output path and `--profile-type` to pick the
> profile, which defaults to CPU. `--profile` activates configuration profiles, not the profiler, and the
> `--profiler-*` flags run the pprof server instead of writing a file.

---

### Question 62
<!-- objective: 4.1 -->

`app` sets `vpc_id: !terraform.state vpc .vpc_id // "vpc-placeholder"`. The CI role cannot read the state bucket, and
S3 returns access denied. What happens when CI runs `atmos terraform plan app -s prod`?

- a) `vpc_id` silently becomes `vpc-placeholder`, as any failed lookup uses the default
- b) `vpc_id` becomes null, and Atmos logs a warning about the denied read
- **c) Processing fails with the access-denied error, despite the default** <-
- d) Atmos retries the read through `terraform output`, then uses the default

> **Explanation:** A `//` default covers only recoverable misses, such as a component that is not provisioned or a
> missing output. Backend API failures, such as access denied, timeouts or connectivity errors, always propagate even
> with a default, so infrastructure problems are never hidden behind fallback values. (Only the `describe` and `list`
> commands have an `--error-mode`; their `warn` mode shows such a value as `(computed)`, but a Terraform run fails.)

---

### Question 63
<!-- objective: 2.4 fixture: q0063 -->

The `sandbox` stack never sets a `pci` label:

```yaml
import:
  - path: mixins/pci
    when: !cel labels.pci == true
vars:
  stage: sandbox
components:
  terraform:
    app:
      vars:
        team: growth
```

`mixins/pci` sets `audit_log_retention_days: 365` for `app`. What happens with this stack?

- a) Validation fails with a missing-key error for `labels.pci`
- b) The mixin is imported, since a missing label is not `false`
- **c) The import is skipped silently, and `app` gets no audit retention setting** <-
- d) Only `describe component app -s sandbox` fails, on the missing label

> **Explanation:** A condition that cannot be evaluated does not match, so the import is skipped silently and
> validation passes. For an optional label the docs use `has(labels.pci) && labels.pci == true`, which makes the intent
> explicit. Nothing fails, and an unknown label never counts as a match.

---

### Question 64
<!-- objective: 3.2 -->

A bootstrap stage runs `atmos terraform backend create vpc -s prod` to create the state bucket. The `prod` stack
configures `backend.s3` but never sets `provision.backend`. What happens?

- a) The bucket is created, because manual `create` ignores `provision.backend`
- b) The bucket and a DynamoDB lock table are created with secure defaults
- c) The command skips provisioning without an error and exits with code 0
- **d) It fails with a not-configured error until `provision.backend.enabled` is true** <-

> **Explanation:** Manual backend creation still requires `provision.backend.enabled: true` for the component, and
> without it the command fails with a hint to set it. A CI stage that pre-provisions backends needs the flag too. The
> provisioner never creates a DynamoDB table, and only the automatic hook skips silently when provisioning is off.

---

### Question 65
<!-- objective: 1.3 fixture: q0065 -->

The name template is `{{.vars.tenant}}-{{.vars.stage}}-{{.vars.layer}}`, and every `_defaults.yaml` imports its
parent's:

```yaml
# orgs/acme/_defaults.yaml             -> vars: {namespace: acme}
# orgs/acme/plat/_defaults.yaml        -> imports orgs/acme/_defaults, vars: {tenant: plat}
# orgs/acme/plat/prod/_defaults.yaml   -> imports orgs/acme/plat/_defaults, vars: {stage: prod}

# orgs/acme/plat/prod/compute.yaml
import:
  - orgs/acme/plat/prod/_defaults
  - catalog/eks
vars:
  layer: compute
components:
  terraform:
    vpc:
      vars:
        stage: staging
```

`catalog/eks` defines only the `eks` component. What does `atmos list stacks` show for this file?

- a) Only `plat-prod-compute`, holding both components, with `stage: staging` for `vpc`
- **b) `plat-prod-compute` holding `eks`, and `plat-staging-compute` holding `vpc`** <-
- c) Only `plat-staging-compute`, because the last `stage` value names the whole file
- d) Nothing, because a component may not override a var that the name template uses

> **Explanation:** The name template is evaluated against each component's final configuration, the same sections
> that `atmos describe component` shows, not once per manifest file. `vpc` overrides `stage` in its own vars, so it
> resolves to `plat-staging-compute`, while `eks` keeps `stage: prod` and stays in `plat-prod-compute`. Overriding a
> naming var is not an error, so keep such vars at the stack level unless a component is meant to move.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | d | 2 | b,c,f | 3 | c |
| 4 | a | 5 | a | 6 | c |
| 7 | b,e | 8 | c | 9 | d |
| 10 | d | 11 | b | 12 | d |
| 13 | d | 14 | a | 15 | b |
| 16 | a | 17 | c | 18 | a |
| 19 | a | 20 | b,d | 21 | c |
| 22 | c | 23 | c | 24 | d |
| 25 | b | 26 | c | 27 | d |
| 28 | a,d,f | 29 | d | 30 | b |
| 31 | d | 32 | b | 33 | c |
| 34 | b | 35 | b | 36 | b |
| 37 | c,d | 38 | d | 39 | a |
| 40 | a | 41 | b | 42 | a |
| 43 | a | 44 | c | 45 | b |
| 46 | d | 47 | a | 48 | b |
| 49 | a | 50 | b,c,f | 51 | b |
| 52 | d | 53 | a,e | 54 | c |
| 55 | b,d | 56 | a | 57 | d |
| 58 | b | 59 | a | 60 | c |
| 61 | a,d | 62 | c | 63 | c |
| 64 | d | 65 | b | | |
