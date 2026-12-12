# Atmos Certified Associate (ACA-001) - Practice Exam 3 - Full Exam Simulation (60 Questions)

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

A fintech's security team owns the IAM roles that the payments service assumes, and only that team may change them.
The payments team owns and changes the service itself. How should the infrastructure be split into Atmos components?

- a) One `payments` component with both, using `count` to skip the roles for the payments team
- **b) A separate `iam-role` component, because the owning team and permission boundary differ** <-
- c) One component per stage, so each team edits the stage folders that it is allowed to change
- d) One component with the roles in a nested module that the security team pins by version

> **Explanation:** Atmos guidance is to split components by what changes together, and a different owning team or a
> different permission boundary is a reason for a separate component that the security team can deploy on its own.
> Folding both into one component, even with `count` or a pinned nested module, still makes every change run through
> one state and one set of permissions, and per-stage component copies split by environment instead of ownership.

---

### Question 2
<!-- objective: 2.2 fixture: q0122 -->

The catalog manifest `catalog/bucket/defaults.yaml` sets `versioning_enabled: true` and
`kms_key_alias: alias/payments` in the `vars` of `bucket`. The `payments-prod` stack contains:

```yaml
import:
  - catalog/bucket/defaults
vars:
  tenant: payments
  stage: prod
components:
  terraform:
    bucket:
      vars:
        kms_key_alias: null
```

What does `atmos describe component bucket -s payments-prod` show for `kms_key_alias`?

- a) No `kms_key_alias` key at all, because `null` deletes the imported key
- **b) `kms_key_alias: null`, because the stack's value is merged over the import** <-
- c) `kms_key_alias: alias/payments`, because a null value never overrides a value
- d) An error, because a component variable cannot be set to `null` in a stack

> **Explanation:** A `null` written in the importing manifest is merged like any other value, so the key stays in the
> merged `vars` with a null value. It does not delete the key, it does override the imported value instead of being
> ignored, and null is an allowed value for a variable in a stack manifest.

---

### Question 3
<!-- objective: 4.1 -->

An engineer saved a plan of `dns` to a custom path with
`atmos terraform plan dns -s ledger-staging -out=/tmp/dns.tfplan`. Which command applies that saved file?

- **a) `atmos terraform apply dns -s ledger-staging --planfile /tmp/dns.tfplan`** <-
- b) `atmos terraform apply dns -s ledger-staging --use-plan /tmp/dns.tfplan`
- c) `atmos terraform apply dns -s ledger-staging -- -out=/tmp/dns.tfplan`
- d) `atmos terraform deploy dns -s ledger-staging --skip-planfile /tmp/dns.tfplan`

> **Explanation:** The `--planfile` flag applies the plan file at the given path, and Atmos uses it in place of the
> native planfile argument of `terraform apply`. There is no `--use-plan` flag (the related `--from-plan` flag, given no
> value, applies the planfile that Atmos saved under its standard name), `-out` is a plan flag that writes a plan
> rather than applying one, and `--skip-planfile` only stops a plan from being saved.

---

### Question 4
<!-- objective: 3.1 fixture: q0124 -->

The `core-staging` stack defines a component named `iam/role` and does not set `metadata.component`. The components
base path in `atmos.yaml` is `components/terraform`. In which folder does Atmos run Terraform for
`atmos terraform plan iam/role -s core-staging`?

- a) `components/terraform/iam-role`
- b) `components/terraform/iam`, with `role` used as the workspace name
- **c) `components/terraform/iam/role`** <-
- d) `components/terraform`, with `iam/role` passed as a module source

> **Explanation:** Without `metadata.component`, the Atmos component name is the path of the root module under the
> components base path, so `iam/role` maps to the nested folder `components/terraform/iam/role`. Atmos does not turn
> the slash into a hyphen, does not use part of the name as a workspace, and runs a root module folder rather than
> passing the name as a module source.

---

### Question 5
<!-- objective: 2.1 -->

The `payments-prod` stack imports a shared stack library from Git:

```yaml
import:
  - git::https://github.com/example/platform.git//stacks/orgs/fintech/_defaults.yaml?ref=v2.0.0
```

That remote file imports `catalog/dns/defaults`, which exists only in the platform repository, and Atmos reports that
this nested import cannot be found. What makes Atmos resolve it inside the platform repository?

- a) Set `stacks.base_path` in `atmos.yaml` to the Git URL of the platform repository
- b) Rewrite the nested import in the remote file as an absolute path that starts with `/stacks`
- **c) Use the map form of the import with `nested_imports: remote`** <-
- d) Add `skip_if_missing: true` to the import, so Atmos fetches nested files on the next run

> **Explanation:** By default, imports inside a remote file are resolved from the consuming repository's
> `stacks.base_path`, and `nested_imports: remote` on the map form of the import resolves them from the remote
> source's stack base path instead. The stacks base path is a local folder, not a Git URL, an absolute path does not
> point into the remote source, and `skip_if_missing` only skips a missing file without fetching anything.

---

### Question 6
<!-- objective: 1.1 -->

The fintech's `payments-prod` stack runs `dns`, `bucket` and `iam-role`. Which TWO statements about these
components and their stack are true in Atmos? (Select TWO)

- **a) The one `payments-prod` stack manifest can configure all three components together** <-
- b) Each of the three components needs its own stack manifest, one component per stack
- c) The three components share one Terraform state, so they are always applied as one unit
- **d) Each component can be deployed, updated or rolled back without the other two** <-
- e) A component can be deployed only after every other component in its stack is applied

> **Explanation:** Stacks are composable, so one manifest configures many components, and components are independent
> units that are deployed, updated and rolled back on their own. A stack is not limited to one component, each
> component keeps its own state instead of sharing one with the rest of the stack, and nothing forces a component
> to wait for every other component in the stack.

---

### Question 7
<!-- objective: 3.5 fixture: q0127 -->

Every Terraform component in the `payments-prod` stack must store its state in the S3 bucket `fintech-prod-tfstate`.
Which stack manifest snippet configures that?

- a)
```yaml
terraform:
  backend:
    type: s3
    bucket: fintech-prod-tfstate
    region: us-east-1
```
- b)
```yaml
settings:
  backend_type: s3
  backend:
    s3:
      bucket: fintech-prod-tfstate
      region: us-east-1
```
- **c)** <-
```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: fintech-prod-tfstate
      region: us-east-1
```
- d)
```yaml
vars:
  backend_type: s3
  backend_bucket: fintech-prod-tfstate
  backend_region: us-east-1
```

> **Explanation:** The `backend_type` key selects the backend, and `backend` holds one map per backend type, here
> `backend.s3`, under the `terraform` section so that it applies to every Terraform component. A `type` key inside
> `backend` is not how Atmos selects the type, the `settings` section is open-ended data that Atmos does not use as the
> backend, and backend values in `vars` only become Terraform input variables.

---

### Question 8
<!-- objective: 2.3 fixture: q0128 -->

In the `payments-prod` stack, the `iam-role` component must be applied after the `kms-key` component, and
`atmos list dependencies` must show that order. Which snippet declares it?

- a)
```yaml
components:
  terraform:
    iam-role:
      metadata:
        inherits: [kms-key]
```
- b)
```yaml
components:
  terraform:
    iam-role:
      vars:
        depends_on: [kms-key]
```
- **c)** <-
```yaml
components:
  terraform:
    iam-role:
      dependencies:
        components:
          - name: kms-key
```
- d)
```yaml
components:
  terraform:
    iam-role:
      dependencies:
        kms-key:
          kind: terraform
          required: true
```

> **Explanation:** Ordering between components is declared in the component's `dependencies` section, as a
> `components` list whose entries name the other component. Inheriting from `kms-key` copies its configuration
> without ordering anything, a `depends_on` key in `vars` is only a Terraform input, and `dependencies` accepts only
> keys such as `components`, `files`, `folders` and `tools`, so a key named after the component fails validation.

---

### Question 9
<!-- objective: 4.2 -->

An engineer works inside `components/terraform/bucket`. In `payments-prod`, only the `bucket` component uses this
root module. Which command describes that component without typing its name?

- a) `atmos describe component -s payments-prod --here`
- **b) `atmos describe component . -s payments-prod`** <-
- c) `atmos describe component -s payments-prod --path .`
- d) `atmos describe . -s payments-prod`

> **Explanation:** The describe component command accepts a filesystem path, such as `.` for the current folder, and
> resolves it to the stack component that uses that root module, as long as only one component in the stack does.
> There are no `--here` or `--path` flags, and `describe` needs a subcommand such as `component` before the path.

---

### Question 10
<!-- objective: 6.1 fixture: q0130 -->

The variable `FINTECH_REPORT_TITLE` is not set in the shell or in any `env` section. The `payments-staging` stack
contains:

```yaml
vars:
  tenant: payments
  stage: staging
components:
  terraform:
    bucket:
      vars:
        report_title: !env 'FINTECH_REPORT_TITLE "Daily ledger export"'
```

What value does `atmos describe component bucket -s payments-staging` show for `report_title`?

- a) `Daily`, because the default ends at the first space
- **b) `Daily ledger export`, with the double quotes removed** <-
- c) `"Daily ledger export"`, with the double quotes kept
- d) An error, because `!env` accepts at most two arguments

> **Explanation:** A default value with spaces is written in double quotes, with single quotes around everything after
> the tag, so `!env` receives two arguments and returns `Daily ledger export` when the variable is missing. The double
> quotes only group the words, so they are not kept in the value and the default does not stop at the first space. The
> quoting is what keeps the call at two arguments: without it, each word of the default would be a separate argument
and `!env` would fail.

---

### Question 11
<!-- objective: 1.3 fixture: q0131 -->

`atmos.yaml` sets `stacks.included_paths` to `deploy/*`. The stack manifests are `deploy/sandbox.yaml`,
`deploy/prod/us-east-1.yaml` and `deploy/prod/us-west-2.yaml`, but `atmos list stacks` shows only the sandbox stack.
What fixes this?

- a) Add `deploy/prod` to `stacks.excluded_paths`, so Atmos scans that folder too
- **b) Use a recursive double-star glob under `deploy`, as `*` matches one path segment** <-
- c) Rename the two prod manifests to `.yml`, which discovery reads in every folder
- d) Import both prod manifests from `deploy/sandbox.yaml` so that they become stacks

> **Explanation:** In `included_paths`, `*` matches one path segment, so `deploy/*` finds only the files directly in
> `deploy/`, while `**` also descends into subfolders. Excluded paths only remove files from discovery, the file
> extension does not change how deep a glob reaches, and importing a manifest merges it into the importing stack
> instead of making it a stack of its own.

---

### Question 12
<!-- objective: 2.4 fixture: q0132 -->

The catalog manifest sets `record_ttl: 300` in the `vars` of the `dns` component. The `ledger-staging` stack imports
it and sets a global variable:

```yaml
import:
  - catalog/dns/defaults
vars:
  tenant: ledger
  stage: staging
  record_ttl: 60
```

What value does `atmos describe component dns -s ledger-staging` show for `record_ttl`?

- **a) `300`, because the component's own section is more specific than global `vars`** <-
- b) `60`, because the importing manifest is merged after its imports
- c) `60`, because global `vars` override every component-level value
- d) `[300, 60]`, because both values are kept in the order of the imports

> **Explanation:** Atmos merges sections from general to specific: global `vars`, then `terraform.vars`, then the
> component's own `vars`, so the component-level value wins even though it comes from an import. The import order only
> decides between values at the same level, global values never override component values, and scalar values are
> never combined into a list.

---

### Question 13
<!-- objective: 3.2 fixture: q0133 -->

The `payments-prod` stack defines an abstract base and one component that inherits from it:

```yaml
dns/defaults:
  metadata:
    type: abstract
    component: dns/v1
  vars:
    record_ttl: 300
dns-public:
  metadata:
    inherits: [dns/defaults]
```

The team adds a new version of the root module in `components/terraform/dns/v2`. Which definition of `dns-private`
runs `dns/v2` while it still inherits `record_ttl` from `dns/defaults`?

- a)
```yaml
dns-private:
  metadata:
    inherits: [dns/defaults, dns/v2]
```
- **b)** <-
```yaml
dns-private:
  metadata:
    component: dns/v2
    inherits: [dns/defaults]
```
- c)
```yaml
dns-private:
  metadata:
    inherits: [dns/defaults]
  vars:
    component: dns/v2
```
- d)
```yaml
dns-private:
  metadata:
    inherits: [dns/defaults]
    version: v2
```

> **Explanation:** The component's own `metadata.component` overrides the folder it would otherwise inherit from
> `dns/defaults`, so `dns-private` runs `components/terraform/dns/v2` and still gets `record_ttl: 300`, while
> `dns-public` keeps `dns/v1`. Listing `dns/v2` in `inherits` names a component that the stack does not define, a
> `component` key in `vars` is only a Terraform input, and `metadata` has no `version` key that selects a folder.

---

### Question 14
<!-- objective: 4.3 fixture: q0134 -->

In `payments-prod`, the `iam-role` component sets `metadata.locked: true`, and the `dns` component is not locked
anywhere. Which command lists only the components that are locked in at least one stack?

- a) `atmos list components --status locked`
- b) `atmos describe stacks --sections locked`
- c) `atmos list components --enabled=false`
- **d) `atmos list components --locked=true`** <-

> **Explanation:** The list components command filters by lock status with `--locked=true`, and a component counts as
> locked when it is locked in any of its stacks, so only `iam-role` is listed. There is no `--status` flag, `locked`
> is not a section that describe stacks can select, and `--enabled=false` lists disabled components instead.

---

### Question 15
<!-- objective: 5.1 fixture: q0135 -->

The fintech repository keeps its vendor manifest in `config/vendor.yaml`. Engineers run Atmos from the repository root,
where `atmos.yaml` lives, and there is no `vendor.yaml` in that folder. Which `atmos.yaml` setting lets
`atmos vendor pull -c bucket` use the manifest?

- a) `vendor.manifest: config/vendor.yaml`
- **b) `vendor.base_path: config/vendor.yaml`** <-
- c) `import: [config/vendor.yaml]`
- d) `components.terraform.vendor_file: config/vendor.yaml`

> **Explanation:** The `vendor.base_path` setting names the vendor manifest file, or a folder of manifests, and a
> relative path is resolved from the Atmos base path. Without it, vendor pull looks for `vendor.yaml` in the working
> directory and then for a `component.yaml` in the component folder. The `import` list loads CLI configuration rather
> than vendor manifests, and `vendor.manifest` and `vendor_file` are not Atmos settings.

---

### Question 16
<!-- objective: 2.2 fixture: q0136 -->

The catalog manifest `catalog/bucket/defaults` sets `versioning_enabled: true` and `object_lock_days: 30` in the
`vars` of the `bucket` component. The `ledger-prod` stack contains:

```yaml
import:
  - catalog/bucket/defaults
vars:
  tenant: ledger
  stage: prod
components:
  terraform:
    bucket:
      vars:
        object_lock_days: !unset
```

What does `atmos describe component bucket -s ledger-prod` show in the `vars` of `bucket`?

- a) `object_lock_days: null`, next to the other imported variables
- b) `object_lock_days: 30`, because a stack manifest cannot remove an imported key
- **c) `versioning_enabled`, `tenant` and `stage`, with no `object_lock_days` key** <-
- d) An error, because `!unset` only removes keys set in the same manifest

> **Explanation:** The `!unset` tag deletes the key from the merged configuration, so the inherited
> `object_lock_days` disappears while the other variables stay. Setting a key to `null` would keep it with a null
> value, removing inherited keys is exactly what the tag is for, and it works on values that come from imports.

---

### Question 17
<!-- objective: 2.3 -->

Which THREE keys belong in the `metadata` section of a component? (Select THREE)

- **a) `component`, the Terraform folder that the component runs** <-
- **b) `inherits`, the list of components to inherit from** <-
- c) `AWS_PROFILE`, the profile used by the Terraform process
- **d) `enabled`, which turns the component on or off** <-
- e) `retention_days`, an input variable of the root module
- f) `bucket`, the name of the S3 bucket that stores the state

> **Explanation:** The `metadata` section tells Atmos how to treat the component: `component` points at the root
> module folder, `inherits` lists the base components, and `enabled` switches the component on or off. An environment
> variable such as `AWS_PROFILE` belongs in `env`, a root module input belongs in `vars`, and the state bucket belongs
> in `backend`.

---

### Question 18
<!-- objective: 3.3 fixture: q0138 -->

The `payments-sandbox` stack manifest defines `iam-role` with `metadata.inherits: [iam-role/defaults]`. The abstract
`iam-role/defaults` is defined only in `catalog/iam-role/defaults.yaml`, and this stack does not import that file. What
does `atmos describe component iam-role -s payments-sandbox` do?

- a) Shows `iam-role` with only its own `vars`, skipping the missing base
- b) Finds the base by searching every catalog file under the stacks base path
- **c) Fails with an error that `iam-role/defaults` is not defined for the stack** <-
- d) Shows `iam-role` as abstract, because its base could not be resolved

> **Explanation:** A component can inherit only from components defined in the manifests of its own stack, including
> the files it imports, so Atmos stops with an error that names the missing base. Atmos does not silently drop the
> base, it does not search catalog files that the stack never imports, and an unresolved base does not turn the
> component into an abstract one.

---

### Question 19
<!-- objective: 1.4 -->

The fintech's `atmos.yaml` must import `configs/dev-tools.yaml` on engineers' workstations, but CI jobs must skip that
fragment entirely. Which entry in the `import` list of `atmos.yaml` does this?

- a) `{path: configs/dev-tools.yaml, when: ci}`
- b) `{path: configs/dev-tools.yaml, skip_if_missing: true}`
- c) `{path: configs/dev-tools.yaml, local_only: true}`
- **d) `{path: configs/dev-tools.yaml, when: local}`** <-

> **Explanation:** The `when` condition of an object import entry decides whether the import is resolved at all, and
> `local` resolves it only when Atmos does not detect a CI environment. The value `ci` does the opposite,
> `skip_if_missing: true` only turns a failed import into a warning, and `local_only` is not an import key.

---

### Question 20
<!-- objective: 2.5 fixture: q0140 -->

The `fintech-prod` stack imports only `teams/payments`, and the catalog defines the `bucket` component. The payments
team keeps on-call overrides in their own manifest:

```yaml
# teams/payments-oncall.yaml
overrides:
  vars:
    owner: payments-oncall
    alarm_channel: payments-alerts
```

```yaml
# teams/payments.yaml
import:
  - teams/payments-oncall
  - catalog/bucket/defaults
overrides:
  vars:
    owner: payments-team
```

Which `owner` and `alarm_channel` does `bucket` get in the `fintech-prod` stack?

- a) `payments-oncall` and `payments-alerts`, because imported overrides win
- b) `payments-team` and no `alarm_channel`, as inline overrides replace imports
- **c) `payments-team` and `payments-alerts`, merged from both sections** <-
- d) An error, as two `overrides` sections set `owner`

> **Explanation:** Inline overrides win over imported overrides when both set the same key, so `owner` is
> `payments-team`, while the imported `alarm_channel` still applies because the two sections are deep-merged. Imported
> overrides do not beat the inline ones, the inline section does not discard the imported keys, and setting a key in
> two `overrides` sections is a normal merge rather than an error.

---

### Question 21
<!-- objective: 4.1 -->

Before a risky change, an engineer wants to see what `atmos terraform apply bucket -s payments-prod` would execute,
without running it and without changing anything. Which command does that?

- a) `atmos terraform apply bucket -s payments-prod --plan-only`
- b) `atmos terraform apply bucket -s payments-prod --preview=true`
- c) `atmos terraform apply bucket -s payments-prod -- -dry-run`
- **d) `atmos terraform apply bucket -s payments-prod --dry-run`** <-

> **Explanation:** The Atmos `--dry-run` flag simulates the Terraform command and shows what would be executed without
> making changes. There are no `--plan-only` or `--preview` flags, and anything after `--` goes to Terraform itself,
> whose `apply` command has no `-dry-run` option.

---

### Question 22
<!-- objective: 6.4 fixture: q0142 -->

`atmos.yaml` does not set `templates.settings.evaluations`. The `payments-prod` stack manifest contains:

```yaml
settings:
  team: payments
  owner: "{{ .settings.team }}-oncall"
components:
  terraform:
    bucket-statements:
      metadata:
        component: bucket
      vars:
        owner: "{{ .settings.owner }}"
```

What does `atmos describe component bucket-statements -s payments-prod` show for `vars.owner`?

- **a) `{{ .settings.team }}-oncall`** <-
- b) `payments-oncall`, because Atmos renders until no template is left
- c) `<no value>`, because templates in `vars` cannot read `settings`
- d) An error, because the template reads a value that is a template too

> **Explanation:** Atmos renders stack templates in one pass by default, using the values as they were before that
> pass, so `vars.owner` receives the unrendered text of `settings.owner`. Setting `templates.settings.evaluations: 2`
> adds a second pass that turns it into `payments-oncall`, since Atmos does not repeat passes on its own. Templates in
> `vars` can read `settings`, and a template that yields another template is not an error.

---

### Question 23
<!-- objective: 3.4 -->

A CI pipeline applies every component that `atmos describe affected` reports. In `payments-prod`, the `dns`
component sets `metadata.locked: true`, and the pipeline must not even try to apply it. Which command leaves locked
components out of the affected list?

- a) `atmos describe affected --skip locked`
- b) `atmos describe affected --locked=false`
- **c) `atmos describe affected --exclude-locked`** <-
- d) `atmos describe affected --include-locked=false`

> **Explanation:** The `--exclude-locked` flag removes components with `metadata.locked: true` from the top-level
> affected list, so the pipeline never schedules an apply that Atmos would refuse. The `--skip` flag skips YAML
> functions, `--locked` is a filter of `atmos list components`, and describe affected has no `--include-locked` flag.

---

### Question 24
<!-- objective: 2.2 fixture: q0144 -->

The catalog `catalog/iam-role/defaults.yaml` defines a YAML anchor in its global `vars`:

```yaml
vars:
  default_tags: &default_tags
    Team: ledger
    ManagedBy: atmos
```

The `ledger-prod` stack manifest imports that catalog and reuses the anchor with a YAML merge key:

```yaml
components:
  terraform:
    iam-role:
      vars:
        tags:
          <<: *default_tags
          Stage: prod
```

What happens when an engineer runs `atmos describe component iam-role -s ledger-prod`?

- **a) It fails, because a YAML anchor can be used only inside the file that defines it** <-
- b) `tags` gets `Team`, `ManagedBy` and `Stage`, because imports share their anchors
- c) `tags` gets only `Stage: prod`, because Atmos skips an alias it cannot resolve
- d) `tags` gets `Team` and `ManagedBy`, because the anchor's keys override `Stage`

> **Explanation:** Anchors and aliases are plain YAML and are file-scoped, so the stack file cannot refer to an anchor
> in an imported file and the manifest fails to parse with an unknown anchor error. Imports share merged values, not
> anchors, an unresolved alias is an error rather than skipped, and inside one file explicit keys next to `<<` win
> over the anchor's keys. To reuse values across files, rely on imports and deep merge.

---

### Question 25
<!-- objective: 1.5 -->

Which TWO settings pin the versions of tools that Atmos runs or installs? (Select TWO)

- **a) A `.tool-versions` entry `terraform 1.9.8`, managed with `atmos toolchain add`** <-
- **b) `version.use: "1.236.0"` in `atmos.yaml`, which runs that Atmos release** <-
- c) `vars.terraform_version: 1.9.8` in the global section of a stack manifest
- d) `settings.toolchain.terraform: 1.9.8` in the stack configuration of each component
- e) `components.terraform.version: 1.9.8` in the `vendor.yaml` manifest

> **Explanation:** The toolchain reads tool versions from the asdf-compatible `.tool-versions` file, which
> `atmos toolchain add` updates, and `version.use` in `atmos.yaml` makes Atmos install and re-run itself at the pinned
> release. A variable in `vars` is only a Terraform input, the `settings` section is open-ended data, and `vendor.yaml`
> lists component sources to download rather than tool versions.

---

### Question 26
<!-- objective: 3.6 fixture: q0146 -->

The `ledger-prod` stack (`tenant: ledger`, `stage: prod`) contains:

```yaml
components:
  terraform:
    dns-public:
      metadata:
        component: dns
        terraform_workspace_template: "{{ .vars.tenant }}-{{ .vars.stage | upper }}-public"
```

Which Terraform workspace does Atmos select for `dns-public`?

- **a) `ledger-PROD-public`, rendered as a Go template that uses the `upper` function** <-
- b) `ledger-prod-dns-public`, because derived components ignore workspace keys
- c) The template text unchanged, because workspace keys accept only `{token}` patterns
- d) `ledger-prod-public`, because functions are not allowed in workspace templates

> **Explanation:** `metadata.terraform_workspace_template` is a full Go template with access to the component's
> `vars` and to Sprig and Gomplate functions, so `upper` turns `prod` into `PROD`. A derived component uses the stack
> name joined with its own name only when no workspace key is set, `{token}` patterns belong to
> `terraform_workspace_pattern`, and template functions are allowed in this key.

---

### Question 27
<!-- objective: 2.6 fixture: q0147 -->

The `payments-sandbox` stack manifest contains:

```yaml
vars:
  tenant: payments
  stage: sandbox
locals:
  org: fintech
  default_tags:
    Org: "{{ .locals.org }}"
    Stage: "{{ .vars.stage }}"
components:
  terraform:
    bucket:
      vars:
        tags: "{{ .locals.default_tags }}"
```

What value does `atmos describe component bucket -s payments-sandbox` show for `tags`?

- a) The string `map[Org:fintech Stage:sandbox]`, as templates render text
- **b) A map with the keys `Org: fintech` and `Stage: sandbox`** <-
- c) An error, as a template in `vars` must render a string
- d) `<no value>`, because a local that holds a map cannot be referenced

> **Explanation:** Locals can hold maps and lists, and a `vars` value that references such a local as its whole
> template keeps the structure, so `tags` becomes a map with both keys rendered. The value is not flattened into Go's
> `map[...]` text, a structured result is allowed rather than rejected, and a map-valued local can be referenced like
> any other local.

---

### Question 28
<!-- objective: 4.4 fixture: q0148 -->

`atmos.yaml` sets `stacks.included_paths: ["deploy/**/*"]`, and the `payments-prod` stack imports
`catalog/bucket/defaults`. A draft catalog file, `stacks/catalog/bucket/archive.yaml`, is not imported by any stack yet:

```yaml
components:
  terraform:
    bucket/archive:
      metadata:
        component: bucket
        type: base
      vars:
        retention_days: 2555
```

What does `atmos validate stacks` report?

- a) Nothing, because no stack imports `archive.yaml` yet
- **b) An error in `archive.yaml`: `metadata.type` must be `abstract` or `real`** <-
- c) Nothing, because only files under `included_paths` are checked
- d) An error that `bucket/archive` is not deployed in any stack

> **Explanation:** The validate stacks command checks every YAML file under the stacks folder against the manifest
> schema, not only the top-level stacks and their imports, and `metadata.type` accepts only `abstract` or `real`.
> The `included_paths` setting decides which files are stacks, not which files are validated, and a component defined
> in a catalog does not have to be deployed anywhere.

---

### Question 29
<!-- objective: 5.2 -->

A workflow manifest `dns.yaml` contains:

```yaml
workflows:
  rotate-dns:
    stack: payments-staging
    steps:
      - command: terraform plan dns
        stack: payments-sandbox
```

An engineer runs `atmos workflow rotate-dns -f dns --stack payments-prod`. Which stack does the step use?

- a) `payments-sandbox`, because the step-level `stack` is the most specific
- **b) `payments-prod`, because the command-line `--stack` flag wins** <-
- c) `payments-staging`, because the workflow-level `stack` applies to all steps
- d) None, because a step cannot set `stack` when the workflow sets one

> **Explanation:** The stack is resolved from the command of the step, then the workflow-level `stack`, then the
> step-level `stack`, and the `--stack` flag on the command line has the highest priority. The step value would win
> only without the flag, the workflow value is the lowest of the three settings, and steps may set their own stack.

---

### Question 30
<!-- objective: 1.2 fixture: q0150 -->

The file `/repo/atmos.yaml` contains:

```yaml
base_path: "./infra"
components:
  terraform:
    base_path: "components/terraform"
stacks:
  base_path: "stacks"
```

Where does Atmos look for the stack manifests?

- a) In `/repo/stacks`, because `stacks.base_path` ignores the global base path
- b) In `/repo/infra`, because the global base path replaces `stacks.base_path`
- c) In `./infra/stacks` under whatever directory the shell is in
- **d) In `/repo/infra/stacks`** <-

> **Explanation:** A base path that starts with `./` is resolved relative to the folder that holds `atmos.yaml`, and
> `stacks.base_path` and `components.terraform.base_path` are relative to the global base path. The stacks path is not
> independent of the global base path, it is not replaced by it, and the current directory of the shell does not
> change where a `./` path points.

---

### Question 31
<!-- objective: 2.3 -->

The `atmos.yaml` of the fintech defines the Atmos Auth identities `payments-readonly`, marked as the default, and
`payments-admin`. The `dns` component must always run with `payments-admin`, without anyone passing `--identity`.
What should the team add to the `dns` component?

- **a) An `auth` section that marks `payments-admin` with `default: true`** <-
- b) `identity: payments-admin` in `vars`, passed to Terraform as an input
- c) `identity: payments-admin` in `settings`, read by integrations
- d) `identity: payments-admin` in `metadata`, next to `component`

> **Explanation:** A component can carry its own `auth` section, and an identity marked `default: true` there
> supersedes the default from `atmos.yaml` for that component. A key in `vars` is only a Terraform input, `settings`
> is data that Atmos Auth does not read to pick an identity, and `metadata` has no identity key.

---

### Question 32
<!-- objective: 3.4 -->

In the `payments-prod` stack, the `iam-role` component sets `metadata.locked: true`. Which TWO Terraform commands does
Atmos still run for it? (Select TWO)

- a) `atmos terraform apply iam-role -s payments-prod`
- **b) `atmos terraform plan iam-role -s payments-prod`** <-
- c) `atmos terraform import iam-role aws_iam_role.this payments-ci -s payments-prod`
- **d) `atmos terraform output iam-role -s payments-prod`** <-
- e) `atmos terraform taint iam-role aws_iam_role.this -s payments-prod`

> **Explanation:** A locked component cannot be changed, so Atmos refuses the commands that modify resources or state,
> such as apply, deploy, destroy, import, state, taint and untaint. Planning only previews changes and reading outputs
> changes nothing, so both still run. Importing a resource and tainting one both write to the state, which the lock
> forbids.

---

### Question 33
<!-- objective: 4.2 -->

A reviewer needs the merged configuration of `bucket-statements` in `payments-prod` saved as `review/bucket.yaml`,
written by Atmos itself rather than by a shell redirect. Which command does that?

- **a) `atmos describe component bucket-statements -s payments-prod --file review/bucket.yaml`** <-
- b) `atmos describe component bucket-statements -s payments-prod --out review/bucket.yaml`
- c) `atmos describe component bucket-statements -s payments-prod -o review/bucket.yaml`
- d) `atmos describe stacks --components bucket-statements --save review/bucket.yaml`

> **Explanation:** The `--file` flag of describe component writes the result to the given file instead of the
> terminal. The command has no `--out`, `-o` or `--save` flags, so those forms fail instead of writing the file.

---

### Question 34
<!-- objective: 6.1 fixture: q0154 -->

The `iam-role` component in the `payments-staging` stack reads its CIDR blocks from a lookup that is failing. To
reproduce it, an engineer replaces the lookup with a command that fails the same way:

```yaml
vars:
  allowed_cidrs: !exec echo "vault token expired" >&2; exit 1
```

What happens when the engineer runs `atmos describe component iam-role -s payments-staging`?

- a) `allowed_cidrs` is an empty string, and Atmos logs the error as a warning
- b) `allowed_cidrs` is `vault token expired`, the text that the command printed
- c) The command succeeds and shows `!exec` unevaluated, as it runs only for Terraform
- **d) The command fails with an error, because the `!exec` script exits non-zero** <-

> **Explanation:** Atmos runs the `!exec` command while it processes the stack, and a non-zero exit code makes the
> whole Atmos command fail with that error. Atmos does not replace a failed result with an empty string, text written
> to standard error is not the value of the variable, and `!exec` runs for `describe` as well, not only for Terraform
> commands.

---

### Question 35
<!-- objective: 2.1 fixture: q0155 -->

A catalog file must generate the components `dns-payments` and `dns-ledger` from one loop:

```yaml
components:
  terraform:
{{- range $zone := list "payments" "ledger" }}
    dns-{{ $zone }}:
      metadata:
        component: dns
      vars:
        zone_name: "{{ $zone }}.fintech.example"
{{- end }}
```

The file is not valid YAML until the loop is rendered, and the `payments-prod` stack imports it without a `context`.
How must the file be saved and imported?

- **a) Save it as `catalog/dns/zones.yaml.tmpl` and import `catalog/dns/zones`** <-
- b) Save it as `catalog/dns/zones.yaml` and import `catalog/dns/zones`
- c) Save it as `catalog/dns/zones.tmpl` and import `catalog/dns/zones.tmpl`
- d) Save it as `catalog/dns/zones.yaml` and import it with `skip_templates_processing: true`

> **Explanation:** Files with the `.yaml.tmpl` extension are always rendered as Go templates, even without a `context`,
> and an import without an extension also finds the `.yaml.tmpl` file. A plain `.yaml` file without a `context` is
> parsed as YAML first, so the loop makes it fail to load, and skipping template processing only keeps the loop
> unrendered. A bare `.tmpl` extension is not a stack manifest extension, so that import is not loaded.

---

### Question 36
<!-- objective: 3.5 fixture: q0156 -->

The `payments-prod` stack stores its state in Azure Blob Storage:

```yaml
terraform:
  backend_type: azurerm
  backend:
    azurerm:
      resource_group_name: fintech-tfstate
      storage_account_name: fintechtfstate
      container_name: tfstate
      key: payments
components:
  terraform:
    bucket:
      vars:
        retention_days: 365
```

The `bucket` component sets no backend values of its own. Which `key` does its backend configuration get?

- a) `payments`, the stack-level key, shared by every component
- b) `payments/payments-prod/terraform.tfstate`, with the stack name added
- c) `bucket/payments/terraform.tfstate`, with the component name in front
- **d) `payments/bucket.terraform.tfstate`, named after the component** <-

> **Explanation:** For the `azurerm` backend, Atmos generates the `key` when the component does not set one: it adds a
> file named after the component, `bucket.terraform.tfstate`, below the stack-level `key`. Using the stack-level key
> unchanged would make every component share one state file, the stack name is not part of the generated key, and
> the component name becomes the file name rather than a folder in front of the stack-level key.

---

### Question 37
<!-- objective: 1.3 fixture: q0157 -->

`atmos.yaml` sets `stacks.name_template: "{{ .settings.account }}-{{ .vars.stage }}"`. The manifest
`deploy/payments/prod.yaml` contains:

```yaml
settings:
  account: fin-core
vars:
  tenant: payments
  stage: prod
```

Which argument selects this stack in `atmos terraform plan iam-role`?

- **a) `-s fin-core-prod`, built from `settings` and `vars`** <-
- b) `-s payments-prod`, because `tenant` fills the missing setting
- c) An error, because `name_template` can read only the `vars` section
- d) `-s <no value>-prod`, because `settings` is not in the template data

> **Explanation:** A stack name template can use any section that `atmos describe component` shows, such as
> `settings`, `vars` or `locals`, so this stack is named `fin-core-prod`. The template is not limited to `vars`, the
> `settings` value is found rather than rendered as `<no value>`, and Atmos never substitutes `tenant` for another key.

---

### Question 38
<!-- objective: 4.1 -->

Which TWO commands plan more than one component of the `payments-staging` stack in one run? (Select TWO)

- **a) `atmos terraform plan --all -s payments-staging`** <-
- b) `atmos terraform plan dns bucket -s payments-staging`
- **c) `atmos terraform plan --components dns,bucket -s payments-staging`** <-
- d) `atmos terraform plan-all -s payments-staging --recursive`
- e) `atmos terraform plan '*' -s payments-staging --parallel`

> **Explanation:** The `--all` flag runs the command for every component in the selected stack, and `--components`
> runs it for the listed components. The plan command takes one component as its positional argument, there is no
> `plan-all` subcommand, and a wildcard is not a component name.

---

### Question 39
<!-- objective: 2.5 fixture: q0159 -->

The `ledger-prod` stack imports a catalog manifest that sets `record_ttl: 300` for `dns`, and contains:

```yaml
terraform:
  overrides:
    vars:
      record_ttl: 30
components:
  terraform:
    dns:
      vars:
        record_ttl: 120
```

What value does `atmos describe component dns -s ledger-prod` show for `record_ttl`?

- a) `120`, because component-level `vars` win over every other section
- b) `300`, because the catalog defines the component first
- c) `120`, because `overrides` only change components from imported files
- **d) `30`, because `overrides` have the highest merge priority of all sections** <-

> **Explanation:** Values in `overrides` are applied after the global, component-type and component-level sections, so
> they win for the components in the manifest and its imports. Component-level `vars` are overridden here, the
> imported value is the lowest of the three, and `overrides` also apply to components defined in the same file.

---

### Question 40
<!-- objective: 5.3 -->

The custom command `atmos dns-sync` runs the script `./scripts/sync.sh`, which reads the zone from the environment
variable `DNS_ZONE`. The command declares a flag named `zone`. Which addition to the command makes `$DNS_ZONE` hold
the value passed with `--zone`?

- a) `vars: {DNS_ZONE: "{{ .Flags.zone }}"}`
- b) `flags: [{name: zone, env: DNS_ZONE}]`
- c) `settings: {environment: {DNS_ZONE: "{{ .Flags.zone }}"}}`
- **d) `env: [{key: DNS_ZONE, value: "{{ .Flags.zone }}"}]`** <-

> **Explanation:** The `env` list of a custom command exports each `key` as an environment variable to every step,
> and its `value` is rendered as a Go template, so it can read flags, arguments and component configuration. Custom
> commands have no `vars` or `settings` sections, and a flag definition has no `env` field that exports its value.

---

### Question 41
<!-- objective: 3.3 fixture: q0161 -->

The `ledger-prod` stack contains:

```yaml
components:
  terraform:
    bucket/base:
      metadata: {type: abstract}
      vars: {versioning_enabled: true, sse_algorithm: AES256}
    bucket/pci:
      metadata: {type: abstract, inherits: [bucket/base]}
      vars: {sse_algorithm: "aws:kms"}
    bucket-ledger:
      metadata: {component: bucket, inherits: [bucket/pci]}
      vars: {retention_days: 2555}
```

Which values do `sse_algorithm` and `versioning_enabled` have for `bucket-ledger`?

- a) `AES256` and `true`, because the first component in the chain wins
- b) `aws:kms` and no `versioning_enabled`, because only one level is inherited
- c) An error, because an abstract component cannot inherit from another one
- **d) `aws:kms` and `true`, inherited through `bucket/pci` from `bucket/base`** <-

> **Explanation:** Inheritance is transitive: `bucket/pci` already carries the values of `bucket/base` with its own
> override, and `bucket-ledger` inherits that result. The more specific component wins, so `AES256` is replaced, the
> chain is not limited to one level, and abstract components may inherit from other abstract components.

---

### Question 42
<!-- objective: 2.4 fixture: q0162 -->

In the `payments-staging` stack, every Terraform component, and none of the Helmfile components, must get the
environment variable `TF_IN_AUTOMATION=true`. Where should it be set?

- a) In the global `env` section at the top of the stack manifest
- b) In `settings.terraform.env` at the top of the stack manifest
- c) In `components.terraform.env`, next to the component definitions
- **d) In the `env` section under the top-level `terraform` key of the stack** <-

> **Explanation:** The `terraform` section at the top of a manifest holds defaults for every Terraform component in the
> stack, and Helmfile components do not read it. The global `env` section reaches Helmfile components too, `settings`
> does not export environment variables, and a key under `components.terraform` defines a component named `env`.

---

### Question 43
<!-- objective: 4.5 -->

In a CI job, the Atmos logs of one `atmos describe stacks` run must be written to the file `atmos.log`, while the
stack configuration is still printed to stdout. Which command does that?

- a) `atmos describe stacks --file atmos.log`
- b) `atmos describe stacks --logs-level atmos.log`
- **c) `atmos describe stacks --logs-file atmos.log`** <-
- d) `atmos describe stacks --redirect-logs atmos.log`

> **Explanation:** The global `--logs-file` flag sends the Atmos logs to a file or descriptor for one run (the default
> is `/dev/stderr`), and `ATMOS_LOGS_FILE` does the same from the environment. The `--file` flag of describe stacks
> writes the command's result, not its logs, `--logs-level` takes a level such as `Debug`, and there is no
> `--redirect-logs` flag.

---

### Question 44
<!-- objective: 6.2 fixture: q0164 -->

The stack manifest `stacks/deploy/payments/prod.yaml` sets `policy: !include ./bucket-policy.json` in the `vars` of
`bucket`, and `bucket-policy.json` sits next to it with the keys `Version` and `Statement`. What does
`atmos describe component bucket -s payments-prod` show for `policy`?

- a) The file content as one string, because `!include` returns raw text
- b) An error, because `!include` accepts only YAML files
- **c) A map parsed from the JSON, with the keys `Version` and `Statement`** <-
- d) The path of the file, resolved from the base path in `atmos.yaml`

> **Explanation:** The `!include` function picks the parser from the file extension, so a `.json` file becomes a map,
> and the `./` prefix resolves the path next to the manifest. Raw text is returned only for extensions without a
> parser or with `!include.raw`, JSON and HCL are supported as well as YAML, and the function inserts the content
> rather than the path.

---

### Question 45
<!-- objective: 1.4 fixture: q0165 -->

The project's `atmos.yaml` has no `logs` section and contains:

```yaml
import:
  - configs/base.yaml   # sets logs.level: Debug
  - configs/ci.yaml     # sets logs.level: Error
```

Which log level does Atmos use?

- a) `Debug`, because the first import takes precedence
- b) An error, because two imports set `logs.level`
- **c) `Error`, because each import is merged over the ones before it** <-
- d) `Debug`, because later imports only fill keys still unset

> **Explanation:** Atmos deep-merges the CLI configuration imports in the order they are listed, so the last file that
> sets a key wins when `atmos.yaml` itself does not set it. The first import has the lowest priority, the same key in
> two imports is merged rather than rejected, and a later import overrides existing values instead of only filling
> gaps.

---

### Question 46
<!-- objective: 4.4 fixture: q0166 -->

Which THREE problems does `atmos validate stacks` report? (Select THREE)

- **a) An import that points to a manifest file that does not exist** <-
- **b) A `vars` section written as a string instead of a map** <-
- c) A Terraform variable set in the stack but not declared in the root module
- **d) A component defined differently in two top-level manifests of one stack** <-
- e) Resources that drifted from the configuration since the last apply
- f) An S3 state bucket named in `backend` that has not been created yet

> **Explanation:** The command checks the YAML of every manifest, that every import resolves, that each section has
> the type the manifest schema expects, and that no component is defined with different configurations in two
> top-level manifests of a stack. It does not compare variables with a root module, does not detect drift, and does
> not contact the cloud to check that a state bucket exists.

---

### Question 47
<!-- objective: 2.6 fixture: q0167 -->

The environment variable `FINTECH_REGION` is not set in the shell. The `payments-prod` stack manifest contains:

```yaml
locals:
  region: !env FINTECH_REGION us-east-2
  bucket_prefix: "fintech-{{ .locals.region }}"
components:
  terraform:
    bucket:
      vars:
        bucket_name: "{{ .locals.bucket_prefix }}-audit"
```

What value does `atmos describe component bucket -s payments-prod` show for `bucket_name`?

- **a) `fintech-us-east-2-audit`** <-
- b) `fintech--audit`, because a local cannot call a YAML function
- c) `fintech-!env FINTECH_REGION us-east-2-audit`, as the tag is kept as text
- d) An error, because YAML functions run only after Go templates are rendered

> **Explanation:** Locals support YAML functions, and Atmos resolves them before it renders Go templates, so `region`
> takes the default `us-east-2` and the other local builds on it. A local can call `!env`, the tag is evaluated rather
> than copied into the string, and the order is YAML functions first, then templates.

---

### Question 48
<!-- objective: 3.2 -->

The `payments-prod` stack defines `bucket-audit` with `metadata.component: bucket`, and it defines no component named
`bucket`. Which command plans `bucket-audit`?

- a) `atmos terraform plan bucket -s payments-prod`
- **b) `atmos terraform plan bucket-audit -s payments-prod`** <-
- c) `atmos terraform plan bucket/audit -s payments-prod`
- d) `atmos terraform plan bucket -s payments-prod --instance audit`

> **Explanation:** Atmos commands take the Atmos component name, and `metadata.component` only decides which folder
> runs. The folder name `bucket` is not a component in this stack, `bucket/audit` is a different component name, and
> there is no `--instance` flag.

---

### Question 49
<!-- objective: 5.1 fixture: q0169 -->

A team wants `atmos vendor pull --component bucket` to copy the local folder `./upstream/bucket` into
`components/terraform/bucket`, recording version `1.4.0`. Which `vendor.yaml` does that?

- a)
```yaml
apiVersion: atmos/v1
kind: ComponentVendorConfig
spec:
  source:
    uri: "./upstream/bucket"
    version: "1.4.0"
```
- b)
```yaml
sources:
  - component: bucket
    source: "./upstream/bucket"
    version: "1.4.0"
    targets:
      - "components/terraform/{{ .Component }}"
```
- **c)** <-
```yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  sources:
    - component: bucket
      source: "./upstream/bucket"
      version: "1.4.0"
      targets:
        - "components/terraform/{{ .Component }}"
```
- d)
```yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  components:
    bucket:
      uri: "./upstream/bucket"
      version: "1.4.0"
      target: "components/terraform/bucket"
```

> **Explanation:** A vendor manifest is an `AtmosVendorConfig` with a `spec.sources` list, and each source names its
> `component`, `source`, `version` and `targets`. The `ComponentVendorConfig` kind is the legacy `component.yaml`
> format placed inside one component folder, a bare `sources` list lacks the required `apiVersion`, `kind` and `spec`,
> and `spec.components` is not part of the format.

---

### Question 50
<!-- objective: 2.2 fixture: q0170 -->

The catalog sets `trusted_principals: [role/ci]` for `iam-role`, and the `ledger-prod` stack sets
`trusted_principals: [role/break-glass]` for the same component. To concatenate the two lists, an engineer adds
`settings: {list_merge_strategy: append}` at the top of the `ledger-prod` stack manifest, but
`atmos describe component iam-role -s ledger-prod` still shows only `[role/break-glass]`. Why?

- a) A stack `settings` value takes effect only after `atmos terraform init` runs
- b) The strategy has to be set in the catalog manifest that defines the first list
- c) In a stack manifest the key is named `list_merge`, not `list_merge_strategy`
- **d) The strategy is read from `atmos.yaml`, not from the `settings` of any stack** <-

> **Explanation:** `list_merge_strategy` is a CLI setting under `settings` in `atmos.yaml` (or its flag and
> environment variable), while the `settings` section of a stack is ordinary component configuration that the merge
> ignores. No Terraform command changes how stacks merge, setting it in the catalog has the same problem, and there is
> no `list_merge` key; a per-list alternative is the `!append` tag.

---

### Question 51
<!-- objective: 3.6 -->

The fintech keeps its state in S3, which supports workspaces, but its tooling expects every Terraform component to
run in Terraform's `default` workspace. Atmos must never create or select a workspace for any component. Which
setting does that?

- a) `terraform.workspace: default` in `atmos.yaml`
- **b) `components.terraform.workspaces_enabled: false` in `atmos.yaml`** <-
- c) `terraform.backend.s3.workspaces: false` in the stack manifests
- d) `settings.terraform.workspace: disabled` for every Terraform component

> **Explanation:** Setting `workspaces_enabled: false` under `components.terraform` in `atmos.yaml` stops Atmos from
> creating or selecting workspaces, so every Terraform command runs in the `default` workspace. Atmos has no top-level
> `terraform.workspace` key in `atmos.yaml`, a `workspaces` key in the S3 backend map is not an Atmos switch, and
> `settings` is data that Atmos does not use to choose the workspace.

---

### Question 52
<!-- objective: 4.2 fixture: q0172 -->

With the default settings, which TWO things does `atmos describe component dns -s ledger-prod` print? (Select TWO)

- **a) The final `vars` after imports, inheritance and overrides are merged** <-
- b) The changes that Terraform would make if it ran against the current state
- **c) The stack manifests imported by the stack, listed under `imports`** <-
- d) The current output values, read from the component's Terraform state
- e) Every other stack in the project that also defines the `dns` component

> **Explanation:** The describe component command prints the deep-merged configuration of one component in one stack,
> including its final `vars` and the `imports` of the stack. It does not run Terraform, so it shows neither a plan nor
> the current outputs, and it describes only the stack given with `-s`.

---

### Question 53
<!-- objective: 6.3 -->

Three variables of the `iam-role` component use `!terraform.state dns ...` to read outputs of the `dns` component in
the same stack. How many times does `atmos terraform plan iam-role -s ledger-prod` read the `dns` state from the
backend?

- a) Three times, once for each variable that uses the function
- b) Once a day, because Atmos keeps the state in a local cache folder
- c) Never, because `atmos vendor pull` copies the outputs into the stack
- **d) Once, and Atmos reuses the result held in memory for that command** <-

> **Explanation:** Atmos caches the result of `!terraform.state` in memory for each command run, so the first call
> for a component in a stack reads the backend and later calls reuse that result. The calls are not repeated per
> variable, the cache is not kept on disk between commands, and vendoring copies component code rather than outputs.

---

### Question 54
<!-- objective: 1.2 -->

The team keeps its Terraform root modules in `terraform/root-modules` instead of `components/terraform`. Which key in
`atmos.yaml` tells Atmos where they are?

- a) `terraform.base_path`, in the global stack defaults manifest
- b) `stacks.base_path`, which also holds the component folders
- **c) `components.terraform.base_path`, under the components section** <-
- d) `base_path`, which must point straight at the root modules

> **Explanation:** The `components.terraform.base_path` key sets the folder of the Terraform root modules, relative to
> the global base path. The `terraform` section of a stack manifest configures components rather than CLI paths,
> `stacks.base_path` points at the stack manifests, and the global `base_path` is the project root that the other
> paths are relative to.

---

### Question 55
<!-- objective: 4.3 fixture: q0175 -->

The project has the stacks `ledger-prod`, `payments-prod` and `payments-sandbox`. Which command lists the components
of both prod stacks, and none that are only in the sandbox stack?

- **a) `atmos list components -s '*-prod'`** <-
- b) `atmos list stacks -c '*-prod'`
- c) `atmos list components --tags prod`
- d) `atmos describe stacks --components '*-prod'`

> **Explanation:** The `--stack` flag of list components accepts a glob pattern, so `*-prod` matches every stack whose
> name ends in `-prod`. List stacks with `-c` filters stacks by a component name and prints stacks, `--tags` matches
> the `metadata.tags` of components rather than stack names, and `--components` of describe stacks filters by
> component name.

---

### Question 56
<!-- objective: 3.7 -->

The payments team keeps plain Kubernetes manifests with one Kustomize overlay per stage, and it uses no Helm charts. It
wants Atmos to render, diff and deploy them with values from the stacks. Which native component type fits this task?

- **a) Kubernetes, for plain manifests and Kustomize overlays** <-
- b) Helmfile, which deploys the Helm releases listed in a helmfile
- c) Packer, which builds the machine images that hosts boot from
- d) Terraform, which provisions resources from root modules

> **Explanation:** Kubernetes components manage plain Kubernetes manifests and Kustomize overlays, with native
> rendering, diffing and deployment and values inherited from the stacks. Helmfile components deploy Helm releases
> rather than plain overlays, Packer components build machine images, and Terraform components provision resources
> from root modules.

---

### Question 57
<!-- objective: 5.2 -->

A workflow step must run `make lint` as a shell command, not as an Atmos command. Which step does that?

- a) `command: make lint` alone, because steps run in the shell by default
- b) `shell: make lint`, the step key for shell commands
- c) `command: !exec make lint`, so the YAML function runs it
- **d) `command: make lint` with `type: shell`** <-

> **Explanation:** Workflow command steps default to `type: atmos`, so a shell command needs `type: shell` on the step.
> Without it, Atmos would run `make lint` as an Atmos subcommand, a step has no `shell` key for the command, and
> `!exec` is a YAML function that inserts command output into configuration rather than a step type.

---

### Question 58
<!-- objective: 6.4 -->

Which TWO statements about when Atmos renders Go templates are correct? (Select TWO)

- **a) Templates in stack sections are rendered after imports are deep-merged** <-
- **b) Templates in an imported file with a `context` are rendered when that import is processed** <-
- c) Templates in `vars` are rendered by Terraform when it reads the generated varfile
- d) Templates are rendered only when `atmos validate stacks` runs with `--templates`
- e) Templates in each manifest are rendered before that manifest is merged with its imports

> **Explanation:** Templates in imports that pass a `context` are rendered first, while the imports are processed, and
> templates in the stack sections are rendered last, after the deep merge and once the component is found. Terraform
> receives already rendered values, rendering happens on every command that processes stacks, and stack templates
> are not rendered per file before the merge.

---

### Question 59
<!-- objective: 4.5 fixture: q0179 -->

The project's `atmos.yaml` sets `logs.level: Info`. The profile file `profiles/ci/atmos.yaml` sets
`logs.level: Warning`, and `profiles/debug/atmos.yaml` sets `logs.level: Debug`. Which log level does
`atmos describe stacks --profile ci,debug` use?

- a) `Warning`, because the first profile in the list takes precedence
- **b) `Debug`, because the listed profiles are applied from left to right** <-
- c) `Info`, because `atmos.yaml` overrides the settings of every profile
- d) An error, because only one profile can be active in a single run

> **Explanation:** The global `--profile` flag accepts a comma-separated list, and Atmos merges the profiles over the
> base configuration in the order given, so the last one listed wins for keys they both set. The first profile does
> not take precedence, profiles override the base `atmos.yaml` rather than the other way round, and several profiles
> can be active at once.

---

### Question 60
<!-- objective: 5.3 fixture: q0180 -->

Which `atmos.yaml` snippet adds the command `atmos dns flush`?

- **a)** <-
```yaml
commands:
  - name: dns
    description: DNS helper commands.
    commands:
      - name: flush
        description: Flush the resolver cache for a zone.
        steps:
          - echo "Flushing the resolver cache"
```
- b)
```yaml
commands:
  - name: dns-flush
    description: Flush the resolver cache for a zone.
    steps:
      - echo "Flushing the resolver cache"
```
- c)
```yaml
commands:
  - name: dns
    description: DNS helper commands.
    subcommands:
      - name: flush
        description: Flush the resolver cache for a zone.
        steps:
          - echo "Flushing the resolver cache"
```
- d)
```yaml
commands:
  - name: flush
    parent: dns
    description: Flush the resolver cache for a zone.
    steps:
      - echo "Flushing the resolver cache"
```

> **Explanation:** A custom command groups subcommands in its own nested `commands` list, so `flush` under `dns` becomes
> `atmos dns flush` (the path-based name `dns flush` would work too). The hyphenated name `dns-flush` is one command
> word, so it adds `atmos dns-flush` instead, and there are no `subcommands` or `parent` keys in the command schema.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b      | 2 | b      | 3 | a      |
| 4 | c      | 5 | c      | 6 | a,d    |
| 7 | c      | 8 | c      | 9 | b      |
| 10 | b     | 11 | b     | 12 | a     |
| 13 | b     | 14 | d     | 15 | b     |
| 16 | c     | 17 | a,b,d | 18 | c     |
| 19 | d     | 20 | c     | 21 | d     |
| 22 | a     | 23 | c     | 24 | a     |
| 25 | a,b   | 26 | a     | 27 | b     |
| 28 | b     | 29 | b     | 30 | d     |
| 31 | a     | 32 | b,d   | 33 | a     |
| 34 | d     | 35 | a     | 36 | d     |
| 37 | a     | 38 | a,c   | 39 | d     |
| 40 | d     | 41 | d     | 42 | d     |
| 43 | c     | 44 | c     | 45 | c     |
| 46 | a,b,d | 47 | a     | 48 | b     |
| 49 | c     | 50 | d     | 51 | b     |
| 52 | a,c   | 53 | d     | 54 | c     |
| 55 | a     | 56 | a     | 57 | d     |
| 58 | a,b   | 59 | b     | 60 | a     |
