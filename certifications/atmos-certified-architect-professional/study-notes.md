# Study Notes

These notes teach the 34 objectives of the Atmos Certified Architect - Professional (ACAP-001), domain by domain and
in objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material is assumed: when a
section needs a basic fact, it gets a one-line reminder and the notes move on to trade-offs, interactions between
files, consequences for state and CI, and operations. Read the linked docs pages for each section, and try the
commands on one of the [example projects](/examples).

## 1. Design patterns and stack organization (20%)

### 1.1 Component catalog, mixins and archetypes

Reminder: imports deep merge in order, and later imports win.

The catalog keeps one folder of reusable configuration per component, so stacks import a component instead of
repeating it. A mature catalog setup has four kinds of files, each with a different job:

| File | Job | Typical content |
|---|---|---|
| `catalog/<component>/defaults.yaml` | The baseline every instance starts from | Abstract component with safe defaults |
| `catalog/<component>/<archetype>.yaml` | A named variant, such as `ha` or `minimal` | Imports the defaults, then inherits and adjusts |
| `catalog/<component>/mixins/<feature>.yaml` | One small, optional toggle | A handful of `vars` for one feature |
| `mixins/region/<region>.yaml`, `mixins/stage/<stage>.yaml` | Context shared by every component | `region`, `stage`, tags |

An **archetype** is an abstract variant (for example `vpc/ha`) that imports and inherits the abstract defaults and
changes a few values. Stacks consume it through `metadata.inherits` and point `metadata.component` at the Terraform
folder.

Design rules that follow from merge order:

- Import from general to specific: region and stage mixins, then catalog defaults, then archetypes and feature
  mixins, then the stack's own values. A mixin imported last silently beats everything before it.
- A component mixin should be small and orthogonal. Two mixins that set the same key make the result depend on
  their order in every stack that imports both.
- The **catalog template** variant (one `.tmpl` manifest imported many times with different `context`) removes
  duplication, but the result is harder to find with a text search and harder to review. The docs prefer
  inheritance from abstract components when it can express the same thing.

See [Component Catalog](/design-patterns/component-catalog), [Catalog with Mixins](/design-patterns/component-catalog/with-mixins)
and [Catalog Template](/design-patterns/component-catalog/template).

### 1.2 Stack organization: layered, hierarchy, multi-region, multi-cloud

The stack layout decides who owns which file, how big a change is, and what a stack name looks like.

| Pattern | Shape | Best for | Watch out for |
|---|---|---|---|
| Basic | One manifest per environment | Small teams, few components | Large files, one owner for everything |
| Layered | One manifest per layer (network, data, compute) per environment | Several teams, CODEOWNERS per layer | Two layers defining the same component |
| Organizational hierarchy | `orgs/<org>/<tenant>/<stage>/<region>.yaml` with `_defaults` at each level | Many accounts and tenants | Import depth |
| Multi-region | Region mixins plus one manifest per region | Same stage in several regions | State and blast radius per region |
| Multi-cloud | One hierarchy per cloud (for Azure: management groups, subscriptions, locations) | Mixed clouds | Name template variables |
| Blueprint | A reusable stack that sets global `vars` for a whole environment | Many similar environments | Component-level values beat global ones |

Consequences to remember:

- **Layers** import catalogs and are owned through CODEOWNERS. If the stack name does not include the layer, all
  layer files of one environment form a single stack. That only works while no two layers define the same
  component.
- **Multi-region**: the best practices keep Terraform state separate per region, which limits the blast radius of a
  regional problem.
- **Multi-cloud**: every variable used in `name_template` should also be a Terraform variable of the components, or
  Terraform reports undeclared variable warnings.
- **Blueprints** set global `vars`. A component-level value in a catalog is more specific than a global value, so the
  blueprint cannot override a catalog default for that key; move the default to the global scope or use
  `overrides` when the blueprint must win.

See [Layered Stack Configuration](/design-patterns/stack-organization/layered-stack-configuration),
[Organizational Hierarchy](/design-patterns/stack-organization/organizational-hierarchy-configuration),
[Multi-Region](/design-patterns/stack-organization/multi-region-configuration) and
[Multi-Cloud](/design-patterns/stack-organization/multi-cloud-configuration).

### 1.3 The defaults pattern and naming

`_defaults.yaml` is a **naming convention**, not a feature. Atmos never imports a parent folder's defaults on its
own: each manifest imports the `_defaults` it needs, and each `_defaults` imports the level above it.

- Exclude defaults from stack discovery with `excluded_paths: ["**/_defaults.yaml"]`; otherwise Atmos treats them as
  top-level stacks.
- Keep the chain to three or four levels. The best-practices page calls deeper import chains a complexity problem:
  a reviewer can no longer predict a value from the files in the pull request.
- When a value is wrong, follow the real imports. A `_defaults.yaml` that nobody imports contributes nothing.

Stack naming at scale:

- Reminder: `name` beats `name_template`, which beats `name_pattern`.
- The stack name feeds the Terraform workspace. **Renaming a stack moves every component to a new workspace**, which
  looks like an empty state to Terraform. Before a rename, pin `metadata.terraform_workspace` (and an explicit backend
  key) to the old values, rename, and verify that `plan` shows no changes.
- `init -reconfigure` does not copy state between keys; moving state is a separate step.

Selectors live in metadata. At the global (stack-wide) scope, `metadata` accepts only selector and policy fields
such as `labels`, `tags`, `custom`, `enabled`, `locked` and the workspace pattern or template. Identity fields
(`component`, `inherits`, `type`, `name`) at global scope are an error. Selector values must stay pure: functions such
as `!terraform.state` in `labels` or `tags` are rejected on commands that enumerate components.

See [Defaults Pattern](/design-patterns/stack-organization/defaults-pattern), [Stack Names](/stacks/name) and
[Component Metadata](/stacks/components/component-metadata).

### 1.4 Inline vs catalog, partial configuration

| Choice | Use when | Cost |
|---|---|---|
| Inline configuration in the stack | A one-off component in one stack, or a small repository | Copies drift when a second stack needs it |
| Catalog import | Two or more stacks deploy the component | One more file to follow |
| Partial configuration | One component's settings come from several owners or concerns | The final value is spread across files |

Partial configuration splits one Atmos component across manifests (for example `vars` in one file and `settings` in
another). It works because every piece has the same component name in the same stack and deep merges.

The limit is the **top-level manifest**. `atmos validate stacks` reports an error when the same component in the
same stack is defined in more than one top-level stack manifest with different configuration, because Atmos cannot
decide which file to use. Split a component across **imports** of one top-level manifest, not across two top-level
manifests that produce the same stack name. If you really need two different configurations, give the instances
different names.

See [Inline Component Configuration](/design-patterns/inline-component-configuration),
[Partial Component Configuration](/design-patterns/configuration-composition/partial-component-configuration) and
[validate stacks](/cli/commands/validate/stacks).

### 1.5 Multiple component instances

Deploy one Terraform folder several times in a stack by giving each instance its own Atmos name and the same
`metadata.component`.

```yaml
components:
  terraform:
    vpc/1:
      metadata:
        component: vpc
      vars: { cidr_block: "10.1.0.0/16" }
    vpc/2:
      metadata:
        component: vpc
      vars: { cidr_block: "10.2.0.0/16" }
```

What this does to state, checked with `describe component` in stack `dev`:

| Instance | Backend key prefix | Workspace |
|---|---|---|
| `vpc/1` | `vpc` | `dev-vpc-1` |
| `vpc/2` (inherits an abstract base that sets `component: vpc`) | `vpc` | `dev-vpc-2` |
| `vpc/3` with `component: vpc/v2` and `name: vpc` | `vpc` | `dev-vpc-3` |

- Instances share the key prefix of the folder but get distinct workspaces (`<stack>-<component>`, with `/` turned
  into `-`), so their states never collide.
- `metadata.component` is inherited, so an instance that only inherits from a base that sets it still points to the
  right folder.
- `metadata.name` gives a stable logical identity for the prefix. Moving `vpc/3` to a `vpc/v2` folder keeps prefix
  `vpc` because `metadata.name` wins over `metadata.component`.
- Put shared defaults in an abstract base and inherit it; the instances keep only what differs.

See [Multiple Component Instances](/design-patterns/inheritance-patterns/multiple-component-instances) and
[Workspaces](/components/terraform/workspaces).

### 1.6 Anti-patterns

Anti-patterns from the design-pattern and best-practice pages, with the reason each one hurts at scale:

| Anti-pattern | Why it hurts | Better |
|---|---|---|
| Import chains deeper than three or four levels | Nobody can predict a value from a diff | Flatten; use mixins and archetypes |
| Factories inside components (one component creating many unrelated things from a map) | Huge blast radius, slow plans, one state for everything | One component per lifecycle; multiple instances |
| Mixing lifecycles in one component | A frequent change re-plans stable resources | Split by rate of change and ownership |
| YAML anchors shared across files | Anchors are resolved per file; they do not cross imports | Imports, inheritance or catalog defaults |
| `terraform.workspace` conditionals in Terraform code | Configuration hidden in code, invisible to Atmos | Stack `vars` per environment |
| Vendoring several versions to the same path | Each pull overwrites the other | `{{ .Version }}` in `targets` or separate folders |
| A version string inside `workspace_key_prefix` | Every upgrade moves state | `metadata.name` for a stable prefix |
| A catalog template where inheritance would do | Generated configuration is hard to find and review | Abstract components and `inherits` |
| Global `vars` used to configure one team's components | Values leak to every component in the stack | `overrides` in the team manifest |

See [Best Practices](/best-practices), [Stack best practices](/best-practices/stacks) and
[Component best practices](/best-practices/components).

## 2. Advanced composition (15%)

### 2.1 Multiple inheritance order

Reminder: `metadata.inherits` is a list, later entries win over earlier ones, and the component's own values win
over all bases.

The professional detail: each entry brings **its whole chain**. Atmos resolves every base with its own bases first,
then merges the entries in list order. So a value from the base of a later entry beats a value set directly by an
earlier entry.

```yaml
components:
  terraform:
    base/a:   { metadata: { type: abstract }, vars: { who: A } }
    base/c:   { metadata: { type: abstract, inherits: [base/a] } }
    base/i:   { metadata: { type: abstract }, vars: { who: I } }
    app:
      metadata:
        component: vpc
        inherits: [base/i, base/c]
```

`app` gets `who: A`. `base/i` comes first, then the chain of `base/c` (which carries `A` from `base/a`) is merged on
top of it. The `inheritance` field of `describe component` lists the resolved chain, most specific first
(`base/c`, `base/a`, `base/i`).

- Order the list from the most general base to the most specific one. A broad mixin listed last can undo
  a specific base listed before it.
- To check a result, read `inheritance` and `--provenance` instead of reasoning about the files.
- Lists in `vars` follow `settings.list_merge_strategy` (replace by default), so a later base replaces a list from an
  earlier one instead of extending it.

See [Multiple Inheritance](/design-patterns/inheritance-patterns/multiple-inheritance) and
[Inheritance](/howto/inheritance).

### 2.2 Abstract components and inheritance chains

Reminder: `type: abstract` marks a blueprint that cannot be deployed.

- Chains can be several levels deep: `vpc/ha` inherits `vpc/defaults`, and a concrete instance inherits `vpc/ha`.
- `metadata.component` travels down the chain. A concrete instance that inherits from a base that sets it does not
  need to repeat it.
- `metadata.inherits` and `metadata.type` are **not** inherited: a component that inherits an abstract base is
  concrete unless it says otherwise.
- Other metadata merges with precedence: stack-wide `metadata` (global scope), then the inherits chain, then the
  component's own `metadata`. `stacks.inherit.metadata` in `atmos.yaml` (environment variable
  `ATMOS_STACKS_INHERIT_METADATA`) controls whether metadata is inherited through the chain; it is on by default.

See [Abstract Component](/design-patterns/inheritance-patterns/abstract-component),
[Component Inheritance](/design-patterns/inheritance-patterns/component-inheritance) and
[Inherit settings](/cli/configuration/stacks/inherit).

### 2.3 `overrides` scope

Problem: several team manifests are imported into one top-level stack. Global `vars` deep merge across the whole
stack, so one team's global values change another team's components. `overrides` solves this by staying inside a
file boundary: it applies to the components defined in the current manifest and its imports.

| Where | Sections it can set |
|---|---|
| `overrides` (global) | `command`, `env`, `hooks`, `providers`, `settings`, `vars` |
| `terraform.overrides` | The same, plus `generate` |
| `helmfile.overrides` | `command`, `env`, `settings`, `vars` |

Rules to remember:

- `overrides` has the highest priority: it beats the component's own `vars`.
- In one file, `terraform.overrides` deep merges over global `overrides`, so the type-specific value wins.
- Inline overrides win over imported overrides when both set the same key at the same scope.
- `terraform.overrides.generate` is file-scoped too and has the highest priority among generated file definitions.

When `overrides` is unnecessary: if a top-level stack imports one blueprint and there are no competing team
manifests, plain `vars` in the importing file are enough, because the importing file's values already beat the
imported ones.

See [Overrides](/stacks/overrides) and [Component Overrides](/design-patterns/configuration-composition/component-overrides).

### 2.4 Conditional and templated imports

**Conditional imports** use `when` on an object import entry. A skipped import is never read, so it cannot fail and
contributes nothing.

| `when` value | Imports when |
|---|---|
| `ci` / `local` | Atmos detects a CI environment / does not |
| `always` / `never` | Always / never |
| `!cel <expression>` | The CEL expression is true; it can read `labels`, `tags` and `env` |
| A list | Every condition holds |
| A map with `all`, `any`, `not` | The combined condition holds |

How metadata reaches a condition:

- Only **stack-wide** `metadata.labels` and `metadata.tags` take part; component metadata cannot decide whether a whole
  file is imported.
- Imports are evaluated in declaration order. Labels from earlier imports are visible to later conditions; later
  imports never change earlier decisions, and a file cannot enable itself by declaring a label inside itself.
- The current manifest's labels beat imported labels, even when `metadata` is written after `import`.
- A condition that cannot be evaluated (missing label, unset variable) does not match, so the import is skipped. Use
  `has(...)` for optional labels and compare booleans with `true`, not the string `"true"`.
- An `env` flag changes the configuration. Keep it identical in local and CI runs, and between plan and apply.

**Templated imports** pass `context` to a manifest that uses Go templates:

- An import path can itself use values (settings, vars, env) contributed by earlier imports.
- A key that is missing from `context` fails the render, even with `| default`; guard with `index`, or set
  `ignore_missing_template_values: true` on the import.
- Templates inside YAML comments are still rendered, so a commented-out template can break an import.

**Remote imports** (`git::`, `github.com/`, `s3::`, `gcs::`, `oci://`, `https://`) bring configuration, not
component code: pair them with `source` or vendoring. A remote repository is fetched once per invocation; `ttl` on
the import (or `imports.ttl` in `atmos.yaml`) reuses the clone across invocations.

See [Imports](/stacks/imports) and the [conditional-imports example](/examples/conditional-imports).

### 2.5 `locals`

Reminder: `locals` are file-scoped helpers for templates; they are not inherited across imports and are not passed
to components.

- Locals can reference each other in any order. Atmos sorts them by dependency and reports a cycle as an error.
- A local can read `vars`, `settings` and `env` **defined in the same file**, not values merged in from imports. A
  local that reads `.settings` in a file without a `settings` section fails with a "map has no entry for key"
  error.
- Inside `locals`, YAML functions resolve before templates (the opposite of stack values). A local can hold the
  result of a function and then be used in a template.
- A file with `locals` is processed with templates enabled.
- `atmos describe locals` shows the resolved locals for a stack, which is the quickest check for a cycle or a missing
  key.

```yaml
# stacks/orgs/acme/plat/dev/us-east-2.yaml
vars:
  stage: dev
locals:
  prefix: "acme-{{ .vars.stage }}"
  bucket: "{{ .locals.prefix }}-artifacts"
components:
  terraform:
    s3:
      vars:
        name: "{{ .locals.bucket }}"
```

See [Locals](/stacks/locals) and [Locals pattern](/design-patterns/configuration-composition/locals).

### 2.6 `generate`

`generate` writes auxiliary files into the component folder, such as extra `.tf` files or configuration files.

- File content follows the extension of the file name: a map value is written as HCL for `.tf` and `.hcl`, as JSON
  for `.json`, as YAML for `.yaml`, and as JSON otherwise. A string value is a Go template.
- The template context includes `vars`, `settings`, `env`, `backend`, `providers`, `metadata`, `atmos_component`,
  `atmos_stack`, `component` and `workspace`.
- `generate` is inherited and deep merged like other sections; `terraform.overrides.generate` is file-scoped and wins.
- Files are written into the folder of the resolved `metadata.component`. Generation applies to Terraform,
  Kubernetes and Helm components; a CloudFormation component returns an error.
- Automatic generation during `terraform` commands is controlled by `components.terraform.auto_generate_files`
  (off by default). Without it, generate on demand.
- Name override files `override.tf` or `*_override.tf(.json)` when you want Terraform's override semantics.

See [Generate](/stacks/generate) and [generate files](/cli/commands/terraform/generate/files).

## 3. Terraform with Atmos (20%)

### 3.1 Backends at scale

Reminder: `backend_type` plus `backend.<type>` produce the generated backend file.

Backends deep merge across scopes like any other section. Put each part at the level that owns it: the bucket and
encryption in the organization `_defaults`, the region in a region mixin, and anything component-specific on the
component.

- `remote_state_backend_type` and `remote_state_backend` override the backend **for reads only**. `!terraform.state`
  and the remote-state module use them, so readers can use a read-only role while writers use a write role.
- A brownfield root module that already declares its backend needs `components.terraform.auto_generate_backend_file:
  false`, or Terraform sees two backend declarations.
- The `http` backend keeps credentials you put in the backend configuration in plain text in the generated backend
  file, in `.terraform/` and in planfiles. Pass them with `TF_HTTP_USERNAME` and `TF_HTTP_PASSWORD` instead. The
  `http` backend does not support workspaces.
- Separate state per region or account limits the blast radius of a state problem and keeps access policies simple.

See [Backends](/components/terraform/backends) and [Backend (stacks)](/stacks/backend).

### 3.2 Backend provisioning

`provision.backend` lets Atmos create the state backend before the first `init`, solving the chicken-and-egg problem
of a bucket that Terraform itself would have to create.

- Off by default; enable it with `provision.backend.enabled: true`. Put it under `terraform.provision` in a
  `_defaults` file to enable it for a whole stack or organization.
- Supported for S3 and `azurerm`. The S3 bucket is created with secure defaults: versioning, AES-256 encryption,
  blocked public access, and tags.
- Cross-account creation uses the nested `assume_role.role_arn` of the backend configuration.
- Provisioning is idempotent: an existing backend is left as is.
- For Azure, the location comes from the identity used.

```shell
atmos terraform backend create vpc -s plat-ue2-dev      # create the backend now, without running Terraform
atmos terraform backend list -s plat-ue2-dev            # read from stack config; does not authenticate
atmos terraform backend delete vpc -s plat-ue2-dev --force
```

See [atmos terraform backend](/cli/commands/terraform/terraform-backend), [provision.backend](/stacks/components/provision/backend)
and [terraform backend](/cli/commands/terraform/terraform-backend).

### 3.3 Workspaces and state keys

Reminder: workspace = stack name, or `<stack>-<component>` when the Atmos name differs from `metadata.component`;
`terraform_workspace_template` beats `terraform_workspace_pattern`, which beats `terraform_workspace`.

The professional questions are about consequences:

| Change | Effect on state | Safe approach |
|---|---|---|
| Rename a stack (`name`, template inputs) | New workspace for every component | Pin `metadata.terraform_workspace` first |
| Rename an Atmos component | New workspace (`<stack>-<new-name>`) | Pin the workspace, or move state with `state pull` / `push` |
| Move a component to a new folder (`vpc` to `vpc/v2`) | New key prefix | Set `metadata.name` to keep the prefix |
| Change `workspace_key_prefix` | New state path | Avoid; never put a version in it |
| Change the backend bucket or key | New state location | Migrate state explicitly; `init -reconfigure` does not copy it |

```yaml
# Keep an existing workspace while renaming the component
components:
  terraform:
    network-primary:
      metadata:
        component: vpc
        terraform_workspace: plat-ue2-prod-vpc
```

Key prefix priority (reminder): explicit `workspace_key_prefix`, then `metadata.name`, then `metadata.component`,
then the Atmos component name.

See [Workspaces](/components/terraform/workspaces) and
[Rename a component safely](/tutorials/atmos-component-migrations-in-yaml).

### 3.4 Providers in stacks

- The `providers` section is written to `providers_override.tf.json` in the component folder. Terraform merges it over
  the providers declared in code.
- It merges like other sections: global, then base components, then the component.
- A dot in the key creates an alias: `aws.uswest2` becomes a second `aws` provider with `alias = "uswest2"`.
- A list value for a provider (several configurations of one provider) is replaced, not appended, during
  inheritance unless `settings.list_merge_strategy` says otherwise.
- `overrides.providers` can change provider settings for one team's components only.

See [Providers](/components/terraform/providers) and [Providers (stacks)](/stacks/providers).

### 3.5 State migrations with `atmos terraform migrate`

`atmos terraform migrate` runs your own tfmigrate migrations in the component's Atmos context: Atmos prepares
sources, the workdir, the generated backend and varfile, the auth identity and the workspace before tfmigrate runs.

| Subcommand | Purpose |
|---|---|
| `migrate plan` | Preview a migration without changing state |
| `migrate apply` | Run the migration |
| `migrate list` | List migrations and whether they ran |

- `--migration` selects one migration file. Without it, the command runs in **history mode**: it applies every
  pending migration and records them in a history file.
- History is stored at `tfmigrate/<stack>/<component>/<workspace>/history.json` in the same S3 or GCS bucket as the
  state, so CI and laptops agree on what already ran.
- The tfmigrate configuration comes from `--tfmigrate-config` (or `ATMOS_TFMIGRATE_CONFIG`, `TFMIGRATE_CONFIG`), with
  `.tfmigrate.hcl` as the default file.
- `plan` and `apply` accept the multi-component selectors, including `--affected`; `--skip-init` skips the init step.
- Applying a single migration file with `--migration` is not idempotent: running it twice tries the moves again.
  Prefer history mode in CI.
- The `tfmigrate` hook kind runs a migration before Terraform plan and apply, so a refactor and its state move ship
  in one pull request.

See [terraform migrate](/cli/commands/terraform/migrate) and the [hooks-tfmigrate example](/examples/hooks-tfmigrate).

### 3.6 Varfiles, planfiles, `deploy` and `clean`

Reminder: `plan` saves a planfile; `apply --from-plan` applies it; `deploy` applies without a prompt.

Planfiles:

- The default planfile is `<stack>-<component>.planfile` in the component folder. `--planfile <path>` applies a
  specific file; Terraform's `-out` sets a custom name on plan.
- `components.terraform.plan.skip_planfile` (environment variable `ATMOS_COMPONENTS_TERRAFORM_PLAN_SKIP_PLANFILE`)
  stops Atmos from writing a planfile, for backends that do not support them.
- A planfile is tied to the credentials and configuration that produced it. Planning with one role and applying with
  another breaks the saved plan.
- With planfile storage in CI, `deploy` can verify the stored plan against a fresh one before applying:
  `components.terraform.planfiles.verify` (`fail`, `warn` or `off`), `required`, and the `--verify-plan` flag.
- `atmos terraform generate planfile` exports a plan as JSON or YAML for policy tools; `plan-diff` compares two plans.

Varfiles:

- `atmos terraform generate varfile` writes the varfile without running Terraform. Values from secret functions are
  left out unless you pass `--with-secrets` (or set `ATMOS_WITH_SECRETS`).

`clean`:

| Command | Removes |
|---|---|
| `atmos terraform clean vpc -s dev` | `.terraform/`, the lock file, that instance's varfile and planfile, `providers_override.tf.json` and its local state under `terraform.tfstate.d` |
| `--skip-lock-file` | The same, but keeps `.terraform.lock.hcl` |
| `--dry-run` | Nothing; shows what would be removed |
| `--force` | Skips the confirmation |

See [Planfiles](/components/terraform/planfiles), [terraform deploy](/cli/commands/terraform/deploy),
[terraform clean](/cli/commands/terraform/clean) and [Terraform usage](/cli/commands/terraform/usage).

### 3.7 HCL stacks

HCL stacks let teams that already write Terraform Stacks files (`*.tfcomponent.hcl`, `*.tfdeploy.hcl`) run them as
Atmos stacks. The feature is experimental and comes from the stack-adapter plugin.

- Atmos imports the HCL with `tfdeploy://` and `tfcomponent://` import schemes, so the HCL files stay the source of
  truth and Atmos adds its stacks, auth and CI.
- `managed_stacks` lists which stacks Atmos runs, keyed by the **final Atmos stack name**. Discovery alone only
  produces an inventory; nothing runs until a stack is managed.
- Importing does not move state. Existing HCL stack deployments keep their state where it is.
- Current limits: no remote modules, no dynamic expansion, no nested stacks.

See [HCL Stacks](/components/terraform/hcl-stacks) and the [hcl-stacks example](/examples/hcl-stacks).

## 4. Data sharing and dependencies (15%)

### 4.1 `!terraform.state` vs `!terraform.output` vs remote state

Reminder: `!terraform.state` reads the backend directly; `!terraform.output` runs Terraform.

| Method | How it reads | Speed | Needs | Best for |
|---|---|---|---|---|
| `!terraform.state` | Reads the state file from the backend (`local`, `s3`, `gcs`, `azurerm`) | Fast | Read access to the producer's backend | Most stack-level wiring |
| `!terraform.output` | Runs `init`, selects the workspace, runs `output` | Slow | Terraform, the component code, backend access | Any backend, including ones the state reader does not support |
| Remote-state Terraform module | Terraform reads Atmos stack config, then the state | At plan time | `atmos.yaml` reachable from Terraform | Values used inside Terraform code |
| `atmos.Component` template function | Loads the component, including outputs | Slow | Same as `!terraform.output` | Templates that need the whole component |

Operational facts:

- Both functions use `remote_state_backend` when it is set, so readers can have a read-only role.
- Results are cached per command run; repeated references to the same output do not read the state again.
- The YQ default `//` handles a component that is not provisioned yet. Component-owned `mocks` and `--use-mocks`
  provide values for planning before the producer exists.
- `describe affected`, `describe stacks` and CI matrix generation evaluate these functions too, so those jobs need
  backend access (or `--skip=terraform.output`, `--process-functions=false`, or an identity).
- Since edition `2026-12-02`, in `warn` and `silent` error modes a `!terraform.state` read that is denied access
  degrades to a computed placeholder instead of failing; strict mode still fails, and misconfigured backends stay
  fatal.
- The remote-state module needs `atmos.yaml` at plan time; set `ATMOS_CLI_CONFIG_PATH` and `ATMOS_BASE_PATH` when
  Terraform runs outside the repository root. For brownfield values with no state, the module supports a `static`
  remote state backend.

See [Sharing State](/stacks/sharing-state), [!terraform.state](/functions/yaml/terraform.state) and
[Remote State Module](/stacks/sharing-state/remote-state-module).

### 4.2 Stores and `!store`

Stores decouple producers from consumers: the producer publishes values, consumers read them by key, and nobody needs
access to anybody's Terraform state.

| Kind | Backed by |
|---|---|
| `aws/ssm`, `aws/asm` | SSM Parameter Store, Secrets Manager |
| `azure/keyvault` | Azure Key Vault |
| `gcp/secretmanager` | Google Secret Manager |
| `redis`, `artifactory` | Redis, JFrog Artifactory |
| `github/actions` | GitHub Actions secrets (a write target; values are readable only inside a runner) |

- Options include `prefix`, `stack_delimiter`, `read_role_arn` and `write_role_arn`, and `identity` to authenticate a
  store with an Atmos Auth identity. `kind` is the current field; the legacy `type` is still read, but `kind` wins.
- `secret: true` makes a store readable only through `!secret`. `redis` and `artifactory` cannot be secret stores.
- Read a component's published value with `!store <store> [stack] <component> <key>`, with optional `| default` and
  `| query`; read any key with `!store.get <store> <key>`.
- Publish outputs with a store hook after apply. The hook writes each output under `prefix/stack/component/key`.

```yaml
components:
  terraform:
    vpc:
      hooks:
        publish:
          kind: store
          events: [after.terraform.apply]
          name: prod/ssm
          outputs:
            vpc_id: .vpc_id
    eks:
      vars:
        vpc_id: !store prod/ssm vpc vpc_id
```

See [Using stores](/stacks/sharing-state/stores), [!store](/functions/yaml/store) and
[Stores configuration](/cli/configuration/stores).

### 4.3 Component dependencies

`dependencies` declares what a component needs, so Atmos can order runs, select related components and detect
affected changes.

| Key | Meaning |
|---|---|
| `dependencies.components` | Other component instances: `name`, optional `stack`, optional `kind` (for example `helmfile`), `required` |
| `dependencies.files` / `dependencies.folders` | External files or folders; a change marks the component affected |
| `dependencies.tools` | Required CLI tool versions |

- Dependencies are **required by default**. A required target that is missing, disabled or abstract is an error when
  the declaring component is processed. `required: false` (or a template) relaxes it for optional integrations.
- In inheritance the list is **replaced**, not appended: a child's list drops the parent's entries unless
  `settings.list_merge_strategy: append`.
- `settings.depends_on` is the deprecated form. `atmos validate stacks` warns about it, and `atmos doctor --fix`
  migrates it to `dependencies.components` when the effective dependencies stay the same.
- Multi-component Terraform runs use the graph: `--include-dependents[=N]` adds components that depend on the
  selection, and `--include-dependencies[=N]` adds prerequisites, even from other stacks (another account or region).
  With `destroy`, Atmos warns, because prerequisites would be destroyed too.

See [Component dependencies](/stacks/dependencies/components) and [Dependencies](/stacks/dependencies).

### 4.4 `describe dependents` and `list dependencies`

The two commands answer opposite questions.

| Command | Question | Scope |
|---|---|---|
| `atmos describe dependents vpc -s prod` | Who depends on `vpc` in `prod`? | **Direct** dependents only |
| `atmos list dependencies app -s prod` | What does `app` need, and in which order? | The whole graph, with direction |

- `describe dependents` returns only direct dependents. With a chain `net` then `app` then `web`, the dependents of
  `net` are just `app`; ask again for `app` to find `web`.
- `list dependencies` takes `--direction forward|reverse|both` and `--format tree|json|yaml|levels`. The `levels`
  format numbers execution levels: for `web` (forward), `web` is level 0, `app` level 1, `net` level 2.
- `list dependencies` still reports a graph with cycles instead of failing, which helps find the cycle.
- Use `describe dependents` before changing outputs of a shared component; use `list dependencies --format levels`
  to plan a manual rollout order.

See [describe dependents](/cli/commands/describe/dependents) and [list dependencies](/cli/commands/list/dependencies).

## 5. Version management and vendoring at scale (10%)

### 5.1 Versioning strategies

The docs split the choice in two: a **deployment strategy** (how a version moves through environments) and a
**folder organization** (how versions sit in the repository). Continuous version deployment is the recommended
default for most teams.

| Deployment strategy | Model | Convergence | Feedback | Automation | Fits |
|---|---|---|---|---|---|
| Continuous version deployment | Trunk-based | Very high | Strong | Required | Most teams |
| Git Flow, branches as channels | Branch-based | Medium | Medium | Optional | Organizations with established branch workflows |

| Folder organization | Shape | Convergence | Overhead | Fits |
|---|---|---|---|---|
| Folder-based versioning | One folder per major version (`vpc/v1`, `vpc/v2`); stacks pick a folder | High | Low | The simple, explicit default |
| Release tracks / channels | Track folders (`alpha/vpc`, `beta/vpc`, `prod/vpc`) | High | Medium | Coordinated progression across many environments |
| Strict version pinning | A folder per exact version (`vpc/1.2.3`) | Low | High | Exact version tracking and audit needs |
| Source-based versioning | `source` on the component with a version; fetched just in time | Low | Low | Per-environment pins without vendored files |

Consequences the patterns warn about:

- **Strict pinning** optimizes for divergence: environments drift apart, feedback arrives late, promotion becomes
  lockstep, and updating many pins is operational overhead.
- **Source-based versioning** keeps no local copy: no audit trail of component code in Git, no diff review before
  deploy, and runs need network access. In exchange there are no vendor files and repositories stay small.
- **Every folder-based approach** changes `metadata.component` when a stack moves to another folder. Keep the backend
  key stable with `metadata.name` on the catalog base; never put a version in `workspace_key_prefix`.

Two complementary techniques work with any strategy: **vendoring** copies component versions into the repository with
a manifest that records their origin, and the **version tracker** manages versions of external artifacts (tools,
GitHub Actions refs, images) in `version.tracks` of `atmos.yaml`, locked in `versions.lock.yaml` and read in stacks
with `!version`.

See [Version Management](/design-patterns/version-management),
[Strict Version Pinning](/design-patterns/version-management/strict-version-pinning) and
[Source-Based Versioning](/design-patterns/version-management/source-based-versioning).

### 5.2 Vendor manifests

Reminder: `vendor.yaml` (`apiVersion: atmos/v1`, `kind: AtmosVendorConfig`) lists `spec.sources`; `atmos vendor
pull` fetches them.

Manifests at scale:

- `spec.imports` splits the manifest by layer or team; globs such as `vendor/**/*` are allowed, and the extension
  defaults to `.yaml`.
- `targets` can use `{{ .Component }}` and `{{ .Version }}` (and template functions) so different versions land in
  different folders.
- `tags` let CI vendor a subset (`vendor pull --tags networking`); `component` lets one source be pulled with `-c`.
- `included_paths` and `excluded_paths` take globs with `**`; to exclude a deep folder, the pattern must match the
  nested path.
- `retry` adds backoff for flaky networks; without it, a download is not retried.
- Private Git hosts: Atmos injects `ATMOS_GITHUB_TOKEN` or `GITHUB_TOKEN` for GitHub by default; GitLab and Bitbucket
  injection must be enabled in `atmos.yaml`.

Path anchoring changed in edition `2026-12-04`:

| Path | Resolves against (current editions) |
|---|---|
| Relative `targets` | The Atmos `base_path` when `vendor.base_path` locates the manifest; otherwise the manifest's folder |
| Relative local `source` in the root manifest | The folder of that manifest |
| Relative local `source` in an imported manifest | The imported manifest's own folder |

Projects pinned before `2026-12-04` anchor both to the root manifest's folder.

When `--component` is not declared in `vendor.yaml`, the vendor commands fall back to the component's own
`component.yaml`.

See [Vendor manifest](/vendor/vendor-config), [Vendor sources](/vendor/config/sources) and
[Vendor imports](/vendor/config/imports).

### 5.3 Pinning, upgrades and verification

Three commands cover the upgrade cycle, plus the lock file that records what was vendored.

| Command | What it does | Writes? |
|---|---|---|
| `atmos vendor update --check` | Lists newer Git tags for each source, honoring constraints | No |
| `atmos vendor update` | Updates `version` in the file that declares each source | Yes |
| `atmos vendor update --pull` | Updates versions, then pulls the new code | Yes |
| `atmos vendor diff -c vpc` | Diffs the pinned version against the latest tag (or `--from` / `--to`) | No |
| `atmos vendor verify` | Compares files on disk with `vendor.lock.yaml`; exits non-zero on drift | No |

`vendor update` details:

- Only Git sources are checked; templated versions and non-Git sources are skipped and reported.
- Per-source `constraints` limit eligible versions: a semver range in `version`, `excluded_versions` (exact or
  wildcard), and `no_prereleases`.
- Selectors: `--component` (repeatable), `--tags`, `--stack` and `--labels`, and `--group` for a named
  `vendor.update.groups` selection. `--outdated` shows only sources with an update.
- `--pull-request` commits, pushes and opens or updates a pull request; it is the native replacement for the old
  component updater action.

```yaml
sources:
  - component: vpc
    source: github.com/cloudposse-terraform-components/aws-vpc.git//src?ref={{ .Version }}
    version: v1.3.0
    constraints:
      version: ">=1.0.0, <2.0.0"
      excluded_versions: ["1.5.*"]
      no_prereleases: true
```

The lock file:

- `vendor.lock.yaml` holds a SHA-256 receipt per vendored file. `vendor pull` and `vendor update --pull` write it.
- `vendor.lock.enforcement` decides what `vendor pull` does on drift: `warn` (default, re-fetch and warn), `silent`
  (re-fetch quietly) or `strict` (refuse before any write unless `--refresh-lock` is passed).
- `vendor verify` never fetches or writes; run it in CI to catch hand edits to vendored code.

See [vendor update](/cli/commands/vendor/vendor-update), [vendor diff](/cli/commands/vendor/vendor-diff),
[vendor verify](/cli/commands/vendor/vendor-verify) and [Vendor configuration](/cli/configuration/vendor).

## 6. Platform-wide design (10%)

### 6.1 Identity topology

Atmos Auth separates **providers** (where you sign in: SSO, SAML, GitHub OIDC, Azure, GCP) from **identities** (the
credentials a command runs with). An identity reaches its provider directly (`via.provider`) or through another
identity (`via.identity`), which builds role chains.

```yaml
auth:
  providers:
    company-sso:
      kind: aws/iam-identity-center
      region: us-east-1
      start_url: https://example.awsapps.com/start
  identities:
    platform-admin:
      kind: aws/permission-set
      via: { provider: company-sso }
      principal: { name: PlatformAdmin, account: { name: core-identity } }
    prod-deploy:
      kind: aws/assume-role
      via: { identity: platform-admin }
      principal: { assume_role: arn:aws:iam::111111111111:role/terraform }
```

Topology decisions:

- **Default identity per stack**: stacks can set `auth` at the top level, in a component-type section, or on a
  component. A component default beats a component-type default, which beats a stack-level default, so exactly one
  default survives. Two defaults at the same level conflict: Atmos asks which one to use in a terminal, and fails
  without one.
- This lets one `atmos terraform deploy --all` run span stacks in different accounts, each with its own identity.
- `container` and `emulator` components do not receive stack-level `auth`; set it on the component or a base.
- **Profiles** keep developer and CI configuration apart: for example SSO identities in `profiles/developer`, a GitHub
  OIDC identity in `profiles/ci`, selected with `--profile` or `ATMOS_PROFILE`.
- **Integrations** (`aws/ecr`, `aws/eks`, `gcp/gke`, `github/sts`) derive client credentials from an identity (or,
  for `github/sts`, from the `atmos/pro` provider).
- `--identity=false` (or `ATMOS_IDENTITY=false`) turns Atmos Auth off and falls back to the cloud SDK credential
  chain, for CI that already has credentials.
- Stores and planfile storage can use their own `identity`, independent of the component's identity.

See [Auth configuration](/cli/configuration/auth), [Stack auth](/stacks/auth) and
[Profiles](/cli/configuration/profiles).

### 6.2 Where validation and policies run

Atmos has two families of checks. Knowing which one runs where is the design question.

| Mechanism | Configured in | Runs | Blocks |
|---|---|---|---|
| `atmos validate stacks` | Built-in, plus the manifest JSON Schema | On demand and in CI | Invalid YAML, broken imports, schema errors, conflicting duplicates |
| JSON Schema and OPA component validation | `settings.validation` on the component, `schemas` in `atmos.yaml` | `atmos validate component`, and before the component is provisioned (for example `terraform apply`) | Provisioning when a rule fails |
| Policies (experimental) | Policy documents in `policy.d/` (or `ATMOS_POLICY_DIR`) | At the input they target | The command, with exit code 77 |

Policy inputs and when they are evaluated:

| `on:` | Evaluated |
|---|---|
| `command` | Before argument validation and pre-run hooks of any command |
| `component.command` | During stack resolution, before templates, functions and tools run |
| `function`, `source`, `plugin` | Before a YAML function or template call, a guarded source access, or plugin use |
| `terraform.plan` | After a successful saved plan and before saved-plan apply |
| `operation` | At a component's lifecycle hook events |
| `atmos.affected` | During affected analysis, before filtering |

- OPA policies for components read structured input, including `process_env`, so a rule can refuse to run a
  privileged component inside GitHub Actions. It fails validation; it does not skip the job.
- Policy enforcement in CI must come from a **protected source**: check out the policies from a protected revision,
  point `ATMOS_POLICY_DIR` at that absolute path, and make the job required. A policy directory in the pull request's
  own checkout can be edited by the pull request.

See [Validation overview](/validation/validating), [OPA validation](/validation/opa), [Policies](/policies) and
[Policy configuration](/policies/configuration).

### 6.3 CI topology

`atmos describe affected` compares two revisions and reports the component instances that changed. It is the core
of an affected-only pipeline.

How the base is chosen (highest first): `--base`, the deprecated `--ref` / `--sha`, CI auto-detection when
`ci.enabled: true`, then `refs/remotes/origin/HEAD`.

| GitHub event | Base when `ci.enabled: true` |
|---|---|
| Open pull request | The fork point (`git merge-base` with the target), so an outdated branch reports only its own changes |
| Merged pull request | Chosen from the checked-out commit (head, merge commit or test merge) to give the net change |
| Push | The previous commit from the event (`HEAD~1` after a force push) |
| Merge group | The merge queue base |

What marks a component affected:

- A change in the component folder (or a local module it uses) marks every instance of it, before stack sections
  are compared.
- A change in one of the evaluated sections: `vars`, `env`, `settings`, `metadata`, `providers`, `backend`,
  `remote_state_backend`, `auth`, `command`, `dependencies`, `source`, `provision`, `generate` and a few more.
- A change in a file or folder listed in `dependencies.files` or `dependencies.folders`.
- Not evaluated: `locals` and `overrides` (their effect shows in the merged sections), `inheritance`, `retry` and
  `hooks`. `describe.affected.sections` replaces the evaluated list (`metadata` and `settings` are always kept).

Build the CI matrix with `atmos describe affected --format=matrix --labels=ci:auto`, then:

- Use labels to keep privileged or network-restricted components out of CI: a default `ci: auto` label and
  `ci: manual` on exceptions. Matching is positive only, and an empty `--labels=` applies no filter at all.
- `--include-dependents` adds instances that depend on an affected one.
- `describe affected` evaluates templates and YAML functions in both revisions, so it may need an identity, or
  `--skip` / `--process-functions=false` when outputs are not needed.
- Plan on pull requests, store the planfiles, and apply on merge with plan verification, so the applied plan is the
  reviewed one.

See [describe affected](/cli/commands/describe/affected), [CI](/ci) and
[Deploy affected](/integrations/github-actions/deploy-affected).

### 6.4 Stores vs remote state

The choice is about coupling and access, not syntax.

| Question | Remote state (`!terraform.state`, remote-state module) | Stores (`!store`) |
|---|---|---|
| Extra infrastructure | None; reads existing state | A store (SSM, Key Vault, Redis, and others) |
| Consumer access | Read access to the producer's state backend | Read access to the store only |
| Who decides what is shared | Every output is readable | The producer publishes selected values |
| When values change | As soon as state changes | When the producer's hook runs after apply |
| Cross-tool and cross-cloud | Terraform state only | Any tool that reads the store |
| Brownfield values with no state | `static` remote state backend | Write the value into the store |

Guidance:

- Use `!terraform.state` inside one trust boundary where readers may see the producer's state.
- Use stores across account, team or organization boundaries, when state holds sensitive data, or when non-Terraform
  tools (Helmfile, scripts, other clouds) need the value.
- Use `!terraform.output` only when the backend type is not supported by `!terraform.state`.
- Remember the failure modes: remote state fails without backend access; a store returns stale data if the publish
  hook did not run.

See [Sharing State](/stacks/sharing-state) and [Using stores](/stacks/sharing-state/stores).

## 7. Operations, upgrades and troubleshooting (10%)

### 7.1 Migrating to Atmos

The migration guides share one rule: **adopt Atmos around the existing state**, then improve the structure.

Native Terraform and brownfield:

1. Point `components.terraform.base_path` at the existing root modules; moving them is optional.
2. Create stacks; existing `.tfvars` can be pulled in with `!include`.
3. Keep the backend type, state location and workspace. `metadata.terraform_workspace` selects an existing workspace,
   including `default`. Disable `auto_generate_backend_file` if the module already declares its backend.
4. Compare the Atmos plan with the plan of the old tooling. It must show no changes before you switch execution.

```yaml
components:
  terraform:
    vpc:
      metadata:
        terraform_workspace: default   # the workspace the old tooling used
      vars: !include ../components/terraform/vpc/envs/prod.tfvars
```

Terraform workspaces:

- Move the `terraform.workspace` conditionals out of code into stack `vars`, one stack per former workspace.
- Option A: keep the shared backend and select each existing workspace from its stack. Nothing moves; this is the
  safe incremental path.
- Option B: give each stack its own backend and move state (`state pull` from the old workspace, `init` the new
  backend, `state push`, then `plan` with no changes). Plan this carefully; it moves state.

Brownfield values with no Terraform state come from a `static` remote state backend, so consumers keep the same
interface until the producer is managed by Atmos.

See [Migrate from native Terraform](/migration/native-terraform), [Migrate from Terraform workspaces](/migration/terraform-workspaces)
and [Brownfield](/components/terraform/brownfield).

### 7.2 Editions and version constraints

An **edition** pins defaults to a date, so upgrading Atmos does not change behavior silently.

- Set with `edition` in `atmos.yaml`, `ATMOS_EDITION`, or `--edition`; the flag wins, then the environment, then the
  file. Quote the value: `"2026-12"`.
- Partial dates round to the **end** of the period: `"2026"` means 2026-12-31, `"2026-12"` means 2026-12-31.
- Defaults that changed after the pin keep their old values. Explicit configuration always beats the pin. New
  features are not affected; only changes to shipped defaults and journaled behavior transitions are.
- No pin means the latest defaults on every upgrade.
- Editions are experimental: with the default `settings.experimental` mode a pinned project prints a notice;
  `disable` blocks the feature.

Recent journal entries worth knowing:

| Date | Change for projects pinned on or after it |
|---|---|
| `2026-12-07` | Unknown sections under `components.terraform` are a configuration error (earlier: warning) |
| `2026-12-05` | A standalone `.atmos.d` applies without a top-level `atmos.yaml` |
| `2026-12-04` | Vendor relative paths anchor to `base_path` and to imported manifests |
| `2026-12-02` | Denied `!terraform.state` reads degrade in `warn` / `silent` error mode |
| `2026-10-26` | Templates, Sprig and Gomplate enabled when omitted |
| `2026-10-20` | Only explicit YAML function tags are evaluated; `"!env X"` stays a string |

```shell
atmos describe edition                    # the effective pin and where it came from
atmos list editions --from=2026-10        # what changes if the pin moves forward from 2026-10
atmos config set edition 2026-12-07       # advance the pin in atmos.yaml
```

**Version constraints** make the wrong Atmos version fail early:

```yaml
version:
  constraint:
    require: ">=1.236.0, <2.0.0"
    enforcement: fatal          # fatal (default), warn, or silent
    message: "Run 'brew upgrade atmos' to use this repository."
```

- The syntax is the Terraform constraint syntax, including `~>` and `!=`; comma means AND.
- `ATMOS_VERSION_ENFORCEMENT` overrides `enforcement` at run time.
- `version.use` pins the Atmos binary itself: Atmos installs the version if needed and re-executes; `--use-version`
  and `ATMOS_VERSION_USE` override it for one run.

See [Edition](/cli/configuration/edition), [Edition history](/cli/editions) and
[Version constraint](/cli/configuration/version/constraint).

### 7.3 `atmos doctor`

`atmos doctor` checks authored configuration, deprecations and upstream repository health from the YAML files.

| Flag | Purpose |
|---|---|
| `--fix` | Apply verified repairs (off by default) |
| `--fix --dry-run` | Stage and verify repairs without writing |
| `--only <ids or categories>` | Run selected checks; categories are `validation`, `deprecations`, `modernization`, `sources` |
| `--fail-on error\|warning\|none` | The failure threshold (default `error`) |
| `--format text\|rich\|json\|sarif` | Output; SARIF fits code scanning |
| `--affected [--base <ref>]` | Check only changed inputs and what depends on them |
| `--offline` | No repository metadata or GitHub requests |
| `--list-checks` | Print the check catalog |

Checks you should recognize: `schema`, `yaml-functions`, `imports`, `stacks`, `dependencies` (missing or disabled
targets and cycles in `dependencies.components`), `deprecated-field`, `legacy-naming`, `local-atmos-schema`,
`component-dependencies` (migrates `settings.depends_on`), `component-monorepo` (sources still pointing at the
archived components monorepo), `source-repository`, `editorconfig` and `github-actions`.

- Doctor reads YAML only: it does not run hooks, authenticate, evaluate templates, remote imports or YAML functions.
  Full runtime validation is still `atmos validate stacks`.
- A repair runs only when Atmos can prove it does not change the effective result; a dynamic value in the keys it
  reads, or another configuration layer that could change the value, blocks it.
- Invalid options, a project that cannot be found, or a check that cannot run (for example an unreadable file) end
  with exit code `2`; the other checks still run first. With `--format=json` or `sarif` these failures use the same
  report shape.

```shell
atmos doctor --only=deprecations --fix --dry-run
atmos doctor --format=sarif --fail-on=warning > doctor.sarif
```

See [doctor](/cli/commands/doctor).

### 7.4 Debugging, diagnostics and the profiler

A repeatable order for a wrong value or a failing command:

1. **Configuration**: `atmos describe config` from the same folder, profile and environment as the failing command.
   Check `base_path`, stack paths, included and excluded paths, and the profile.
2. **Value origin**: `atmos describe component <c> -s <stack> --provenance` shows which file and line set each value.
3. **Imports and merging**: follow the real imports; remember that maps merge, lists replace by default, and an empty
   map does not clear inherited keys.
4. **Templates and functions**: compare `describe component` with `--process-templates=false` and
   `--process-functions=false` to see which stage introduces the problem.
5. **Validation**: `atmos validate stacks` checks configuration, not whether remote resources or credentials exist.
6. **Reproduction**: the smallest `atmos.yaml` and manifests that keep the import and dependency shape, with secrets
   and organization names removed.

**Diagnostics** capture machine-readable events in a JSONL file:

```yaml
diagnostics:
  enabled: true                     # ATMOS_DIAGNOSTICS_ENABLED
  file: .atmos/diagnostics.jsonl    # ATMOS_DIAGNOSTICS_FILE; empty means no capture
  include_output: false             # ATMOS_DIAGNOSTICS_INCLUDE_OUTPUT; masked subprocess output
```

Both `enabled` and `file` are needed. Atmos appends one JSON object per event (`process.start`, `process.output`, `process.end`), masks
events before writing, and the file can be collected as a CI artifact.

**Profiling** finds slow configuration processing:

| Tool | Command | Use |
|---|---|---|
| Heatmap | `atmos describe stacks --heatmap` (`--heatmap-mode=bar\|sparkline\|table`) | Quick view of hot functions |
| pprof to a file | `--profile-file=cpu.prof --profile-type=cpu` (also `heap`, `allocs`, `goroutine`, `block`, `mutex`, `threadcreate`, `trace`) | Deep analysis with `go tool pprof` |
| pprof server | `--profiler-enabled` (default `localhost:6060`) | Interactive profiling of a long run |

The `profiler` section of `atmos.yaml` and the `ATMOS_PROFILER_*` and `ATMOS_PROFILE_*` variables set the same
options.

See [Debugging](/troubleshoot/debugging), [Diagnostics](/cli/configuration/diagnostics) and
[Profiling](/troubleshoot/profiling).

## Key Concepts Cheat Sheet

### Design and organization

| Concept | Remember |
|---|---|
| Catalog | Defaults, archetypes and feature mixins per component; stacks import them |
| Archetype | Abstract variant that inherits abstract defaults; used via `inherits` plus `metadata.component` |
| Catalog template | One `.tmpl` imported with `context`; less discoverable than inheritance |
| Layers | One file per layer and owner; without the layer in the stack name, layers must not share components |
| Blueprint | Global `vars`; cannot beat a component-level catalog default |
| `_defaults.yaml` | Convention only; import it explicitly; exclude it from stack discovery |
| Import depth | Three or four levels at most |
| Stack rename | Changes every workspace; pin `metadata.terraform_workspace` first |
| Global `metadata` | Selector fields only; `component`, `inherits`, `type`, `name` there are errors |
| Same component, two top-level manifests | `validate stacks` error when the configurations differ |
| Multiple instances | Same `metadata.component`, distinct names, distinct workspaces |

### Composition

| Concept | Remember |
|---|---|
| Multiple inheritance | List order; a later entry's whole chain beats earlier entries |
| `inheritance` output | Most specific first |
| Not inherited | `metadata.inherits`, `metadata.type` |
| `stacks.inherit.metadata` | Metadata inheritance through the chain; on by default |
| `overrides` | Manifest plus its imports; highest priority; `terraform.overrides` beats global in one file |
| `when` | `ci`, `local`, `always`, `never`, `!cel`; list = all; unevaluable = skip |
| Labels for `when` | Stack-wide only; declaration order; own labels beat imported |
| Missing template key | Fails even with `default`; use `index` or `ignore_missing_template_values` |
| `locals` | Same-file `vars`/`settings`/`env` only; functions before templates; cycles are errors |
| `generate` | Extension decides the format; strings are templates; `auto_generate_files` off by default |

### Terraform

| Concept | Remember |
|---|---|
| `remote_state_backend` | Read-only override used by `!terraform.state` and the remote-state module |
| `provision.backend` | Off by default; S3 and azurerm; idempotent; secure bucket defaults |
| Key prefix | Explicit, then `metadata.name`, then `metadata.component`, then the Atmos name |
| `providers` | `providers_override.tf.json`; `aws.alias` keys create aliases |
| Migrate history | `tfmigrate/<stack>/<component>/<workspace>/history.json` in the state bucket |
| Planfile | `<stack>-<component>.planfile`; tied to the role that planned it |
| `clean` | Also removes the instance's local state in `terraform.tfstate.d` |
| `--include-dependencies` | Adds prerequisites, even from other stacks |
| HCL stacks | Experimental plugin; `managed_stacks` keyed by final stack name; no state transfer |

### Data and dependencies

| Concept | Remember |
|---|---|
| `!terraform.state` | Fast, direct backend read; needs backend access |
| `!terraform.output` | Runs Terraform; slow; any backend |
| Remote-state module | Needs `atmos.yaml` at plan time; `static` backend for brownfield |
| Store hook | `after.terraform.apply`; writes `prefix/stack/component/key` |
| `secret: true` store | Readable only through `!secret` |
| Dependencies | Required by default; list replaced on inheritance |
| `settings.depends_on` | Deprecated; `doctor --fix` migrates it |
| `describe dependents` | Direct dependents only |
| `list dependencies --format levels` | Execution levels from the root |

### Commands

| Task | Command |
|---|---|
| Inspect the merged inheritance and origins | `atmos describe component app -s prod --provenance` |
| Preview a state migration | `atmos terraform migrate plan vpc -s prod` |
| Direct dependents | `atmos describe dependents vpc -s prod` |
| Execution order | `atmos list dependencies app -s prod --format levels` |
| Find vendor upgrades | `atmos vendor update --check --outdated` |
| Diff two versions | `atmos vendor diff -c vpc --from v1.0.0 --to v2.0.0` |
| Detect vendored drift | `atmos vendor verify` |
| CI matrix of affected components | `atmos describe affected --format=matrix --labels=ci:auto` |
| Preview default changes | `atmos list editions --from=2026-10` |
| Deprecation repairs | `atmos doctor --only=deprecations --fix --dry-run` |
| Profile configuration processing | `atmos describe stacks --heatmap` |
