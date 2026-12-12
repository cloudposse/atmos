# Study Notes

These notes teach the 30 objectives of the Atmos Certified Associate (ACA-001), domain by domain and in objective
order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. Read the linked docs pages for each section, and try
the commands on one of the [example projects](/examples).

## 1. Atmos concepts and project configuration (15%)

### 1.1 Components and stacks

Atmos keeps infrastructure **code** apart from the **configuration** that deploys it.

- A **component** is reusable code. For Terraform or OpenTofu it is a root module, by convention under
  `components/terraform/<name>`. It holds no environment-specific values, so one VPC component serves dev and prod.
- A **stack** is YAML configuration for one environment (account, region, tenant): which components to deploy, and
  with what values. Stacks live under `stacks/`.
- Same component + different stack configuration = different environment. You pick the component as an argument and
  the stack with `-s` / `--stack`.

```yaml
# stacks/deploy/dev.yaml
components:
  terraform:
    vpc:
      vars:
        cidr_block: "10.0.0.0/16"
```

`atmos terraform plan vpc -s dev` and `atmos terraform plan vpc -s prod` run the same code with each stack's values.
Splitting components: keep together what changes together. Different change rates, team ownership or permission
boundaries suggest separate components. Configuration is data (YAML, not code), kept DRY with imports and deep
merging, and one stack composes many components.

See [Core concepts](/learn/concepts-overview) and [Why Atmos](/learn/why-atmos).

### 1.2 Base path and folders in `atmos.yaml`

`atmos.yaml` is the **CLI configuration**, with its own schema; it is not a stack manifest. It tells Atmos where
everything is.

```yaml
# atmos.yaml
base_path: "."
components:
  terraform:
    base_path: components/terraform
    command: tofu            # default is terraform
stacks:
  base_path: stacks
workflows:
  base_path: stacks/workflows
```

- When `base_path` is set, `components.terraform.base_path`, `components.helmfile.base_path`, `stacks.base_path`,
  `workflows.base_path` and the schema paths are **relative to it**.
- `.`, `..`, `./foo` and `../foo` resolve relative to the **directory of `atmos.yaml`**, not where you run Atmos.
  Empty or unset means the Git root (falling back to the config directory). A bare `foo` tries Git root + `foo`
  first. Absolute paths are used as is. `!repo-root` forces the Git root, `!cwd` the current directory.
- Overrides: `ATMOS_BASE_PATH` / `--base-path`, `ATMOS_STACKS_BASE_PATH`, `ATMOS_COMPONENTS_TERRAFORM_COMMAND`.
- Built-in defaults include `components/terraform`, `stacks`, `stacks/workflows`, `apply_auto_approve: false`,
  `deploy_run_init: true` and `auto_generate_backend_file: true`.
- Use forward slashes, even on Windows. See the merged result with `atmos describe config`.

See [CLI configuration](/cli/configuration) and [Stacks configuration](/cli/configuration/stacks).

### 1.3 Stack names and which manifests are stacks

Atmos discovers **top-level stack manifests** with globs under `stacks.base_path`:

```yaml
stacks:
  base_path: stacks
  included_paths: ["orgs/**/*"]
  excluded_paths: ["**/_defaults.yaml"]
  name_template: "{{ .vars.tenant }}-{{ .vars.environment }}-{{ .vars.stage }}"
```

- `included_paths` selects the files that are stacks; `excluded_paths` removes files from that set. Other files
  (catalog, mixins) are still usable through `import`.
- `_defaults.yaml` is a **naming convention**, not a feature: those files are excluded only because they match
  `excluded_paths`, and they take effect only when another manifest imports them.

The stack **name** (what `-s` takes) comes from, highest priority first:

1. `name:` at the top of the stack manifest (escape hatch for migrations and legacy names).
2. `stacks.name_template`: a Go template, for example `{{ .vars.stage }}`. Recommended; any variable name works.
3. `stacks.name_pattern`: only the tokens `{namespace}`, `{tenant}`, `{environment}`, `{stage}`.
4. The file name (`prod.yaml` -> `prod`).

When both `name_template` and `name_pattern` are set, `name_template` wins. The stack name feeds the Terraform
workspace, so renaming a stack moves its state location.

See [Stacks configuration](/cli/configuration/stacks) and [Stack names](/stacks/name).

### 1.4 How Atmos finds `atmos.yaml` and CLI config imports

Sources, highest priority first: `--config` / `--config-path` flags (repeatable), `ATMOS_CONFIG` /
`ATMOS_CONFIG_PATH`, `ATMOS_CLI_CONFIG_PATH`, profiles (`--profile`, `ATMOS_PROFILE`), `./atmos.yaml`, `atmos.yaml` at
the Git root, a search up the parent directories, `~/.atmos/atmos.yaml`, then the system directory.

- Every file found is deep-merged with the others. Setting `ATMOS_CLI_CONFIG_PATH` (even to `.`) turns off the
  parent search. `--config-path` directories merge after `--config` files.
- Atmos auto-loads every `.yaml`/`.yml` fragment under `.atmos.d/` (or `atmos.d/`): first the one at the Git root,
  then the one next to `atmos.yaml`, which wins. A common home for shared custom commands.

The `import` key in `atmos.yaml` splits the CLI config into files:

```yaml
import:
  - "configs.d/**/*"           # string form: optional, warns and skips on failure
  - path: "git::https://github.com/acme/shared.git//.atmos.d/ai.yaml?ref=v1.2.3"
    skip_if_missing: false     # object form: required by default (fails closed)
    when: local                # only on workstations, skipped in CI
logs:
  level: Debug                 # the main file wins over its imports
```

- Imports merge in list order, each overriding the previous; settings in the main `atmos.yaml` win over all of them.
- Entries: local paths (relative to the `atmos.yaml` directory), globs (only `.yaml`/`.yml`), URLs, `git::` URLs and
  `oci://` artifacts. Pin remote imports to a tag or SHA. `when` takes `local`, `ci`, `always`, `never` or CEL.
- CLI config imports cannot be templated (stack imports can).
- `edition: "2026-12"` (or `--edition`, `ATMOS_EDITION`) pins defaults so an upgrade does not change them.

See [CLI configuration](/cli/configuration), [CLI config imports](/cli/configuration/imports) and
[Edition](/cli/configuration/edition).

### 1.5 The toolchain

Atmos installs and runs exact versions of CLI tools (Terraform, OpenTofu, kubectl, helm, tflint and more) from the Aqua
registry ecosystem, so laptops and CI use the same versions. Versions live in an asdf-format `.tool-versions` file.

```yaml
# atmos.yaml
toolchain:
  file_path: .tool-versions       # default
  install: auto                   # never | declared | auto (default) | always
  lock_file: toolchain.lock.yaml  # commit it for reproducible installs
version:
  use: "1.236.0"                  # pin Atmos itself
```

```bash
atmos toolchain install                    # everything in .tool-versions
atmos toolchain add terraform@1.9.8        # write a pin to .tool-versions
atmos toolchain exec terraform -- version  # run the pinned version
atmos toolchain lock                       # record URLs and checksums
```

- `toolchain.lock.yaml` records download URLs and checksums; `frozen_lock_file: true` (or
  `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true` in CI) refuses anything missing from it.
- `install: auto` installs explicit `dependencies.tools` plus the run's own executable when `.tool-versions` pins it;
  workflows install every `.tool-versions` tool; `never` installs nothing.
- Stacks pin tools per scope with `dependencies.tools` (global, component type or component), for example
  `components.terraform.vpc.dependencies.tools.terraform: "1.8.5"`.
- `version.use` makes Atmos install that Atmos version and re-run the command with it. Override per run with
  `--use-version` or `ATMOS_VERSION_USE` / `ATMOS_VERSION`.

See [Toolchain configuration](/cli/configuration/toolchain), [atmos toolchain](/cli/commands/toolchain/usage),
[Version pinning](/cli/configuration/version/use) and [Tool dependencies](/stacks/dependencies).

## 2. Stacks: imports, inheritance and deep merge (25%)

### 2.1 Composing stacks with `import`

```yaml
# stacks/orgs/acme/plat/dev/us-east-2.yaml
import:
  - orgs/acme/plat/dev/_defaults   # relative to stacks.base_path
  - catalog/vpc/defaults
  - ./extras                        # relative to this file
  - path: catalog/rds.yaml.tmpl     # object form
    context: { size: small }
components:
  terraform:
    vpc:
      vars:
        cidr_block: "10.1.0.0/16"
```

- Paths are relative to `stacks.base_path`, except those starting with `./` or `../`, which are relative to the
  importing file. The extension is optional (Atmos tries `.yaml`, `.yml`, `.yaml.tmpl`, `.yml.tmpl`).
- Imports are recursive: an imported file can import others.
- Conventions: baselines in `stacks/catalog/`, small behavior snippets in `stacks/mixins/`, and a `_defaults.yaml`
  per hierarchy level (org, tenant, account), each imported explicitly.
- Object-form keys: `path`, `context`, `skip_templates_processing`, `ignore_missing_template_values`,
  `skip_if_missing`, `when` (for example `ci`), `nested_imports`, `ttl`.
- Remote imports (`git::...?ref=v1.2.0`, `github.com/...`, `s3::`, `oci://`, `https://`) bring **stack configuration
  only**, never the component code. The root module must still be present locally, vendored, or set as a `source`.

See [Imports](/stacks/imports) and [Import basics](/learn/imports-basics).

### 2.2 Predicting the deep-merge result

Atmos builds a stack by deep-merging each import in the order listed (an import's own imports first), then the
importing manifest itself, last. So the importing file overrides its imports **at the same level**.

- **Maps** merge key by key, recursively; keys from both sides survive.
- **Scalars** at the same path: the later value replaces the earlier one.
- **Lists** follow `settings.list_merge_strategy` in `atmos.yaml` (or `--settings-list-merge-strategy`):
  `replace` (default, the later list replaces the whole earlier list), `append` (concatenate in import order) or
  `merge` (deep-merge items by index).

```yaml
# catalog/vpc.yaml                   # deploy/dev.yaml
components:                          # import: [catalog/vpc]
  terraform:                         # components:
    vpc:                             #   terraform:
      vars:                          #     vpc:
        tags: { Team: platform }     #       vars:
        azs: [a, b, c]               #         tags: { Env: dev }
        nat: true                    #         azs: [a]
```

Result with the default strategy: `tags: {Team: platform, Env: dev}`, `azs: [a]`, `nat: true`.

**Scope beats import order.** Import order decides only between values at the same scope. A component-level value
beats a global value wherever each came from:

```yaml
import: [catalog/platform]     # sets components.terraform.vpc.vars.cidr_block
vars:
  cidr_block: "172.16.0.0/16"  # global level: loses to the component-level value
```

To change it, set it at the component level. Check results with `atmos describe component vpc -s <stack>`; its
provenance annotations show where each value came from.

See [Imports](/stacks/imports) and [Inheritance basics](/learn/inheritance-basics).

### 2.3 Choosing the section: `vars`, `settings`, `env`, `metadata`

| Section | Purpose | Reaches Terraform? |
|---|---|---|
| `vars` | Input variables of the component | Yes, as a generated varfile |
| `env` | Environment variables for the tool process (`TF_LOG`, `AWS_PROFILE`) | Yes, as process env vars |
| `settings` | Arbitrary data for Atmos and integrations (validation, templates, Atlantis, your own keys) | No |
| `metadata` | How Atmos treats the component (`component`, `inherits`, `type`, `enabled`, `locked`, workspace) | No |

Other component sections: `backend` / `backend_type`, `providers`, `command`, `dependencies` (tools, and component
ordering in `dependencies.components`), `hooks`, `locals` (file-scoped helpers, never passed to the component) and
`overrides`. `env` merges as a flat map: a more specific value replaces the same key.

See [vars](/stacks/vars), [settings](/stacks/settings) and [env](/stacks/env).

### 2.4 Global, component-type and component scopes

`vars`, `settings` and `env` can be set at three scopes:

```yaml
vars:                 # global: every component in the stack, all types
  stage: dev
terraform:
  vars:               # component type: every Terraform component
    tags: { ManagedBy: Atmos }
components:
  terraform:
    vpc:
      vars:           # component: this component only
        cidr_block: "10.0.0.0/16"
```

Final `vars` of a component, lowest to highest priority:

1. Global `vars`.
2. Component-type `terraform.vars` (or `helmfile.vars`, `packer.vars`, `ansible.vars`).
3. Base components from `metadata.inherits`.
4. The component's own `vars`.
5. `overrides.vars` (file-scoped, highest).

- Scopes apply to the **merged top-level stack**: a global `vars` written in an imported file reaches every component
  of the stack, including components defined in other imported files.
- Global `metadata` is restricted: only `labels`, `tags`, `custom`, `enabled`, `locked`,
  `terraform_workspace_pattern` and `terraform_workspace_template` are allowed. Identity fields (`component`,
  `inherits`, `type`, `name`, `terraform_workspace`) at global or type scope are an error.

See [vars](/stacks/vars) and [Inheritance basics](/learn/inheritance-basics).

### 2.5 `overrides`

Global and type-level sections leak to every component of the merged stack. `overrides` is **file-scoped**: it
changes only the components defined in the current manifest and its imports, with the highest priority.

```yaml
# stacks/teams/testing.yaml
import:
  - catalog/terraform/test-component
overrides:
  env:
    TEST_ENV_VAR1: overridden
terraform:
  overrides:
    vars:
      test_1: 1
    command: tofu       # OpenTofu for this team's Terraform components only
```

- Overridable sections: `command`, `env`, `hooks`, `providers`, `settings`, `vars`, plus `generate` in
  `terraform.overrides`.
- Scopes: global `overrides`, `terraform.overrides`, `helmfile.overrides`; type-level ones merge with the global one
  and win on conflicts.
- An imported overrides file affects only components imported **after** it. Inline `overrides` apply to every
  component in the file and its imports, and beat imported overrides at the same scope.
- Typical use: a top-level stack imports one manifest per team, and each team changes only its own components. If a
  stack imports a single blueprint and you only change `vars`, plain `vars` at the right scope are enough.

See [Overrides](/stacks/overrides).

### 2.6 `locals`

```yaml
locals:
  namespace: acme
  prefix: "{{ .locals.namespace }}-{{ .vars.stage }}"
vars:
  stage: prod
components:
  terraform:
    vpc:
      locals:
        kind: main
      vars:
        name: "{{ .locals.prefix }}-{{ .locals.kind }}-vpc"
```

- Reference locals as `{{ .locals.<name> }}`. Order does not matter: Atmos sorts dependencies and reports cycles.
- Scopes within one file: global, type-level (`terraform.locals`), component-level, and base components via
  `metadata.inherits`. The most specific wins.
- Locals **do not cross file boundaries**: an imported file's locals are invisible to the importer, and locals can
  read only the `vars`, `settings` and `env` written in the same file.
- Locals are **not** passed to the component. Use `vars` for anything Terraform needs or that other files share.
- YAML functions in locals (`!env`, `!terraform.state`, `!exec`) resolve before templates. A file that defines
  locals has template processing turned on.
- Inspect them with `atmos describe locals -s <stack>` (add a component name to narrow it).

See [Locals](/stacks/locals).

## 3. Components (20%)

### 3.1 Terraform components and where Atmos finds them

A Terraform component is a Terraform or OpenTofu **root module**: a working directory of `.tf` files that owns
state. Its child modules go in a `modules/` subfolder by convention. Atmos looks for the code at
`<base_path>/<components.terraform.base_path>/<metadata.component>`; without `metadata.component`, the Atmos
component name is the folder.

For each run Atmos writes the merged `vars` to a varfile and the backend to `backend.tf.json`, runs `init` when
needed, selects (or creates) the workspace, then runs the command with `terraform` or the configured `command`
(for example `tofu`). The root module needs no hard-coded backend block and no `.tfvars`. `atmos describe component`
shows the resolved folder in `component_info.component_path`.

See [Terraform components](/components/terraform) and [Root modules](/components/terraform/root-modules).

### 3.2 Several stack components, one folder: `metadata.component`

```yaml
components:
  terraform:
    vpc/main:
      metadata:
        component: vpc        # components/terraform/vpc
      vars: { cidr_block: "10.0.0.0/16" }
    vpc/isolated:
      metadata:
        component: vpc        # same code, other values
      vars: { cidr_block: "10.1.0.0/16", enable_internet_gateway: false }
```

- The YAML key (`vpc/main`) is the **Atmos component**, the name you pass to commands; `metadata.component` is the
  **Terraform component** folder.
- Each instance has its own state. They share the S3 `workspace_key_prefix` from `metadata.component` (`vpc`), but
  Atmos adds the Atmos component name to the workspace (see 3.6).
- For versioned folders (`vpc/v2`), set `metadata.name: vpc` so the state key stays stable across upgrades.

See [Component metadata](/stacks/components/component-metadata).

### 3.3 `metadata.inherits` and abstract components

```yaml
components:
  terraform:
    vpc/defaults:
      metadata:
        type: abstract     # blueprint only, cannot be deployed
        component: vpc
      vars: { enable_dns_support: true, nat: single }
    vpc:
      metadata:
        inherits: [vpc/defaults]
      vars:
        nat: ha            # own value wins
```

- `inherits` is a list. Bases merge in order (a later base overrides an earlier one) and the component's own
  configuration overrides all of them. Bases can inherit from other bases.
- `vars`, `settings`, `env`, `backend`, `providers` and, by default (`stacks.inherit.metadata: true`), `metadata` are
  inherited. Never inherited: `metadata.inherits` and `metadata.type`. So a child of an abstract base is real, and it
  gets the base's `metadata.component`.
- Planning, applying or deploying an abstract component fails with an error naming `metadata.type: abstract`.
  `atmos list components` hides abstract components unless you add `--abstract` (or `--type all`).
- Imports share files across stacks; inheritance shares configuration between components. Typically you import the
  catalog file that defines the abstract base, then inherit from it.

See [Component metadata](/stacks/components/component-metadata) and [Inheritance basics](/learn/inheritance-basics).

### 3.4 `metadata.enabled` and `metadata.locked`

- `enabled: false`: Atmos skips the component with an informational message, runs nothing and does not fail. Use it
  to switch a component off per environment.
- `locked: true`: `apply`, `deploy`, `destroy`, `import`, `state`, `taint` and `untaint` are refused; read-only
  commands such as `plan` still work. Locking does not change Terraform state.
- Both can be a stack-wide default in global `metadata` (a component can override it), and both are inherited
  through `metadata.inherits`. Filter with `atmos list components --enabled=false` or `--locked=true`.

See [Component metadata](/stacks/components/component-metadata).

### 3.5 Backends

```yaml
# stacks/orgs/acme/_defaults.yaml          # stacks/orgs/acme/plat/prod/_defaults.yaml
terraform:                                  # terraform:
  backend_type: s3                          #   backend:
  backend:                                  #     s3:
    s3:                                     #       bucket: acme-ue1-prod-tfstate
      bucket: acme-ue1-root-tfstate
      region: us-east-1
      use_lockfile: true
```

- `backend_type` names the backend (`s3`, `gcs`, `azurerm`, `local`, `remote`, `http`, `cloud` and the other types
  Terraform or OpenTofu support); `backend.<type>` holds its settings. Both deep-merge like any section, so set
  defaults at org level under `terraform:` and override per environment or component.
- With `components.terraform.auto_generate_backend_file: true` (the default), Atmos writes `backend.tf.json` into the
  component folder before each run. Add it to `.gitignore`.
- S3 `workspace_key_prefix` (GCS `prefix`, Azure `key`) is filled in from, in order: an explicit value,
  `metadata.name`, `metadata.component`, then the Atmos component name.
- `remote_state_backend` / `remote_state_backend_type` give a different backend (for example a read-only role) for
  reading this component's state from other components.

See [Backends](/components/terraform/backends) and [Backend configuration](/stacks/backend).

### 3.6 Workspaces

Atmos selects the workspace for every Terraform command except `init`:

- Default: the **stack name**. `vpc` in stack `ue2-dev` -> workspace `ue2-dev`.
- When `metadata.component` names a folder different from the Atmos component name: `<stack>-<component>` with `/`
  replaced by `-`. `vpc/1` (folder `vpc`) in `ue2-dev` -> `ue2-dev-vpc-1`.
- Overrides, highest first: `metadata.terraform_workspace_template` (Go template),
  `metadata.terraform_workspace_pattern` (tokens `{namespace}`, `{tenant}`, `{environment}`, `{region}`, `{stage}`,
  `{attributes}`, `{component}`, `{base-component}`), `metadata.terraform_workspace` (literal).
- No workspaces (Terraform stays in `default`) with the `http` backend or with
  `components.terraform.workspaces_enabled: false` in `atmos.yaml`.

With S3 the state path is `<workspace_key_prefix>/<workspace>/terraform.tfstate`: the prefix identifies the
component, the workspace identifies the stack (and instance).

See [Workspaces](/components/terraform/workspaces).

### 3.7 Component types

| Type | Stack key | Default folder | Command |
|---|---|---|---|
| Terraform / OpenTofu root modules | `components.terraform` | `components/terraform` | `atmos terraform <cmd>` |
| Helmfile releases on Kubernetes | `components.helmfile` | `components/helmfile` | `atmos helmfile <cmd>` |
| Packer templates (machine images) | `components.packer` | `components/packer` | `atmos packer build` |
| Ansible playbooks (configuration management) | `components.ansible` | `components/ansible` | `atmos ansible playbook` |

Atmos also has native Kubernetes (manifests and Kustomize), Helm chart, container (build images, run stack-scoped
services) and emulator (local cloud APIs for development and tests) components, plus custom types defined by custom
commands. All types share the stack features: imports, inheritance, `vars`, `env`, `settings`, `metadata`.

See [Components](/components).

## 4. The CLI workflow (20%)

### 4.1 `terraform plan`, `apply` and `deploy`

```bash
atmos terraform plan vpc -s dev
atmos terraform apply vpc -s dev --from-plan
atmos terraform deploy vpc -s dev
atmos terraform plan vpc -s dev -- -refresh=false
```

- Single-component mode needs the component argument and `--stack` / `-s`. Inside the component folder, `.` works as
  the component: `atmos terraform plan . -s dev`.
- `plan` saves `<context>-<component>.planfile` in the component folder; `--skip-planfile` skips it, and a native
  `-out=<file>` picks your own file.
- `apply` asks for approval unless you pass `-auto-approve` or set `components.terraform.apply_auto_approve: true`.
  `--from-plan` applies the planfile Atmos saved; `--planfile <path>` applies a given one.
- `deploy` = `apply` with `-auto-approve` added. It runs `init` first (`deploy_run_init`, default `true`) and also
  takes `--from-plan` / `--planfile`.
- Atmos runs `init` automatically when needed (`--skip-init` turns that off). Flags for Terraform itself go after
  `--`; common ones such as `-target`, `-var` and `-destroy` also work directly. `--dry-run` previews.
- Multi-component mode: `--all`, `--components vpc,eks`, `--query '<expr>'`, `--affected`, with `--tags` (any) and
  `--labels` (all). Atmos follows the dependency order in `dependencies.components`.

See [atmos terraform](/cli/commands/terraform/usage), [plan](/cli/commands/terraform/plan),
[apply](/cli/commands/terraform/apply) and [deploy](/cli/commands/terraform/deploy).

### 4.2 `describe component` and `describe stacks`

`describe component` prints the final merged configuration of one component in one stack, exactly what a command
would use:

```bash
atmos describe component vpc -s plat-ue2-dev
atmos describe component vpc -s plat-ue2-dev --query .vars.tags --format json
atmos describe component vpc -s plat-ue2-dev --process-templates=false
atmos describe component vpc -s plat-ue2-dev --skip=terraform.output
```

- Output includes `vars`, `env`, `settings`, `metadata`, `backend`, `backend_type`, `component` (the folder),
  `workspace`, `inheritance`, `imports`, `deps`, `overrides` and `component_info`.
- `--provenance` is on by default and annotates each value with its source file and line (`--provenance=false` for
  plain output).
- `--process-templates=false` / `--process-functions=false` show values before templates or YAML functions run;
  `--skip=<function>` skips one function; `--file` writes the result to a file.

`describe stacks` prints every stack with its components, for example
`atmos describe stacks -s plat-ue2-dev --components=vpc --sections=vars,metadata`. It filters with `-s`, `--components`, `--component-types` and `--sections`, and has the same `--query`, `--format`,
`--file` and processing flags. It does not show provenance.

See [describe component](/cli/commands/describe/component) and [describe stacks](/cli/commands/describe/stacks).

### 4.3 The list commands

```bash
atmos list stacks -c vpc                 # stacks that contain vpc
atmos list stacks --format tree --provenance
atmos list components -s 'plat-*-prod'   # stack glob
atmos list components --abstract         # include abstract (= --type all)
atmos list components --query 'select(.kind == "terraform")'
```

- `list stacks`: `-c/--component`, `--format table|json|yaml|csv|tsv|tree`, `--provenance` (tree only), `--columns`,
  `--sort`.
- `list components`: `-s/--stack`, `--type real|abstract|all` (default `real`), `--abstract`, `--enabled`, `--locked`,
  `--format`, `--columns`, `--sort`, `--query`.
- `--tags` matches **any** of the given `metadata.tags`; `--labels` must match **all** `key=value` pairs of
  `metadata.labels`.
- `list components` shows each component once, and reports it disabled or locked if any stack instance is;
  `atmos list instances` shows one row per component per stack.

See [list stacks](/cli/commands/list/stacks) and [list components](/cli/commands/list/components).

### 4.4 `validate stacks`

`atmos validate stacks` (alias `atmos stack validate`) checks all manifests for:

- YAML syntax errors,
- imports that are invalid, missing, or import themselves,
- violations of the Atmos manifest JSON Schema (wrong types or structure),
- the same Atmos component in the same stack defined in more than one top-level manifest with different
  configurations.

Details: an embedded schema is used unless you set `schemas.atmos.manifest`, `ATMOS_SCHEMAS_ATMOS_MANIFEST` or
`--schemas-atmos-manifest` (path or URL). Template files (`.yaml.tmpl`, `.yml.tmpl`, `.tmpl`) are skipped because they
are not valid YAML before rendering. Deprecated fields give warnings, not errors. `atmos validate component` is a
different command: it runs JSON Schema or OPA policies against one component's configuration.

See [validate stacks](/cli/commands/validate/stacks).

### 4.5 Global flags

Global flags work on every command and beat environment variables and config files.

| Flag | Purpose | Env var |
|---|---|---|
| `--chdir` / `-C` | Change the working directory first, like `cd` | `ATMOS_CHDIR` |
| `--base-path` | Set the project base path without changing directory | `ATMOS_BASE_PATH` |
| `--config` / `--config-path` | Load a config file / a config directory (repeatable) | `ATMOS_CONFIG` / `ATMOS_CONFIG_PATH` |
| `--profile` | Activate profiles (comma-separated) | `ATMOS_PROFILE` |
| `--edition` | Pin defaults to an edition for this run | `ATMOS_EDITION` |
| `--logs-level` | `Trace`, `Debug`, `Info`, `Warning`, `Off` | `ATMOS_LOGS_LEVEL` |
| `--logs-file` | Log destination, for example `/dev/stdout` | `ATMOS_LOGS_FILE` |
| `--no-color` | Disable color; beats every other color setting | `NO_COLOR` |
| `--force-color` / `--force-tty` | Force color or TTY mode | `ATMOS_FORCE_COLOR` / `ATMOS_FORCE_TTY` |
| `--pager` | Enable, disable or choose a pager | `ATMOS_PAGER` |
| `--redirect-stderr` | Send stderr to a file or descriptor | - |
| `--settings-list-merge-strategy` | `replace`, `append` or `merge` for this run | `ATMOS_SETTINGS_LIST_MERGE_STRATEGY` |
| `--version` | Print the Atmos version | - |

`--chdir` changes the process directory before any config loads; `--base-path` is only a prefix for joining paths.
Shared but not global: `--stack`, `--identity` (`-i`; `--identity=false` turns Atmos auth off), `--format`,
`--query`, `--process-templates`, `--process-functions`, `--skip`.

See [Global flags](/cli/global-flags).

## 5. Vendoring, workflows and custom commands (10%)

### 5.1 `vendor.yaml` and `atmos vendor pull`

Root modules must exist on disk. Vendoring copies external components, stacks and files into your repository, so
you review changes with `git diff` and choose when to update.

```yaml
# vendor.yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: my-vendor-config
spec:
  imports: [vendor/networking.yaml]
  sources:
    - component: vpc
      source: "github.com/acme/components.git//modules/vpc?ref={{ .Version }}"
      version: "1.4.0"
      targets: ["components/terraform/vpc/{{ .Version }}"]
      included_paths: ["**/*.tf"]
      excluded_paths: ["**/*.yaml"]
      tags: [networking]
```

- `source` takes go-getter URLs (Git, GitHub shorthand, S3, GCS, HTTP), `oci://` images and local paths; pin with
  `?ref=`. `{{ .Component }}` and `{{ .Version }}` work in `source` and `targets`. `targets` can list several
  destinations; `included_paths` / `excluded_paths` filter files with globs.
- Atmos reads the `vendor.yaml` in the directory you run from, or the file or directory set in `vendor.base_path` in
  `atmos.yaml`. A `component.yaml` inside one component folder is the legacy form.

- `atmos vendor pull` pulls everything in `vendor.yaml`; `-c vpc` pulls one component; `--tags networking` pulls
  the sources with any of those tags; `--dry-run` previews.
- Each pull writes `vendor.lock.yaml` with a SHA-256 receipt per file; `atmos vendor verify` checks for drift.
- Scheme-less GitHub URLs (`github.com/org/repo.git`) use HTTPS with `ATMOS_GITHUB_TOKEN` or `GITHUB_TOKEN` injected; a
  full `git::https://...` URL is used as written.

See [Vendoring](/vendor), [vendor.yaml](/vendor/vendor-config) and [vendor pull](/cli/commands/vendor/pull).

### 5.2 Workflows

Workflows are named, versioned runbooks. Files live under `workflows.base_path` (default `stacks/workflows`), each
with a top-level `workflows` map.

```yaml
# stacks/workflows/networking.yaml
workflows:
  deploy-networking:
    description: Deploy networking in order
    stack: plat-ue2-prod                      # default stack for Atmos steps
    steps:
      - command: terraform apply vpc -auto-approve
      - name: dns
        command: terraform apply dns -auto-approve
      - name: smoke
        type: shell
        command: ./scripts/smoke-test.sh
```

- A step with `command` and no `type` is an **Atmos command**, written without the leading `atmos`. Use
  `type: shell` for shell commands; many other step types exist (prompts, tables, scripts).
- Steps run in order; unnamed steps are named `step1`, `step2`, and so on.
- Stack priority, lowest to highest: a `-s` inside the step command, the workflow `stack`, the step `stack`, the
  `--stack` flag of `atmos workflow`.

```bash
atmos workflow deploy-networking                  # found by name when unique
atmos workflow deploy-networking -f networking    # file relative to workflows.base_path
atmos workflow deploy-networking -s plat-ue2-dev --from-step dns --dry-run
atmos workflow                                    # interactive UI
```

Workflows suit multi-step orchestration; custom commands suit new first-class CLI commands. Each can call the other.

See [Workflows](/workflows), [atmos workflow](/cli/commands/workflow) and [Step types](/steps/type).

### 5.3 Custom commands

Custom commands extend the CLI. Define them in the `commands` list of `atmos.yaml` (or a `.atmos.d/` fragment); they
show up in `atmos help`.

```yaml
commands:
  - name: deploy
    description: Plan a component in a stack
    arguments:
      - name: component
        description: Component to plan
        required: true
    flags:
      - name: stack
        shorthand: s
        description: Stack to use
        required: true
    steps:
      - atmos terraform plan {{ .Arguments.component }} -s {{ .Flags.stack }}
```

Run it with `atmos deploy vpc -s plat-ue2-dev`.

- `name` and `description` are required. Arguments are positional (`{{ .Arguments.<name> }}`); flags have a long name,
  optional `shorthand`, `type` (`string` default, `bool`, `int`), `required` and `default` (`{{ .Flags.<name> }}`).
  Text after `--` is `{{ .TrailingArgs }}`.
- Plain string steps are **shell** commands, so they include `atmos` when they call Atmos. Structured steps use the
  workflow step types (`type: atmos`, `type: shell`, prompts and more).
- `env` (a list of `key` / `value` pairs) exports variables to every step. Nested `commands` (or a path name such as `name: list stacks`) build
  subcommands; `aliases` add extra names.
- A `component:` block, with an argument and a flag marked `provides: component` / `provides: stack`, defines a custom
  component type and exposes its stack configuration as `{{ .Component.vars.<name> }}`.

See [Custom commands](/cli/configuration/commands).

## 6. YAML functions and templates (basics) (10%)

YAML functions are YAML tags. Keep the tag outside the quotes: `key: !env NAME` calls the function, while
`key: "!env NAME"` is literal text under current editions.

### 6.1 `!env` and `!exec`

```yaml
vars:
  api_key: !env API_KEY              # empty string plus a warning if unset
  app_name: !env APP_NAME my-app     # default after a space
  title: !env 'APP_TITLE "my app"'   # default containing spaces
  git_sha: !exec git rev-parse HEAD
  subnets: !exec ./get-subnets.sh    # JSON output becomes a list or map
```

- `!env NAME [default]` looks in the component's merged `env` section first (globals, imports, base components, the
  component), then the OS environment, then the default. Functions in a section resolve in a single pass, so `!env`
  cannot read a variable that another YAML function in the same section creates.
- `!exec` runs a shell command or script with a built-in POSIX-style interpreter and assigns its stdout. Plain
  results are used as is; for lists and maps the script must print JSON, which Atmos decodes.
- Do not use `!exec atmos terraform output ...`: `!terraform.output` is simpler, handles complex types and caches.
- In stack values, Go templates render **before** YAML functions, so arguments can come from templates:
  `!terraform.output vpc {{ .stack }} vpc_id`.

See [!env](/functions/yaml/env) and [!exec](/functions/yaml/exec).

### 6.2 `!include`

```yaml
vars:
  network: !include config/network.yaml               # relative to base_path
  tags: !include ./tags.json                          # relative to this manifest
  first_subnet: !include config/net.yaml .subnets[0]  # YQ expression
  legacy: !include ../legacy/terraform.tfvars         # HCL parsed into data
  notes: !include docs/notes.md                       # other extensions: a string
  settings: !include catalog/settings.yaml | eval     # evaluate functions inside
env: !include .env                                    # dotenv file becomes a map
```

- Syntax: `!include <path> [<yq-expression>] [| eval]`. The format comes from the extension: `.json`, `.yaml`/`.yml`
  and `.hcl`/`.tf`/`.tfvars` are parsed; dotenv files become maps; anything else is a raw string (`!include.raw`
  always returns text).
- Paths: absolute as written; `./` and `../` relative to the file containing the tag; other relative paths relative
  to `base_path`. Remote files work through go-getter (`https://`, GitHub URLs, `s3::`, `gcs::`, `oci://...//path`).
- Included content is **data**: YAML functions inside an included YAML file are not evaluated unless you add
  `| eval`. Use `import` when you want a manifest that Atmos processes.

See [!include](/functions/yaml/include).

### 6.3 `!terraform.output` vs `!terraform.state`

Both read another component's outputs and take the same arguments: `<component> [<stack>] <output or yq>`.

```yaml
vars:
  vpc_id: !terraform.state vpc vpc_id                     # current stack
  shared_vpc: !terraform.state vpc plat-ue2-shared vpc_id  # another stack
  first_subnet: !terraform.output vpc .private_subnet_ids[0]
  username: !terraform.state config '.username // "default-user"'
```

| | `!terraform.output` | `!terraform.state` |
|---|---|---|
| How | Writes varfile and backend, selects workspace, runs `init` and `output` | Reads the state file straight from the backend |
| Speed | Slow: downloads providers, runs Terraform | Fast: no Terraform, no providers |
| Backends | Any backend Terraform supports | `local`, `s3`, `gcs`, `azurerm` |

- Prefer `!terraform.state` when the backend is supported; use `!terraform.output` (or `!store`) otherwise.
  `!terraform.state` reads through `remote_state_backend` when one is configured.
- A YQ default with `//` covers an unprovisioned component or a missing output. Backend and authentication failures
  are still errors, even with a default.
- Avoid the lookups while inspecting with `--skip=terraform.state`, `--skip=terraform.output` or
  `--process-functions=false`.

See [!terraform.output](/functions/yaml/terraform.output) and [!terraform.state](/functions/yaml/terraform.state).

### 6.4 When Go templates are evaluated

Templates are on by default (`templates.settings.enabled: true`, with Sprig and Gomplate functions). The phases:

- **Stack manifest templates** render **last**: after imports are merged, inheritance is applied and the component
  is found in the stack. Their context is what `atmos describe component` returns: `.vars`, `.settings`, `.env`,
  `.metadata`, `.atmos_component`, `.atmos_stack`, `.atmos_stack_file`, `.workspace` and more. Example:
  `terraform.vars.tags.atmos_stack: "{{ .atmos_stack }}"` tags every Terraform component with its stack name.

- **Import templates** render **first**, before imports are processed, with only the import's static `context`.
  `.yaml.tmpl` / `.yml.tmpl` files are always rendered.
- **YAML functions** in stack values run after the templates (inside `locals`, functions run first).
- Vendoring templates (`{{ .Version }}`) render during `atmos vendor pull`; custom command templates
  (`{{ .Arguments.x }}`) when the command runs.

Controls: `templates.settings.evaluations: 2` adds a second pass. Pass text through to another tool (Helm, ArgoCD,
Datadog) with ``{{`{{ .value }}`}}``, or set `skip_templates_processing: true` on the import. View the configuration
before rendering with `--process-templates=false`. Treat templates as an escape hatch: functions like
`atmos.Component` slow down every command that evaluates them.

See [Templates](/templates).

## Key Concepts Cheat Sheet

### Configuration and stacks

| Concept | Remember |
|---|---|
| `atmos.yaml` | CLI configuration (paths, naming, settings), not a stack manifest |
| `base_path: "."` | Relative to the `atmos.yaml` directory, not the current directory |
| Folders | Component, stack and workflow base paths are relative to `base_path` |
| Top-level stacks | `stacks.included_paths` minus `stacks.excluded_paths` |
| `_defaults.yaml` | Convention; excluded by glob; must be imported explicitly |
| Stack name | `name` in manifest > `name_template` > `name_pattern` > file name |
| Config discovery | flags > env > profiles > `./atmos.yaml` > Git root > parents > home > system |
| CLI config `import` | String entries optional, object entries required; main file wins |
| Toolchain | `.tool-versions` + `atmos toolchain install`; `toolchain.lock.yaml`; `version.use` pins Atmos |
| Import order | Imports in list order, then the importing file (last wins at the same level) |
| Scope order | global < component type < base components < component < `overrides` |
| Scope vs order | Component level beats global level, whatever the import order |
| Maps / lists | Maps deep-merge; lists replace by default (`list_merge_strategy`) |
| `vars` / `env` | Terraform inputs / process environment variables |
| `settings` / `metadata` | Data for Atmos and integrations / how Atmos treats the component |
| `overrides` | File-scoped (manifest + its imports); highest priority; imported ones affect later imports only |
| `locals` | File-scoped, not inherited across imports, not passed to components |

### Components

| Concept | Remember |
|---|---|
| `metadata.component` | Terraform folder; default is the Atmos component name |
| `metadata.inherits` | List; later bases win; the component's own values win over all |
| `type: abstract` | Blueprint; plan/apply/deploy refused; hidden from `list components` |
| Never inherited | `metadata.inherits` and `metadata.type` |
| `enabled: false` | Component skipped, no error |
| `locked: true` | `plan` works; `apply`, `deploy`, `destroy`, `import`, `state`, `taint` refused |
| Backend | `backend_type` + `backend.<type>`; Atmos writes `backend.tf.json` |
| `workspace_key_prefix` | explicit > `metadata.name` > `metadata.component` > Atmos component name |
| Workspace | Stack name; `<stack>-<component>` when `metadata.component` differs |
| Workspace override | `terraform_workspace_template` > `_pattern` > `terraform_workspace` |

### Commands

| Task | Command |
|---|---|
| Plan, then apply the saved plan | `atmos terraform plan vpc -s dev`, then `apply vpc -s dev --from-plan` |
| Apply without a prompt | `atmos terraform deploy vpc -s dev` |
| Native Terraform flags | `atmos terraform plan vpc -s dev -- -refresh=false` |
| Final config of a component | `atmos describe component vpc -s dev` |
| Merged CLI config | `atmos describe config` |
| Stacks containing a component | `atmos list stacks -c vpc` |
| Include abstract components | `atmos list components --abstract` |
| Check manifests | `atmos validate stacks` |
| Pull vendored code | `atmos vendor pull [-c vpc] [--tags t]` |
| Run a workflow | `atmos workflow <name> [-f file] [-s stack]` |
| Run against another directory | `atmos -C /path/to/repo <command>` |

### YAML functions and templates

| Concept | Remember |
|---|---|
| `!env NAME default` | Component `env` section, then OS env, then default |
| `!exec` | Shell stdout; JSON output becomes a list or map |
| `!include` | Parsed by extension; data only unless `\| eval`; `./` is file-relative |
| `!terraform.state` | Reads the backend directly; fast; `local`, `s3`, `gcs`, `azurerm` |
| `!terraform.output` | Runs `init` and `output`; slower; any backend |
| `//` in a YQ expression | Default for an unprovisioned component or a missing output |
| Tag placement | `!env X` is a function; `"!env X"` is a literal string |
| Stack templates | Rendered last, after merging; context = `describe component` output |
| Import templates | Rendered first, with the import's static `context` |
| Templates vs functions | In stack values templates run first; in `locals` functions run first |
