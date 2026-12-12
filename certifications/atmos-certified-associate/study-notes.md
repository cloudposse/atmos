# Study Notes

These notes cover the 30 objectives of the Atmos Certified Associate (ACA-001), domain by domain and in objective
order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. Read the linked docs pages for each section, then try the
commands on one of the [example projects](/examples).

## 1. Atmos concepts and project configuration (15%)

### 1.1 Components and stacks

Atmos keeps infrastructure **code** apart from the **configuration** that deploys it.

- A **component** is reusable code. For Terraform or OpenTofu it is a root module, by convention under
  `components/terraform/<name>`. It holds no environment-specific values, so one VPC component serves dev, staging
  and prod.
- A **stack** is YAML configuration that says which components to deploy and with what values for one environment
  (an account, a region, a tenant). Stacks live under `stacks/`.
- The same component with a different stack configuration gives a different environment. You pick both on the
  command line: the component as an argument, the stack with `-s` / `--stack`.

```yaml
# stacks/deploy/dev.yaml
components:
  terraform:
    vpc:
      vars:
        cidr_block: "10.0.0.0/16"
```

```bash
atmos terraform plan vpc -s dev
atmos terraform plan vpc -s prod   # same code, prod values
```

How to split components: keep together what changes together. Different change rates, team ownership or permission
boundaries suggest separate components. Configuration is data (YAML, no code), it is kept DRY with imports and deep
merging, and stacks compose many components.

See [Core concepts](/learn/concepts-overview) and [Why Atmos](/learn/why-atmos).

### 1.2 Base path and folders in `atmos.yaml`

`atmos.yaml` is the **CLI configuration**. It is not a stack manifest and has its own schema. It tells Atmos where
everything is.

```yaml
# atmos.yaml
base_path: "."
components:
  terraform:
    base_path: components/terraform
    command: tofu            # default is terraform
  helmfile:
    base_path: components/helmfile
stacks:
  base_path: stacks
workflows:
  base_path: stacks/workflows
```

- When `base_path` is set, `components.terraform.base_path`, `components.helmfile.base_path`, `stacks.base_path`,
  `workflows.base_path` and the schema paths are **relative to it**.
- `base_path` values: `.`, `..`, `./foo` and `../foo` resolve relative to the directory of `atmos.yaml` (not the
  directory you run from). An empty or unset value means the Git repository root, falling back to the config
  directory. A bare `foo` tries Git root + `foo` first. An absolute path is used as is. `!repo-root` forces the Git
  root and `!cwd` forces the current working directory.
- Overrides: `ATMOS_BASE_PATH` or `--base-path`; `ATMOS_STACKS_BASE_PATH`; `ATMOS_COMPONENTS_TERRAFORM_COMMAND`.
- Use forward slashes in paths, even on Windows.
- Inspect the merged result with `atmos describe config`.

The built-in defaults (used when no `atmos.yaml` is found) include `components.terraform.base_path:
components/terraform`, `stacks.base_path: stacks`, `workflows.base_path: stacks/workflows`, `apply_auto_approve:
false`, `deploy_run_init: true` and `auto_generate_backend_file: true`.

See [CLI configuration](/cli/configuration) and [Stacks configuration](/cli/configuration/stacks).

### 1.3 Stack names and which manifests are stacks

Atmos discovers **top-level stack manifests** with globs under `stacks.base_path`:

```yaml
stacks:
  base_path: stacks
  included_paths:
    - "orgs/**/*"
  excluded_paths:
    - "**/_defaults.yaml"
  name_template: "{{ .vars.tenant }}-{{ .vars.environment }}-{{ .vars.stage }}"
```

- `included_paths` selects the files that are stacks. `excluded_paths` removes files from that set.
- `_defaults.yaml` is a **naming convention**, not a feature. Those files are excluded only because they match
  `excluded_paths`, and they take effect only when another manifest imports them.
- Files that are not top-level stacks (catalog files, mixins) are still usable through `import`.

The stack **name** (what you pass to `-s`) comes from, highest priority first:

1. `name:` at the top of the stack manifest (an explicit escape hatch for migrations and legacy names).
2. `stacks.name_template` - a Go template over the stack's sections, for example `{{ .vars.stage }}`. Recommended.
3. `stacks.name_pattern` - tokens `{namespace}`, `{tenant}`, `{environment}`, `{stage}` that map to the vars of the
   same names, for example `"{tenant}-{environment}-{stage}"`.
4. The manifest file name (for example `prod.yaml` -> `prod`).

If both `name_template` and `name_pattern` are set, `name_template` wins. `name_template` can use any variable name
(`{{ .vars.account }}`) and functions; `name_pattern` is limited to its four tokens. The stack name feeds the
Terraform workspace, so renaming a stack moves its state location.

See [Stacks configuration](/cli/configuration/stacks) and [Stack names](/stacks/name).

### 1.4 How Atmos finds `atmos.yaml` and CLI config imports

Sources, highest priority first:

1. `--config` / `--config-path` flags (repeatable; `--config-path` directories merge after `--config` files).
2. `ATMOS_CONFIG` / `ATMOS_CONFIG_PATH` (comma-separated).
3. `ATMOS_CLI_CONFIG_PATH`.
4. Profiles (`--profile` or `ATMOS_PROFILE`), merged on top of the base config, left to right.
5. `./atmos.yaml` in the current directory.
6. `atmos.yaml` at the Git repository root.
7. A search up the parent directories.
8. `~/.atmos/atmos.yaml`.
9. The system directory (`/usr/local/etc/atmos/atmos.yaml` on Linux).

Each file found is deep-merged with the earlier ones. Setting `ATMOS_CLI_CONFIG_PATH` (even to `.`) turns off the
parent directory search. Atmos also auto-loads every `.yaml`/`.yml` fragment under `.atmos.d/` (or `atmos.d/`): first
the one at the Git root, then the one next to `atmos.yaml`, which wins. A good place for shared custom commands.

The `import` key in `atmos.yaml` splits the CLI config into files:

```yaml
import:
  - "configs.d/**/*"                 # string form: optional, warn and skip on failure
  - path: "git::https://github.com/acme/shared.git//.atmos.d/ai.yaml?ref=v1.2.3"
    skip_if_missing: false           # object form: required by default, fails closed
    when: local                      # only on workstations, skipped in CI
logs:
  level: Debug                       # main file wins over its imports
```

- Imports merge in list order, each overriding the previous one, and the settings in the main `atmos.yaml` win over
  all of them.
- Entries can be local paths (relative to the `atmos.yaml` directory), globs (only `.yaml`/`.yml` files), remote URLs,
  `git::` URLs or `oci://` artifacts. Pin remote imports to a tag or commit SHA.
- `when` accepts `local`, `ci`, `always`, `never` or a CEL expression. CLI config imports cannot be templated.
- Pin defaults with a top-level `edition: "2026-12"` (or `--edition`, `ATMOS_EDITION`) so an upgrade does not change
  default behavior.

See [CLI configuration](/cli/configuration), [CLI config imports](/cli/configuration/imports) and
[Edition](/cli/configuration/edition).

### 1.5 The toolchain

Atmos can install and run exact versions of CLI tools (Terraform, OpenTofu, kubectl, helm, tflint and more) from
the Aqua registry ecosystem, so laptops and CI use the same versions.

```text
# .tool-versions (asdf format)
terraform 1.9.8
kubectl 1.28.0
```

```yaml
# atmos.yaml
toolchain:
  file_path: .tool-versions      # default
  install: auto                  # never | declared | auto (default) | always
  lock_file: toolchain.lock.yaml # commit it for reproducible installs
```

```bash
atmos toolchain install                    # everything in .tool-versions
atmos toolchain install terraform@1.9.8
atmos toolchain add terraform@1.9.8        # write to .tool-versions
atmos toolchain exec terraform -- version  # run the pinned version
atmos toolchain which terraform
atmos toolchain lock                       # record URLs and checksums
```

- `toolchain.lock.yaml` records download URLs and checksums. `frozen_lock_file: true` (or
  `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true` in CI) refuses anything not already in the lock file.
- `toolchain.install` controls automatic installs. `auto` installs explicit `dependencies.tools` plus the run's own
  executable when `.tool-versions` pins it; workflows install every `.tool-versions` tool; `never` installs nothing.
- Stacks can pin tools per scope with `dependencies.tools` (global, component type, component):

```yaml
components:
  terraform:
    vpc:
      dependencies:
        tools:
          terraform: "1.8.5"
```

- To pin **Atmos itself**, set `version.use: "1.236.0"` in `atmos.yaml`. Atmos installs that version if needed and
  re-runs the command with it. Override per run with `--use-version` or `ATMOS_VERSION_USE` / `ATMOS_VERSION`.

See [Toolchain configuration](/cli/configuration/toolchain), [atmos toolchain](/cli/commands/toolchain/usage),
[Version pinning](/cli/configuration/version/use) and [Tool dependencies](/stacks/dependencies).

## 2. Stacks: imports, inheritance and deep merge (25%)

### 2.1 Composing stacks with `import`

`import` lists other manifests to merge into this one. It sits at the top of a stack manifest.

```yaml
# stacks/orgs/acme/plat/dev/us-east-2.yaml
import:
  - orgs/acme/plat/dev/_defaults   # base-relative: from stacks.base_path
  - catalog/vpc/defaults
  - ./extras                        # file-relative: next to this file
components:
  terraform:
    vpc:
      vars:
        cidr_block: "10.1.0.0/16"
```

- Paths are relative to `stacks.base_path`, unless they start with `./` or `../`, which are relative to the importing
  file. The extension is optional (Atmos tries `.yaml`, `.yml`, `.yaml.tmpl`, `.yml.tmpl`).
- Imports are recursive: an imported file can import others.
- Convention: reusable baselines in `stacks/catalog/`, small behavior snippets in `stacks/mixins/`, and
  `_defaults.yaml` per level of the hierarchy (org, tenant, account), each imported explicitly.
- The object form adds options: `path`, `context` (template variables), `skip_templates_processing`,
  `ignore_missing_template_values`, `skip_if_missing`, `when`, `nested_imports` and `ttl`.

```yaml
import:
  - path: catalog/rds.yaml.tmpl
    context:
      size: small
  - path: mixins/pci
    when: ci
```

- Remote imports (`git::...?ref=v1.2.0`, `github.com/...`, `s3::`, `oci://`, `https://`) bring **stack
  configuration only**, never the component code. The root module must still exist locally, be vendored, or come from
  a component `source`.

See [Imports](/stacks/imports) and [Import basics](/learn/imports-basics).

### 2.2 Predicting the deep-merge result

Atmos builds each stack by deep-merging, in this order:

1. Each import, in the order listed (an import's own imports are merged first).
2. The importing manifest itself, last, so it overrides its imports **at the same level**.

Merge rules:

- **Maps** merge key by key, recursively. Keys from both sides survive.
- **Scalars** at the same path: the later value replaces the earlier one.
- **Lists** follow `settings.list_merge_strategy` in `atmos.yaml` (or `--settings-list-merge-strategy` /
  `ATMOS_SETTINGS_LIST_MERGE_STRATEGY`):
  - `replace` (default): the later list replaces the earlier list as a whole.
  - `append`: lists are concatenated in import order.
  - `merge`: items are deep-merged by index.

Worked example:

```yaml
# catalog/vpc.yaml
components:
  terraform:
    vpc:
      vars:
        tags: { Team: platform }
        azs: [a, b, c]
        nat: true
```

```yaml
# deploy/dev.yaml
import: [catalog/vpc]
components:
  terraform:
    vpc:
      vars:
        tags: { Env: dev }
        azs: [a]
```

Result with the default strategy: `tags` = `{Team: platform, Env: dev}`, `azs` = `[a]`, `nat` = `true`.

**Scope beats import order.** Import order decides who wins only at the same scope. A component-level value always
beats a global value, wherever each came from:

```yaml
import: [catalog/platform]   # sets components.terraform.vpc.vars.cidr_block
vars:
  cidr_block: "172.16.0.0/16" # global level: loses to the component-level value
```

To change it, set it at the same (component) level. Use `atmos describe component vpc -s <stack>` to check the
result; provenance annotations show where each value came from.

See [Imports](/stacks/imports) and [Inheritance basics](/learn/inheritance-basics).

### 2.3 Choosing the section: `vars`, `settings`, `env`, `metadata`

| Section | What it is for | Reaches Terraform? |
|---|---|---|
| `vars` | Input variables of the component | Yes, as a generated varfile |
| `env` | Environment variables for the tool process (`TF_LOG`, `AWS_PROFILE`) | Yes, as process env vars |
| `settings` | Free-form data for Atmos and integrations (validation, templates, Atlantis, custom keys) | No |
| `metadata` | How Atmos treats the component (`component`, `inherits`, `type`, `enabled`, `locked`, workspace) | No |

```yaml
components:
  terraform:
    vpc:
      metadata:
        component: vpc
      vars:
        cidr_block: "10.0.0.0/16"
      env:
        TF_LOG: DEBUG
      settings:
        owner_team: network
```

Other component sections you will meet: `backend` / `backend_type`, `providers`, `command`, `dependencies`, `hooks`,
`locals` (file-scoped helpers, not passed to the component) and `overrides`. Component ordering now lives under
`dependencies.components`, not `settings`. `env` merges like a flat map: a more specific value replaces the same key.

See [vars](/stacks/vars), [settings](/stacks/settings) and [env](/stacks/env).

### 2.4 Global, component-type and component scopes

`vars`, `settings` and `env` can be set at three scopes:

```yaml
vars:                 # global: every component in the stack, all types
  stage: dev
terraform:
  vars:               # component type: every Terraform component
    tags: { ManagedBy: Atmos }
helmfile:
  env:
    HELM_CACHE_HOME: /tmp/helm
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

Notes:

- Scopes are about the **merged top-level stack**: a global `vars` in an imported file reaches every component in the
  stack, including components defined in other imported files.
- `metadata` has a restricted global form: only `labels`, `tags`, `custom`, `enabled`, `locked`,
  `terraform_workspace_pattern` and `terraform_workspace_template` may be set stack-wide. Identity fields
  (`component`, `inherits`, `type`, `name`, `terraform_workspace`) at global or type scope are an error.

See [vars](/stacks/vars) and [Inheritance basics](/learn/inheritance-basics).

### 2.5 `overrides`

Global and type-level sections leak to every component of the merged stack. `overrides` is **file-scoped**: it
changes only the components defined in the current manifest and its imports, and it has the highest priority.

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
    command: tofu     # use OpenTofu for this team's Terraform components
```

- Sections you can override: `command`, `env`, `hooks`, `providers`, `settings`, `vars`, plus `generate` under
  `terraform.overrides`.
- Scopes: global `overrides`, `terraform.overrides`, `helmfile.overrides`. The type-level ones merge with the global
  one and win on conflicts.
- An imported overrides file affects only the components imported **after** it in the list. Inline `overrides`
  apply to every component in the file and its imports, and win over imported overrides at the same scope.
- Typical use: one top-level stack imports one manifest per team, and each team changes only its own components.
  If a stack imports a single blueprint and you only change `vars`, plain `vars` at the right scope are enough.

See [Overrides](/stacks/overrides).

### 2.6 `locals`

`locals` are file-scoped helper values for templates.

```yaml
locals:
  namespace: acme
  env: prod
  prefix: "{{ .locals.namespace }}-{{ .locals.env }}"
components:
  terraform:
    vpc:
      locals:
        kind: main
      vars:
        name: "{{ .locals.prefix }}-{{ .locals.kind }}-vpc"
```

- Reference them as `{{ .locals.<name> }}`. Order does not matter: Atmos sorts dependencies and reports cycles.
- Scopes inside one file: global `locals`, type-level (`terraform.locals`), component-level, and base components via
  `metadata.inherits`. The most specific wins.
- They **do not cross file boundaries**: an imported file's locals are invisible to the importer, and locals can read
  only the `vars`, `settings` and `env` written in the same file.
- They are **not** passed to the component. Use `vars` for values Terraform needs or values shared across files.
- YAML functions in locals (`!env`, `!terraform.state`, `!exec`) resolve before templates, so a template local can
  use their results. A file that defines locals has template processing turned on.
- Inspect them with `atmos describe locals -s <stack>` or `atmos describe locals <component> -s <stack>`.

See [Locals](/stacks/locals).

## 3. Components (20%)

### 3.1 Terraform components and where Atmos finds them

A Terraform component is a Terraform or OpenTofu **root module**: a working directory of `.tf` files that owns
state. Child modules used by it go in a `modules/` subfolder by convention.

Atmos finds the code at `<base_path>/<components.terraform.base_path>/<metadata.component>`. Without
`metadata.component`, the Atmos component name is the folder.

For every run, Atmos:

- writes the merged `vars` to a varfile and the backend config to `backend.tf.json`,
- runs `init` when needed and selects (or creates) the workspace,
- then runs the requested command with `terraform` or the configured `command` (for example `tofu`).

The root module needs no hard-coded backend block or `.tfvars`. `atmos describe component` shows the resolved
folder in `component_info.component_path`.

See [Terraform components](/components/terraform) and [Root modules](/components/terraform/root-modules).

### 3.2 Several stack components, one folder: `metadata.component`

```yaml
components:
  terraform:
    vpc/main:
      metadata:
        component: vpc        # components/terraform/vpc
      vars:
        cidr_block: "10.0.0.0/16"
    vpc/isolated:
      metadata:
        component: vpc        # same code, different configuration
      vars:
        cidr_block: "10.1.0.0/16"
        enable_internet_gateway: false
```

- The YAML key (`vpc/main`) is the **Atmos component**, the name you pass to commands. `metadata.component` is the
  **Terraform component** folder.
- Each instance gets its own state: the instances share the S3 `workspace_key_prefix` taken from
  `metadata.component` (`vpc`), but Atmos adds the Atmos component name to the workspace (section 3.6), so each one
  has its own state file.
- For versioned folders (`vpc/v2`), set `metadata.name: vpc` so the state key stays stable across upgrades.

See [Component metadata](/stacks/components/component-metadata).

### 3.3 `metadata.inherits` and abstract components

```yaml
components:
  terraform:
    vpc/defaults:
      metadata:
        type: abstract       # a blueprint, cannot be deployed
        component: vpc
      vars:
        enable_dns_support: true
        nat: single
    vpc:
      metadata:
        inherits:
          - vpc/defaults
      vars:
        nat: ha              # own value wins
```

- `inherits` is a list. Atmos merges the bases in order (a later base overrides an earlier one) and the component's
  own configuration overrides all of them. Base components can inherit from others (multi-level).
- `vars`, `settings`, `env`, `backend`, `providers` and, by default (`stacks.inherit.metadata: true`), `metadata` are
  inherited. Two metadata fields are never inherited: `inherits` and `type`. So a component that inherits from an
  abstract base is real, and it gets the base's `metadata.component`.
- An abstract component cannot be planned, applied or deployed: Atmos fails with an error that names
  `metadata.type: abstract`. `atmos list components` hides abstract components unless you pass `--abstract` or
  `--type all`.
- Imports share whole files across stacks; inheritance shares configuration between components. You usually use
  both: import the catalog file that defines the abstract base, then inherit from it.

See [Component metadata](/stacks/components/component-metadata) and [Inheritance basics](/learn/inheritance-basics).

### 3.4 `metadata.enabled` and `metadata.locked`

```yaml
components:
  terraform:
    expensive-feature:
      metadata:
        enabled: false   # skipped in this stack
    core-network:
      metadata:
        locked: true     # read-only
```

- `enabled: false`: Atmos skips the component with an informational message and runs nothing. Use it to turn a
  component off per environment instead of deleting its configuration.
- `locked: true`: commands that change infrastructure or state are refused (`apply`, `deploy`, `destroy`, `import`,
  `state`, `taint`, `untaint`); read operations such as `plan` still work. Locking does not touch Terraform state.
- Both can be set as a stack-wide default in global `metadata`, and a component can override it.
- Both are inherited through `metadata.inherits` by default.
- Filter with `atmos list components --enabled=false` or `--locked=true`.

See [Component metadata](/stacks/components/component-metadata).

### 3.5 Backends

```yaml
# stacks/orgs/acme/_defaults.yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-ue1-root-tfstate
      region: us-east-1
      encrypt: true
      use_lockfile: true
```

```yaml
# stacks/orgs/acme/plat/prod/_defaults.yaml
terraform:
  backend:
    s3:
      bucket: acme-ue1-prod-tfstate   # deep-merged over the org default
```

- `backend_type` names the backend (`s3`, `gcs`, `azurerm`, `local`, `remote`, `http`, `cloud` and the others
  Terraform or OpenTofu support). `backend.<type>` holds its settings.
- Set them at the org/account level under `terraform:` and override per environment or per component; they
  deep-merge like any other section.
- With `components.terraform.auto_generate_backend_file: true` (the default), Atmos writes `backend.tf.json` into the
  component folder before each run. Add it to `.gitignore`.
- The S3 `workspace_key_prefix` (GCS `prefix`, Azure `key`) is filled in automatically from, in order: an explicit
  value, `metadata.name`, `metadata.component`, then the Atmos component name.
- `remote_state_backend` / `remote_state_backend_type` set a different backend (for example a read-only role) for
  reading the component's state from other components.

See [Backends](/components/terraform/backends) and [Backend configuration](/stacks/backend).

### 3.6 Workspaces

Atmos chooses the Terraform workspace for every command except `init`:

- By default the workspace is the **stack name**: `vpc` in stack `ue2-dev` -> `ue2-dev`.
- When `metadata.component` names a different folder than the Atmos component name, the workspace is
  `<stack>-<atmos component>` with `/` replaced by `-`: `vpc/1` in `ue2-dev` -> `ue2-dev-vpc-1`.
- Overrides, highest priority first: `metadata.terraform_workspace_template` (Go template),
  `metadata.terraform_workspace_pattern` (tokens such as `{tenant}`, `{environment}`, `{stage}`, `{component}`,
  `{base-component}`), `metadata.terraform_workspace` (a literal string).
- Workspaces are not used, and Terraform stays in `default`, with the `http` backend or when
  `components.terraform.workspaces_enabled: false` is set in `atmos.yaml`.

```yaml
components:
  terraform:
    vpc/2:
      metadata:
        component: vpc
        terraform_workspace_pattern: "{environment}-{stage}-{component}"
```

With S3, the state path is `<workspace_key_prefix>/<workspace>/terraform.tfstate`: the prefix identifies the
component and the workspace identifies the stack.

See [Workspaces](/components/terraform/workspaces).

### 3.7 Component types

| Type | Stack key | Default code folder | Runs with |
|---|---|---|---|
| Terraform / OpenTofu root modules | `components.terraform` | `components/terraform` | `atmos terraform <cmd>` |
| Helmfile releases | `components.helmfile` | `components/helmfile` | `atmos helmfile <cmd>` |
| Packer templates (machine images) | `components.packer` | `components/packer` | `atmos packer build` |
| Ansible playbooks (configuration management) | `components.ansible` | `components/ansible` | `atmos ansible playbook` |

Atmos also has native Kubernetes manifest/Kustomize components, Helm chart components, container components (build
images, run stack-scoped services) and emulator components (local cloud APIs for development and tests). Custom
component types come from custom commands with a `component:` block. All types use the same stack features: imports,
inheritance, `vars`, `env`, `settings` and `metadata`.

See [Components](/components).

## 4. The CLI workflow (20%)

### 4.1 `terraform plan`, `apply` and `deploy`

```bash
atmos terraform plan  <component> -s <stack>
atmos terraform apply <component> -s <stack>
atmos terraform deploy <component> -s <stack>
```

- In single-component mode the component argument and `--stack` (`-s`) are required.
- `plan` saves a planfile named `<context>-<component>.planfile` in the component folder. `--skip-planfile` skips it
  (or `components.terraform.plan.skip_planfile: true`). A native `-out=<file>` chooses your own file.
- `apply` asks for approval, unless `-auto-approve` is passed or `components.terraform.apply_auto_approve: true`.
  `--from-plan` applies the planfile Atmos saved; `--planfile <path>` applies a specific one.
- `deploy` = `apply` with `-auto-approve` set for you. It runs `init` first (`deploy_run_init: true` by default,
  `--deploy-run-init` per run) and also accepts `--from-plan` and `--planfile`.
- Atmos runs `terraform init` automatically when needed; `--skip-init` disables it for one run.
- Native Terraform flags go after `--`: `atmos terraform plan vpc -s dev -- -refresh=false`. Common ones such as
  `-target`, `-var` and `-destroy` can also be passed directly.
- `--dry-run` shows what would run. `.` works as the component when you stand in its folder:
  `atmos terraform plan . -s dev`.
- Multi-component mode: `--all`, `--components vpc,eks`, `--query '<expr>'`, `--affected`, and selectors `--tags`
  (any) and `--labels` (all). Atmos runs them in dependency order from `dependencies.components`.

See [atmos terraform](/cli/commands/terraform/usage), [plan](/cli/commands/terraform/plan),
[apply](/cli/commands/terraform/apply) and [deploy](/cli/commands/terraform/deploy).

### 4.2 `describe component` and `describe stacks`

`describe component` shows the final, fully merged configuration of one component in one stack, exactly what a
Terraform command would use:

```bash
atmos describe component vpc -s plat-ue2-dev
atmos describe component vpc -s plat-ue2-dev --format json
atmos describe component vpc -s plat-ue2-dev --query .vars.tags
atmos describe component vpc -s plat-ue2-dev --provenance=false
atmos describe component vpc -s plat-ue2-dev --process-templates=false
atmos describe component vpc -s plat-ue2-dev --skip=terraform.output
```

- Output includes `vars`, `env`, `settings`, `metadata`, `backend`, `backend_type`, `component` (the folder),
  `workspace`, `inheritance`, `imports`, `deps`, `overrides` and `component_info`.
- `--provenance` is on by default and annotates where each value came from (file, line, inherited or overridden).
- `--process-templates=false` / `--process-functions=false` show the configuration before templates or YAML
  functions run; `--skip=<function>` skips one function. `--file` writes to a file; `--format yaml|json`.

`describe stacks` shows every stack and its components:

```bash
atmos describe stacks -s plat-ue2-dev
atmos describe stacks --components=vpc --sections=vars,metadata
atmos describe stacks --component-types=terraform --format=json --file=stacks.json
```

Filters: `-s`, `--components`, `--component-types`, `--sections`, plus `--query`, `--format`, `--file` and the same
processing flags. It does not display provenance; use `describe component` for that.

See [describe component](/cli/commands/describe/component) and [describe stacks](/cli/commands/describe/stacks).

### 4.3 The list commands

```bash
atmos list stacks                       # all stack names
atmos list stacks -c vpc                # stacks that contain vpc
atmos list stacks --format tree --provenance
atmos list components                   # real components in all stacks
atmos list components -s 'plat-*-prod'  # stack glob
atmos list components --abstract        # include abstract (same as --type all)
atmos list components --locked=true
atmos list components --tags production,tier-1
atmos list components --labels cost-center=platform
atmos list components --query 'select(.kind == "terraform")'
```

- `list stacks`: `-c/--component`, `--format table|json|yaml|csv|tsv|tree`, `--provenance` (tree only),
  `--columns`, `--sort`.
- `list components`: `-s/--stack`, `--type real|abstract|all` (default `real`), `--abstract`, `--enabled`, `--locked`,
  `--format`, `--columns`, `--sort`, `--query`.
- Selectors on both: `--tags` matches **any** tag in `metadata.tags`; `--labels` matches **all** `key=value` pairs in
  `metadata.labels`.
- `list components` returns each component once; it reports a component as disabled or locked if any of its stack
  instances is. `atmos list instances` shows one row per component per stack.

See [list stacks](/cli/commands/list/stacks) and [list components](/cli/commands/list/components).

### 4.4 `validate stacks`

```bash
atmos validate stacks
atmos validate stacks --schemas-atmos-manifest schemas/atmos-manifest.json
```

It checks every manifest for:

- YAML syntax errors,
- imports that are malformed or point to missing files (or import themselves),
- the Atmos manifest JSON Schema (wrong types, unknown structure),
- the same Atmos component in the same stack defined in more than one top-level manifest with different
  configurations.

Details:

- An embedded schema is used unless you set `schemas.atmos.manifest`, `ATMOS_SCHEMAS_ATMOS_MANIFEST` or
  `--schemas-atmos-manifest` (path or URL).
- Template files (`.yaml.tmpl`, `.yml.tmpl`, `.tmpl`) are skipped, since they are not valid YAML before rendering.
- Deprecated fields produce warnings, not errors.
- `atmos stack validate` is an alias. `atmos validate component` is different: it runs JSON Schema or OPA policies
  against one component's configuration.

See [validate stacks](/cli/commands/validate/stacks).

### 4.5 Global flags

Global flags work with every command and beat environment variables and config files.

| Flag | Purpose | Env var |
|---|---|---|
| `--chdir` / `-C` | Change the working directory first, like `cd` | `ATMOS_CHDIR` |
| `--base-path` | Set the project base path without changing directory | `ATMOS_BASE_PATH` |
| `--config` | Load a specific config file (repeatable) | `ATMOS_CONFIG` |
| `--config-path` | Load config from a directory (repeatable) | `ATMOS_CONFIG_PATH` |
| `--profile` | Activate profiles (comma-separated) | `ATMOS_PROFILE` |
| `--edition` | Pin defaults to an edition for this run | `ATMOS_EDITION` |
| `--logs-level` | `Trace`, `Debug`, `Info`, `Warning`, `Off` | `ATMOS_LOGS_LEVEL` |
| `--logs-file` | Log destination, for example `/dev/stdout` | `ATMOS_LOGS_FILE` |
| `--no-color` | Disable color; overrides every other color setting | `NO_COLOR` |
| `--force-color` / `--force-tty` | Force color or TTY mode | `ATMOS_FORCE_COLOR` / `ATMOS_FORCE_TTY` |
| `--pager` | Enable, disable or choose a pager | `ATMOS_PAGER` |
| `--redirect-stderr` | Send stderr to a file or descriptor | - |
| `--settings-list-merge-strategy` | `replace`, `append` or `merge` for this run | `ATMOS_SETTINGS_LIST_MERGE_STRATEGY` |
| `--version` | Print the Atmos version | - |

`--chdir` changes the process directory before anything loads; `--base-path` is only a path prefix used when joining
paths. Flags that many commands share but are not global include `--stack`, `--identity` (`-i`, `--identity=false`
turns Atmos auth off), `--format`, `--query`, `--process-templates`, `--process-functions` and `--skip`.

See [Global flags](/cli/global-flags).

## 5. Vendoring, workflows and custom commands (10%)

### 5.1 `vendor.yaml` and `atmos vendor pull`

Root modules must exist on disk. Vendoring copies external code (components, stacks, other files) into your
repository, so you review changes with `git diff` and choose when to update.

```yaml
# vendor.yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: my-vendor-config
spec:
  imports:
    - vendor/networking.yaml
  sources:
    - component: vpc
      source: "github.com/acme/components.git//modules/vpc?ref={{ .Version }}"
      version: "1.4.0"
      targets:
        - "components/terraform/vpc/{{ .Version }}"
      included_paths:
        - "**/*.tf"
      excluded_paths:
        - "**/*.yaml"
      tags:
        - networking
```

- `source` accepts go-getter URLs (Git, GitHub shorthand, S3, GCS, HTTP), `oci://` images and local paths. Pin a
  version with `?ref=`. `{{ .Component }}` and `{{ .Version }}` are the template variables in `source` and
  `targets`.
- `targets` can list several destinations. `included_paths` / `excluded_paths` filter files with globs.
- Atmos uses the `vendor.yaml` in the directory you run from, or the one named by `vendor.base_path` in `atmos.yaml`
  (a file or a directory of manifests).
- A `component.yaml` inside a component folder is the legacy, one-component form.

```bash
atmos vendor pull                     # everything in vendor.yaml
atmos vendor pull -c vpc              # one component
atmos vendor pull --tags networking   # sources with any of these tags
atmos vendor pull --dry-run
atmos vendor list
```

- Each pull writes `vendor.lock.yaml` with a SHA-256 receipt per file; `atmos vendor verify` checks for drift.
- For scheme-less GitHub URLs (`github.com/org/repo.git`), Atmos uses HTTPS and injects `ATMOS_GITHUB_TOKEN` or
  `GITHUB_TOKEN`. A full `git::https://...` URL is used as written.

See [Vendoring](/vendor), [vendor.yaml](/vendor/vendor-config) and [vendor pull](/cli/commands/vendor/pull).

### 5.2 Workflows

Workflows are named, versioned runbooks of steps. Files live under `workflows.base_path` (default
`stacks/workflows`) and each has a top-level `workflows` map.

```yaml
# stacks/workflows/networking.yaml
workflows:
  deploy-networking:
    description: Deploy networking in order
    stack: plat-ue2-prod            # default stack for atmos steps
    steps:
      - command: terraform apply vpc -auto-approve
      - name: dns
        command: terraform apply dns -auto-approve
      - name: smoke
        type: shell
        command: ./scripts/smoke-test.sh
```

- A step with `command` and no `type` is an **Atmos command**: write it without the leading `atmos`. Use
  `type: shell` for shell commands. Many other step types exist (prompts, tables, scripts and more).
- Steps run in order. Unnamed steps get names `step1`, `step2`, and so on.
- Stack priority, lowest to highest: a `-s` inside the step command, the workflow `stack`, the step `stack`, then the
  `--stack` flag on `atmos workflow`.

```bash
atmos workflow deploy-networking                    # found by name if unique
atmos workflow deploy-networking -f networking      # file relative to workflows.base_path
atmos workflow deploy-networking -s plat-ue2-dev    # same steps, another stack
atmos workflow deploy-networking --from-step dns
atmos workflow deploy-networking --dry-run
atmos workflow                                      # interactive UI
```

Workflows are best for multi-step orchestration; custom commands are best for new first-class CLI commands. Each can
call the other.

See [Workflows](/workflows), [atmos workflow](/cli/commands/workflow) and [Step types](/steps/type).

### 5.3 Custom commands

Custom commands extend the CLI. Define them in the `commands` list of `atmos.yaml` (or in a `.atmos.d/` fragment);
they appear in `atmos help`.

```yaml
commands:
  - name: deploy
    description: Plan and apply a component
    arguments:
      - name: component
        description: Component to deploy
        required: true
    flags:
      - name: stack
        shorthand: s
        description: Stack to deploy to
        required: true
      - name: dry-run
        type: bool
        description: Plan only
    env:
      - key: ATMOS_STACK
        value: "{{ .Flags.stack }}"
    steps:
      - atmos terraform plan {{ .Arguments.component }} -s {{ .Flags.stack }}
```

```bash
atmos deploy vpc -s plat-ue2-dev
```

- `name` and `description` are required. Arguments are positional (`{{ .Arguments.<name> }}`); flags have a long name,
  optional `shorthand`, `type` (`string` default, `bool`, `int`), `required` and `default` (`{{ .Flags.<name> }}`).
  Anything after `--` is in `{{ .TrailingArgs }}`.
- Plain string steps are **shell** commands, so they include `atmos` when they call Atmos. Structured steps use the
  same step types as workflows (`type: atmos`, `type: shell`, prompts and more).
- `env` exports variables to every step. Nested `commands` (or a path name such as `name: list stacks`) build
  subcommands; `aliases` add extra names.
- A `component:` block (with an argument and flag marked `provides: component` / `provides: stack`) defines a custom
  component type and exposes its stack configuration as `{{ .Component.vars... }}`.

See [Custom commands](/cli/configuration/commands).

## 6. YAML functions and templates (basics) (10%)

YAML functions are YAML tags. Write the tag outside the quotes: `key: !env NAME` is a function, while
`key: "!env NAME"` is literal text under current editions.

### 6.1 `!env` and `!exec`

```yaml
vars:
  api_key: !env API_KEY                  # empty string (and a warning) if unset
  app_name: !env APP_NAME my-app         # default after a space
  title: !env 'APP_TITLE "my app"'       # default with spaces
  git_sha: !exec git rev-parse HEAD
  subnets: !exec ./get-subnets.sh        # JSON output becomes a list or map
```

`!env NAME [default]` looks up, in order:

1. The component's merged `env` section (globals, imports, base components, the component).
2. The OS environment.
3. The default argument.

YAML functions in one section are resolved in a single pass, so `!env` cannot read a variable that another YAML
function in the same section creates.

`!exec <script>` runs a shell command (inline or a script file) with a built-in POSIX-style interpreter and assigns
its stdout. A plain result (string, number, boolean) is used as is; for a list or map the script must print JSON,
which Atmos decodes. Do not use `!exec atmos terraform output ...`; use `!terraform.output` instead (simpler syntax,
handles complex types, cached).

In stack component values, Go templates are rendered **before** YAML functions run, so a function's arguments can
come from a template, for example `!terraform.output vpc {{ .stack }} vpc_id`.

See [!env](/functions/yaml/env) and [!exec](/functions/yaml/exec).

### 6.2 `!include`

```yaml
vars:
  network: !include config/network.yaml            # base_path-relative
  tags: !include ./tags.json                       # relative to this manifest
  first_subnet: !include config/net.yaml .subnets[0]  # YQ expression
  legacy: !include ../legacy/terraform.tfvars      # HCL becomes YAML data
  readme: !include docs/notes.md                   # unknown extension: a string
  settings: !include catalog/settings.yaml | eval  # evaluate functions inside
env: !include .env                                 # dotenv file becomes a map
```

- Syntax: `!include <path> [<yq-expression>] [| eval]`.
- Format comes from the extension: `.json`, `.yaml`/`.yml`, `.hcl`/`.tf`/`.tfvars` are parsed into data;
  `.env`-style files become maps; every other extension (or none) is a raw string. `!include.raw` always returns the
  text.
- Paths: absolute as written; `./` and `../` relative to the file that contains the tag; any other relative path
  relative to `base_path`.
- Remote files work through go-getter (`https://`, GitHub URLs, `s3::`, `gcs::`, `oci://` with a `//` path).
- Included content is **data**: YAML functions inside an included YAML file are not evaluated unless you add
  `| eval`. Use imports when you need a manifest that is processed.

See [!include](/functions/yaml/include).

### 6.3 `!terraform.output` vs `!terraform.state`

Both read another component's outputs with the same arguments:

```yaml
vars:
  vpc_id: !terraform.state vpc vpc_id                    # current stack
  shared_vpc: !terraform.state vpc plat-ue2-shared vpc_id   # another stack
  first_subnet: !terraform.output vpc .private_subnet_ids[0]
  username: !terraform.state config '.username // "default-user"'
```

| | `!terraform.output` | `!terraform.state` |
|---|---|---|
| How | Generates varfile and backend, selects workspace, runs `init` and `terraform output` | Reads the state file straight from the backend |
| Speed | Slow: downloads providers, runs Terraform | Fast: no Terraform, no providers |
| Backends | Any backend Terraform supports | `local`, `s3`, `gcs`, `azurerm` |
| Arguments | `<component> [<stack>] <output or yq>` | same |

- Prefer `!terraform.state` for speed when the backend is supported; use `!terraform.output` (or `!store`) for other
  backends.
- `!terraform.state` uses the component's `remote_state_backend` when one is configured.
- A YQ default with `//` covers a component that is not provisioned yet or a missing output. Backend or
  authentication failures are still errors, even with a default.
- Skip them while inspecting configuration with `--skip=terraform.state`, `--skip=terraform.output` or
  `--process-functions=false`.

See [!terraform.output](/functions/yaml/terraform.output) and [!terraform.state](/functions/yaml/terraform.state).

### 6.4 When Go templates are evaluated

Templates in stack manifests are on by default (`templates.settings.enabled: true`, with Sprig and Gomplate
functions). They are processed at different phases:

- **Stack manifest templates** are rendered **last**: after all imports are merged, inheritance is applied and the
  component in the stack is found. The context is everything `atmos describe component` returns, such as `.vars`,
  `.settings`, `.env`, `.metadata`, `.atmos_component`, `.atmos_stack`, `.atmos_stack_file` and `.workspace`.

```yaml
terraform:
  vars:
    tags:
      atmos_component: "{{ .atmos_component }}"
      atmos_stack: "{{ .atmos_stack }}"
      workspace: "{{ .workspace }}"
```

- **Import templates** are rendered **first**, before imports are processed, using only the static `context` of the
  import entry. `.yaml.tmpl` / `.yml.tmpl` files are always rendered as templates.
- **YAML functions** in stack values run after the templates are rendered. Inside `locals`, YAML functions resolve
  before templates.
- **Vendoring** templates (`{{ .Version }}`) are rendered by `atmos vendor pull`; custom command templates
  (`{{ .Arguments.x }}`) when the command runs.

Useful controls:

- `templates.settings.evaluations: 2` adds a second pass, for templates that produce templates.
- Keep text for another tool (Helm, ArgoCD, Datadog) with ``{{`{{ .value }}`}}``, or set
  `skip_templates_processing: true` on the import.
- `atmos describe component <c> -s <s> --process-templates=false` shows the configuration before rendering.
- Templates are an escape hatch. Functions such as `atmos.Component` can slow every command that evaluates them.

See [Templates](/templates).

## Key Concepts Cheat Sheet

### Configuration

| Concept | Remember |
|---|---|
| `atmos.yaml` | CLI configuration: paths, naming, settings; not a stack manifest |
| `base_path: "."` | Relative to the `atmos.yaml` directory, not the current directory |
| Folders | `components.terraform.base_path`, `stacks.base_path`, `workflows.base_path` are relative to `base_path` |
| Top-level stacks | `stacks.included_paths` minus `stacks.excluded_paths` |
| `_defaults.yaml` | Convention; excluded by glob; must be imported explicitly |
| Stack name priority | `name` in manifest > `name_template` > `name_pattern` > file name |
| Config discovery | flags > env > profiles > `./atmos.yaml` > Git root > parent dirs > home > system |
| `.atmos.d/` | Fragments auto-merged (Git root first, then next to `atmos.yaml`) |
| CLI config `import` | String entries optional, object entries required; main file wins |
| Edition | `edition: "2026-12"` pins defaults; explicit config always wins |
| Toolchain | `.tool-versions` + `atmos toolchain install`; `toolchain.lock.yaml` for checksums |
| Pin Atmos | `version.use` in `atmos.yaml`, `--use-version` per run |

### Stacks

| Concept | Remember |
|---|---|
| Import order | Imports in list order, then the importing file (last wins at the same level) |
| Scope order | global < component type < base components < component < `overrides` |
| Scope vs order | Component-level beats global-level, whatever the import order |
| Maps | Deep-merged key by key |
| Lists | Replaced by default; `list_merge_strategy: append` or `merge` to change |
| `vars` | Terraform inputs (varfile) |
| `env` | Process environment variables |
| `settings` | Free-form data for Atmos and integrations; not passed to Terraform |
| `metadata` | How Atmos treats the component |
| `overrides` | File-scoped: this manifest and its imports; highest priority |
| Imported overrides | Apply only to components imported after them |
| `locals` | File-scoped, not inherited across imports, not passed to components |

### Components

| Concept | Remember |
|---|---|
| `metadata.component` | Terraform folder; default is the Atmos component name |
| `metadata.inherits` | List; later bases win; own values win over all |
| `metadata.type: abstract` | Blueprint; plan/apply/deploy refused; hidden from `list components` |
| Not inherited | `metadata.inherits` and `metadata.type` |
| `metadata.enabled: false` | Component skipped, no error |
| `metadata.locked: true` | `plan` allowed; `apply`, `deploy`, `destroy`, `import`, `state`, `taint` refused |
| Backend | `backend_type` + `backend.<type>`; Atmos writes `backend.tf.json` |
| `workspace_key_prefix` | explicit > `metadata.name` > `metadata.component` > Atmos component name |
| Workspace | Stack name; `<stack>-<component>` when `metadata.component` differs |
| Workspace override | template > pattern > literal `terraform_workspace` |

### Commands

| Task | Command |
|---|---|
| Plan | `atmos terraform plan vpc -s dev` |
| Apply with approval prompt | `atmos terraform apply vpc -s dev` |
| Apply the saved plan | `atmos terraform apply vpc -s dev --from-plan` |
| Apply without a prompt | `atmos terraform deploy vpc -s dev` |
| Pass native flags | `atmos terraform plan vpc -s dev -- -refresh=false` |
| Final config of a component | `atmos describe component vpc -s dev` |
| All stacks, some sections | `atmos describe stacks --sections=vars` |
| CLI config after merging | `atmos describe config` |
| Stacks with a component | `atmos list stacks -c vpc` |
| Include abstract components | `atmos list components --abstract` |
| Check manifests | `atmos validate stacks` |
| Pull vendored code | `atmos vendor pull [-c vpc] [--tags t]` |
| Run a workflow | `atmos workflow <name> [-f file] [-s stack]` |
| Run from another directory | `atmos -C /path/to/repo <command>` |

### YAML functions and templates

| Concept | Remember |
|---|---|
| `!env NAME default` | Component `env` section, then OS env, then default |
| `!exec` | Shell output; JSON output becomes a list or map |
| `!include` | Parsed by extension; data only unless `\| eval`; `./` is file-relative |
| `!terraform.state` | Reads the backend directly; fast; `local`, `s3`, `gcs`, `azurerm` |
| `!terraform.output` | Runs `init` and `output`; slower; any backend |
| `//` in YQ | Default when the component is not provisioned or the output is missing |
| Tag placement | `!env X` is a function; `"!env X"` is a literal string |
| Stack templates | Rendered last, after merging; context = `describe component` output |
| Import templates | Rendered first, with the import's static `context` |
| Order in values | Templates first, then YAML functions (inside `locals`: functions first) |
| Escape a template | ``{{`{{ ... }}`}}`` |
