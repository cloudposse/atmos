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

A retail company moves its existing `app-db` Terraform root module, which already declares its inputs as variables,
into `components/terraform/app-db` to manage it with Atmos. What must change in the Terraform code itself?

- a) Add a `provider "atmos"` block so that Terraform can read the stack values
- b) Rename every variable to match the keys used in the stack manifests
- **c) Nothing, because Atmos components are standard Terraform root modules** <-
- d) Replace the variable blocks with an `atmos.tf.yaml` file that lists the inputs

> **Explanation:** Atmos components are plain Terraform code with no special syntax, and Atmos passes the stack
> values to the existing variables when it runs Terraform. There is no Atmos provider and no YAML replacement for
> variable blocks, and the stacks adapt to the module's variable names rather than the module being renamed to fit
> the stacks.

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

The Gomplate data sources used by the templates of the dev stack need a 7-second timeout, and only the dev stack
should get it. Where should the team configure this timeout?

- a) In `vars.templates` of the dev stack, next to the input variables
- **b) In `settings.templates.settings` of the dev stack manifest** <-
- c) In `metadata.templates` of each component in the dev stack
- d) In `terraform.templates` of the dev stack, beside `terraform.vars`

> **Explanation:** Stack manifests configure templating in `settings.templates.settings`, which uses the schema of
> `templates.settings` in `atmos.yaml` and is deep-merged from every scope, so a dev manifest can set
> `gomplate.timeout` for that stack only. Keys under `vars` are Terraform inputs, and neither `metadata` nor the
> `terraform` section accepts a `templates` key, so `atmos validate stacks` rejects both.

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

In the dev stack, the `cache` component sets `metadata.enabled: false`. A pull request changes only the `vars` of
`cache` in the dev stack manifest. What does `atmos describe affected` report for `cache` in dev?

- **a) Nothing, because disabled components are left out of the affected output** <-
- b) `cache` with the reason `stack.vars`, because its `vars` changed
- c) `cache` with the reason `stack.metadata`, because it is disabled
- d) An error, because a disabled component cannot be compared

> **Explanation:** The describe affected command never lists components with `metadata.enabled: false`, just as it
> leaves out abstract components, so the change to `cache` produces no entry. The `stack.vars` reason applies only to
> enabled components, being disabled is not itself a `stack.metadata` change in this pull request, and a disabled
> component is skipped rather than reported as an error.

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

The stack `prod-use1` imports only `teams/data`. Both catalog files set `backup_retention_days: 7`, and the data team
keeps its overrides in a separate manifest that it imports:

```yaml
# teams/data-overrides.yaml
overrides:
  vars:
    backup_retention_days: 14
```

```yaml
# teams/data.yaml
import:
  - catalog/network
  - teams/data-overrides
  - catalog/app-db
```

What values of `backup_retention_days` does Atmos compute in `prod-use1`?

- **a) `app-db` gets 14 and `network` keeps 7** <-
- b) Both components get 14, because the imported overrides cover the whole file
- c) Both components keep 7, because overrides in an imported file apply to nothing
- d) `network` gets 14 and `app-db` keeps 7, because overrides reach earlier imports

> **Explanation:** Overrides that come from an imported manifest apply only to the components imported after that
> manifest, so `app-db` gets 14 while `network`, imported before it, keeps 7. Imported overrides do not cover the
> whole importing file the way inline overrides do, they are not ignored, and they never reach backwards to imports
> listed earlier.

---

### Question 11
<!-- objective: 6.1 fixture: q0071 -->

The variable `RETAIL_API_TOKEN` is not set in the shell that runs Atmos, and no `env` section of the qa stack
defines it. The qa stack contains:

```yaml
vars:
  stage: qa
components:
  terraform:
    cache:
      vars:
        auth_token: !env RETAIL_API_TOKEN
```

What is the value of `auth_token` for `cache` in the qa stack?

- a) `null`, and Atmos leaves the key out of the varfile
- b) The literal text `!env RETAIL_API_TOKEN`
- c) An error, because the variable has no default value
- **d) An empty string, and Atmos logs a warning** <-

> **Explanation:** Called with only a name, `!env` returns an empty string when neither the component's merged `env`
> section nor the OS environment has the variable, and Atmos logs a warning that a default would silence. The result
> is not `null` and the key stays in the configuration, the tag is evaluated instead of being kept as text, and a
> missing variable without a default is not an error.

---

### Question 12
<!-- objective: 3.6 fixture: q0072 -->

The stack `prod-use1` keeps the state of its Terraform components with the Terraform HTTP backend:

```yaml
terraform:
  backend_type: http
  backend:
    http:
      address: https://state.example.com/retail/cache
components:
  terraform:
    cache:
      vars:
        name: catalog
```

`atmos.yaml` does not set `workspaces_enabled`. Which Terraform workspace does `cache` use in `prod-use1`?

- a) `prod-use1`
- b) `prod-use1-cache`
- **c) `default`** <-
- d) `cache`

> **Explanation:** The HTTP backend does not support workspaces, so Atmos detects it, does not create or select a
> workspace, and Terraform runs in the `default` workspace. The stack name `prod-use1` is the workspace only for
> backends that support workspaces, the stack name joined with the component name is used for derived components, and
> the component name alone is never the workspace.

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

The catalog template `stacks/catalog/cache/cluster.yaml.tmpl` is not valid YAML until Atmos renders it:

```yaml
components:
  terraform:
    cache/{{ .name }}:
      metadata:
        component: cache
      vars:
        {{- if .multi_az }}
        num_cache_nodes: 2
        {{- end }}
        node_type: "{{ .node_type }}"
```

The qa stack imports it with `path: catalog/cache/cluster.yaml.tmpl` and a `context` that sets `name`, `multi_az`
and `node_type`. What does `atmos validate stacks` report?

- a) An error that `cluster.yaml.tmpl` is not a valid YAML stack manifest
- b) An error, because a stack can import only files that end in `.yaml`
- c) A warning that the template uses placeholders without default values
- **d) No error, because the YAML check skips files that end in `.tmpl`** <-

> **Explanation:** The validate stacks command leaves template files (`.tmpl`, `.yaml.tmpl`, `.yml.tmpl`) out of its
> file-by-file YAML check, because they may be invalid YAML before rendering, and the qa stack still renders the import
> with its context. The same content in a plain `.yaml` file would fail that check. Stacks can import `.tmpl` files,
> and Atmos does not warn about placeholders that lack defaults.

---

### Question 18
<!-- objective: 5.1 fixture: q0078 -->

The retail `vendor.yaml` has grown long. The team moves the `cache` source into `vendor/storage.yaml` and the
`network` source into `vendor/networking.yaml`, two vendor manifests of their own. `atmos vendor pull`, run from the
folder that holds `vendor.yaml`, must still process both sources. What should `vendor.yaml` contain?

- a) `spec.sources` entries with `source: vendor/storage.yaml`
- b) `spec.include` with the paths of the two manifests
- **c) `spec.imports` with `vendor/storage` and `vendor/networking`** <-
- d) `metadata.depends_on` with the names of the two vendor manifests

> **Explanation:** The `spec.imports` list of a vendor manifest loads other vendor manifests (the `.yaml` extension is
> optional), and vendor pull processes their sources in order as if they were in the main file. A `source` names the
> artifact to download rather than another manifest, and vendor manifests have no `spec.include` key or
> `metadata.depends_on` field.

---

### Question 19
<!-- objective: 1.4 -->

The repository root holds `atmos.yaml`, and there is no Atmos configuration in the subfolders. A script exports
`ATMOS_CLI_CONFIG_PATH=.` and runs `atmos list stacks` from `components/terraform/app-db`. What happens?

- a) Atmos ignores the variable, because `.` names no folder that holds `atmos.yaml`
- b) Atmos still loads the root file, because the Git root is searched in every case
- **c) Atmos does not search parent folders, so the root `atmos.yaml` is not loaded** <-
- d) Atmos merges the root file with the defaults and lists the stacks it finds there

> **Explanation:** Setting `ATMOS_CLI_CONFIG_PATH` to any value, even `.`, turns off the parent directory search, so
> Atmos uses only the given path and never reaches the root configuration. The variable is honored even when the
> folder has no `atmos.yaml`, and neither the Git root search nor a merge with the root file happens while it is
> set.

---

### Question 20
<!-- objective: 2.2 fixture: q0080 -->

The stack `prod-use1` imports `mixins/maintenance` and then `catalog/app-db/prod`, and the catalog file imports
`catalog/app-db/defaults` itself. Each block below shows the sections that a file sets for the `app-db` component:

```yaml
# mixins/maintenance.yaml
vars: {backup_window: "01:00-02:00"}
# catalog/app-db/defaults.yaml
vars: {instance_class: db.t3.medium, backup_window: "03:00-04:00"}
env: {TZ: UTC, LOG_FORMAT: json}
# catalog/app-db/prod.yaml (imports catalog/app-db/defaults)
vars: {instance_class: db.r6g.large}
env: {LOG_FORMAT: logfmt}
```

Which THREE statements describe the merged `app-db` configuration? (Select THREE)

- **a) `backup_window` is `03:00-04:00`, from the nested defaults file** <-
- b) `backup_window` is `01:00-02:00`, from `mixins/maintenance`
- **c) `instance_class` is `db.r6g.large`** <-
- d) `instance_class` is `db.t3.medium`, because nested imports are merged last
- **e) `env` has both `TZ: UTC` and `LOG_FORMAT: logfmt`** <-
- f) `env` has only `LOG_FORMAT: logfmt`, the value from `catalog/app-db/prod`

> **Explanation:** Atmos processes each import recursively at its place in the list, so `catalog/app-db/defaults` is
> merged right before `catalog/app-db/prod` and after `mixins/maintenance`, which lets it override the mixin's backup
> window. The prod catalog is merged after its own import, so its `instance_class` wins, and the `env` maps merge key
> by key. Nested imports are not merged last, and the earlier mixin does not keep its value.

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

The stack `prod-use1` sets `terraform.backend_type: s3` with a bucket and a region, and the team has moved the
`app-db` root module into a versioned folder:

```yaml
components:
  terraform:
    app-db:
      metadata:
        component: app-db/v2
        name: app-db
      vars:
        engine: postgres
```

The backend does not set `workspace_key_prefix`. Which `workspace_key_prefix` does Atmos generate for `app-db`?

- **a) `app-db`, from `metadata.name`, so a version upgrade keeps the state path** <-
- b) `app-db-v2`, from `metadata.component`, with the slash replaced by a dash
- c) `app-db/v2`, the folder of the root module under the components base path
- d) `prod-use1-app-db`, the stack name joined with the component name

> **Explanation:** When the backend does not set `workspace_key_prefix`, Atmos takes it from `metadata.name`, then
> `metadata.component`, then the Atmos component name, so here it is `app-db` and moving to `app-db/v3` later does not
> move the state. `app-db-v2` is what Atmos generates only when `metadata.name` is missing, the folder path with its
> slash is not used as the prefix by default, and joining the stack and component names is how Terraform workspaces
> of derived components are named, not the key prefix.

---

### Question 23
<!-- objective: 4.5 fixture: q0083 -->

The retail `atmos.yaml` sets `components.terraform.command: terraform`. For CI only, the file `ci.yaml` next to it
contains just `components.terraform.command: tofu`. A CI job runs:

```bash
atmos --config atmos.yaml --config ci.yaml terraform plan app-db -s dev
```

Which binary does Atmos run for the plan?

- **a) `tofu`, because `ci.yaml` is merged after `atmos.yaml`** <-
- b) `terraform`, because the first `--config` file wins
- c) `terraform`, because `ci.yaml` lacks the other settings
- d) An error, because `--config` can appear only once per run

> **Explanation:** The global `--config` flag can be repeated, and Atmos deep-merges the files in order, so a later
> file overrides the keys it sets and keeps the rest from earlier files. The first file does not win, an override
> file does not need to repeat the other settings, and passing the flag more than once is the documented way to layer
> configuration files.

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

The `app-db` component calls two small local Terraform modules, `params` and `alarms`, that no other component uses.
Where does the Atmos convention keep them?

- **a) In `components/terraform/app-db/modules/`, inside the component** <-
- b) In `components/terraform/params` and `components/terraform/alarms`
- c) In `stacks/catalog/app-db/modules/`, next to the catalog manifest
- d) In a `modules` section of `app-db` in each stack manifest

> **Explanation:** By convention, the local submodules (child modules) of a component live in a `modules/` subfolder of
> that component, and the root module calls them with a relative source. Folders directly under
> `components/terraform` are treated as components, each with its own state, the stacks folder holds YAML
> configuration rather than Terraform code, and a stack manifest has no `modules` section.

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

After every `atmos terraform apply` of the `app-db` component, Atmos itself must write the `endpoint` output to an
SSM Parameter Store store, with no wrapper script. Which section of the `app-db` component configures this?

- a) `vars`
- **b) `hooks`** <-
- c) `env`
- d) `settings`

> **Explanation:** The `hooks` section runs actions at lifecycle events, and a hook of kind `store` with the event
> `after.terraform.apply` writes the selected outputs to a configured store. Keys in `vars` are Terraform inputs,
> `env` only sets environment variables for the process, and `settings` is data for integrations that triggers no
> action after an apply.

---

### Question 30
<!-- objective: 4.2 -->

The retail stacks contain both Terraform and Helmfile components. A reviewer wants the merged configuration of only
the Helmfile components, in every stack. Which command does that?

- a) `atmos describe component helmfile --all-stacks`
- **b) `atmos describe stacks --component-types helmfile`** <-
- c) `atmos list components --type helmfile --format yaml`
- d) `atmos describe stacks --sections helmfile`

> **Explanation:** The `--component-types` flag of describe stacks keeps only the components of the given types, such
> as `helmfile`, across all stacks. Describe component needs one component name and a stack, the `--type` of list
> components selects `real` or `abstract` components and prints no configuration, and `--sections` picks component
> sections such as `vars`, not a component type.

---

### Question 31
<!-- objective: 1.2 -->

An engineer runs `atmos --config-path /repo/config describe stacks` from `/home/dev`. The file
`/repo/config/atmos.yaml` contains `base_path: !cwd` and `stacks.base_path: "stacks"`. Where does Atmos look for
stack manifests?

- a) `/repo/config/stacks`
- **b) `/home/dev/stacks`** <-
- c) `/repo/stacks`
- d) `/home/stacks`

> **Explanation:** The `!cwd` function sets the base path to the directory Atmos runs from, here `/home/dev`, and
> `stacks.base_path` is joined to it. Without `!cwd`, a relative base path such as `.` would be resolved from the
> folder that holds `atmos.yaml`, which gives the config folder or the repository root instead, and nothing in this
> configuration points to the parent of the working directory.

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

In the stack `prod-use1`, the `network` component sets `metadata.locked: true`. Which of these commands does Atmos
refuse to run for `network` (resource arguments are left out)?

- **a) `atmos terraform import network -s prod-use1`** <-
- b) `atmos terraform plan network -s prod-use1`
- c) `atmos terraform output network -s prod-use1`
- d) `atmos terraform validate network -s prod-use1`

> **Explanation:** A lock blocks every subcommand that can change the component or its state: apply, deploy, destroy,
> import, taint, untaint and the `state` commands. Importing writes an existing resource into the state, so Atmos
> refuses it. Plan, output and validate only read the configuration or the state, so they still run.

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

The retail stacks are deployed and named with `stacks.name_template: "{{ .vars.stage }}"`. The team plans to change
it to `"{{ .vars.tenant }}-{{ .vars.stage }}"`, so the stack `prod` would become `retail-prod`. Which risk must it plan
for?

- a) None, because Terraform workspaces follow the manifest file paths, not the stack names
- b) Atmos keeps the old stack names as aliases, so both `-s prod` and `-s retail-prod` work
- **c) The Terraform workspaces change with the stack names, so existing state is not found** <-
- d) Only the `atmos list stacks` output changes, as Terraform never sees stack names

> **Explanation:** Atmos derives the Terraform workspace of a component from the stack name, so renaming the stacks
> moves every component to a new workspace whose state is empty until it is migrated. Workspaces are not tied to file
> paths, Atmos keeps no aliases for old stack names, and the stack name reaches Terraform through the workspace it
> selects.

---

### Question 39
<!-- objective: 3.3 fixture: q0099 -->

Besides its `vars`, the `qa` stack manifest contains:

```yaml
metadata:
  labels: {team: platform, tier: gold}
components:
  terraform:
    app-db/defaults:
      metadata: {type: abstract, labels: {team: data}}
    app-db:
      metadata: {inherits: [app-db/defaults]}
    app-db-replica:
      metadata:
        component: app-db
        inherits: [app-db/defaults]
        labels: {team: dba}
```

What are the `metadata.labels` of `app-db` and `app-db-replica`?

- a) `team: platform` and `tier: gold` for both, because stack-wide metadata wins
- b) `team: data` and `tier: gold` for both, from the base and the stack defaults
- **c) `app-db`: `team: data`, `tier: gold`; `app-db-replica`: `team: dba`, `tier: gold`** <-
- d) `team: data` for `app-db` and `team: dba` for `app-db-replica`, with no `tier`

> **Explanation:** Stack-wide `metadata` is the lowest layer, the `metadata.inherits` chain is merged on top of it, and
> the component's own `metadata` wins, with maps merged key by key. So `app-db` takes `team: data` from its base and
> `tier: gold` from the stack, and `app-db-replica` replaces only `team`. Stack-wide metadata is a default rather than
> an override, the replica's own label is not ignored, and `tier` is kept because the maps are deep-merged.

---

### Question 40
<!-- objective: 6.4 fixture: q0100 -->

The `app-db` component passes an alert text to an external monitoring tool, which fills in `{{ .host }}` itself. The
prod stack manifest contains:

```yaml
components:
  terraform:
    app-db:
      vars:
        alert_message: "Database {{`{{ .host }}`}} is down"
```

Templates keep their default settings. What does `atmos describe component app-db -s prod` show for
`alert_message`?

- a) `Database <no value> is down`, because `host` is not a stack value
- **b) `Database {{ .host }} is down`** <-
- c) The text as written, with the backticks and the outer braces kept
- d) An error, because a template cannot contain another template

> **Explanation:** Atmos renders the outer template, whose content is the raw string between the backticks, so the
> inner `{{ .host }}` reaches the varfile as text for the external tool to fill in. This escape is how Atmos passes
> templates through without rendering them: the inner token is never evaluated as a stack value, the backticks and
> outer braces are consumed by the rendering, and the nesting is valid Go template syntax.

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
  - name: lint
    description: Run tflint on the cache component
    steps:
      - tflint --chdir components/terraform/cache <extra>
```

An engineer runs `atmos lint -- --fix --format compact`. Which expression replaces `<extra>` with the arguments
written after `--`?

- a) `{{ .Arguments.extra }}`
- **b) `{{ .TrailingArgs }}`** <-
- c) `{{ .Flags.args }}`
- d) `{{ .Args }}`

> **Explanation:** Everything after a standalone `--` is passed through without being parsed by Atmos and is
> available to the steps as `{{ .TrailingArgs }}`. The `.Arguments` map holds only the positional arguments the
> command declares, `.Flags` holds only its declared flags, and `.Args` is not a field of the step template data.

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

The qa stack manifest `deploy/qa.yaml` contains:

```yaml
vars:
  stage: qa
locals:
  db_name: "{{ .locals.prefix }}-db"
  prefix: "{{ .locals.db_name }}-retail"
components:
  terraform:
    app-db:
      vars:
        identifier: "{{ .locals.db_name }}"
```

What does `atmos describe component app-db -s qa` do?

- a) Prints `identifier: -retail-db`, resolving the locals from top to bottom
- b) Prints `identifier: <no value>-db`, as an unresolved local renders empty
- **c) Fails with an error that shows the cycle `db_name -> prefix -> db_name`** <-
- d) Prints the template text `{{ .locals.prefix }}-db`, left unrendered

> **Explanation:** Atmos orders locals by their references and detects circular references, so `db_name` and
> `prefix`, which depend on each other, stop processing with an error that shows the cycle. Locals are not resolved
> in file order with empty values for the missing ones, a cycle is never rendered as `<no value>`, and the template
> is not left as text.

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
        nat_gateway_count: !exec echo 3
```

What does `atmos describe component network -s dev` show for `nat_gateway_count`?

- **a) The number `3`** <-
- b) The string `"3"`, because command output is always text
- c) An error, because `!exec` output must be JSON
- d) The text `echo 3`, as the command runs only in Terraform

> **Explanation:** Atmos runs the command while it processes the stack and assigns a simple result, such as a string,
> number or boolean, with its type, so the variable is the number `3`. The output is not forced into a string, plain
> values do not need JSON encoding (only lists and maps do), and the command runs for `describe` too, not only for
> Terraform commands.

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

Every retail stack imports `catalog/cache/defaults`. Only the PCI-scoped stacks must also import `mixins/pci`, which
raises the log retention of `cache`. Each top-level stack manifest marks itself with `metadata.labels.pci: true` or
`metadata.labels.pci: false`. Which `import` list, shared by all stacks, does this?

- a)
```yaml
import:
  - catalog/cache/defaults
  - path: mixins/pci
    context:
      pci: true
```
- b)
```yaml
import:
  - catalog/cache/defaults
  - path: mixins/pci
    if: "{{ .metadata.labels.pci }}"
```
- c)
```yaml
import:
  - catalog/cache/defaults
  - path: mixins/pci
    skip_if_missing: true
```
- **d)** <-
```yaml
import:
  - catalog/cache/defaults
  - path: mixins/pci
    when: !cel labels.pci == true
```

> **Explanation:** The `when` field of an import entry gates whether Atmos reads the file at all, and a `!cel`
> condition can read the stack-wide `metadata.labels` of the importing stack. A `context` map only feeds template
> variables to the imported file and still imports it everywhere, `if` is not an import field, and `skip_if_missing`
> only tolerates a missing file, so the mixin would be imported in every stack.

---

### Question 54
<!-- objective: 3.1 -->

The `app-db` component needs the IDs of the subnets that the `network` component creates. Both are Terraform
components in `components/terraform`. How does `app-db` get these IDs in the Atmos model?

- **a) It reads the outputs of `network` from its state, as root modules never call each other** <-
- b) It calls `components/terraform/network` in a `module` block to get the subnet IDs
- c) Atmos merges both component folders into one root module before the plan runs
- d) It imports the `network` stack manifest, so the outputs of `network` become `vars`

> **Explanation:** Each component is a root module with its own state, and a root module cannot call another root
> module, so one component reads the outputs of another through remote state. Calling the `network` folder in a
> `module` block would create a second copy of its resources, Atmos never merges component folders, and importing a
> stack manifest brings configuration, not Terraform outputs.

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

The catalog file `catalog/network/defaults.yaml` sets `availability_zones: [us-east-1a, us-east-1b]` for
`network`. `atmos.yaml` keeps the default list merge strategy. The prod stack contains:

```yaml
import:
  - catalog/network/defaults
vars:
  stage: prod
components:
  terraform:
    network:
      vars:
        availability_zones: !append [us-east-1c]
```

What is `availability_zones` for `network` in the prod stack?

- a) `[us-east-1c]`, because the stack's list replaces the imported list
- b) `[us-east-1c, us-east-1a, us-east-1b]`, because appended items go first
- c) An error, because `!append` needs `list_merge_strategy: append`
- **d) `[us-east-1a, us-east-1b, us-east-1c]`** <-

> **Explanation:** The `!append` tag makes this one list concatenate with the inherited list during the merge, with
> the inherited items first, while other lists keep the default replace behavior. Without the tag the stack's list
> would replace the imported one, the appended items follow the base items rather than lead them, and the tag works
> under any global list merge strategy.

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
