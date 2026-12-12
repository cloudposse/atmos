# Atmos Certified Associate (ACA-001) - Practice Exam 2 - Full Exam Simulation (60 Questions)

## Exam Information

- **Time Limit:** 90 minutes
- **Passing Score:** 700/1000
- **Question Count:** 60
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO)
> require two answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

A retail company deploys the same `app-db` Terraform code to dev, qa and prod. Each stage needs a different
instance class and backup window. Following the Atmos model, where do these differences belong?

- a) In separate copies of the `app-db` root module, one folder per stage
- b) In `.tfvars` files committed next to the root module, one per stage
- **c) In the stack manifests that configure the one shared `app-db` component** <-
- d) In `atmos.yaml`, under a `components.terraform.app-db.vars` section per stage

> **Explanation:** Atmos separates reusable components from the stacks that configure them, so one `app-db` root
> module serves every stage and the stage-specific values live in stack manifests. Copying the module per stage
> defeats reuse, loose `.tfvars` files are what stacks replace, and `atmos.yaml` configures the CLI rather than
> component variables.

---

### Question 2
<!-- objective: 2.2 fixture: q0062 -->

The catalog manifest `catalog/app-db/defaults.yaml` sets these tags for `app-db`:

```yaml
components:
  terraform:
    app-db:
      vars:
        tags:
          Team: retail
          CostCenter: "100"
```

The stack manifest `deploy/qa.yaml` imports it and sets `vars.stage: qa` and, for the same component,
`tags: {CostCenter: "200", Environment: qa}`. What does `atmos describe component app-db -s qa` show for `tags`?

- a) `{CostCenter: "200", Environment: qa}`
- b) `{Team: retail, CostCenter: "100", Environment: qa}`
- c) `{Team: retail, CostCenter: "100"}`
- **d) `{Team: retail, CostCenter: "200", Environment: qa}`** <-

> **Explanation:** Maps are deep-merged key by key, and the importing manifest is merged after its imports, so
> `Team` survives, `Environment` is added and the stack's `CostCenter` replaces the imported one. The stack's map does
> not replace the imported map as a whole, the imported `CostCenter` does not win, and the stack's own keys are
> never dropped.

---

### Question 3
<!-- objective: 3.2 fixture: q0063 -->

The prod stack needs a second database, `app-db-replica`, that runs the existing root module in
`components/terraform/app-db` with its own variables. Which configuration achieves this?

- a)
```yaml
components:
  terraform:
    app-db-replica:
      vars:
        component: app-db
```
- **b)** <-
```yaml
components:
  terraform:
    app-db-replica:
      metadata:
        component: app-db
```
- c)
```yaml
components:
  terraform:
    app-db-replica:
      metadata:
        name: app-db
```
- d)
```yaml
components:
  terraform:
    app-db-replica:
      settings:
        component: app-db
```

> **Explanation:** The `metadata.component` key names the Terraform folder under the components base path, so
> `app-db-replica` runs the `app-db` root module. A `component` key under `vars` becomes a Terraform input, the same
> key under `settings` is plain data, and `metadata.name` sets a stable identity for the state key prefix without
> changing the folder.

---

### Question 4
<!-- objective: 2.3 -->

The team needs Terraform debug logging (`TF_LOG=DEBUG`) only when Atmos runs the `cache` component in the dev stack.
Where should `TF_LOG` be configured?

- a) In `vars` of the `cache` component, so Terraform receives it as an input
- **b) In `env` of the `cache` component in the dev stack manifest** <-
- c) In `settings` of the `cache` component, which Atmos exports to the shell
- d) In `metadata` of the `cache` component, next to `component` and `inherits`

> **Explanation:** The `env` section sets environment variables for the process Atmos starts, and placing it on the
> component in the dev manifest limits it to that component and stack. Keys in `vars` become Terraform input
> variables, `settings` is data for integrations and is not exported, and `metadata` controls how Atmos treats the
> component.

---

### Question 5
<!-- objective: 4.2 -->

Which command prints only the merged value of `instance_class` for `app-db` in the stack `prod-use1`?

- **a) `atmos describe component app-db -s prod-use1 --query .vars.instance_class`** <-
- b) `atmos describe component app-db -s prod-use1 --select vars.instance_class`
- c) `atmos describe component app-db -s prod-use1 --sections vars.instance_class`
- d) `atmos describe stacks -s prod-use1 --filter app-db.vars.instance_class`

> **Explanation:** The `--query` flag (`-q`) applies a yq expression to the merged result, so `.vars.instance_class`
> prints one value. The describe component command has no `--select` or `--sections` flag (`--sections` belongs to
> describe stacks and takes section names), and describe stacks has no `--filter` flag.

---

### Question 6
<!-- objective: 2.1 fixture: q0066 -->

The stack manifest `stacks/deploy/prod.yaml` must import `stacks/catalog/cache/defaults.yaml`. In `atmos.yaml`,
`stacks.base_path` is `stacks`. Which TWO import entries work? (Select TWO)

- **a) `catalog/cache/defaults`** <-
- b) `stacks/catalog/cache/defaults`
- c) `./catalog/cache/defaults`
- **d) `catalog/cache/defaults.yaml`** <-
- e) `/catalog/cache/defaults`

> **Explanation:** Import paths without a leading `.` are resolved from `stacks.base_path`, and the `.yaml` extension
> is optional, so both `catalog/cache/defaults` forms work. Adding `stacks/` repeats the base path, a `./` path is
> resolved from the folder of the importing file (`stacks/deploy`), and a leading `/` makes an absolute path.

---

### Question 7
<!-- objective: 1.2 fixture: q0067 -->

The retail repository keeps its Terraform root modules in `infra/terraform` and its stack manifests in
`config/stacks`. Which `atmos.yaml` matches this layout?

- **a)** <-
```yaml
base_path: "./"
components:
  terraform:
    base_path: "infra/terraform"
stacks:
  base_path: "config/stacks"
```
- b)
```yaml
base_path: "./"
terraform:
  base_path: "infra/terraform"
stacks:
  base_path: "config/stacks"
```
- c)
```yaml
base_path: "./"
components:
  base_path: "infra/terraform"
stacks:
  base_path: "config/stacks"
```
- d)
```yaml
base_path: "./"
components:
  terraform:
    path: "infra/terraform"
stacks:
  path: "config/stacks"
```

> **Explanation:** The Terraform folder is set in `components.terraform.base_path` and the stacks folder in
> `stacks.base_path`, both relative to the global `base_path`. A top-level `terraform` section is not part of the CLI
> configuration, `components` needs the component type under it, and `path` is not the key Atmos reads.

---

### Question 8
<!-- objective: 3.4 -->

In the dev stack, the `cache` component sets `metadata.enabled: false`. An engineer runs
`atmos terraform apply cache -s dev`. What happens?

- **a) Atmos skips the component without running any Terraform command** <-
- b) Atmos runs the apply and passes `enabled = false` to Terraform
- c) Atmos fails with an error saying that the component is locked
- d) Atmos destroys the resources that the component manages

> **Explanation:** A component with `metadata.enabled: false` is skipped: Atmos logs an info message that it is not
> enabled and runs no Terraform command. The `metadata` section is not passed to Terraform as variables, a disabled component is not the
> same as a locked one, and disabling never triggers a destroy.

---

### Question 9
<!-- objective: 4.1 -->

The team runs Terraform in a remote execution mode that rejects saved plan files. Which command plans `app-db` in
the stack `qa-use1` without passing `-out` to Terraform?

- a) `atmos terraform plan app-db -s qa-use1 --skip-init`
- **b) `atmos terraform plan app-db -s qa-use1 --skip-planfile`** <-
- c) `atmos terraform plan app-db -s qa-use1 --from-plan`
- d) `atmos terraform plan app-db -s qa-use1 --no-out-file`

> **Explanation:** The `--skip-planfile` flag stops Atmos from adding `-out` to `terraform plan`, which remote
> execution setups need. The `--skip-init` flag only skips `terraform init`, `--from-plan` reuses an existing plan
> file on apply or deploy, and `--no-out-file` is not an Atmos flag.

---

### Question 10
<!-- objective: 2.5 fixture: q0070 -->

The stack `prod-use1` imports two team manifests. Both catalog files set `backup_retention_days: 7`.

```yaml
# teams/platform.yaml
import:
  - catalog/network
```

```yaml
# teams/data.yaml
import:
  - catalog/app-db
overrides:
  vars:
    backup_retention_days: 14
```

What values of `backup_retention_days` does Atmos compute in `prod-use1`?

- **a) `app-db` gets 14 and `network` keeps 7** <-
- b) Both components get 14, because overrides apply to the whole stack
- c) Both components keep 7, because overrides affect only components defined in the file itself
- d) `network` gets 14 and `app-db` keeps 7, because the later import wins

> **Explanation:** The `overrides` section applies to the components defined in its own manifest and that manifest's
> imports, so only `app-db`, imported by `teams/data.yaml`, gets 14. Overrides do not leak to components from sibling
> manifests, they do reach components that come from the file's imports, and import order does not move them to
> another team's component.

---

### Question 11
<!-- objective: 6.1 fixture: q0071 -->

The variable `RETAIL_LOG_LEVEL` is not set in the shell that runs Atmos. The qa stack contains:

```yaml
vars:
  stage: qa
env:
  RETAIL_LOG_LEVEL: debug
components:
  terraform:
    cache:
      vars:
        log_level: !env RETAIL_LOG_LEVEL info
```

What is the value of `log_level` for `cache` in the qa stack?

- a) `info`, the default value passed to `!env`
- b) An empty string, and Atmos logs a warning
- c) The literal string `!env RETAIL_LOG_LEVEL info`
- **d) `debug`, from the `env` section of the stack** <-

> **Explanation:** The `!env` function looks in the component's merged `env` section first, then in the OS
> environment, and uses the default only when neither has the variable. The default `info` is never reached here, an
> empty string is the result only when no default is given, and Atmos evaluates the tag instead of leaving it as text.

---

### Question 12
<!-- objective: 3.6 fixture: q0072 -->

The stack `prod-use1` defines two components that use the same root module:

```yaml
components:
  terraform:
    cache:
      vars:
        name: catalog
    cache/sessions:
      metadata:
        component: cache
      vars:
        name: sessions
```

Which Terraform workspace does Atmos select for `atmos terraform plan cache/sessions -s prod-use1`?

- a) `prod-use1`
- b) `cache-sessions`
- **c) `prod-use1-cache-sessions`** <-
- d) `prod-use1/cache/sessions`

> **Explanation:** By default the workspace is the stack name, but for a component whose name differs from its
> Terraform folder Atmos appends the component name, with slashes replaced by hyphens, so the two instances keep
> separate state. The plain stack name is what `cache` uses, the component name alone omits the stack, and
> workspace names do not contain slashes.

---

### Question 13
<!-- objective: 4.3 -->

An engineer needs two answers: in which stacks `app-db` is configured, and which components the `prod-use1` stack
contains. Which TWO commands provide them? (Select TWO)

- **a) `atmos list stacks -c app-db`** <-
- b) `atmos list workflows -s prod-use1`
- **c) `atmos list components -s prod-use1`** <-
- d) `atmos describe component app-db --all-stacks`
- e) `atmos list vendor --component app-db`

> **Explanation:** The list stacks command with `-c` shows the stacks that contain a component, and list components
> with `-s` shows the components of one stack. Listing workflows reads workflow manifests, describe component needs
> one stack and has no `--all-stacks` flag, and listing vendor sources shows what `vendor.yaml` downloads.

---

### Question 14
<!-- objective: 1.3 fixture: q0074 -->

`atmos.yaml` sets `stacks.name_template: "{{ .vars.stage }}-{{ .vars.region_code }}"`. The manifest
`stacks/deploy/legacy/prod.yaml` contains:

```yaml
name: retail-legacy-prod
vars:
  stage: prod
  region_code: use1
components:
  terraform:
    network:
      vars:
        cidr_block: 10.20.0.0/16
```

Which argument selects this stack in `atmos terraform plan network`?

- a) `-s prod-use1`
- b) `-s legacy/prod`
- c) `-s deploy/legacy/prod`
- **d) `-s retail-legacy-prod`** <-

> **Explanation:** A `name` set in the stack manifest has the highest precedence, above `name_template`, so the stack
> is called `retail-legacy-prod`. The template result `prod-use1` is not used for this file, and the manifest path,
> with or without its folder prefix, is not the stack name.

---

### Question 15
<!-- objective: 2.4 fixture: q0075 -->

A dev stack manifest contains:

```yaml
vars:
  stage: dev
  log_retention_days: 7
terraform:
  vars:
    log_retention_days: 30
components:
  terraform:
    app-db:
      vars:
        engine: postgres
  helmfile:
    storefront:
      vars:
        replicas: 2
```

What value of `log_retention_days` does each component get?

- a) 30 for both components
- b) 7 for both components
- **c) 30 for `app-db` and 7 for `storefront`** <-
- d) 7 for `app-db` and 30 for `storefront`

> **Explanation:** The global `vars` apply to every component, and `terraform.vars` applies only to Terraform
> components and overrides the global value for them. The Helmfile component `storefront` is outside the
> `terraform` scope, so it keeps the global 7, while `app-db` gets 30.

---

### Question 16
<!-- objective: 3.3 fixture: q0076 -->

The prod stack imports a catalog with two abstract components and defines `app-db`. The combined definitions are:

```yaml
components:
  terraform:
    app-db/defaults:
      metadata: {type: abstract}
      vars: {multi_az: false, instance_class: db.t3.medium}
    app-db/ha:
      metadata: {type: abstract}
      vars: {multi_az: true}
    app-db:
      metadata:
        inherits: [app-db/defaults, app-db/ha]
      vars: {instance_class: db.r6g.large}
```

What are `multi_az` and `instance_class` for `app-db`?

- **a) `true` and `db.r6g.large`** <-
- b) `false` and `db.t3.medium`
- c) `false` and `db.r6g.large`
- d) `true` and `db.t3.medium`

> **Explanation:** Atmos merges the inherited components in list order, so `app-db/ha` overrides `multi_az` from
> `app-db/defaults`, and then the component's own `vars` override everything inherited. The first entry does not win,
> and inherited values never override the component's own `instance_class`.

---

### Question 17
<!-- objective: 4.4 fixture: q0077 -->

The qa stack imports `catalog/cache/default`, but the catalog file is named `stacks/catalog/cache/defaults.yaml`.
What does `atmos validate stacks` do?

- a) Passes, because missing imports are skipped with a warning
- b) Passes, because it checks only the YAML syntax of each file
- c) Fails only later, when `cache` is planned in the qa stack
- **d) Fails and reports that the import cannot be found** <-

> **Explanation:** The validate stacks command checks that every import points to an existing manifest, so it exits
> with an error that names the missing import. Stack imports are not skipped when missing, validation covers imports
> and the manifest schema as well as YAML syntax, and the error appears at validation time without running Terraform.

---

### Question 18
<!-- objective: 5.1 -->

The retail `vendor.yaml` lists several sources:

```yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  sources:
    - component: cache
      source: github.com/acme-retail/terraform-components//cache?ref={{.Version}}
      version: 1.4.0
      targets: ["components/terraform/cache"]
      tags: [storage]
    - component: network
      source: github.com/acme-retail/terraform-components//network?ref={{.Version}}
      version: 2.1.0
      targets: ["components/terraform/network"]
      tags: [networking]
```

Which command vendors only the sources tagged `storage`?

- a) `atmos vendor pull --labels storage`
- b) `atmos vendor pull --component storage`
- **c) `atmos vendor pull --tags storage`** <-
- d) `atmos vendor pull --type storage`

> **Explanation:** The `--tags` flag selects the `vendor.yaml` sources that declare any of the given tags. The
> `--labels` flag matches `key=value` labels from stack metadata, `--component` takes a component name, and `--type`
> selects a component type such as `terraform` or `helmfile`.

---

### Question 19
<!-- objective: 1.4 -->

The repository root holds `atmos.yaml`, and there is no Atmos configuration in the subfolders. An engineer runs
`atmos terraform plan app-db -s dev-use1` from `components/terraform/app-db`. What happens?

- a) The command fails, because `atmos.yaml` must be in the current directory
- b) Atmos uses its built-in defaults and finds no stacks under the subfolder
- **c) Atmos finds the `atmos.yaml` at the repository root and runs the plan** <-
- d) Atmos reads `~/.atmos/atmos.yaml` first and ignores the repository file

> **Explanation:** When the current directory has no `atmos.yaml`, Atmos checks the Git repository root and searches
> parent directories, so it finds the root configuration from any subfolder. It does not require the file in the
> current directory, it does not fall back to defaults while a repository file exists, and the home directory file
> has a lower priority than the repository file.

---

### Question 20
<!-- objective: 2.2 fixture: q0080 -->

The catalog manifest sets this configuration for `network`:

```yaml
vars:
  availability_zones: [us-east-1a, us-east-1b]
  tags: {Team: retail}
settings:
  alerts: {enabled: true}
```

The stack `prod-use1` imports it and sets `availability_zones: [us-east-1c]`, `tags: {Environment: prod}` and
`settings.alerts: {channel: ops-network}` for the same component. The default list merge strategy is used. Which
THREE statements describe the merged `network` configuration? (Select THREE)

- **a) `availability_zones` is `[us-east-1c]`** <-
- b) `availability_zones` is `[us-east-1a, us-east-1b, us-east-1c]`
- **c) `tags` contains both `Team` and `Environment`** <-
- d) `tags` contains only `Environment: prod`
- **e) `settings.alerts` has both `enabled: true` and `channel: ops-network`** <-
- f) `settings.alerts` has only `channel: ops-network`

> **Explanation:** Maps in `vars` and `settings` are deep-merged key by key, so `tags` and `settings.alerts` keep the
> imported keys and gain the new ones. Lists are replaced as a whole under the default `replace` strategy, so the
> zones are not concatenated, and the stack's maps do not discard the imported keys.

---

### Question 21
<!-- objective: 6.2 fixture: q0081 -->

The file `stacks/deploy/config/app-db.tfvars` contains:

```hcl
instance_class    = "db.r6g.large"
allocated_storage = 100
```

The manifest `stacks/deploy/prod.yaml` sets this variable for `app-db`:

```yaml
allocated_storage: !include ./config/app-db.tfvars .allocated_storage
```

What is the value of `allocated_storage`?

- a) The text `allocated_storage = 100` as a string
- b) A map with both `instance_class` and `allocated_storage`
- c) An error, because `!include` cannot parse `.tfvars` files
- **d) The number `100`** <-

> **Explanation:** The `!include` function parses `.tfvars` files as HCL, and the yq expression after the path selects
> one value, keeping its type. The file is not returned as raw text, the expression narrows the result to one key
> instead of the whole map, and HCL files are a supported format.

---

### Question 22
<!-- objective: 3.5 fixture: q0082 -->

The stack `prod-use1` imports `orgs/retail/prod/_defaults`, which imports `orgs/retail/_defaults`:

```yaml
# orgs/retail/_defaults.yaml
terraform:
  backend_type: s3
  backend:
    s3: {bucket: retail-root-tfstate, region: us-east-1, encrypt: true}
```

```yaml
# orgs/retail/prod/_defaults.yaml
import:
  - orgs/retail/_defaults
terraform:
  backend:
    s3: {bucket: retail-prod-tfstate}
```

Which backend configuration does `app-db` get in `prod-use1`?

- **a) Bucket `retail-prod-tfstate`, plus `region` and `encrypt` from the org defaults** <-
- b) Bucket `retail-prod-tfstate` only, because the prod `s3` map replaces the org map
- c) Bucket `retail-root-tfstate`, because the org defaults sit at the base of the chain
- d) An error, because `bucket` is set in two imported manifests

> **Explanation:** The `backend` section is deep-merged like other sections, so the prod manifest overrides only
> `bucket` and keeps `region` and `encrypt` from the org defaults. The prod map does not replace the whole `s3` map,
> the more specific manifest wins over the org defaults, and setting a key in two manifests is normal merging.

---

### Question 23
<!-- objective: 4.5 -->

A CI job runs from `/build`, and the infrastructure repository is checked out at `/src/retail-infra`. The job must
run Atmos exactly as if it had run `cd /src/retail-infra` first. Which command does this?

- **a) `atmos -C /src/retail-infra describe stacks`** <-
- b) `atmos --base-path /src/retail-infra describe stacks`
- c) `atmos --workdir /src/retail-infra describe stacks`
- d) `atmos --root-dir /src/retail-infra describe stacks`

> **Explanation:** The global `--chdir` flag (`-C`) changes the process working directory before Atmos loads any
> configuration, which is the same as running `cd` first. The `--base-path` flag only sets a path prefix and leaves
> the working directory unchanged, and Atmos has no `--workdir` or `--root-dir` global flag.

---

### Question 24
<!-- objective: 2.6 fixture: q0084 -->

The qa stack manifest contains:

```yaml
vars:
  stage: qa
locals:
  prefix: "retail-{{ .vars.stage }}"
  cache_name: "{{ .locals.prefix }}-cache"
components:
  terraform:
    cache:
      vars:
        cluster_name: "{{ .locals.cache_name }}"
```

What is the value of `cluster_name`?

- a) `retail-{{ .vars.stage }}-cache`
- **b) `retail-qa-cache`** <-
- c) `<no value>-cache`
- d) An error, because a local cannot reference another local

> **Explanation:** Locals can reference other locals and the `vars` of the same file, and Atmos resolves them in
> dependency order, so `cache_name` becomes `retail-qa-cache`. The template is rendered rather than left as text,
> `prefix` is defined in the same file so it has a value, and references between locals are supported.

---

### Question 25
<!-- objective: 3.1 -->

Which statement describes a Terraform component in Atmos?

- **a) A root module with its own state, configured by stack manifests** <-
- b) A child module that Atmos wraps in a generated root module for each stack
- c) A stack manifest section that Atmos converts into Terraform code at plan time
- d) A reusable module that must declare its own `backend.tf` for every stage

> **Explanation:** A Terraform component is a root module: it keeps its own state, and Atmos supplies its variables
> and backend from the stack configuration. Atmos does not wrap child modules, does not generate Terraform code from
> YAML, and generates the backend configuration instead of requiring a `backend.tf` per stage.

---

### Question 26
<!-- objective: 1.5 -->

The retail team wants every engineer and CI job to run the same Atmos release, and wants Atmos to download that
release automatically when it is missing. What should they add to `atmos.yaml`?

- a) `toolchain: {install: always}`
- **b) `version: {use: "1.236.0"}`** <-
- c) `settings: {atmos_version: "1.236.0"}`
- d) `toolchain: {file_path: ".atmos-version"}`

> **Explanation:** The `version.use` setting pins the project to an Atmos release, and Atmos installs that version if
> needed and re-executes itself with it. The `toolchain.install` policy controls which tools from `.tool-versions` are
> installed, `toolchain.file_path` only points to the tool versions file, and `settings.atmos_version` is not a
> setting Atmos reads.

---

### Question 27
<!-- objective: 4.1 -->

An engineer ran `atmos terraform plan app-db -s prod-use1`, and the saved plan was reviewed. Which command applies
that saved plan, without planning again and without an approval prompt?

- a) `atmos terraform plan app-db -s prod-use1 --deploy`
- b) `atmos terraform apply app-db -s prod-use1 --skip-plan`
- c) `atmos terraform deploy app-db -s prod-use1 --reuse-plan`
- **d) `atmos terraform deploy app-db -s prod-use1 --from-plan`** <-

> **Explanation:** The deploy subcommand applies with `-auto-approve`, and `--from-plan` makes it use the plan file
> that the earlier plan saved in the component folder. The plan subcommand has no `--deploy` flag, apply has no
> `--skip-plan` flag, and `--reuse-plan` is not an Atmos flag.

---

### Question 28
<!-- objective: 3.7 -->

The retail company wants Atmos to build machine images for its store servers and to deploy Kubernetes releases with
Helmfile. Which TWO native component types does it use? (Select TWO)

- a) `pulumi`
- **b) `packer`** <-
- c) `cdk`
- **d) `helmfile`** <-
- e) `serverless`

> **Explanation:** Packer components build machine images, and Helmfile components deploy releases to Kubernetes, and
> both are native Atmos component types. Pulumi, CDK and Serverless are not native types; a team can only add them as
> custom component types through custom commands.

---

### Question 29
<!-- objective: 2.3 -->

The platform team wants to record `owner_team: payments` for the `app-db` component so that CI tooling can read it
from `atmos describe component`. The value must not reach Terraform, neither as an input variable nor as an
environment variable. Which section should hold it?

- a) `vars`
- **b) `settings`** <-
- c) `env`
- d) `backend`

> **Explanation:** The `settings` section holds free-form data for integrations and tooling, and Atmos shows it in
> describe output without passing it to Terraform. Keys in `vars` become input variables, keys in `env` are exported
> to the Terraform process, and `backend` configures where state is stored.

---

### Question 30
<!-- objective: 4.2 -->

Which command shows only the `vars` section of `app-db` in every stack?

- a) `atmos describe component app-db --sections vars`
- **b) `atmos describe stacks --components app-db --sections vars`** <-
- c) `atmos list stacks -c app-db --query .vars`
- d) `atmos describe stacks --query app-db.vars --all`

> **Explanation:** The describe stacks command covers every stack, `--components` filters it to `app-db`, and
> `--sections vars` keeps only that section. Describe component needs a single stack and has no `--sections` flag,
> list stacks prints stack names rather than component sections, and describe stacks has no `--all` flag.

---

### Question 31
<!-- objective: 1.2 -->

An engineer runs `atmos --config-path /repo/config describe stacks` from `/home/dev`. The file
`/repo/config/atmos.yaml` contains `base_path: ".."` and `stacks.base_path: "stacks"`. Where does Atmos look for
stack manifests?

- a) `/repo/config/stacks`
- **b) `/repo/stacks`** <-
- c) `/home/dev/stacks`
- d) `/home/stacks`

> **Explanation:** A `base_path` that starts with `.` or `..` is resolved relative to the folder of the `atmos.yaml`
> that sets it, so `..` points to `/repo`, and `stacks.base_path` is relative to that. The config folder itself is
> not the base, and paths in the configuration do not depend on the directory Atmos runs from.

---

### Question 32
<!-- objective: 6.3 -->

The `app-db` component stores its state in a `pg` (PostgreSQL) backend. The `cache` component needs the `endpoint`
output of `app-db`. Which YAML function can read it?

- a) `!terraform.state`, because it reads every backend type directly
- **b) `!terraform.output`, because it runs Terraform to read the output** <-
- c) `!include`, because it loads the state file of another component
- d) `!exec`, because only shell scripts can connect to a `pg` backend

> **Explanation:** The `!terraform.state` function reads state directly only from `local`, `s3`, `gcs` and `azurerm`
> backends, so for a `pg` backend the `!terraform.output` function, which runs Terraform, is the option. The
> `!include` function reads files rather than backend state, and `!exec` is not required for any backend.

---

### Question 33
<!-- objective: 3.4 -->

In the stack `prod-use1`, the `network` component sets `metadata.locked: true`. Which command still runs?

- **a) `atmos terraform plan network -s prod-use1`** <-
- b) `atmos terraform apply network -s prod-use1`
- c) `atmos terraform deploy network -s prod-use1`
- d) `atmos terraform destroy network -s prod-use1`

> **Explanation:** A locked component can still be read and planned, but Atmos refuses commands that would change it,
> such as apply, deploy, destroy, import and state changes. Planning shows what would change without modifying
> infrastructure, so it is allowed.

---

### Question 34
<!-- objective: 2.5 fixture: q0094 -->

The stack `dev` imports `teams/platform` (which imports the `network` component) and `teams/data` (which imports the
`cache` component). The data team wants every Terraform component it imports to run with OpenTofu (`tofu`), while
`network` keeps using `terraform`. Which `teams/data.yaml` does this?

- a)
```yaml
import:
  - catalog/cache
terraform:
  command: tofu
```
- b)
```yaml
import:
  - catalog/cache
settings:
  command: tofu
```
- **c)** <-
```yaml
import:
  - catalog/cache
terraform:
  overrides:
    command: tofu
```
- d)
```yaml
import:
  - catalog/cache
vars:
  command: tofu
```

> **Explanation:** The `terraform.overrides.command` setting applies only to the Terraform components in this manifest
> and its imports, so `cache` runs `tofu` and `network` is unaffected. A plain `terraform.command` is merged into the
> whole stack and would switch `network` too, while a `command` key under `settings` or `vars` is just data.

---

### Question 35
<!-- objective: 5.2 -->

The workflow manifest `stacks/workflows/retail.yaml` contains:

```yaml
workflows:
  deploy-data:
    stack: qa-use1
    steps:
      - command: terraform deploy app-db
      - command: terraform deploy cache
```

An engineer runs `atmos workflow deploy-data -f retail -s prod-use1`. Which TWO statements are true? (Select TWO)

- **a) Both steps run against `prod-use1`, because the command-line stack wins** <-
- b) Both steps run against `qa-use1`, because the stack in the workflow file wins over flags
- **c) Each step runs as an Atmos command, so `atmos` is not written in `command`** <-
- d) The two steps run at the same time unless `parallel: false` is set
- e) The workflow fails, because each step must set its own `stack`

> **Explanation:** The `--stack` flag of `atmos workflow` has the highest precedence, above the workflow-level and
> step-level `stack`, and a step with `command` and no `type` runs as an Atmos command. The workflow-level stack is
> only a default, steps run in order, and a workflow-level `stack` is enough for its steps.

---

### Question 36
<!-- objective: 2.2 fixture: q0096 -->

`atmos.yaml` sets `settings.list_merge_strategy: append`. The catalog sets `allowed_cidrs: [10.0.0.0/16]` for
`cache`, and the qa stack imports the catalog and sets `allowed_cidrs: [10.50.0.0/16]` for the same component.
What is the merged `allowed_cidrs`?

- **a) `[10.0.0.0/16, 10.50.0.0/16]`** <-
- b) `[10.50.0.0/16, 10.0.0.0/16]`
- c) `[10.50.0.0/16]`
- d) `[10.0.0.0/16]`

> **Explanation:** With the `append` strategy, lists are concatenated and the items of the higher-priority manifest,
> here the importing stack, are added after the earlier ones. Putting the stack's items first is not how `append`
> orders them, and keeping only one list is the behavior of the default `replace` strategy, which is not in effect.

---

### Question 37
<!-- objective: 4.3 -->

Which command lists only the abstract base components, such as `app-db/defaults`, defined in the stacks?

- a) `atmos list components --abstract=only`
- b) `atmos list stacks --type abstract`
- c) `atmos describe stacks --components abstract`
- **d) `atmos list components --type abstract`** <-

> **Explanation:** The list components command filters by component type with `--type`, which accepts `real` (the
> default), `abstract` or `all`. The `--abstract` flag is a boolean that adds abstract components to the real ones,
> list stacks has no `--type` flag, and `--components abstract` filters describe stacks by a component named
> `abstract`.

---

### Question 38
<!-- objective: 1.3 -->

`atmos.yaml` sets `stacks.included_paths: ["orgs/**/*"]`. The output of `atmos list stacks` contains an entry built
from `orgs/retail/prod/_defaults.yaml`, a file that only holds shared defaults for imports. How should the team fix
this?

- a) Rename the file to `defaults.yaml`, which Atmos never treats as a stack
- b) Move the imports of the file into `atmos.yaml` under `stacks.imports`
- **c) Add a glob that matches `_defaults.yaml` files to `stacks.excluded_paths`** <-
- d) Set `metadata.type: abstract` at the top level of the `_defaults.yaml` file

> **Explanation:** Every file matched by `included_paths` is a top-level stack unless `excluded_paths` removes it, so
> excluding the `_defaults.yaml` files keeps those files importable but out of stack discovery. The `_defaults` name is a
> convention with no special handling, `stacks.imports` is not a CLI setting, and `metadata.type` cannot be set at
> the global scope of a manifest.

---

### Question 39
<!-- objective: 3.3 -->

The catalog defines `app-db/defaults` with `metadata.type: abstract`. An engineer runs
`atmos terraform plan app-db/defaults -s qa-use1`. What happens?

- a) Atmos plans it like any other component in the stack
- b) Atmos plans every component that inherits from it
- **c) Atmos refuses, because abstract components cannot be provisioned** <-
- d) Atmos plans it, but refuses the apply that follows

> **Explanation:** An abstract component exists only to be inherited, so Atmos rejects plan, apply, deploy and
> workspace commands for it with an error. It is not planned like a real component, Atmos does not fan out to the
> components that inherit from it, and the refusal already happens at the plan step.

---

### Question 40
<!-- objective: 6.4 fixture: q0100 -->

The catalog manifest `catalog/app-db/defaults.yaml` contains:

```yaml
vars:
  stage: dev
components:
  terraform:
    app-db:
      vars:
        identifier: "retail-{{ .vars.stage }}-app-db"
```

The prod stack imports it and sets `vars.stage: prod`. Templates keep their default settings. What is
`identifier` for `app-db` in the prod stack?

- a) `retail-dev-app-db`, because the template is rendered when the catalog file is imported
- **b) `retail-prod-app-db`** <-
- c) `retail-{{ .vars.stage }}-app-db`, because templates are not rendered in `vars`
- d) An error, because `stage` is set in two manifests

> **Explanation:** Go templates in stack manifests are rendered as the last step, after all imports are deep-merged,
> using the final component configuration, in which the stack's `stage: prod` has replaced the catalog's `dev`. Only
> templated imports with a `context` are rendered at import time, `vars` support templates, and setting a key in two
> manifests is normal merging.

---

### Question 41
<!-- objective: 4.4 -->

The team keeps a customized copy of the Atmos manifest JSON Schema at `schemas/retail-manifest.json` and wants one
validation run to use it. Which command does this?

- a) `atmos validate stacks --schema schemas/retail-manifest.json`
- b) `atmos validate stacks --schema-path schemas/retail-manifest.json`
- c) `atmos validate stacks --jsonschema schemas/retail-manifest.json`
- **d) `atmos validate stacks --schemas-atmos-manifest schemas/retail-manifest.json`** <-

> **Explanation:** The `--schemas-atmos-manifest` flag points validate stacks at a JSON Schema file or URL for one run,
> overriding `schemas.atmos.manifest` in `atmos.yaml` and the embedded default. The `--schema`, `--schema-path` and
> `--jsonschema` flags do not exist on this command.

---

### Question 42
<!-- objective: 2.4 -->

A stack manifest must make `region: us-east-1` available as a Terraform input variable of the `network` component,
without setting it on the component itself. Which TWO placements achieve this? (Select TWO)

- **a) A global `vars` section at the top level of the manifest** <-
- b) A `helmfile.vars` section in the same manifest
- **c) A `terraform.vars` section in the same manifest** <-
- d) A global `settings` section at the top level of the manifest
- e) A `terraform.env` section in the same manifest

> **Explanation:** Global `vars` reach every component, and `terraform.vars` reaches every Terraform component, so both
> pass `region` to `network`. The `helmfile.vars` section applies only to Helmfile components, `settings` is not
> passed to Terraform as input, and `terraform.env` sets environment variables instead of input variables.

---

### Question 43
<!-- objective: 5.3 -->

A custom command in `atmos.yaml` is defined as follows:

```yaml
commands:
  - name: cache-flush
    description: Flush the cache cluster of one stage
    flags:
      - name: stage
        description: Stage to flush
        required: true
    steps:
      - echo "Flushing cache in <stage>"
```

Which expression replaces `<stage>` with the value passed as `--stage`?

- a) `{{ .Arguments.stage }}`
- **b) `{{ .Flags.stage }}`** <-
- c) `{{ .vars.stage }}`
- d) `${flags.stage}`

> **Explanation:** Custom command flags are available in steps as `{{ .Flags.<name> }}`. The `.Arguments` map holds
> positional arguments, `.vars` is a stack section that custom commands do not see by default, and `${flags.stage}`
> is not a template syntax Atmos renders.

---

### Question 44
<!-- objective: 3.5 -->

Every Terraform component in every retail stack should store its state in S3. Where is `backend_type: s3` set once
for all of them?

- a) In `atmos.yaml`, under `components.terraform.backend_type`
- b) In the global `vars` section of each stack, as `backend_type: s3`
- **c) Under `terraform` in an org `_defaults.yaml` that every stack imports** <-
- d) In the `settings` section of each component, next to its variables

> **Explanation:** The `backend_type` and `backend` sections can be set at the component-type level under `terraform`,
> and placing them in an org-wide defaults manifest that every stack imports applies them to all Terraform components.
> The CLI configuration has no `backend_type` key, and a `backend_type` under `vars` or `settings` is plain data
> that does not configure the backend.

---

### Question 45
<!-- objective: 4.1 -->

In CI, the team wants to plan only the components whose configuration or code changed compared with the target
branch. Which command does this?

- **a) `atmos terraform plan --affected`** <-
- b) `atmos terraform plan --changed`
- c) `atmos terraform plan --all --diff`
- d) `atmos terraform plan --modified-only`

> **Explanation:** The `--affected` flag selects the components affected by the changes in the current branch and
> plans them in dependency order. The `--changed`, `--diff` and `--modified-only` flags do not exist on
> `atmos terraform plan`.

---

### Question 46
<!-- objective: 1.4 -->

The retail `atmos.yaml` imports a shared guardrails fragment. If the fragment cannot be loaded, configuration loading
must stop with an error instead of continuing. Which import entry guarantees this?

- a) `- "shared/guardrails.yaml"`
- b) `- path: "shared/guardrails.yaml"` with `skip_if_missing: true`
- c) `- path: "shared/guardrails.yaml"` with `when: ci`
- **d) `- path: "shared/guardrails.yaml"` with `skip_if_missing: false`** <-

> **Explanation:** An object entry with `skip_if_missing: false` is required, so a fragment that cannot be resolved
> or merged aborts configuration loading. A plain string entry is optional and only logs a warning,
> `skip_if_missing: true` opts back into warn-and-skip, and `when: ci` only controls whether the import is attempted.

---

### Question 47
<!-- objective: 2.6 fixture: q0107 -->

The catalog manifest and the qa stack manifest contain:

```yaml
# catalog/app-db/defaults.yaml
locals:
  engine: postgres
components:
  terraform:
    app-db:
      vars:
        engine: "{{ .locals.engine }}"
```

```yaml
# deploy/qa.yaml
import:
  - catalog/app-db/defaults
vars:
  stage: qa
components:
  terraform:
    app-db:
      vars:
        parameter_group: "{{ .locals.engine }}-qa"
```

What is `parameter_group` for `app-db` in the qa stack?

- a) `postgres-qa`, because locals are inherited through imports
- b) An error that names the undefined local
- **c) `<no value>-qa`** <-
- d) `{{ .locals.engine }}-qa`, left unrendered

> **Explanation:** Locals are file-scoped: the catalog's `engine` local is resolved inside the catalog file, where
> `vars.engine` becomes `postgres`, but it is not visible in `deploy/qa.yaml`. The Go template there renders the
> missing value as `<no value>` rather than failing or leaving the expression as text, so use `vars` for values that
> must cross file boundaries.

---

### Question 48
<!-- objective: 3.6 fixture: q0108 -->

The `app-db` component in the stack `prod-use1` must keep using an existing Terraform workspace named
`retail-prod-db`. Which setting does this?

- a) `vars.terraform_workspace: retail-prod-db`
- b) `settings.terraform_workspace: retail-prod-db`
- **c) `metadata.terraform_workspace: retail-prod-db`** <-
- d) `backend.workspace_key_prefix: retail-prod-db`

> **Explanation:** The `metadata.terraform_workspace` field overrides the computed workspace name with a literal
> value. A `terraform_workspace` key under `vars` or `settings` is ordinary data, and `workspace_key_prefix` changes
> the folder of the state in the S3 bucket, not the workspace name.

---

### Question 49
<!-- objective: 4.2 -->

Which THREE statements about flags of `atmos describe component cache -s qa-use1` are correct? (Select THREE)

- **a) `--provenance` annotates where each value was defined** <-
- b) `--merge=false` prints each manifest's values without deep merging
- **c) `--process-templates=false` shows Go templates before they are rendered** <-
- d) `--resolve-imports=false` skips the files listed under `import`
- **e) `--skip=terraform.output` leaves that YAML function unevaluated** <-
- f) `--sections vars` limits the output to the `vars` section

> **Explanation:** The `--provenance` flag shows the file and line each value came from, `--process-templates=false`
> prints the configuration before template rendering, and `--skip` disables one YAML function. The describe
> component command has no `--merge` or `--resolve-imports` flag, and `--sections` belongs to describe stacks.

---

### Question 50
<!-- objective: 6.1 fixture: q0110 -->

The dev stack manifest contains:

```yaml
components:
  terraform:
    network:
      vars:
        availability_zones: !exec echo '["us-east-1a", "us-east-1b"]'
```

What is `availability_zones` for `network`?

- **a) A list with the two zone names** <-
- b) The string `["us-east-1a", "us-east-1b"]`
- c) An error, because `!exec` returns only plain strings
- d) The command text `echo '["us-east-1a", "us-east-1b"]'`

> **Explanation:** When a script prints a JSON-encoded list or map, `!exec` decodes it into the matching YAML type, so
> the variable is a list of two zones. The JSON text is not kept as a string, complex types are supported, and Atmos
> runs the command instead of storing its text.

---

### Question 51
<!-- objective: 5.1 -->

A `vendor.yaml` source is defined as follows:

```yaml
- component: cache
  source: github.com/acme-retail/terraform-components//cache?ref={{.Version}}
  version: 1.4.0
  targets:
    - "components/terraform/{{ .Component }}/{{ .Version }}"
```

Where does `atmos vendor pull -c cache` write the files?

- a) `components/terraform/cache`
- **b) `components/terraform/cache/1.4.0`** <-
- c) `vendor/cache/1.4.0`
- d) `components/terraform/1.4.0/cache`

> **Explanation:** Targets support Go templates with `{{ .Component }}` and `{{ .Version }}`, so the files land in
> a versioned folder under the component name. The version is not dropped, Atmos does not add its own `vendor`
> folder, and the template places the component name before the version.

---

### Question 52
<!-- objective: 1.1 -->

What does Atmos do when an engineer runs `atmos terraform plan app-db -s qa-use1`?

- a) It converts the stack YAML for `app-db` into new Terraform code and plans that code
- b) It copies the `app-db` root module into the stack folder and plans the copy
- c) It runs `terraform plan` with only the variables written in the `qa-use1` manifest file itself
- **d) It merges the stack configuration, writes the varfile and backend, and runs Terraform** <-

> **Explanation:** Atmos deep-merges imports and inheritance into the final configuration of `app-db` in `qa-use1`,
> writes the variables file and backend configuration for the root module, and then runs Terraform in the component
> folder. It does not generate Terraform code, does not copy the module per stack, and does not ignore the
> imported manifests.

---

### Question 53
<!-- objective: 2.1 fixture: q0113 -->

The file `stacks/catalog/cache/cluster.yaml.tmpl` contains:

```yaml
components:
  terraform:
    cache/{{ .name }}:
      metadata:
        component: cache
      vars:
        cluster_name: "retail-{{ .name }}"
        node_type: "{{ .node_type }}"
```

Which import in the prod stack creates `cache/sessions` from this file?

- a)
```yaml
import:
  - catalog/cache/cluster.yaml.tmpl
vars:
  name: sessions
  node_type: cache.r6g.large
```
- b)
```yaml
import:
  - path: catalog/cache/cluster.yaml.tmpl
    vars:
      name: sessions
      node_type: cache.r6g.large
```
- c)
```yaml
import:
  - path: catalog/cache/cluster.yaml.tmpl
    locals:
      name: sessions
      node_type: cache.r6g.large
```
- **d)** <-
```yaml
import:
  - path: catalog/cache/cluster.yaml.tmpl
    context:
      name: sessions
      node_type: cache.r6g.large
```

> **Explanation:** A templated import receives its template variables from the `context` map of the import entry, and
> the same file can be imported again with another `context` for a second cluster. Stack `vars` are not the context
> of an import template, and `vars` or `locals` keys inside an import entry are not import fields.

---

### Question 54
<!-- objective: 3.1 -->

The `app-db` root module has no `backend.tf` file. The stacks define `backend_type: s3` and a `backend.s3` section,
and `auto_generate_backend_file` keeps its default. What happens on `atmos terraform plan app-db -s dev-use1`?

- **a) Atmos writes `backend.tf.json` into the component folder from the stack config** <-
- b) Terraform keeps local state, because the module itself declares no backend
- c) Atmos fails, because each root module must declare its own backend block
- d) Atmos passes the backend only as `-backend-config` flags to `terraform plan`

> **Explanation:** With `auto_generate_backend_file` enabled, the default, Atmos generates `backend.tf.json` in the
> component folder from the merged `backend` and `backend_type` sections. The root module therefore needs no backend
> block of its own, state does not fall back to local, and the backend is not passed as plan flags.

---

### Question 55
<!-- objective: 2.3 -->

To skip `cache` in the dev stack, an engineer adds `enabled: false` under the `vars` of the `cache` component. The
command `atmos terraform apply cache -s dev` still runs Terraform. Why?

- a) The value must be quoted as the string `"false"` to take effect
- b) Variables named `enabled` are reserved by Atmos and silently ignored
- **c) Keys in `vars` are Terraform inputs; skipping needs `metadata.enabled`** <-
- d) The dev stack must also set `locked: true` in the `settings` section

> **Explanation:** Everything under `vars` is passed to Terraform as an input variable, while Atmos itself decides
> whether to run a component from `metadata.enabled`. Quoting the value does not change this, Atmos reserves no
> variable names in `vars`, and `locked` is a `metadata` field that blocks changes rather than skipping the
> component.

---

### Question 56
<!-- objective: 4.5 -->

Which TWO flags are global flags that work with any Atmos command? (Select TWO)

- **a) `--logs-level`** <-
- b) `--from-plan`
- c) `--stack`
- **d) `--chdir`** <-
- e) `--sections`

> **Explanation:** The `--logs-level` and `--chdir` flags are core global flags available on every command. The
> `--from-plan` flag belongs to Terraform apply and deploy, `--stack` is defined by the commands that work on a stack,
> and `--sections` belongs to describe stacks.

---

### Question 57
<!-- objective: 6.3 -->

A component in the stack `prod-use2` needs the `endpoint` output of the `cache` component in the stack `prod-use1`.
Which expression reads it with `!terraform.state`?

- a) `!terraform.state prod-use1 cache .endpoint`
- b) `!terraform.state cache.endpoint -s prod-use1`
- **c) `!terraform.state cache prod-use1 .endpoint`** <-
- d) `!terraform.state cache .endpoint prod-use1`

> **Explanation:** The three-argument form is the component, then the stack, then the output name or yq expression.
> Putting the stack first, placing it after the expression, or using a CLI-style `-s` flag does not match the function
> signature.

---

### Question 58
<!-- objective: 5.3 fixture: q0118 -->

The data team wants to add the command `atmos db-snapshot` without editing the main `atmos.yaml`. Which approach makes
the command available?

- a) Add a `commands` list to `stacks/catalog/app-db/defaults.yaml`
- b) Add a `db-snapshot` workflow under the workflows base path
- c) Add the command to `vendor.yaml` under the `spec.commands` key
- **d) Add a `commands` list to a YAML file in the `.atmos.d/` folder** <-

> **Explanation:** Atmos automatically merges the configuration fragments in `.atmos.d/` into the CLI configuration, so
> a `commands` list there defines new custom commands. Stack manifests do not define CLI commands, a workflow runs
> with `atmos workflow db-snapshot` rather than as its own command, and `vendor.yaml` only lists sources to download.

---

### Question 59
<!-- objective: 5.2 -->

The `deploy-retail` workflow in `stacks/workflows/retail.yaml` failed at the step named `apply-cache`. Which command
runs the workflow again starting from that step?

- a) `atmos workflow deploy-retail -f retail --step apply-cache`
- **b) `atmos workflow deploy-retail -f retail --from-step apply-cache`** <-
- c) `atmos workflow deploy-retail -f retail --resume apply-cache`
- d) `atmos workflow deploy-retail -f retail --continue-from apply-cache`

> **Explanation:** The `--from-step` flag starts a workflow at the named step and skips the steps before it. The
> `--step`, `--resume` and `--continue-from` flags do not exist on `atmos workflow`.

---

### Question 60
<!-- objective: 2.2 fixture: q0120 -->

The catalog file `catalog/app-db/defaults.yaml` sets `instance_class: db.t3.medium` and `allocated_storage: 50` for
`app-db`, and `catalog/app-db/large.yaml` sets `instance_class: db.r6g.xlarge`. The prod stack contains:

```yaml
import:
  - catalog/app-db/large
  - catalog/app-db/defaults
vars:
  stage: prod
```

What is `instance_class` for `app-db` in the prod stack?

- a) `db.r6g.xlarge`, because the first import in the list wins
- b) An error, because two imported manifests set `instance_class`
- c) `db.r6g.xlarge`, because imports are merged in alphabetical order
- **d) `db.t3.medium`** <-

> **Explanation:** Imports are deep-merged in the order they are listed, so `defaults` is merged after `large` and its
> `instance_class` wins. The first import does not take precedence, two imports setting the same key is ordinary
> merging, and Atmos keeps the listed order rather than sorting the files by name.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c      | 2 | d      | 3 | b      |
| 4 | b      | 5 | a      | 6 | a,d    |
| 7 | a      | 8 | a      | 9 | b      |
| 10 | a     | 11 | d     | 12 | c     |
| 13 | a,c   | 14 | d     | 15 | c     |
| 16 | a     | 17 | d     | 18 | c     |
| 19 | c     | 20 | a,c,e | 21 | d     |
| 22 | a     | 23 | a     | 24 | b     |
| 25 | a     | 26 | b     | 27 | d     |
| 28 | b,d   | 29 | b     | 30 | b     |
| 31 | b     | 32 | b     | 33 | a     |
| 34 | c     | 35 | a,c   | 36 | a     |
| 37 | d     | 38 | c     | 39 | c     |
| 40 | b     | 41 | d     | 42 | a,c   |
| 43 | b     | 44 | c     | 45 | a     |
| 46 | d     | 47 | c     | 48 | c     |
| 49 | a,c,e | 50 | a     | 51 | b     |
| 52 | d     | 53 | d     | 54 | a     |
| 55 | c     | 56 | a,d   | 57 | c     |
| 58 | d     | 59 | b     | 60 | d     |
