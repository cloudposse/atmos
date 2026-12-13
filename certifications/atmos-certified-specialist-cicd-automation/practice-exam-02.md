# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001) - Practice Exam 2 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 6.1 -->

A repository that uses Atmos Pro turns on the GitHub merge queue. Its stack mixins already configure
`settings.pro.pull_request.synchronize.workflows` (a plan workflow) and `settings.pro.pull_request.merged.workflows`
(an apply workflow), but nothing for the queue. Which TWO statements are true? (Select TWO)

- **a) For the queue's synthetic commit, Atmos Pro falls back to the `pull_request.synchronize` workflows** <-
- b) The queue workflow belongs under `settings.pro.pull_request.merge_group`, next to `synchronize`
- **c) When the queue merges the pull request, the apply still comes from `pull_request.merged`** <-
- d) A `merge_group.destroyed` activity dispatches a cleanup workflow when an entry leaves the queue
- e) Atmos Pro reads each workflow filename to decide whether to plan or to apply in the queue

> **Explanation:** Without `settings.pro.merge_group.checks_requested.workflows`, Atmos Pro dispatches the
> `pull_request.synchronize` workflows as a transitional backstop, and the apply still runs from `pull_request.merged`
> because apply never fires on merge-group events. `merge_group` is a sibling of `pull_request`, not nested under it,
> and `checks_requested` is its only activity, since cleanup is left to the stale-uploads reconciler. Workflow
> filenames are arbitrary, so Atmos Pro cannot tell a plan from an apply by name, which is why the docs recommend
> declaring the queue workflow explicitly.

---

### Question 2
<!-- objective: 2.1 -->

A public repository runs `atmos terraform plan` in a workflow triggered by `pull_request_target`, with `ci.enabled:
true`. A contributor opens a pull request from a fork. What happens to the plan comment and the commit status that the
run would normally post?

- **a) Atmos holds them with a warning, the plan continues, and the job summary is still written** <-
- b) The plan step fails, because a fork pull request cannot post with the privileged token of this event
- c) Atmos holds the comment, the commit status and the job summary, and the job ends without any output
- d) Atmos posts them normally, because the gate applies only to plain `pull_request` runs from forks

> **Explanation:** Under `pull_request_target` and `workflow_run`, the fork posting gate holds comments, commit
> statuses and checks, `ci.env`/`ci.path` exports and SARIF uploads for a fork pull request; a held call warns,
> renders locally, and the command continues. Summaries, step outputs, annotations, log groups and masks affect only
> the current job and are never held. A plain `pull_request` event from a fork is never gated, because GitHub already
> gives it a read-only token.

---

### Question 3
<!-- objective: 5.1 -->

A project's `.tool-versions` file contains these lines, and `toolchain.aliases` is not configured:

```text
terraform 1.9.8
hashicorp/terraform 1.10.0
```

What happens when a workflow that depends on the project tools runs?

- **a) Atmos stops with an error that names both entries** <-
- b) The first line wins and the second line is ignored without a warning
- c) Both versions are installed, and the later line comes first on `PATH`
- d) The `terraform` line is skipped, because `.tool-versions` accepts only `owner/repo` names

> **Explanation:** Aliases are resolved before any registry lookup, so `terraform` and `hashicorp/terraform` name the
> same tool. Two entries for the same tool with different versions are a conflict, and Atmos stops with an error naming
> both (the same version twice is simply de-duplicated). Aliases are valid in `.tool-versions`, and no line silently
> wins or is installed side by side.

---

### Question 4
<!-- objective: 5.1 -->

A project has installed its tools with `atmos toolchain install` for months. The team now sets
`toolchain.use_lock_file: true` and wants `toolchain.lock.yaml` to hold an entry for every tool in `.tool-versions`,
without replacing any installed binary. Which command does that?

- a) `atmos toolchain install`, which back-fills lock entries for the tools it skips
- b) `atmos toolchain install --reinstall`, the only command that writes lock entries
- **c) `atmos toolchain lock`, which downloads each artifact to compute its checksum** <-
- d) `atmos toolchain lock`, which writes entries from registry metadata without a download

> **Explanation:** `toolchain lock` downloads and verifies each artifact to compute a real checksum, then writes only
> the lock entry and never extracts or replaces an installed binary. `install` writes a lock entry only as a side effect
> of installing and skips installed tools, so it leaves the entries missing. `--reinstall` would replace every binary,
> which the team wants to avoid.

---

### Question 5
<!-- objective: 3.1 -->

A workflow runs its shell steps in a container sandbox:

```yaml
workflows:
  release:
    container:
      image: golang:1.26
      env:
        GOFLAGS: "-mod=mod"
        CGO_ENABLED: "0"
    steps:
      - name: build
        type: shell
        command: go build ./...
      - name: docs
        type: shell
        command: make docs
        container:
          env:
            DOCS_THEME: dark
```

Which image and container environment does the `docs` step get?

- a) `golang:1.26` with `GOFLAGS`, `CGO_ENABLED` and `DOCS_THEME`
- b) No image, so the step fails until it repeats the workflow `image`
- **c) `golang:1.26` with only `DOCS_THEME` from the container `env`** <-
- d) The host shell, because a step-level `container` block turns off the sandbox

> **Explanation:** A step `container` block is merged onto the workflow sandbox: scalar fields such as `image` are
> inherited when the step leaves them unset, but a non-empty `env`, `mounts`, `ports` or `run_args` replaces the
> inherited value. The step therefore runs in `golang:1.26` with only `DOCS_THEME`. Nothing has to be repeated, and
> only `container: false` moves a step to the host.

---

### Question 6
<!-- objective: 6.1 -->

A team configures `settings.pro.workspace_id` and adds Atmos Pro to its GitHub Actions workflows. The security
reviewer asks which credential Atmos uses to call the Atmos Pro API. What is the answer?

- a) An admin creates a long-lived API key in the Atmos Pro dashboard and stores it as `ATMOS_PRO_TOKEN`
- b) The job needs `id-token: write` and an `ATMOS_PRO_TOKEN` secret, which Atmos sends together
- c) The job sends `GITHUB_TOKEN`, which Atmos Pro checks against its GitHub App installation
- **d) Atmos requests a GitHub OIDC token and exchanges it for a short-lived Atmos Pro bearer token** <-

> **Explanation:** Atmos Pro issues no API keys or personal access tokens. In GitHub Actions with `id-token: write`,
> Atmos exchanges a GitHub OIDC token for a short-lived bearer token. `settings.pro.token` (`ATMOS_PRO_TOKEN`) exists
> only for advanced integrations outside GitHub Actions that perform their own OIDC exchange, and the docs say not to
> set it manually; `GITHUB_TOKEN` is not the Atmos Pro credential.

---

### Question 7
<!-- objective: 5.2 -->

A CI job publishes rendered manifests to a deployment repository configured like this:

```yaml
git:
  repositories:
    fleet-manifests:
      uri: https://github.com/example-org/fleet-manifests.git
      workdir: .work/fleet-manifests
      push:
        retry:
          max_attempts: 6
          max_elapsed_time: 2m
```

The job runs `atmos git push .work/fleet-manifests`, and the push is rejected because other jobs keep pushing first.
How does Atmos retry?

- a) With the repository's policy, because the path is that repository's workdir
- **b) With the legacy defaults, because the push names a path instead of the repository** <-
- c) It does not retry, because a push by path fails at the first rejection
- d) With the policy, then it switches to `--force-with-lease` after six attempts

> **Explanation:** A custom `push.retry` policy applies only when you push by the configured repository name; a push by
> path uses the legacy defaults (four attempts with a 30-second budget) even when the path is that repository's
> workdir. Rejected pushes still retry with `pull --rebase` and a re-push, and Atmos never force-pushes. Running
> `atmos git push fleet-manifests` would apply the six-attempt policy.

---

### Question 8
<!-- objective: 2.1 fixture: q0058 -->

A repository has these files in `.github/workflows/`:

```text
plan.yml
apply.yaml
example-invalid.yaml
README.md
```

`example-invalid.yaml` is an intentionally broken sample used in documentation. A CI step must validate every other
workflow file on every run and fail on any finding. Which command does that?

- a) `atmos validate ci --skip '.github/workflows/example-*'`
- b) `atmos validate ci --workflow-path '!.github/workflows/example-*'`
- c) `atmos validate ci --affected`
- **d) `atmos validate ci --exclude '.github/workflows/example-*'`** <-

> **Explanation:** `--exclude` takes a repository-relative glob (repeatable) and omits matching files from a full or
> affected run, so the two real workflows are validated; `README.md` is never linted because only `.yml` and `.yaml`
> files are checked. There is no `--skip` flag, `--workflow-path` selects a directory to validate recursively rather
> than an exclusion pattern, and `--affected` checks only workflows changed since the merge-base.

---

### Question 9
<!-- objective: 2.2 -->

A team limits the CI output variables:

```yaml
ci:
  enabled: true
  output:
    variables: [success, exit_code]
```

The apply-on-merge job runs `atmos terraform deploy vpc -s prod`, and `vpc` has a Terraform output named `vpc_id`.
Which values does Atmos write to the job outputs after a successful deploy?

- a) `success` and `exit_code` only, unless `output_vpc_id` is added to the list
- **b) `success`, `exit_code` and `output_vpc_id`** <-
- c) Every native variable plus `output_vpc_id`, because the list filters only plans
- d) Nothing, because an allow-list turns the outputs off for apply and deploy

> **Explanation:** `ci.output.variables` is an allow-list for the native variables only, and Terraform outputs exported
> as `output_<name>` after a successful apply or deploy always bypass it. The list applies to every command, not only
> to plans. An empty or missing list writes all native variables, and `ci.output.enabled: false` is the switch that
> turns outputs off.

---

### Question 10
<!-- objective: 1.1 -->

A pull request deletes `stacks/deploy/staging.yaml`, which defined `vpc`, `eks` and an abstract `eks/defaults`
component. What does `atmos describe affected` report for that stack?

- **a) One entry each for `vpc` and `eks`, with `affected: deleted.stack` and `deletion_type: stack`** <-
- b) A single entry for the stack, with `affected: deleted.stack` and no component name
- c) Entries for `vpc`, `eks` and `eks/defaults`, each with `affected: deleted`
- d) Nothing, unless the command runs with a flag that enables deleted detection

> **Explanation:** When a whole stack manifest is removed, each non-abstract component of that stack is reported with
> `affected: deleted.stack`, `deleted: true` and `deletion_type: stack`. Abstract components are skipped because they
> are never provisioned, and `affected: deleted` is the reason for one component removed from a stack that still
> exists. Deleted detection is on by default.

---

### Question 11
<!-- objective: 4.1 -->

A component declares a hook with `events: [after.terraform.apply]`. The team's merge pipeline runs
`atmos terraform deploy app -s prod` instead of `apply`. What happens to the hook?

- a) It does not run, because deploy runs need a separate `after.terraform.deploy` hook
- b) It runs only if `after.terraform.deploy` is also listed in its `events`
- c) It runs twice, once for the plan and once for the apply that deploy performs
- **d) It runs, because Atmos normalizes the `deploy` event to `apply` on both sides** <-

> **Explanation:** Command aliases are normalized to canonical events before matching, on the declared and on the
> emitted side, and `deploy` normalizes to `apply`. One `after.terraform.apply` hook therefore covers both commands,
> with no extra event entry. The hook fires once for the apply, not once per internal phase.

---

### Question 12
<!-- objective: 3.1 -->

```yaml
workflows:
  rollout:
    show:
      count: true
      command: true
    steps:
      - name: plan
        command: terraform plan api -s staging
      - name: apply
        command: terraform apply api -s staging -auto-approve
        show:
          command: false
```

Which `show` settings are in effect for the `apply` step?

- a) None, because a step-level `show` block replaces the workflow block as a whole
- **b) `count` stays on from the workflow, and `command` is turned off** <-
- c) Both stay on, because `show` can be set only at the workflow level
- d) Only `command: false`, because `count` must be repeated on each step to apply

> **Explanation:** Step-level `show` values deep-merge with the workflow-level defaults: only the fields a step sets
> override the workflow, and unset fields keep the workflow value. So `apply` keeps the `[N/M]` step count and stops
> printing its command, while `plan` uses both workflow settings. A step block neither replaces the workflow block nor
> has to repeat its settings.

---

### Question 13
<!-- objective: 1.1 -->

On a feature branch, a developer edits `components/terraform/vpc/main.tf` and changes `vars.cidr_block` of `vpc` in
`stacks/deploy/dev.yaml`. Neither edit is committed. What does `atmos describe affected --base HEAD` report?

- a) Nothing, because `--base HEAD` compares a commit with itself
- b) `vpc` in `dev`, with the reasons `component` and `stack.vars`
- **c) `vpc` in `dev`, with the reason `stack.vars` only** <-
- d) `vpc` in `dev`, with the reason `component` only

> **Explanation:** The command reads the HEAD stack manifests from the working directory, so the uncommitted `vars`
> edit is compared and reported as `stack.vars`. The changed files, however, come from the HEAD commit compared with the
> base commit, so the uncommitted `.tf` edit does not produce `component` until it is committed. The comparison is
> therefore not empty even with `--base HEAD`.

---

### Question 14
<!-- objective: 2.2 -->

A team sets `ci.templates.base_path` and wants to customize the job summary written by its merge job, which runs
`atmos terraform deploy`. Which template key should it set?

- a) `ci.templates.terraform.deploy`, the template of the deploy command
- b) `ci.templates.terraform.plan`, because deploy runs a plan before it applies
- c) `ci.templates.terraform.destroy`, the template for every state-changing run
- **d) `ci.templates.terraform.apply`, which deploy summaries also use** <-

> **Explanation:** For CI parsing and templates Atmos treats deploy as apply, so deploy summaries render with the apply
> template, while the status keeps the `deploy` name. The documented Terraform keys are `plan`, `apply` and `destroy`;
> there is no `deploy` key, and `destroy` is used only by single-component destroy summaries.

---

### Question 15
<!-- objective: 1.2 -->

`components/terraform/app/main.tf` contains:

```hcl
module "labels" {
  source = "../shared-labels"
}

module "naming" {
  source  = "cloudposse/label/null"
  version = "0.25.0"
}
```

`components/terraform/shared-labels` is not used by any stack, and no `dependencies` are declared. A pull request
changes only `components/terraform/shared-labels/outputs.tf`. What does `atmos describe affected` report?

- a) Nothing, until `components/terraform/shared-labels` is listed in `dependencies.folders`
- b) `app` with the reason `component`, because the module is in the components base path
- c) Nothing, because only module calls that set a `version` are tracked
- **d) `app` in every stack that uses it, with the reason `component.module`** <-

> **Explanation:** Atmos reads the root module's code and treats a `module` block with a relative `source` and no
> `version` as a local module; a change inside it, under the Terraform components base path, marks the calling component
> with `component.module`. No `dependencies` entry is needed. Module calls with a `version` are registry modules and
> are never matched, and `component` is the reason for files in the component's own folder.

---

### Question 16
<!-- objective: 3.2 -->

```yaml
- name: migrate
  type: shell
  command: ./migrate.sh
  timeout: 5m
  retry:
    max_attempts: 3
    initial_delay: 10s
```

Each attempt fails after about three minutes. What happens?

- a) Three attempts run, because the timeout applies to each attempt separately
- b) Three attempts run, because the timeout restarts after each backoff wait
- **c) The second attempt is cancelled at the 5-minute mark and the step fails** <-
- d) No retry runs, because retries need `max_elapsed_time` when a `timeout` is set

> **Explanation:** For `shell`, `atmos`, `script` and `tflint` steps, `timeout` bounds the whole step: one deadline
> covers every attempt and every backoff wait. At five minutes Atmos cancels the running attempt, starts no more, and
> fails with `step timed out`. `max_elapsed_time` is an optional cap on the retries themselves, not a requirement, and
> only the `http` step treats `timeout` as a per-attempt limit.

---

### Question 17
<!-- objective: 4.1 -->

In the `dev` stack, `app` depends on `eks`, which depends on `vpc`. Every component inherits an
`after.terraform.apply` hook named `smoke` with `on_failure: fail`. During
`atmos terraform apply --all -s dev -auto-approve`, the `smoke` hook fails right after `eks` is applied. What happens?

- **a) `vpc` and `eks` stay applied, and `app` is not processed** <-
- b) Atmos destroys `eks` to roll back, then stops before `app`
- c) Atmos still applies `app` and reports the hook failure at the end
- d) Nothing fails yet, because with `--all` the hook runs once after the last component

> **Explanation:** With `--all`, hooks fire per component in dependency order, just like single-component runs. A
> failing hook with `on_failure: fail` aborts the remaining traversal, so downstream `app` is never visited, and
> components already processed stay processed because there is no rollback.

---

### Question 18
<!-- objective: 2.3 -->

Terraform components authenticate with the identity `azure-deployer` (`kind: azure/subscription`), and planfiles go to an
`aws/s3` store. Plan uploads fail because no AWS auth context can be resolved. Which change keeps Azure for
Terraform and fixes the uploads?

- a) Move planning to a separate AWS pipeline, because a store always uses the component identity
- b) Make an AWS identity the default for the components, so Terraform and the store both use it
- c) Export static AWS keys on the runner, because store identities only pass through the environment
- **d) Set `identity: aws-planfiles` on the store, naming an AWS-capable Atmos Auth identity** <-

> **Explanation:** A planfile store's `identity` authenticates that store independently of the component's identity, so
> the components keep `azure-deployer` while the S3 store uses an AWS identity resolved through the same Atmos Auth chain.
> Without it the store inherits the component identity, which is why the upload failed. Switching the components to
> AWS would break the Azure Terraform runs, and no separate pipeline or static keys are needed.

---

### Question 19
<!-- objective: 3.2 -->

```yaml
steps:
  - name: pick
    type: shell
    command: printf 'rds\n'
  - name: report
    type: shell
    command: echo "component={{ .steps.pick.value }}"
```

Neither step declares `outputs`. What does `report` print?

- a) `component=rds` and a blank line, because `.value` keeps the trailing newline
- b) `component=`, because `.value` is set only when `pick` declares `outputs`
- c) An error, because a shell step result is available only as `.metadata.stdout`
- **d) `component=rds`, because `.value` is the trimmed captured output** <-

> **Explanation:** A successful named `shell` or `atmos` step exposes its captured output without any `outputs` block:
> `.value` is the trimmed output, while `.metadata.stdout` and `.metadata.stderr` keep the raw streams. Declared
> `outputs` are optional extras evaluated once after the command succeeds.

---

### Question 20
<!-- objective: 4.2 -->

A team adds a `kind: command` hook on `after.terraform.plan` that runs a secrets scanner and writes SARIF to
`$ATMOS_OUTPUT_FILE`. With `ci.enabled: true` and `ci.results: true`, the team wants the same job summary, inline
annotations and Code Scanning upload that the built-in `trivy` kind produces. What must the hook add?

- a) `format: markdown`, so Atmos renders the findings and annotates the diff
- b) A Go plugin that registers a new hook kind for the scanner
- c) `on_failure: fail`, so each finding is raised as an annotated error
- **d) `format: sarif`, so Atmos parses `$ATMOS_OUTPUT_FILE` as SARIF** <-

> **Explanation:** Declaring `format: sarif` gives a custom command hook the same reporting as the built-in SARIF
> scanners: summary, `::error`/`::warning` annotations and Code Scanning upload, all gated by `ci.*`. Atmos reads
> `$ATMOS_OUTPUT_FILE`, or `results: <file>` inside `$ATMOS_OUTPUT_DIR` for tools that write a fixed filename.
> `format: markdown` only renders the output inline, no Go code is needed, and `on_failure` decides what a failing hook
> does, not how findings are reported.

---

### Question 21
<!-- objective: 6.1 -->

A platform team wants Atmos Pro runner-sizing data (elapsed time, CPU time and peak memory) for its CI plans. Which
statement is correct?

- **a) Uploads happen automatically in a recognized CI when Atmos Pro credentials are configured** <-
- b) Uploads start only after `settings.pro.exec.enabled: true` is set in `atmos.yaml`
- c) Setting `settings.pro.exec.sync_timeout: 2s` makes the plans wait less for the upload
- d) A failed or timed-out upload fails the plan, so outages must be handled in the workflow

> **Explanation:** Execution metadata is uploaded automatically only when Atmos detects a recognized CI environment
> and Atmos Pro credentials are configured; there is no separate opt-in or opt-out switch. `sync_timeout` can only
> lengthen the wait, because values below the 10-second default are clamped up. A delivery failure or timeout only
> logs a warning and never fails the command.

---

### Question 22
<!-- objective: 3.1 -->

A project uses the default `toolchain.install` policy of edition 2026-12 (`auto`). Its `.tool-versions` file is:

```text
terraform 1.9.8
tflint 0.54.0
kubectl system
```

A workflow declares `dependencies.tools` with `hashicorp/terraform: 1.10.0`. Which TWO statements are true?
(Select TWO)

- **a) Before its first step, the workflow installs `tflint 0.54.0` if it is missing** <-
- **b) The workflow runs Terraform 1.10.0, even though `.tool-versions` names `terraform`** <-
- c) A custom command without `dependencies` also downloads `tflint` when it is missing
- d) `kubectl` is installed at its latest version, because `system` is not a real version
- e) With `toolchain.install: never`, the workflow still installs its explicit Terraform 1.10.0

> **Explanation:** Under `auto`, a workflow installs every missing `.tool-versions` tool before its first step, and a
> `dependencies.tools` entry overrides the `.tool-versions` entry for the same tool even when one side uses a short
> name and the other `owner/repo`. Custom commands only add already-installed `.tool-versions` tools to `PATH` under
> `auto`. Entries pinned to `system` are skipped, and under `never` nothing is installed, so a missing explicit
> dependency is an error.

---

### Question 23
<!-- objective: 6.2 -->

An autofix job runs `terraform fmt -recursive`, commits the result and pushes it with `GITHUB_TOKEN`. The validation
workflows never run on the fixed commit. Which change makes CI run on it?

- a) Grant `contents: write`, so that pushes made with `GITHUB_TOKEN` trigger workflows
- b) Push the fix from a second job, because the restriction applies only within the same job
- **c) Use `atmos pro commit`, so Atmos Pro creates the commit through its GitHub App** <-
- d) Store a personal access token for Atmos Pro as `ATMOS_PRO_TOKEN` and push with it

> **Explanation:** GitHub does not trigger new workflow runs for commits pushed with `GITHUB_TOKEN`, whatever its
> permissions. `atmos pro commit` sends the staged changes to Atmos Pro, which creates the commit server-side through
> its GitHub App, so CI is triggered normally. The rule applies to every push made with `GITHUB_TOKEN`, from any job,
> and the commit path needs only `contents: read` and `id-token: write` in the workflow.

---

### Question 24
<!-- objective: 6.3 -->

A stack contains this component:

```yaml
components:
  terraform:
    log-archive:
      metadata:
        enabled: false
      settings:
        pro:
          enabled: true
          drift_detection:
            enabled: true
```

How does `atmos list instances --upload` report `log-archive` to Atmos Pro?

- **a) It is uploaded with Pro and drift detection both disabled** <-
- b) It is left out, because disabled components are never uploaded
- c) It is uploaded with Pro and drift detection enabled, as `settings.pro` says
- d) It is uploaded with Pro disabled but with drift detection still enabled

> **Explanation:** The upload includes every real (non-abstract) instance, disabled ones too, so Atmos Pro can show
> them. Before upload Atmos collapses `metadata.enabled` > `settings.pro.enabled` > `settings.pro.drift_detection.enabled`,
> and an outer disable wins, so `log-archive` is sent with both flags `false` and is never dispatched for drift.

---

### Question 25
<!-- objective: 3.3 fixture: q0075 -->

`atmos.yaml` declares this custom command:

```yaml
commands:
  - name: cache
    commands:
      - name: flush
        arguments:
          - name: cluster
            description: Cache cluster to flush
            required: true
          - name: zone
            description: Availability zone of the cluster
            required: true
            default: eu-west-1b
        steps:
          - "echo flushing {{ .Arguments.cluster }} in {{ .Arguments.zone }}"
```

A CI job runs `atmos cache flush sessions`. What happens?

- a) It fails with a missing required argument error for `zone`
- b) It runs, and `{{ .Arguments.zone }}` renders as an empty string
- **c) It runs with `zone` set to `eu-west-1b`, which `--help` shows as `[zone]`** <-
- d) It fails to load, because a required argument cannot also declare a default

> **Explanation:** An argument that is not supplied takes its `default`, so `required: true` fails the command only
> when the argument is omitted and has no default. Here `zone` resolves to `eu-west-1b`, and the usage line shows
> `<cluster> [zone]` because the argument can be omitted. Declaring both keys is valid, and only an optional argument
> without a default becomes an empty string.

---

### Question 26
<!-- objective: 1.2 -->

The file `shared/feature-flags.json` already exists and is not changed. A pull request adds it to
`dependencies.files` of the `api` component in `stacks/deploy/prod.yaml`. Which reason does
`atmos describe affected` give for `api` in `prod`?

- a) `file`, because the pull request adds a file dependency
- **b) `stack.dependencies`, because the stack section changed** <-
- c) None, because the `dependencies` section is not compared
- d) `stack.settings`, because dependencies count as component settings

> **Explanation:** Editing a component's `dependencies` section in a manifest is reported as `stack.dependencies`.
> `file` and `folder` are the complementary reasons for a change to the content of a referenced path, which did not
> happen here. `stack.settings` is the reason for the `settings` section.

---

### Question 27
<!-- objective: 1.2 fixture: q0077 -->

```yaml
# stacks/catalog/worker.yaml
components:
  terraform:
    worker/defaults:
      metadata:
        type: abstract
        component: worker
      dependencies:
        files:
          - config/worker-settings.json
```

`stacks/deploy/prod.yaml` imports it and defines `worker` with `metadata.inherits: [worker/defaults]` and no
`dependencies` of its own. A pull request changes only `config/worker-settings.json`. What does
`atmos describe affected` report?

- a) Nothing, because the dependencies of abstract components are ignored
- b) Nothing, until `worker` repeats the entry in its own `dependencies`
- c) `worker/defaults` with the reason `file`
- **d) `worker` in `prod` with the reason `file`** <-

> **Explanation:** `worker` inherits the `dependencies` section of its abstract base, so its merged configuration lists
> `config/worker-settings.json`, and a change to that file marks it affected with `file`. The abstract base itself is
> never reported, but its sections still reach the components that inherit it.

---

### Question 28
<!-- objective: 2.4 -->

```yaml
ci:
  cache:
    enabled: true
```

What does Atmos do with the CI cache in a job that has only this configuration?

- a) It restores the cache at start and saves it on exit
- **b) Nothing, until `auto` is set or the `atmos ci cache` subcommands run** <-
- c) It restores at start only, because saving also needs `auto: save`
- d) It saves on exit only, so the first run seeds the cache

> **Explanation:** `ci.cache.enabled` is the master switch, and `ci.cache.auto` defaults to `off`, so nothing is
> restored or saved automatically. Set `auto: both` (restore at start, save on exit, including on SIGINT/SIGTERM),
> `restore` or `save`, or drive the cache explicitly with the `atmos ci cache` subcommands.

---

### Question 29
<!-- objective: 2.1 fixture: q0079 -->

Which THREE statements about `atmos validate ci` (the alias of `atmos ci validate`) are true? (Select THREE)

- **a) `--format=sarif` prints SARIF to stdout and uploads nothing, so the upload needs its own step** <-
- **b) Only actionlint's built-in checks run; the ShellCheck and Pyflakes integrations are disabled** <-
- **c) With `--affected`, a change to `.github/actionlint.yaml` validates every workflow** <-
- d) `--workflow-path ci/workflows` can be combined with file arguments to add files from another folder
- e) With no arguments, it walks up to the repository root to find `.github/workflows`
- f) `--format=sarif` exits 0 even with findings, so the upload step always runs

> **Explanation:** SARIF output goes to stdout without annotations or a Code Scanning upload, only actionlint's
> built-in checks run so validation does not depend on host tools, and a change to the actionlint configuration makes
> `--affected` validate everything. `--workflow-path` cannot be combined with workflow-file arguments, the command
> never walks to an ancestor directory (with `--chdir` it uses that directory's `.github/workflows`), and findings
> still exit 1 in SARIF mode.

---

### Question 30
<!-- objective: 2.4 -->

A team wants GitHub's native `actions/cache` to store the Atmos cache, with Atmos supplying the key and paths. Which
statement about `atmos ci cache paths` is correct?

- **a) Its default format appends `key`, `path` and `restore-keys` to `$GITHUB_OUTPUT`** <-
- b) It works without `ci.cache.enabled`, because it only prints values
- c) It needs the Actions runtime token, so it runs only inside GitHub Actions
- d) `actions/cache` enforces its `!` auth-cache exclusions strictly in every case

> **Explanation:** The default `--format=github` writes `key`, `path` and `restore-keys` for a following
> `actions/cache` step; `json`, `yaml` and `env` are the other formats. It needs no CI provider or runtime token, but
> like every cache subcommand it requires `ci.cache.enabled`. The rendered `!` exclusions are only best-effort in
> `actions/cache` because of an upstream glob limitation, so the docs suggest the Atmos-managed backend when the
> exclusion must be guaranteed.

---

### Question 31
<!-- objective: 1.3 -->

A pull-request job runs this step, where the repository variable normally holds `ci=auto`:

```bash
atmos list affected --labels="${AFFECTED_LABELS}"
```

After a settings change, `AFFECTED_LABELS` is empty, so the step runs `atmos list affected --labels=`. What does it
list?

- a) No components, because nothing matches an empty label selector
- **b) Every affected component that would otherwise be eligible** <-
- c) Only the affected components that define no `metadata.labels`
- d) Nothing, because `--labels` fails without a `key=value` pair

> **Explanation:** An empty selector applies no filter for that selector, so with no other selector every otherwise
> eligible affected component is selected, which can widen a pipeline by surprise. The docs recommend rejecting empty
> variables with shell expansion such as `--labels="${AFFECTED_LABELS:?}"`. Components without labels are not
> specially matched, and an empty value is not treated as a malformed pair.

---

### Question 32
<!-- objective: 5.3 fixture: q0082 -->

```yaml
# stacks/catalog/web.yaml
components:
  container:
    web-base:
      metadata:
        type: abstract
      run:
        ports:
          - { host: 8080, container: 3000 }
        healthcheck:
          test: ["CMD", "wget", "-qO-", "http://localhost:3000/ready"]
          retries: 5
```

The `staging` stack imports it and defines `web` with `metadata.inherits: [web-base]`, `run.ports` set to
`[{host: "127.0.0.1:8443", container: 3000}]` and `run.restart.policy: unless-stopped`. What does
`atmos describe component web -s staging --query .run` show?

- a) Two port mappings, `8080` and `127.0.0.1:8443`, and the inherited health check
- b) Only `127.0.0.1:8443`, and no health check, because `web` sets its own `run`
- **c) Only `127.0.0.1:8443`, with the inherited health check and the local restart policy** <-
- d) Nothing under `run`, because container settings must be nested under `vars`

> **Explanation:** Container components honor `metadata.inherits` with a deep merge of their top-level sections, so
> `run.healthcheck` is inherited and `run.restart` is added. Lists are replaced, not appended, so `run.ports` holds only
> the local mapping. `image`, `build` and `run` are first-class sections of a container component, not `vars`.

---

### Question 33
<!-- objective: 4.3 fixture: q0083 -->

A team wants a Starlark check to run before every plan of `rds` and to stop the plan when it fails. Which hook
passes `atmos validate stacks` and runs the script?

- **a)** <-
```yaml
hooks:
  tag-guard:
    events: [before.terraform.plan]
    kind: step
    type: script
    on_failure: fail
    with:
      interpreter: starlark
      script: ui.success("tags present")
```
- b)
```yaml
hooks:
  tag-guard:
    events: [before.terraform.plan]
    kind: script
    on_failure: fail
    with:
      interpreter: starlark
      script: ui.success("tags present")
```
- c)
```yaml
hooks:
  tag-guard:
    events: [before.terraform.plan]
    kind: step
    type: script
    on_failure: fail
    interpreter: starlark
    script: ui.success("tags present")
```
- d)
```yaml
hooks:
  tag-guard:
    events: [before.terraform.plan]
    kind: step
    type: starlark
    on_failure: fail
    with:
      script: ui.success("tags present")
```

> **Explanation:** A script hook is `kind: step` with the step type `script`, and the step's own parameters,
> `interpreter` and `script`, go under `with`. There is no `kind: script`, so `atmos validate stacks` rejects it with
> the list of valid kinds. Putting the parameters on the hook envelope leaves the step without them, and `starlark` is a
> value of `with.interpreter`, not a step type.

---

### Question 34
<!-- objective: 1.3 -->

`legacy-db` had `metadata.locked: true` in `stacks/deploy/prod.yaml` on `main`. A pull request deletes the `legacy-db`
component from that manifest. The CI job runs `atmos list affected --exclude-locked`. What happens to `legacy-db`?

- a) It is listed as deleted, because a deleted component has no HEAD metadata
- **b) It is not listed, because its base metadata marks it as locked** <-
- c) It is listed, because `--exclude-locked` applies only to `describe affected`
- d) It is not listed, because locked components are always hidden by default

> **Explanation:** Deleted components are judged by their metadata in the base, so a component that was locked when it
> was removed is dropped by `--exclude-locked`. Both `list affected` and `describe affected` have the flag (environment
> variable `ATMOS_AFFECTED_EXCLUDE_LOCKED`), and locked components are listed unless it is set.

---

### Question 35
<!-- objective: 2.5 -->

The apply-on-merge workflow runs on `push` to `main` and calls `atmos terraform deploy vpc -s prod`, with planfile
storage configured. Why does the documented workflow grant `pull-requests: read`?

- a) To post the apply result as a comment on the merged pull request
- **b) To find the merged pull request whose stored plan the deploy uses** <-
- c) To read the pull request diff, because deploy applies only the changed files
- d) To wait for a pull request review, because deploy needs one before applying

> **Explanation:** A CI deploy finds the plan uploaded during the pull request run through the merged pull request (the
> one whose merge commit is the checked-out SHA), and that lookup needs `pull-requests: read`. Deploy runs a fresh
> plan, compares it with the stored one, and applies with `-auto-approve`, so it waits for no review. Apply and deploy
> post no pull request comments, and Terraform applies the whole component, not a file diff.

---

### Question 36
<!-- objective: 3.3 -->

A custom command declares `component: {type: site}`, and the `site` component in the stack sets
`env: {API_SIGNING_KEY: !secret API_SIGNING_KEY}`. The command's step runs `./publish.sh`. How should `publish.sh` get the
signing key?

- **a) Read `$API_SIGNING_KEY`, which Atmos exports from the component `env` section** <-
- b) Pass `{{ .Component.env.API_SIGNING_KEY }}` as an argument, as the docs recommend
- c) Repeat it in the command `env` list, because component `env` is only template data
- d) Read it from a varfile, because custom component types get no environment variables

> **Explanation:** A custom component's `env` section is exported as real environment variables to every step, like
> the built-in component types, so the secret reaches the script as `$API_SIGNING_KEY`. The docs warn against inlining
> `{{ .Component.env.API_SIGNING_KEY }}`, which puts the value into shell history and process arguments. The command's own
> `env` is applied afterwards and wins on the same key, but it is not needed here.

---

### Question 37
<!-- objective: 2.5 -->

A runner was killed in the middle of `atmos terraform apply` in CI. The retried job now fails because the remote
state is locked. What do the docs recommend?

- a) Rerun the apply at once, so that the new run takes over the stale lock
- b) Run `atmos terraform force-unlock` at once, because locking rolls back partial applies
- **c) Inspect the resources, confirm the old run stopped, then force-unlock and retry** <-
- d) Enable a merge queue, so that later deployments execute in merge order

> **Explanation:** State locking only prevents concurrent writers; it does not protect against a partially applied
> change or recover an interrupted run. The docs say to inspect the affected resources, confirm the previous run has
> really stopped, and only then run `atmos terraform force-unlock` before retrying. Merge queues order merges, not
> deployment execution.

---

### Question 38
<!-- objective: 3.3 -->

Which TWO statements about default step types are true? (Select TWO)

- **a) In a custom command, the string step `- terraform plan vpc -s dev` runs `terraform` in a shell** <-
- **b) In a custom command, a structured step with `command` but no `type` runs in a shell** <-
- c) Structured custom-command steps without `type` default to `atmos`, as workflow steps do
- d) A string step is not rendered as a Go template, so `{{ .Arguments.env }}` stays literal
- e) A custom-command string step can take a `when:` condition written after the command

> **Explanation:** In custom commands, string steps and structured steps without `type` both run as shell commands, so
> `terraform plan` calls the `terraform` binary, not Atmos; only workflow steps default to `atmos`. String steps are
> still rendered as Go templates, so `{{ .Arguments.<name> }}` works in them. A string step has no fields, so a
> condition needs the structured form.

---

### Question 39
<!-- objective: 1.4 fixture: q0089 -->

```yaml
components:
  terraform:
    network:
      vars:
        cidr_block: 10.40.0.0/16
    queue:
      dependencies:
        components:
          - name: network
    api:
      dependencies:
        components:
          - name: queue
```

In the `qa` stack, a pull request changes only `cidr_block` of `network`. A job runs
`atmos describe affected --include-dependents`. Where does `api` appear in the output?

- a) As a top-level entry with `affected: dependent`
- b) Nowhere, because it does not depend on `network` directly
- **c) Nested in the `dependents` of `queue`, under `network`** <-
- d) In the `dependents` of `network`, next to `queue`

> **Explanation:** The `dependents` property is hierarchical: each dependent carries its own `dependents` list, so
> `api` sits under `queue`, which sits under the affected `network`. Indirect dependents are included, but never at
> the same level as the direct ones. Only `--flatten` lifts dependents into top-level entries with
> `affected: dependent`.

---

### Question 40
<!-- objective: 3.3 fixture: q0090 -->

```yaml
aliases:
  tfa: terraform apply
commands:
  - name: svc
    commands:
      - name: restart
        aliases: [rs]
        steps:
          - echo restart
```

Which statement is true?

- **a) `atmos svc rs` runs the same command object in-process, and `list aliases` shows it as `custom`** <-
- b) `rs` is shorthand for a top-level alias, so `atmos svc rs` starts a subprocess
- c) `atmos list aliases` shows `tfa` only, because command aliases are not listed
- d) `tfa` runs in-process like `rs`, and both are listed with the type `configured`

> **Explanation:** A command's `aliases` register extra names on the same in-process command object, and
> `atmos list aliases` shows them with the type `custom`. Entries of the top-level `aliases` section redirect to a
> possibly unrelated command through a subprocess and are listed as `configured`; Atmos's own aliases are `built-in`.

---

### Question 41
<!-- objective: 1.4 -->

In `dev`, `app` depends on `eks`, which depends on `vpc`, and `atmos.yaml` sets
`components.terraform.apply_auto_approve: true`. The team runs
`atmos terraform destroy --all -s dev --max-concurrency 3`. What happens?

- a) Atmos destroys `vpc` first, then `eks` and `app`, prompting once per component
- b) Atmos destroys all three at once, because dependencies are ignored during destroy
- **c) It refuses to start, because concurrent destroy needs `-auto-approve`** <-
- d) It destroys dependents first, approved by `apply_auto_approve: true`

> **Explanation:** Destroy reverses the dependency graph, so dependents go first, and with `--max-concurrency` above 1
> a concurrent apply or destroy must be approved non-interactively. `apply_auto_approve` counts only for apply, so
> this destroy fails with an error ending in "concurrent Terraform destroy requires -auto-approve". With
> `--max-concurrency 1` the check does not apply.

---

### Question 42
<!-- objective: 2.6 -->

A Gitea runner sets both `GITEA_ACTIONS=true` and `GITHUB_ACTIONS=true`, and `atmos.yaml` sets `ci.enabled: true`.
Which CI provider does Atmos use?

- a) GitHub, because `GITHUB_ACTIONS=true` is detected first
- **b) Gitea, which falls back to `GITHUB_*` values when `GITEA_*` ones are missing** <-
- c) Gitea, but only when `ci.provider: gitea` is also set in `atmos.yaml`
- d) Gitea, which ignores the runner's `GITHUB_*` variables entirely

> **Explanation:** Atmos selects its Gitea provider whenever `GITEA_ACTIONS=true`; the GitHub provider explicitly
> declines in that case even though `GITHUB_ACTIONS=true` is set. Detection is automatic, with no provider key, and the
> Gitea provider reads `GITEA_*` metadata first and falls back to the runner's compatible `GITHUB_*` variables.

---

### Question 43
<!-- objective: 5.1 -->

Which TWO statements about `toolchain.verification` are true? (Select TWO)

- **a) Default policies still install a package whose metadata has no checksum or signature** <-
- **b) `required` policies with `verifier_install: path_only` fail when `cosign` is needed but not on `PATH`** <-
- c) `checksums: disabled` also turns off the signature and attestation checks of every package
- d) `github_artifact_attestations` metadata is checked by running `cosign verify-blob` on the asset
- e) `verifier_trust: auto` strips quarantine from and re-signs a verifier already found on `PATH`

> **Explanation:** The defaults (`checksums` and `signatures` set to `when_available`) verify only when metadata
> exists, while `required` policies with `path_only` fail when metadata is missing or a needed verifier CLI is not on
> `PATH`. `signatures` is a separate policy from `checksums`, artifact attestations are checked with
> `gh attestation verify`, and `verifier_trust` affects only verifiers Atmos installed itself.

---

### Question 44
<!-- objective: 4.3 -->

An `after.terraform.apply` hook runs a Starlark script that calls `atmos.terraform(...)` to apply the same component
again. What happens?

- a) Atmos detects the loop and silently skips the nested hook
- **b) Hooks nest up to depth 8, then the next one fails with `hook recursion limit exceeded`** <-
- c) It recurses until the runner runs out of processes, unless the hook sets a limit
- d) It stops at the depth configured by `hooks.max_depth` in `atmos.yaml`

> **Explanation:** Atmos counts nesting in `ATMOS_HOOK_DEPTH`; each hook runs one level deeper than the command that
> triggered it, depth 8 is allowed, and starting a ninth nested hook fails with an error naming the hook and the event.
> The limit is a fixed constant, not a setting, and the failure is an error rather than a silent skip. Scope the hook
> to the event that needs it, or check `ATMOS_HOOK_DEPTH` in the nested call.

---

### Question 45
<!-- objective: 2.5 fixture: q0095 -->

A deploy-all job builds its GitHub Actions matrix with `atmos list instances --format=matrix`. Which THREE additions
are accepted with that format? (Select THREE)

- **a) `--stack 'prod-*'`, to keep only the matching stacks in the matrix** <-
- **b) `--output-file "$GITHUB_OUTPUT"`, to write `matrix=` and `count=` lines for later jobs** <-
- **c) `--process-functions=false`, to skip YAML functions while the matrix is built** <-
- d) `--labels rollout=auto`, to leave the `rollout: manual` components out of the matrix
- e) `--query .component`, to keep only the component name in each matrix entry
- f) `--include-dependents`, to add the dependents of each selected component

> **Explanation:** The matrix format accepts a `--stack` glob, writes `matrix=` and `count=` with `--output-file`, and
> accepts `--process-functions=false`. It rejects `--tags`/`--labels`, `--query`, and `--include-dependencies`/
> `--include-dependents` with an "is not supported with --format=matrix" error, so label filtering needs another
> format. Each entry carries `stack`, `component`, `component_path` and `component_type`.

---

### Question 46
<!-- objective: 5.3 -->

```yaml
devcontainer:
  toolbox:
    settings:
      runtime: podman
    spec:
      image: ghcr.io/example-org/toolbox:1.4
```

The CI runner has only Docker and exports `ATMOS_CONTAINER_RUNTIME=docker`. What happens on
`atmos devcontainer start toolbox`?

- a) Atmos uses Docker, because the environment variable overrides `atmos.yaml`
- **b) Atmos fails, because the configured runtime `podman` is not available** <-
- c) Atmos tries Podman first, then falls back to Docker when it is missing
- d) Atmos uses Docker, because auto-detection always prefers Docker first

> **Explanation:** An explicit `settings.runtime` of `docker` or `podman` is resolved before `ATMOS_CONTAINER_RUNTIME`,
> which is read only when the setting is omitted or `auto`. When the chosen runtime is not available, Atmos fails with
> "not available or not running" instead of falling back. Auto-detection (Docker first, then Podman) applies only
> when neither the setting nor the variable chooses a runtime.

---

### Question 47
<!-- objective: 5.4 -->

A stack runs the `openbao` emulator, and the team declares a `hashicorp-vault` store in `atmos.yaml` to practice the
secrets workflow against it. How should the store reach the emulator?

- a) Set the store's `options.address` to `!emulator openbao url`
- b) Bind the store with an `aws/emulator` identity, which injects the endpoint
- c) Read the address with `!emulator`, which also resolves while the emulator is stopped
- **d) Pin host port 8200 in `container.ports` and point the store at `http://localhost:8200`** <-

> **Explanation:** A store lives in `atmos.yaml`, global configuration with no stack context, so it cannot use the
> stack-scoped `!emulator` function; the docs pin the emulator's host port and give the store a static address,
> omitting `token` so the store reads `VAULT_TOKEN`. An `aws/emulator` identity serves the AWS target, not a store,
> and `!emulator` resolves only while the emulator is running.

---

### Question 48
<!-- objective: 3.4 fixture: q0098 -->

A standalone script `scripts/scale.star` declares `cli.flag("replicas", type="int", shorthand="r", default=2)` and
`cli.flag("dry-run", type="bool")`. Which TWO statements about standalone CLI apps are true? (Select TWO)

- **a) `atmos ./scripts/scale.star api --dry-run false` is rejected as a usage error** <-
- **b) A bool flag declared with `required=True` makes the script fail to load, even for `--help`** <-
- c) `-r 0x10` sets `replicas` to 16, because `int` flags accept hexadecimal values
- d) A script can declare both `Region` and `region`, because flag names are case-sensitive
- e) A `string_list` flag bound to `SCALE_ZONES` gets two elements from `SCALE_ZONES="a b"`

> **Explanation:** A bool flag never consumes the next word, so `--dry-run false` is rejected; write `--dry-run=false`
> or put `--` before a literal argument. Boolean flags use defaults and cannot be required, and that error stops the
> script when `cli.command` runs, so even `--help` exits 1. `int` flags accept base-10 digits only, names are
> case-insensitive, and `string_list` values split on commas, not whitespace.

---

### Question 49
<!-- objective: 5.4 -->

```yaml
components:
  emulator:
    cluster:
      driver: k3s
      container:
        ports:
          - container: 443
            host: 9443
```

What happens when the team runs `atmos emulator up cluster -s dev`?

- **a) Atmos rejects the configuration, because the list must include `6443/tcp`** <-
- b) It starts and maps 443 to 9443, and adds the default 6443 API port
- c) It starts with 6443 only, because the driver ignores extra port entries
- d) It starts and exposes only port 443, so `kubectl` cannot reach the API

> **Explanation:** A non-empty `container.ports` list replaces the driver's default ports instead of adding to them,
> so it must include the API port too, and for `k3s` Atmos validates that `6443/tcp` is present before starting.
> Writing `- container: 6443` with no `host` lets the runtime assign the host port.

---

### Question 50
<!-- objective: 1.4 -->

In the `dev` stack, `app` depends on `dns` in the `shared` stack. A developer runs
`atmos terraform plan --components=app -s dev --include-dependencies`. What does Atmos plan?

- a) Only `app`, because `-s dev` keeps the prerequisites inside `dev`
- b) `app` and only those `dev` prerequisites that match the selector flags
- **c) `app` and its prerequisites, including `dns` in the `shared` stack** <-
- d) Nothing, because `--include-dependencies` needs a single positional component

> **Explanation:** `--include-dependencies` adds every prerequisite of the selection, recursively and in dependency
> order, even when it lives in another stack or does not match the selector flags. It requires a multi-component
> selection such as `--components`, so it does not work with a single positional component. With `destroy`, Atmos
> warns because shared prerequisites would be destroyed.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a,c | 2 | a | 3 | a |
| 4 | c | 5 | c | 6 | d |
| 7 | b | 8 | d | 9 | b |
| 10 | a | 11 | d | 12 | b |
| 13 | c | 14 | d | 15 | d |
| 16 | c | 17 | a | 18 | d |
| 19 | d | 20 | d | 21 | a |
| 22 | a,b | 23 | c | 24 | a |
| 25 | c | 26 | b | 27 | d |
| 28 | b | 29 | a,b,c | 30 | a |
| 31 | b | 32 | c | 33 | a |
| 34 | b | 35 | b | 36 | a |
| 37 | c | 38 | a,b | 39 | c |
| 40 | a | 41 | c | 42 | b |
| 43 | a,b | 44 | b | 45 | a,b,c |
| 46 | b | 47 | d | 48 | a,b |
| 49 | a | 50 | c | | |
