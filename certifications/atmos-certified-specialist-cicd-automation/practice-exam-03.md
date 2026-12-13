# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001) - Practice Exam 3 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 2.1 -->

A team runs Atmos in Jenkins, which has no native Atmos CI provider. `atmos.yaml` sets `ci.enabled: true`, and the job
runs `atmos terraform plan api -s staging --ci` with `ATMOS_CI_SUMMARY=$WORKSPACE/plan-summary.md` exported and
`ATMOS_CI_OUTPUT` unset. Where do the job summary and the step outputs go?

- a) The summary goes to `$GITHUB_STEP_SUMMARY` and the outputs to `$GITHUB_OUTPUT`, as on GitHub
- b) Nowhere, because Jenkins is not a recognized CI provider and nothing is reported
- **c) The summary is appended to `plan-summary.md`, and the outputs print to stderr** <-
- d) The summary is appended to `plan-summary.md`, and the outputs print to stdout

> **Explanation:** Forced CI mode (`--ci`) on an unrecognized platform selects the `generic` provider, which appends the
> summary to the file named by `ATMOS_CI_SUMMARY` and, without `ATMOS_CI_OUTPUT`, prints the outputs to stderr. The
> `GITHUB_*` files belong to the GitHub provider. An unrecognized platform still reports through the generic provider,
> and stdout stays reserved for command data.

---

### Question 2
<!-- objective: 1.1 -->

A pull request introduces Atmos to an existing repository, so the base commit on `main` contains no Atmos stack
manifests. The PR job runs `atmos describe affected --base origin/main` on the branch. What is the result?

- **a) Every component in HEAD is reported as affected, with a warning that the base is treated as empty** <-
- b) The command fails, because the stack configuration of the base commit cannot be processed
- c) An empty list, because there is no earlier configuration to compare the branch against
- d) The command fails until it is run again with `--clone-target-ref` to rebuild the base

> **Explanation:** When the base has no stack manifests, Atmos treats it as empty and reports all HEAD components as
> affected, logging that this is expected for greenfield branches. It does not fail on the missing base, it does not
> return an empty list (everything is new relative to the base), and no extra flag is needed to recover.

---

### Question 3
<!-- objective: 3.1 -->

A workflow sets `output: log` at the workflow level. One step needs a live window of recent output that collapses when
the step succeeds, and another step should print nothing and rely only on its exit code. Which step-level values do
this?

- a) `output: stream` on the first step and `output: quiet` on the second
- b) `output: capture` on the first step and `output: none` on the second
- **c) `output: viewport` on the first step and `output: none` on the second** <-
- d) Neither, because a step cannot override the workflow-level `output` mode

> **Explanation:** The output modes are `raw` (the default), `log`, `viewport` and `none`, and a step-level `output`
> overrides the workflow-level default for that step. `viewport` shows a live window that collapses on success, and
> `none` suppresses output. `capture` and `stream` are `exec.run` modes inside script steps and fail validation as step
> output modes, and `quiet` is not a mode at all.

---

### Question 4
<!-- objective: 5.1 fixture: q0104 -->

A project pinned to edition `2026-12` sets this in `atmos.yaml`:

```yaml
toolchain:
  install: lazy
```

What does `atmos validate stacks` do?

- a) Validates successfully, because Atmos ignores the value and uses the edition default
- **b) Fails with `invalid toolchain.install` and a hint that lists the four valid values** <-
- c) Validates successfully, because only `atmos toolchain` commands read the install policy
- d) Validates successfully, because Atmos falls back to `never` and installs nothing

> **Explanation:** An unknown `toolchain.install` value fails when the configuration loads, so every command fails,
> including `validate stacks`, with a hint listing `never`, `declared`, `auto` and `always`. The value is not ignored
> or replaced by the edition default or by `never`, and configuration loading is shared by all commands, not only the
> toolchain ones.

---

### Question 5
<!-- objective: 1.1 -->

`atmos.yaml` sets `ci.enabled: true`. In a GitHub Actions `pull_request` job, a step runs
`atmos describe affected --base HEAD~1`. Which commit does Atmos compare against?

- a) The fork point of the PR branch, because CI auto-detection overrides flags inside CI
- b) `refs/remotes/origin/HEAD`, because `--base` is ignored when `ci.enabled` is true
- **c) `HEAD~1`, and no `Auto-detected CI base` line is logged** <-
- d) None, because `--base` conflicts with CI auto-detection and the command fails

> **Explanation:** The base precedence is `--base`, then the deprecated `--ref`/`--sha`, then CI auto-detection (only
> with `ci.enabled: true`), then `refs/remotes/origin/HEAD`. An explicit `--base` always wins, so auto-detection does
> not run and logs nothing. The flag is neither ignored nor in conflict with CI mode.

---

### Question 6
<!-- objective: 1.2 -->

A Lambda component declares:

```yaml
dependencies:
  folders:
    - src/orders
  files:
    - "config/**/*.json"
```

Which statement about these entries is correct?

- a) The folder entry matches only files directly in `src/orders`, so nested handler files are not watched
- **b) The folder entry matches changes at any depth, and the files entry matches JSON files under `config/`** <-
- c) The files entry is invalid, because glob patterns are accepted only in `folders` entries
- d) The files entry must be wrapped in a `literal` object for the glob pattern to be expanded

> **Explanation:** A `folders` entry matches any change at any depth inside the folder, and string entries in both
> `files` and `folders` are glob patterns, so `config/**/*.json` matches JSON files at every depth under `config/`.
> The `literal` object form does the opposite of expanding a glob: it matches the exact path, glob characters
> included.

---

### Question 7
<!-- objective: 3.1 -->

A workflow has these steps:

```yaml
steps:
  - name: resolve
    type: shell
    command: export RELEASE_TAG=v2.4.0
  - name: pick
    type: env
    export: false
    vars:
      CLUSTER: blue
  - name: deploy
    type: shell
    command: ./deploy.sh "{{ .env.CLUSTER }}"
```

What does the `deploy` step receive?

- a) `RELEASE_TAG` in its environment, and `CLUSTER` both in the rendered command and in its environment
- **b) `blue` in the rendered command, but neither `RELEASE_TAG` nor `CLUSTER` in its environment** <-
- c) Nothing from either step, because `export: false` also hides `CLUSTER` from `{{ .env.CLUSTER }}`
- d) Both variables in its environment, while the `{{ .env.CLUSTER }}` template renders empty

> **Explanation:** Each step runs as a separate subprocess, so a shell `export` does not reach later steps. A
> `type: env` step makes its values available to later `{{ .env.NAME }}` templates, and with `export: false` it does not
> add them to later child-process environments. The template still renders `blue`, so `export: false` does not hide it.

---

### Question 8
<!-- objective: 4.1 fixture: q0108 -->

A project pinned to edition `2026-12` contains this stack manifest:

```yaml
vars:
  stage: staging
components:
  terraform:
    database:
      hooks:
        announce:
          events:
            - before.terraform.paln
          kind: command
          command: ./scripts/announce.sh
          when: never
```

What does `atmos validate stacks` report?

- **a) It fails with `unsupported hook event` for `before.terraform.paln`, although the hook has `when: never`** <-
- b) It succeeds, because a hook with `when: never` is skipped before its events are checked
- c) It succeeds, and the typo is reported only when a `terraform plan` reaches that event
- d) It succeeds, because unmatched event names are skipped with a debug log under every edition

> **Explanation:** Under edition 2026-12, hook event names are validated during stack processing, before any event or
> `when` filtering, so the typo fails validation even for a hook that never runs. The check does not wait for a
> Terraform command. Only projects pinned to an edition before the `hooks.registered_events` transition keep the old
> behavior of skipping unknown events with a debug log.

---

### Question 9
<!-- objective: 1.2 -->

The component `billing` declares a secret whose `sops:` provider stores it in the literal file
`secrets/prod.enc.yaml`. A commit re-encrypts that file with a new value. Nothing else changes, and `billing` has no
`dependencies` section. What does `atmos describe affected` report for `billing`?

- a) Nothing, because the file is outside the component folder and missing from `dependencies.files`
- b) `affected: file`, the same reason that a `dependencies.files` entry produces
- **c) `affected: secret.file`, derived from the secret's `sops:` provider** <-
- d) `affected: stack.vars`, because the decrypted secret value changed between commits

> **Explanation:** Atmos works out the SOPS file from the secret's `sops:` provider and reports `secret.file` when that
> file changes, with no `dependencies` entry needed. The `file` reason belongs to `dependencies.files`. `describe
> affected` runs without credentials and never decrypts values, and the merged `vars` did not change.

---

### Question 10
<!-- objective: 3.2 -->

A workflow continues after this step fails:

```yaml
steps:
  - name: apply
    type: atmos
    command: terraform apply app -s dev -auto-approve
  - { name: smoke, type: shell, command: ./smoke.sh }
  - { name: teardown, type: shell, command: ./teardown.sh, when: always }
  - { name: page-oncall, type: shell, command: ./page.sh, when: failure }
  - { name: lint, type: shell, command: tflint, continue: always }
  - { name: report, type: shell, command: ./report.sh, when: success }
```

The `apply` step fails. Which TWO later steps run? (Select TWO)

- a) `smoke`, which has no `when`
- **b) `teardown`, which has `when: always`** <-
- **c) `page-oncall`, which has `when: failure`** <-
- d) `lint`, which has `continue: always` and no `when`
- e) `report`, which has `when: success`

> **Explanation:** After a failure, Atmos keeps evaluating later steps, and the run still exits with the original
> failure. Steps with `when: always` or `when: failure` run. An omitted `when` means success-only, so `smoke` is
> skipped, and so is `lint`, because `continue` is evaluated only after a step runs and does not change whether it
> starts. `when: success` does not match, because the running status is already `failure`.

---

### Question 11
<!-- objective: 6.1 -->

A team connects its GitHub Actions workflows to Atmos Pro. Which statement about the Atmos configuration is correct?

- **a) Only the workspace ID is required, and it is safe to commit to `atmos.yaml`** <-
- b) The workspace ID must be stored as an encrypted secret, because it authenticates the workflow
- c) `settings.pro.base_url` must name the workspace's own Atmos Pro URL, because it has no default
- d) The job needs `contents: write`, which lets Atmos exchange its token for an Atmos Pro token

> **Explanation:** `settings.pro.workspace_id` (or `ATMOS_PRO_WORKSPACE_ID`) is the only required setting, and it is not
> a secret. The base URL defaults to `https://app.cloudposse.com`, so it is set only to reach a different Atmos Pro
> API. The token exchange needs `id-token: write`, not `contents: write`.

---

### Question 12
<!-- objective: 1.2 -->

A component must be marked affected when the file `shared/env[1].yaml` changes. The entry
`files: ["shared/env[1].yaml"]` never matches it. Which entry matches that exact file?

- **a) `files: [{literal: "shared/env[1].yaml"}]`** <-
- b) `folders: ["shared/env[1].yaml"]`, because folder entries are not glob patterns
- c) `files: [{path: "shared/env[1].yaml", glob: false}]`
- d) `literal_files: ["shared/env[1].yaml"]` under `dependencies`

> **Explanation:** String entries in `dependencies.files` and `dependencies.folders` are glob patterns, so `[1]` is a
> character class. The object form `{literal: "..."}` matches the exact path. Folder entries are globs too, and
> `glob: false` and a `literal_files` key are not part of the schema.

---

### Question 13
<!-- objective: 3.2 -->

A workflow has these steps:

```yaml
steps:
  - name: lint
    type: shell
    command: tflint --recursive
    continue: always
  - name: plan
    type: atmos
    command: terraform plan app -s dev
  - name: alert
    type: shell
    command: ./notify.sh
    when: failure
```

`lint` fails and `plan` succeeds. What happens?

- **a) `plan` runs, `alert` is skipped, and the workflow exits successfully** <-
- b) `plan` and `alert` both run, and the workflow exits successfully
- c) `plan` runs and `alert` is skipped, but the workflow exits non-zero because `lint` failed
- d) `plan` is skipped, because `continue` is checked before `lint` runs, just like `when`

> **Explanation:** `continue` forgives the step's own failure, like `continue-on-error`: later steps run and the overall
> status is unaffected. Because the running status stays `success`, `when: failure` does not fire for a forgiven
> failure. `continue` is evaluated after the step runs, against its own outcome, unlike `when`.

---

### Question 14
<!-- objective: 1.3 -->

A CI job exports `ATMOS_TAGS=production` and then runs both `atmos describe affected` and `atmos list affected`
without a `--tags` flag. Which statement is correct?

- a) Both commands keep only the components tagged `production`
- b) Neither command reads tags from the environment, so only `--tags` filters them
- c) `list affected` keeps only `production` components, and `describe affected` ignores the variable
- **d) Only `describe affected` is narrowed, because `list affected` reads `ATMOS_COMPONENT_TAGS`** <-

> **Explanation:** `describe affected` reads `ATMOS_TAGS` (and `ATMOS_LABELS`), while `list affected` reads
> `ATMOS_COMPONENT_TAGS` and `ATMOS_COMPONENT_LABELS` independently. So the export narrows only `describe affected`.
> Both commands do read environment variables for these filters, just different ones.

---

### Question 15
<!-- objective: 3.2 -->

`atmos.yaml` sets `base_path: infra`. A workflow sets `working_directory: tools`, and one of its `type: shell` steps
sets `working_directory: scripts`. Where does that step run?

- a) In `infra/tools/scripts`, nested under the workflow-level directory
- **b) In `infra/scripts`, resolved against the Atmos `base_path`** <-
- c) In `scripts` under the folder that holds the workflow manifest
- d) In `scripts` under the directory where Atmos was started

> **Explanation:** For `shell`, `exec` and `atmos` steps, a relative `working_directory` resolves against `base_path`,
> and a step value replaces the workflow-level value instead of nesting under it. There is no rule relative to the
> workflow file. Resolving against the current directory applies to extended step types such as `archive` or `file`.

---

### Question 16
<!-- objective: 2.1 -->

A GitHub Actions job runs `atmos ci validate`, and `atmos.yaml` has no `ci` section. The findings appear in the log, but
no inline workflow annotations appear. Which change produces the annotations?

- **a) Set `ci.enabled: true`; annotations are then on by default** <-
- b) Set `ci.annotations.enabled: true`; `ci.enabled` does not matter for `ci validate`
- c) Run `atmos ci validate --format=sarif`, which publishes every finding as an annotation
- d) None, because annotations are emitted only for failed `atmos terraform plan` runs

> **Explanation:** In GitHub Actions, `ci validate` findings become annotations only when `ci.enabled: true` is set, and
> then they default to on (`ci.annotations.enabled: false` turns them off). Enabling annotations alone is not enough
> while `ci.enabled` is off. SARIF output deliberately publishes no annotations.

---

### Question 17
<!-- objective: 4.3 -->

Which TWO statements about skipping hooks on Terraform commands are correct? (Select TWO)

- **a) In `atmos terraform apply --all -s prod --skip-hooks=scan`, the `scan` hook is skipped for every component** <-
- **b) `ATMOS_SKIP_HOOKS=cost` skips only the hook named `cost`, and the other hooks still run** <-
- c) `--skip-hooks=trivy` skips every hook whose `kind` is `trivy`, whatever the hooks are named
- d) Hooks skipped this way leave no trace in the output unless the log level is `Debug`
- e) `--skip-hooks` on the outer command also skips the hooks of a nested `atmos terraform` run by a hook step

> **Explanation:** With `--all`, the flag is set on the shared invocation state, so it applies to every component the
> run visits, and the environment variable takes the same values as the flag. Names match hook map keys, not kinds.
> Skipped hooks are logged at `INFO` so CI output shows them, and the flag is per-invocation, so it does not reach
> nested commands.

---

### Question 18
<!-- objective: 1.4 fixture: q0118 -->

The `qa` stack contains:

```yaml
components:
  terraform:
    network: { vars: { cidr_block: 10.20.0.0/16 } }
    cluster: { dependencies: { components: [{ name: network }] } }
    dns-zone: { dependencies: { components: [{ name: network }] } }
    web: { dependencies: { components: [{ name: cluster }] } }
```

What does `atmos describe dependents network -s qa` return?

- **a) `cluster` and `dns-zone`** <-
- b) `cluster`, `dns-zone` and `web`
- c) `cluster` and `dns-zone`, with `web` in the `dependents` field of `cluster`
- d) An empty list, because `network` itself declares no `dependencies`

> **Explanation:** `describe dependents` returns only direct dependents, and each entry's own `dependents` field is
> not filled. `web` depends on `cluster`, not on `network`, so it appears only when you run the command for `cluster`
> or use `list dependencies --direction reverse`. The command looks for components that depend on `network`, not for
> what `network` depends on.

---

### Question 19
<!-- objective: 2.2 -->

In CI, `atmos terraform plan --all -s prod` plans five components: two have changes, one fails, and two are blocked
because the failed component is their dependency. What does Atmos report?

- a) Each component appends its own job summary as it finishes, and `exit_code` is `2` because changes exist
- **b) One aggregate summary after all workers finish, `exit_code` `1`, and the two blocked ones as skipped** <-
- c) One aggregate summary after all workers finish, `exit_code` `2`, and the two blocked ones as skipped
- d) One aggregate summary after all workers finish, `exit_code` `1`, and three components as failed

> **Explanation:** Multi-component plans write one deterministic aggregate summary after the scheduler finishes, which
> avoids concurrent writes to the summary file. The aggregate `exit_code` is `1` if any component failed, otherwise `2`
> when any changed. Dependency-blocked components are counted as skipped, separately from the failed one.

---

### Question 20
<!-- objective: 3.3 fixture: q0120 -->

`atmos.yaml` defines this custom command:

```yaml
commands:
  - name: workers
    commands:
      - name: resize
        description: Resize the worker pool.
        flags:
          - name: replicas
            shorthand: r
            type: int
            default: 4
            description: Number of workers
        steps:
          - "echo resizing to {{ .Flags.replicas }}"
```

Which statement is correct?

- a) A non-integer value such as `--replicas 2.5` is truncated to 2 instead of being rejected
- b) Adding `values: [2, 4, 8]` to the flag restricts it to those whole numbers
- c) Changing the type to `float` registers a string flag that accepts values such as `2.5`
- **d) `atmos workers resize --help` lists `-r, --replicas int` with `(default 4)`** <-

> **Explanation:** `type: int` registers a real integer flag: help shows its type and default, and a non-integer value
> such as `2.5` is rejected as an invalid argument rather than truncated. `values` restrictions are allowed only on string flags,
> so `values` on an int flag makes the command invalid. An unknown type such as `float` disables that command with an
> error that lists the supported types.

---

### Question 21
<!-- objective: 3.3 -->

The Atmos `base_path` is `/srv/infra`. A custom command sets `working_directory: ops`, and one of its steps sets
`working_directory: bin`. Where does that step run?

- a) In `/srv/infra/bin`, because step values resolve against `base_path` as in workflows
- b) In `bin` under the directory where `atmos` was invoked
- c) In `/srv/infra/ops`, because a step cannot override the command directory
- **d) In `/srv/infra/ops/bin`** <-

> **Explanation:** A relative command-level `working_directory` resolves against `base_path`, and a relative step-level
> value resolves against the command's resolved directory. This differs from workflow steps, where a step value
> resolves against `base_path`. Steps may override the directory, and the invocation directory is used only when the
> command sets none.

---

### Question 22
<!-- objective: 6.2 -->

A release job locks the `vpc` component in the `prod` stack with `atmos pro lock -c vpc -s prod --ttl 1800` and
finishes its work after five minutes. How does it release the lock?

- a) `atmos pro unlock --stack prod`, which releases every lock held in the stack
- b) `atmos pro unlock -c vpc -s prod --lock-id "$LOCK_ID"`, using the ID that `lock` printed
- c) It cannot, because a lock is held until its TTL expires and only then released
- **d) `atmos pro unlock -c vpc -s prod`, naming the same component and stack as the lock** <-

> **Explanation:** `atmos pro unlock` releases the lock on one component in one stack, and like `lock` it requires
> both `--component`/`-c` and `--stack`/`-s`. It has no lock-ID flag and no stack-wide form, so `--stack` alone fails
> because the component is missing. Releasing early is the purpose of the command; the TTL only bounds how long a
> forgotten lock survives.

---

### Question 23
<!-- objective: 5.1 -->

A project adds this to `atmos.yaml`, and a tool that only the public Aqua registry knows stops resolving:

```yaml
toolchain:
  registries:
    - name: corp
      type: aqua
      source: https://mirror.corp.example/aqua/pkgs
      priority: 50
```

What is the cause?

- a) Priority 50 overrides the curated `atmos-builtin` registry, which hides the public tools
- **b) Configuring any registry drops the implicit `aqua-public` registry, so it must be listed** <-
- c) Lower priority numbers are searched first, so `corp` shadows the public registry
- d) Registries without `type: atmos` are ignored, so only `atmos-builtin` is searched

> **Explanation:** `atmos-builtin` is always included at priority 100, and the default `aqua-public` registry (priority
> 10) is added only when `toolchain.registries` is omitted. Once you configure a registry, list the public Aqua
> registry yourself if you want it as a fallback. Higher numbers are searched first, overriding `atmos-builtin` needs a
> priority above 100, and `aqua` registries are fully supported.

---

### Question 24
<!-- objective: 5.2 -->

A CI job restores the native CI cache, which contains a clean workdir of the managed repository `flux-deploy` from an
earlier run. The job then runs `atmos git clone flux-deploy -- --no-tags`. What happens?

- a) The command fails with "destination exists", so the cached workdir must be deleted first
- **b) Atmos fetches and fast-forwards the restored workdir, and `--no-tags` is not used** <-
- c) Atmos deletes the restored workdir and runs a fresh `git clone --no-tags`
- d) Atmos fetches the restored workdir with `--no-tags` applied to the fetch

> **Explanation:** Clone is a reconcile operation: a present, clean workdir is fetched, checked out and fast-forwarded.
> Arguments after `--` are passed only to a fresh `git clone`, so they are not applied when the workdir is reconciled.
> A cache hit does not cause an error or a fresh clone.

---

### Question 25
<!-- objective: 6.2 -->

A job runs `atmos pro commit --all -m "chore: fmt"`. The commit it creates comes from `atmos-pro[bot]` and triggers the
workflow again. The job has no `if:` condition on the actor. What happens on the run triggered by the bot?

- a) The job commits again and keeps looping until someone cancels the workflow
- b) The command fails, because `atmos-pro[bot]` is not allowed to commit through the app
- c) The job loops, unless the command is run with `--no-loop`
- **d) The command detects the bot actor, exits with success, and commits nothing** <-

> **Explanation:** `atmos pro commit` prevents commit loops itself: when the run was triggered by `atmos-pro[bot]`, it
> exits early with a success message. An `if: github.actor != 'atmos-pro[bot]'` guard is optional and only saves
> running the job. The command does not fail for the bot, and there is no `--no-loop` flag.

---

### Question 26
<!-- objective: 4.2 fixture: q0126 -->

The `prod` stack defines two global hooks:

```yaml
hooks:
  pricing:
    events: [after.terraform.plan]
    kind: infracost
  lint:
    events: [after.terraform.plan]
    kind: tflint
```

Which override under `components.terraform.bucket.hooks` removes the inherited `pricing` hook from the merged `hooks`
of `bucket`?

- a) `pricing: {}`
- **b) `pricing: !unset`** <-
- c) `pricing: {events: []}`
- d) `pricing: null`

> **Explanation:** `!unset` deletes the inherited key, so only `lint` remains. An empty map merges into the inherited
> hook and changes nothing, and `null` leaves a `pricing` key in the result. An empty `events` list replaces the
> inherited list, and a hook with no events matches every lifecycle event, so it would run more often, not less.

---

### Question 27
<!-- objective: 2.2 -->

`atmos.yaml` sets `ci.enabled: true` and `ci.comments.enabled: true`, and the jobs run in GitHub Actions pull requests.
Which THREE statements about native CI reporting are correct? (Select THREE)

- **a) `atmos helmfile apply` writes a job summary that includes the masked command output in a collapsible section** <-
- **b) `atmos aws cloudformation apply` exports each stack Output as an `output_<Key>` variable** <-
- **c) `atmos terraform plan` can post its plan summary as a pull request comment** <-
- d) `atmos kubernetes plan` writes `has_changes` to `$GITHUB_OUTPUT`, so a later job can gate on it with `if:`
- e) Native `atmos helm diff` posts a commit status that shows the result of the diff on the pull request
- f) `atmos aws cloudformation diff` posts the changeset summary as a comment on the pull request

> **Explanation:** Terraform gets the full feature set, including PR comments. Helmfile summaries include captured,
> masked stdout and stderr, and CloudFormation adds output variables such as `output_<Key>`. Kubernetes and Helm
> commands produce job summaries only, with no output variables or statuses, and CloudFormation does not post
> statuses, comments or artifacts.

---

### Question 28
<!-- objective: 2.3 -->

`atmos.yaml` configures planfile storage like this, with no `default` and no `priority`:

```yaml
components:
  terraform:
    planfiles:
      stores:
        plans:
          type: aws/s3
          options:
            bucket: acme-planfiles
            region: us-west-2
```

A GitHub Actions job runs `atmos terraform plan app -s dev --ci`, and `ATMOS_PLANFILE_BUCKET` is not set. Which store
is selected for the planfile?

- **a) GitHub Actions artifacts, chosen by environment detection** <-
- b) The `plans` S3 store, because it is the only store that is defined
- c) Local `.atmos/planfiles`, because local storage is tried before environment detection
- d) The `plans` S3 store, because environment detection runs only when the bucket variable is set

> **Explanation:** Defined stores are selected only through `default` or `priority`. Without either, Atmos uses
> environment detection (`ATMOS_PLANFILE_BUCKET`, then GitHub Actions), which selects GitHub artifacts here, and only
> then falls back to local storage. Environment detection also covers GitHub Actions, not only the bucket variable.

---

### Question 29
<!-- objective: 3.4 -->

A workflow step runs a Starlark script whose text prints the literal string `{{ .name }}`, and the step fails with a
template error before the interpreter starts. Which change runs the script exactly as written?

- a) None is needed, because Atmos never renders Starlark script bodies as templates
- b) Move the script into a file and load it with `script: !include scripts/report.star`
- **c) Tag the body with `!literal`, or load the file with `!include.raw`** <-
- d) Escape the braces with backslashes, as in `\{\{ .name \}\}`, inside the string

> **Explanation:** Atmos renders a script body as a Go template before the interpreter runs, so braces can be
> substituted or fail. `!literal` keeps the tagged field unrendered, and `!include.raw` uses a file as written. A
> script loaded with plain `!include` is still rendered, and backslash escaping is not the supported fix.

---

### Question 30
<!-- objective: 2.3 -->

With planfile storage configured, what does `atmos terraform plan` upload in CI, and what happens when the explicit
`default` store cannot be initialized?

- a) Only the binary planfile, and Atmos then stores it in local `.atmos/planfiles` instead
- b) The planfile and lock file as a tar bundle, and Atmos then stores it in local `.atmos/planfiles`
- c) Only the binary planfile with its JSON rendering, and Atmos reports an error instead of switching
- **d) The planfile and `.terraform.lock.hcl` in a tar bundle with SHA256 checksums, and an error** <-

> **Explanation:** In the plan phase the planfile is bundled with the lock file into a tar archive, and SHA256 integrity
> checksums are computed before upload. An unknown `default`, an exhausted `priority` list or a store that cannot be
> initialized produces an error, and Atmos never silently redirects planfiles to another backend such as local storage.

---

### Question 31
<!-- objective: 2.4 -->

A team enables the CI cache and, to keep AWS SSO sessions warm between runs, adds `auth` and `aws-sso` to
`ci.cache.paths`. What happens?

- **a) Those directories are still excluded from the archive, because the exclusion has no opt-out** <-
- b) They are archived, because entries in `ci.cache.paths` override the default exclusions
- c) They are archived only after `ci.cache.exclude_paths: []` clears the exclusion list
- d) Nothing changes, because the cache root is the repository `.atmos` folder

> **Explanation:** The CI cache archives the Atmos XDG cache root, and the auth session-cache directories `aws-sso`,
> `azure-device-code`, `aws-webflow` and `auth` are always excluded, regardless of `ci.cache.paths`. There is no
> `exclude_paths` setting to turn this off, and the cache root is the XDG cache (`~/.cache/atmos` by default).

---

### Question 32
<!-- objective: 2.5 -->

Which way of running Atmos in a GitHub Actions job do the Atmos docs recommend?

- a) `container: ghcr.io/cloudposse/atmos:latest`, so the job always tracks the newest release
- b) The `setup-atmos` action on every job, because the container image lacks the Docker CLI
- c) The `setup-atmos` action with no version input, as the default for all workflows
- **d) The `ghcr.io/cloudposse/atmos` image as the job `container:`, pinned with `vars.ATMOS_VERSION`** <-

> **Explanation:** The recommended setup runs the job in the official Atmos image, which already includes `atmos`, its
> toolchain and the Docker CLI. The image has no `latest` tag, so the version is pinned, typically through a repository
> variable. The `setup-atmos` action is for jobs where the container does not fit.

---

### Question 33
<!-- objective: 5.3 fixture: q0133 -->

The `staging` stack contains:

```yaml
vars:
  stage: staging
env:
  APP_MODE: staging
  HTTP_PORT: "3000"
components:
  container:
    web:
      image: "localhost:5001/web:staging"
      env:
        HTTP_PORT: "8443"
```

What does `atmos describe component web -s staging --query .env` show?

- a) Only `HTTP_PORT: "8443"`, because a stack-level `env` applies only to Terraform-like components
- **b) `APP_MODE: staging` and `HTTP_PORT: "8443"`** <-
- c) `APP_MODE: staging` and `HTTP_PORT: "3000"`, because the stack-level value wins
- d) `null`, because a container's environment must be declared under `run.env`

> **Explanation:** A container component's application environment comes from its first-class `env` section, which is
> injected into the running container, and the stack-level `env` merges into it with the component value winning.
> The global section reaches container components too, and `env` is not read from `run`.

---

### Question 34
<!-- objective: 5.3 -->

Which statement about `atmos devcontainer exec` is correct?

- **a) The default non-interactive mode masks secrets in the command output** <-
- b) `--interactive` gives a full TTY and still masks secrets in the output
- c) `--pty` gives a TTY with masking on macOS, Linux and Windows
- d) `exec` creates and starts the container when it is not already running

> **Explanation:** The default mode masks output such as AWS keys. `--interactive` gives a full TTY but cannot mask,
> because TTY data flows at the kernel level, and the experimental `--pty` mode adds masking on macOS and Linux only.
> The container must already be running; `start` or `shell` creates it.

---

### Question 35
<!-- objective: 4.2 -->

A component has an `after.terraform.plan` hook with `kind: checkov`. `checkov` is not installed on the runner and is
not declared anywhere, and `toolchain.install` is `auto`. What happens on `atmos terraform plan`?

- a) The plan runs, and the hook then fails with a "command not found" error
- b) Atmos downloads `checkov` from the toolchain registry just before the hook runs
- **c) The run aborts before Terraform starts, with a hint to declare it in `dependencies.tools`** <-
- d) The hook is skipped with a warning, and the plan finishes successfully

> **Explanation:** A pre-flight check runs once per invocation: it installs declared `dependencies.tools`, builds the
> PATH, and verifies each runnable hook's binary. A missing binary aborts the run before Terraform, so no plan time is
> lost. Hooks do not download undeclared tools under `auto`, and a missing binary is an error, not a skip.

---

### Question 36
<!-- objective: 2.5 -->

A deploy-all job runs `atmos list instances --format=matrix` in GitHub Actions, and a later job reads
`needs.inventory.outputs.matrix`, which is always empty. `atmos.yaml` does not set `ci.enabled`. The team wants to
fix this in `atmos.yaml` without changing the command. Which change works, and where does the matrix go then?

- a) None, because inside GitHub Actions the matrix always goes to `$GITHUB_OUTPUT` already
- b) Set `ci.output.enabled: true`, which routes the matrix to `$GITHUB_OUTPUT`
- c) Set `ci.enabled: true`; the matrix then goes to both stdout and `$GITHUB_OUTPUT`
- **d) Set `ci.enabled: true`; the matrix then goes to `$GITHUB_OUTPUT` instead of stdout** <-

> **Explanation:** Without `ci.enabled` and without `--output-file`, the matrix is printed to stdout, so the step
> output stays empty. With `ci.enabled: true`, Atmos writes the `matrix=` and `count=` lines to `$GITHUB_OUTPUT`
> instead: it picks one destination, the flag first, then CI detection, then stdout. `ci.output` configures the
> output variables of Terraform runs, not the matrix.

---

### Question 37
<!-- objective: 2.5 -->

An apply job grants `id-token: write`, sets `ATMOS_PROFILE: github` (a profile with a `github/oidc` provider and a
default identity), and runs `atmos terraform deploy vpc -s prod`. A reviewer asks where the login step is. What is the
correct reply?

- a) Add `atmos auth login --identity plat-prod/terraform` before the deploy, or it has no credentials
- b) Add an `atmos auth env` step that exports credentials before every Terraform step
- **c) No login step is needed, because Atmos exchanges the OIDC token when the deploy runs** <-
- d) Store long-lived AWS keys as repository secrets, because the profile cannot sign in by itself

> **Explanation:** Atmos exchanges the GitHub OIDC token for cloud credentials when it runs the Terraform command, so
> CI has no login step. `atmos auth login` is for interactive use, and a separate `auth env` export step is not
> required. The documented setup uses OIDC through `github/oidc`, not stored access keys.

---

### Question 38
<!-- objective: 5.2 -->

Which TWO statements about `atmos git commit <name-or-path> --message ...` are correct? (Select TWO)

- **a) With `--path=manifests/app`, only that path is staged, and dirty files elsewhere fail the commit** <-
- **b) When there is nothing to commit, the command exits successfully without an empty commit** <-
- c) Without `--path`, only the files Atmos generated under the managed workdir root are staged
- d) `commit.author` is written into the repository's Git config, so later commits by any tool reuse it
- e) `commit.signing: auto` passes `-S` to `git commit` whenever a GPG key is available

> **Explanation:** `--path` stages only the listed paths and fails, listing the files, when other files are dirty, and
> a clean worktree is a successful no-op. Without `--path`, all changes are staged. `commit.author` is passed per
> invocation without changing Git config, and `auto` passes no signing flag, leaving the decision to Git config.

---

### Question 39
<!-- objective: 6.2 -->

`atmos pro commit -m "fmt" --all` runs with these staged changes. Which TWO are skipped with a warning while the rest
are committed? (Select TWO)

- **a) An edit to `.github/workflows/plan.yaml`** <-
- **b) A 3 MiB generated file `docs/catalog.json`** <-
- c) A new executable script `scripts/fmt.sh`, staged with mode `100755`
- d) An edit to `stacks/deploy/prod.yaml`, because the command was run from `components/terraform/vpc`
- e) A file renamed with 80% similarity, which counts as one change toward the 200-file limit

> **Explanation:** Paths under `.github/` are refused to prevent workflow injection, and files larger than 2 MiB are not
> sent. Executable files are committed like other regular files; only entries such as symlinks and submodules are
> skipped as non-regular. The command works from any directory in the repository, and a rename that Git detects with
> its default similarity counts as one change and is committed as a rename.

---

### Question 40
<!-- objective: 4.3 -->

The stack component `api` uses the implementation folder `service`. Its `after.terraform.apply` hook runs a Starlark
script. Which statement about the script's context is correct?

- a) `ctx.component.outputs` holds the Terraform outputs that the apply just produced
- b) `ctx.operation.stdout` holds the apply output, so the script can parse it
- **c) `ctx.component.name` is `api`, and `components.get(name, stack, type)` reads another component** <-
- d) `ctx.component.name` is `service`, the folder named in `metadata.component`

> **Explanation:** `ctx.component` is the hook runner's execution snapshot and keeps the stack component name, `api`.
> It does not include Terraform state or outputs, and ordinary lifecycle hooks do not capture the parent command's
> stdout or stderr, so those fields are `None`. Other components are read with `components.get` and an explicit stack.

---

### Question 41
<!-- objective: 3.4 fixture: q0141 -->

A standalone script `release.star` declares:

```python
cli.command(
    description = "Release a service",
    args = [cli.arg("service", description="Service to release")],
    flags = [
        cli.flag("region", choices=["us-east-1", "eu-west-1"], default="us-east-1",
                 env="RELEASE_REGION", description="Target region"),
        cli.flag("api_key", required=True, env="RELEASE_API_KEY", description="Release API key"),
    ],
    run = main,
)
```

With `RELEASE_API_KEY=k1` and `RELEASE_REGION=eu-west-1` exported, an engineer runs `./release.star payments` and
then `./release.star payments --region us-east-1`. Which regions do the two runs use?

- a) `eu-west-1`, then `eu-west-1`
- b) `us-east-1`, then `us-east-1`
- **c) `eu-west-1`, then `us-east-1`** <-
- d) Neither run starts, because a flag cannot declare both `env` and `default`

> **Explanation:** An `env` binding supplies the value when the flag is not on the command line, and a command-line
> value overrides it, which in turn overrides the `default`. `--help` shows both properties, as in
> `[env: RELEASE_REGION] (default "us-east-1")`. Only required flags are barred from declaring a default.

---

### Question 42
<!-- objective: 6.3 -->

Atmos Pro is enabled for the components (`settings.pro.enabled: true`). A scheduled drift job runs
`atmos terraform plan vpc -s prod --upload-status` for each one. Which statement is correct?

- **a) Atmos adds `-detailed-exitcode` and uploads the exit code; an upload failure only logs a warning** <-
- b) Atmos Pro detects drift by reading the state bucket, so the flag only labels the run
- c) A failed status upload fails the plan step, so the scheduled job reports an error
- d) The same flag on `atmos terraform output` uploads the outputs for drift comparison

> **Explanation:** With `--upload-status`, Atmos runs the plan with `-detailed-exitcode` and uploads its exit code so
> Atmos Pro can tell which stacks drifted. An upload failure is logged and never changes the Terraform result. Status
> upload applies only to `plan` and `apply`, and drift comes from these uploads, not from reading state.

---

### Question 43
<!-- objective: 2.6 -->

A team moves CI to Gitea Actions and wants commit statuses plus PR comments that Atmos updates on later runs. How should
it provide the token?

- a) As the Actions secret `GITEA_TOKEN` with `write:issue`, which also lets Atmos update its comments
- b) By reusing `GITHUB_TOKEN`, which Atmos sends to Gitea when no Gitea token is set
- c) As the secret `ATMOS_CI_GITEA_TOKEN` with only `write:repository`, since comments need no scope
- **d) As the secret `ATMOS_CI_GITEA_TOKEN` with `write:repository`, `write:issue` and `read:user`** <-

> **Explanation:** Gitea reserves secret names starting with `GITEA_` or `GITHUB_`, so the token is stored as
> `ATMOS_CI_GITEA_TOKEN`. Statuses need `write:repository`, comments need `write:issue`, and `read:user` lets Atmos
> identify which comments it owns and may update. Atmos never sends `GITHUB_TOKEN` to Gitea.

---

### Question 44
<!-- objective: 2.6 -->

Which feature works when Atmos runs in Gitea Actions?

- a) `environment: prod` on the deploy job, so that a reviewer approves before the apply
- b) The `github/oidc` provider with `id-token: write`, for short-lived cloud credentials
- c) `ci.cache.auto` warming the toolchain through the remote Gitea Actions cache
- **d) Commit statuses and marker-based updates of the PR comments that Atmos owns** <-

> **Explanation:** The Gitea provider supports commit statuses, marker-based PR comment updates, outputs and log
> groups. Gitea ignores `environment:`, so there are no deployment approvals, it cannot issue OIDC tokens for
> `github/oidc`, and the remote Actions cache is not supported yet.

---

### Question 45
<!-- objective: 1.1 -->

`atmos.yaml` sets `ci.enabled: true`, and an apply workflow triggered when a pull request is merged (a `closed`
`pull_request` event with `merged: true`) runs `atmos describe affected` without `--base`. Which TWO statements
about the base commit are correct? (Select TWO)

- **a) If the job checked out the merge commit, the base is its first parent, the pre-merge tip of the target** <-
- **b) If the job checked out the PR head, the base is the fork point found through the merge commit's first parent** <-
- c) Whatever was checked out, the base is the current tip of `origin/<target>`, which Atmos fetches on demand
- d) If Atmos cannot classify the checked-out commit, the command fails until `--base` is passed explicitly
- e) Whatever was checked out, the base is the `before` SHA of the push that the merge created on the target

> **Explanation:** After a merge the target branch already contains the PR, so Atmos classifies the checkout and
> picks a base that yields the PR's net change: the first parent of a merge commit, or `merge-base(HEAD,
> merge_commit_sha^1)` for the PR head. The target tip would make the comparison degenerate, and a `pull_request`
> payload has no push `before` SHA. An unclassified checkout falls back to the payload's `base.sha` with a warning
> rather than failing.

---

### Question 46
<!-- objective: 1.4 fixture: q0146 -->

The project has a `dev` stack (with `vpc` and `logs`, where `logs` depends on `vpc`) and a `prod` stack (with `vpc`
only). A runbook runs `atmos list dependencies -s 'p*'`. What does it show?

- a) An error, because `--stack` needs an exact stack name
- **b) The `vpc` component of `prod`, with no dependencies in either direction** <-
- c) Nothing, because the pattern is matched against component names
- d) An error that asks for `--stack-pattern` when the name has a glob

> **Explanation:** The `--stack` flag of `list dependencies` accepts a glob pattern matched against stack names, so
> `p*` selects `prod`, where `vpc` neither depends on nor is required by anything. Exact names also work, but they are
> not required, and there is no `--stack-pattern` flag.

---

### Question 47
<!-- objective: 1.2 -->

In the `dev` stack, the `net` Terraform component is provisioned from a remote `source`, has no `dependencies`
section, and `describe.affected.sections` is not set. Each change below is the only change in its commit. Which
THREE mark `net` affected in `atmos describe affected`? (Select THREE)

- **a) Changing the bucket in the `backend` configuration that `net` inherits** <-
- b) Changing `retry.max_attempts` in the `net` component of the stack manifest
- **c) Changing `providers.aws.region` for `net` in the stack manifest** <-
- **d) Bumping `source.version` of `net` to a newer release tag** <-
- e) Editing `docs/net/README.md`, which documents the component
- f) An upstream release of the source module while `source.version` stays the same

> **Explanation:** By default Atmos compares the merged `backend`, `providers` and `source` sections, among others,
> so these changes report `stack.backend`, `stack.providers` and `stack.source`. `retry` is not one of the compared
> sections, and nothing watches `docs/net` without a `dependencies` entry. A new upstream release changes no file in
> the repository while the pinned version stays the same.

---

### Question 48
<!-- objective: 2.6 -->

A team replaces the legacy `cloudposse/github-action-atmos-terraform-plan` and `-apply` actions with native Atmos
commands. Which statement matches the documented migration?

- a) The legacy actions stop working once `ci.enabled: true` is set, so every workflow must switch at once
- b) Enable deployment with native commands first, then verify a pull request plan after applies succeed
- **c) Review planfile storage first, and verify a pull request plan before enabling deployment** <-
- d) Configure planfile storage after the switch, because native deploys never read stored plans

> **Explanation:** The migration sets up and pins Atmos, enables the `ci` features, configures authentication and
> reviews planfile storage before replacing a workflow that applies stored plans, swaps the wrapper actions, and then
> verifies a pull request plan before enabling deployment. Existing workflows that use the legacy actions keep working.
> Native `deploy` downloads and verifies stored plans.

---

### Question 49
<!-- objective: 5.4 -->

A CI step runs `atmos emulator up aws -s test` for an emulator that uses the Floci driver and has no `container` block,
and the next step runs `atmos terraform apply` against it. Which statement is correct?

- a) `up` returns once the container is created, so the step must poll the endpoint before applying
- **b) `up` waits until the driver's default readiness probe reports healthy before it returns** <-
- c) `up` waits for readiness only when the stack sets `container.healthcheck` explicitly
- d) The restart policy defaults to `no`, so a Docker daemon restart leaves the emulator stopped

> **Explanation:** Floci ships a default readiness probe, and whenever a health check applies, `atmos emulator up`
> blocks until the container is healthy, so a follow-on apply never races the emulator. An explicit health check is not
> required, and every built-in driver defaults to the `unless-stopped` restart policy.

---

### Question 50
<!-- objective: 3.4 -->

A workflow runs in a container:

```yaml
workflows:
  release:
    container:
      image: debian:12-slim
    steps:
      - name: fetch
        type: shell
        command: ./fetch.sh
      - name: summarize
        type: script
        interpreter: starlark
        script: !include scripts/summarize.star
```

What happens when the workflow runs?

- a) Atmos mounts its own binary into the container and runs the script there
- b) `fetch` runs, and then `summarize` fails when its turn comes
- **c) Validation fails before any step runs, until `summarize` sets `container: false`** <-
- d) The script runs on the host, because embedded interpreters ignore the container

> **Explanation:** Embedded Starlark runs inside the Atmos process, so it cannot run in a container. A Starlark script
> step under an enabled workflow or step `container` is rejected before the workflow starts, so no earlier step runs.
> The fix is `container: false` on that step, not a silent fallback to the host.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c | 2 | a | 3 | c |
| 4 | b | 5 | c | 6 | b |
| 7 | b | 8 | a | 9 | c |
| 10 | b,c | 11 | a | 12 | a |
| 13 | a | 14 | d | 15 | b |
| 16 | a | 17 | a,b | 18 | a |
| 19 | b | 20 | d | 21 | d |
| 22 | d | 23 | b | 24 | b |
| 25 | d | 26 | b | 27 | a,b,c |
| 28 | a | 29 | c | 30 | d |
| 31 | a | 32 | d | 33 | b |
| 34 | a | 35 | c | 36 | d |
| 37 | c | 38 | a,b | 39 | a,b |
| 40 | c | 41 | c | 42 | a |
| 43 | d | 44 | d | 45 | a,b |
| 46 | b | 47 | a,c,d | 48 | c |
| 49 | b | 50 | c | | |
