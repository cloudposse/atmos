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

A game studio runs the same `queue` Terraform root module in its dev, test and live stages. The live stage needs a
longer message retention than dev. Where should the team put the different retention values?

- **a) In the stack manifest of each stage, under `components.terraform.queue.vars`** <-
- b) In separate copies of the `queue` root module, one folder for each stage
- c) In `.tfvars` files committed in the `queue` root module, one per stage
- d) In `atmos.yaml`, under a `components.terraform.queue.vars` section

> **Explanation:** Atmos keeps the component generic and puts the values that differ per environment in the stack
> manifests, so one root module serves every stage. Copying the root module per stage duplicates code, committed
> `.tfvars` files scatter the configuration that stacks are meant to hold, and `atmos.yaml` configures the CLI rather
> than component variables.

---

### Question 2
<!-- objective: 2.2 fixture: q0182 -->

The catalog manifest `catalog/worker/defaults.yaml` sets these variables for the `worker` component:

```yaml
components:
  terraform:
    worker:
      vars:
        tags:
          team: backend
          tier: standard
```

The stack manifest `deploy/live.yaml` imports that catalog, sets `stage: live`, and sets `tags` for the same component
to `tier: premium` and `owner: liveops`. What does `atmos describe component worker -s live` show for `tags`?

- a) `tier: premium` and `owner: liveops` only, because the stack's map replaces the imported map
- b) `team: backend` and `tier: standard`, because the catalog is where the component is defined
- **c) `team: backend`, `tier: premium` and `owner: liveops`, merged key by key** <-
- d) An error, because the `tags` map is defined in two manifests with different keys

> **Explanation:** Maps are deep-merged key by key, so the imported `team` key survives, the stack's `tier` value
> overrides the imported one, and the new `owner` key is added. The stack's map does not replace the whole imported
> map, the catalog does not take precedence over the importing manifest, and defining a map in two manifests is the
> normal case for a merge, not an error.

---

### Question 3
<!-- objective: 3.2 fixture: q0183 -->

The components base path in `atmos.yaml` is `components/terraform`. The `live` stack defines two components that
share one root module:

```yaml
components:
  terraform:
    queue-matches:
      metadata:
        component: services/queue
    queue-chat:
      metadata:
        component: services/queue
```

Which folder does Atmos run Terraform in for `atmos terraform plan queue-chat -s live`?

- a) `components/terraform/queue-chat`
- b) `components/terraform/services/queue-chat`
- c) `components/terraform/services`
- **d) `components/terraform/services/queue`** <-

> **Explanation:** The `metadata.component` value is a path under the components base path, so both stack components
> run the root module in `components/terraform/services/queue`. The stack component name is not used as the folder
> when `metadata.component` is set, it is never appended to the path, and the path is not cut down to its parent
> folder.

---

### Question 4
<!-- objective: 1.2 -->

The studio keeps its CLI configuration in `/repo/config/atmos.yaml`, which sets `base_path: ".."` and
`stacks.base_path: "stacks"`. An engineer runs Atmos from `/repo/tools`, and Atmos loads that configuration. In which
folder does Atmos look for stack manifests?

- a) `/repo/config/stacks`, next to the configuration file
- **b) `/repo/stacks`, one level above the configuration folder** <-
- c) `/repo/tools/stacks`, relative to the current directory
- d) `/stacks`, because `..` climbs above the repository root

> **Explanation:** A `base_path` that starts with `.` or `..` is resolved from the folder of the `atmos.yaml` that
> sets it, so `..` points to `/repo`, and `stacks.base_path` is relative to that base path. The configuration folder
> itself is not the base, the current directory does not matter for these paths (that would need `!cwd`), and `..`
> climbs only one level from `/repo/config`.

---

### Question 5
<!-- objective: 2.3 -->

The Terraform process of the `worker` component must run with `AWS_REGION=eu-west-1` set as an environment variable.
No other component should get it. Where should the team set it?

- a) `components.terraform.worker.vars.AWS_REGION`
- b) `components.terraform.worker.settings.AWS_REGION`
- c) `components.terraform.worker.metadata.AWS_REGION`
- **d) `components.terraform.worker.env.AWS_REGION`** <-

> **Explanation:** The `env` section of a component sets environment variables for the process that Atmos runs for
> that component. Keys in `vars` become Terraform input variables, `settings` holds data for integrations and
> templates, and `metadata` controls how Atmos treats the component; none of them sets a process environment
> variable.

---

### Question 6
<!-- objective: 4.3 -->

A release manager needs two lists: the stacks that deploy the `cdn` component, and the components deployed in every
stack whose name starts with `ue1-`. Which TWO commands produce them? (Select TWO)

- **a) `atmos list stacks --component cdn`** <-
- b) `atmos list components --component cdn`
- **c) `atmos list components --stack 'ue1-*'`** <-
- d) `atmos list stacks --type cdn --format tree`
- e) `atmos list workflows --stack 'ue1-*' --format json`

> **Explanation:** The list stacks command filters stacks by a component with `--component` (`-c`), and the list
> components command filters by a stack name pattern with `--stack`, which accepts globs. The list components command
> has no `--component` filter, list stacks has no `--type` flag, and list workflows filters by workflow file, not by
> stack.

---

### Question 7
<!-- objective: 3.4 -->

The `queue` component in the `live` stack sets `metadata.locked: true`. An engineer runs
`atmos terraform plan queue -s live` and then `atmos terraform apply queue -s live`. What happens?

- a) Both commands fail, because a locked component can be neither planned nor applied
- **b) The plan runs, and the apply fails with an error that the component cannot be modified** <-
- c) Both commands run, and Atmos only prints a warning about the lock at the end
- d) The plan is skipped, and the apply runs with `-auto-approve` turned off

> **Explanation:** A locked component can still be inspected and planned, but Atmos refuses the commands that change
> it, such as apply, deploy and destroy. The lock does not block planning, it is enforced with an error rather than a
> warning, and it does not change how plans or approvals work.

---

### Question 8
<!-- objective: 6.1 fixture: q0188 -->

The `test` stack manifest contains this configuration:

```yaml
vars:
  stage: test
env:
  RELEASE_CHANNEL: beta
components:
  terraform:
    lobby:
      vars:
        release_channel: !env RELEASE_CHANNEL stable
        crash_reports: !env LOBBY_CRASH_REPORTS disabled
```

Neither variable is set in the operating system environment. What does `atmos describe component lobby -s test` show?

- a) `release_channel: stable` and `crash_reports: disabled`
- b) `release_channel: ""` and `crash_reports: ""`
- **c) `release_channel: beta` and `crash_reports: disabled`** <-
- d) `release_channel: beta` and `crash_reports: ""`

> **Explanation:** The `!env` function first looks in the component's merged `env` section, then in the operating
> system environment, and only then uses the default. `RELEASE_CHANNEL` is found in the stack's `env` section, and
> `LOBBY_CRASH_REPORTS` is found nowhere, so its default `disabled` is used. An empty string appears only when no
> default is given.

---

### Question 9
<!-- objective: 4.1 -->

The team wants to review a plan of `worker` in the `live` stack, and later apply exactly the plan it reviewed. Which
pair of commands does that?

- a) `atmos terraform plan worker -s live`, then `atmos terraform deploy worker -s live`
- **b) `atmos terraform plan worker -s live`, then `atmos terraform apply worker -s live --from-plan`** <-
- c) `atmos terraform plan worker -s live --skip-planfile`, then `atmos terraform apply worker -s live --planfile`
- d) `atmos terraform plan worker -s live --dry-run`, then `atmos terraform apply worker -s live`

> **Explanation:** The plan subcommand saves the plan file, and `--from-plan` makes apply use that saved plan instead of
> planning again. Deploy creates a new plan and applies it with auto-approval, `--skip-planfile` stops the plan from
> being saved at all, and a dry run executes nothing, so the apply after it plans from scratch.

---

### Question 10
<!-- objective: 2.4 -->

A stack contains Terraform and Helmfile components. The team wants `TF_PLUGIN_CACHE_DIR` set for every Terraform
component in the stack, but not for the Helmfile components. Where should it go?

- a) In the global `env` section of the stack manifest
- b) In the global `vars` section of the stack manifest
- c) In `terraform.vars`, which Atmos exports to the Terraform process
- **d) In the `terraform.env` section of the stack manifest** <-

> **Explanation:** Sections under the `terraform` key apply to every Terraform component and to no other component
> type, and `env` sets process environment variables. The global `env` section reaches Helmfile components too, and
> `vars` at any scope become input variables rather than environment variables.

---

### Question 11
<!-- objective: 1.3 fixture: q0191 -->

The studio's `atmos.yaml` sets `stacks.name_template: "{{ .vars.environment }}-{{ .vars.stage }}"`. The manifest
`stacks/deploy/arcade-classic.yaml` contains:

```yaml
name: arcade-classic
vars:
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
- b) `-s deploy/arcade-classic`
- **c) `-s arcade-classic`** <-
- d) `-s live`

> **Explanation:** An explicit `name` in a stack manifest takes precedence over `name_template`, so the stack is called
> `arcade-classic`. The name built from the template is not used for this manifest, the file path is not the stack
> name when a name is set, and the stage alone is only one of the context variables.

---

### Question 12
<!-- objective: 3.3 fixture: q0192 -->

The `live` stack defines these components:

```yaml
components:
  terraform:
    worker/base:
      metadata: {type: abstract}
      vars: {log_level: info, instance_type: c6i.large}
    worker/gpu:
      metadata: {type: abstract, inherits: [worker/base]}
      vars: {instance_type: g5.xlarge}
    worker-render:
      metadata: {component: worker, inherits: [worker/gpu]}
```

What are `log_level` and `instance_type` for `worker-render`?

- a) `log_level: info` and `instance_type: c6i.large`
- b) No `log_level`, because inheritance does not reach the base of a base
- **c) `log_level: info` and `instance_type: g5.xlarge`** <-
- d) An error, because an abstract component cannot inherit from another one

> **Explanation:** Inheritance is transitive: `worker/gpu` already contains everything from `worker/base`, with its
> own `instance_type` on top, and `worker-render` receives that result. The value from the deeper base is overridden
> by the nearer one, inheritance does reach the base of a base, and abstract components may inherit from each other.

---

### Question 13
<!-- objective: 2.3 -->

Which TWO statements describe how Atmos uses the sections of the `cdn` component when it runs Terraform? (Select TWO)

- **a) Atmos passes the `vars` to Terraform as input variables through a generated varfile** <-
- b) Atmos passes the `settings` to Terraform as input variables next to the `vars`
- **c) Atmos sets the `env` values as environment variables of the Terraform process** <-
- d) Atmos exports each `metadata` key as an environment variable named `ATMOS_METADATA_<KEY>`
- e) Atmos writes the `env` values into the generated `backend.tf.json` file

> **Explanation:** The `vars` section is written to a varfile that Terraform reads as input variables, and the `env`
> section sets environment variables for the Terraform process. The `settings` section is data for integrations and
> templates and is not passed to Terraform, `metadata` controls Atmos behavior and is not exported, and the backend
> file is built from the `backend` section only.

---

### Question 14
<!-- objective: 2.5 fixture: q0194 -->

The top-level manifest `deploy/live.yaml` imports two team manifests and sets global `vars` with `stage: live` and
`owner: platform`:

```yaml
# teams/web.yaml
import:
  - catalog/cdn
```

```yaml
# teams/netcode.yaml
import:
  - catalog/queue
overrides:
  vars:
    owner: netcode
```

The live manifest imports `teams/web` first and `teams/netcode` second. What `owner` do `queue` and `cdn` get?

- **a) `queue` gets `netcode`, and `cdn` keeps `platform` from the global `vars`** <-
- b) Both get `netcode`, because `overrides` apply to the whole top-level stack
- c) Both keep `platform`, because global `vars` in the top-level manifest win
- d) `queue` keeps `platform`, because `overrides` only affect components defined inline

> **Explanation:** The `overrides` section applies only to the components of the manifest that defines it and of that
> manifest's imports, so it reaches `queue` through `catalog/queue` but not `cdn`. It is not stack-wide, it has a
> higher priority than global `vars`, and it covers imported components as well as inline ones.

---

### Question 15
<!-- objective: 3.5 fixture: q0195 -->

The catalog manifest `catalog/backend.yaml` contains:

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: studio-tfstate
      region: us-east-1
      encrypt: true
```

The `live` stack imports it and sets `terraform.backend.s3.bucket: studio-live-tfstate`. What S3 backend
configuration does the `queue` component get in `live`?

- a) Only the `bucket` key, because the stack's `backend` map replaces the imported one
- **b) `bucket: studio-live-tfstate`, with `region: us-east-1` and `encrypt: true` kept** <-
- c) `bucket: studio-tfstate`, because only the first manifest sets the backend
- d) An error, because `backend_type` is not set in the same manifest as `backend`

> **Explanation:** The `backend` section is deep-merged like other maps, so the stack changes the bucket and keeps the
> imported region and encryption setting. The stack's map does not replace the imported one, later manifests override
> earlier ones rather than the reverse, and `backend_type` can come from a different manifest than `backend`.

---

### Question 16
<!-- objective: 4.2 -->

The `cdn` component sets `name: "{{ .vars.stage }}-assets"`. An engineer wants to see this value as it is written in
the manifest, before Atmos renders it. Which command shows that?

- a) `atmos describe component cdn -s live --process-functions=false`
- **b) `atmos describe component cdn -s live --process-templates=false`** <-
- c) `atmos describe component cdn -s live --skip=template`
- d) `atmos describe stacks --stack live --sections templates`

> **Explanation:** With `--process-templates=false`, describe component prints the configuration without rendering the
> Go templates. Turning off YAML functions leaves templates rendered, `--skip=template` skips the `!template` YAML
> function rather than Go templates, and describe stacks has no `templates` section to print.

---

### Question 17
<!-- objective: 1.4 -->

The studio repository has `atmos.yaml` at its root. An engineer changes into `components/terraform/worker`, which has
no Atmos configuration files, and runs `atmos terraform plan worker -s dev` without setting any Atmos environment
variable or config flag. What happens?

- a) Atmos uses its built-in default configuration, because no `atmos.yaml` is in the current directory
- b) Atmos fails and asks for `--config-path`, because it never searches outside the current directory
- **c) Atmos finds and uses the `atmos.yaml` at the repository root** <-
- d) Atmos reads only `~/.atmos/atmos.yaml`, because the home folder is checked before parent folders

> **Explanation:** When the current directory has no configuration, Atmos checks the Git repository root and searches
> parent directories, so it finds the repository's `atmos.yaml`. It does not fall back to built-in defaults while a
> configuration exists above, it does search outside the current directory, and the home directory comes after the
> repository root and the parent search.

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

What value does `atmos describe component queue -s live` show for `name`?

- **a) `skyrun-live-matches`** <-
- b) `{{ .locals.queue_prefix }}-matches`, because locals are not rendered inside `vars`
- c) `skyrun--matches`, because locals cannot read `vars` from the same file
- d) An error, because `queue_prefix` refers to a local defined before it

> **Explanation:** Locals can reference other locals and the `vars` of the same file, and Atmos resolves them in
> dependency order before templates in `vars` use them. Templates in `vars` can read locals, locals do see the file's
> own `vars`, and the order in which locals are written does not matter.

---

### Question 20
<!-- objective: 3.6 fixture: q0200 -->

The stack `ew1-live` defines the component `queue` and a second instance of the same root module:

```yaml
components:
  terraform:
    queue:
      vars: {fifo: false}
    queue/replays:
      metadata:
        component: queue
      vars: {fifo: true}
```

No workspace override is set. Which Terraform workspace does Atmos select for `queue/replays`?

- a) `ew1-live`, the stack name, as for every component
- b) `queue-replays`, the component name without the stack
- c) `ew1-live/queue/replays`
- **d) `ew1-live-queue-replays`** <-

> **Explanation:** By default the workspace is the stack name, but when a component name differs from the root module
> it points to, Atmos adds the component name, with slashes replaced by hyphens, so each instance keeps its own state.
> The plain stack name is the workspace of `queue` only, the stack is never dropped from the workspace, and slashes are
> not kept.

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

The `leaderboard` component stores its state in HCP Terraform with `backend_type: remote`. The `lobby` component needs
the `endpoint` output of `leaderboard` in the same stack. Which YAML function should it use?

- a) `!terraform.state leaderboard .endpoint`, because it reads any backend type directly
- **b) `!terraform.output leaderboard .endpoint`, which runs `terraform output`** <-
- c) `!include leaderboard.tfstate .outputs.endpoint.value`
- d) `!exec terraform output endpoint`, run in the stack manifest folder

> **Explanation:** The `!terraform.state` function reads state directly only from the `local`, `s3`, `gcs` and
> `azurerm` backends, so a `remote` backend needs `!terraform.output`, which runs `terraform output` for the component.
> There is no local state file to include, and a bare `!exec` runs outside the component's initialized working
> directory.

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

The stacks base path contains `_defaults.yaml` with `max_lobbies: 10`, and the folder `deploy/live/` contains its own
`_defaults.yaml` with `max_lobbies: 500`. The manifest `deploy/live/an1.yaml` starts like this:

```yaml
import:
  - ./_defaults
  - catalog/matchmaker
```

What value of `max_lobbies` does the `matchmaker` component get in this stack?

- a) `10`, because every import path is resolved from `stacks.base_path`
- **b) `500`, because a path that starts with `./` is resolved from the importing file's folder** <-
- c) An error, because `_defaults.yaml` files are excluded from stack discovery
- d) `10`, because Atmos loads `stacks/_defaults.yaml` automatically for every stack

> **Explanation:** An import that starts with `./` or `../` is relative to the folder of the manifest that contains
> it, so `./_defaults` is `deploy/live/_defaults.yaml`. Only imports without that prefix resolve from the stacks base
> path, excluding `_defaults.yaml` from discovery does not stop it from being imported, and Atmos never loads
> `_defaults.yaml` files on its own.

---

### Question 25
<!-- objective: 3.1 -->

What is a Terraform component in Atmos?

- a) A stack manifest that lists the Terraform variables of one environment
- b) A Terraform child module that Atmos calls from a generated root module
- c) A `component.yaml` file that tells Atmos where to download Terraform code
- **d) A Terraform root module, stored by convention in `components/terraform/<name>`** <-

> **Explanation:** A Terraform component is a root module, a folder of `.tf` files with its own state, that Atmos
> configures from stacks. Stack manifests configure components rather than being components, Atmos does not wrap
> child modules in generated root modules, and `component.yaml` is a legacy vendoring manifest.

---

### Question 26
<!-- objective: 4.4 fixture: q0206 -->

The stack name template is `{{ .vars.stage }}`, and the manifests `deploy/test.yaml` and `deploy/test-extras.yaml`
both set `stage: test`. Both define the `leaderboard` component, one with `read_capacity: 5` and one with `read_capacity: 50`. What
does `atmos validate stacks` report?

- a) Nothing, because the file merged last wins and sets `read_capacity` to `50`
- **b) An error that `leaderboard` in stack `test` is defined in more than one top-level manifest** <-
- c) A warning only, because duplicate components are allowed when the stack names match
- d) An error that the manifest `test-extras.yaml` does not match `included_paths`

> **Explanation:** When two top-level manifests produce the same stack and define the same component differently,
> Atmos cannot decide which configuration to use, so validation fails and names both manifests. Top-level manifests are
> not merged with each other, this conflict is an error rather than a warning, and both files match the included
> paths.

---

### Question 27
<!-- objective: 2.2 fixture: q0207 -->

The studio's `atmos.yaml` sets `settings.list_merge_strategy: append`. The catalog for `cdn` sets
`allowed_origins: [assets.example.com]`, and the `live` stack, which imports the catalog, sets
`allowed_origins: [patches.example.com]` for the same component. What is the result?

- a) `[patches.example.com]`
- b) `[assets.example.com]`
- c) `[patches.example.com, assets.example.com]`
- **d) `[assets.example.com, patches.example.com]`** <-

> **Explanation:** With the `append` strategy, Atmos concatenates the lists, putting the items of the higher-priority
> manifest after the lower-priority ones, so the stack's item follows the catalog's item. Keeping only the stack's list
> is the default `replace` strategy, keeping only the catalog's list ignores the merge order, and the stack's items are
> not put first.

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

An engineer wants to print only the `vars` of the `worker` component, for every stack that contains it. Which command
does that?

- a) `atmos describe component worker --sections vars`
- b) `atmos list stacks --component worker --format yaml`
- **c) `atmos describe stacks --components worker --sections vars`** <-
- d) `atmos describe component worker --stack all --query .vars`

> **Explanation:** The describe stacks command covers every stack, `--components` filters it to `worker`, and
> `--sections vars` keeps only that section. Describe component works on one stack at a time and has no `--sections`
> flag, `all` is not a stack name, and list stacks prints stack names rather than component configuration.

---

### Question 30
<!-- objective: 5.2 -->

The workflow manifest `stacks/workflows/backend.yaml` defines `deploy-backend` with `stack: test`. An engineer runs
`atmos workflow deploy-backend -f backend -s live`. In which stack do the steps run?

- a) `test`, because the stack set in the workflow manifest always wins
- **b) `live`, because the `--stack` flag overrides the stack set in the workflow** <-
- c) Both, because Atmos runs each step once in `test` and once in `live`
- d) Neither, because `--stack` cannot be combined with `--file`

> **Explanation:** A stack given on the command line overrides the stack defined in the workflow and in its steps. The
> manifest value is only the default, Atmos does not run the steps twice, and `--stack` and `--file` are often used
> together.

---

### Question 31
<!-- objective: 6.4 fixture: q0211 -->

The catalog manifest `catalog/cdn.yaml` sets `stage: dev` in its global `vars` and this variable for `cdn`:

```yaml
bucket_name: "assets-{{ .vars.environment }}-{{ .vars.stage }}"
```

The stack manifest imports the catalog and sets `environment: ue1` and `stage: live` in its global `vars`. The stack is
named `ue1-live`. What is `bucket_name` for `cdn` in this stack?

- a) `assets--dev`, because templates render inside the catalog before the merge
- b) `assets-{{ .vars.environment }}-{{ .vars.stage }}`, because catalogs are not templated
- **c) `assets-ue1-live`** <-
- d) `assets-ue1-dev`, because the catalog's own `stage` is used for its templates

> **Explanation:** Go templates in stack manifests are evaluated last, after imports are processed and all
> configuration is deep-merged, with the final component values as context. Templates are not rendered per file
> before the merge, imported catalogs are templated like any other manifest, and the catalog's `stage` has already been
> overridden by the stack.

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
      log_level: warn
components:
  terraform:
    worker:
      vars:
        log_level: debug
        concurrency: 16
```

What is `log_level` for `worker`?

- a) `debug`, because component-level `vars` have the highest priority
- **b) `warn`, because values in `overrides` win over the component's own `vars`** <-
- c) `debug`, because `terraform.overrides` only applies to imported components
- d) An error, because `log_level` is set in two sections of one manifest

> **Explanation:** Values in `overrides` have the highest priority and apply to the components of the manifest that
> defines them and of its imports, which includes `worker` here. Component `vars` rank just below overrides, the
> override covers inline components as well as imported ones, and setting a key in two sections is normal.

---

### Question 34
<!-- objective: 3.4 -->

The `leaderboard` component in the `test` stack sets `metadata.enabled: false`. What happens when an engineer runs
`atmos terraform apply leaderboard -s test`?

- a) Atmos destroys the resources of the component, because it is disabled
- **b) Atmos skips the component, logs that it is not enabled, and exits without an error** <-
- c) Atmos runs the apply, because `enabled` is only read by the `atmos list` commands
- d) Atmos fails with an error that the component is locked

> **Explanation:** A component with `metadata.enabled: false` is skipped: Atmos logs that it is not enabled and does
> not run Terraform. Disabling a component does not destroy anything, Terraform commands do read the flag, and locking
> is the separate `metadata.locked` setting.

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

The team wants to plan every component of the `test` stack with a single command. Which command does that?

- a) `atmos terraform plan-all -s test`
- b) `atmos workflow plan --all -s test`
- **c) `atmos terraform plan --all -s test`** <-
- d) `atmos terraform plan '*' -s test`

> **Explanation:** The `--all` flag runs the Terraform command for every component, and `-s` limits it to one stack.
> There is no `plan-all` subcommand, `atmos workflow` runs a named workflow rather than a Terraform plan, and `*` is not
> accepted as a component name.

---

### Question 37
<!-- objective: 2.2 fixture: q0217 -->

The stack manifest `deploy/ew1-test.yaml` contains:

```yaml
import:
  - mixins/region/ew1
  - catalog/worker/defaults
vars:
  stage: test
```

The mixin sets global `vars` `environment: ew1` and `region: eu-west-1`. The catalog sets global `vars`
`region: us-east-1` and defines `worker`. What is `region` for `worker` in `ew1-test`?

- **a) `us-east-1`, because `catalog/worker/defaults` is imported after the mixin** <-
- b) `eu-west-1`, because mixins always override catalog defaults
- c) `eu-west-1`, because the first import that sets a key wins
- d) An error, because two imports set the same global variable

> **Explanation:** Imports are deep-merged in the order they are listed, so the later catalog value replaces the
> mixin's value at the same scope. Atmos gives mixins no special priority, a later import wins over an earlier one, and
> two imports setting one key is a normal merge.

---

### Question 38
<!-- objective: 3.5 fixture: q0218 -->

Which manifest makes every Terraform component in the `live` stack store its state in the S3 bucket
`skyrun-live-tfstate` in `us-east-1`, with S3 native locking?

- **a)** <-
```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: skyrun-live-tfstate
      region: us-east-1
      use_lockfile: true
```
- b)
```yaml
terraform:
  vars:
    backend_type: s3
    backend:
      bucket: skyrun-live-tfstate
      region: us-east-1
      use_lockfile: true
```
- c)
```yaml
settings:
  backend_type: s3
  backend:
    s3:
      bucket: skyrun-live-tfstate
      region: us-east-1
      use_lockfile: true
```
- d)
```yaml
terraform:
  backend:
    type: s3
    bucket: skyrun-live-tfstate
    region: us-east-1
    use_lockfile: true
```

> **Explanation:** The backend is set with `backend_type` and a `backend` map keyed by that type, here under the
> `terraform` section so it applies to every Terraform component. Keys under `vars` become input variables, keys under
> `settings` are not read as a backend, and a `type` key inside `backend` is not how Atmos selects the backend type.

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

The file `config/limits.json` sits under the project's base path and contains
`{"matchmaking": {"max_players": 64, "regions": ["us-east-1", "eu-west-1"]}}`. The manifest `stacks/deploy/live.yaml`
sets this variable for the `matchmaker` component:

```yaml
max_players: !include config/limits.json .matchmaking.max_players
```

What value does `max_players` get?

- **a) The number `64`** <-
- b) The whole JSON document as a map, because the YQ expression is ignored
- c) The string `.matchmaking.max_players`, because the expression is not evaluated
- d) An error, because bare paths are resolved from the manifest's own folder

> **Explanation:** A path without `./` or `../` is resolved from the base path, the `.json` extension makes Atmos parse
> the file as JSON, and the YQ expression after the path selects one value. The expression is applied rather than
> ignored or kept as text, and only paths that start with `./` or `../` are relative to the manifest's folder.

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
<!-- objective: 4.4 -->

The studio keeps a customized copy of the Atmos manifest JSON Schema in `schemas/atmos-manifest.json`. Which command
validates all stack manifests against that file?

- a) `atmos validate stacks --schema-path schemas/atmos-manifest.json`
- b) `atmos validate stacks --schema-type jsonschema`
- **c) `atmos validate stacks --schemas-atmos-manifest schemas/atmos-manifest.json`** <-
- d) `atmos validate component --stacks schemas/atmos-manifest.json`

> **Explanation:** The `--schemas-atmos-manifest` flag of validate stacks points to the JSON Schema used for the stack
> manifests, and the same path can be set in `schemas.atmos.manifest`. The `--schema-path` and `--schema-type` flags
> belong to component validation, not to validate stacks, and validate component checks one component rather than all
> manifests.

---

### Question 44
<!-- objective: 2.6 fixture: q0224 -->

The catalog manifest `catalog/lobby.yaml` defines `locals: {game: skyrun}` and sets
`name: "{{ .locals.game }}-lobby"` for `lobby`. The `test` stack imports this catalog, sets `stage: test`, and adds
this variable to the same component:

```yaml
label: "{{ .locals.game }}-{{ .vars.stage }}"
```

What does `atmos describe component lobby -s test` show for `name` and `label`?

- a) `name: skyrun-lobby` and `label: skyrun-test`, because locals merge across imports like `vars`
- b) An error, because a stack manifest cannot import a file that defines `locals`
- c) Neither value contains `skyrun`, because locals are resolved only after the merge
- **d) `name: skyrun-lobby`, while `label` renders as `<no value>-test`** <-

> **Explanation:** Locals are scoped to the file that defines them, so the catalog's own template sees `game`, but the
> stack manifest does not, and its reference renders with no value. Locals do not merge across imports the way `vars`
> do, importing a file with locals is allowed, and locals are resolved per file before the merge.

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

A CI job runs in `/build`, and the studio's infrastructure repository is checked out in `/src/skyrun-infra`. The job
must run `describe stacks` exactly as if it had first changed into `/src/skyrun-infra`, including how Atmos finds
`atmos.yaml`. Which command does that?

- **a) `atmos --chdir /src/skyrun-infra describe stacks`** <-
- b) `atmos describe stacks --stack /src/skyrun-infra`
- c) `atmos describe stacks --file /src/skyrun-infra`
- d) `atmos --logs-file /src/skyrun-infra describe stacks`

> **Explanation:** The global `--chdir` (`-C`) flag changes the working directory before Atmos loads any
> configuration, like running `cd` first. The `--stack` flag filters stacks by name, `--file` writes the output to a
> file, and `--logs-file` only redirects the logs.

---

### Question 47
<!-- objective: 5.3 fixture: q0227 -->

The studio's `atmos.yaml` defines this custom command:

```yaml
commands:
  - name: drain
    description: Drain the worker queue in one region.
    arguments:
      - name: stage
        required: true
    flags:
      - name: region
        shorthand: r
        default: us-east-1
```

Which step prints both the stage and the region that the engineer passes to `atmos drain live -r eu-west-1`?

- a) `echo Draining {{ .Arguments.stage }} in {{ .Arguments.region }}`
- b) `echo Draining {{ .vars.stage }} in {{ .vars.region }}`
- c) `echo Draining {{ .Flags.stage }} in {{ .Flags.region }}`
- **d) `echo Draining {{ .Arguments.stage }} in {{ .Flags.region }}`** <-

> **Explanation:** Positional arguments are read with `{{ .Arguments.<name> }}` and flags with `{{ .Flags.<name> }}`, so
> the stage is an argument and the region is a flag. The region is not an argument, `.vars` belongs to stack templates
> rather than custom commands, and the stage is not a flag.

---

### Question 48
<!-- objective: 6.1 fixture: q0228 -->

The `cdn` component in the `live` stack sets this variable:

```yaml
edge_regions: !exec echo '["us-east-1", "eu-west-1"]'
```

What does `atmos describe component cdn -s live` show for `edge_regions`?

- a) The string `["us-east-1", "eu-west-1"]`, exactly as the command printed it
- b) An error, because `!exec` can only return strings, numbers and booleans
- c) The string `echo '["us-east-1", "eu-west-1"]'`, because `!exec` needs a script file
- **d) A list with the two items `us-east-1` and `eu-west-1`** <-

> **Explanation:** When a command run by `!exec` prints JSON, Atmos decodes it into the matching YAML type, so the
> output becomes a list. The JSON text is not kept as a string, complex types are supported when printed as JSON, and
> `!exec` runs inline commands as well as script files.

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

An engineer wants to print only the backend configuration of `cdn` in the `live` stack. Which command does that?

- a) `atmos describe component cdn -s live --sections backend`
- **b) `atmos describe component cdn -s live --query .backend`** <-
- c) `atmos describe component cdn -s live --format backend`
- d) `atmos describe component cdn -s live --file .backend`

> **Explanation:** The `--query` (`-q`) flag applies a YQ expression to the result, so `.backend` prints only that
> section. The `--sections` flag belongs to describe stacks, `--format` accepts only `yaml` or `json`, and `--file`
> writes the full result to a file with the given name.

---

### Question 52
<!-- objective: 2.4 fixture: q0232 -->

The `test` stack manifest contains this configuration:

```yaml
vars:
  stage: test
  team: gameplay
helmfile:
  vars:
    replicas: 3
terraform:
  vars:
    team: backend
components:
  terraform:
    worker:
      vars:
        concurrency: 8
```

Which variables does the Terraform component `worker` get?

- **a) `concurrency: 8`, `stage: test` and `team: backend`, with no `replicas`** <-
- b) `concurrency: 8`, `stage: test`, `team: gameplay` and `replicas: 3`
- c) `concurrency: 8`, `stage: test`, `team: gameplay`, and no `replicas`
- d) `concurrency: 8`, `stage: test`, `team: backend` and `replicas: 3`

> **Explanation:** A Terraform component merges the global `vars`, then `terraform.vars`, then its own `vars`, so
> `team` becomes `backend`. The `helmfile.vars` section applies only to Helmfile components, so `replicas` is not added,
> and the global `team` value is overridden by the component-type value.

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

A component in the `an1-live` stack needs the `queue_url` output of the `queue` component in the `ew1-live` stack.
Which expression reads it with `!terraform.state`?

- a) `!terraform.state ew1-live queue .queue_url`
- b) `!terraform.state queue .queue_url ew1-live`
- c) `!terraform.output queue --stack ew1-live .queue_url`
- **d) `!terraform.state queue ew1-live .queue_url`** <-

> **Explanation:** The three-argument form takes the component, then the stack, then the output or YQ expression. The
> stack never comes first or last, and the functions do not accept CLI flags such as `--stack`.

---

### Question 55
<!-- objective: 4.1 -->

An engineer wants to pass the native Terraform flag `-refresh=false` to the plan of `worker` in the `test` stack. Which
command uses the documented way to pass native flags?

- a) `atmos terraform plan worker -s test --native-flags=-refresh=false`
- b) `atmos terraform plan worker -s test --terraform-args "-refresh=false"`
- c) `atmos terraform plan -refresh=false worker --stack-flags test`
- **d) `atmos terraform plan worker -s test -- -refresh=false`** <-

> **Explanation:** Everything after the `--` separator is passed to Terraform unchanged, after the Atmos arguments.
> Atmos has no `--native-flags`, `--terraform-args` or `--stack-flags` options for this.

---

### Question 56
<!-- objective: 3.1 -->

With backend file generation enabled, `atmos terraform plan worker -s dev` writes files into the `worker` component
folder before it runs Terraform. Which TWO files does Atmos itself generate there? (Select TWO)

- **a) `backend.tf.json`, from the `backend` section** <-
- b) `main.tf`, from the `vars` section of the component
- **c) A varfile named like `dev-worker.terraform.tfvars.json`** <-
- d) `.terraform.lock.hcl`, from the providers in the stack
- e) `versions.tf`, from the tool versions pinned in `.tool-versions`

> **Explanation:** Atmos writes the merged `vars` to a JSON varfile and, when backend generation is on, the merged
> backend configuration to `backend.tf.json`. The `.tf` code of the root module is written by people, and the
> dependency lock file is created by `terraform init`, not by Atmos.

---

### Question 57
<!-- objective: 2.3 -->

The team wants to record `cost_center: 4471` for the `cdn` component. The value must appear in
`atmos describe component` and be readable from templates, but Terraform must not receive it as an input variable or
as an environment variable. Where should the team put it?

- a) In `vars`, because templates can read values only from `vars`
- b) In `env`, because Terraform ignores unknown environment variables
- **c) In `settings`, which Atmos keeps for integrations and templates** <-
- d) In `backend`, which only feeds the generated backend file

> **Explanation:** The `settings` section is free-form data that templates can read as `{{ .settings.cost_center }}`
> and that Atmos does not pass to Terraform. Values in `vars` become input variables, values in `env` reach the
> Terraform process, and the `backend` section configures state storage.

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
        - "components/terraform/{{ .Component }}/{{ .Version }}"
```

Into which folder does `atmos vendor pull -c cdn` copy the files?

- **a) `components/terraform/cdn/2.4.0`** <-
- b) `components/terraform/{{ .Component }}/{{ .Version }}`, as written
- c) `upstream/cdn/2.4.0`, next to the source folder
- d) `components/terraform/cdn`, because `version` is not part of the target

> **Explanation:** The `source` and `targets` of a vendoring source are Go templates with the `{{ .Component }}` and
> `{{ .Version }}` fields, so the target becomes `components/terraform/cdn/2.4.0`. The template is rendered rather than
> used literally, files go to the target rather than next to the source, and the version is part of the path because
> the target includes it.

---

### Question 59
<!-- objective: 2.2 fixture: q0239 -->

The catalog `catalog/worker.yaml` sets `log_level: info` in the `vars` of the `worker` component. The `live` stack
manifest imports that catalog and sets `log_level: warn` in its global `vars`. What is `log_level` for `worker`?

- a) `warn`, because the stack manifest is merged after its imports
- **b) `info`, because component-level `vars` win over global `vars`, wherever each is defined** <-
- c) `warn`, because global `vars` in a top-level stack override catalog values
- d) Both values, because the deep merge keeps a list of conflicting values

> **Explanation:** The scope decides first: component `vars` override global `vars` even when the global value comes
> from a file merged later. Import order only decides between values at the same scope, global values in the top-level
> manifest have no special priority, and the deep merge never turns scalars into a list.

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
