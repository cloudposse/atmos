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

A fintech runs the same `bucket` Terraform root module in its sandbox, staging and prod accounts. Only the retention
period and the bucket name differ between the stages. Where should those per-stage values live?

- a) In a `terraform.tfvars` file per stage in the `bucket` folder
- **b) In the `vars` of the `bucket` component in each stage's stack manifest** <-
- c) In a copy of the `bucket` folder per stage, such as `bucket-prod`
- d) In `atmos.yaml`, under a `stages` section with one entry per stage

> **Explanation:** Atmos keeps the root module generic and puts the values for each environment in the stack manifests,
> so each stage's stack sets its own `vars` for `bucket`. A `terraform.tfvars` file per stage or a copied folder per
> stage brings environment-specific configuration back into the component code, and `atmos.yaml` configures the CLI
> rather than holding component values.

---

### Question 2
<!-- objective: 2.2 fixture: q0122 -->

The catalog manifest `catalog/bucket/defaults.yaml` defines the `bucket` component. The `payments-prod` stack imports
it and sets the same map:

```yaml
# catalog/bucket/defaults.yaml
components:
  terraform:
    bucket:
      vars:
        tags: {Team: payments, CostCenter: "100"}
```

```yaml
# deploy/payments/prod.yaml
import:
  - catalog/bucket/defaults
components:
  terraform:
    bucket:
      vars:
        tags: {CostCenter: "200", Compliance: pci}
```

What value does `atmos describe component bucket -s payments-prod` show for `tags`?

- a) `{CostCenter: "200", Compliance: pci}`
- **b) `{Team: payments, CostCenter: "200", Compliance: pci}`** <-
- c) `{Team: payments, CostCenter: "100", Compliance: pci}`
- d) An error, because the `tags` map is defined in two manifests

> **Explanation:** Maps are deep-merged key by key, so `Team` survives from the import, `Compliance` is added by the
> stack, and the stack's `CostCenter` overrides the imported one because the importing manifest is merged last. The map
> is not replaced as a whole, the imported `CostCenter` does not win, and defining the same map in two manifests is
> normal rather than an error.

---

### Question 3
<!-- objective: 4.1 -->

An engineer wants to plan the `dns` component in the `ledger-staging` stack without refreshing state, using the native
Terraform flag `-refresh=false`. Which command does that?

- **a) `atmos terraform plan dns -s ledger-staging -- -refresh=false`** <-
- b) `atmos terraform plan dns -s ledger-staging --refresh=false --native`
- c) `atmos terraform plan dns -s ledger-staging --tf-args=-refresh=false`
- d) `atmos terraform -refresh=false plan dns -s ledger-staging`

> **Explanation:** The double dash separates the Atmos options from the arguments that Atmos passes unchanged to
> Terraform. There is no `--native` or `--tf-args` option on the plan command, and a Terraform flag placed before the
> subcommand is not passed to `terraform plan`.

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
<!-- objective: 2.1 fixture: q0125 -->

The stacks base path is `stacks`, and both `stacks/catalog/_defaults.yaml` and `stacks/deploy/ledger/_defaults.yaml`
exist. The stack manifest `stacks/deploy/ledger/prod.yaml` contains:

```yaml
import:
  - ./_defaults
vars:
  stage: prod
```

Which file does this import load?

- a) `stacks/_defaults.yaml`, because imports are resolved from the stacks base path
- b) `stacks/catalog/_defaults.yaml`, because shared defaults live in the catalog
- **c) `stacks/deploy/ledger/_defaults.yaml`** <-
- d) Both `_defaults.yaml` files, merged in the alphabetical order of their folders

> **Explanation:** An import path that starts with `./` or `../` is resolved relative to the folder of the importing
> file, so `./_defaults` loads the file next to `prod.yaml`. Only paths without that prefix are resolved from the
> stacks base path, Atmos has no special lookup in the catalog folder, and one import entry never loads several
> files with the same name.

---

### Question 6
<!-- objective: 1.1 -->

Which TWO statements describe how Atmos separates components from stacks? (Select TWO)

- **a) A component is generic infrastructure code, such as a Terraform root module** <-
- b) A stack manifest contains the Terraform resources that the component creates
- c) Each stack needs its own copy of the component folder to keep its state apart
- **d) A stack is YAML that sets the values a component uses in one environment** <-
- e) A component reads its settings by importing the stack manifests stored in its own folder

> **Explanation:** Components are reusable code, typically Terraform root modules, and stacks are YAML configuration
> that decides which components run in an environment and with which values. The resources are written in the
> component, not in the stack, one component folder serves every stack, and components never import stack
> manifests: Atmos passes the stack values to them.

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

Terraform must run with the environment variable `AWS_PROFILE` set to `fintech-prod-admin` for the `iam-role`
component. The value must not become a Terraform input variable. Which snippet does that?

- a)
```yaml
components:
  terraform:
    iam-role:
      vars:
        AWS_PROFILE: fintech-prod-admin
```
- b)
```yaml
components:
  terraform:
    iam-role:
      settings:
        AWS_PROFILE: fintech-prod-admin
```
- **c)** <-
```yaml
components:
  terraform:
    iam-role:
      env:
        AWS_PROFILE: fintech-prod-admin
```
- d)
```yaml
components:
  terraform:
    iam-role:
      metadata:
        env:
          AWS_PROFILE: fintech-prod-admin
```

> **Explanation:** The `env` section sets environment variables for the Terraform process that Atmos runs. Values in
> `vars` are passed as Terraform input variables, `settings` is data for integrations and templates that is not
> exported to the process, and `metadata` has no `env` field.

---

### Question 9
<!-- objective: 4.2 -->

A reviewer needs the `vars` of the `bucket` component in every stack, and no other section. Which command prints
that?

- a) `atmos describe component bucket --sections vars`
- **b) `atmos describe stacks --components bucket --sections vars`** <-
- c) `atmos list stacks --component bucket --sections vars`
- d) `atmos describe stacks --component-filter bucket --only-section vars`

> **Explanation:** The describe stacks command filters components with `--components` and limits the output to the
> listed component sections with `--sections`. The describe component command works on one stack and has no
> `--sections` flag, the list stacks command prints stack names rather than sections, and `--component-filter` and
> `--only-section` are not flags of describe stacks.

---

### Question 10
<!-- objective: 6.1 fixture: q0130 -->

The variable `FINTECH_DATA_TIER` is not set in the shell. The `payments-staging` stack contains:

```yaml
vars:
  tenant: payments
  stage: staging
env:
  FINTECH_DATA_TIER: gold
components:
  terraform:
    bucket:
      vars:
        data_tier: !env FINTECH_DATA_TIER standard
```

What value does `atmos describe component bucket -s payments-staging` show for `data_tier`?

- a) `standard`, because `!env` reads only the operating system environment
- **b) `gold`, because `!env` checks the component's merged `env` section first** <-
- c) An empty string, because the variable is not exported in the shell
- d) `FINTECH_DATA_TIER standard`, because the function receives two words

> **Explanation:** The `!env` function looks in the component's merged `env` section first, then in the operating
> system environment, and uses the default only when both lack the variable. Here the stack sets the variable, so the
> default `standard` is not used, the empty string applies only without a default, and the second word is the default
> value rather than part of the result.

---

### Question 11
<!-- objective: 1.3 fixture: q0131 -->

`atmos.yaml` sets `stacks.included_paths` to `orgs/**/*`. The `atmos list stacks` output shows an extra stack built
from `stacks/orgs/fintech/payments/_defaults.yaml`, a file that is only meant to be imported. What fixes this?

- a) Rename the file to `_defaults.yml`, because stack discovery skips `.yml` files
- **b) Add a glob that matches the `_defaults.yaml` files to `stacks.excluded_paths`** <-
- c) Set `metadata.type: abstract` at the top level of the `_defaults.yaml` file
- d) List the file under `import` in `atmos.yaml` so it loads as a CLI fragment

> **Explanation:** Every file that matches `included_paths` is a top-level stack unless it also matches
> `excluded_paths`, and excluding `**/_defaults.yaml` is the usual way to keep defaults files out of stack discovery.
> Discovery reads `.yml` files as well, `metadata.type` is not allowed at the top level of a manifest, and the
> `import` list of `atmos.yaml` loads CLI configuration, not stack manifests.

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

The `payments-prod` stack already defines `dns-public`. It needs a second instance, `dns-private`, and both must run the
root module in `components/terraform/dns`. Which definition of `dns-private` does that?

- a)
```yaml
dns-private:
  metadata:
    name: dns
  vars:
    private_zone: true
```
- **b)** <-
```yaml
dns-private:
  metadata:
    component: dns
  vars:
    private_zone: true
```
- c)
```yaml
dns-private:
  vars:
    component: dns
    private_zone: true
```
- d)
```yaml
dns-private:
  settings:
    component: dns
  vars:
    private_zone: true
```

> **Explanation:** The `metadata.component` key names the Terraform folder under the components base path, so several
> stack components can run the same root module with different values. The `metadata.name` key sets a stable logical
> name for the state key prefix but not the folder, and a `component` key in `vars` or `settings` is ordinary data.

---

### Question 14
<!-- objective: 4.3 fixture: q0134 -->

Which command lists every stack that defines the `iam-role` component?

- a) `atmos list components --stack iam-role`
- b) `atmos describe stacks --stack iam-role`
- c) `atmos list stacks --components iam-role`
- **d) `atmos list stacks -c iam-role`** <-

> **Explanation:** The list stacks command filters by component with `--component`, or `-c` for short. The
> `--stack` flag of list components and describe stacks expects a stack name or pattern, not a component name, and
> list stacks has no plural `--components` flag.

---

### Question 15
<!-- objective: 5.1 -->

In `vendor.yaml`, the `dns` source has the tag `networking` and the `bucket` source has the tag `storage`. A team wants
to download only the sources tagged `storage`. Which command does that?

- a) `atmos vendor pull --labels storage`
- **b) `atmos vendor pull --tags storage`** <-
- c) `atmos vendor pull --component storage`
- d) `atmos vendor diff --tags storage`

> **Explanation:** The `tags` of each source in `vendor.yaml` are matched by the `--tags` flag of vendor pull. The
> `--labels` flag expects `key=value` pairs, `--component` selects a source by its component name, and vendor diff
> compares versions without downloading anything.

---

### Question 16
<!-- objective: 2.2 fixture: q0136 -->

Both catalog manifests set `retention_days` in the `vars` of the `bucket` component: `catalog/bucket/compliance` sets
`2555`, and `catalog/bucket/defaults` sets `30`. The `ledger-prod` stack contains:

```yaml
import:
  - catalog/bucket/compliance
  - catalog/bucket/defaults
vars:
  tenant: ledger
  stage: prod
```

What value does `atmos describe component bucket -s ledger-prod` show for `retention_days`?

- a) `2555`, because the first import in the list takes precedence
- b) `2555`, because the larger number wins when two values conflict
- **c) `30`, because later imports are merged on top of earlier ones** <-
- d) An error, because two imports set the same component variable

> **Explanation:** Imports are deep-merged in the order they are listed, so the value from `catalog/bucket/defaults`,
> the last import, wins. The first import does not take precedence, Atmos does not compare the values themselves,
> and two imports setting the same key is ordinary layering rather than an error.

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
<!-- objective: 3.3 -->

The `iam-role/defaults` component sets `metadata.type: abstract`. An engineer runs
`atmos terraform plan iam-role/defaults -s payments-sandbox`. What happens?

- a) Atmos plans the component with only its default variables
- b) Atmos plans every component that inherits from `iam-role/defaults`
- **c) Atmos refuses with an error, because the component is abstract** <-
- d) Atmos skips the component with a warning and exits with success

> **Explanation:** An abstract component exists only to be inherited, and Atmos rejects plan, apply and deploy for it
> with an error. Atmos does not plan it with its defaults, it does not fan out to the components that inherit from
> it, and silently skipping with success is how a disabled component behaves, not an abstract one.

---

### Question 19
<!-- objective: 1.4 -->

A developer runs `atmos terraform plan dns -s core-sandbox` from `components/terraform/dns` inside the Git repository.
The only `atmos.yaml` is at the repository root, and `ATMOS_CLI_CONFIG_PATH` is not set. What does Atmos do?

- a) Fails, because `atmos.yaml` must be in the current directory
- b) Uses its built-in defaults and ignores the root `atmos.yaml`
- c) Loads `~/.atmos/atmos.yaml` before it looks anywhere else
- **d) Finds and uses the `atmos.yaml` at the repository root** <-

> **Explanation:** When the current directory has no `atmos.yaml`, Atmos checks the Git repository root and searches
> the parent directories, so it finds the root configuration from any subfolder. It does not require the file in the
> current directory, it uses built-in defaults only when no configuration is found at all, and the home directory
> comes after the repository in the search order.

---

### Question 20
<!-- objective: 2.5 fixture: q0140 -->

The top-level stack imports two team manifests. `teams/ledger.yaml` imports the `dns` catalog, and
`teams/payments.yaml` contains:

```yaml
# teams/payments.yaml
import:
  - catalog/bucket/defaults
overrides:
  vars:
    owner: payments-team
```

```yaml
# deploy/fintech/prod.yaml
import:
  - teams/ledger
  - teams/payments
vars:
  tenant: fintech
  stage: prod
  owner: platform-team
```

What value of `owner` do the `bucket` and `dns` components get in the `fintech-prod` stack?

- a) `payments-team` for both, because overrides have the highest priority
- b) `platform-team` for both, because the top-level manifest is merged last
- **c) `payments-team` for `bucket` and `platform-team` for `dns`** <-
- d) `platform-team` for `bucket` and `payments-team` for `dns`

> **Explanation:** The `overrides` section applies only to the components defined in its own manifest and that
> manifest's imports, so it changes `bucket` and leaves `dns` with the global value. It does not reach components
> from other manifests, and for the components it does reach it wins over the global `vars` of the top-level stack.

---

### Question 21
<!-- objective: 4.1 -->

An engineer ran `atmos terraform plan bucket -s payments-prod`, and the plan was approved. Which command applies
exactly that saved plan?

- a) `atmos terraform apply bucket -s payments-prod --use-saved-plan`
- b) `atmos terraform deploy bucket -s payments-prod --skip-plan`
- c) `atmos terraform apply bucket -s payments-prod -- -auto-approve`
- **d) `atmos terraform apply bucket -s payments-prod --from-plan`** <-

> **Explanation:** The `--from-plan` flag applies the planfile that the previous `atmos terraform plan` saved for the
> component in the stack. There is no `--use-saved-plan` or `--skip-plan` flag, and passing `-auto-approve` only skips
> the confirmation of a new plan instead of applying the reviewed one.

---

### Question 22
<!-- objective: 6.4 fixture: q0142 -->

The catalog manifest `catalog/bucket/statements.yaml` does not set `tenant` or `stage`:

```yaml
components:
  terraform:
    bucket-statements:
      metadata:
        component: bucket
      vars:
        bucket_name: "{{ .vars.tenant }}-{{ .vars.stage }}-statements"
```

The `payments-prod` stack imports it and sets `tenant: payments` and `stage: prod` in its global `vars`. What value
does `atmos describe component bucket-statements -s payments-prod` show for `bucket_name`?

- **a) `payments-prod-statements`** <-
- b) `<no value>-<no value>-statements`, because the catalog file sets neither variable
- c) The template text unchanged, because only imports with a `context` are rendered
- d) An error, because a catalog file cannot use variables that it does not define

> **Explanation:** Go templates in stack manifests are rendered at the end of stack processing, after all imports are
> deep-merged and the component is found, with the component's final configuration as the context. The values set in
> the importing stack are therefore visible, so the template does not render empty values, is not left unrendered,
> and does not fail.

---

### Question 23
<!-- objective: 3.4 -->

In the `payments-sandbox` stack, the `dns` component sets `metadata.enabled: false`. What does
`atmos terraform apply dns -s payments-sandbox` do?

- a) Runs `terraform destroy` to remove the resources of the disabled component
- b) Fails with an error that the component does not exist in the stack
- **c) Skips the component and exits without running Terraform** <-
- d) Runs a plan only and asks for confirmation before any apply

> **Explanation:** For a disabled component, Atmos logs that the component is not enabled and returns without running
> Terraform. Disabling a component never destroys its resources, the component still exists in the stack, and Atmos
> does not fall back to a plan.

---

### Question 24
<!-- objective: 2.2 fixture: q0144 -->

`atmos.yaml` sets `settings.list_merge_strategy: append`. The catalog sets `trusted_principals` for `iam-role` and the
`ledger-prod` stack sets it again:

```yaml
# catalog/iam-role/defaults.yaml
trusted_principals:
  - arn:aws:iam::111111111111:role/ci
```

```yaml
# deploy/ledger/prod.yaml (imports the catalog)
trusted_principals:
  - arn:aws:iam::111111111111:role/break-glass
```

Both lists are in the `vars` of the `iam-role` component. What list results?

- **a) `[role/ci, role/break-glass]`, with the imported item first** <-
- b) `[role/break-glass, role/ci]`, with the stack's item first
- c) `[role/break-glass]`, because the stack's list replaces the import
- d) `[role/ci]`, because the first list is kept when lists conflict

> **Explanation:** With the `append` strategy, Atmos concatenates the lists in merge order, so the stack's item is
> appended after the imported one. Prepending is not what `append` does, replacing the list is the default `replace`
> strategy that this project changed, and no strategy keeps only the first list.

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

The `ledger-prod` stack defines `dns` and `dns-public`, and `dns-public` sets `metadata.component: dns`. Neither sets a
workspace key. Which Terraform workspace does Atmos select for `dns-public`?

- **a) `ledger-prod-dns-public`, the stack name joined with the component name** <-
- b) `ledger-prod`, the stack name, as for the `dns` component
- c) `dns-public`, the Atmos component name without the stack name
- d) `default`, because Atmos leaves workspace selection to Terraform

> **Explanation:** By default the workspace is the stack name, but a component that runs a root module under a
> different name gets the stack name joined with the component name, so that its state does not collide with `dns`.
> The plain stack name is what `dns` itself uses, the component name alone would collide across stacks, and Atmos
> does select the workspace before running Terraform.

---

### Question 27
<!-- objective: 2.6 fixture: q0147 -->

The catalog manifest `catalog/bucket/defaults.yaml` defines `locals: {org: fintech}`. The `payments-sandbox` stack
imports it and sets:

```yaml
components:
  terraform:
    bucket:
      vars:
        bucket_name: "{{ .locals.org }}-payments-sandbox"
```

What value does `atmos describe component bucket -s payments-sandbox` show for `bucket_name`?

- a) `fintech-payments-sandbox`, because locals are inherited like `vars`
- **b) `<no value>-payments-sandbox`, because locals do not cross file imports** <-
- c) An error, because the template references a local from another file
- d) `{{ .locals.org }}-payments-sandbox`, because locals are never rendered

> **Explanation:** Locals are file-scoped: they are resolved within the file that defines them and are not inherited
> by the files that import it, so the template finds no `org` local and renders `<no value>`. Locals do not merge like
> `vars`, the missing key renders an empty value rather than an error, and locals defined in the same file are rendered.

---

### Question 28
<!-- objective: 4.4 fixture: q0148 -->

Two top-level manifests, `deploy/payments/prod.yaml` and `deploy/payments/prod-extras.yaml`, both resolve to the stack
`payments-prod`. Each defines the `bucket` component with a different `retention_days`. What does
`atmos validate stacks` report?

- a) No error, and the manifest that sorts last alphabetically wins
- **b) An error that `bucket` is defined in two top-level manifests of the stack** <-
- c) A warning only, and `retention_days` is taken from `prod.yaml`
- d) An error that two manifests may never produce the same stack name

> **Explanation:** When one component in one stack is defined in more than one top-level manifest with different
> configurations, Atmos cannot decide which one to use and reports a misconfiguration. It does not pick a winner by
> file name or report only a warning, and several manifests may share a stack name as long as they do not define the
> same component differently.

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

The `dns` component needs an `owner_team` value that a CI integration reads from the describe output. It must not be
passed to Terraform as an input or exported as an environment variable. Which section should hold it?

- **a) `settings`, the open-ended section for integrations and metadata** <-
- b) `vars`, the section that every Terraform component receives as inputs
- c) `env`, the section exported to the Terraform process
- d) `providers`, the section that configures provider blocks

> **Explanation:** The `settings` section is open-ended configuration that Atmos merges and shows in the describe
> output without passing it to Terraform. Values in `vars` become input variables, values in `env` become environment
> variables of the process, and `providers` generates Terraform provider configuration.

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

A reviewer wants `atmos describe component bucket-statements -s payments-prod` to show the template text
`{{ .vars.tenant }}-{{ .vars.stage }}-statements` as written, not the rendered bucket name. Which flag does that?

- **a) `--process-templates=false`, which turns off Go template rendering** <-
- b) `--process-functions=false`, which turns off the YAML functions
- c) `--skip=template`, which skips one named YAML function
- d) `--format=raw`, which prints the manifests as they are on disk

> **Explanation:** Setting `--process-templates=false` shows the configuration before Go templates are rendered. The
> `--process-functions` flag controls YAML functions such as `!env`, `--skip` skips a YAML function by name rather than
> Go templates, and `raw` is not an output format of describe component.

---

### Question 34
<!-- objective: 6.1 fixture: q0154 -->

The `iam-role` component in the `payments-staging` stack sets:

```yaml
vars:
  allowed_cidrs: !exec echo '["10.20.0.0/16", "10.21.0.0/16"]'
```

What value does `atmos describe component iam-role -s payments-staging` show for `allowed_cidrs`?

- a) The string `["10.20.0.0/16", "10.21.0.0/16"]`, as printed by the command
- b) An error, because `!exec` only returns strings, numbers and booleans
- c) `10.20.0.0/16`, the first value in the output of the command
- **d) A list with the two CIDR blocks, decoded from the JSON the command prints** <-

> **Explanation:** When a command run by `!exec` prints a JSON-encoded list or map, Atmos decodes it into the matching
> YAML type, so the variable becomes a two-item list. The output is not kept as a raw string, complex types are
> supported through JSON, and Atmos never keeps only the first value.

---

### Question 35
<!-- objective: 2.1 fixture: q0155 -->

The catalog manifest `catalog/dns/zone.yaml` sets `zone_name: "{{ .zone }}"` in the `vars` of the `dns` component. The
`payments-prod` stack must import it with `zone` set to `payments.fintech.example`. Which import does that?

- **a)** <-
```yaml
import:
  - path: catalog/dns/zone
    context:
      zone: payments.fintech.example
```
- b)
```yaml
import:
  - path: catalog/dns/zone
    vars:
      zone: payments.fintech.example
```
- c)
```yaml
import:
  - catalog/dns/zone:
      context:
        zone: payments.fintech.example
```
- d)
```yaml
import:
  - file: catalog/dns/zone
    context:
      zone: payments.fintech.example
```

> **Explanation:** The object form of an import takes the manifest in `path` and the template variables in `context`,
> and Atmos renders the imported file with them when it processes the import. An import entry has no `vars` key,
> the manifest name is not a map key, and the field for the file is `path`, not `file`.

---

### Question 36
<!-- objective: 3.5 fixture: q0156 -->

The catalog manifest `catalog/backend/defaults.yaml` sets the backend for all Terraform components, and the
`payments-prod` stack imports it and changes one value:

```yaml
# catalog/backend/defaults.yaml
terraform:
  backend_type: s3
  backend:
    s3: {bucket: fintech-tfstate, region: us-east-1, encrypt: true}
```

```yaml
# deploy/payments/prod.yaml
terraform:
  backend:
    s3: {bucket: fintech-prod-tfstate}
```

Which backend configuration does the `bucket` component get in `payments-prod`?

- a) Only `bucket: fintech-prod-tfstate`, because the stack replaces the whole `s3` map
- b) `bucket: fintech-tfstate` with `region` and `encrypt`, because imported backends win
- c) An error, because the stack manifest does not repeat `backend_type`
- **d) `bucket: fintech-prod-tfstate` with `region` and `encrypt` from the catalog** <-

> **Explanation:** Backend configuration is deep-merged like the other sections, so the stack overrides `bucket` and
> keeps `region` and `encrypt` from the import. The `s3` map is not replaced as a whole, the importing manifest wins
> over its imports, and `backend_type` is inherited from the catalog without being repeated.

---

### Question 37
<!-- objective: 1.3 fixture: q0157 -->

`atmos.yaml` sets `stacks.name_template: "{{ .vars.tenant }}-{{ .vars.stage }}"`. The manifest
`deploy/payments/legacy.yaml` contains:

```yaml
name: payments-legacy
vars:
  tenant: payments
  stage: prod
```

Which argument selects this stack in `atmos terraform plan iam-role`?

- **a) `-s payments-legacy`, the explicit `name` in the manifest** <-
- b) `-s payments-prod`, the name rendered from `name_template`
- c) `-s deploy/payments/legacy`, the manifest path under the stacks folder
- d) `-s legacy`, the file name of the manifest without its extension

> **Explanation:** The `name` field in a stack manifest has the highest precedence, above `name_template`,
> `name_pattern` and the file path. The name template is ignored for this stack, and the manifest path and the file
> name are not used when an explicit name is set.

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

A custom command in `atmos.yaml` declares a flag named `zone` with the shorthand `z`. How does a step read the value
passed with `-z payments.fintech.example`?

- a) `{{ .Arguments.zone }}`
- b) `{{ .flags.zone }}`
- c) `$ATMOS_FLAG_ZONE`
- **d) `{{ .Flags.zone }}`** <-

> **Explanation:** Flag values are available to steps as `{{ .Flags.<name> }}`, using the long name of the flag.
> Positional arguments use `.Arguments`, Go templates are case-sensitive so a lowercase `.flags` finds nothing, and
> Atmos does not export flags as environment variables of that form.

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

A CI job runs in `/build`, and the infrastructure repository is checked out in `/build/src/fintech-infra`. Which
command lists the stacks of that repository without a `cd`?

- a) `atmos list stacks --workdir /build/src/fintech-infra`
- b) `atmos list stacks --repo-path /build/src/fintech-infra`
- **c) `atmos -C /build/src/fintech-infra list stacks`** <-
- d) `atmos --cwd /build/src/fintech-infra list stacks`

> **Explanation:** The global `--chdir` flag, `-C` for short, changes the working directory before Atmos loads its
> configuration, like running `cd` first. There are no `--workdir` or `--cwd` flags, and `--repo-path` belongs to the
> affected-components options rather than to list stacks.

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

The project's `atmos.yaml` contains:

```yaml
import:
  - configs/base.yaml   # sets logs.level: Debug
  - configs/ci.yaml     # sets logs.level: Warning
logs:
  level: Info
```

Which log level does Atmos use?

- a) `Debug`, because the first import takes precedence
- b) `Warning`, because the last import overrides the others
- **c) `Info`, because `atmos.yaml` itself overrides its imports** <-
- d) An error, because `logs.level` is set in three files

> **Explanation:** Atmos merges the imported configurations in order and then applies the settings in the main
> `atmos.yaml`, which have the highest priority. The last import would win only if `atmos.yaml` did not set the key,
> the first import has the lowest priority, and the same key in several files is merged rather than rejected.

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

The `payments-prod` stack manifest contains:

```yaml
locals:
  name_prefix: "{{ .locals.org }}-{{ .locals.unit }}"
  org: fintech
  unit: payments
components:
  terraform:
    bucket:
      vars:
        bucket_name: "{{ .locals.name_prefix }}-audit"
```

What value does `atmos describe component bucket -s payments-prod` show for `bucket_name`?

- **a) `fintech-payments-audit`** <-
- b) An error, because `name_prefix` refers to locals defined after it
- c) `<no value>-<no value>-audit`, because locals resolve from top to bottom
- d) `{{ .locals.org }}-{{ .locals.unit }}-audit`, because locals render only once

> **Explanation:** Locals in one file can refer to each other in any order, because Atmos sorts them by their
> dependencies before it resolves them. The order in the file does not cause an error or empty values, and the nested
> reference is fully resolved before the component's `vars` use it.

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
<!-- objective: 2.2 -->

With the default merge settings, a map and a list are set in an imported manifest and again in the importing manifest.
How does Atmos merge them?

- a) Both are replaced as a whole by the values in the importing manifest
- b) Maps are merged key by key, and the two lists are concatenated
- c) Both are merged, and the imported values win when keys conflict
- **d) Maps merge key by key, and the later list replaces the earlier one** <-

> **Explanation:** Atmos deep-merges maps key by key, and with the default list merge strategy, `replace`, a list from
> a later manifest replaces the earlier list. Maps are not replaced as a whole, concatenating lists needs the `append`
> strategy, and the importing manifest, not the import, wins on conflicts.

---

### Question 51
<!-- objective: 3.6 -->

A migrated `iam-role` component must keep the existing Terraform workspace `ledger-prod-legacy-iam`, which does not
follow the naming of the stack. Which setting does that?

- a) `vars.workspace: ledger-prod-legacy-iam`
- **b) `metadata.terraform_workspace: ledger-prod-legacy-iam`** <-
- c) `backend.s3.workspace_key_prefix: ledger-prod-legacy-iam`
- d) `settings.terraform.workspace: ledger-prod-legacy-iam`

> **Explanation:** The `metadata.terraform_workspace` key overrides the computed workspace name with a literal value.
> A `workspace` variable is only a Terraform input, `workspace_key_prefix` changes the folder of the state in the S3
> bucket rather than the workspace, and `settings` is data that Atmos does not use to pick the workspace.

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

The `iam-role` component needs an output of the `dns` component, whose state is stored in HCP Terraform through the
`remote` backend. Which YAML function can read that output?

- a) `!terraform.state`, because it reads every Terraform backend
- b) `!include`, pointing at the state file of the `dns` workspace
- c) `!env`, reading a `TF_OUTPUT_dns` variable that Terraform exports
- **d) `!terraform.output`, which runs Terraform itself to read the outputs** <-

> **Explanation:** The `!terraform.state` function reads state directly and supports only the `local`, `s3`, `gcs` and
> `azurerm` backends, so for the `remote` backend the outputs come from `!terraform.output`, which runs Terraform.
> The `!include` function reads files rather than remote state, and Terraform does not export outputs as environment
> variables.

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

The `payments-prod` stack defines the abstract component `bucket/defaults` and the real component `bucket-statements`.
Which command lists only `bucket/defaults`?

- **a) `atmos list components --type abstract`** <-
- b) `atmos list components --enabled=false`
- c) `atmos list stacks --type abstract`
- d) `atmos describe stacks --sections abstract`

> **Explanation:** The list components command shows real components by default, and `--type abstract` selects the
> abstract ones. The `--enabled` filter reads `metadata.enabled` rather than the component type, list stacks has no
> `--type` flag, and `--sections` of describe stacks selects component sections such as `vars`.

---

### Question 56
<!-- objective: 3.7 -->

The payments team needs a hardened machine image for its card-processing servers, built from a template and published
to its cloud account. Which Atmos component type fits this task?

- **a) Packer, which builds machine images from templates** <-
- b) Helmfile, which deploys releases to Kubernetes clusters
- c) Ansible, which runs playbooks against existing hosts
- d) Terraform, which provisions resources from root modules

> **Explanation:** Packer components build machine images such as AMIs from templates. Helmfile components deploy
> applications to Kubernetes, Ansible components configure hosts that already exist, and Terraform components provision
> infrastructure from root modules rather than building images.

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
<!-- objective: 4.5 -->

An engineer wants detailed logs for one run of `atmos describe stacks`, without editing `atmos.yaml`. Which command
does that?

- a) `atmos describe stacks --verbose --debug`
- **b) `atmos describe stacks --logs-level=Debug`** <-
- c) `atmos describe stacks --log=debug`
- d) `atmos describe stacks -v 3`

> **Explanation:** The global `--logs-level` flag sets the log level for one invocation and overrides `logs.level` in
> `atmos.yaml`. Atmos has no `--verbose`, `--debug` or `--log` flags, and no numeric verbosity flag.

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
  - name: dns flush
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
> `atmos dns flush`. A command name is a single word rather than a path with a space, and there are no `subcommands`
> or `parent` keys in the command schema.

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
