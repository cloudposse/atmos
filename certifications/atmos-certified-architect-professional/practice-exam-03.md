# Atmos Certified Architect - Professional (ACAP-001) - Practice Exam 3 - Full Exam Simulation (65 Questions)

## Exam Information

- **Time Limit:** 150 minutes
- **Passing Score:** 750/1000
- **Question Count:** 65
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 3.3 -->

An organization keeps all Terraform state in one S3 bucket. `stacks/orgs/acme/_defaults.yaml` sets
`terraform.backend.s3.bucket` and `key: terraform.tfstate`, and no component overrides them. Several components
also set `metadata.name` to keep their `workspace_key_prefix` stable. An engineer proposes changing the org-level
`key` to `state.json`. What is the consequence?

- a) Only components without `metadata.name` move, because `metadata.name` pins the whole state path
- b) Nothing moves, because the key only names the lock object and the workspace decides the state path
- c) Atmos notices the changed key and migrates every component's state during the next plan
- **d) Every component that inherits the org backend points at a new state path, in every stack** <-

> **Explanation:** The S3 state path is `<workspace_key_prefix>/<workspace>/<key>`, so a new org-level `key`
> changes the path of every component that inherits it, and Terraform no longer finds the existing state there.
> `metadata.name` stabilizes only the prefix level, not the key. The key names the state object itself, not a lock
> object, and Atmos does not migrate state when backend settings change.

---

### Question 2
<!-- objective: 1.3 fixture: q0132 -->

To start a new OU, an engineer copies `stacks/orgs/acme/plat/` to `stacks/orgs/acme/data/`, sets `tenant: data` in
the copied `orgs/acme/data/_defaults.yaml`, and replaces `vpc` with a `redshift` component in the copied
`orgs/acme/data/dev/us-east-2.yaml`. Every child `_defaults.yaml` imports its parent with a base-relative path, so
the copied stage defaults still read:

```yaml
# stacks/orgs/acme/data/dev/_defaults.yaml
import: [orgs/acme/plat/_defaults]
vars: {stage: dev}
```

The name template is `{{ .vars.tenant }}-{{ .vars.stage }}`, and `**/_defaults.yaml` is excluded. What is the result?

- a) `atmos validate stacks` fails, because two manifests in different folders render the stack name `plat-dev`
- **b) Validation passes, no `data-dev` stack exists, and `redshift` joins `plat-dev` with `tenant: plat`** <-
- c) A `data-dev` stack, because Atmos imports the `_defaults.yaml` of every folder above the stack file
- d) `atmos validate stacks` fails with an import cycle, because the data tree imports a file from the plat tree

> **Explanation:** An import path without `./` or `../` resolves from `stacks.base_path`, and Atmos has no built-in
> handling of `_defaults.yaml`, so the copied stage defaults still import the plat OU and its `tenant: plat`. The data
> stack file therefore renders the name `plat-dev`, and because it defines a different component, it simply joins
> that stack while `orgs/acme/data/_defaults.yaml` is never read. A file-relative `../_defaults` in each child
> defaults file would have followed the copy. Importing a file from another tree is not a cycle.

---

### Question 3
<!-- objective: 2.4 -->

A shared manifest imports optional mixins with `when:` conditions. Which THREE facts can those stack import
conditions use? (Select THREE)

- **a) Whether Atmos runs in CI, through the `ci` and `local` facts** <-
- b) A label set in a component's own `metadata.labels` inside the imported file
- **c) A process environment variable, such as `env.FEATURE_AUDIT`** <-
- d) The Atmos command being run, for example `terraform apply` versus `terraform plan`
- **e) A stack-wide `metadata.labels` value set in the importing stack manifest** <-
- f) A label whose value is produced by a Go template or by a YAML function such as `!env`

> **Explanation:** Stack import conditions run before component selection, so they can use CI detection, the process
> environment, and the native stack-wide labels and tags. Component-level metadata does not decide whether a whole
> file is imported, and command facts are not available at that point. Labels are read as literal YAML, so a value
> that only a Go template or YAML function would produce is unavailable and the condition does not match.

---

### Question 4
<!-- objective: 4.2 -->

`atmos.yaml` declares this store, without a `secret` key:

```yaml
stores:
  team-1p:
    kind: onepassword
    options:
      mode: auto
```

A stack manifest sets `db_password: !store team-1p db password`. What happens when the stack is processed?

- a) The value resolves like any `!store` lookup, because the store does not set `secret: true`
- **b) It fails, because a 1Password store is a secret store by default and is read with `!secret`** <-
- c) The value resolves and is masked, because `!store` masks every value it reads
- d) It fails, because a `kind: onepassword` store must also set `secret: true` explicitly

> **Explanation:** Backends that are secret managers by nature (1Password, the OS keychain and GitHub Actions)
> default to `secret: true` when the key is omitted, and a secret store is read only with `!secret` and the
> `atmos secret` commands; `!store` against it is an error. So the store does not act as a plain store, no explicit
> `secret: true` is needed, and automatic masking is a property of secret stores, not of every `!store` value.

---

### Question 5
<!-- objective: 7.2 -->

A platform team plans how new Atmos releases reach 40 repositories and their CI pipelines. Which TWO statements
describe what `version.constraint` and `edition` each protect against? (Select TWO)

- **a) A `version.constraint` with `enforcement: fatal` fails early when the Atmos binary is outside the required range** <-
- b) An `edition` pin makes an Atmos binary that is older than the pinned date refuse to run
- **c) An `edition` pin keeps a newer Atmos binary from changing defaults that changed after the pinned date** <-
- d) A `version.constraint` freezes defaults at the values of the minimum version it requires
- e) An `edition` pin replaces values set explicitly in `atmos.yaml` or by environment variables with the pinned defaults

> **Explanation:** A version constraint guards against running the configuration with an Atmos binary outside the
> range it needs, such as an older binary in CI, and fatal enforcement exits immediately. An edition pin guards the
> other direction: a newer binary keeps the defaults as they stood on the pinned date. A constraint does not freeze
> defaults, an edition does not check the binary's age, and explicit configuration always wins over a pin.

---

### Question 6
<!-- objective: 6.3 -->

The `prod` stack has 14 Terraform components, and none of them sets its own `auth`. A pull request changes only the
stack-level default identity in the `prod` manifest:

```yaml
terraform:
  auth:
    identities:
      prod-admin:
        default: true   # was prod-deployer
```

What does `atmos describe affected` report for `prod`?

- **a) All 14 Terraform components, each with the reason `stack.auth`** <-
- b) No components, because `auth` is runtime behavior like `retry` and `hooks`
- c) Only components whose Terraform code reads the identity through provider settings
- d) One stack-level entry with the reason `stack.settings`, without listing components

> **Explanation:** `auth` is one of the evaluated sections, and stack-level or component-type-level `auth` is merged
> into every Terraform component of the stack, so every merged `auth` section changes and each component is affected
> with the reason `stack.auth`. `retry` and `hooks` are the sections that are intentionally not evaluated. The command
> compares merged stack configuration, not Terraform code, and it reports components rather than one stack entry.

---

### Question 7
<!-- objective: 5.1 -->

A team is choosing between committed vendoring and source-based versioning (a `source` in stack configuration,
provisioned just in time). Which THREE requirements favor committed vendoring? (Select THREE)

- **a) Deployments must run without network access to the module sources** <-
- b) Each environment must be able to pin its own, different version of the same component
- **c) Reviewers must see upstream code changes as a diff before deploying** <-
- d) The team wants no vendor manifests to maintain
- **e) An urgent fix must be patched into a component's code locally** <-
- f) CI pipelines must have no separate pre-vendor step before plan

> **Explanation:** Committed vendoring keeps an immutable copy of each component in Git, so it supports offline or
> air-gapped deployment, review of dependency diffs before deploy, local patches and an audit trail. Per-environment
> versions work with both approaches. Having no vendor manifests and no pre-vendor step in CI are benefits of
> source-based versioning, which downloads components when they are needed.

---

### Question 8
<!-- objective: 1.1 fixture: q0138 -->

A catalog offers two queue variants as manifests that each configure the concrete `sqs-queue` component directly,
with no abstract archetype. The `prod` stack needs a standard queue for notifications and a FIFO queue for orders, so
it imports both:

```yaml
# stacks/catalog/sqs-queue/standard.yaml
components:
  terraform:
    sqs-queue:
      vars: {fifo_queue: false, visibility_timeout_seconds: 30, max_receive_count: 5}
# stacks/catalog/sqs-queue/fifo.yaml
components:
  terraform:
    sqs-queue:
      vars: {fifo_queue: true, content_based_deduplication: true, visibility_timeout_seconds: 60}
# stacks/deploy/prod.yaml
import: [catalog/sqs-queue/standard, catalog/sqs-queue/fifo]
vars: {stage: prod}
```

What does the `prod` stack contain?

- a) Two queue components, one from each variant manifest, because each catalog file defines its own instance
- b) An error, because two imported manifests define the same component with conflicting values
- **c) One `sqs-queue` with `fifo_queue: true`, a 60-second visibility timeout and `max_receive_count: 5`** <-
- d) One `sqs-queue` with only the FIFO manifest's vars, because the later import replaces the component

> **Explanation:** Both manifests configure the same component name, so the imports deep-merge into a single
> `sqs-queue`: the later FIFO file wins every key both set, and `max_receive_count` survives from the standard file.
> Variants that must coexist in one stack belong in abstract archetypes such as `sqs-queue/standard` and
> `sqs-queue/fifo`, inherited by named instances through `metadata.inherits`. Imports never create extra instances,
> repeated keys are merged rather than rejected, and a later import does not drop keys it does not set.

---

### Question 9
<!-- objective: 3.1 -->

A GitLab-hosted project stores state with the `http` backend. The org defaults set:

```yaml
terraform:
  backend_type: http
  backend:
    http:
      address: https://gitlab.example.com/api/v4/projects/42/terraform/state/net
      username: gitlab-ci-token
      password: !env CI_JOB_TOKEN
```

A security review asks where the token can leak and how to fix it. What do the docs recommend?

- a) Nothing, because `!env` makes Atmos write a reference to the variable instead of its value
- b) Mask the variable in CI, which keeps the token out of `backend.tf.json` and out of saved plans
- **c) Drop `username` and `password`, export `TF_HTTP_USERNAME` and `TF_HTTP_PASSWORD`, and gitignore `backend.tf.json`** <-
- d) Move `password` into `remote_state_backend`, so that only state reads ever use the token

> **Explanation:** Atmos resolves `!env` and writes the token in plain text into `backend.tf.json`, and the same value
> persists in `.terraform/terraform.tfstate` and in any saved plan. The docs recommend leaving credentials out of the
> backend configuration so Terraform reads `TF_HTTP_USERNAME` and `TF_HTTP_PASSWORD` at runtime, with
> `backend.tf.json` still gitignored. CI masking only affects log output, and `remote_state_backend` controls how
> other components read the state, not how Terraform writes it.

---

### Question 10
<!-- objective: 2.2 -->

A catalog defines a two-level chain, and every stack that imports it defines `vpc` with
`metadata.inherits: [vpc/defaults]`:

```yaml
components:
  terraform:
    base/defaults:
      metadata: {type: abstract}
      vars: {tags: {ManagedBy: Atmos}}
    vpc/defaults:
      metadata: {component: vpc, inherits: [base/defaults]}
      vars: {enable_dns_hostnames: true}
```

What is the consequence of this catalog?

- **a) `vpc/defaults` is a real component that can be planned and deployed in every stack that imports it** <-
- b) `vpc/defaults` is abstract, because `metadata.type` is inherited from `base/defaults`
- c) Validation fails, because a component that others inherit must declare `type: abstract`
- d) `vpc` becomes abstract too, because its inheritance chain starts with an abstract base

> **Explanation:** `metadata.type` is one of the two metadata fields that are never inherited, so `vpc/defaults`,
> which does not set `type: abstract` itself, is a real, deployable component wherever the catalog is imported.
> Every intermediate level that must stay a blueprint has to declare `type: abstract`. Validation does not require
> inherited components to be abstract, and the abstract type of `base/defaults` does not flow down to `vpc/defaults`
> or to `vpc`.

---

### Question 11
<!-- objective: 4.2 -->

The `rds` component publishes its outputs with a store hook:

```yaml
hooks:
  publish-outputs:
    events: [after.terraform.apply]
    kind: store
    name: prod/ssm
    when: ci
    outputs:
      endpoint: .endpoint
```

In CI, `atmos terraform apply rds -s prod` fails halfway. What happens to the hook?

- a) It runs and writes the outputs that exist, because `when: ci` matches the CI run
- b) It runs and writes nothing, because a failed apply leaves no outputs in the state
- **c) It does not run, because `when: ci` implicitly adds `success` for this after-hook** <-
- d) It runs and fails, because a store hook after a failed apply always returns an error

> **Explanation:** By default an `after-*` hook runs only when the operation succeeds, and a condition that mentions
> none of `success`, `failure` or `always` gets `success` applied implicitly, so `when: ci` means "in CI after a
> successful operation". The hook does not run and the store keeps its previous values. To run on both outcomes in
> CI, the hook would need `when: [ci, always]`.

---

### Question 12
<!-- objective: 1.6 -->

Two services, `checkout` and `catalog`, have nearly identical stack configuration today, and their product teams
expect them to diverge over the next quarters. An engineer proposes a shared abstract base plus two mixin layers so
that nothing is repeated. What do the Atmos stack best practices recommend?

- **a) Keep the two configurations separate and accept some repetition** <-
- b) Build the shared base and mixins now, because DRY configuration is always easier to maintain
- c) Keep one configuration that uses Go template conditionals to switch on the service name
- d) Generate both configurations from one script so that their shared parts stay identical

> **Explanation:** The best practices warn that overly DRY configuration adds layers of indirection that raise
> cognitive load, and that configurations likely to diverge are easier to change when kept separate; forcing DRY
> early can be premature optimization. A base with mixins is the extra indirection the guidance warns about,
> conditionals in stack templates are discouraged, and a generator script couples the two services just as tightly.

---

### Question 13
<!-- objective: 3.6 -->

The stack sets `vars.instance_type: t3.small` for `bastion` in `dev`. The CI job exports
`TF_VAR_instance_type=t3.large`, and an engineer needs one manual run with `t3.xlarge`. Which statement is correct?

- **a) CI uses `t3.small`, and `atmos terraform plan bastion -s dev -- -var instance_type=t3.xlarge` uses `t3.xlarge`** <-
- b) CI uses `t3.large`, because `TF_VAR_` variables override the values in a var file
- c) CI uses `t3.small`, and a one-off value needs a stack edit, because Atmos rejects native `-var` flags
- d) CI uses `t3.large`, and a `-var` after `--` is ignored because Atmos passes its varfile last

> **Explanation:** Atmos writes the merged vars to a generated varfile and passes it with `-var-file`, which Terraform
> ranks above `TF_VAR_` environment variables, so CI gets `t3.small`. A native `-var` flag after `--` is passed
> through and ranks above the varfile, so the manual run gets `t3.xlarge`. Atmos accepts native flags after the double
> dash, and it places its own varfile before them.

---

### Question 14
<!-- objective: 7.1 -->

A team moving to Atmos has `dev.tfvars` and `prod.tfvars` files that its current pipeline uses. It wants to adopt
Atmos without converting them yet. What do the migration docs recommend first?

- a) Convert both files to YAML `vars`, because `!include` returns a `.tfvars` file as one raw string
- b) Rename them to `dev.auto.tfvars` and `prod.auto.tfvars` in the component folder
- **c) Keep them and load each with `!include` and a `./` path, converting to YAML later** <-
- d) List them under `settings.var_files` so that Atmos passes each one with `-var-file`

> **Explanation:** The `!include` function parses `.tfvars` files as HCL into typed values, so existing files keep
> working while imports and inheritance apply, and native YAML vars are the long-term option; a `./` path resolves
> from the manifest's own directory. Auto-loaded `.auto.tfvars` files would apply to every stack that uses the
> component folder, and Atmos has no `settings.var_files` key.

---

### Question 15
<!-- objective: 5.2 fixture: q0145 -->

A project vendors two versions of one module side by side from local source folders:

```yaml
spec:
  sources:
    - component: network
      source: "./sources/network/{{ .Version }}"
      version: "1.4.0"
      targets:
        - "components/terraform/network/{{ .Version }}"
        - path: "components/terraform/network/next"
          version: "2.0.0"
```

What does `atmos vendor pull` write?

- a) The 1.4.0 code to both folders, because a target `version` only changes the rendered path
- b) Nothing, because one source entry cannot declare two different versions
- **c) The 1.4.0 code to `network/1.4.0` and the 2.0.0 code to `network/next`** <-
- d) Only `network/next`, because a target version replaces the source version for every target

> **Explanation:** A target can be a map with its own `version`, and that version overrides the source-level version
> in both the source URL template and the target path, for that target only. The plain target keeps the source
> version, so one entry vendors both versions under one component name. The per-target version is part of the
> manifest schema, so the entry is valid.

---

### Question 16
<!-- objective: 6.2 -->

CI runs `atmos terraform plan` from the pull request checkout, and the repository's `policy.d/` holds mandatory
rules. A pull request deletes `policy.d/`. What happens, and what do the docs recommend for a mandatory gate?

- a) The command fails, because a missing default `policy.d/` blocks every command, so no change is needed
- **b) No directory policies load and the run passes; set `ATMOS_POLICY_DIR` to a protected, absolute path** <-
- c) The command fails only when `ATMOS_POLICY_DIR` is unset, so set it to the checkout's own `policy.d/`
- d) Atmos falls back to the policies loaded by the last run on `main`, so the gate still holds

> **Explanation:** A missing default `policy.d/` means no directory policies, so discovery alone fails open, while an
> explicit `ATMOS_POLICY_DIR` that is missing, unreadable or empty blocks the command. Discovery does not establish
> trust: a mandatory gate loads rules checked out from a protected revision through an absolute `ATMOS_POLICY_DIR` in
> a trusted job. Pointing the variable at the pull request's own checkout leaves the rules editable by the change
> under review, and Atmos loads policies only from the selected directory.

---

### Question 17
<!-- objective: 4.4 fixture: q0147 -->

The `prod` stack defines only `vpc`. The `dev` stack contains:

```yaml
# stacks/catalog/app.yaml
components:
  terraform:
    app/defaults:
      metadata: {type: abstract, component: app}
      dependencies: {components: [{name: vpc}]}
```

```yaml
# stacks/deploy/dev.yaml
import: [catalog/app]
vars: {stage: dev}
components:
  terraform:
    vpc: {}
    app: {metadata: {inherits: [app/defaults]}}
    eks: {dependencies: {components: [{name: vpc}]}}
    worker:
      metadata: {enabled: false}
      dependencies: {components: [{name: vpc}]}
    dns: {dependencies: {components: [{name: vpc, stack: prod}]}}
```

Which TWO components does `atmos describe dependents vpc -s dev` list? (Select TWO)

- a) `app/defaults`
- **b) `app`** <-
- **c) `eks`** <-
- d) `worker`
- e) `dns`

> **Explanation:** The command lists concrete, enabled components whose dependencies point at `vpc` in `dev`: `app`
> inherits its dependency from the abstract base, and `eks` declares its own. The abstract `app/defaults` is a
> blueprint and is never listed, `worker` is disabled, and `dns` depends on the `vpc` in `prod`, so it is a dependent
> of that instance instead.

---
### Question 18
<!-- objective: 2.4 fixture: q0148 -->

The `dev` stack imports two templated catalog files, both with a `context` that has no `owner` key:

```yaml
# stacks/catalog/worker.yaml.tmpl
# TODO: tag with {{ .owner }}
components:
  terraform:
    worker:
      vars:
        stage_name: "{{ .env }}"
# stacks/catalog/queues.yaml.tmpl
# TODO: tag with {{ .owner }}
components:
  terraform:
{{- range .queues }}
    queue-{{ . }}:
      vars:
        queue_name: "{{ $.env }}-{{ . }}"
{{- end }}
```

`atmos validate stacks` now fails with `map has no entry for key "owner"`. What is the cause, and what is the fix?

- a) Both files fail, because Atmos renders YAML comments in every templated import; remove the `context`
- b) `worker.yaml.tmpl` fails, because it is imported first; import `queues.yaml.tmpl` before it
- c) `queues.yaml.tmpl` fails, because `range` is not allowed in imports; generate the keys with `!template`
- **d) `queues.yaml.tmpl` fails, because it is rendered as text with its comments; use a `{{/* */}}` comment** <-

> **Explanation:** When an import has a `context` and the file is valid YAML before rendering, Atmos parses it first
> and drops the comments, so `worker.yaml.tmpl` imports cleanly. `queues.yaml.tmpl` is only valid YAML after
> `range` generates its keys, so it is rendered as plain text, comment included, and the missing `owner` key fails.
> `range` is supported in templated imports; disable the line with a Go template comment or delete it, since removing
> the `context` or reordering the imports changes nothing.

---

### Question 19
<!-- objective: 1.1 -->

Which situation gets the most value from per-account manifests (`catalog/vpc/dev.yaml`, `prod.yaml`) and
per-region manifests (`catalog/vpc/ue2.yaml`, `uw2.yaml`) in a component's catalog folder?

- **a) Several organizations or OUs across regions, where each file is imported into many top-level stacks** <-
- b) One account per environment in one region, where each account file is imported by exactly one stack
- c) A single sandbox stack, where the files separate settings that no other stack will ever share
- d) One instance per stack, where the per-region files replace the stack's own `region` context var

> **Explanation:** These archetype manifests pay off in multi-org, multi-OU or multi-region architectures, where the
> same dev, prod or region configuration is imported into many Org or OU top-level stacks and is written once. With
> one account per environment in one region each file has a single importer, and a lone sandbox stack has nothing to
> share. Per-region catalog files hold a component's regional settings; they do not replace the stack's context vars.

---

### Question 20
<!-- objective: 3.5 -->

A team runs `atmos terraform migrate apply s3-bucket -s plat-ue2-dev` in history mode. The component uses an S3
backend, and there is no `.tfmigrate.hcl`, `--tfmigrate-config` or `TFMIGRATE_CONFIG`. Where does the tfmigrate
history go?

- a) To a local `history.json` in the component folder, which the team commits after each run
- b) Nowhere, because history mode needs a `.tfmigrate.hcl` file and the command fails without one
- **c) To the same state bucket, under `tfmigrate/plat-ue2-dev/s3-bucket/<workspace>/history.json`** <-
- d) To the state bucket, under one `tfmigrate/history.json` that every component appends to

> **Explanation:** Without a tfmigrate config, Atmos generates one that reuses the component's backend: for S3 it
> keeps the history in the same bucket, with the same region, role and KMS key, under a key namespaced by stack,
> component and workspace. The namespace prevents collisions when component instances share one bucket, which a single
> shared file would not. History storage needs no configuration and is not a local file for an S3 backend.

---

### Question 21
<!-- objective: 7.2 fixture: q0151 -->

A project is pinned to `edition: "2026-11"` and plans to move the pin to `"2026-12-04"`. Which command lists
exactly the default changes that this move adopts?

- **a) `atmos list editions --from=2026-11 --to=2026-12-04`** <-
- b) `atmos list editions --from=2026-11-01 --to=2026-12-04`
- c) `atmos list editions --from=2026-12-04 --to=2026-11`
- d) `atmos list editions --to=2026-12-04`

> **Explanation:** A partial anchor rounds to the end of its period, so `--from=2026-11` lists only changes after
> November 30, which the current pin does not yet include, and `--to` includes its anchor date.
> `--from=2026-11-01` also lists the late-November changes that the project already has, reversed anchors select an
> empty range, and `--to` alone lists every change up to the new date.

---

### Question 22
<!-- objective: 1.6 -->

A team proposes the components `iam-policy-read` and `iam-policy-write`, each managing one `aws_iam_policy`, and
wires every policy through stack YAML. What do the component best practices say?

- a) A good design, because single-resource components have the smallest blast radius
- b) Acceptable if both inherit one abstract base, which removes the duplication
- c) Better produced by code generation, with each policy component rendered from a template
- **d) An anti-pattern: fold them into a larger component, because stack YAML is not a resource proxy** <-

> **Explanation:** The guidance is to avoid single-resource components and consider whether they belong in a larger
> component; over-architecting extremely DRY single-purpose components is called the biggest risk for newcomers, and
> stack YAML should not become a proxy for Terraform resources. A small blast radius does not justify the sprawl,
> inheritance does not fix the granularity, and code generation for components is reserved as an emergency escape
> hatch.

---

### Question 23
<!-- objective: 3.2 -->

A sandbox account is being decommissioned. Its backend bucket, created with `provision.backend`, holds no state. An
engineer runs `atmos terraform backend delete sandbox-vpc --stack sandbox`. What happens?

- a) The bucket is deleted, because an empty backend needs no extra confirmation
- **b) It refuses without `--force`; with `--force` it deletes all contents, state included, then the backend** <-
- c) The bucket is deleted, but the versioned state objects are kept so they can be restored
- d) Only `provision.backend` is removed from the stack manifest, and the bucket stays in place

> **Explanation:** `backend delete` requires `--force` even when the backend is empty. With `--force`, Atmos
> permanently deletes the stored state and every other object, versions included, before it removes the backend, so
> any state you need must be backed up first. The command does not keep old versions, and it never edits stack
> manifests.

---

### Question 24
<!-- objective: 2.1 fixture: q0154 -->

An auditor expects `audit-api` in `prod` to keep logs for 365 days. Each trait lives in its own catalog file, and the
stack manifest is:

```yaml
# stacks/deploy/prod.yaml
import: [catalog/traits/compliance, catalog/traits/logging]
vars: {stage: prod}
terraform:
  vars: {log_retention_days: 90}
components:
  terraform:
    audit-api:
      metadata: {component: api, inherits: [trait/compliance, trait/logging]}
```

`atmos describe component audit-api -s prod --query .sources.vars.log_retention_days.stack_dependencies` prints
(trimmed to three fields):

```yaml
- {stack_file: catalog/traits/logging, stack_file_section: components.terraform.vars, variable_value: 30}
- {stack_file: catalog/traits/compliance, stack_file_section: components.terraform.vars, variable_value: 365}
- {stack_file: deploy/prod, stack_file_section: terraform.vars, variable_value: 90}
```

Which value does `audit-api` get, and why?

- a) `90`, because the last entry, the stack's own `terraform.vars`, was applied last
- **b) `30`, because the first entry was processed last and overrode the others** <-
- c) `365`, because `trait/compliance` comes first in `inherits` and so has the highest precedence
- d) `90`, because an `inline` value always overrides values that arrive through an `import`

> **Explanation:** `stack_dependencies` lists a value's sources in the reverse order of processing, so the first entry
> is the one that won. Stack-wide `terraform.vars` are merged before the inherited bases, and the bases are merged in
> `inherits` order, so `trait/logging`, listed last, overrides `trait/compliance`. Being inline does not outrank an
> inherited base, and the first entry in `inherits` has the lowest precedence, not the highest.

---

### Question 25
<!-- objective: 4.3 fixture: q0155 -->

In `plat-dev`, `tgw-attachment` must be applied after `tgw-hub`, which lives in the network stack of the hub
tenant. The `plat-dev` stack sets `vars.hub_tenant: core`, and network stacks are named `<tenant>-network`. Which
declaration on `tgw-attachment` targets the right stack without a hard-coded stack name?

- **a)** <-
```yaml
dependencies:
  components:
    - name: tgw-hub
      stack: "{{ .vars.hub_tenant }}-network"
```
- b)
```yaml
dependencies:
  components:
    - name: tgw-hub
      tenant: "{{ .vars.hub_tenant }}"
      stage: network
```
- c)
```yaml
dependencies:
  components:
    - name: tgw-hub
      stack: "{{ .vars.tenant }}-network"
```
- d)
```yaml
dependencies:
  components:
    - name: tgw-hub
      stack: "{hub_tenant}-network"
```

> **Explanation:** A cross-stack dependency uses the `stack` field, and a Go template there is rendered with the
> declaring component's own vars, so it becomes `core-network`. The legacy `tenant` and `stage` fields are not
> accepted in `dependencies.components` and fail validation. `{{ .vars.tenant }}` renders the declaring stack's own
> tenant (`plat-network`), and `{token}` placeholders are workspace-pattern syntax that is not rendered here.

---

### Question 26
<!-- objective: 5.1 -->

Thirty production stacks subscribe to the `prod` release track, which lives in `components/terraform/prod/vpc`.
The team changes `vendor.yaml` to vendor `v1.13.2` into that folder and runs `atmos vendor pull`. What is the
consequence?

- a) Nothing changes until each production stack bumps its own pinned version to `v1.13.2`
- **b) All thirty stacks now run `v1.13.2`, and a bad release or a track rollback reaches all of them** <-
- c) The stacks move one at a time, because Atmos rolls a track out to subscribers as a canary
- d) Only stacks that set `vars.track_version: v1.13.2` pick up the new code on their next plan

> **Explanation:** With release tracks you promote the track, not individual environments: changing the version
> vendored into the track folder moves every subscribed environment at once, which cuts pin overhead compared with
> strict pinning. The cost is coupling, because a bad track update affects every subscriber and so does a rollback of
> the track. There is no per-stack pin to bump, and the pattern has no built-in gradual rollout.

---

### Question 27
<!-- objective: 6.4 -->

A workflow's first step discovers the endpoint of a freshly created preview API, and later steps of the same run
need that value. The next run must discover it again. How should the steps share the value?

- a) Publish it to an SSM store with a store hook and read it with `!store` in the later steps
- b) Read it with `!terraform.state` from the component that created the preview API
- **c) Use named step outputs, read later in the run as `{{ .steps.discover.outputs.endpoint }}`** <-
- d) Write it into the component's `vars` with `atmos.Component` so later steps can read it

> **Explanation:** Named step outputs pass values between the steps of one workflow run and belong to that run, which
> fits a value that must be discovered again next time. Stores persist values across runs, tools and deployments, so
> a store would keep a stale endpoint around. `!terraform.state` reads deployed Terraform outputs, and
> `atmos.Component` reads component configuration; neither passes a value from one step to the next.

---

### Question 28
<!-- objective: 1.5 fixture: q0158 -->

The catalog base `redis/defaults` (abstract, `metadata.component: redis`, `settings.alarms_enabled: true`) was just
changed from `node_type: cache.t3.small` to `node_type: cache.t3.medium`. Two stacks import it:

```yaml
# stacks/deploy/dev.yaml
components:
  terraform:
    redis/sessions:
      metadata: {inherits: [redis/defaults]}
      vars: {name: sessions}
    redis/jobs:
      metadata: {inherits: [redis/defaults]}
      vars: {name: jobs, node_type: cache.r6g.large}
# stacks/deploy/prod.yaml defines redis/sessions and redis/jobs
# the same way, without any node_type
```

Which instances now get `cache.t3.medium`?

- a) Only `redis/sessions` in `dev`, because the base change applies to the first instance only
- b) None of them, because each instance copied the base values when it was first deployed
- c) All four, because base values override the values that instances set themselves
- **d) Every instance except `redis/jobs` in `dev`, which keeps `cache.r6g.large`** <-

> **Explanation:** Instances that inherit one abstract base get every base value they do not override, in every stack
> that imports the catalog, so the edit reaches both `sessions` instances and `jobs` in `prod`. `jobs` in `dev` sets
> its own `node_type`, and a component's own vars rank above inherited ones, so it keeps `cache.r6g.large` without
> affecting the other instances. Inheritance is resolved on every run, not copied once.

---

### Question 29
<!-- objective: 3.3 fixture: q0159 -->

The `ue2-dev` stack manifest uses an S3 backend with `key: terraform.tfstate` and contains:

```yaml
metadata:
  terraform_workspace_pattern: "{environment}-{stage}"
components:
  terraform:
    vpc/1:
      metadata: {component: vpc}
      vars: {name: vpc-1}
    vpc/2:
      metadata: {component: vpc}
      vars: {name: vpc-2}
```

Which workspaces and state paths do `vpc/1` and `vpc/2` get?

- a) `ue2-dev-vpc-1` and `ue2-dev-vpc-2`, because Atmos adds the instance name for every shared root module
- b) `ue2-dev` for both, but separate paths, because each instance gets its own `workspace_key_prefix`
- c) None, because `terraform_workspace_pattern` cannot be set at the root of a stack manifest
- **d) `ue2-dev` for both, and the prefix `vpc` for both, so they share one state path** <-

> **Explanation:** The stack-wide pattern has no `{component}` token, so both instances get the workspace `ue2-dev`,
> and the auto-generated `workspace_key_prefix` comes from `metadata.component`, so both resolve to the same
> `vpc/ue2-dev/terraform.tfstate`. Without the pattern, Atmos would join the stack and instance names
> (`ue2-dev-vpc-1`, `ue2-dev-vpc-2`). `terraform_workspace_pattern` is on the allowlist for stack-wide metadata.

---

### Question 30
<!-- objective: 4.2 fixture: q0160 -->

`atmos.yaml` defines no stores. A developer adds this to the `dev` stack:

```yaml
components:
  terraform:
    app:
      vars:
        api_url: !store ssm/shared api endpoint | default "https://api.dev.internal"
```

What does `atmos describe component app -s dev` do with the default error mode?

- **a) It fails with `store not found`, because a default covers a missing key, not a missing store** <-
- b) It returns `https://api.dev.internal`, because the default covers any failure of the lookup
- c) It shows `(computed)` for `api_url` and continues, because warn mode tolerates failed lookups
- d) It returns `null`, because an unknown store name is treated like a key that does not exist

> **Explanation:** The `default` option applies when the key is not found in a configured store; it does not cover a
> misconfigured function. A store name that `atmos.yaml` does not define fails with `store not found` even in the
> default warn mode, so neither the default nor `(computed)` is used. Define the store or fix the name.

---

### Question 31
<!-- objective: 2.5 -->

In one stack manifest, a bucket name is needed only by `logs`, a name prefix is shared by `logs` and `audit`
in the same file, and a retention value must reach components defined in other manifests that import this one.
Where should each value live?

- a) All three in file-level `locals`, because files that import this manifest inherit its locals
- b) All three in `vars`, because locals cannot be referenced from component sections
- c) The bucket and prefix in file-level `locals`, and the retention value in a catalog file's `locals`
- **d) A component-level local, a file-level local, and `vars` or `settings` for the retention value** <-

> **Explanation:** Locals are file-scoped and do not flow across imports, so keep each one close to where it is used:
> at the component level when one component needs it, at the file level when several components of the file share it.
> A value that other manifests must see belongs in `vars` or `settings`. Locals can be used in the component sections
> of their own file, and the file-level locals of a manifest, catalog or not, are never visible to the files that
> import it.

---

### Question 32
<!-- objective: 7.1 fixture: q0162 -->

A native Terraform project never used workspaces, so its state sits in the `default` workspace of an existing S3
backend. The team adds a `dev` stack (name template `{{ .vars.stage }}`) whose `network` component uses the same
backend, and `atmos terraform plan network -s dev` wants to create every resource. What is the cause and the fix?

- a) The old variables are missing; `!include` the existing `.tfvars` file into the component's `vars`
- b) The backend is declared twice; set `auto_generate_backend_file: false` in `atmos.yaml`
- c) The state must be moved first; run `atmos terraform migrate` into a `dev` workspace
- **d) Atmos selects the workspace `dev`; set `metadata.terraform_workspace: default` on `network`** <-

> **Explanation:** Without workspace settings Atmos derives the workspace from the stack name, so it selects `dev`,
> finds no state there and plans a full create; pinning `metadata.terraform_workspace: default` points Atmos at the
> existing state. Adopting Atmos does not require a state migration. Missing variables would stop the plan with errors
> rather than plan a full create, and a duplicated backend declaration fails during init.

---

### Question 33
<!-- objective: 1.6 -->

A team wants the `eks` root module to call the `vpc` root module as a child module (`source = "../vpc"`) so that
one apply builds both. Why do the component best practices reject this?

- a) Atmos cannot generate a varfile for a component that calls modules in another folder
- **b) A root module used as a child module cannot define its backend** <-
- c) Terraform allows a root module only one child module, so `eks` could not add others
- d) The vendoring engine cannot pull two root modules that reference each other by path

> **Explanation:** Invoking one component from another is unsupported because a child module cannot define a backend,
> which leads to unexpected results, so components should stay loosely coupled. Atmos generates varfiles regardless of
> the modules a component calls, Terraform allows many child modules, and vendoring copies folders without resolving
> references between them.

---

### Question 34
<!-- objective: 3.2 fixture: q0164 -->

The `dev` stack contains:

```yaml
terraform:
  backend_type: s3
  backend:
    s3: {bucket: acme-dev-tfstate, key: terraform.tfstate, region: us-east-1, use_lockfile: true}
  provision:
    backend:
      enabled: true
      bucket_namespace: account-regional
```

A reviewer worries that `bucket_namespace` will reach Terraform's backend configuration. Which statement is correct?

- **a) It is read from `provision.backend`, sent to S3 `CreateBucket`, and never written to the backend** <-
- b) It is copied into `backend.tf.json`, so Terraform must be recent enough to accept the argument
- c) It must move to `backend.s3.bucket_namespace`, or the provisioner ignores it when it creates the bucket
- d) It makes Atmos append the account ID to the bucket name, so `backend.bucket` must omit the account ID

> **Explanation:** Atmos reads `bucket_namespace` from `provision.backend` and sends it as the `BucketNamespace`
> parameter of the S3 `CreateBucket` call, so it never appears in the generated backend configuration;
> `describe component` shows it under `provision.backend` only. The bucket name in `backend.bucket` is used exactly
> as written, and S3 enforces the naming rules of the chosen namespace.

---

### Question 35
<!-- objective: 2.2 fixture: q0165 -->

A catalog base sets a templated var, and the `prod` stack (`vars.stage: prod`) defines two instances:

```yaml
# stacks/catalog/aurora/defaults.yaml
components:
  terraform:
    aurora/defaults:
      metadata: {type: abstract, component: aurora}
      vars:
        cluster_name: "{{ .vars.stage }}-{{ .atmos_component }}-cluster"
# stacks/deploy/prod.yaml
components:
  terraform:
    orders: {metadata: {inherits: [aurora/defaults]}}
    billing: {metadata: {inherits: [aurora/defaults]}}
```

What `cluster_name` do `orders` and `billing` get?

- a) `prod-aurora/defaults-cluster` for both, because the template is rendered once in the base
- **b) `prod-orders-cluster` and `prod-billing-cluster`** <-
- c) The literal template text, because templates in abstract components are never rendered
- d) `prod-aurora-cluster` for both, because `.atmos_component` holds the Terraform folder name

> **Explanation:** Templates in inherited vars are rendered for each derived component with that component's final
> context, so `.atmos_component` is `orders` or `billing` and `.vars.stage` is `prod`. The base is not rendered once
> and shared, an abstract base does not stop rendering in the components that inherit it, and `.atmos_component` is
> the Atmos component name, not the `aurora` folder.

---

### Question 36
<!-- objective: 4.3 fixture: q0166 -->

While migrating away from `settings.depends_on`, a team adds the new form to `app` but leaves the legacy entry in
place. The `dev` stack contains:

```yaml
components:
  terraform:
    vpc: {}
    dns: {}
    app:
      dependencies: {components: [{name: vpc}]}
      settings:
        depends_on: {1: {component: dns}}
    worker:
      settings:
        depends_on: {1: {component: dns}}
```

Which components does `atmos describe dependents dns -s dev` list?

- a) `app` and `worker`, because both forms are merged into one dependency list
- **b) Only `worker`, because `app` declares a Terraform entry in `dependencies.components`** <-
- c) Only `app`, because the new form also takes over the legacy entries of other components
- d) None, because a stack that mixes both forms has its dependency graph rejected

> **Explanation:** When a component declares at least one Terraform entry in `dependencies.components`, its legacy
> `settings.depends_on` is ignored by `describe dependents` and by Spacelift generation, so the edge from `app` to
> `dns` silently disappears. `worker` uses only the legacy form, which still works with a deprecation warning. The
> two forms are not merged and mixing them is not rejected, so move every edge to `dependencies.components`.

---

### Question 37
<!-- objective: 6.1 -->

An engineer switches accounts with `az login` or `gcloud`, or a CI token is rotated. With which TWO provider kinds
does the next Atmos run use the new principal or token without `atmos auth logout`, because Atmos never writes
their credentials to the keyring? (Select TWO)

- a) `aws/iam-identity-center`
- **b) `azure/cli`** <-
- c) `aws/saml`
- **d) `gcp/workload-identity-federation`** <-
- e) `azure/device-code`

> **Explanation:** `azure/cli` and `gcp/workload-identity-federation` read the Azure CLI session or the configured
> OIDC token source again on every authentication, and Atmos never persists their tokens, so a switched account or a
> rotated token is used on the next run. IAM Identity Center, SAML and device-code providers keep and reuse the
> sessions they obtain, so they are not re-resolved from the environment on every run.

---

### Question 38
<!-- objective: 3.7 -->

A directory `payments/` holds Terraform Stacks HCL: `component` blocks in `*.tfcomponent.hcl` and two deployments,
`dev` and `prod`, in `*.tfdeploy.hcl`. The Stack Adapter plugin is enabled. The team wants an Atmos stack `sandbox`
that sets its own `vars.cidr` and is not tied to any deployment. How should `sandbox` import the HCL?

- a) `tfdeploy://payments` without `deployment`, so Atmos picks the first deployment and the stack vars replace it
- b) `tfdeploy://payments` with `deployment: sandbox`, which creates a deployment from the stack's vars
- c) Through discovery alone, which creates a `sandbox` deployment from the Atmos stack name
- **d) `tfcomponent://payments`, which reads the components alone and binds `var.cidr` from the stack's vars** <-

> **Explanation:** A `tfcomponent://` import reads the component configuration independently of any deployment, and
> a direct reference such as `cidr = var.cidr` is filled from the importing Atmos stack's vars. A `tfdeploy://` import
> selects one existing deployment, and `deployment` may be omitted only when the directory declares exactly one.
> Discovery lists the deployments the HCL declares, named after them; it does not invent new ones.

---

### Question 39
<!-- objective: 1.2 -->

A platform group adopts Layered Stack Configuration with `layers/network.yaml`, `layers/data.yaml` and
`layers/compute.yaml`, imported by `deploy/dev.yaml` and `deploy/prod.yaml`. Which TWO benefits does the pattern
give? (Select TWO)

- **a) Different teams can own different layer files through `CODEOWNERS`** <-
- b) Atmos applies the layers in import order, so network is always deployed before compute
- c) Each layer file becomes its own Atmos stack with its own Terraform workspaces
- **d) A stack can import only the layers it needs, for example skipping observability in dev** <-
- e) Layers scope `overrides` automatically, so no override needs to name its layer

> **Explanation:** Layered configuration groups components by function, so teams can own layer files through
> `CODEOWNERS`, and each stack imports only the layers it needs. Layers are ordinary imports: they do not order
> deployments (dependencies between layers must be documented or declared), they are imported files rather than
> stacks, and they do not change how `overrides` are scoped.

---

### Question 40
<!-- objective: 5.3 -->

An engineer hot-patches `components/terraform/vpc/main.tf`, a vendored file, and leaves the `vpc` source in
`vendor.yaml` unchanged. `vendor.lock.enforcement` is not set. What does the next `atmos vendor pull` do?

- a) It refuses to run and names the drifted file until `--refresh-lock` is passed
- **b) It re-fetches `vpc`, prints one drift warning per package, and overwrites the patch** <-
- c) It skips `vpc` and keeps the patch, because the lock records local edits as intentional
- d) It merges the patch into the new copy, because the lock keeps the original checksums

> **Explanation:** The default lock enforcement is `warn`: a drifted package is re-fetched with one warning per
> package, so the local edit is lost. `strict` would refuse instead, and the lock records checksums to detect drift,
> not to keep or merge edits. To keep an intentional patch, the docs say to comment out or remove the component's
> source in `vendor.yaml` and document the divergence.

---
### Question 41
<!-- objective: 7.3 -->

A team considers adding `atmos doctor` to CI. Which THREE statements about what doctor does are true?
(Select THREE)

- **a) It reports templated imports and imports with `context` as not evaluated** <-
- b) It renders the Go templates in imported files so that it can check the result
- **c) It never reads remote state or runs executable YAML functions such as `!exec`** <-
- d) It authenticates through Atmos Auth to resolve `!store` values before a repair
- **e) It runs no hooks and no authentication flows while it checks the project** <-
- f) It fully replaces `atmos validate stacks` for runtime validation in CI

> **Explanation:** Doctor reads YAML only. It does not evaluate templates, remote imports, remote state, secrets or
> executable YAML functions, so templated and context imports are reported as not evaluated, and it runs no hooks or
> authentication flows. Because it skips that runtime work, full runtime validation still needs `atmos validate
> stacks`.

---

### Question 42
<!-- objective: 2.3 fixture: q0172 -->

The data team computes its tags once, in locals of its own manifest, and must stamp them on the Terraform components
it imports, without touching components that other teams own in the same stack:

```yaml
# stacks/teams/data.yaml
locals:
  team: data
  cost_center: "4200"
import: [catalog/rds]
```

`stacks/deploy/dev.yaml` imports `catalog/vpc` and then `teams/data`. Which change does that?

- a) Set `owner_team: "{{ .locals.team }}"` in the `vars` of `rds` in `catalog/rds.yaml`, which the team file imports
- b) Add global `vars` with `owner_team: "{{ .locals.team }}"` to the team file, since vars next to locals stay in that file
- **c) Add `terraform.overrides.vars` with `owner_team: "{{ .locals.team }}"` to the team file** <-
- d) None, because a local can be referenced only by the components defined inline in its own file

> **Explanation:** Templates in the team file can read its locals, and `terraform.overrides` applies to the Terraform
> components of the file and its imports, so `rds` gets `owner_team: data` and its `overrides` section shows the
> value, while `vpc` shows `overrides: {}`. Locals never cross imports, so a template in `catalog/rds.yaml` renders
> `<no value>`. Global `vars` in the team file are merged into the whole stack and reach every component, and a
> local is not limited to inline components, since any section of its file can use it.

---

### Question 43
<!-- objective: 4.4 fixture: q0173 -->

After a refactor, `event-bus` and `event-archive` in the `dev` stack depend on each other through
`dependencies.components`, and `atmos validate stacks` still passes. How can the team inspect the cycle?

- a) It cannot, because `list dependencies` fails on a cycle just like the execution graph
- b) Run `atmos describe dependents event-bus -s dev`, which adds a `cycle` field to its output
- **c) Run `atmos list dependencies event-bus --stack dev`, which marks every node that repeats** <-
- d) Run `atmos validate stacks --include-dependencies`, which fails and prints the cycle

> **Explanation:** `list dependencies` tolerates cycles and marks the repeated node with `(circular reference)` so the
> tree always ends, which makes it the tool for inspecting a cycle; the execution graph used by `terraform --affected`
> is the one that refuses cycles. `validate stacks` has no dependency-graph flag and passes here, and the
> `describe dependents` output has no `cycle` field.

---

### Question 44
<!-- objective: 1.4 fixture: q0174 -->

The team uses partial component configuration for Kafka clusters:

```yaml
# stacks/catalog/kafka/defaults.yaml
components:
  terraform:
    kafka:
      metadata: {component: msk/cluster}
      vars: {broker_count: 3, kafka_version: "3.5.1"}
# stacks/catalog/kafka/mixins/kafka-3-7.yaml
components:
  terraform:
    kafka:
      vars: {kafka_version: "3.7.0"}
```

The `dev` stack imports `catalog/kafka/defaults` and then `catalog/kafka/mixins/kafka-3-7`. What does
`atmos describe component kafka -s dev` show?

- a) The Terraform folder `kafka`, because the mixin defines `kafka` without `metadata.component`
- b) An error, because the mixin and the defaults both define a component named `kafka`
- **c) The Terraform folder `msk/cluster`, with `kafka_version: "3.7.0"` and `broker_count: 3`** <-
- d) The folder `msk/cluster` and `kafka_version: "3.5.1"`, because the defaults set it first

> **Explanation:** With partial component configuration, only the defaults manifest names the Terraform folder, and
> the version mixin is merged over it, so the merged `kafka` keeps `metadata.component: msk/cluster`, takes the mixin's
> `kafka_version` and keeps `broker_count` from the defaults. Defining parts of one component in several manifests is
> how the pattern works, and the later import wins for `kafka_version`.

---

### Question 45
<!-- objective: 3.4 -->

The org defaults set `terraform.providers.aws.default_tags.tags` with `Commit: !git.sha` and
`Stage: "{{ .vars.stage }}"`. Which TWO statements are true? (Select TWO)

- **a) Atmos resolves the function and the template, writes them to `providers_override.tf.json`, and the AWS provider applies the tags** <-
- b) Atmos rewrites each taggable resource block in the component's Terraform code to add the tags, the way a post-processing tagger would
- **c) For `azurerm` or `google` components, the docs suggest passing a `tags` map to the components through `vars`** <-
- d) Setting `default_tags` under `providers.azurerm` makes Atmos tag Azure resources the same way
- e) `!git.sha` is resolved once by `atmos vendor pull` and stored with the vendored component

> **Explanation:** `default_tags` is a feature of the Terraform AWS provider: Atmos renders templates and YAML
> functions in the merged `terraform.providers.aws` and writes the result to `providers_override.tf.json`, and the
> provider does the tagging. Atmos never edits resource blocks and implements no tagging of its own, so other providers
> use their own mechanisms and the docs suggest a `tags` map through `vars`. Functions such as `!git.sha` are resolved
> when the stack is processed, not at vendoring time.

---

### Question 46
<!-- objective: 6.1 -->

An organization has 60 AWS accounts and wants an Atmos identity for each of them, without maintaining IAM Identity
Center access in every account. Which design do the docs recommend?

- a) A permission-set identity per account, so that each account has its own SSO entry point
- **b) One central identity, with `aws/assume-role` identities chained from it via `via.identity`** <-
- c) `aws/assume-role` identities that set both `via.provider` and `via.identity`, for a fallback path
- d) Chains of at most two hops, with a separate provider for each account past the second hop

> **Explanation:** The auth best practices recommend role-assumption chains from a central account instead of SSO
> access to every account, and an `aws/assume-role` identity names its parent with `via.identity`. Chains can be
> arbitrarily deep, `via.provider` and `via.identity` are mutually exclusive, and circular chains are rejected.

---

### Question 47
<!-- objective: 1.2 -->

An Azure layout uses `name_template: "{{.vars.subscription}}-{{.vars.location}}"`. Terraform now warns about the
undeclared variables `subscription` and `location` in every component. What do the docs suggest?

- **a) Declare both as variables in the components, or set an explicit `name` in each stack file instead** <-
- b) Move both values under `env`, so that Atmos passes them as `TF_VAR_` variables Terraform tolerates
- c) Switch to `{subscription}-{location}` tokens, which read the context without needing `vars`
- d) Prefix both var names with an underscore, so that Atmos leaves them out of the generated varfile

> **Explanation:** Vars used by `name_template` are ordinary vars that Atmos also passes to Terraform, so the docs say
> to declare them as variables in the components, or to drop `name_template` and give each stack file an explicit
> `name`. Moving them to `env` removes them from `.vars`, which the template reads; `name_template` uses Go templates,
> not `{token}` placeholders; and Atmos has no underscore convention for skipping vars.

---

### Question 48
<!-- objective: 3.6 -->

Planfile storage is configured. The pull request job runs `atmos terraform plan vpc -s prod --ci`, and after the
merge the CI job runs `atmos terraform deploy vpc -s prod` with verification at its default. What does deploy apply?

- a) The stored planfile from the pull request job, replayed as the reviewed binary
- b) A fresh plan, applied without comparing it to the stored planfile
- c) The stored planfile, once `terraform show` confirms that it can still be read
- **d) A fresh plan, once the JSON plan-diff shows that it matches the stored plan** <-

> **Explanation:** In CI mode with planfile storage, `deploy` downloads the plan that `plan --ci` uploaded, makes a
> fresh plan and compares the two with the JSON plan-diff; on a match it applies the fresh plan, built with apply-time
> state and credentials, and on drift it fails by default. Replaying the stored binary needs `--from-plan` or
> `--planfile`, and verification is on unless it is turned off.

---

### Question 49
<!-- objective: 4.1 fixture: q0179 -->

The `dev` stack uses an S3 backend and contains:

```yaml
components:
  terraform:
    vpc:
      mocks: {vpc_id: vpc-mock}
    app:
      vars:
        vpc_id: !terraform.state vpc vpc_id
        zone_id: !terraform.state vpc '.zone_id // "Z-none"'
```

`vpc` is deployed, and its state holds `vpc_id = vpc-0abc`. A CI job with no cloud credentials runs
`atmos describe component app -s dev --use-mocks=always`. What does it show?

- **a) `vpc_id: vpc-mock` and `zone_id: Z-none`, without reading the S3 backend or the state** <-
- b) `vpc_id: vpc-0abc`, because a real value always wins over a mock when state exists
- c) `vpc_id: vpc-mock` and `zone_id: null`, because an undeclared mock resolves to `null`
- d) An error, because `zone_id` has no mock and the `always` mode allows no fallback at all

> **Explanation:** In `always` mode every lookup resolves from the producer's `mocks`, even when real state exists,
> and Atmos never initializes Terraform, authenticates or reads a backend, which keeps describe hermetic in CI. An
> output without a mock is an error in this mode unless the expression has a YQ `//` default, which supplies `Z-none`
> here. The mode must be written as `--use-mocks=always`; real state wins only in the default `fallback` mode.

---

### Question 50
<!-- objective: 2.3 -->

In the `prod` stack, `vpc`, `transit-gateway` and `dns` keep failing on provider-registry `GOAWAY` errors. They
share no base component, other components in the stack must not retry, and the policy must be written once. Where
should the `retry` configuration go?

- **a) Once as `overrides.retry` in a mixin that defines or imports the three network components** <-
- b) At the root of the `prod` stack manifest, so that every component in the stack inherits it
- c) On a shared abstract base component that the three network components inherit from
- d) On each of the three components, repeating the same `conditions` and `max_attempts`

> **Explanation:** The retry docs list four ways to share a policy, and only `overrides.retry` in a mixin works when
> the components share no base and the policy must cover part of a stack. A stack-root `retry` applies to every
> supported component in the stack, a shared abstract base works only when the components already share one, and
> per-component `retry` repeats the policy three times.

---

### Question 51
<!-- objective: 5.3 -->

The team removed the `legacy-vpn` source from `vendor.yaml` and ran `atmos vendor clean --component legacy-vpn`.
Since then, `atmos vendor verify` keeps reporting the component's files as missing. What should they have run?

- a) `atmos vendor clean --component legacy-vpn --force`, which also deletes its lock entries
- **b) `atmos vendor clean --component legacy-vpn --prune-lock`** <-
- c) `atmos vendor verify --component legacy-vpn --format json`, which drops entries it cannot find
- d) `atmos vendor pull --component legacy-vpn`, which removes sources missing from `vendor.yaml`

> **Explanation:** `vendor clean` keeps `vendor.lock.yaml` and all its entries by default, even with `--force`, so the
> orphaned entry keeps recording files that `vendor verify` then reports as missing. `--prune-lock` also forgets the
> lock entries of the cleaned components, and only the ones the selectors matched. `--force` only allows deleting
> modified files, `verify` only reports, and `pull` installs declared sources rather than pruning undeclared ones.

---

### Question 52
<!-- objective: 7.4 -->

A nightly CI job, with no interactive access to the runner, shows `atmos describe stacks` using far more memory
than expected. The team wants a heap profile saved as a CI artifact. Which invocation captures it?

- a) `atmos describe stacks --profile=heap`
- **b) `atmos describe stacks --profile-file=heap.prof --profile-type=heap`** <-
- c) `atmos describe stacks --profiler-enabled --profile-type=heap`
- d) `atmos describe stacks --profile-file=heap.prof`

> **Explanation:** `--profile-file` writes a pprof profile to a file instead of starting a server, and `--profile-type`
> selects `heap` (the default is `cpu`) and applies only together with `--profile-file`. `--profiler-enabled` starts
> an HTTP server on `localhost:6060` that a CI job cannot sample interactively, and `--profile` activates
> configuration profiles, not the profiler.

---

### Question 53
<!-- objective: 3.4 -->

A component sets these providers:

```yaml
providers:
  aws:
    region: us-east-1
  aws.dr:
    region: us-west-2
    alias: disaster
```

What does Atmos write to `providers_override.tf.json`?

- a) Two keys, `aws` and `aws.dr`, which Terraform reads as two separate providers
- b) An `aws` array whose second block has `alias: dr`, because the key suffix sets the alias
- c) Nothing, because the explicit `alias` conflicts with the alias derived from the key
- **d) An `aws` array: the plain block, then a block with `alias: disaster` and `region: us-west-2`** <-

> **Explanation:** Keys that share a base provider name are grouped into one JSON array, with the plain block first and
> the aliased blocks after it. The alias is derived from the text after the first dot only when the block does not set
> one, so the explicit `alias: disaster` wins, and a differing alias is not an error. The root module must still
> declare `provider "aws" { alias = "disaster" }` for Terraform to use the override.

---

### Question 54
<!-- objective: 1.6 -->

Which TWO statements match the Atmos guidance on code generation? (Select TWO)

- **a) Generating stack configuration for developer environments or SaaS tenants is fine, and the result is committed** <-
- **b) Generating provider blocks to iterate over many providers is a red flag; design components for one provider** <-
- c) Files written by the Atmos `generate` section should be committed and code-reviewed like hand-written code
- d) Generating Terraform component logic is the recommended way to scale components across many accounts
- e) Combining several child modules programmatically into one root module is preferred, since it reduces state count

> **Explanation:** The guidance reserves code generation for stack configuration such as developer environments and
> SaaS tenants, which should be committed, and calls generating providers to work around Terraform limitations a red
> flag. Files from the `generate` section are usually ignored and regenerated rather than reviewed, generating
> component logic is an emergency escape hatch, and programmatically combined child modules suggest the pieces should
> be separated by lifecycle.

---

### Question 55
<!-- objective: 2.6 fixture: q0185 -->

The `generate` section is set at three levels for the `ingest` component in `prod`:

```yaml
# stacks/catalog/lambda/defaults.yaml
components:
  terraform:
    lambda/defaults:
      metadata: {type: abstract, component: lambda}
      generate:
        context.auto.tfvars.json: {cost_center: data, tier: gold}
        locals.tf: {locals: {managed_by: Atmos}}
```

```yaml
# stacks/deploy/prod.yaml (imports catalog/lambda/defaults, sets vars.stage: prod)
terraform:
  generate:
    context.auto.tfvars.json: {owner: platform, cost_center: shared}
components:
  terraform:
    ingest:
      metadata: {inherits: [lambda/defaults]}
      generate:
        context.auto.tfvars.json: {tier: platinum}
```

What does the merged `generate` section of `ingest` contain?

- a) Only `context.auto.tfvars.json` with `tier: platinum`, because each level replaces the file
- b) Only `context.auto.tfvars.json`, with `owner: platform`, `cost_center: shared` and `tier: platinum`
- **c) Both files; the JSON file has `owner: platform`, `cost_center: data` and `tier: platinum`** <-
- d) Both files; the JSON file has `cost_center: shared`, because the stack-wide `generate` wins

> **Explanation:** `generate` entries deep-merge per file and per key across the stack-wide `terraform.generate`, the
> inherited base and the component itself, with the same precedence as `vars`. The component's `tier` wins, the
> inherited base's `cost_center` ranks above the stack-wide value, `owner` comes from the stack level, and the base's
> `locals.tf` is generated too. No level replaces a whole file.

---

### Question 56
<!-- objective: 4.1 fixture: q0186 -->

The `prod` stack manifest contains:

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-prod-tfstate
      key: terraform.tfstate
      region: us-east-2
      assume_role: {role_arn: "arn:aws:iam::111111111111:role/tfstate-read-write"}
  remote_state_backend_type: s3
  remote_state_backend:
    s3:
      assume_role: {role_arn: "arn:aws:iam::111111111111:role/tfstate-read-only"}
```

How do `!terraform.state` lookups against `vpc`, and Terraform runs of `vpc`, use this configuration?

- a) Lookups use only the `remote_state_backend` keys, so they fail without `bucket` and `region`
- b) Lookups and Terraform runs both use the read-only role, because the two sections are merged
- **c) Lookups use the bucket, key and region of `backend` with the read-only role; runs keep read-write** <-
- d) Lookups use both role ARNs, because the two `assume_role` maps are merged into a list

> **Explanation:** `remote_state_backend` is deep-merged over `backend`, so overriding only `assume_role.role_arn`
> keeps the bucket, key and region, and `!terraform.state` reads with the read-only role. Terraform itself keeps using
> the `backend` section with the read-write role, which gives reads least privilege. Maps merge key by key, so nothing
> becomes a list, and the merge result is used only for remote-state reads.

---

### Question 57
<!-- objective: 3.1 -->

Twelve stacks give `vpc` twelve different S3 buckets. A team runs `atmos terraform generate backends` without
`--file-template`, expecting one backend file per account. What does Atmos produce?

- a) One file per stack in `components/terraform/vpc`, each named after its stack
- b) An error, because the twelve stacks disagree on the bucket for one component
- c) One file in `components/terraform/vpc`, rewritten for each stack so the last one wins
- **d) One file in `components/terraform/vpc` from the first stack processed; the rest are skipped** <-

> **Explanation:** Without `--file-template`, the command writes one backend file into each Terraform component
> folder and skips that folder for every later stack, so only the first stack's backend is written. For per-account
> or per-stack files, pass `--file-template` with context tokens such as `{tenant}`, `{stage}` and `{component}`;
> `--format backend-config` writes `key = value` files for `-backend-config`.

---

### Question 58
<!-- objective: 1.4 -->

A company uses inline customization of imported defaults: catalog defaults are imported into `dev.yaml`,
`staging.yaml` and `prod.yaml`, with per-stage changes written inline. It is now adding a second OU and two more
regions. What do the docs point to?

- a) Keep the pattern, because imports remove the repetition of inline changes across regions
- b) Move to fully inline configuration, so that each stack manifest is self-contained
- c) Keep the pattern and add `overrides` in each regional stack to share the inline changes
- **d) Move to the Configuration Catalog, since inline changes would repeat per OU and region** <-

> **Explanation:** Inline customization fits a few environments with shared configuration, but with more than one
> organization, OU or region the inline customizations repeat in the stack manifests, and the docs point to the
> Configuration Catalog for multi-region, multi-account layouts. Imports do not deduplicate inline changes, fully
> inline configuration repeats even more, and per-stack `overrides` are still one copy per stack.

---

### Question 59
<!-- objective: 6.3 -->

A private repository's CI checks out the pull request with `fetch-depth: 1` and has no SSH key. `atmos describe
affected`, run without `--clone-target-ref` or `--repo-path`, cannot find `main`. What is the fix?

- **a) Fetch `main` into the local `.git` with a deeper clone, and keep the default mode** <-
- b) Add `--clone-target-ref=true`, which clones the private remote without any credentials
- c) Add `--repo-path=. --ref=main`, so that Atmos reads `main` from the working copy
- d) Add `--ssh-key` to the default mode, so that Atmos fetches the missing target ref

> **Explanation:** The default, recommended mode copies the local repository to a temporary directory and checks out
> the target ref from `.git`, so it needs no SSH credentials for a private repository, but the ref must already be in
> `.git`. `--clone-target-ref` clones the remote and needs access to it, `--repo-path` cannot be combined with `--ref`,
> and the SSH key flags are used for cloning, not by the default mode.

---

### Question 60
<!-- objective: 5.2 fixture: q0190 -->

`vendor.yaml` declares `vpc` (tags `[networking]`) and `rds` (tags `[data]`). The `dev` stack defines both
components, and only `components/terraform/vpc/` contains a `component.yaml`. What does
`atmos vendor pull --stack dev --dry-run` check?

- a) `vpc` and `rds` from `vendor.yaml`, because `--stack` filters the manifest's sources by stack
- b) `vpc` and `rds` from `vendor.yaml`, after a warning that `rds` has no `component.yaml`
- c) Only `rds`, because `vendor.yaml` sources take precedence over `component.yaml` for `--stack`
- **d) Only `vpc`, from its `component.yaml`, with a warning that its `vendor.yaml` entry is ignored** <-

> **Explanation:** `--stack` and `--labels` resolve components from stacks and install each one from its own
> `component.yaml`, ignoring a `vendor.yaml` entry for it with a warning and skipping components that have no
> `component.yaml`. `--tags` is the selector that filters `vendor.yaml` sources, and it composes with `--stack` to
> narrow the resolved set further; it is not how `--stack` picks components.

---

### Question 61
<!-- objective: 7.4 -->

A Terraform failure appears in CI about once a week. The team wants a structured record of each run that includes
the Terraform subprocess's own stdout and stderr, kept with the job. Which configuration does that?

- a) `diagnostics.enabled: true`, which writes events with output to a default file under `.atmos/`
- b) `logs.level: Trace`, which adds `process.output` events to the Atmos log file
- **c) `diagnostics.enabled: true`, a `diagnostics.file`, and `include_output: true`, keeping the file as an artifact** <-
- d) `diagnostics.file` alone, because setting a file path turns on both capture and output events

> **Explanation:** Capture needs both `enabled: true` and a non-empty `file`, and subprocess stdout and stderr are added
> as `process.output` events only with `include_output: true`, which defaults to `false`; events are masked before
> they are written, and the docs suggest collecting the JSONL file as a CI artifact. An empty `file` disables capture,
> a file path alone does not enable it, and the log level does not produce diagnostic events.

---

### Question 62
<!-- objective: 2.1 fixture: q0192 -->

Most components in `prod` share one workspace through stack-wide metadata, and a catalog trait gives a component a
workspace of its own:

```yaml
# stacks/catalog/vpc.yaml
components:
  terraform:
    vpc/defaults:
      metadata: {type: abstract, component: vpc}
      vars: {nat_gateway_count: 1}
    trait/own-workspace:
      metadata: {type: abstract, terraform_workspace_pattern: "{stage}-{component}"}
```

```yaml
# stacks/deploy/prod.yaml
import: [catalog/vpc]
vars: {stage: prod}
metadata:
  terraform_workspace_pattern: "{stage}"
components:
  terraform:
    vpc/blue: {metadata: {inherits: [trait/own-workspace, vpc/defaults]}}
    vpc/green: {metadata: {inherits: [vpc/defaults]}}
```

Which workspaces do `vpc/blue` and `vpc/green` get?

- a) `prod` for both, because stack-wide metadata in the stack manifest beats metadata inherited from a base
- b) `prod` for both, because `vpc/defaults` is listed after the trait and so resets its pattern
- c) `prod-vpc-blue` and `prod-vpc-green`, because Atmos appends the instance name for derived components
- **d) `prod-vpc-blue` and `prod`** <-

> **Explanation:** Metadata precedence runs from stack-wide `metadata`, through the `metadata.inherits` chain, to the
> component's own block, so the pattern `vpc/blue` inherits from the trait beats the stack-wide `{stage}`. The order
> in `inherits` only decides keys that more than one base sets, and `vpc/defaults` sets no pattern, so listing it last
> changes nothing. `vpc/green` keeps the stack-wide pattern; Atmos adds the instance name only when no workspace
> setting applies.

---

### Question 63
<!-- objective: 4.1 fixture: q0193 -->

The `dev` stack uses a local backend. The state of `vpc` exists and has only the output `vpc_id`; `dns` has never
been applied:

```yaml
components:
  terraform:
    vpc:
      backend: {local: {path: state/dev.state.json}}
    dns: {}
    app:
      vars:
        vpc_id: !terraform.state vpc vpc_id
        nat_gateway_ids: !terraform.state vpc nat_gateway_ids
    api:
      metadata: {component: app}
      vars:
        zone_id: !terraform.state dns zone_id
```

With `--error-mode=strict`, what does `atmos describe component` do for `app` and for `api`?

- **a) `app` gets `nat_gateway_ids: null`; `api` fails because the state of `dns` does not exist** <-
- b) Both fail, because strict mode treats a missing output and a missing state the same way
- c) `app` fails on the missing output, and `api` gets `zone_id: null` because `dns` has no state
- d) Both get `null`, because strict mode only changes how backend access errors are reported

> **Explanation:** `!terraform.state` treats the two misses differently: when the producer's state exists but lacks
> the output, the result is `null`, even in strict mode, while a state that does not exist is an error (in the
> default warn mode, describe shows `(computed)` instead). A YQ `//` default supplies a fallback value in either
> case.

---

### Question 64
<!-- objective: 3.6 -->

A nightly CI cleanup job runs `atmos terraform clean vpc -s dev` on a runner without a TTY. What happens?

- a) Everything is deleted, because without a terminal there is nobody to answer the prompt
- b) Only the varfile and planfile are deleted, because the other files need `--force`
- **c) It fails with `interactive confirmation not available` and deletes nothing; add `--force`** <-
- d) It waits for an answer on stdin until the job times out, and then deletes nothing

> **Explanation:** `clean` asks for confirmation before deleting, and without a TTY it returns an "interactive
> confirmation not available" error instead, so a CI job must pass `--force` (or `-f`), while `--dry-run` only lists
> the files. It neither proceeds silently nor deletes a subset, and it does not block waiting for input.

---

### Question 65
<!-- objective: 1.2 -->

A team on Basic Stack Organization (`deploy/dev.yaml`, `staging.yaml` and `prod.yaml`, with
`name_template: "{{.vars.stage}}"`) must now deploy `prod` to a second region for disaster recovery. Which pattern do
the docs point to?

- a) Layered Stack Configuration, which splits each stage file into network, data and compute layers
- **b) Multi-Region Configuration, which adds regions to this per-environment structure** <-
- c) Organizational Hierarchy, which adds tenants and teams above the stage files
- d) Keep Basic and add a `region` var to `prod.yaml`, since one file can describe both regions

> **Explanation:** Basic Stack Organization fits one account per environment in one region, and the docs map growth to
> other patterns: more regions to Multi-Region Configuration, teams or tenants to Organizational Hierarchy, and many
> components to Layered Stack Configuration. With `name_template` built from the stage alone, one prod file names a
> single stack, so it cannot hold a second regional copy of its components.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|---|--------|
| 1 | d | 2 | b | 3 | a,c,e | 4 | b | 5 | a,c |
| 6 | a | 7 | a,c,e | 8 | c | 9 | c | 10 | a |
| 11 | c | 12 | a | 13 | a | 14 | c | 15 | c |
| 16 | b | 17 | b,c | 18 | d | 19 | a | 20 | c |
| 21 | a | 22 | d | 23 | b | 24 | b | 25 | a |
| 26 | b | 27 | c | 28 | d | 29 | d | 30 | a |
| 31 | d | 32 | d | 33 | b | 34 | a | 35 | b |
| 36 | b | 37 | b,d | 38 | d | 39 | a,d | 40 | b |
| 41 | a,c,e | 42 | c | 43 | c | 44 | c | 45 | a,c |
| 46 | b | 47 | a | 48 | d | 49 | a | 50 | a |
| 51 | b | 52 | b | 53 | d | 54 | a,b | 55 | c |
| 56 | c | 57 | d | 58 | d | 59 | a | 60 | d |
| 61 | c | 62 | d | 63 | a | 64 | c | 65 | b |
