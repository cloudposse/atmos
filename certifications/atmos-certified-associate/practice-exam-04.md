# Atmos Certified Associate (ACA-001) - Practice Exam 4 - Full Exam Simulation (60 Questions)

## Exam Information

- **Time Limit:** 90 minutes
- **Passing Score:** 700/1000
- **Question Count:** 60
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

The studio's dev, test and live stack manifests each repeat the same twelve lines of `queue` settings, and only the
message retention differs between them. Following the Atmos approach, how should the team remove the repetition?

- **a) Move the shared settings to a catalog manifest that each stack imports and deep-merges** <-
- b) Generate the three stack manifests from one Go template with a script before each run
- c) Keep one stack manifest for all stages, with a list of stages under its global `vars`
- d) Move the shared settings to `atmos.yaml`, under a `defaults` section for components

> **Explanation:** Atmos keeps configuration DRY with imports and deep merging: the shared values live once in a
> catalog manifest, and each stage's stack imports it and sets only what differs. Atmos avoids code generation for
> this, one manifest cannot describe several stages through a list of stages, and `atmos.yaml` configures the CLI
> rather than holding component defaults.

---

### Question 2
<!-- objective: 2.2 fixture: q0182 -->

The catalog manifest `catalog/worker/defaults.yaml` sets these variables for the `worker` component:

```yaml
components:
  terraform:
    worker:
      vars:
        instance_type: c6i.large
        extra_flags: [--verbose, --trace]
```

The stack manifest `deploy/live.yaml` imports that catalog, sets `stage: live`, and sets `extra_flags: []` for the
same component. `atmos.yaml` keeps the default list merge strategy. What does
`atmos describe component worker -s live` show for `extra_flags`?

- a) `[--verbose, --trace]`, because an empty list is skipped during the merge
- b) An error, because an empty list cannot override a list that has items
- **c) An empty list, `[]`** <-
- d) `null`, because Atmos turns an empty list into a missing value

> **Explanation:** With the default replace strategy the later list replaces the earlier one, and an empty list is a
> list like any other, so it clears the inherited flags. Empty lists are not skipped, overriding a list with fewer
> items is allowed, and Atmos keeps the empty list instead of converting it to null.

---

### Question 3
<!-- objective: 3.2 -->

In the `live` stack, `queue-matches` and `queue-chat` both set `metadata.component: services/queue`, and no component
is named `services/queue`. A pull request changes only `components/terraform/services/queue/main.tf`. Which `live`
components does `atmos describe affected` report?

- a) None, because no stack manifest changed
- b) Only `queue-matches`, the first one defined
- c) A component named `services/queue`
- **d) Both `queue-matches` and `queue-chat`** <-

> **Explanation:** Describe affected checks the component folders first, and a changed file in a root module folder
> marks every Atmos component that runs that folder as affected, with the reason `component`. A code change counts
> even when no stack manifest changed, Atmos does not stop at the first component that uses the folder, and it reports
> the stack component names rather than the folder path.

---

### Question 4
<!-- objective: 1.2 -->

The studio's `atmos.yaml` sets `components.terraform.base_path: components/terraform`. One CI job must read the
Terraform root modules from `build/terraform` instead, without editing `atmos.yaml`. Which environment variable does
that?

- a) `ATMOS_BASE_PATH=build/terraform`
- **b) `ATMOS_COMPONENTS_TERRAFORM_BASE_PATH=build/terraform`** <-
- c) `ATMOS_TERRAFORM_COMPONENTS_DIR=build/terraform`
- d) `ATMOS_COMPONENTS_TERRAFORM_WORKING_DIR=build/terraform`

> **Explanation:** The environment variable `ATMOS_COMPONENTS_TERRAFORM_BASE_PATH` maps to
> `components.terraform.base_path` and replaces it for that run. The global
> `ATMOS_BASE_PATH` moves the root of every path, including the stacks, rather than only the Terraform folder, and
> the other two names are not Atmos settings.

---

### Question 5
<!-- objective: 2.3 -->

`atmos validate component worker -s live` must check the `worker` configuration against the JSON Schema
`schemas/worker.json`, without the engineer passing `--schema-path`. Under which key does the team configure this?

- a) `components.terraform.worker.vars.json_schema`
- b) `components.terraform.worker.metadata.validation`
- c) `components.terraform.worker.backend.validation`
- **d) `components.terraform.worker.settings.validation`** <-

> **Explanation:** The validate component command reads its JSON Schema and OPA policies from the component's
> `settings.validation` section when no schema is given on the command line. A key in `vars` is only a Terraform
> input, `metadata` does not accept a validation key, and `backend` configures where the state is stored.

---

### Question 6
<!-- objective: 4.3 -->

A reviewer needs two views: the chain of manifests that each stack imports, and the stacks in which at least one
component lists `production` in its `metadata.tags`. Which TWO commands produce them? (Select TWO)

- **a) `atmos list stacks --format tree --provenance`** <-
- b) `atmos list stacks --provenance`
- **c) `atmos list stacks --tags production`** <-
- d) `atmos list components --type production`
- e) `atmos describe stacks --sections imports --tags production`

> **Explanation:** The tree format of list stacks shows the import chain of each stack when `--provenance` is added,
> and `--tags` lists the stacks where any component carries one of the given tags. The `--provenance` flag works only
> with `--format tree`, so on its own it fails, the `--type` of list components selects `real`, `abstract` or `all`
> components rather than tags, and describe stacks has no `--tags` flag.

---

### Question 7
<!-- objective: 3.4 fixture: q0187 -->

The `live` stack manifest contains this configuration:

```yaml
metadata:
  locked: true
vars:
  stage: live
components:
  terraform:
    queue:
      vars: {fifo: false}
    cdn:
      metadata:
        locked: false
      vars: {price_class: PriceClass_100}
```

An engineer runs `atmos terraform apply queue -s live` and `atmos terraform apply cdn -s live`. What happens?

- a) Both applies run, because `locked` takes effect only in a component's `metadata`
- **b) The `cdn` apply runs, and the `queue` apply is refused because of the stack-wide lock** <-
- c) Both applies are refused, because the stack-wide lock wins over `locked: false`
- d) Both fail, because `metadata` cannot be set at the top level of a stack manifest

> **Explanation:** A stack-wide `metadata.locked` is a default that is deep-merged into every component's `metadata`,
> and the component's own `metadata` wins. So `queue` is locked and its apply is refused, while `cdn` opts out with
> `locked: false`. The stack-wide value does take effect, it does not override a component's own setting, and
> `locked` is one of the few `metadata` keys allowed at the top level of a manifest.

---

### Question 8
<!-- objective: 6.1 fixture: q0188 -->

The `test` stack manifest contains this configuration:

```yaml
vars:
  stage: test
env:
  MATCH_REGION: us-east-1
components:
  terraform:
    lobby:
      env:
        MATCH_REGION: eu-west-1
      vars:
        region: !env MATCH_REGION us-west-2
```

`MATCH_REGION` is not set in the operating system environment. What does `atmos describe component lobby -s test`
show for `region`?

- a) `us-east-1`, from the global `env` section of the stack
- b) `us-west-2`, because `!env` skips the `env` sections of stacks
- **c) `eu-west-1`, from the `env` section of the `lobby` component** <-
- d) An error, because the variable is set in two `env` sections

> **Explanation:** The `!env` function reads the component's merged `env` section, and that section follows the usual
> merge priority, so the component-level `eu-west-1` overrides the global `us-east-1`. The global value is only the
> lower layer of that merge, the default `us-west-2` applies only when no `env` section or OS variable has the
> name, and setting a key at two levels is normal merging rather than an error.

---

### Question 9
<!-- objective: 4.1 -->

In the `live` stack, `worker` declares `queue` in its `dependencies.components`. The team wants one command that plans
`worker` together with the components it depends on, prerequisites first. Which command does that?

- a) `atmos terraform plan worker -s live --include-dependents`
- **b) `atmos terraform plan --components worker -s live --include-dependencies`** <-
- c) `atmos terraform plan worker -s live --include-dependencies`
- d) `atmos terraform plan --all -s live --with-dependencies --components worker`

> **Explanation:** The `--include-dependencies` flag adds the prerequisites of the selected components and runs them in
> dependency order, and it needs a multi-component selection such as `--components worker`. With a single positional
> component Atmos rejects the flag, `--include-dependents` adds the components that depend on `worker` rather than its
> prerequisites, and there is no `--with-dependencies` flag.

---

### Question 10
<!-- objective: 2.4 fixture: q0190 -->

Every Terraform component in the `prod` stack must run with OpenTofu, except `legacy-dns`, which must keep running
`terraform`. Which configuration in the stack manifest does that?

- a) `command: tofu` in the global `vars`, and `command: terraform` in the `vars` of `legacy-dns`
- b) `terraform.command: tofu`, and `command: terraform` in the `settings` of `legacy-dns`
- c) `terraform.overrides.command: tofu`, and `command: terraform` on `legacy-dns`
- **d) `terraform.command: tofu`, and `command: terraform` on the `legacy-dns` component** <-

> **Explanation:** A `command` under the `terraform` key applies to every Terraform component, and a `command` set on
> one component is more specific and wins for that component. A `command` key inside `vars` or `settings` is only data
> and does not choose the binary, and a command in `terraform.overrides` has the highest priority, so it would switch
> `legacy-dns` to `tofu` as well.

---

### Question 11
<!-- objective: 1.3 fixture: q0191 -->

The studio's `atmos.yaml` sets only `stacks.name_pattern: "{tenant}-{stage}"` and no `name_template`. The manifest
`stacks/deploy/arcade/live.yaml` contains:

```yaml
vars:
  tenant: arcade
  environment: ue1
  stage: live
components:
  terraform:
    cdn:
      vars:
        price_class: PriceClass_100
```

Which argument selects this stack in `atmos terraform plan cdn`?

- a) `-s ue1-live`
- b) `-s arcade-ue1-live`
- **c) `-s arcade-live`** <-
- d) `-s live`

> **Explanation:** Each `name_pattern` token maps to the variable of the same name, so `{tenant}-{stage}` builds
> `arcade-live`. The `environment` variable is not part of this pattern, so it appears in no stack name, and the
> pattern uses both tokens rather than the stage alone.

---

### Question 12
<!-- objective: 3.3 fixture: q0192 -->

The `live` stack defines these components:

```yaml
components:
  terraform:
    worker/base:
      metadata:
        type: abstract
      vars:
        tags: {team: backend, tier: standard}
    worker-render:
      metadata:
        component: worker
        inherits: [worker/base]
      vars:
        tags: {tier: gpu, owner: render}
```

What is the value of `tags` for `worker-render`?

- a) `{tier: gpu, owner: render}`, because the component's own map replaces the inherited one
- b) `{team: backend, tier: standard, owner: render}`, because the base keeps its values
- **c) `{team: backend, tier: gpu, owner: render}`** <-
- d) An error, as both define `tags`

> **Explanation:** Atmos deep-merges the base component's sections into the derived one, so the two `tags` maps are
> merged key by key and the component's own value wins for `tier`. The inherited map is not replaced as a whole, the
> base does not win a conflict with the derived component, and a key defined at both levels is merged rather than
> rejected.

---

### Question 13
<!-- objective: 2.3 -->

The team configures the environment variables of the `cdn` component in its `env` section. Which TWO statements
about that section are true? (Select TWO)

- **a) A dotenv file reaches `env` only when the manifest loads it with `!include`** <-
- b) Atmos also writes every `env` value into the varfile as a Terraform input variable
- **c) Values in `env` can use Go templates, such as `/tmp/{{ .vars.stage }}-cdn.log`** <-
- d) Atmos adds a `.env` file found in the component folder to `env` automatically
- e) Keys in `env` must start with `TF_VAR_`, or Atmos drops them before Terraform runs

> **Explanation:** Atmos never loads dotenv files on its own, but `env: !include ./cdn.env` (or a YAML merge key with
> `!include`) parses one into key/value pairs, and `env` values are rendered as Go templates like other sections. The
> `env` values are not written to the varfile, a `.env` file in the component folder is ignored unless it is
> included, and `env` accepts any variable name, not only `TF_VAR_` ones.

---

### Question 14
<!-- objective: 2.5 fixture: q0194 -->

The top-level manifest `deploy/live.yaml` imports `teams/netcode` and sets `terraform.backend_type: s3` with the
bucket `studio-live-tfstate`. The netcode team wants its own state bucket for the components it imports:

```yaml
# teams/netcode.yaml
import:
  - catalog/queue
terraform:
  overrides:
    vars:
      owner: netcode
    backend:
      s3:
        bucket: netcode-tfstate
```

What does `atmos validate stacks` do?

- **a) Fails, because `backend` is not a section that `overrides` can hold** <-
- b) Passes, and `queue` keeps its state in `netcode-tfstate`
- c) Passes, and every component of `live` moves to the `netcode-tfstate` bucket
- d) Passes, and only components defined inline in `teams/netcode.yaml` move

> **Explanation:** The `overrides` sections accept keys such as `vars`, `env`, `settings`, `providers`, `hooks` and
> `command`, but not `backend`, so the stack schema rejects this manifest. A file-scoped backend change is not
> possible this way, so `queue` does not move to the team bucket, overrides never reach components outside the file
> and its imports, and they are not limited to inline components either.

---

### Question 15
<!-- objective: 3.5 -->

The `live` stack configures an S3 backend in the bucket `studio-live-tfstate`, but that bucket does not exist yet.
The team wants Atmos to create it, with versioning and encryption, before the first Terraform run of any component in
the stack. Which setting does that?

- a) `terraform.backend.s3.create_bucket: true` in the stack manifest
- **b) `terraform.provision.backend.enabled: true` in the stack manifest** <-
- c) `components.terraform.auto_generate_backend_file: true` in `atmos.yaml`
- d) `settings.backend.bootstrap: true` for each component in the stack

> **Explanation:** `provision.backend.enabled` tells Atmos to check that the configured backend exists before
> Terraform runs and to create it with secure defaults when it is missing, and setting it under `terraform` applies it
> to every Terraform component in the stack. `create_bucket` is not an Atmos backend key, generating the backend file
> only writes `backend.tf.json` and creates no bucket, and Atmos has no `settings.backend.bootstrap` key.

---

### Question 16
<!-- objective: 4.2 -->

An engineer wants the merged configuration of every component in the `live` stack, and of no other stack, in one
output. Which command does that?

- a) `atmos describe component '*' -s live`
- **b) `atmos describe stacks -s live`** <-
- c) `atmos list components -s live`
- d) `atmos describe stacks --components live`

> **Explanation:** The `--stack` flag of describe stacks limits the output to one stack, with the merged configuration
> of all its components. Describe component takes one real component name rather than a wildcard, list components
> prints component names without their configuration, and `--components` filters by component name, not by stack.

---

### Question 17
<!-- objective: 1.4 -->

An engineer runs `atmos describe config` from `/tmp/scratch`, which is not inside a Git repository. Neither that
folder nor any parent folder holds an `atmos.yaml`, no Atmos environment variable or config flag is set, there is no
system-wide Atmos configuration, and the engineer's home folder holds Atmos settings. Which file does Atmos load?

- a) None, it uses only its built-in defaults, because Atmos never reads files in the home folder
- b) `~/atmos.yaml`, because Atmos treats the home folder like one more parent folder in the search
- **c) `~/.atmos/atmos.yaml`, the per-user configuration file** <-
- d) `/usr/local/etc/atmos/atmos.yaml`, the only file Atmos reads outside a project

> **Explanation:** When no configuration is found in the current directory, the Git root or the parent folders, Atmos
> reads `~/.atmos/atmos.yaml` from the home folder. Atmos does read the home folder, but in its `.atmos` subfolder
> rather than `~/atmos.yaml`, and a system-wide file such as `/usr/local/etc/atmos/atmos.yaml` has the lowest
> precedence: when one exists, the home file is merged over it.

---

### Question 18
<!-- objective: 5.1 -->

The studio's `vendor.yaml` lists three sources with `component: cdn`, `component: queue` and `component: worker`, tagged
`edge`, `messaging` and `compute`. An engineer wants to download only the `cdn` source. Which command does that?

- a) `atmos vendor pull --stack cdn`
- b) `atmos vendor pull --everything --tags cdn`
- c) `atmos vendor diff --component cdn`
- **d) `atmos vendor pull --component cdn`** <-

> **Explanation:** The `--component` (`-c`) flag pulls only the named source from `vendor.yaml`. The `--stack` flag
> selects the components of a stack, not a source, `--tags cdn` matches no source because the tag of that source is
> `edge`, and `vendor diff` compares versions without downloading anything.

---

### Question 19
<!-- objective: 2.6 fixture: q0199 -->

The `live` stack manifest contains this configuration:

```yaml
locals:
  game: skyrun
  queue_prefix: "{{ .locals.game }}-{{ .vars.stage }}"
vars:
  stage: live
components:
  terraform:
    queue:
      vars:
        name: "{{ .locals.queue_prefix }}-matches"
```

An engineer wants to check the resolved value of `queue_prefix`, but the output of
`atmos describe component queue -s live` has no `locals` section. Which command prints the resolved locals of the stack?

- **a) `atmos describe locals -s live`** <-
- b) `atmos describe stacks -s live --sections locals`
- c) `atmos list vars queue -s live --format yaml`
- d) `atmos describe component queue -s live --query .locals`

> **Explanation:** The describe locals command prints the resolved locals of a stack, here `game: skyrun` and
> `queue_prefix: skyrun-live`. Locals are not passed to components, so they are not a section that describe stacks can
> select, listing vars shows only the component's variables, and querying `.locals` in the describe component output
> finds nothing.

---

### Question 20
<!-- objective: 3.6 fixture: q0200 -->

The stack `ew1-live` (`environment: ew1`, `stage: live`) defines a second instance of the `queue` root module:

```yaml
components:
  terraform:
    queue/replays:
      metadata:
        component: queue
        terraform_workspace_pattern: "{base-component}-{environment}-{stage}"
      vars: {fifo: true}
```

Which Terraform workspace does Atmos select for `queue/replays`?

- a) `ew1-live-queue-replays`, the default for a derived component
- b) `queue-replays-ew1-live`, with the Atmos component name
- c) `ew1-live`
- **d) `queue-ew1-live`** <-

> **Explanation:** A pattern replaces the default workspace name, and its `{base-component}` token is the Terraform
> component that `metadata.component` points to, here `queue`. The stack name joined with the component name is the
> default only when no workspace key is set, the Atmos component name `queue/replays` is what the `{component}` token
> would insert, and the plain stack name is the default workspace of the `queue` component itself.

---

### Question 21
<!-- objective: 4.5 -->

A CI job runs many Atmos commands. For all of them it must run from the `infra` folder, log at the Debug level and
activate the `ci` profile, without adding flags to each command. Which THREE environment variables do this?
(Select THREE)

- **a) `ATMOS_CHDIR=infra`** <-
- b) `ATMOS_WORKING_DIR=infra`
- **c) `ATMOS_LOGS_LEVEL=Debug`** <-
- d) `ATMOS_LOG_LEVEL=Debug`
- **e) `ATMOS_PROFILE=ci`** <-
- f) `ATMOS_PROFILES=ci`

> **Explanation:** Each global flag has an environment variable: `ATMOS_CHDIR` matches `--chdir`, `ATMOS_LOGS_LEVEL`
> matches `--logs-level`, and `ATMOS_PROFILE` matches `--profile` (it accepts a comma-separated list). A flag on the
> command line still wins over its variable. The names with `WORKING_DIR`, a singular `LOG_LEVEL` or a plural
> `PROFILES` are not read by Atmos, so they have no effect.

---

### Question 22
<!-- objective: 6.3 -->

The `lobby` component reads the `endpoint` output of `leaderboard` in the same stack, but `leaderboard` has not been
provisioned yet. The team wants `atmos terraform plan lobby -s test` to use `localhost:8080` until it exists. Which
expression does that?

- a) `!terraform.state leaderboard .endpoint ?? "localhost:8080"`
- **b) `!terraform.state leaderboard .endpoint // "localhost:8080"`** <-
- c) `!terraform.state leaderboard .endpoint --default localhost:8080`
- d) `!terraform.state leaderboard .endpoint || "localhost:8080"`

> **Explanation:** The last argument is a YQ expression, and the YQ alternative operator `//` supplies a default that
> Atmos uses when the component has no state yet or the output is missing. The `??` and `||` operators are not YQ's
> default operator, and the function takes no CLI-style flags such as `--default`.

---

### Question 23
<!-- objective: 1.5 -->

The studio's `.tool-versions` file pins `terraform 1.9.8`, and `toolchain.install` is not set in `atmos.yaml`. That
Terraform version is not installed yet. What happens when an engineer runs `atmos terraform plan worker -s dev`?

- **a) Atmos installs Terraform 1.9.8 and runs the plan with it** <-
- b) Atmos runs the plan with the `terraform` binary found first on the system `PATH`
- c) Atmos stops with an error that asks the engineer to run `atmos toolchain install`
- d) Atmos installs every tool listed in `.tool-versions` before it runs the plan

> **Explanation:** The default install policy, `auto`, installs the executable a component run needs when
> `.tool-versions` pins it, so the plan uses Terraform 1.9.8. Falling back to the system `PATH` and failing with a hint
> are behaviors of stricter policies, and installing every listed tool for a component run is what the `always`
> policy does.

---

### Question 24
<!-- objective: 2.1 fixture: q0204 -->

The file `deploy/live/_defaults.yaml` sets `stage: live` in its `vars` and sets `settings.context.region_mixin` to
`ap-northeast-1`. Both `mixins/region/ap-northeast-1.yaml` and `mixins/region/us-east-1.yaml` exist. Templates keep
their default settings, and the manifest `deploy/live/an1.yaml` contains:

```yaml
import:
  - ./_defaults
  - mixins/region/{{ .settings.context.region_mixin }}
  - catalog/matchmaker
```

What does Atmos do with the second import?

- a) It fails, because Go templates are not allowed in the path of an import
- **b) It imports `mixins/region/ap-northeast-1`, using the value set by the earlier import** <-
- c) It skips the entry, because `settings` values exist only after the stack is merged
- d) It looks for a file named `{{ .settings.context.region_mixin }}.yaml` and reports it missing

> **Explanation:** Import paths are rendered as Go templates, and the template data includes the `settings`, `vars`
> and `env` set by the imports listed earlier in the same manifest, so the value from `./_defaults` picks the mixin.
> Templates in import paths are allowed, the value does not have to wait for the final merge because an earlier
> import set it, and the path is used literally only when templating is turned off.

---

### Question 25
<!-- objective: 3.1 -->

The `cdn` root module declares the `aws` provider in its `providers.tf`. Only in the `live` stack, that provider must
assume a different IAM role, so the live stack sets `components.terraform.cdn.providers.aws.assume_role.role_arn`. What
does Atmos do with this `providers` section when it runs Terraform for `cdn`?

- a) It passes the role to Terraform as a `-var` flag named `providers`
- b) It rewrites the `provider` block in `providers.tf` with the new role
- c) It adds a `providers` input variable to the varfile of the component
- **d) It writes `providers_override.tf.json` to the component folder with the merged settings** <-

> **Explanation:** Atmos deep-merges the `providers` sections of the stack and writes the result to
> `providers_override.tf.json` in the component folder, and Terraform's override files then replace the matching
> settings of the `provider` block. The provider settings are not Terraform variables, so they are neither passed with
> `-var` nor added to the varfile, and Atmos never edits the `.tf` files that people write.

---

### Question 26
<!-- objective: 4.4 fixture: q0206 -->

The stack name template is `{{ .vars.stage }}`, and the manifests `deploy/test.yaml` and `deploy/test-extras.yaml`
both set `stage: test`. After a copy and paste, both define the `leaderboard` component with exactly the same
configuration, `vars: {read_capacity: 5}`. What does `atmos validate stacks` report?

- a) An error that `leaderboard` in stack `test` is defined in more than one top-level manifest
- **b) No error, because the two definitions of `leaderboard` in the stack `test` are identical** <-
- c) An error that two top-level manifests cannot render the same stack name `test`
- d) An error that the manifest `test-extras.yaml` does not match `included_paths`

> **Explanation:** Atmos reports a component defined in more than one top-level manifest of a stack only when the
> configurations differ, because then it cannot decide which one to use, so identical copies pass validation. Several
> top-level manifests may produce the same stack name, and both files match the included paths. Removing the copy is
> still good practice, so that a later edit to one file does not create a conflict.

---

### Question 27
<!-- objective: 2.2 fixture: q0207 -->

The catalog `catalog/cdn.yaml` sets `price_class: PriceClass_All` and `default_ttl: 3600` in the `vars` of `cdn`.
The stack manifest `deploy/live.yaml` lists its `import` section at the end of the file:

```yaml
vars:
  stage: live
components:
  terraform:
    cdn:
      vars:
        price_class: PriceClass_200
import:
  - catalog/cdn
```

What is `price_class` for `cdn` in the `live` stack?

- a) `PriceClass_All`, because the `import` section is merged at the place it appears
- b) An error, because `import` must be the first key of a stack manifest
- c) `PriceClass_All`, because imported values override the importing file
- **d) `PriceClass_200`, because imports are merged first wherever they are listed** <-

> **Explanation:** Atmos always merges a manifest's imports first and then applies the manifest's own sections on top,
> so the position of the `import` key in the file does not matter. YAML keys have no merge order of their own, the
> `import` key may appear anywhere in the file, and imported values never override the importing manifest.

---

### Question 28
<!-- objective: 3.7 -->

The studio plans its tooling around native Atmos component types. Which TWO pairings of a task and a component type are
correct? (Select TWO)

- **a) Packer components, to build the machine image of the game servers** <-
- b) Helmfile components, to create the S3 bucket behind the `cdn`
- **c) Ansible components, to run playbooks that configure existing hosts** <-
- d) Packer components, to deploy Helm releases into the Kubernetes cluster
- e) Terraform components, to build container images for the `worker`

> **Explanation:** Packer components build machine images, and Ansible components run playbooks for configuration
> management. Cloud resources such as an S3 bucket are Terraform work rather than Helmfile work, Helm releases are
> deployed by Helmfile or Helm components, and container images are built by container components.

---

### Question 29
<!-- objective: 4.2 -->

The `worker` component sets `queue_url: !terraform.state queue .queue_url`. An engineer wants to describe `worker` in
the `live` stack without reading any Terraform state, and to see every YAML function as written in the manifest.
Which command does that?

- a) `atmos describe component worker -s live --process-templates=false`
- b) `atmos describe component worker -s live --skip-state`
- **c) `atmos describe component worker -s live --process-functions=false`** <-
- d) `atmos describe stacks -s live --components worker --sections functions`

> **Explanation:** Setting `--process-functions=false` turns off all Atmos YAML functions, so the output shows
> `!terraform.state` and the other functions as written and no state is read. Turning off Go templates still runs the
> YAML functions, there is no `--skip-state` flag, and `functions` is not a component section of describe stacks.

---

### Question 30
<!-- objective: 5.2 -->

The studio has several workflow manifests under `stacks/workflows/`, and only `backend.yaml` defines a workflow named
`deploy-backend`. An engineer runs `atmos workflow deploy-backend -s live` without `--file`. What happens?

- a) Atmos fails, because `--file` is required to run a named workflow
- **b) Atmos finds `deploy-backend` in `backend.yaml`, as no other file defines it** <-
- c) Atmos looks only for a manifest named `deploy-backend.yaml` and fails
- d) Atmos runs every workflow in every manifest under `stacks/workflows/`

> **Explanation:** When `--file` is omitted, Atmos searches all workflow manifests and runs the workflow if its name
> is unique. Only when several files define the same name does it ask which one to use, or fail and list the files
> in CI. The `--file` flag is optional, the manifest name does not have to match the workflow name, and Atmos runs
> only the named workflow.

---

### Question 31
<!-- objective: 6.4 fixture: q0211 -->

The stack manifest `deploy/ue1-live.yaml` sets `environment: ue1` and `stage: live` in its global `vars`, and the stack
is named `ue1-live`. It defines this component:

```yaml
components:
  terraform:
    cdn/assets:
      metadata:
        component: cdn
      vars:
        tags:
          ManagedBy: "{{ .atmos_component }}@{{ .atmos_stack }}"
```

What is `tags.ManagedBy` for `cdn/assets` in this stack?

- a) `cdn@ue1-live`, from the Terraform folder in `metadata.component`
- b) `<no value>@<no value>`, as templates can read only `vars` keys
- **c) `cdn/assets@ue1-live`** <-
- d) `cdn/assets@deploy/ue1-live`, the path of the stack manifest

> **Explanation:** Stack templates are rendered with everything that `atmos describe component` returns as context,
> so `.atmos_component` is the Atmos component name and `.atmos_stack` is the stack name. The Terraform folder from
> `metadata.component` is a different value, templates are not limited to `vars`, and the manifest path is
> `.atmos_stack_file`, not `.atmos_stack`.

---

### Question 32
<!-- objective: 1.1 -->

The studio's network rarely changes, while the backend team deploys the `matchmaker` service several times a day. How
should the studio split this infrastructure into Atmos components?

- **a) As separate `network` and `matchmaker` components, so matchmaker changes never plan the network** <-
- b) As one component for both, so that a single plan shows every change in a stage
- c) As one component per stage, holding both the network and the matchmaker
- d) As one shared component with separate stacks for the network and the matchmaker

> **Explanation:** Things that change at different rates, or that different teams own, belong in separate components,
> so each can be planned and applied without risking the other. One combined component puts the network in every
> matchmaker plan, a component per stage defeats reuse across stages, and stacks configure components rather than
> splitting the code inside one.

---

### Question 33
<!-- objective: 2.5 fixture: q0213 -->

The `live` stack manifest contains this configuration:

```yaml
vars:
  stage: live
terraform:
  overrides:
    vars:
      tags:
        tier: critical
components:
  terraform:
    worker:
      vars:
        tags:
          team: backend
          tier: standard
```

What is `tags` for `worker`?

- a) `{tier: critical}`, because an override replaces the whole `tags` map
- **b) `{team: backend, tier: critical}`, with the maps merged key by key** <-
- c) `{team: backend, tier: standard}`, as overrides skip maps
- d) An error, because an override must repeat every key of the map it changes

> **Explanation:** Atmos deep-merges `overrides.vars` into the component's `vars` with the highest priority, so the
> override changes `tier` and the `team` key stays. An override does not replace the whole map, it applies to map
> values as well as scalars, and it does not need to repeat the keys it leaves unchanged.

---

### Question 34
<!-- objective: 3.4 -->

The Packer component `game-ami` in the `test` stack sets `metadata.locked: true`. An engineer runs
`atmos packer validate game-ami -s test` and then `atmos packer build game-ami -s test`. What happens?

- a) Both are refused, because a lock blocks every Packer command for the component
- **b) The validate runs, and the build is refused because it would create a new image** <-
- c) Both run, because `metadata.locked` applies only to Terraform components
- d) The build runs, and Atmos marks the image that it creates as locked

> **Explanation:** For Packer components, only `build` creates something outside the repository, so a locked component
> refuses the build with an error while read-only commands such as validate and inspect still run. The lock does not
> block every command, it is not limited to Terraform components, and it never tags the images that Packer builds.

---

### Question 35
<!-- objective: 1.3 -->

The studio keeps its top-level stack manifests under `stacks/deploy/`, with shared `_defaults.yaml` files at several
levels of that folder. Which TWO settings in the `stacks` section of `atmos.yaml` make Atmos treat only the real
manifests under `deploy` as top-level stacks? (Select TWO)

- **a) `included_paths`, with a recursive glob for the files under `deploy`** <-
- **b) `excluded_paths`, with a glob that matches every `_defaults.yaml` file** <-
- c) `name_pattern`, with a pattern that leaves out files named `_defaults`
- d) `base_path`, pointed at a `_defaults` folder inside `stacks/deploy`
- e) `inherit`, with `metadata: false` so that defaults are not inherited

> **Explanation:** The `included_paths` globs choose the top-level manifests, and `excluded_paths` removes the
> `_defaults.yaml` files from that set, so they can only be imported. A name pattern decides how stacks are named, not
> which files are stacks, pointing the base path at a defaults folder hides the real manifests, and `inherit` controls
> metadata inheritance.

---

### Question 36
<!-- objective: 4.1 -->

In the `test` stack, every networking component sets `settings.tier: network`. The team wants to plan only those
components, with one command. Which command does that?

- a) `atmos terraform plan --tags network -s test`
- b) `atmos terraform plan --components tier=network -s test`
- **c) `atmos terraform plan --query '.settings.tier == "network"' -s test`** <-
- d) `atmos terraform plan --all -s test --sections settings.tier=network`

> **Explanation:** The `--query` flag selects the components whose configuration makes the YQ expression true, and
> every section, including `settings`, is available to it. The `--tags` flag matches `metadata.tags` rather than
> settings, `--components` expects component names, and `--sections` is a describe stacks flag, not a plan selector.

---

### Question 37
<!-- objective: 2.2 fixture: q0217 -->

The catalog `catalog/worker/defaults` sets `labels: {team: backend, tier: standard}` in the `vars` of `worker`. To
drop those labels in one stack, an engineer writes the stack manifest `deploy/ew1-test.yaml`:

```yaml
import:
  - catalog/worker/defaults
vars:
  environment: ew1
  stage: test
components:
  terraform:
    worker:
      vars:
        labels: {}
```

What is `labels` for `worker` in `ew1-test`?

- **a) `{team: backend, tier: standard}`, because an empty map adds no keys** <-
- b) `{}`, because the stack's empty map replaces the imported map
- c) `null`, because an empty map removes the key from the merged `vars`
- d) An error, because an imported map cannot be set to an empty map

> **Explanation:** Maps are deep-merged key by key, so an empty map contributes no keys and the imported labels stay
> unchanged. The empty map does not replace the imported map as a whole, it does not turn the value into null, and
> writing an empty map is valid; removing the inherited key needs the `!unset` tag instead.

---

### Question 38
<!-- objective: 3.5 fixture: q0218 -->

The `live` stack sets `terraform.backend_type: remote`, so its Terraform components keep their state in HCP
Terraform. Other components must read that state from the S3 bucket `skyrun-live-tfstate` in `us-east-1` instead,
while the components themselves keep using HCP Terraform. Which addition to the `live` stack manifest does that?

- **a)** <-
```yaml
terraform:
  remote_state_backend_type: s3
  remote_state_backend:
    s3:
      bucket: skyrun-live-tfstate
      region: us-east-1
```
- b)
```yaml
terraform:
  backend:
    remote_state:
      s3:
        bucket: skyrun-live-tfstate
        region: us-east-1
        encrypt: true
```
- c)
```yaml
terraform:
  remote_state_backend:
    type: s3
    bucket: skyrun-live-tfstate
    region: us-east-1
```
- d)
```yaml
settings:
  remote_state_backend_type: s3
  remote_state_backend:
    s3:
      bucket: skyrun-live-tfstate
      region: us-east-1
```

> **Explanation:** `remote_state_backend_type` and `remote_state_backend` describe how other components read this
> state, separately from the `backend` that Terraform writes to, and under `terraform` they apply to every Terraform
> component of the stack. A `remote_state` key inside `backend` is not read by Atmos, a `type` key does not set the
> type, so the remote state backend stays `remote` and Atmos stops with a mismatch error, and Atmos does not read
> backend sections from `settings`.

---

### Question 39
<!-- objective: 4.3 fixture: q0219 -->

The `test` stack defines the abstract component `worker/defaults` and the real component `worker`, which inherits from
it. The command `atmos list components` shows only `worker`. Which command also lists `worker/defaults`?

- a) `atmos list components --enabled=false`
- b) `atmos list stacks --component worker/defaults`
- **c) `atmos list components --type all`** <-
- d) `atmos describe stacks --component-types abstract`

> **Explanation:** The list components command shows real components by default, and `--type all` adds the abstract
> ones. The `--enabled` filter is about `metadata.enabled`, list stacks prints stack names, and `--component-types`
> filters by component kind, such as `terraform`, not by abstract or real.

---

### Question 40
<!-- objective: 6.2 fixture: q0220 -->

The file `config/matchmaking.yaml` sits under the project's base path:

```yaml
max_players: 64
build_id: !exec echo 1234
```

The manifest `stacks/deploy/live.yaml` sets `matchmaking: !include config/matchmaking.yaml` in the `vars` of the
`matchmaker` component. What value does `matchmaking` get?

- **a) `max_players: 64` and `build_id: "echo 1234"`** <-
- b) `max_players: 64` and `build_id: 1234`, as included files run their functions
- c) An error, because an included file cannot contain YAML function tags
- d) The whole file as one string, because a tag stops `!include` from parsing it

> **Explanation:** Content loaded with `!include` is data: YAML functions inside the included file are not evaluated,
> so the tag is dropped and its argument stays as the string `echo 1234`. The functions in the file run only when the
> include ends with the `| eval` option, the tags do not cause an error, and a `.yaml` file is still parsed into a map.

---

### Question 41
<!-- objective: 1.2 fixture: q0221 -->

The studio keeps `atmos.yaml` at the repository root, its Terraform root modules in `infra/terraform/<component>`,
and its stack manifests in `infra/stacks`. The other `stacks` settings are already configured. Which `atmos.yaml`
matches this layout?

- a)
```yaml
base_path: "."
components:
  terraform:
    base_path: "terraform"
stacks:
  base_path: "stacks"
```
- b)
```yaml
base_path: "./infra"
components:
  terraform:
    base_path: "infra/terraform"
stacks:
  base_path: "infra/stacks"
```
- c)
```yaml
base_path: "./infra"
terraform:
  base_path: "terraform"
stacks:
  base_path: "stacks"
```
- **d)** <-
```yaml
base_path: "./infra"
components:
  terraform:
    base_path: "terraform"
stacks:
  base_path: "stacks"
```

> **Explanation:** The component and stack base paths are relative to the global `base_path`, so `./infra` plus
> `terraform` and `stacks` gives the two folders. A base path of `.` points both folders at the repository root,
> repeating `infra` in the sub-paths doubles it, and the Terraform base path belongs under `components.terraform`, not
> under a top-level `terraform` key.

---

### Question 42
<!-- objective: 5.3 -->

A team adds `atmos drain` as a custom command. Which THREE keys can its entry under `commands` in `atmos.yaml` use?
(Select THREE)

- **a) `arguments`, for positional values such as the stage** <-
- **b) `flags`, for long and short options such as `--region`** <-
- **c) `steps`, for the commands that the custom command runs** <-
- d) `vars`, for the Terraform variables of the drained component
- e) `sources`, for the remote scripts that Atmos downloads first
- f) `workflows`, for the named runbooks that the command defines

> **Explanation:** A custom command declares positional `arguments`, `flags`, and the `steps` it runs. Terraform
> variables belong in stack manifests, `sources` is a key of the vendoring manifest, and workflows are defined in
> workflow manifests, although a step can call one.

---

### Question 43
<!-- objective: 4.4 fixture: q0223 -->

The studio keeps its own Atmos manifest JSON Schema in `schemas/atmos-manifest.json`, which requires the `vars` of
every manifest to set `team`. Every run of `atmos validate stacks`, by any engineer or CI job, must use it without
extra flags or environment variables. What should the team add to `atmos.yaml`?

- a) `stacks.schema: schemas/atmos-manifest.json`
- b) `validate.stacks.schema_path: schemas/atmos-manifest.json`
- **c) `schemas.atmos.manifest: schemas/atmos-manifest.json`** <-
- d) `settings.validation.manifest: schemas/atmos-manifest.json`

> **Explanation:** The `schemas.atmos.manifest` setting replaces the bundled manifest schema for every validate stacks
> run, and a relative path is resolved from the base path, so a manifest whose `vars` lack `team` now fails. The
> same override is available per run with `ATMOS_SCHEMAS_ATMOS_MANIFEST` or `--schemas-atmos-manifest`. The `stacks`
> and `validate` sections have no manifest schema key, and `settings.validation` configures component validation in
> stack manifests.

---

### Question 44
<!-- objective: 2.6 fixture: q0224 -->

The `test` stack manifest contains:

```yaml
vars:
  stage: test
locals:
  game: skyrun
  title: '{{ .locals.game | upper }}'
  log_level: '{{ if eq .vars.stage "live" }}warn{{ else }}debug{{ end }}'
components:
  terraform:
    lobby:
      vars:
        name: "{{ .locals.title }}-lobby"
        log_level: "{{ .locals.log_level }}"
```

What does `atmos describe component lobby -s test` show for `name` and `log_level`?

- a) `name: skyrun-lobby` and `log_level: warn`, as locals skip functions and branches
- b) An error, because locals accept only plain values and references to other locals
- c) The template text for both values, because locals are rendered only in `vars`
- **d) `name: SKYRUN-lobby` and `log_level: debug`** <-

> **Explanation:** Locals are Go templates with the Sprig and Gomplate functions, so `upper` turns `skyrun` into
> `SKYRUN`, and the conditional sees `stage: test` from the same file and picks `debug`. Functions and conditionals are
> evaluated rather than skipped, locals are not limited to plain values, and they are rendered before `vars` use them.

---

### Question 45
<!-- objective: 3.2 -->

A stack defines a component named `queue-chat` without `metadata.component`. The only root module folder is
`components/terraform/queue`. What happens when an engineer runs `atmos terraform plan queue-chat -s live`?

- a) Atmos runs `components/terraform/queue`, the closest match to the component name
- b) Atmos creates an empty `components/terraform/queue-chat` folder and plans nothing
- **c) Atmos fails, because it looks for the root module in `components/terraform/queue-chat`** <-
- d) Atmos prompts the engineer to pick a root module folder from a list

> **Explanation:** Without `metadata.component`, the component name is also the folder name, and Atmos reports that
> `queue-chat` points to a Terraform component that does not exist. Atmos does no prefix matching, it does not create
> an empty root module for a plain local component, and it does not prompt for a folder.

---

### Question 46
<!-- objective: 4.5 -->

The studio's CI runner exports `ATMOS_FORCE_COLOR=true` for every job. One job saves the output of a describe command
as a review artifact and needs it as plain text, without ANSI color codes. Which command does that?

- **a) `atmos describe component cdn -s live --no-color`** <-
- b) `atmos describe component cdn -s live --logs-color=false`
- c) `atmos describe component cdn -s live --plain`
- d) `atmos describe component cdn -s live --force-tty=false`

> **Explanation:** The global `--no-color` flag (or `NO_COLOR`) has the highest color precedence, so it turns color off
> even when `--force-color` or `ATMOS_FORCE_COLOR` is set. The `--logs-color=false` flag only affects the log lines,
> turning off forced TTY mode leaves forced color in place, and Atmos has no `--plain` flag.

---

### Question 47
<!-- objective: 5.3 fixture: q0227 -->

The studio's `atmos.yaml` defines this custom command:

```yaml
commands:
  - name: drain
    description: Drain the worker queue of one stage.
    arguments:
      - name: stage
        description: Stage to drain
        required: true
      - name: region
        description: Region to drain, all regions when omitted
        required: false
    steps:
      - "echo Draining {{ .Arguments.stage }} {{ .Arguments.region }}"
```

An engineer runs `atmos drain live` and passes no region. What happens?

- a) The command fails, because every declared argument must be passed
- b) The value `live` fills `region`, because arguments are matched from the right
- c) The step runs with `region` set to `<no value>`, the template default
- **d) The step runs, and `{{ .Arguments.region }}` is an empty string** <-

> **Explanation:** An argument with `required: false` and no `default` may be omitted, and its value in
> `{{ .Arguments.<name> }}` is then an empty string, which is why `atmos drain --help` shows it as `[region]` next
> to `<stage>`. Only required arguments without a default make the command fail, arguments are matched by position from
> the left, and Atmos sets the omitted value to an empty string rather than leaving it undefined.

---

### Question 48
<!-- objective: 6.1 fixture: q0228 -->

The `cdn` component in the `live` stack sets several variables with `!exec`, each calling a slow lookup script, and
Atmos runs them one after another. The team wants up to four of them to run at the same time, without changing the
stack manifests. What should it add?

- a) `settings.exec.parallel: true` in each stack manifest that uses `!exec`
- b) `max_concurrency: 4` next to each `!exec` tag in the `vars` of `cdn`
- c) A `--max-concurrency 4` flag on every `atmos describe component` run
- **d) `settings.functions.exec.max_concurrency: 4` in `atmos.yaml`** <-

> **Explanation:** The `settings.functions.exec.max_concurrency` key in `atmos.yaml` sets how many `!exec` calls can
> run at once, and it defaults to `1`, which keeps them serial, while the stack entries stay unchanged. The limit is
> not a stack manifest setting or an argument of each tag, and `atmos describe component` has no flag that sets it.

---

### Question 49
<!-- objective: 5.2 -->

Which TWO statements about Atmos workflows are true? (Select TWO)

- **a) The steps of a workflow run one after another, in the order they are listed** <-
- b) Workflows are defined as entries in the `commands` section of `atmos.yaml`
- **c) The `--file` value is relative to `workflows.base_path`, and `.yaml` is optional** <-
- d) A workflow is started with `atmos run <workflow-name>` from any folder
- e) Atmos always refuses to run a workflow whose name appears in more than one manifest file

> **Explanation:** A workflow runs its steps in order, and `--file` names a workflow manifest relative to
> `workflows.base_path`, with an optional extension. Workflows live in workflow manifests rather than in the `commands`
> section, they run with `atmos workflow`, and when a name appears in several files Atmos lets you choose one or select
> it with `--file`.

---

### Question 50
<!-- objective: 3.3 -->

The `live` stack defines `worker/defaults` with `metadata.type: abstract`, and Atmos refuses
`atmos terraform plan worker/defaults -s live`. The team wants to plan a worker that uses exactly those settings. What
should they do?

- **a) Add a component `worker` with `metadata.inherits: [worker/defaults]` and plan it** <-
- b) Set `metadata.enabled: true` on `worker/defaults` and run the same plan again
- c) Add `abstract: false` to the `settings` of `worker/defaults` and plan it again
- d) Import the catalog file of `worker/defaults` again in the `live` stack manifest

> **Explanation:** An abstract component is a blueprint: it only exists to be inherited, so a real component that
> lists it in `metadata.inherits` gets its settings and can be planned. Enabling the abstract component does not lift
> the abstract restriction, `settings` holds open-ended metadata that Atmos does not read for this, and importing the
> same file twice changes nothing.

---

### Question 51
<!-- objective: 4.2 -->

The project pins edition `2026-12`. The YAML output of `atmos describe component cdn -s live` starts with a legend
and shows, next to each value, the file and line that set it. Which command prints the same YAML without them?

- a) `atmos describe component cdn -s live --process-templates=false`
- **b) `atmos describe component cdn -s live --provenance=false`** <-
- c) `atmos describe component cdn -s live --no-comments`
- d) `atmos describe component cdn -s live --logs-level Off`

> **Explanation:** Provenance annotations are on by default for describe component in recent editions, and
> `--provenance=false` turns them off for one run. Turning off Go templates changes how values render, not the
> annotations, there is no `--no-comments` flag, and the log level controls Atmos logs, not the YAML output.

---

### Question 52
<!-- objective: 2.4 fixture: q0232 -->

The `test` stack manifest contains this configuration:

```yaml
vars:
  stage: test
  team: gameplay
terraform:
  vars:
    team: platform
    log_level: info
components:
  terraform:
    worker/defaults:
      metadata:
        type: abstract
      vars:
        team: backend
    worker:
      metadata:
        inherits: [worker/defaults]
      vars:
        concurrency: 8
```

What are `team` and `log_level` for the `worker` component?

- **a) `team: backend` from `worker/defaults`, and `log_level: info`** <-
- b) `team: platform` from `terraform.vars`, and `log_level: info`
- c) `team: gameplay` from the global `vars`, and no `log_level`
- d) `team: backend`, and no `log_level`, as a base hides `terraform.vars`

> **Explanation:** Atmos merges global `vars`, then `terraform.vars`, then the `vars` of inherited base components, then
> the component's own `vars`, so the base component's `team` wins over the component-type value while `log_level` still
> comes from `terraform.vars`. The component-type section ranks below inherited base components, the global value is
> the lowest of all, and inheriting from a base does not drop the `terraform.vars` keys it does not set.

---

### Question 53
<!-- objective: 1.4 fixture: q0233 -->

The studio's `atmos.yaml` contains:

```yaml
import:
  - "configs.d/**/*"
logs:
  level: Info
```

The file `configs.d/logs.yaml` sets `logs.level: Debug` and `logs.file: /dev/stderr`. What logs configuration does
Atmos use?

- a) `level: Debug` and `file: /dev/stderr`, because imports are merged after `atmos.yaml`
- b) `level: Info` and no `file`, because an import cannot add keys to the configuration
- **c) `level: Info` and `file: /dev/stderr`** <-
- d) An error, because `logs` is defined in two configuration files

> **Explanation:** Imported configuration files are deep-merged in order, and the settings in the main `atmos.yaml`
> are applied last, so its level wins while the imported `file` key is kept. Imports do not override the main file,
> they can add new keys, and defining a section in several files is how imports are meant to work.

---

### Question 54
<!-- objective: 6.3 -->

The `stats` component needs a JDBC URL built from the `master_hostname` output of the `aurora` component in the same
stack, in the form `jdbc:postgresql://<host>:5432/events`. Which value produces it with `!terraform.state`?

- a) `!terraform.state 'aurora .master_hostname | printf "jdbc:postgresql://%s:5432/events" .'`
- b) `!terraform.state aurora jdbc:postgresql://.master_hostname:5432/events`
- c) `!terraform.state aurora "jdbc:postgresql://${master_hostname}:5432/events"`
- **d) `!terraform.state 'aurora .master_hostname | "jdbc:postgresql://" + . + ":5432/events"'`** <-

> **Explanation:** The output argument is a YQ expression, so a pipe can pass the output to a YQ string concatenation
> with `+`, and the outer single quotes only protect the double quotes inside. A `printf` call is Go template
> syntax rather than a YQ operator, an unquoted URL with the output name inside is not read as text around an output,
> and YQ does not expand shell-style `${...}` placeholders.

---

### Question 55
<!-- objective: 4.1 -->

By default, `atmos terraform plan --all -s test` plans the components of the `test` stack one at a time. The team wants
up to four components that do not depend on each other to be planned at the same time. Which command does that?

- a) `atmos terraform plan --all -s test --log-order grouped`
- b) `atmos terraform plan --all -s test --failure-mode keep-going`
- c) `atmos terraform plan --all -s test --workers 4 --parallel`
- **d) `atmos terraform plan --all -s test --max-concurrency 4`** <-

> **Explanation:** The `--max-concurrency` flag, which defaults to 1, lets independent components of the dependency
> graph run at the same time. The `--log-order` flag only decides how the logs of concurrent plans are printed,
> `--failure-mode keep-going` continues other branches after a failure, and there are no `--workers` or `--parallel`
> flags.

---

### Question 56
<!-- objective: 3.1 -->

The `worker` component calls a shared `label` child module twice, once for its queue and once for its instances.
Which TWO statements about root modules and child modules are true here? (Select TWO)

- **a) The `label` child module keeps no state of its own and can be called many times** <-
- b) Each call of the `label` module needs its own `backend` section in the stack
- **c) The `worker` root module has one state backend for all of its resources** <-
- d) Atmos runs `label` as a separate component with its own Terraform workspace
- e) A child module can be called only once per root module, so the second call fails

> **Explanation:** Child modules are stateless, reusable building blocks that a root module may call as often as it
> needs, while the root module, the Atmos component, has exactly one state backend that holds everything it creates.
> Child modules therefore get no `backend` section and no workspace of their own, Atmos runs only root modules as
> components, and calling the same child module twice is normal Terraform.

---

### Question 57
<!-- objective: 2.3 -->

The studio's `atmos.yaml` enables `components.terraform.auto_generate_files`. Before Terraform runs, Atmos must
write a `locals.tf` file built from stack values into the folder of the `cdn` component, without anyone editing the
root module. Where should the team define that file?

- a) In `vars`, which Atmos also renders into `locals.tf`
- b) In `env`, under a key named after the file
- **c) In `generate`, as an entry keyed by the file name** <-
- d) In `settings`, under a `files` map that Atmos writes out

> **Explanation:** The `generate` section of a component lists files by name, and Atmos writes each one into the
> resolved component folder, serializing map content by file extension or rendering it as a template. Values in
> `vars` go to the varfile rather than to a `locals.tf`, `env` only sets environment variables for the process, and
> `settings` is data that Atmos does not write to disk.

---

### Question 58
<!-- objective: 5.1 fixture: q0238 -->

The studio's `vendor.yaml` contains this source:

```yaml
spec:
  sources:
    - component: cdn
      source: "./upstream/{{ .Component }}"
      version: "2.4.0"
      targets:
        - "components/terraform/{{ .Component }}"
        - "components/terraform/{{ .Component }}-edge"
```

What does `atmos vendor pull -c cdn` do with the files of the source?

- **a) Copies them into both the `cdn` and the `cdn-edge` folders** <-
- b) Copies them into `components/terraform/cdn` only, as the first target wins
- c) Fails, because a source can list only one folder under `targets`
- d) Copies them into `components/terraform/cdn-edge`, as the last target wins

> **Explanation:** The `targets` of a vendoring source is a list, and Atmos copies the source into every folder in it,
> here `components/terraform/cdn` and `components/terraform/cdn-edge`. Neither the first nor the last target wins over
> the other, and a source may list as many targets as it needs.

---

### Question 59
<!-- objective: 2.2 fixture: q0239 -->

The catalog `catalog/worker.yaml` sets `logging: {level: info, format: json}` in the `vars` of the `worker`
component. The `live` stack manifest imports that catalog and sets `logging: disabled` in the `vars` of the same
component. What is `logging` for `worker`?

- a) An error, because a map and a string cannot be merged into one value
- **b) The string `disabled`, because a later value of another type replaces the map** <-
- c) `{level: info, format: json}`, because a string cannot override a map
- d) `{level: info, format: json, value: disabled}`, with the string added as a key

> **Explanation:** A deep merge recurses only when both values are maps; when the types differ, the value from the
> manifest merged later replaces the earlier one, so the string wins. Mixing types is not an error, the later string
> is not ignored, and Atmos never invents a key to hold a scalar inside the imported map.

---

### Question 60
<!-- objective: 2.1 -->

The live stack imports a catalog from the platform repository with
`git::https://github.com/example/platform.git//stacks/catalog/cdn?ref=v1.4.0`. The catalog defines `cdn` with
`metadata.component: cdn`, and the consuming repository has no `components/terraform/cdn` folder.
`atmos describe component cdn -s live` works. What happens with `atmos terraform plan cdn -s live`?

- **a) It fails, because the import brings the stack configuration but not the root module code** <-
- b) It works, because Atmos clones the `cdn` root module together with the remote manifest
- c) It works, because Atmos runs the plan inside the cached copy of the remote repository
- d) It fails, because remote imports work only in `atmos.yaml`, not in stack manifests

> **Explanation:** A remote import pulls manifests, not component code, so the plan fails until the root module is
> vendored or provided with a `source`. Atmos does not clone the root module with the manifest, it does not run Terraform
> inside the import cache, and stack manifests support remote imports, which is why describe works.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a      | 2 | c      | 3 | d      |
| 4 | b      | 5 | d      | 6 | a,c    |
| 7 | b      | 8 | c      | 9 | b      |
| 10 | d     | 11 | c     | 12 | c     |
| 13 | a,c   | 14 | a     | 15 | b     |
| 16 | b     | 17 | c     | 18 | d     |
| 19 | a     | 20 | d     | 21 | a,c,e |
| 22 | b     | 23 | a     | 24 | b     |
| 25 | d     | 26 | b     | 27 | d     |
| 28 | a,c   | 29 | c     | 30 | b     |
| 31 | c     | 32 | a     | 33 | b     |
| 34 | b     | 35 | a,b   | 36 | c     |
| 37 | a     | 38 | a     | 39 | c     |
| 40 | a     | 41 | d     | 42 | a,b,c |
| 43 | c     | 44 | d     | 45 | c     |
| 46 | a     | 47 | d     | 48 | d     |
| 49 | a,c   | 50 | a     | 51 | b     |
| 52 | a     | 53 | c     | 54 | d     |
| 55 | d     | 56 | a,c   | 57 | c     |
| 58 | a     | 59 | b     | 60 | a     |
