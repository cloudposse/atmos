# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001) - Practice Exam 4 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

A later job needs the affected list as a JSON file, so a pipeline step runs:

```bash
atmos describe affected --base origin/main --format=json --output-file=affected.json
```

What happens?

- a) Atmos writes `matrix=` and `count=` lines to `affected.json` instead of the plain JSON list
- **b) The command fails, because `--output-file` needs `--format=matrix`; `--file` saves JSON** <-
- c) Atmos ignores `--output-file` for JSON output and prints the result to stdout only
- d) Atmos writes the JSON to `affected.json` and also appends it to `$GITHUB_OUTPUT`

> **Explanation:** `--output-file` writes the job matrix in `key=value` form for `$GITHUB_OUTPUT`, and Atmos
> rejects it for any other format with "--output-file is only supported with --format=matrix" instead of silently
> ignoring it. To save JSON or YAML, use `--file`. The `matrix=` and `count=` lines belong to the matrix format,
> and Atmos never writes the JSON result to both a file and `$GITHUB_OUTPUT`.

---

### Question 2
<!-- objective: 3.1 -->

`workflows.base_path` is `stacks/workflows`. The `rollout` workflow in `stacks/workflows/platform/release.yaml` fails
at the step named `apply-dns`, which runs with the stack `prod`. What does the error offer to recover?

- a) A checkpoint ID to pass to `atmos workflow resume`, which replays only the failed step
- b) `atmos workflow rollout -f platform/release --from-step 'apply-dns'`, and the stack must be added by hand
- c) `atmos workflow rollout -f release --from-step 'apply-dns' -s 'prod'`, which re-runs the earlier steps first
- **d) `atmos workflow rollout -f platform/release --from-step 'apply-dns' -s 'prod'`, which skips the earlier steps** <-

> **Explanation:** The error carries a hint with a ready-to-run command: the workflow file is given relative to
> `workflows.base_path` without its extension, and `-s '<stack>'` is appended when a stack applied to the failed
> step. `--from-step` drops every step before the named one, so they do not run again. There is no checkpoint file
> or `resume` subcommand, and the hint keeps the stack rather than leaving it out.

---

### Question 3
<!-- objective: 3.1 -->

The `deploy-net` workflow in `network.yaml` has a `type: shell` step that prints a banner and a `type: atmos` step
that runs `terraform apply --include-dependencies`. An engineer runs:

```bash
atmos workflow deploy-net -f network --tags edge --labels team=net,tier=1
```

Which statement is correct?

- a) Only the workflow steps tagged `edge` run, and the other steps are skipped
- b) The `atmos` step selects components tagged `edge` that carry either of the two labels
- **c) The `atmos` step selects components tagged `edge` that carry both labels; the shell step gets neither selector** <-
- d) Both steps receive the two selectors as `ATMOS_COMPONENT_TAGS` and `ATMOS_COMPONENT_LABELS` environment variables

> **Explanation:** `--tags` and `--labels` on `atmos workflow` are forwarded to every `type: atmos` step, where the
> Atmos command uses them to select components: tags match any listed value, and all label pairs in the one
> `--labels` value must match. They do not decide which workflow steps run. Shell steps do not receive them, either
> as flags or as environment variables.

---

### Question 4
<!-- objective: 4.1 -->

A component uses an emulator identity, and its tests need a local emulator running before Atmos can prepare that
identity. A teammate wants to reuse the same before-hook pattern on other events. Which statement about when
before-hooks run is correct?

- **a) `before.terraform.test` runs before authentication and configuration generation, so it can start the emulator** <-
- b) Every before-hook, including `before.terraform.init`, runs before Atmos authenticates the component's identity
- c) `before.terraform.test` runs after authentication and configuration generation, like `before.terraform.init`
- d) In an `--all` run, `before.terraform.test` fires once for the whole run as an aggregate event

> **Explanation:** For `terraform test`, before-hooks run after source and workdir provisioning but before
> authentication and Terraform configuration generation, which is why they can start a fixture such as an emulator
> the identity depends on. Before-hooks of `init` and `destroy` run after authentication and generation, just before
> Terraform. In multi-component runs these events fire separately for each component, not once as an aggregate.

---

### Question 5
<!-- objective: 2.1 -->

An engineer wants to see the CI snapshot that policies evaluate and runs `atmos ci context`. Which statement about
the command is correct?

- a) On GitHub Actions it calls the GitHub API, so it needs `GITHUB_TOKEN` to build the snapshot
- **b) Outside a detected CI provider it prints `{"ci": null}` and exits successfully** <-
- c) Outside a detected CI provider it fails and asks for `ci.enabled: true` in `atmos.yaml`
- d) It prints the whole process environment under `ci.metadata`, tokens included, for debugging

> **Explanation:** `atmos ci context` prints the provider-native snapshot under a single `ci` key, and on a laptop
> outside any detected provider the output is `{"ci": null}` with a successful exit. On GitHub Actions it reads only
> allowlisted environment variables and the event payload file, makes no API calls and needs no token. Its metadata
> excludes tokens and arbitrary environment variables.

---

### Question 6
<!-- objective: 1.1 -->

A pull request changes both the `vars` and the `settings` of the `queue` component in the `staging` stack. What does
`atmos describe affected` report for it?

- a) Two entries for `queue` in `staging`, one with `affected: stack.vars` and one with `affected: stack.settings`
- b) One entry with `affected: stack.settings`, because the most recent section change wins
- c) One entry with `affected: stack.vars`; `affected_all` is filled only with `--include-settings`
- **d) One entry with `affected: stack.vars`, with both changed sections listed in `affected_all`** <-

> **Explanation:** Results are de-duplicated per component, stack and type, so the component appears once.
> `affected` holds the first changed section in processing order, and `vars` is checked before `settings`, while
> `affected_all` collects every changed section. `--include-settings` adds the `settings` section to each entry; it
> does not control the list of reasons.

---

### Question 7
<!-- objective: 5.1 -->

`.tool-versions` declares only `terraform 1.9.8`, and frozen lockfile mode is off. An engineer runs these two
commands, and neither tool is installed yet:

```bash
atmos toolchain exec tflint@0.50.0 -- --version
atmos toolchain install opentofu@1.8.0
```

What happens to `.tool-versions`?

- **a) Only the install adds an `opentofu` entry; the exec installs `tflint` without recording it** <-
- b) Both commands add entries, because every install of a missing tool is recorded in `.tool-versions`
- c) Neither changes it, because both commands only record checksums in `toolchain.lock.yaml`
- d) Only the exec adds a `tflint` entry, because executed tools become declared project dependencies

> **Explanation:** Explicit tool management such as `atmos toolchain install tool@version` installs the tool and
> adds or updates its `.tool-versions` entry. Automatic installs, including the one `toolchain exec` performs for a
> missing tool, install the binary without changing any declaration. Both kinds of install can record lock entries,
> but only the explicit install edits `.tool-versions`.

---

### Question 8
<!-- objective: 3.2 -->

A workflow that prompts engineers locally also runs in a CI job with no TTY. Which THREE statements describe how its
interactive steps behave in that job? (Select THREE)

- a) A step without a `default` waits on standard input until the CI job reaches its timeout
- **b) A `choose` step that sets `default` takes that value without prompting** <-
- **c) A `confirm` step without a `default` fails with `interactive terminal required for step`** <-
- d) A step without a `default` resolves to an empty string, and the workflow continues with it
- e) A `choose` step without a `default` takes the first entry of its `options` list
- **f) A value taken from a `default` is available to later steps as `{{ .steps.<name>.value }}`** <-

> **Explanation:** Without a TTY, an interactive step with a `default` uses it without prompting, and the captured
> value is available to later steps just like an entered one. A step without a `default` fails at once with
> `interactive terminal required for step`, so an unattended run never waits on stdin and never continues with an
> empty or guessed value such as the first option.

---

### Question 9
<!-- objective: 2.2 -->

A team sets `ci.enabled: true`, `ci.comments.enabled: true` and `ci.summary.enabled: false`. Plans on pull requests
succeed and the job has `pull-requests: write`, but no plan comment appears. Why?

- a) Comments need their own `ci.templates.terraform.comment` template, and none is configured
- b) Plan comments are posted only after `terraform apply` finishes, so they appear on merge
- c) With summaries off, Atmos posts the raw plan output instead, and GitHub rejects it as too large
- **d) Plan comments reuse the rendered plan summary, so no comment is posted when none is rendered** <-

> **Explanation:** Native Terraform PR comments post the rendered plan summary, and Atmos skips the comment when the
> summary is empty, which is the case when summaries are disabled. There is no separate comment template key, and
> Atmos never falls back to raw Terraform output. Only `plan` in a pull-request context posts comments; apply and
> deploy do not.

---

### Question 10
<!-- objective: 1.2 -->

`atmos.yaml` sets `base_path: infra`, the stacks live in `infra/stacks`, and CI runs `atmos describe affected` from
the repository root. The manifest `infra/stacks/catalog/app.yaml` declares:

```yaml
components:
  terraform:
    app:
      dependencies:
        files:
          - configs/app.json
```

Which change marks `app` as affected?

- a) A change to `infra/configs/app.json`, because relative entries resolve against `base_path`
- b) A change to `infra/stacks/catalog/configs/app.json`, next to the manifest that declares the entry
- c) A change to `infra/components/terraform/app/configs/app.json`, inside the component folder
- **d) A change to `configs/app.json` at the repository root, the directory `atmos` runs from** <-

> **Explanation:** Relative paths in `dependencies.files` and `dependencies.folders` are resolved against the
> working directory of the `atmos` process, not against `base_path`, the declaring manifest or the component folder.
> Run from the repository root, the entry matches the root-level `configs/app.json`, and a change under
> `infra/configs` does not mark the component.

---

### Question 11
<!-- objective: 3.2 -->

A workflow step declares `preconditions` and no `when`:

```yaml
- name: install-mockgen
  type: shell
  command: go install go.uber.org/mock/mockgen@latest
  preconditions:
    tools: [mockgen]
```

How does Atmos treat this step?

- a) It fails the step on a runner without `mockgen`, the same way a `require` step would
- b) It runs the step only when `mockgen` is already on `PATH`, and skips it otherwise
- c) It runs the step once, stores the result, and skips it on later runs until the cache is cleared
- **d) It skips the step when `mockgen` already resolves on `PATH`, and runs it when the tool is missing** <-

> **Explanation:** Declaring `preconditions` alone makes the step implicitly `when: "!preconditions.success"`, so it
> is skipped when every listed tool resolves and runs when one is missing, for example to install it. The check runs
> live with `exec.LookPath` and keeps no state. The `require` step type is the hard gate that fails the run.

---

### Question 12
<!-- objective: 6.1 -->

A team wants Atmos Pro to run the apply workflow whenever a pull request merges, and to apply production when a
stable release is published. Which activities do they configure?

- **a) `settings.pro.pull_request.merged` and `settings.pro.release.released`** <-
- b) `settings.pro.pull_request.closed` and `settings.pro.release.published`
- c) `settings.pro.merge_group.merged` and `settings.pro.release.released`
- d) `settings.pro.pull_request.merged` and `settings.pro.release.published`

> **Explanation:** Atmos Pro synthesizes the `merged` activity from `pull_request.closed` events with `merged: true`,
> so it is the place for the apply workflow.
> `release.released` fires when a stable release is published or a pre-release is promoted, and it is the only
> release activity Atmos Pro dispatches. `closed` and `published` are not the activities to configure, and the merge
> group settings are for merge-queue checks.

---

### Question 13
<!-- objective: 5.2 fixture: q0163 -->

`atmos.yaml` imports `config/git-defaults.yaml`. The two files define the same repository:

```yaml
# config/git-defaults.yaml
git:
  repositories:
    charts-sync:
      uri: https://github.com/example-org/helm-charts.git
      branch: main
      commit:
        signing: always
```

```yaml
# atmos.yaml (after the import)
git:
  repositories:
    charts-sync:
      commit:
        author: {name: release-bot, email: release-bot@example.com}
```

What does `atmos describe config` show for `git.repositories.charts-sync`?

- a) Only `commit.author`, because the entry in `atmos.yaml` replaces the imported entry
- b) An error, because the repository key must match the remote repository name `helm-charts`
- **c) The `uri`, `branch: main`, `commit.signing: always` and `commit.author` together** <-
- d) Only the imported values, because imported configuration takes precedence over `atmos.yaml`

> **Explanation:** Repository entries follow the standard deep-merge of Atmos configuration, so the imported fields
> and the author added in `atmos.yaml` are combined field by field. Neither file replaces the other, and the value in
> the main file would win only for a key both set. Repository keys are arbitrary logical names, not remote names.

---

### Question 14
<!-- objective: 3.2 -->

In the `release` workflow, the first step sets `identity: prod-admin` and the second step sets no identity. An
engineer runs `atmos workflow release -f ops --identity dev-reader`. How do the steps authenticate?

- **a) The first step runs as `prod-admin` and the second runs as `dev-reader`** <-
- b) Both steps run as `dev-reader`, because the command line overrides steps as it does with `--stack`
- c) The first step runs as `prod-admin`, and the second runs without any authentication
- d) The workflow fails before the first step, because two different identities are requested

> **Explanation:** In a workflow, the command-line `--identity` is only a default for steps that do not set their
> own, and a step-level `identity` wins. This is the opposite of the stack rule, where the command-line `--stack`
> overrides workflow and step values. Atmos does not reject the combination, and the second step uses the
> command-line identity rather than none.

---

### Question 15
<!-- objective: 2.2 -->

With `ci.enabled: true` and `ci.groups.mode: invocation`, a GitHub Actions step runs
`atmos describe stacks --format json | jq '.dev'`, and `jq` fails to parse lines that start with `::group::`. What is
the fix?

- **a) Set `ci.groups.mode: off` for that job, because the group markers are written to stdout** <-
- b) Nothing in Atmos: the markers go to stderr, so the parse error comes from the `jq` filter itself
- c) Add `--logs-level=Off`, because the group markers are emitted by the Atmos logger
- d) Add `--force-tty=false`, because markers are emitted only when Atmos detects a terminal

> **Explanation:** Log-group markers are written to stdout around the command's output, and `invocation` wraps every
> top-level `atmos` command run from CI YAML, including `describe`. The docs' remedy when piping stdout to a parser
> is `ci.groups.mode: off` (or `ATMOS_CI_GROUPS_MODE=off`). Annotations go to stderr but group markers do not, and
> the markers come neither from the logger nor from TTY detection.

---

### Question 16
<!-- objective: 1.3 -->

Which TWO statements about `atmos list affected` compared with `atmos describe affected` are true? (Select TWO)

- a) `describe affected --format csv` writes the same rows that `list affected --format csv` prints
- **b) `list affected` prints a table by default, while `describe affected` prints JSON by default** <-
- c) `list affected` accepts `--upload` to send its rows to Atmos Pro, like `describe affected`
- d) `describe affected --include-dependents` lists each dependent as its own row, like `list affected`
- **e) `list affected` can write CSV or TSV and sort rows with `--sort`, and `describe affected` can do neither** <-

> **Explanation:** `list affected` is the human-readable view: a table by default, CSV and TSV output, custom
> columns and multi-column sorting. `describe affected` prints JSON by default, has no CSV format, and nests
> dependents under each entry's `dependents` list. Uploading to Atmos Pro is a `describe affected` flag that
> `list affected` does not have.

---

### Question 17
<!-- objective: 1.2 -->

A destroy pipeline acts on the `deleted: true` records of `atmos describe affected`. A pull request sets
`metadata.enabled: false` on the `legacy-cache` component in `prod` but keeps it in the stack. What does the command
report for `legacy-cache`?

- a) An entry with `affected: deleted` and `deletion_type: component`
- **b) No entry at all, so the destroy pipeline never sees the component** <-
- c) An entry with `affected: stack.metadata`, because its `metadata` changed
- d) An entry with `enabled: false` and `deleted: true`

> **Explanation:** Disabled components are skipped before their sections are compared, so a component that is only
> disabled produces no record. A `deleted` record with `deletion_type: component` appears only when the component is
> removed from the stack configuration, because deletion detection looks for components that exist in the base but
> not in HEAD.

---

### Question 18
<!-- objective: 2.3 -->

Planfile storage uses `priority: [github, local]`. The jobs have a GitHub token but no Actions runtime credentials
(`ACTIONS_RUNTIME_TOKEN`, `ACTIONS_RESULTS_URL`). The plan job succeeds, and the deploy job then cannot find the
stored plan. What is the cause and the fix?

- a) Priority chose `local` in both jobs and local files do not survive; add `s3` to the priority list
- **b) The upload chose `local` while the download chose GitHub Artifacts; name one store with `default`** <-
- c) Downloads also need the runtime token, so deploy fell back to `local`; export the token in both jobs
- d) Priority reuses the plan job's choice, so the upload failed silently; set `planfiles.required: true`

> **Explanation:** Uploads and downloads apply different GitHub Artifacts checks: a plan upload needs the token and
> both runtime variables, while a download from a completed run needs only the token. So the plan job fell through
> to `local` and the deploy job looked in GitHub Artifacts. Naming a single store with `default` skips the priority
> checks and keeps both jobs on the same store.

---

### Question 19
<!-- objective: 4.2 -->

A component has a `lint` hook of `kind: tflint` on `before.terraform.plan` and sets no `on_failure`. tflint finds
issues and exits with a non-zero code. What happens, and how does the team make the findings block the plan?

- a) The plan is already blocked, because a failed before-hook always stops the operation it precedes
- b) The plan runs; add `when: failure` to the hook, so that a lint finding stops the plan
- **c) The plan runs after a warning; set `on_failure: fail`, so a failed hook stops the plan before it starts** <-
- d) The finding is ignored silently, because scanner kinds default to `ignore`; set `on_failure: warn`

> **Explanation:** The `tflint` kind, like the other scanner kinds, defaults to `on_failure: warn`, so a lint finding
> is reported as a warning and the plan still runs. With `on_failure: fail`, a failed before-hook stops the operation
> before Terraform starts. `when` tests the outcome of the Terraform operation rather than the hook's own result, and
> `warn` never blocks anything.

---

### Question 20
<!-- objective: 1.3 -->

A pipeline job exports `ATMOS_AFFECTED_REF=refs/heads/release-2026` for all of its steps, and one step runs
`atmos list affected --sha 7c1e9a4b`. What does that step compare against?

- a) `refs/heads/release-2026`, because a variable exported for the whole job overrides a step's flag
- **b) Commit `7c1e9a4b`, because a SHA takes precedence over a ref, wherever each one is set** <-
- c) Nothing, because a ref and a SHA set at the same time conflict, and the command fails
- d) `refs/remotes/origin/HEAD`, because a ref and a SHA set together cancel out to the default

> **Explanation:** `list affected` compares with `--ref` (`ATMOS_AFFECTED_REF`) or `--sha` (`ATMOS_AFFECTED_SHA`), and
> the SHA takes precedence over the ref when both are set, so the job-wide ref has no effect on this step. Setting
> both is not an error, and the default `refs/remotes/origin/HEAD` applies only when neither is set.

---

### Question 21
<!-- objective: 5.3 -->

A container component sets `image: app:v1` and lists two registry-qualified tags in `build.tags`, one for ECR and one
for GHCR. Which TWO statements about `atmos container push app -s prod` are true? (Select TWO)

- a) It pushes only the top-level `image` and ignores the registry-qualified entries in `build.tags`
- **b) It pushes every entry in `build.tags`, and uses the top-level `image` only when there are no tags** <-
- c) It pushes to both registries in parallel and reports every failed registry at the end
- d) It logs in to each registry automatically, based on the host name in each tag
- **e) It stops at the first registry that errors, and a re-run pushes the earlier registries again** <-

> **Explanation:** Push sends every entry in `build.tags`, so one build ships to both registries, and it falls back
> to the single `image` only when there are no tags. Pushes run in order and fail fast; re-pushing a registry that
> already has the image is a no-op when the digest is unchanged. Atmos does not log in for you: authenticate first,
> for example with `--identity` or the runtime's own login.

---

### Question 22
<!-- objective: 2.2 -->

A team sets `ci.enabled: true` and leaves `ci.groups.mode` unset. In GitHub Actions, a custom command with two
named steps runs `atmos terraform apply` in each step. Which TWO statements describe the log groups? (Select TWO)

- **a) Each step appears as one collapsible group labeled with the step name** <-
- **b) The `init` and `apply` phases of each nested apply stay flat inside the step's group** <-
- c) The default mode is `invocation`, so the whole custom command appears as one single group
- d) Groups would also appear with `ci.enabled: false`, because GitHub Actions supports them natively
- e) Each group label shows the full command line, including flag values, for traceability

> **Explanation:** The default mode is `auto`, the finest grouping that applies: one group per workflow or
> custom-command step, labeled with the step name. CI providers do not nest groups, so the child `atmos` command
> detects the open group and its phases stay flat inside it. Grouping needs both `ci.enabled: true` and a
> grouping-capable provider, and labels are masked, with invocation labels leaving out flags and their values.

---

### Question 23
<!-- objective: 6.2 -->

A pipeline runs `atmos pro lock --component vpc --stack prod` and then a 20-minute apply. A minute after the lock,
another pipeline was able to plan `vpc` in `prod`. What is the cause and the fix?

- a) The lock holds until `atmos pro unlock` runs, so the other pipeline must have skipped the lock check
- **b) Without `--ttl` the lock lasts 30 seconds; pass a TTL in seconds that covers the apply, such as `--ttl 1800`** <-
- c) Without `--ttl` the lock lasts 30 seconds; pass a duration that covers the apply, such as `--ttl 30m`
- d) Without `--message` the lock is only advisory; set a message so that Atmos Pro enforces the lock

> **Explanation:** `--ttl` defaults to 30 seconds, so a lock taken without it expires long before a long apply
> ends. The flag is an integer number of seconds, so a duration string such as `30m` is not accepted. `--message`
> only changes the text other users see (default "Locked by Atmos"), and the pipeline should still run
> `atmos pro unlock` when it finishes.

---

### Question 24
<!-- objective: 3.3 fixture: q0174 -->

`atmos.yaml` defines two custom commands under `svc`:

```yaml
commands:
  - name: svc
    commands:
      - name: restart
        flags:
          - name: wait
            description: Seconds to wait between batches
            default: 15
        steps: ["echo restarting after {{ .Flags.wait }}s"]
      - name: status
        flags:
          - name: region
            default: us-east-2
        steps: ["echo status in {{ .Flags.region }}"]
```

What happens?

- a) Atmos converts `15` to the string `"15"`, and `atmos svc restart` runs with that default
- b) Atmos fails to load `atmos.yaml`, so neither custom command nor any other command runs
- **c) Atmos warns that it skips `restart`; `svc status` works, and `svc restart --help` fails on the invalid default** <-
- d) The `--wait` flag silently gets an empty default, so `{{ .Flags.wait }}` renders as an empty string

> **Explanation:** A flag without `type` is a string flag, and its YAML `default` must match that type, so an
> unquoted `15` is rejected rather than coerced. Atmos prints a warning that it is skipping the invalid command,
> keeps every other custom command working, and running the broken command, even with `--help`, fails with
> `invalid default value for custom command flag` and a hint to quote the default.

---

### Question 25
<!-- objective: 1.3 -->

A pull request changes the `vars` of `vpc` in `dev`, and `dns` in `dev` depends on `vpc`. How does
`atmos list affected --include-dependents` show `dns`?

- a) Nested under the `vpc` row, like the `dependents` list of `describe affected`
- b) As its own row that repeats the reason of `vpc`, which is `stack.vars`
- c) Not at all, unless `--flatten` is also passed to `list affected`
- **d) As its own row with reason `dependent`, and with `depth` 1 for custom columns** <-

> **Explanation:** `list affected --include-dependents` adds each dependent as a separate row with reason
> `dependent`, and exposes `depth` (0 for directly affected, 1 for a direct dependent) and `is_dependent` for custom
> columns. Nesting under a `dependents` list is the `describe affected` shape, and `--flatten` is a
> `describe affected` flag; `list affected` rows are always flat.

---

### Question 26
<!-- objective: 5.3 -->

Which THREE statements about the `spec` of a devcontainer in `atmos.yaml` are true? (Select THREE)

- **a) `spec` can be a list, such as an `!include` of `devcontainer.json` and then an override map, merged in order** <-
- b) `spec.name` is required, and a devcontainer whose spec omits it is rejected
- **c) Fields Atmos does not support, such as `features` or `postCreateCommand`, are ignored** <-
- d) Devcontainer settings can be overridden with `ATMOS_DEVCONTAINER_*` environment variables
- **e) The merged spec must set `image` or `build`, and a `build` without `dockerfile` is invalid** <-
- f) `atmos devcontainer remove` also deletes the container image and its named volumes

> **Explanation:** A list `spec` is merged in order, with later entries overriding earlier ones, which lets a team
> reuse its `devcontainer.json`. Atmos applies only the fields it supports and ignores the rest with a debug log, and
> a spec needs `image` or `build`, with `dockerfile` required for a build. The name defaults to the devcontainer key,
> the section has no environment variable overrides, and `remove` keeps the image and named volumes.

---

### Question 27
<!-- objective: 1.4 fixture: q0177 -->

In the `staging` stack, `web` depends on `cluster`, and `cluster` depends on `network`, all through
`dependencies.components`. An engineer runs:

```bash
atmos list dependencies web -s staging --direction forward --format json
```

What does the output contain?

- **a) One entry for `web` whose `depends_on` lists only `cluster`, with no `required_by` key** <-
- b) One entry for `web` whose `depends_on` lists `cluster` and `network`, with no `required_by` key
- c) One entry for `web` whose `depends_on` lists only `cluster`, and an empty `required_by` list
- d) One entry for `web` whose `depends_on` lists `cluster`, with `network` nested under `cluster`

> **Explanation:** The default tree format shows the whole chain, but JSON and YAML list only direct edges, so
> `network` does not appear and nothing is nested. With `--direction forward` only `depends_on` is requested, and the
> key of the direction that was not requested is omitted rather than printed as an empty list.

---

### Question 28
<!-- objective: 5.2 -->

A repository uses Husky, which sets `core.hooksPath` to `.husky`. An engineer configures `git.hooks` in `atmos.yaml`
and runs `atmos git hooks install --force`. What happens?

- a) `--force` resets `core.hooksPath` and writes the Atmos shims into `.git/hooks`
- b) Atmos writes its shims into `.husky` and backs up the Husky scripts it replaces
- c) Atmos installs its shims and converts the Husky scripts into `git.hooks` entries
- **d) Atmos refuses to install and leaves the `.husky` directory untouched** <-

> **Explanation:** `atmos git hooks install` refuses to install when `core.hooksPath` is configured, even with
> `--force`, and preserves that directory and its files until the team reconciles the existing hook manager. `--force`
> only allows replacing custom hooks in the normal hooks directory, backing up recognized pre-commit-framework hooks.
> Installing never converts another tool's configuration into `git.hooks`.

---

### Question 29
<!-- objective: 3.3 -->

A custom command declares `dependencies: {workflows: [build]}`, and running it fails with a message that the entry
"must set 'file' outside a workflow file". What is the fix?

- **a) Write the entry as an object with `name: build` and a `file:` that names the workflow file** <-
- b) Move the `build` workflow into a file next to `atmos.yaml`, where a bare name is resolved
- c) Make `build` unique under `workflows.base_path`, so that Atmos can find its file by scanning
- d) Call the workflow from a step instead, because `dependencies` accepts only custom commands

> **Explanation:** A custom command has no current workflow file to resolve a bare name against, so each
> `dependencies.workflows` entry must be an object with a required `file:`. Atmos does not look next to
> `atmos.yaml` or scan `workflows.base_path` for a unique name. `dependencies` accepts both custom commands and
> workflows.

---

### Question 30
<!-- objective: 2.3 -->

A CI pipeline with planfile storage sets `components.terraform.planfiles.verify: warn` and leaves `required` unset.
The plan job for one component was skipped, so no stored plan exists when `atmos terraform deploy` runs for it. What
happens?

- **a) The deploy applies a freshly generated plan and logs a warning** <-
- b) The deploy fails, because `required` defaults to `true` whenever storage is configured
- c) The deploy fails, because `verify: warn` relaxes only drift, never a missing stored plan
- d) The deploy skips the component and exits successfully without applying it

> **Explanation:** When `required` is unset it tracks verify strictness: a stored plan is required only when
> verification resolves to `fail`, which is the CI default with storage but not this team's `warn`. So the deploy
> applies a fresh plan with a warning. Storage alone does not make a plan required, and Atmos does not silently skip
> the component.

---

### Question 31
<!-- objective: 2.4 -->

`ci.cache` sets `enabled: true` and `auto: both` with the default key. A job also ends with an explicit
`atmos ci cache save` step. `toolchain.lock.yaml` has not changed, and the first Atmos command of the job restored the
cache with an exact hit on that key. What does the final save step do?

- a) It overwrites the existing entry under the same key with the job's current cache content
- b) It uploads a second copy under a key with a run suffix, so that the two saves do not collide
- c) It saves under a new key, because the default key is derived from the commit SHA of each run
- **d) It skips the save, because the exact key was an exact restore hit and entries are write-once** <-

> **Explanation:** Cache entries are write-once: Atmos records how each key was restored and skips a save when the
> exact key was an exact hit or has already been saved, so automatic and manual saves never double up. The default
> key comes from the `toolchain.lock.yaml` hash plus OS and architecture, not from the commit, so it changes only when
> the lockfile does.

---

### Question 32
<!-- objective: 3.4 -->

A standalone CLI app `deploy.star` built with `cli.command` takes a `<service>` argument and a `--replicas` flag, and
its `validate` callback calls `fail("replicas must be positive")` when replicas is below 1. A CI wrapper runs
`./deploy.star` (no service) and `./deploy.star api -r 0`. Which exit statuses do the two runs return?

- a) 1 and 1, because every error a script reports exits with status 1
- b) 2 and 2, because a failure raised inside `validate` is a usage error
- **c) 2 and 1, because the missing argument is a usage error and `fail()` is the script's own error** <-
- d) 1 and 2, because a missing argument is a script error and `validate` failures are usage errors

> **Explanation:** Command-line mistakes such as a missing argument are usage errors: Atmos prints the problem, the
> usage line and a hint, and exits with status 2. A `validate` callback that returns `False` is also status 2, but a
> `fail()` raised by the script's own code, including inside `validate`, exits with status 1.

---

### Question 33
<!-- objective: 1.4 fixture: q0183 -->

The `qa` stack has this dependency chain, and only `portal` is tagged:

```yaml
components:
  terraform:
    network: {vars: {cidr_block: 10.30.0.0/16}}
    queue: {dependencies: {components: [{name: network}]}}
    portal:
      metadata: {tags: [customer-facing]}
      dependencies: {components: [{name: queue}]}
    reports: {dependencies: {components: [{name: network}]}}
```

What does `atmos list dependencies --tags customer-facing -s qa --direction forward` show?

- a) `portal` alone, because `queue` and `network` are not tagged `customer-facing`
- b) Nothing, because a tag filter needs every component in the chain to carry the tag
- c) `portal`, `queue` and `network` as three separate top-level entries
- **d) `portal` as the only top-level entry, with `queue` and then `network` in its subtree** <-

> **Explanation:** `--tags` and `--labels` on `list dependencies` choose only the top-level entries, like `--stack`,
> while dependency subtrees still traverse the full graph. So the tagged `portal` is shown with its whole forward
> chain, and untagged components such as `reports` are not shown as entries of their own. Tags never filter the
> components inside a subtree.

---

### Question 34
<!-- objective: 2.4 -->

GitHub withholds the Actions cache runtime credentials from `run:` steps. Which TWO wirings store the Atmos cache
without exposing an Actions runtime token to any step of the job? (Select TWO)

- **a) `uses: cloudposse/atmos/actions/cache@v1` before the steps that run Atmos** <-
- **b) `atmos ci cache paths --format=github`, then `actions/cache@v4` with that step's `key`, `path` and `restore-keys`** <-
- c) `github-runtime` in its default `mode: output`, passing its outputs to the `atmos ci cache restore` and `save` steps
- d) `github-runtime` with `mode: env`, followed by plain `atmos ci cache restore` and `atmos ci cache save` steps
- e) `atmos ci cache save` in a `run:` step that has `GITHUB_TOKEN` and `permissions: actions: write`

> **Explanation:** The composite cache action and the explicit `ci cache paths` plus `actions/cache` form let Atmos
> compute only the key and paths, while the native `actions/cache` action stores the data with its own credentials.
> The `github-runtime` action surfaces the runtime token, scoped to the cache steps in `output` mode or ambient to
> every later step in `env` mode. A `run:` step with only `GITHUB_TOKEN` cannot reach the cache service at all.

---

### Question 35
<!-- objective: 2.5 -->

A pull-request workflow checks out the repository, writes job summaries and posts plan comments. It sets
`ci.checks.enabled: false` and uses no cloud authentication. What is the smallest `permissions` block it needs?

- **a) `contents: read` and `pull-requests: write`** <-
- b) `contents: read`, `comments: write` and `checks: write`
- c) `contents: read`, `issues: write` and `statuses: write`
- d) `contents: read`, `pull-requests: write` and `checks: write`

> **Explanation:** PR comments need `pull-requests: write`, checkout needs `contents: read`, and job summaries and
> output variables need no permission. GitHub has no `comments: write` scope, and the docs use `pull-requests: write`
> rather than `issues: write` for comments. With checks disabled in `atmos.yaml`, `checks: write` can be dropped.

---

### Question 36
<!-- objective: 2.5 -->

A deploy job adds `environment: production` and runs `atmos terraform deploy vpc -s prod`. Which statement is
correct?

- a) Atmos reads the job's `environment:` name and uses it as the stack, so `-s prod` is ignored
- b) The required approval rule is configured in `atmos.yaml` under `ci`, and GitHub enforces it
- c) The deploy fails, because the GitHub environment name must match the Atmos stack name
- **d) The environment gates the job with approvals set in repository settings, independent of the stack** <-

> **Explanation:** A GitHub environment gives the job per-environment secrets and variables, required manual
> approvals configured in the repository settings, and deployment history. The environment and the Atmos stack are
> independent: one gates the workflow job, the other selects stack configuration, and nothing requires them to share
> a name. Atmos neither reads the environment name nor configures approval rules.

---

### Question 37
<!-- objective: 5.3 -->

`atmos.yaml` sets `components.container.base_path: containers`, and engineers run Atmos from different folders. A
stack defines:

```yaml
components:
  container:
    api:
      component: api
      build:
        context: app
        dockerfile: docker/Dockerfile.prod
```

Which Dockerfile does the build use?

- a) `docker/Dockerfile.prod` under the directory from which `atmos` is invoked
- b) `containers/api/docker/Dockerfile.prod`, relative to the component directory
- **c) `containers/api/app/docker/Dockerfile.prod`, relative to the build context** <-
- d) `docker/Dockerfile.prod` next to the stack manifest that declares the component

> **Explanation:** Relative paths in a container component resolve against the component's own directory, the
> container base path plus `component:`, so the context is `containers/api/app`. A relative `build.dockerfile` then
> resolves against that context, following the Docker and Compose convention. Neither the invocation directory nor
> the stack manifest's folder is used.

---

### Question 38
<!-- objective: 4.2 fixture: q0188 -->

The `prod` stack imports `catalog/hooks`:

```yaml
# stacks/catalog/hooks.yaml
hooks:
  budget: {kind: infracost, events: [after.terraform.plan]}
  scan: {kind: checkov, events: [before.terraform.apply]}
```

```yaml
# stacks/deploy/prod.yaml
import: [catalog/hooks]
vars: {stage: prod}
terraform:
  hooks:
    scan: {on_failure: fail}
components:
  terraform:
    queue:
      hooks:
        budget: {events: [after.terraform.apply]}
```

What does `atmos describe component queue -s prod` show under `hooks`?

- a) `budget` runs on `after.terraform.plan` and `after.terraform.apply`, and `scan` has `on_failure: fail`
- b) `budget` has `events: [after.terraform.apply]` and no `kind`, and `scan` has `on_failure: fail`
- **c) `budget` keeps `kind: infracost` with `events: [after.terraform.apply]`, and `scan` has `on_failure: fail`** <-
- d) `budget` keeps `kind: infracost` with `events: [after.terraform.apply]`, and `scan` has no `on_failure`

> **Explanation:** Hooks merge by name, field by field, from the global `hooks` through `terraform.hooks` to the
> component. The component's partial `budget` keeps the inherited `kind`, while its `events` list replaces the
> global list instead of being appended. The `terraform.hooks` entry adds `on_failure: fail` to `scan` even though
> the component defines hooks of its own.

---

### Question 39
<!-- objective: 6.2 -->

A team adds `atmos pro commit -m "chore: format"` to a workflow triggered by `push` on `main`, and the step fails.
Why?

- a) On `push` events it commits to `GITHUB_REF_NAME`, which is protected, so `--branch` must name another branch
- **b) It needs `GITHUB_HEAD_REF`, which GitHub sets only on `pull_request` events, so it runs only in PR workflows** <-
- c) `--message` rejects text that contains a colon, so the conventional-commit prefix fails validation
- d) It needs `--comment` as well, because every Atmos Pro commit must also post a PR comment

> **Explanation:** `atmos pro commit` commits to the pull request's head branch, which it reads from
> `GITHUB_HEAD_REF`; GitHub sets that variable only on `pull_request` events, so the command fails in `push` and
> `schedule` workflows. There is no `--branch` flag. `--message` is required and limited only by length, and
> `--comment` is optional.

---

### Question 40
<!-- objective: 3.4 fixture: q0190 -->

A CI step runs a standalone Atmos script with a profile:

```bash
atmos --profile qa ./ship.star api
```

It exits with status 2 before the script starts. What is the cause and the fix?

- a) Flags before the script path are passed to the script, which has no `--profile`; move it after `api`
- **b) The space form is ambiguous because `qa` could be the script path; write `--profile=qa` instead** <-
- c) Profiles are not supported for scripts; set the profile in the script's shebang line instead
- d) A script must be started without `atmos`, so the step should run `./ship.star --profile qa api`

> **Explanation:** Atmos global flags go between `atmos` and the script path, and `--profile` and `--identity` must
> use the `--flag=value` form there; the space form is rejected with a hint to write `--profile=qa`. Everything after
> the script path belongs to the script, so moving the flag after it hands `--profile` to the script instead. The
> shebang can carry global flags, but the profile itself is supported on the command line.

---

### Question 41
<!-- objective: 5.4 fixture: q0191 -->

A stack defines an emulator component `cloud-sim` with `driver: floci/aws`, and Terraform components must run
against it without a cloud account. Which identity in `atmos.yaml` does `atmos auth validate` accept?

- a)
```yaml
auth:
  identities:
    sandbox-aws:
      kind: aws/emulator
      emulator: cloud-sim
      via:
        identity: runner-base
```
- **b)** <-
```yaml
auth:
  identities:
    sandbox-aws:
      kind: aws/emulator
      emulator: cloud-sim
      default: true
```
- c)
```yaml
auth:
  identities:
    sandbox-aws:
      kind: emulator/aws
      emulator: cloud-sim
      default: true
```
- d)
```yaml
auth:
  identities:
    sandbox-aws:
      kind: aws/emulator
      principal:
        region: us-east-2
```

> **Explanation:** An emulator identity is a root identity whose credentials come from the running emulator, so it
> must name the emulator component with `emulator:` and must not chain through `via`. Atmos rejects a missing
> `emulator` value even when a region is given. The kind names the cloud first, `aws/emulator`, so `emulator/aws` is
> rejected as an unsupported identity kind.

---

### Question 42
<!-- objective: 1.4 -->

Which of these commands does Atmos accept?

- a) `atmos terraform plan --affected --all --tags networking --labels ci=auto`
- b) `atmos terraform plan --affected --components vpc,dns`
- **c) `atmos terraform plan --affected --tags networking --labels ci=auto`** <-
- d) `atmos terraform plan vpc --affected -s prod`

> **Explanation:** `--affected` cannot be combined with the other multi-component flags `--all`, `--components` or
> `--query`, but it composes with `--stack`, `--tags` and `--labels` to narrow the affected set. A positional
> component together with multi-component flags is also rejected.

---

### Question 43
<!-- objective: 4.3 -->

A team adds a Starlark lifecycle hook on `after.terraform.output` that runs `print("owner check passed")`. Since then,
`atmos terraform output vpc -s dev --format=json | jq .` fails to parse. What is the fix?

- **a) Replace `print()` with `ui.success()`, which writes to stderr and keeps stdout for data** <-
- b) Nothing in the hook: Atmos sends hook output to stderr, so the failure comes from elsewhere
- c) Nothing in the hook: Atmos suppresses `print()` in hooks whenever stdout is piped
- d) Add `--logs-level=Off`, which silences hook `print()` output together with the logs

> **Explanation:** A hook script's `print()` writes to stdout like anywhere else, so on a data-producing command the
> text lands in the data that `jq` reads. The `ui.info`, `ui.success` and `ui.warning` functions write to stderr and
> leave stdout clean. Atmos neither redirects nor suppresses `print()`, and it is not logging, so the log level does
> not affect it.

---

### Question 44
<!-- objective: 6.3 -->

`atmos list instances --upload` sends a large inventory, Atmos splits it into chunks, and the server still answers
one chunk with HTTP 413. What does Atmos do?

- a) It resends only the rejected chunk, split in half, under the same batch ID
- **b) It restarts the complete upload with a fresh batch ID and half the byte budget, up to three times** <-
- c) It fails at once with a hint to raise `settings.pro.max_payload_bytes` above the server limit
- d) It splits the largest component across several requests, so no request exceeds the limit

> **Explanation:** Atmos chunks uploads larger than `settings.pro.max_payload_bytes` (default 3 MiB) and adds batch
> metadata for reassembly. A 413 restarts the whole upload with a new batch ID and a halved budget, at most three
> times. The default leaves headroom below the server limit, so raising it is not the fix, and a single component
> that is rejected on its own cannot be split and fails with a hint to reduce it.

---

### Question 45
<!-- objective: 4.3 -->

A `kind: steps` hook on `before.terraform.test` has a hook-level `retry`. Its steps are, in order: apply a fixture
component, seed test data (not safe to repeat), and run a readiness check. The readiness check fails on the first
attempt. What does the retry do?

- a) It reruns only the readiness check, because completed steps are recorded and skipped
- **b) It reruns the whole list from the first step, so the seed step runs a second time** <-
- c) It reruns the readiness check only when `on_failure: warn` is set, and otherwise stops
- d) It reruns from the readiness check with the environment that earlier `env` steps exported

> **Explanation:** Steps in a `kind: steps` hook run in order and stop at the first failure, and a hook-level
> `retry` reruns the entire ordered list, so only steps that are safe to repeat belong in a retried list. `on_failure`
> decides what the failure means for the Terraform operation, not how retries work. State from an `env` step lives
> only for one hook invocation and is reset for every retry.

---

### Question 46
<!-- objective: 3.4 -->

A `type: test` step sets no `fail` or `output` options and has three checks: `health`, `endpoints` and `login`. None
of them sets `when`. The `health` check fails. What happens?

- a) `endpoints` and `login` are skipped, because a step without `when` runs only after success
- b) The group stops at `health`, because test groups fail fast by default
- **c) `endpoints` and `login` still run, and the group fails after they finish** <-
- d) All checks run and the group passes, because `best_effort` is the default policy

> **Explanation:** The default `fail.mode` of a test group is `wait_all`: independent checks keep running, and the
> group fails at the end if unhandled failures remain. Unlike ordinary workflow steps, a test check with no `when`
> runs even after an earlier check failed. The default `output: failures` also hides the logs of successful checks.

---

### Question 47
<!-- objective: 6.3 -->

A stack uses `!terraform.state` and `!terraform.output` in `vars`, and `!labels` and `{{ .atmos_component }}` in its
`settings.pro` workflow inputs. The team wants to upload the inventory to Atmos Pro without reading any Terraform
state, while keeping those inputs resolved. Which command fits?

- a) `atmos list instances --upload --process-functions=false`
- b) `atmos list instances --upload --process-templates=false`
- **c) `atmos list instances --upload --skip terraform.state --skip terraform.output`** <-
- d) `atmos list instances --upload --tags platform --skip terraform.state --skip terraform.output`

> **Explanation:** `--skip` turns off one YAML function per occurrence, so skipping the two backend-reading
> functions avoids state reads while `!labels`, `!template` and Go templates still resolve the workflow inputs.
> `--process-functions=false` would leave every YAML function unevaluated, and `--process-templates=false` would
> leave the template inputs unrendered. The upload is always unfiltered, so `--tags` is not supported with
> `--upload`.

---

### Question 48
<!-- objective: 2.5 -->

The `iam` component carries `metadata.labels.ci: manual` and a `settings.validation` entry of `schema_type: opa`
whose policy adds an error when `input.process_env.GITHUB_ACTIONS == "true"` and the `ci` label is `manual`. An
engineer starts a GitHub Actions workflow by hand (`workflow_dispatch`) that runs `iam`. What happens?

- **a) Validation fails when `iam` runs in GitHub Actions, and the manually started workflow is blocked too** <-
- b) The job for `iam` is skipped and stays green, so the rest of the matrix continues without it
- c) Manually started workflows bypass the policy, so it blocks only `push` and `pull_request` runs
- d) The policy takes effect only when the matrix was built with `--labels`, which links it to the label

> **Explanation:** The policy is attached to the component through `settings.validation` and fails validation
> whenever the component runs in GitHub Actions; it does not skip the job. Because it checks only the
> `GITHUB_ACTIONS` variable and the label, it also blocks manually triggered workflows. Labels select which
> components a matrix includes, while the policy blocks execution independently of how the matrix was built.

---

### Question 49
<!-- objective: 5.4 -->

Which TWO statements about emulator state are true? (Select TWO)

- a) Emulators are ephemeral unless the component sets `ephemeral: false`
- **b) By default, state is kept in a host directory under the XDG cache, and `atmos emulator down` keeps it** <-
- c) `atmos emulator down --ephemeral` removes the container and also discards its persisted state directory
- **d) `atmos emulator reset` removes the container and deletes the state, asking first unless `--force` is set** <-
- e) State lives in a named Docker volume per instance, so `docker volume prune` on the runner wipes it

> **Explanation:** `ephemeral` defaults to `false`, so emulators persist state by bind-mounting a per-instance host
> directory under the XDG cache, and `down` always keeps it. `reset` stops and removes the container and deletes that
> directory, with a confirmation prompt unless `--force` is set. `--ephemeral` is an `up` flag that starts a
> throwaway instance, and no named Docker volume is involved.

---

### Question 50
<!-- objective: 2.6 fixture: q0200 -->

A repository keeps a valid `.github/workflows/lint.yml` and adds this Gitea workflow:

```yaml
# .gitea/workflows/apply.yml
name: apply
on:
  push:
    branch: main
jobs:
  apply:
    runs-on: ubuntu-latest
    steps:
      - run: atmos terraform apply network -s prod
```

The CI step `atmos ci validate` passes, but the workflow never triggers. Why did validation not catch it?

- a) The linter accepts every Gitea extension, so it never reports problems in Gitea workflows
- b) The command needs `--format=gitea` to apply Gitea rules to `.gitea/workflows`
- **c) By default it checks only `.github/workflows`; pass `--workflow-path .gitea/workflows`** <-
- d) It checks both folders, but reports problems in `.gitea/workflows` only as warnings

> **Explanation:** `atmos ci validate` lints GitHub-Actions-compatible syntax and, by default, checks only
> `.github/workflows`, so the Gitea file is never read. With `--workflow-path .gitea/workflows` it reports the
> unexpected `branch` key under `push` and fails. The output formats are text, rich and SARIF, and Gitea-only
> extensions may themselves be reported.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b | 2 | d | 3 | c |
| 4 | a | 5 | b | 6 | d |
| 7 | a | 8 | b,c,f | 9 | d |
| 10 | d | 11 | d | 12 | a |
| 13 | c | 14 | a | 15 | a |
| 16 | b,e | 17 | b | 18 | b |
| 19 | c | 20 | b | 21 | b,e |
| 22 | a,b | 23 | b | 24 | c |
| 25 | d | 26 | a,c,e | 27 | a |
| 28 | d | 29 | a | 30 | a |
| 31 | d | 32 | c | 33 | d |
| 34 | a,b | 35 | a | 36 | d |
| 37 | c | 38 | c | 39 | b |
| 40 | b | 41 | b | 42 | c |
| 43 | a | 44 | b | 45 | b |
| 46 | c | 47 | c | 48 | a |
| 49 | b,d | 50 | c | | |
