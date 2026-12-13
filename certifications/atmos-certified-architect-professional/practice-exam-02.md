# Atmos Certified Architect - Professional (ACAP-001) - Practice Exam 2 - Full Exam Simulation (65 Questions)

## Exam Information

- **Time Limit:** 150 minutes
- **Passing Score:** 750/1000
- **Question Count:** 65
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.6 -->

A platform review finds that the `prod` stack of one service resolves through five nested levels of imports. Most of
the imported files hold one or two values each and were created only so that no value is ever written twice. New
engineers cannot tell where a value comes from. What do the Atmos best practices recommend?

- a) Keep the chain, because deep import chains are the intended way to stay DRY and the merge is traceable anyway
- b) Flatten every stack into one manifest, because imports should be used for catalog defaults only
- c) Replace the small files with Go template logic in each stack, so that values are computed in place
- **d) Treat more than three import levels as a warning sign and keep brief reusable snippets in mixins** <-

> **Explanation:** The best practices call more than three levels of imports a complexity rash: overly DRY
> configuration that is hard to debug and hard for newcomers to follow, and they recommend mixins for brief reusable
> snippets instead of minimal files created only for DRYness. Deep chains are not the goal, flattening everything
> throws away catalogs and mixins, and the same guidance warns against complex logic in templates.

---

### Question 2
<!-- objective: 3.2 -->

A team wants its S3 state bucket to be managed by Terraform, but the bucket must exist before any Terraform run can
use it. Which bootstrap sequence do the Atmos docs describe for automatic backend provisioning?

- a) Apply a bucket module with local state, switch the backend to S3, then run init with `-migrate-state`
- **b) Enable `provision.backend`, run `atmos terraform plan` so the bucket is created, then import it with an `import` block** <-
- c) Run `atmos terraform backend create`, then disable `provision.backend` before the import, or Atmos recreates the bucket
- d) Enable `provision.backend` only on the bucket component, since the provisioner skips components that declare a bucket

> **Explanation:** With provisioning enabled, the first `atmos terraform plan` creates the bucket, and the team then
> imports it into a Terraform module with an `import` block, so the local-state, switch-backend and import dance is no
> longer needed. The automatic provisioner skips a bucket that already exists, so the flag can stay enabled after the
> import. Provisioning is set for the components whose backend must exist, not for a component that declares a bucket.

---

### Question 3
<!-- objective: 4.3 fixture: q0068 -->

The `app` component declares its dependencies the same way in the `dev` and `prod` stacks. In `dev`, the
`observability` component exists but sets `metadata.enabled: false`; in `prod` it is enabled.

```yaml
app:
  dependencies:
    components:
      - name: network
      - name: observability
        required: false
```

What does `atmos list dependencies app -s dev --direction forward` show?

- a) An error, because a dependency target in the same stack is disabled
- b) Edges to `network` and to `observability`, the second one marked `[optional]`
- c) No edges at all, because one target of the list cannot be resolved
- **d) One edge, to `network`, and no error** <-

> **Explanation:** An entry with `required: false` becomes an edge only when its target exists, is enabled and is not
> abstract. In `dev` the target is disabled, so only that optional edge is dropped, the `network` edge stays, and
> nothing fails. The `[optional]` marker appears in `prod`, where the target is enabled, and a missing optional target
> never removes the other edges.

---

### Question 4
<!-- objective: 2.4 -->

A stack imports a monitoring mixin only when a condition is true. One proposal uses
`when: !cel env.FEATURE_MONITORING == "true"`, another uses a native stack label checked into the stack manifest.
Why do the docs prefer the label for this choice?

- **a) An environment flag changes the desired configuration per run, so it must match across local runs, CI, plan and apply** <-
- b) Environment variables are not available to import conditions, so the `env` form is always skipped
- c) A condition that reads an environment variable fails the whole stack when the variable is unset
- d) Labels are evaluated after component selection, so they can also filter by component name

> **Explanation:** Environment flags work in import conditions, but changing one changes the desired configuration, so
> its value has to be kept identical between local and CI runs and between plan and apply. A checked-in label makes the
> choice reproducible with the configuration. A condition that cannot be evaluated does not match and the import is
> skipped rather than failing, and import conditions run before component selection.

---

### Question 5
<!-- objective: 7.1 -->

A company moves an existing, already-applied Terraform root module under Atmos. It uses an S3 backend declared in its
own `backend.tf` and a named workspace. Which THREE steps do the brownfield docs call for before Atmos runs it in
production? (Select THREE)

- a) Move the root module into `components/terraform`, because Atmos finds components only there
- **b) Keep the existing backend type, state location and workspace, using `metadata.terraform_workspace` if needed** <-
- c) Run `atmos terraform migrate` to copy the state into the workspace that Atmos computes
- **d) Set `components.terraform.auto_generate_backend_file: false`, since the module declares its own backend** <-
- **e) Compare the plan that Atmos produces with the existing Terraform plan before switching** <-
- f) Split the root module into smaller components first, because Atmos needs one resource group per component

> **Explanation:** Adoption keeps the existing backend, state location and workspace, turns off the generated backend
> file when the module already declares a backend, and checks the Atmos plan against the current plan before
> switching. `components.terraform.base_path` can point at the existing folder, so moving the code is optional, no
> state migration is required, and decomposition is a separate improvement with its own migration plan.

---

### Question 6
<!-- objective: 6.4 -->

Many consumer components in several accounts need the ID of a shared transit gateway. The security team does not want
the consumers to read the producer's Terraform state backend. How do the access needs of `!terraform.state` and
`!store` differ?

- **a) `!terraform.state` needs read access to the state backend of the producer; `!store` needs only the store, which can use its own read role** <-
- b) Both need the producer's state backend, because `!store` reads the backend whenever the store key is missing
- c) `!store` needs write access to the store at read time, while `!terraform.state` needs no backend access at all
- d) Neither needs extra access, because Atmos reads both through the identity that applied the producer component

> **Explanation:** `!terraform.state` reads the state file, so the caller needs read access to the backend of every
> referenced component, ideally through a read-only `remote_state_backend` role. `!store` reads only the store, and a
> store can carry its own `read_role_arn` or identity. A missing store key is an error, not a fallback to state, reading
> needs no write access, and the producer's identity is not reused.

---

### Question 7
<!-- objective: 5.2 fixture: q0072 -->

A vendor manifest declares two local sources, `vpc-dev` (version `1.0.0`) and `vpc-prod` (version `2.0.0`), in that
order. Both list the same target, `components/terraform/vpc`. After `atmos vendor pull`, `atmos vendor verify`
reports drift for `vpc-dev`, and every later pull fetches both again. What is the cause and the fix?

- a) The lock file keeps one entry per target path; run `vendor pull --refresh-lock` once to rebuild it
- **b) The later source overwrites files of the earlier one; give each version or channel its own target path** <-
- c) The verify step compares with the remote tag; pin both sources to one version so the checksums agree
- d) Atmos merges both sources by file name; exclude the shared files from one of the two sources

> **Explanation:** Both sources write into the same folder, so the later one overwrites the files of the earlier one.
> The lock still records the checksums of `vpc-dev`, so verify reports drift for it and every pull re-fetches both. The
> fix is a distinct target path per version or channel. The lock has one entry per source, verify compares local files
> with the lock rather than a remote tag, and excluding files would hide the conflict instead of removing it.

---

### Question 8
<!-- objective: 1.6 -->

Two organizations adopt Atmos. One is a 25-person startup. The other is an enterprise whose teams each own a monorepo,
and several teams use the same VPC and EKS components. How do the component best practices advise organizing the
components?

- **a) The startup keeps stacks and components in one monorepo; the enterprise keeps an upstream component repository and vendors into team monorepos** <-
- b) Both keep a separate component repository per component, so that every component can be versioned and released on its own
- c) The startup vendors every component from the public registry; the enterprise copies the shared components into each team monorepo
- d) Both put every team's stacks and components in one company-wide monorepo, so that one change reaches every team at once

> **Explanation:** For smaller companies the best practices recommend one monorepo for stacks and components, which
> keeps updates and versioning simple. Larger companies with several monorepos benefit from a central repository of
> upstream components that the team monorepos vendor from. Repository-per-component adds overhead, copying shared
> components causes drift, and a single company-wide monorepo is not the advice for many teams.

---

### Question 9
<!-- objective: 3.4 fixture: q0074 -->

An organization-level manifest that every stack imports sets the provider role. The `prod` stack sets
`account_id: "222222222222"` in its `vars`, and the `dev` stack sets `"111111111111"`.

```yaml
terraform:
  providers:
    aws:
      region: us-west-2
      assume_role:
        role_arn: "arn:aws:iam::{{ .vars.account_id }}:role/platform-deployer"
```

What `role_arn` does `atmos describe component vpc -s prod` show?

- a) The literal string with `{{ .vars.account_id }}`, because provider blocks are not templated
- b) A value with `<no value>`, because the template is rendered in the file that defines it
- c) An error, because a shared providers section cannot contain stack-specific templates
- **d) `arn:aws:iam::222222222222:role/platform-deployer`** <-

> **Explanation:** Templates in a shared `terraform.providers` section are rendered for each component in each stack,
> after the merge, so every stack gets its own account in the role ARN and no per-account provider block is needed.
> Provider sections are templated like other sections, rendering does not happen in the defining file before the
> merge, and stack-specific values in a shared section are the intended use.

---

### Question 10
<!-- objective: 4.4 fixture: q0075 -->

In stack `dev`, `app` depends on `network` and `worker` depends on `app`. In stack `prod`, `monitor` declares a
dependency on `network` with `stack: dev`. An engineer runs:

```bash
atmos list dependencies network -s dev --direction reverse --format levels
```

At which level is `monitor` listed?

- a) Level 2, because a dependent in another stack is placed one level below the same-stack dependents
- b) It is not listed, because `--stack dev` limits the output to components of that stack
- **c) Level 1, the same level as `app`** <-
- d) Level 3, after every dependent in the selected stack has been listed

> **Explanation:** The levels format lists every reachable component by its shortest graph distance from the selected
> root. `monitor` depends on `network` directly, so it is one edge away, like `app`, while `worker` is two edges away.
> Stacks do not add distance, and `--stack` selects the roots, not the reachable dependents.

---

### Question 11
<!-- objective: 2.6 fixture: q0076 -->

The Atmos component `vpc` sets `metadata.component: net/v2` and this `generate` section:

```yaml
generate:
  "context.auto.tfvars.json":
    root_module: "{{ .component }}"
    instance: "{{ .atmos_component }}"
```

Which values does the file get, and where does Atmos write it?

- a) `root_module` is `vpc` and `instance` is `vpc`, written to `components/terraform/vpc`
- **b) `root_module` is `net/v2` and `instance` is `vpc`, written to `components/terraform/net/v2`** <-
- c) `root_module` is `net/v2` and `instance` is `net/v2`, written to `components/terraform/net/v2`
- d) `root_module` is `vpc` and `instance` is `net/v2`, written to `components/terraform/vpc`

> **Explanation:** In `generate` templates `{{ .component }}` is the final Terraform component folder after inheritance,
> here `net/v2`, and `{{ .atmos_component }}` is the Atmos component name, `vpc`. Generated files go into the resolved
> component folder, not a folder named after the Atmos component, so the other combinations swap or merge the two names.

---

### Question 12
<!-- objective: 3.1 -->

A team changes the `bucket` in the S3 backend of a component that is already applied, and it wants the existing state
moved to the new bucket. The project uses the default `init` settings. What should the team expect?

- a) Atmos detects the backend change and adds `-migrate-state` to its automatic init, so the state moves on the next plan
- b) Atmos refuses to run any command until `init.reconfigure` is set to `always` for the changed component
- **c) The automatic init adds only `-reconfigure`, so the team must run `atmos terraform init <component> -s <stack> -migrate-state` itself** <-
- d) Atmos copies the state on the next `atmos terraform apply`, because apply always runs a full init with migration

> **Explanation:** With `init.reconfigure: auto`, Atmos adds `-reconfigure` when the backend configuration changed, but it
> never adds `-migrate-state`, so a backend change that needs a state migration must be run explicitly. Atmos does not
> migrate on plan or apply and does not block commands until the setting changes.

---

### Question 13
<!-- objective: 1.3 -->

A platform team plans to change `stacks.name_template` from `{{ .vars.stage }}` to
`{{ .vars.tenant }}-{{ .vars.stage }}`. Which consequence must it plan for?

- a) The S3 state bucket names change, because Atmos builds the bucket name from the stack name
- b) The Terraform component folders move, because component paths are derived from stack names
- **c) Every `-s` argument, `dependencies.components[].stack` reference and default workspace name changes** <-
- d) Every vendor manifest must be regenerated, because vendor targets are keyed by stack name

> **Explanation:** The stack name is what users pass with `-s`, what `atmos list stacks` shows, what
> `dependencies.components[].stack` refers to, the key of `atmos describe stacks` output and the source of default
> Terraform workspace names, so all of them change. Bucket names come from the backend configuration, component folders
> from `components.terraform.base_path`, and vendor targets from the vendor manifest.

---

### Question 14
<!-- objective: 7.4 -->

One engineer wants a quick view of which Atmos functions take the most time in a single `describe stacks` run, with no
extra tools. Another wants memory and goroutine profiles saved to files to compare two releases. Which tools fit?

- a) pprof profiling for the first, because it is lighter; the heatmap for the second, because it saves files
- **b) The `--heatmap` flag for the first; pprof profiling for the second** <-
- c) The heatmap for both, because it records CPU, memory and goroutine profiles
- d) pprof profiling for both, because the heatmap reports only the total run time of the command

> **Explanation:** The performance heatmap is enabled with one flag, has minimal overhead and shows function-level timing
> in memory for the life of the command. pprof profiling gives line-level CPU, memory, goroutine and blocking profiles
> in persistent files that can be compared across runs. The heatmap tracks function timing only and keeps no files, and
> pprof has the higher overhead.

---

### Question 15
<!-- objective: 6.1 fixture: q0080 -->

`atmos.yaml` defines the identities `org-reader`, `plat-deployer` and `dns-admin`. The `prod` stack manifest contains:

```yaml
auth:
  identities:
    org-reader: {default: true}
terraform:
  auth:
    identities:
      plat-deployer: {default: true}
components:
  terraform:
    vpc: {}
    dns:
      auth:
        identities:
          dns-admin: {default: true}
```

Which TWO statements are true? (Select TWO)

- a) `vpc` uses `org-reader`, because the top-level `auth` section is applied last
- **b) `vpc` uses `plat-deployer` as its default identity** <-
- c) `dns` uses `plat-deployer`, because the component-type section outranks a component
- d) `dns` fails without a terminal, because three identities in its merged `auth` are defaults
- **e) `dns` uses `dns-admin` as its default identity** <-

> **Explanation:** The most specific default wins: a component-level default beats a component-type default, which beats
> a top-level stack default, and the others are set to `default: false`, so exactly one survives. `vpc` has no default
> of its own and gets the `terraform:` default, and `dns` keeps its own. Only two defaults at the same level conflict.

---

### Question 16
<!-- objective: 5.1 -->

A company runs a trunk-based workflow for application code. Its infrastructure team proposes long-lived `dev`,
`staging` and `prod` branches as release channels for components. When do the version-management docs recommend this
Git Flow pattern?

- a) Always at scale, because promotion PRs between branches give earlier visibility of impact than trunk-based changes
- b) Whenever environments must stay on one version, because merging branches keeps them converged
- c) Together with trunk-based deployment, deploying directly from each branch without vendoring
- **d) When environments must stay on different versions for long periods, or the organization already practices Git Flow** <-

> **Explanation:** Git Flow fits prolonged, intended divergence between environments or an organization that already
> works that way. Its documented costs include delayed visibility, because impact on other environments appears only in
> promotion PRs, and larger batched releases. Mixing trunk-based and Git Flow and deploying straight from branches
> without vendoring each channel to its own path are listed anti-patterns.

---

### Question 17
<!-- objective: 2.5 fixture: q0082 -->

A stack manifest defines locals at two levels:

```yaml
locals:
  team: platform
components:
  terraform:
    vpc:
      locals:
        cidr: 10.8.0.0/16
      vars:
        cidr_block: "{{ .locals.cidr }}"
    eks:
      vars:
        vpc_cidr: "{{ .locals.cidr }}"
        owner: "{{ .locals.team }}"
```

What does `atmos describe component eks -s dev` show for `vpc_cidr` and `owner`?

- **a) `<no value>` and `platform`** <-
- b) `10.8.0.0/16` and `platform`
- c) An error: `map has no entry for key "cidr"`
- d) An empty string and `platform`

> **Explanation:** A component-level `locals` block is private to its component, so `eks` cannot see `cidr` and the
> template renders `<no value>` without an error. File-level locals are shared by every component in the file, so
> `owner` gets `platform`. Locals of one component do not reach a sibling, and the missing key is neither an error
> nor an empty string here.

---

### Question 18
<!-- objective: 4.2 -->

A team adds a store hook that writes VPC outputs to SSM on `after.terraform.apply`. Forty VPCs were applied months
ago, before the hook existed, and consumers that read them with `!store` fail. The team must not run `apply` again.
How can it fill the store?

- a) Replace the consumers' `!store` with `!terraform.state`, since a store hook cannot write keys for existing resources
- b) Add `backfill: true` to the store in `atmos.yaml`, so that Atmos copies the outputs on the next command it runs
- **c) Scope the hook to `after.terraform.output` as well and run `atmos terraform output` for each VPC** <-
- d) Run `atmos terraform apply -refresh-only`, because only an apply event can trigger store hooks

> **Explanation:** A store hook scoped to `after.terraform.output` reads the current state when `atmos terraform output`
> runs and writes the selected outputs, so already-deployed components can be backfilled without an apply. Store hooks
> work for existing resources, there is no `backfill` option on a store, and apply is not the only event that runs
> store hooks.

---

### Question 19
<!-- objective: 3.1 -->

A stack contains native Atmos components and components supplied by a Terragrunt unit. CI runs
`atmos terraform generate backends`, and an engineer runs `atmos terraform generate backend` for one Terragrunt-backed
component. What happens to the Terragrunt-backed components?

- a) Atmos writes `backend.tf.json` for them too, so the unit and Atmos share one backend file
- b) Both commands fail, because a stack cannot mix native components with Terragrunt units
- c) Atmos writes the backend file and deletes the backend block of the unit to avoid a conflict
- **d) Nothing is written for them: the single command warns and the plural command skips them** <-

> **Explanation:** A component supplied by a configuration provider such as a Terragrunt unit owns its backend, and the
> unit writes its own backend file when it runs. For such a component `generate backend` writes nothing and prints a
> warning, and `generate backends` skips it, so the working directory never gets a second, conflicting backend. Mixing
> the two kinds in one stack is supported, and Atmos does not edit the unit's files.

---

### Question 20
<!-- objective: 1.1 fixture: q0085 -->

The region mixin `mixins/region/us-east-2` imports `catalog/vpc/defaults`. An engineer adds one line to it:

```yaml
import:
  - catalog/vpc/defaults
  - catalog/waf/defaults
vars:
  region: us-east-2
  environment: ue2
```

The stacks `ue2-dev` and `ue2-prod` import this mixin, and `uw2-prod` imports the `us-west-2` mixin. None of the stack
files mention `waf`. Where does the `waf` component now exist?

- a) Nowhere, because a component is deployed only in stacks whose own manifest lists it
- b) Only in `ue2-dev`, because a new component is added to the first stack that imports the mixin
- **c) In `ue2-dev` and `ue2-prod`** <-
- d) In all three stacks, because mixins are merged into every stack of the organization

> **Explanation:** Imports are transitive, so every stack that imports the region mixin also receives the components of
> the catalog files that the mixin imports, even though the stack never names them. Adding a catalog import to a region
> mixin therefore deploys that component in every stack of the region, a wide blast radius. Stacks that import another
> region's mixin are not affected, and no stack is singled out by import order.

---

### Question 21
<!-- objective: 7.2 -->

A project pins `edition: "2026-06"` in `atmos.yaml` and upgrades the Atmos binary to the current release. Which TWO
statements are true? (Select TWO)

- a) The binary behaves like the release that was current in June 2026 in every respect
- **b) A feature introduced after the pinned date still works, with its initial defaults** <-
- **c) Only journaled default changes and recorded behavior transitions are rolled back** <-
- d) Features added after the pinned date stay disabled until the pin is raised
- e) Values set explicitly in `atmos.yaml` are ignored when they differ from the pinned defaults

> **Explanation:** A pin keeps the pre-change values of defaults that changed after the anchor and the old side of
> recorded behavior transitions. New features are not journaled changes, so they still work with their initial defaults,
> and a pin does not restore arbitrary old behavior. Explicit configuration always wins over both pinned and latest
> defaults.

---

### Question 22
<!-- objective: 3.4 -->

A developer is testing a locally built Terraform provider with the `mycomponent` component. Where do the docs put the
`dev_overrides` configuration?

- a) Under `terraform.providers` in the stack, so that Atmos writes it into `providers_override.tf.json`
- b) In a `provider_installation` block in a committed `providers.tf` file in the component folder
- **c) In an uncommitted `.terraformrc` in the component folder, with `TF_CLI_CONFIG_FILE: .terraformrc` in the component `env`** <-
- d) In a `.terraformrc` at the repository root, because Atmos runs Terraform from the project base path

> **Explanation:** `dev_overrides` is a Terraform CLI setting, so it must be in a CLI configuration file and cannot go in
> the stack `providers` section or in a `.tf` file. The docs keep the file uncommitted in the component folder and point
> `TF_CLI_CONFIG_FILE` at it, and the relative path works because Atmos runs Terraform from the component directory, not
> from the repository root.

---

### Question 23
<!-- objective: 1.3 -->

A team wants to rename every `_defaults.yaml` file in its stack tree to `base.yaml`. What does the change require?

- **a) Updating `stacks.excluded_paths` to the new file name, since Atmos has no built-in handling of `_defaults.yaml`** <-
- b) Nothing, because Atmos excludes any file named `defaults` or `base` from stack discovery by itself
- c) Setting `stacks.defaults_file: base.yaml`, because Atmos merges that file into sibling stacks implicitly
- d) Keeping the old name, because Atmos sorts `_defaults.yaml` first and merges it before the other imports

> **Explanation:** `_defaults.yaml` is a naming convention: the underscore sorts first and stands out, but Atmos treats the
> file like any other manifest. A team can use `base.yaml` or `common.yaml` as long as `excluded_paths` matches the new
> pattern, the choice is applied consistently and it is documented. There is no `defaults_file` setting, no automatic
> exclusion and no implicit merge of such files.

---

### Question 24
<!-- objective: 2.1 fixture: q0089 -->

A platform team wants to set stack-wide `metadata` defaults at the root of each `_defaults.yaml` manifest. Which THREE
fields pass `atmos validate stacks` there? (Select THREE)

- **a) `labels`** <-
- **b) `locked`** <-
- c) `inherits`
- d) `component`
- **e) `terraform_workspace_template`** <-
- f) `terraform_workspace`

> **Explanation:** Root-level `metadata` accepts only data bags and simple gates: `labels`, `tags`, `custom`, `enabled`,
> `locked`, `terraform_workspace_pattern` and `terraform_workspace_template`, deep-merged into every component. The
> component-identity fields `component`, `inherits`, `type`, `name` and `terraform_workspace` fail validation at global
> scope, because one value applied to every component would be a misconfiguration.

---

### Question 25
<!-- objective: 4.2 fixture: q0090 -->

`atmos.yaml` declares the store `app/secrets` with `kind: aws/ssm` and `secret: true`. A component reads from it:

```yaml
vars:
  db_password: !store app/secrets db password
```

What happens when an engineer runs `atmos describe component app -s dev`?

- **a) The command fails: the store is a secret store and must be read with `!secret`** <-
- b) The value is read from SSM and shown masked, because secret stores are masked in describe output
- c) The value is read from SSM and shown in cleartext, because describe output is never masked
- d) The value is shown as `(computed)` with a warning, because store errors follow `describe.error_mode`

> **Explanation:** `!store`, `!store.get` and `atmos.Store` against a store marked `secret: true` fail before anything is
> read, so ordinary store functions cannot leak secret values into describe output. Secret stores are read only with
> `!secret` and the `atmos secret` commands, which mask the values. No value is fetched or shown, masked or not.

---

### Question 26
<!-- objective: 6.2 fixture: q0091 -->

A repository adds this policy under `policy.d/`, and a component sets `image_tag: !exec echo v1.4.2`:

```yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: block-exec
spec:
  policies:
    guard:
      on: function
      action: deny
      rule: input.name == 'exec'
```

What happens when CI runs `atmos describe component app -s dev`?

- a) It succeeds, because admission policies gate only commands that change infrastructure
- **b) It fails with exit code 77, naming the rule `block-exec/guard`** <-
- c) It succeeds and shows the `!exec` text unresolved, with a warning that the function was denied
- d) It fails with exit code 1, the same code that any failed command returns

> **Explanation:** A `function` rule is checked before every YAML function runs, including during configuration loading,
> so `describe component` is blocked too. Every denial names the rule and exits with code 77, so CI can tell a policy
> denial from an ordinary failure. Only `--process-functions=false` leaves the text unresolved, because the function is
> then skipped rather than executed.

---

### Question 27
<!-- objective: 5.2 fixture: q0092 -->

The root `vendor.yaml` imports `vendor/networking/manifest.yaml`, which declares this source. The project pins
`edition: "2026-12"`.

```yaml
sources:
  - component: vpc
    source: "./src/vpc"
    version: "1.2.0"
    targets:
      - "components/terraform/vpc"
```

From which folder does `atmos vendor pull` read the source, and where does it write the files?

- a) Reads `./src/vpc` at the project root, writes `components/terraform/vpc` at the project root
- b) Reads `vendor/networking/src/vpc`, writes `vendor/networking/components/terraform/vpc`
- c) Reads `./src/vpc` at the project root, writes `vendor/networking/components/terraform/vpc`
- **d) Reads `vendor/networking/src/vpc`, writes `components/terraform/vpc` at the project root** <-

> **Explanation:** On edition 2026-12 a relative local source in an imported manifest resolves against that manifest's
> own directory, while relative targets still resolve against the common root, so splitting a manifest into imports
> never changes where components land. Reading the source from the project root is the behavior of pins before
> 2026-12-04, and targets never move with the imported manifest.

---

### Question 28
<!-- objective: 3.6 -->

A pipeline runs `atmos terraform plan` with a read-only `planner` IAM role in the provider `assume_role`, stores the
planfile, and later applies it with a separate `applier` role. The apply fails. What do the planfile docs say about
this design?

- a) Planfiles are tied to the Terraform version only, so the failure must come from a version change between jobs
- b) Apply always re-reads credentials from the stack, so the error comes from the state lock held by the plan job
- c) The apply job must pass `-refresh=false`, which lets Terraform ignore the role recorded in the planfile
- **d) The planfile embeds the provider role from plan time; use one role for both or re-plan with the apply role** <-

> **Explanation:** A planfile records the provider configuration of the plan run, including the `assume_role` role, so
> applying it with a different role fails. The fix is one role for plan and apply, or a new plan made with the apply
> role. The failure is not a version or state-lock problem, and no apply flag makes Terraform ignore the recorded
> role.

---

### Question 29
<!-- objective: 1.1 -->

A catalog needs two kinds of mixins: region defaults (region name, availability zones, environment code) shared by
every component, and a `multi-az` feature flag that applies only to the `vpc` component. Where do the mixins docs put
them?

- a) Both in `stacks/mixins/`, because mixins are applied automatically to every component in a stack
- b) Both in `stacks/catalog/vpc/mixins/`, because every mixin belongs to the component that uses it first
- c) Region defaults in `stacks/catalog/region/`, and the `multi-az` flag as an archetype in `stacks/mixins/`
- **d) Region defaults in `stacks/mixins/region/`, and the `multi-az` flag in `stacks/catalog/vpc/mixins/`** <-

> **Explanation:** Mixins that hold settings shared by many components, such as region, stage or tenant, live in
> `stacks/mixins/`, and component-specific feature flags and versions live in `stacks/catalog/<component>/mixins/`.
> Mixins are never applied automatically, shared settings do not belong to one component's folder, and archetypes
> are component variants kept in the catalog, not in `stacks/mixins/`.

---

### Question 30
<!-- objective: 2.2 -->

Stack `dev` defines the abstract component `vpc/defaults` and the real component `vpc` that inherits from it. Which
command reports `vpc/defaults` itself?

- a) `atmos describe affected`, after a change to the file that defines `vpc/defaults`
- b) `atmos terraform backend list --stack dev`, because abstract components carry a backend section
- **c) `atmos describe component vpc/defaults -s dev`** <-
- d) `atmos auth validate --stack dev`, which checks the identity of every component in the stack

> **Explanation:** `describe component` still resolves an abstract component, which helps when debugging a base. Abstract
> components are blueprints that are never provisioned, so `describe affected` leaves them out (only `vpc` is reported
> for that change), `terraform backend list` omits them, and `auth validate --stack` excludes them from its checks.

---

### Question 31
<!-- objective: 4.4 -->

After the `vpc` component is applied in `plat-ue2-dev`, a CI job runs `atmos describe dependents vpc` to find what to
apply next, and it fails with `required flag(s) "stack" not set`. What is the right design for this step?

- a) Drop the flag and use `atmos describe dependents vpc --all`, which returns every dependent of `vpc` in every stack
- **b) Pass `-s plat-ue2-dev`, apply or trigger each returned stack and component in turn, and use `--file` to save the list** <-
- c) Replace the command with `atmos list dependencies vpc`, because `describe dependents` is meant for local use only
- d) Pass `--stack` with a glob such as `plat-*`, so that one call returns the dependents of `vpc` across all stages

> **Explanation:** A dependent is a component instance in a stack, so `describe dependents` needs `--stack` and returns
> the components that depend on that instance. CI then applies each returned stack and component, or triggers its
> Atlantis project, and `--file` writes the result for later jobs. The command has no `--all` flag, it is meant for
> CI, and its `--stack` names one stack.

---

### Question 32
<!-- objective: 7.1 -->

An organization runs one Terraform root module per service with workspaces `dev`, `staging` and `prod` in one S3
bucket. It is moving to Atmos and asks whether it must give each environment its own backend first. What do the
migration docs recommend?

- **a) Keep the workspace-backed state and move one component at a time; separate backends are optional** <-
- b) Move every workspace to its own backend first, because Atmos cannot select an existing workspace
- c) Migrate all components in one change, because mixed workspace and Atmos layouts corrupt the state
- d) Copy every workspace into a new bucket per stack, because Atmos keys state by stack name alone

> **Explanation:** Atmos can keep using the existing workspace-backed state, so the recommended path is an incremental
> migration, one component at a time. Moving state to separate backends is optional, not required or recommended by
> default, and needs careful planning to avoid losing state. Atmos can select existing workspaces, so neither a big-bang
> migration nor a new bucket per stack is needed.

---

### Question 33
<!-- objective: 1.2 -->

A company adopts the Organizational Hierarchy pattern for its AWS organization. Which THREE mappings of context
variables match the pattern? (Select THREE)

- a) `environment` is the AWS account, such as `prod`
- b) `tenant` is the AWS region, such as `us-east-2`
- **c) `namespace` is the organization, such as `acme`** <-
- **d) `tenant` is an organizational unit, department or team, such as `plat`** <-
- e) `stage` is the organization, such as `acme`
- **f) `stage` is the account or deployment stage, such as `staging`** <-

> **Explanation:** In the Organizational Hierarchy pattern `namespace` names the organization, `tenant` an OU,
> department or team, and `stage` an account or deployment stage, which usually maps to one AWS account. The account
> is not `environment`, the region is not `tenant`, and the organization is not `stage`.

---

### Question 34
<!-- objective: 3.6 -->

A CI job runs `atmos terraform plan vpc -s dev -out=plans/vpc.tfplan` and then uploads `plans/vpc.tfplan` from the
repository root as an artifact. The upload finds no file. What explains it?

- a) Atmos ignores `-out` and always writes `dev-vpc.planfile`, so the custom name is never created
- b) The relative path resolves against the base path in `atmos.yaml`, so the file is under that folder
- **c) The relative path resolves against the component directory, and Atmos then writes no default planfile** <-
- d) A custom planfile is written to a temporary folder and deleted after the plan unless `--keep-planfile` is set

> **Explanation:** A relative `-out` path resolves against the component directory, where Atmos runs Terraform, so the
> file is `components/terraform/vpc/plans/vpc.tfplan`, and with a custom `-out` Atmos writes no planfile of its own. CI
> should collect it from the component folder and apply it with `--planfile` or `--from-plan=<path>`. The flag is not
> ignored, the path is not resolved against the base path, and the file is not deleted.

---

### Question 35
<!-- objective: 2.1 fixture: q0100 -->

A catalog defines two abstract bases. The `prod` stack adds a component that inherits from both:

```yaml
rds/defaults:
  metadata: {type: abstract, component: rds/v1}
  vars: {engine: postgres}
rds/encrypted:
  metadata: {type: abstract, component: rds/v2}
  vars: {storage_encrypted: true}
orders-db:
  metadata:
    inherits: [rds/defaults, rds/encrypted]
```

The author of `rds/encrypted` meant it as a trait that only turns on encryption. Which Terraform root module does
`orders-db` use?

- a) `rds/v1`, because the first base in `metadata.inherits` decides the root module
- b) `orders-db`, because `metadata.component` is never inherited from a base
- **c) `rds/v2`, because metadata is inherited like vars and the later base wins** <-
- d) None, because Atmos rejects two bases that set different `metadata.component` values

> **Explanation:** Every `metadata` field except `inherits` and `type` is inherited, and bases are merged in list order,
> so the later `rds/encrypted` sets `metadata.component: rds/v2` and moves `orders-db` to that folder. A trait base that
> sets `metadata.component` therefore changes the root module silently. The first base does not win, the field is
> inherited, and two bases that set it are not an error.

---

### Question 36
<!-- objective: 4.1 -->

A component reads other components' outputs with the Cloud Posse `remote-state` module. It works on laptops, but in
CI Terraform fails because the module's provider cannot find `atmos.yaml`. What should the CI job do?

- a) Set `TF_CLI_CONFIG_FILE` to the path of `atmos.yaml`, since the provider reads the Terraform CLI configuration
- b) Nothing in CI, because the provider walks up from the component folder to the Git root to find `atmos.yaml`
- c) Pass the global `--chdir` flag with the repository root, so that the provider process runs from that folder
- **d) Set `ATMOS_CLI_CONFIG_PATH` and `ATMOS_BASE_PATH` in the environment of the job** <-

> **Explanation:** The module uses the `terraform-provider-utils` provider, which looks for `atmos.yaml` in
> `ATMOS_CLI_CONFIG_PATH`, then the current directory, then `~/.atmos` and then `/usr/local/etc/atmos`, so CI sets
> `ATMOS_CLI_CONFIG_PATH` and `ATMOS_BASE_PATH`. Terraform runs in the component folder, so the provider does not see
> the root, `TF_CLI_CONFIG_FILE` is Terraform's own CLI configuration, and the provider does not search the Git root.

---

### Question 37
<!-- objective: 6.3 -->

`atmos.yaml` sets `ci.enabled: true`, and a pull-request workflow runs `atmos describe affected` with no `--base`
flag on a shallow `actions/checkout`. The PR branch is three days old, and since then five commits that touch other
components have landed on `main`. What does Atmos report?

- **a) Only components changed by the PR, compared against its fork point with the target branch** <-
- b) The PR's components and the five commits on `main`, compared against the current tip of `origin/main`
- c) Nothing, because shallow checkouts need `fetch-depth: 0` before the base can be resolved
- d) Only the components changed by the last commit of the PR, compared against its parent commit

> **Explanation:** For an open pull request, Atmos compares against the fork point (`git merge-base HEAD
> origin/<target>`), so commits that landed on the target after the branch was created are not reported. In a shallow
> checkout it fetches the target branch on demand and falls back to `pull_request.base.sha`, so `fetch-depth: 0` is not
> needed. Comparing with an earlier commit is the strategy for push events (the previous HEAD from the event's `before`
> SHA), not for pull requests.

---

### Question 38
<!-- objective: 3.6 -->

The Atmos component `infra/eks` has no `metadata.component`. An engineer runs `atmos terraform plan infra/eks -s dev`
without `-out`. Where does Atmos save the planfile?

- a) `components/terraform/infra/eks/dev-eks.planfile`
- b) `components/terraform/infra/eks/infra-eks-dev.planfile`
- c) `infra/eks/dev.planfile`, relative to the repository root
- **d) `components/terraform/infra/eks/dev-infra-eks.planfile`** <-

> **Explanation:** The default planfile is `<stack>-<component>.planfile` in the component working directory, and when the
> component sits in a subfolder the folder prefix is added with slashes turned into dashes, giving `dev-infra-eks`. The
> prefix is not dropped, the stack name comes first, and the file is not written relative to the repository root.

---

### Question 39
<!-- objective: 1.2 -->

A team uses the Layered Stack Configuration pattern, with network, data and compute layers imported into each stack.
The compute layer needs the network layer to exist first. How do the docs say this order is ensured?

- a) Atmos applies the layers in the order the stack imports them, so network must come first in `import`
- b) Atmos infers the order from the layer folder names, so the folders must be numbered by deployment order
- c) Atmos applies all components of one layer before any component of the next layer in `deploy --all`
- **d) Importing layers does not order deployment; document or enforce the order in the deployment process** <-

> **Explanation:** Layers carry implicit dependencies, but the import order only decides how configuration is merged. The
> docs tell teams to document or enforce the deployment order, for example by applying network components first or by
> declaring dependencies. Atmos does not read deployment order from import order, folder names or layer membership.

---

### Question 40
<!-- objective: 5.3 -->

A reviewer wants to see what changed in the upstream Git repository of the vendored `vpc` component between the
pinned version and the latest tag, without cloning it by hand. Which command shows this?

- a) `atmos vendor verify --component vpc`
- **b) `atmos vendor diff --component vpc`** <-
- c) `atmos vendor update --component vpc --check`
- d) `atmos vendor pull --component vpc --dry-run`

> **Explanation:** `vendor diff` compares two refs of a Git-backed component through a temporary clone, with `--from`
> defaulting to the pinned version and `--to` to the latest tag. The documented GitOps flow is `vendor update --check`
> to find updates, `vendor diff` to review them, then a commit of the new pins. `vendor verify` checks local files
> against the lock, `update --check` lists available versions, and a dry-run pull shows no file changes.

---

### Question 41
<!-- objective: 7.3 -->

A component sets `metadata.terraform_workspace_pattern: '{stage}-{component}'`. What does `atmos doctor --fix` do with
it?

- a) Deletes the field, because the default workspace for this component already resolves to the same name
- b) Rewrites it to `'{{ .stage }}-{{ .component }}'` and asks the team to migrate the workspace state
- c) Leaves it unchanged, because `_pattern` fields remain the recommended form for workspace names
- **d) Replaces it with a `_template` field, only when every resolved name stays identical** <-

> **Explanation:** The naming repair turns `_pattern` fields into `_template` fields, here
> `terraform_workspace_template: '{{ .vars.stage }}-{{ .atmos_component }}'`, and Doctor applies it automatically only
> when the resolved stack, workspace and cluster names are the same before and after. It does not delete the field,
> does not use top-level `.stage`, and recommends the template form over patterns.

---

### Question 42
<!-- objective: 4.3 fixture: q0107 -->

In stack `dev`, the `app` component reads `vpc_id: !terraform.state vpc vpc_id` and declares no `dependencies`. What
does `atmos describe dependents vpc -s dev` return?

- a) `app`, because a `!terraform.state` lookup registers a dependency on the component it reads
- **b) An empty list** <-
- c) `app`, marked optional, because lookups create optional dependency edges
- d) An error, because `vpc` has no state from which Atmos can resolve the lookup

> **Explanation:** A `!terraform.state` or `!terraform.output` lookup reads a value but creates no dependency edge, so
> `vpc` has no dependents and `app` has no ordering in `list dependencies`. Deployment order must be declared separately
> in `dependencies.components`. Optional edges come only from `required: false` entries, and the command does not
> fail because of the lookup.

---

### Question 43
<!-- objective: 2.2 -->

A team wants derived components to reuse the Terraform resources of a base component and add a few resources on top,
the way a subclass extends a class. What do the inheritance docs say about this?

- **a) Inheritance exists only in stack configuration; reuse below it comes from reusable root modules** <-
- b) `metadata.inherits` also merges the `.tf` files of the base component folder into the derived one
- c) Listing two folders in `metadata.component` makes Terraform load the resources of both folders
- d) A `generate` section on the base component copies its HCL into every derived component folder

> **Explanation:** Atmos implements inheritance only for stack configuration; it knows nothing about the HCL and does not
> make Terraform code inherit. Reuse below the stack layer comes from reusable root modules, with several component
> instances pointing at one module. `metadata.inherits` merges configuration only, `metadata.component` names one
> folder, and `generate` does not copy a base's HCL.

---

### Question 44
<!-- objective: 1.2 -->

A team keeps an ECS service and its Terraform in one application repository. It deploys to one cloud, one region
and one account per environment; only the SDLC stage changes. A platform engineer suggests copying the company's
`orgs/<namespace>/<tenant>/<account>/<region>` tree into the repository. What do the docs recommend?

- **a) Flat `dev`, `staging` and `prod` stack files, with network, identity and DNS kept in core repositories** <-
- b) The full organizational tree, because every repository must use the same stack hierarchy as the core repositories
- c) One stack file per region, because the Multi-Region pattern is the default for application repositories
- d) A single stack file with every stage as an inline component, because the repository has only one service

> **Explanation:** The Application SDLC Environments pattern fits an application repository that co-locates its
> infrastructure and varies only by SDLC stage, so it keeps one flat file per stage. Foundational networking, identity
> and DNS stay in separate core repositories that use Multi-Cloud or Organizational Hierarchy. Atmos imposes no shared
> hierarchy across repositories, and neither a per-region layout nor stages as components fits this case.

---

### Question 45
<!-- objective: 3.2 -->

A platform team enables `provision.backend.enabled: true` for every component. Which TWO backend types can the
provisioner create when they do not exist yet? (Select TWO)

- **a) `s3`, for which it creates the bucket** <-
- b) `remote`, for which it creates the HCP Terraform workspace
- c) `http`, for which it registers the state endpoint
- **d) `azurerm`, for which it creates the resource group, storage account and container** <-
- e) `local`, for which it creates the state folder in the component directory

> **Explanation:** `provision.backend` has creators for S3 (the bucket) and `azurerm` (the resource group, storage account
> and container). For any other backend type automatic provisioning is skipped, and a manual
> `atmos terraform backend create` reports that it is not implemented. Remote, HTTP and local backends are not
> provisioned.

---

### Question 46
<!-- objective: 6.3 fixture: q0111 -->

A CI workflow builds a job matrix from `describe affected`. When a component changes, each of its dependents must run as
its own matrix job. Which command fits?

- a) `atmos describe affected --flatten --format=matrix`
- **b) `atmos describe affected --include-dependents --flatten --format=matrix`** <-
- c) `atmos describe affected --include-dependents --format=matrix`
- d) `atmos describe affected --include-dependents --flatten --format=matrix --upload`

> **Explanation:** `--flatten` lifts each dependent into the top-level list as `affected: dependent`, so dependents become
> separate matrix entries, and it requires `--include-dependents`. Without `--flatten` the dependents stay nested under
> their parent, without `--include-dependents` the command fails, and `--flatten` cannot be combined with `--upload`.

---

### Question 47
<!-- objective: 3.5 -->

A catalog renames the Atmos component `vpc` to `vpc1` (with `metadata.component: vpc`), and the workspace changes from
`plat-ue2-dev` to `plat-ue2-dev-vpc1`. The catalog is imported by twelve root stacks. Which approach does the
component migration tutorial recommend?

- a) Override `metadata.terraform_workspace` back to the old name in the catalog, so no state has to move
- b) Keep the old name as an abstract alias, so Terraform resolves both names to the same workspace
- **c) Migrate the state into the new workspace, so the catalog can be imported without extra overrides** <-
- d) Delete the old workspace after the rename, because Atmos recreates the resources from the stack configuration

> **Explanation:** The tutorial recommends migrating the state into the new workspace, for example with a state pull
> from the old workspace and a push into the new one, so the catalog keeps working without overrides. Overriding the
> workspace name is faster but must be repeated in every root stack that imports the catalog. An abstract alias does
> not select a workspace, and deleting the old workspace would abandon the existing state.

---

### Question 48
<!-- objective: 1.4 -->

The `rds/primary` component gets its defaults from `catalog/rds/primary/defaults.yaml` and its engine version from
`catalog/rds/primary/mixins/postgres-16.yaml`. A stack imports both files, and the two parts are deep-merged in import
order into this one component. Which design pattern is this?

- a) Multiple Inheritance, because two manifests contribute to the final configuration
- **b) Partial Component Configuration** <-
- c) Abstract Component, because the defaults file holds a blueprint for real components
- d) Component Overrides, because the second file changes values set by the first

> **Explanation:** Partial Component Configuration splits the configuration of one Atmos component across several
> manifests that are deep-merged in import order, like partial classes in C#. Inheritance involves several Atmos
> components in a chain, an abstract component is a separate blueprint component, and overrides change components
> through the `overrides` section.

---

### Question 49
<!-- objective: 2.3 fixture: q0114 -->

A team file sets `terraform.overrides` for the components it owns. Which key inside `terraform.overrides` makes
`atmos validate stacks` fail?

- a) `vars`
- b) `providers`
- c) `generate`
- **d) `backend`** <-

> **Explanation:** `terraform.overrides` accepts `vars`, `env`, `settings`, `providers`, `hooks`, `command` and `generate`.
> A `backend` key there is rejected as an additional property, and so are `backend_type`, `metadata` and `locals`.
> Backends are set in the `backend` sections of the stack or component instead.

---

### Question 50
<!-- objective: 4.1 fixture: q0115 -->

The `vpc` component in stack `dev` has never been applied. The `app` component reads:

```yaml
vars:
  vpc_id: !terraform.state vpc vpc_id
  subnet_id: !terraform.state vpc '.subnet_id // "subnet-pending"'
```

The project pins `edition: "2026-12"`. What does `atmos describe component app -s dev` show?

- a) Nothing: it fails with `terraform state not provisioned for component vpc in stack dev`
- **b) `vpc_id` as `(computed)` with a warning, and `subnet_id` as `subnet-pending`** <-
- c) Both values as `(computed)`, because a `//` default is used only together with `--use-mocks`
- d) `vpc_id` as `<no value>` and `subnet_id` as `subnet-pending`, without a warning

> **Explanation:** Under edition 2026-12, `describe.error_mode` defaults to `warn`, so an unresolved function value is shown
> as `(computed)` with a warning and the command continues. A `//` default resolves the cold start in both modes. With
> `--error-mode=strict` the command fails with `terraform state not provisioned`, `//` defaults work without mocks, and
> `<no value>` is a template result, not a function result.

---

### Question 51
<!-- objective: 5.1 -->

A bank with four tightly controlled environments and auditors who require exact version tracking compares strict
version pinning with convergent versioning. Which TWO statements match the version-management docs? (Select TWO)

- a) Pinning gives strong cross-environment feedback, because each plan in dev shows the impact of newer code on prod
- b) Each pin is independent, so prod can jump straight to the newest release that dev has validated
- **c) If dev received ten releases, prod must receive the same ten in order, because skipped versions can break** <-
- d) At scale, strict pinning reduces the number of PRs that dependency update tools open
- **e) Strict pinning suits a small, curated set of environments with regulatory or audit requirements** <-

> **Explanation:** Strict pinning requires lockstep promotion: production gets every intermediate release in order, because
> batching can break hidden assumptions. The docs reserve it for small curated environment sets with audit or
> regulatory needs. Lower environments stay on old pins, which weakens feedback, versions cannot be skipped safely, and
> at scale pinning causes PR storms instead of reducing them.

---

### Question 52
<!-- objective: 7.4 -->

`atmos terraform plan app -s prod` fails in CI with an error about a missing component, but the same command works on
a laptop. Where do the debugging docs say to start?

- **a) Run `atmos describe config` in CI from the same directory, profile and environment as the failing command** <-
- b) Re-run the plan with `-- -lock=false`, because a stale lock hides the component from Atmos
- c) Run `terraform validate` in the component folder, because the error comes from Terraform
- d) Delete the `.terraform` folder on the runner, because a cached init changes component discovery

> **Explanation:** Debugging starts by inspecting the resolved CLI configuration with `atmos describe config`, run the same
> way as the failing command, to check `base_path`, component and stack paths, included and excluded paths and the
> selected profile. This separates configuration problems from errors of Terraform. A missing component points to
> configuration, not to locks, HCL validation or an init cache.

---

### Question 53
<!-- objective: 1.5 -->

A platform team creates an IAM role for each application in one EKS account and region. New applications arrive every
week, each role has different settings, and existing roles must never change or be destroyed. Which pattern do the
docs recommend?

- a) Multiple component instances, one hand-written block per role in each stack manifest
- b) Strict version pinning, with one vendored copy of the component per application
- **c) A Configuration Catalog Template imported once per application with a different context** <-
- d) One component with a list variable of roles, rendered with `for_each` in Terraform

> **Explanation:** The Configuration Catalog Template fits an unbounded number of instances in one environment, added at any
> time, where old instances must stay unchanged: one templated catalog manifest is imported many times with different
> context, generating components such as `eks/iam-role/<app>`. Hand-written blocks repeat every value, version pinning
> does not create instances, and one list variable puts every role in one state where an edit can affect them all.

---

### Question 54
<!-- objective: 3.3 -->

An engineer runs `atmos terraform plan vpc -s ue2-dev`. Then, in `components/terraform/vpc`, the engineer runs plain
`terraform state list`. In which workspace does that command run?

- a) `default`, because Atmos switches back to the default workspace when its command ends
- b) The workspace selected before the Atmos command, because Atmos restores the previous selection
- **c) `ue2-dev`, because Atmos leaves the computed workspace selected** <-
- d) None, because Atmos deletes its temporary workspace when the command ends

> **Explanation:** Every Atmos Terraform command except `init` selects the computed workspace, creating it when needed, and
> leaves it selected, so plain Terraform commands run afterwards in that folder use `ue2-dev`. Atmos does not restore
> the previous workspace, does not switch to `default`, and does not delete workspaces.

---

### Question 55
<!-- objective: 2.3 fixture: q0120 -->

A team file defines the Terraform component `vpc` and the Helmfile component `ingress`. To move its Terraform
components to OpenTofu, it adds:

```yaml
overrides:
  command: tofu
```

What does `atmos describe component ingress -s dev` show for `command`, and what should the team change?

- a) `helmfile`, because `overrides.command` applies only to Terraform components; nothing needs to change
- b) `helmfile`, because Helmfile components ignore `overrides`; move the setting into each Terraform component
- **c) `tofu`; move the setting under `terraform.overrides.command` to limit it to Terraform** <-
- d) `tofu`; add `command: helmfile` under `ingress.vars` to restore the Helmfile binary

> **Explanation:** The global `overrides` section applies to every component type in the file, so `ingress` also gets
> `command: tofu`. Putting the setting under `terraform.overrides.command` limits it to the Terraform components of the
> file. Helmfile components honor the global `overrides`, and a value under `vars` is an input variable, not the
> command.

---

### Question 56
<!-- objective: 4.2 -->

A team uses the `atmos store` commands for raw reads and writes across several store backends. Which TWO statements are
true? (Select TWO)

- a) `atmos store list <store>` enumerates keys for every backend, including 1Password
- **b) `atmos store delete` returns an error for a Redis store** <-
- **c) `atmos store list` with no arguments shows whether each store is listable** <-
- d) `atmos store set` writes only values that are Terraform outputs of the component
- e) `atmos store delete` removes keys from Artifactory stores, the only backend with versioned deletes

> **Explanation:** Not every backend supports every operation: deletion returns an error for Redis and Artifactory, and
> listing keys is unsupported for 1Password and the default system keychain. `atmos store list` with no arguments shows a
> `Listable` column for each store. Raw `set` and `get` work on any key and do not depend on Terraform outputs.

---

### Question 57
<!-- objective: 1.4 fixture: q0122 -->

A project uses inline component configuration. `defaults/vpc` sets `nat_gateways: 3`, and `defaults/flow-logs-bucket`
defines the `flow-logs-bucket` component.

```yaml
# deploy/dev.yaml
vars: {stage: dev}
import: [defaults/vpc]
components:
  terraform:
    vpc:
      vars: {nat_gateways: 1}
```

```yaml
# deploy/staging.yaml
vars: {stage: staging}
import: [defaults/flow-logs-bucket, defaults/vpc]
```

Which statement is true?

- a) `dev` has `nat_gateways: 3`, because the imported defaults override inline values
- **b) `dev` has no `flow-logs-bucket` component and `nat_gateways: 1`; `staging` keeps `3`** <-
- c) Both stacks contain `flow-logs-bucket`, because defaults files are shared by all stacks
- d) `staging` has `nat_gateways: 1`, because inline values apply to every stack in the folder

> **Explanation:** With inline customization each stack imports only the defaults it needs and adjusts them in place, so
> `dev` gets `vpc` with its inline value of `1` and no `flow-logs-bucket`, while `staging` imports both files and keeps
> the default `3`. Inline values in a stack win over its imports and affect that stack only, and a defaults file
> reaches only the stacks that import it.

---

### Question 58
<!-- objective: 3.3 fixture: q0123 -->

The `vpc` component has no `metadata.component`, uses an S3 backend, and is applied in stack `prod` (workspace `prod`,
key prefix `vpc`). For folder-based versioning the team moves the code and changes the component:

```yaml
vpc:
  metadata:
    component: vpc/v2
    name: vpc
```

What happens to the state on the next plan?

- a) Nothing changes, because `metadata.name` keeps both the key prefix and the workspace stable
- **b) The prefix stays `vpc`, but the workspace becomes `prod-vpc`, so the old state is not found** <-
- c) The prefix becomes `vpc/v2`, but the workspace stays `prod`, so the state moves to a new folder
- d) Both change to `vpc-v2`, because Atmos names the state after the versioned folder

> **Explanation:** `metadata.name` sets the key prefix, so it stays `vpc`. But the component now has a `metadata.component`
> that differs from its name, so it is derived and its workspace becomes `<stack>-<component>`, here `prod-vpc`. The
> existing state is not found unless `metadata.terraform_workspace` pins the old workspace or the state is migrated;
> `metadata.name` protects only the prefix.

---

### Question 59
<!-- objective: 5.3 fixture: q0124 -->

`atmos.yaml` sets `vendor.lock.enforcement: strict`. An engineer changes the `vpc` source in `vendor.yaml` from
version `1.0.0` to `1.1.0` and runs `atmos vendor pull`. What happens?

- **a) The pull stops before writing anything and names `vpc` as drifted; it needs `--refresh-lock`** <-
- b) The pull fetches `1.1.0` and prints a warning, because strict mode only reports drift
- c) The pull fetches `1.1.0` and updates the lock, because a declared version bump is not drift
- d) The pull writes `1.1.0` into the folder, then fails while updating the lock and leaves both versions

> **Explanation:** In strict mode Atmos refuses to run, before any fetch or write, when a package drifted from its lock
> receipt, and a changed declared source counts as drift, as does a newly added source. Every upgrade therefore needs
> `--refresh-lock` (or a per-run `--lock-enforcement` override). Warning and re-fetching is the `warn` mode, and the
> refusal happens before any file is written.

---

### Question 60
<!-- objective: 6.1 -->

`atmos.yaml` defines identities with a default for developers. A CI job already has native cloud credentials from its
OIDC role and must not use any Atmos identity. Which setting do the Atmos Auth docs document for this?

- **a) `--identity=false` or `ATMOS_IDENTITY=false`, so Atmos skips auth and uses the SDK credential chain** <-
- b) `ATMOS_AUTH_ENABLED=false`, which removes the `auth` section of `atmos.yaml` for that run
- c) `--identity=none`, which selects a built-in identity with no credentials at all
- d) `--skip-auth`, a global flag that turns off the default identity in non-interactive runs

> **Explanation:** `--identity=false` or `ATMOS_IDENTITY=false` (also `0`, `no` or `off`) skips all Atmos identity
> authentication even when `atmos.yaml` defines identities, and the cloud SDK resolves credentials the standard way.
> Atmos has no `ATMOS_AUTH_ENABLED` variable or `--skip-auth` flag, and `none` would be read as an identity name.

---

### Question 61
<!-- objective: 7.2 fixture: q0126 -->

A project pins `edition: "2026-12"`. Its `atmos.yaml` contains a typo under `components.terraform`:
`auto_generate_backend_flie: true`. What does `atmos validate stacks` do?

- **a) Fails with `unknown section under components.terraform` and suggests a pin before 2026-12-07 as a stopgap** <-
- b) Logs a warning for the unknown key and validates the stacks, because typos in `atmos.yaml` are not fatal
- c) Ignores the key silently, because `atmos.yaml` keys are checked only by `atmos validate config`
- d) Fails only when a stack also sets `auto_generate_backend_flie`, because Atmos checks keys where they are used

> **Explanation:** From the 2026-12-07 behavior transition, an unknown section under `components.terraform` is a
> configuration error that names the key, and the hint offers an earlier edition pin to keep ignoring it while
> migrating. With a pin before that date Atmos only logs a warning for each unknown section. The key is checked in
> `atmos.yaml` itself, whether or not a stack uses it.

---

### Question 62
<!-- objective: 2.4 fixture: q0127 -->

An imported template reads an optional key, and the import gives it no value for that key:

```yaml
# catalog/app/defaults.yaml.tmpl
components:
  terraform:
    app:
      vars:
        tier: '{{ .tier | default "standard" }}'
```

```yaml
# deploy/prod.yaml
import:
  - path: catalog/app/defaults.yaml.tmpl
    context:
      app_name: orders
```

Processing fails with `map has no entry for key "tier"`. Which TWO changes make `tier` resolve to `standard`?
(Select TWO)

- **a) Read the key with `index . "tier"` before piping it to `default`** <-
- b) Write `{{ default "standard" .tier }}`, so that `default` receives the value as its argument
- **c) Set `ignore_missing_template_values: true` on that import** <-
- d) Set `tier` in the global `vars` of `deploy/prod.yaml`, which the template reads before the context
- e) Set `skip_if_missing: true` on that import, so a missing context key is skipped

> **Explanation:** Reading `.tier` from the context fails before `default` runs, in any argument order. `index` returns no
> value for a missing key, and `ignore_missing_template_values` (on the import or in `templates.settings`) stops a
> missing key from failing, so `default` then supplies `standard`. Stack `vars` are not the import context, and
> `skip_if_missing` skips missing files, not missing keys.

---

### Question 63
<!-- objective: 4.1 fixture: q0128 -->

In stack `dev`, the `network` component has never been applied and declares `mocks: {vpc_id: vpc-mock}`. The
`service` component reads:

```yaml
vars:
  vpc_id: !terraform.state network '.vpc_id // "vpc-fallback"'
  subnet_id: !terraform.state network '.subnet_id // "subnet-fallback"'
```

What does `atmos describe component service -s dev --use-mocks` show?

- a) `vpc_id: vpc-fallback` and `subnet_id: subnet-fallback`, because a `//` default wins over mocks
- b) `vpc_id: vpc-mock` and `subnet_id: (computed)`, because `--use-mocks` turns off `//` defaults
- **c) `vpc_id: vpc-mock` and `subnet_id: subnet-fallback`** <-
- d) An error for `subnet_id`, because the producer declares no mock for that output

> **Explanation:** In the default fallback mode the order is the real value, then the producer's mock, then the caller's
> `//` default, then the original error. `vpc_id` has a mock and uses it, while `subnet_id` has none and falls through to
> its `//` default. A `//` default is the last resort, not a replacement for the mock, and it still applies with
> `--use-mocks`.

---

### Question 64
<!-- objective: 1.1 -->

Teams create S3 buckets for three distinct uses: public website content, access logs and build artifacts. Each use
has its own best-practice settings, and teams should pick an approved setup instead of configuring buckets from
scratch. How do the catalog docs suggest modeling this?

- a) A stage mixin in `stacks/mixins/stage/` for each use, imported by every stack that needs a bucket
- **b) Archetypes such as `s3-bucket/logging` in `stacks/catalog/s3-bucket/`, inherited with `metadata.inherits`** <-
- c) One full copy of the bucket configuration per instance, so each team can change it without side effects
- d) A single bucket component with a `use_case` variable, and the settings chosen inside the Terraform code

> **Explanation:** Component archetypes are pre-configured variants of one component for specific uses, kept in the catalog
> folder of that component, usually as abstract components that consumers inherit with `metadata.inherits`. Mixins in
> `stacks/mixins/` hold settings shared by many components, copying full configurations per instance is the approach
> archetypes replace, and moving the choice into Terraform hides the approved setups from the stack configuration.

---

### Question 65
<!-- objective: 3.7 fixture: q0130 -->

`stacks.included_paths` lists `deploy/**/*.yaml` and `deploy/**/*.atmos.hcl`. The catalog `catalog/network.atmos.hcl`
sets `network_cidr = "10.40.0.0/16"`, and the YAML catalog `catalog/search.yaml` defines `search` with
`replicas: 2`.

```hcl
# deploy/dev.atmos.hcl
stack "dev" {
  import = ["catalog/network.atmos.hcl", "catalog/search.yaml"]
  vars { stage = "dev" }
}
```

`deploy/prod.yaml` imports `catalog/network.atmos.hcl` and `catalog/search`, and sets `replicas: 4` for `search`.
What does `describe component search` show in each stack?

- a) `dev` fails, because an HCL manifest can import only other `.atmos.hcl` files
- b) `prod` fails, because a YAML manifest cannot import an `.atmos.hcl` catalog
- c) Both work, but `prod` has no `network_cidr`, because HCL vars do not merge into YAML stacks
- **d) Both have `network_cidr: 10.40.0.0/16`; `replicas` is 2 in `dev` and 4 in `prod`** <-

> **Explanation:** YAML and HCL manifests mix freely: an HCL stack can import a YAML catalog, a YAML manifest can import a
> `.atmos.hcl` catalog, import paths are relative to `stacks.base_path`, and the result deep-merges as with YAML. Both
> stacks inherit `network_cidr`, and the YAML stack's own `replicas` value overrides the catalog.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | d | 2 | b | 3 | d |
| 4 | a | 5 | b,d,e | 6 | a |
| 7 | b | 8 | a | 9 | d |
| 10 | c | 11 | b | 12 | c |
| 13 | c | 14 | b | 15 | b,e |
| 16 | d | 17 | a | 18 | c |
| 19 | d | 20 | c | 21 | b,c |
| 22 | c | 23 | a | 24 | a,b,e |
| 25 | a | 26 | b | 27 | d |
| 28 | d | 29 | d | 30 | c |
| 31 | b | 32 | a | 33 | c,d,f |
| 34 | c | 35 | c | 36 | d |
| 37 | a | 38 | d | 39 | d |
| 40 | b | 41 | d | 42 | b |
| 43 | a | 44 | a | 45 | a,d |
| 46 | b | 47 | c | 48 | b |
| 49 | d | 50 | b | 51 | c,e |
| 52 | a | 53 | c | 54 | c |
| 55 | c | 56 | b,c | 57 | b |
| 58 | b | 59 | a | 60 | a |
| 61 | a | 62 | a,c | 63 | c |
| 64 | b | 65 | d |  |  |
