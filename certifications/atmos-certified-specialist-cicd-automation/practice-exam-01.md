# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001) - Practice Exam 1 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 3.1 -->

A workflow declares named dependencies:

```yaml
workflows:
  ship:
    dependencies:
      workflows:
        - compile
        - name: smoke
          fail: best_effort
      commands: [vet]
    steps:
      - command: terraform apply web -s prod
```

Which TWO statements about how dependency failures are handled are true? (Select TWO)

- **a) Because one direct entry sets `fail: best_effort`, a failed `compile` or `vet` is also forgiven and the steps of `ship` still run** <-
- b) Only a failure of `smoke` is forgiven, so a failed `compile` still stops `ship` before its own steps run
- **c) Turning `vet` into an entry with `fail: fail_fast` would change nothing, because `best_effort` outranks it** <-
- d) Moving `fail: best_effort` from `smoke` to `compile` would forgive only a failure of `compile`
- e) Without any `fail:` key, the first failed dependency cancels the sibling dependencies that are still running

> **Explanation:** The failure mode is one setting for the whole dependency run, derived from the direct entries of both
> lists: `best_effort` wins if any entry sets it, then `fail_fast`, otherwise the default `wait_all`. So the `best_effort`
> on `smoke` forgives every dependency failure, and a `fail_fast` entry next to it changes nothing. Moving the key to
> another entry still sets the same run-wide mode, and cancelling running siblings is what `fail_fast` does, not the
> default.

---

### Question 2
<!-- objective: 4.1 -->

A stack attaches a lint hook to a Terraform component:

```yaml
hooks:
  lint:
    events: [before.terraform.init]
    kind: tflint
```

The CI job runs only `atmos terraform plan` for each component, and the lint summary never appears. What explains
this?

- **a) The init events fire only around an explicit `atmos terraform init`, so attach the hook to `before.terraform.plan`** <-
- b) The implicit init fires the event only when `.terraform` is missing, and the runner cache restored that folder
- c) `kind: tflint` runs only on after-events, so the hook must be attached to `after.terraform.init` instead
- d) A before-event fires only when the same hook also lists the matching after-event in its `events` list

> **Explanation:** The `before.terraform.init` and `after.terraform.init` events are dispatched by the init command itself;
> the implicit init that `plan`, `apply` and `deploy` run does not fire them, so a plan-only job must use
> `before.terraform.plan`. The implicit init never fires the init events, whatever the state of `.terraform`. The tflint
> kind is meant for before-events, and before- and after-events are matched independently.

---

### Question 3
<!-- objective: 3.1 fixture: q0003 -->

The workflow file `stacks/workflows/network.yaml` contains:

```yaml
workflows:
  release:
    description: Lint, plan and apply the network
    steps:
      - name: lint
        type: shell
        command: echo "lint ok"
      - command: terraform plan vpc -s dev
      - command: terraform apply vpc -s dev -auto-approve
```

The apply step failed after the plan succeeded. Which command runs the workflow again starting at the apply step?

- **a) `atmos workflow release -f network --from-step step3`** <-
- b) `atmos workflow release -f network --from-step step2`
- c) `atmos workflow release -f network --from-step terraform-apply`
- d) `atmos workflow release -f network --from-step 3`

> **Explanation:** Atmos names every unnamed step `step<N>`, where N is its 1-based position in the whole `steps` list,
> named steps included, so the apply step is `step3` (`atmos describe workflows --output all` shows the generated
> names). Numbering does not restart for unnamed steps, names are never derived from the command text, and
> `--from-step` matches a step name, not a bare index.

---

### Question 4
<!-- objective: 1.1 -->

A repository has a long-lived integration branch named `cafe1234`. A CI step runs
`atmos describe affected --base cafe1234`, and the comparison is made against the wrong commit. How does Atmos read
the value, and how should the step name the branch?

- a) As a branch, because Atmos tries refs first and uses a SHA only as a fallback, so no change is needed
- b) As a commit SHA, so the step should use `--base-ref cafe1234` to force a ref lookup instead
- c) As a branch, because eight characters is below the SHA minimum, so the cause is somewhere else
- **d) As a commit SHA, because it has 7 to 40 hex characters, so pass the full ref `--base refs/heads/cafe1234`** <-

> **Explanation:** `--base` picks the type from the value alone: 7 to 40 hex characters are treated as a SHA, anything
> else as a Git ref, so a hex-only branch name must be written as a full ref. There is no ref-first lookup with a SHA
> fallback, eight characters is above the 7-character minimum, and there is no `--base-ref` flag; `--base` is the
> single flag for both forms.

---

### Question 5
<!-- objective: 5.1 fixture: q0005 -->

A project's `atmos.yaml` pins an older edition and has no `toolchain` section:

```yaml
edition: "2026-09"
components:
  terraform:
    base_path: "components/terraform"
```

`.tool-versions` pins `terraform`. What does `atmos describe config --query .toolchain.install` show, and what does
a component run install on its own?

- a) `"auto"`: the component's own `terraform` from `.tool-versions` plus its `dependencies.tools`
- b) `"never"`: nothing is installed until someone runs `atmos toolchain install` explicitly
- **c) `"declared"`: only the component's explicit `dependencies.tools`, not its own executable** <-
- d) `null`: the key is unset, so every tool in `.tool-versions` is installed for each run

> **Explanation:** Projects pinned to an edition dated before 2026-10-09 get the install policy `declared`, which installs
> only explicit `dependencies.tools`; the same project on edition 2026-12 shows `auto`, which also installs the run's own
> executable. `never` is used only when set explicitly, and `describe config` shows the resolved edition-aware value
> rather than `null`; installing every `.tool-versions` tool for every run is the `always` policy.

---

### Question 6
<!-- objective: 2.1 -->

A GitHub Actions job runs `atmos terraform plan vpc -s prod`. The `ci` section of `atmos.yaml` is:

```yaml
ci:
  summary:
    enabled: true
```

The plan runs, but the job has no summary and no step outputs. Why?

- a) Reporting needs the `--ci` flag on the command, because Atmos does not read `GITHUB_ACTIONS` at all
- b) The job lacks `pull-requests: write`, which GitHub requires before writing `$GITHUB_STEP_SUMMARY`
- **c) `ci.enabled` is the master switch and is never turned on for you, so the summary key has no effect** <-
- d) Summaries and step outputs are written only by `atmos terraform deploy`, never by a plan

> **Explanation:** Every native CI write checks `ci.enabled` first, and Atmos does not enable it automatically inside a CI
> run, so per-feature keys do nothing until it is `true`. Detection of `GITHUB_ACTIONS` and the `--ci` flag only switch
> on CI mode; the writes still require `ci.enabled`. Job summaries need no permission, and plans write summaries and
> outputs too.

---

### Question 7
<!-- objective: 1.1 -->

A feature branch changes only `stacks/deploy/dev.yaml`. After the branch was created, a teammate merged a change to
the `vpc` vars of `prod` into `main`. With an up-to-date local `main`, you run `atmos describe affected --base main`
on the branch. What does the output include?

- a) Only the `dev` components, because `--base` diffs against the merge-base like `git diff main...HEAD`
- b) Only the `dev` components, because commits on `main` that are not in HEAD are ignored
- **c) The `dev` components and `vpc` in `prod`, because HEAD is compared with the tip of `main`** <-
- d) Only the `dev` components, because only files changed by the branch's own commits are evaluated

> **Explanation:** An explicit `--base` compares two trees, the current HEAD and the tip of the given ref, so changes that
> landed on `main` after the fork show up as differences too. Atmos uses the fork point only in the CI auto-detection
> for open pull requests; to limit a manual run to the branch's own changes, pass the merge-base commit as `--base`. The
> merged stack configurations of both trees are compared, not just the files touched by the branch.

---

### Question 8
<!-- objective: 2.1 -->

An engineer wants to see, from a laptop, the status checks and pull request of the current branch, plus the pull
requests waiting for their review. Which statement about `atmos ci status` is correct?

- a) It runs only inside a CI runner, because it reads the event payload of the current job
- b) It authenticates with an Atmos Auth identity, which is selected with the `--identity` flag
- **c) It works locally when `GITHUB_TOKEN` is set, inside a Git repository with a remote** <-
- d) It needs `--pr <number>` to choose which pull request's checks are shown

> **Explanation:** `atmos ci status` works like `gh pr status`: it shows the branch's checks, its pull request and related
> pull requests, in CI or locally, as long as `GITHUB_TOKEN` is set and the folder is a Git repository with a remote. It
> does not need a runner's event payload, it reads the token from the environment rather than from an Atmos Auth
> identity, and it has no command-specific flags.

---

### Question 9
<!-- objective: 4.1 fixture: q0009 -->

A project pins `edition: "2026-12"`. A hook on a Terraform component lists one event at a time. With which THREE
`events` entries does `atmos validate stacks` pass? (Select THREE)

- **a) `after.terraform.output`** <-
- b) `after.helm.destroy`
- **c) `before.terraform.test`** <-
- d) `after.terraform.workspace`
- **e) `after-terraform-apply`** <-
- f) `before.helm.plan.aggregate`

> **Explanation:** Under the 2026-12 edition, event names must be registered lifecycle events. The Terraform family
> includes `output` and `test`, and the legacy hyphenated form `after-terraform-apply` is still accepted as the
> dotted event. `atmos helm destroy` is only a command alias, so its events are `before/after.helm.delete`; there is no
> workspace event; and Helm has only after-aggregate events, so all three fail with "unsupported hook event".

---

### Question 10
<!-- objective: 2.2 -->

`atmos.yaml` contains:

```yaml
ci:
  enabled: true
  checks:
    enabled: true
    statuses:
      add: false
```

A plan of `rds` in `prod` reports 3 to add, 1 to change and 0 to destroy. Which commit statuses does Atmos post for
this component?

- **a) The component status and the change status** <-
- b) The component, change and destroy statuses, the last with a zero count
- c) Only the component status, because per-operation statuses are opt-in
- d) The component, add and change statuses, since `add: false` hides only the summary count

> **Explanation:** Besides the component status, Atmos posts an add, change or destroy status only when that resource
> count is above zero, and each kind can be switched off on its own. Here `add` is disabled and the destroy count is
> zero, so only the component and change statuses are posted. The per-operation statuses default to on, and
> `statuses.add: false` stops the add status itself, not a summary detail.

---

### Question 11
<!-- objective: 1.1 -->

A later pipeline step needs a JSON list of the names of the components affected in the `prod` stack, such as
`["vpc", "eks"]`. Which `atmos describe affected` flags produce it?

- a) `--query "[?stack=='prod'].component"`, because the flag takes JMESPath expressions
- **b) `--query '[.[] | select(.stack == "prod") | .component]'`** <-
- c) `--stack prod --query .component`, because `--stack` leaves a single entry to index
- d) `--stack prod --file names.json`, which writes only the component names

> **Explanation:** The command returns a list of affected entries, and `--query` evaluates a yq expression on that
> list, so selecting the `prod` entries and collecting `.component` inside brackets yields the list of names. A JMESPath
> filter does not parse as yq and fails. `--stack` narrows the entries, but the result is still a list that `.component`
> cannot index, and `--file` writes the whole result rather than a projection of it.

---

### Question 12
<!-- objective: 6.1 -->

A platform lead asks how Atmos Pro fits into the team's GitHub Actions setup. Which statement is accurate?

- a) Atmos Pro runs plans on its own hosted runners, so the team's runners are used only for applies
- **b) It is a GitHub App; workflows run on your runners with your OIDC roles, and it never holds cloud credentials** <-
- c) Atmos Pro keeps short-lived AWS credentials for each workspace, so it can apply approved changes itself
- d) Uploads from the CLI work for any repository once `workspace_id` is set, even without the app installed

> **Explanation:** Atmos Pro is a GitHub App on the organization that coordinates on top of GitHub Actions: it receives
> what the CLI uploads, dispatches plan and apply workflows in dependency order, and tracks drift, approvals and locks.
> The workflows run on the team's own runners and authenticate to the cloud with their own OIDC roles. Atmos Pro never
> holds cloud credentials, and uploads are rejected for repositories where the app is not installed.

---

### Question 13
<!-- objective: 4.2 -->

A team customizes the built-in hook kinds on a Terraform component. Which TWO statements are true? (Select TWO)

- **a) Setting `args` on a `kind: trivy` hook discards its whole default argument list** <-
- b) Setting `env` on a `kind: checkov` hook adds to the kind's default environment and keeps `SSL_CERT_FILE`
- **c) Setting only `on_failure: fail` on a `kind: trivy` hook keeps its default `command` and `args`** <-
- d) Setting `command` on a named kind also clears its default `args`, because both describe one invocation
- e) A project can change a kind's defaults by declaring a custom kind with the same name in `atmos.yaml`

> **Explanation:** Each field set on the hook overrides only that field of the kind's defaults, so `on_failure` alone
> keeps the default command and arguments, while `args` and `env` are full replacements: setting `env` on checkov loses
> its default `SSL_CERT_FILE` unless it is restated. Setting `command` leaves the default arguments in place. Kinds are
> registered in Go only; there is no YAML kind registry, and reuse goes through stack imports.

---

### Question 14
<!-- objective: 2.2 -->

`atmos.yaml` contains:

```yaml
ci:
  enabled: true
  templates:
    base_path: ci/templates
    terraform:
      plan: plann.md
```

The file `ci/templates/plann.md` does not exist, but `ci/templates/terraform/plan.md` does. Which template does a
plan's job summary use?

- a) None: the plan fails with a template-not-found error that names the configured path
- **b) `ci/templates/terraform/plan.md`, because a missing Terraform template falls through to the next source** <-
- c) The built-in template, because a configured name turns off the convention path lookup
- d) None: Atmos skips the summary for this run and logs the missing file as a warning

> **Explanation:** For Terraform summaries Atmos tries the configured file, then `<base_path>/terraform/<command>.md`,
> then the built-in template, and a configured Terraform file that cannot be read falls through to the next source. So
> the typo is silently replaced by the convention file. Only the container and artifacts templates treat a missing
> configured file as an error, and a configured name does not disable the convention lookup.

---

### Question 15
<!-- objective: 5.1 -->

A team wants to commit `toolchain.lock.yaml` in the repository root next to `atmos.yaml`, while the tool binaries stay
in the shared XDG cache. All other toolchain settings are defaults. What should they configure?

- a) Nothing, because the lockfile is written next to `atmos.yaml` unless another path is set
- **b) `toolchain.lock_file: toolchain.lock.yaml`, which resolves against the project's `base_path`** <-
- c) `toolchain.use_lock_file: true`, which moves the lockfile from the cache into the repository
- d) `toolchain.install_path: .tools`, because the lockfile always lives in the install path

> **Explanation:** By default the lockfile is `<install_path>/toolchain.lock.yaml`, and the default install path is the XDG
> cache, so it is outside the repository. Setting `lock_file` to a relative path places it under the project's
> `base_path` while the binaries stay in XDG storage. `use_lock_file` only controls checksum verification and recording,
> and moving the install path is not needed because `lock_file` is the dedicated setting.

---

### Question 16
<!-- objective: 3.3 fixture: q0016 -->

`atmos.yaml` defines this custom command:

```yaml
commands:
  - name: platform
    commands:
      - name: rotate-keys
        identity: key-admin
        arguments:
          - name: stage
        steps:
          - type: shell
            name: rotate
            command: echo "rotating keys in {{ .Arguments.stage }}"
          - type: shell
            name: report
            command: echo "rotation done"
```

Which TWO statements are true? (Select TWO)

- **a) `atmos platform rotate-keys --help` shows `-i, --identity string` although the command declares no flags** <-
- b) `--identity` can be used only after the command declares it under `flags` with `name: identity`
- c) The `report` step can set its own `identity: auditor` to run with different credentials than the `rotate` step
- **d) `key-admin` applies to both steps, so a different identity per step needs separate commands or a workflow** <-
- e) A command nested under `ansible` would also get `-i` as the identity shorthand

> **Explanation:** Atmos adds an `--identity` flag to every custom command, nested ones included, and it overrides the
> configured `identity` for one run. The command's identity applies to all of its steps: the executor authenticates only
> the command identity, so per-step identities need separate commands or a workflow with step-level `identity`. The
> flag does not have to be declared, and commands under `ansible` keep `-i` for inventory and use only the long form.

---

### Question 17
<!-- objective: 2.3 -->

A job stores plans in the `github/artifacts` planfile store:

```yaml
steps:
  - uses: cloudposse/atmos/actions/github-runtime@v1
    id: ghr
  - run: atmos terraform plan vpc -s prod --ci
```

The plan step fails because `ACTIONS_RUNTIME_TOKEN` and `ACTIONS_RESULTS_URL` are not set. What fixes it with the
least exposure of those credentials?

- a) Add `permissions: actions: write` so that GitHub injects the runtime token into `run:` steps
- b) Set `ATMOS_GITHUB_TOKEN` from `secrets.GITHUB_TOKEN`, which the store accepts for plan uploads
- c) Set `mode: env` on the action, because only that mode exposes the credentials to later steps
- **d) Pass `steps.ghr.outputs.runtime-token` and `results-url` through `env:` on the plan step only** <-

> **Explanation:** GitHub gives the runtime credentials to `uses:` steps but withholds them from `run:` steps. The action's
> default `mode: output` exposes them as masked step outputs that you thread through `env:` into only the steps that
> store planfiles, while `mode: env` exports them to every later step, a wider exposure. No permission makes GitHub
> inject them into run steps, and a GitHub token alone cannot upload artifacts.

---

### Question 18
<!-- objective: 3.1 -->

Workflow `publish` lists `unit` and `docs` under `dependencies.workflows`, and both `unit` and `docs` list `compile`.
None of the entries pass `flags` or `args`. What happens when `atmos workflow publish -f ci` runs?

- **a) `compile` runs once, and the dependencies run concurrently before the steps of `publish` start** <-
- b) `compile` runs twice, once for each dependent, so `unit` and `docs` each get a fresh build
- c) `compile` runs once, and the dependencies run one after another in the order they are listed
- d) `compile` is skipped, because a dependency of a dependency must also be listed under `publish`

> **Explanation:** Named dependencies run through a DAG scheduler, concurrently by default, before the workflow's own
> steps, and entries with the same name and the same parameters collapse into one node, so `compile` runs exactly once.
> Only entries with different `flags` or `args` become separate nodes. The transitive closure is resolved
> automatically, so `compile` does not have to be listed under `publish`.

---

### Question 19
<!-- objective: 4.1 -->

A team wants to release a lock file when `terraform apply` fails and adds this hook:

```yaml
hooks:
  cleanup:
    events: [before.terraform.apply]
    kind: command
    command: ./scripts/release-lock.sh
    when: failure
```

What happens?

- a) It runs before an apply whenever the previous apply of the component failed
- **b) It never runs, because before-events always carry the `success` outcome of the operation** <-
- c) It is rejected at validation, because `when:` is supported only on `kind: step` hooks
- d) It runs on every apply, because `when: failure` applies only to after-events and is ignored here

> **Explanation:** The operation outcome only exists after the operation, so before-events always run as `success` and a
> `when: failure` hook on them never fires. Reacting to a failed apply needs `after.terraform.apply` with `when:
> failure`, or `when: always` for both outcomes. `when:` and the `ATMOS_HOOK_*` outcome variables apply to every hook
> kind, and Atmos does not track the outcome of a previous run.

---

### Question 20
<!-- objective: 1.2 -->

A refactoring commit moves the `vars` of component `api` in stack `dev` from `stacks/deploy/dev.yaml` into an imported
catalog file, reorders the keys and adds comments. The merged values are identical. What does
`atmos describe affected --base <parent commit>` report for `api` in `dev`?

- a) `api` with `affected: stack.vars`, because the manifest that defines its vars changed
- b) `api` with `affected: stack.metadata`, because the component gained a new import
- **c) Nothing for `api`, because the merged sections are compared, not the YAML text** <-
- d) `api` with `affected: file`, because its configuration moved between two files

> **Explanation:** Change detection compares the fully merged sections of each component in both commits, so moving,
> reordering or commenting configuration without changing the result reports nothing. A different merged `vars` result
> would be `stack.vars`, and an import alone does not change `metadata`. The `file` reason is used only for paths listed
> in `dependencies.files`.

---

### Question 21
<!-- objective: 3.2 fixture: q0021 -->

The workflows folder has two files. `checks.yaml` defines a valid workflow `fmt`. `storage.yaml` contains:

```yaml
workflows:
  plan-storage:
    steps:
      - command: terraform plan s3 -s dev
  apply-storage:
    steps:
      - command: terraform apply s3 -s dev -auto-approve
        retry:
          max_attempts: 4
          delay: 10s
```

What does `atmos describe workflows` list?

- a) All three workflows, because the unknown `delay` key is ignored and the step retries with no wait
- b) `fmt` and `plan-storage`, because only the workflow with the invalid step is dropped
- **c) Only `fmt`, with a warning that `storage.yaml` was skipped for an unknown retry field** <-
- d) All three workflows, because unknown retry keys are reported only when the step fails and retries

> **Explanation:** Atmos rejects unknown `retry` keys when it loads the manifest: the wait before the first retry is
> `initial_delay`, and `delay` is not a key. An invalid manifest is skipped as a whole with a warning, so the valid
> `plan-storage` in the same file disappears too, while workflows in other files are still listed. The key is not ignored,
> and the error does not wait for a retry.

---

### Question 22
<!-- objective: 2.3 -->

`atmos.yaml` sets `components.terraform.planfiles.verify: fail` but configures no `stores`, `default` or `priority`. What
happens when CI runs `atmos terraform deploy vpc -s prod --verify-plan`?

- a) Atmos stores the plan in a default location during the deploy and verifies against it
- **b) The deploy errors, because no planfile storage is configured to hold a plan to verify against** <-
- c) Atmos logs a warning that storage is missing and applies a fresh, unverified plan
- d) The deploy verifies against the plan file that the earlier plan job left in the component folder

> **Explanation:** An explicit `--verify-plan` (or `ATMOS_TERRAFORM_VERIFY_PLAN=true`) forces the `fail` mode and errors
> when planfile storage is not configured, because the flag cannot replace the storage settings. Only a config-level
> `verify` without storage logs a warning and lets the deploy continue unverified. There is no default storage location
> for this check, and verification reads from the configured store, not from a file a previous job left behind.

---

### Question 23
<!-- objective: 5.2 -->

`atmos.yaml` defines identity `release-bot` and a `github/sts` integration `manifests-sts` with
`via: {identity: release-bot}`. A repository `gitops-fleet` under `git.repositories` must clone and push with those
credentials when `atmos git` runs without `--identity`. What wires it?

- **a) Set `auth.identity: release-bot` on the repository, and the integration comes along through its `via` link** <-
- b) Set `auth.integration: manifests-sts` on the repository, so that Atmos materializes its Git credentials
- c) Put a `${GITHUB_TOKEN}` placeholder in `uri`, which Atmos rewrites with the STS token at run time
- d) List `manifests-sts` under `git.integrations`, which every Git subprocess reads before repository settings

> **Explanation:** `auth.identity` is the only named auth reference on a repository; integrations attach to identities, so
> naming the identity brings `manifests-sts` along and it materializes `GIT_CONFIG_*` credentials for the Git subprocess.
> Integrations are never referenced by name from `git` config, credentials must never be embedded in `uri`, and there
> is no `git.integrations` section.

---

### Question 24
<!-- objective: 6.1 fixture: q0024 -->

In stack `staging`, component `eks-blue` has `metadata.labels.runner: gpu-builder` and component `eks-green` has no
labels. Both import a mixin that sets the inputs of `atmos-terraform-plan.yaml` under `settings.pro`, and that GitHub
workflow declares a `runner` dispatch input with `default: ubuntu-latest`. Which `runner` input gives `gpu-builder`
for `eks-blue` and `ubuntu-latest` for `eks-green`?

- a) `runner: "{{ .metadata.labels.runner }}"`, with the input default of the workflow covering `eks-green`
- b) `runner: large`, so that Atmos Pro provisions a runner sized for the workload of each component
- c) `runner: "{{ .vars.runner }}"`, because labels are not visible to `settings.pro` templates
- **d) `runner: !labels runner ubuntu-latest`** <-

> **Explanation:** `!labels runner ubuntu-latest` reads the component's `runner` label and falls back to `ubuntu-latest`
> when it is absent, so both components get a usable value. The template form needs the label to exist, and GitHub's
> input default cannot fill in for it, because Atmos passes the input value it rendered. Atmos Pro does not create or
> size runners, and the components set no `vars.runner`.

---

### Question 25
<!-- objective: 3.4 -->

Which TWO statements about how a Starlark script step receives its inputs are true? (Select TWO)

- **a) In a custom command, a flag declared with `type: int` arrives in `ctx.flags` as an integer** <-
- **b) In a YAML workflow, `ctx.flags` holds string workflow flags and always includes `stack`** <-
- c) A standalone script that declares `cli.command` reads its parsed inputs from `ctx.flags`
- d) A script step can assign `ctx.flags["stage"]` to change the value that later steps see
- e) A positional argument keeps a numeric type, so a number passed as an argument arrives as an integer

> **Explanation:** Custom command script steps get parsed inputs that keep the flags' declared types, and in a YAML
> workflow `ctx.flags` holds string workflow flags with `stack` always present (empty when no stack applies). A
> standalone app with `cli.command` receives parsed `args` and `flags` as callback parameters. `ctx.flags` and
> `ctx.arguments` are read-only, and positional arguments are always strings.

---

### Question 26
<!-- objective: 2.4 -->

`ci.cache` is enabled in `atmos.yaml`. An engineer wants to inspect the CI cache entries and remove one corrupted entry
from a laptop. What works?

- a) Nothing locally, because `list` and `delete` need `ACTIONS_RUNTIME_TOKEN` just like `save`
- b) `atmos ci cache delete --key=atmos-cache-linux-`, which removes every entry with that prefix
- **c) With `GITHUB_TOKEN` set, `atmos ci cache list` and `atmos ci cache delete --key=<exact key>`** <-
- d) `atmos ci cache restore --key=<key>` on the laptop, which downloads the entry so it can be inspected

> **Explanation:** `list` and `delete` administer the cache through the GitHub Actions caches REST API, so they run from a
> workstation with a GitHub token and a repository from `GITHUB_REPOSITORY` or the local remote. `delete` takes an exact
> key, while `list --key` filters by prefix. `save` and `restore` move cache content through the runtime cache API, which
> exists only inside a runner, so `restore` on a laptop reports the cache as unavailable.

---

### Question 27
<!-- objective: 5.1 -->

A CI pipeline sets `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true` before installing tools. Which THREE statements are true?
(Select THREE)

- **a) A lockfile generated only on `darwin_arm64` laptops fails a `linux_amd64` runner, even for cached binaries** <-
- **b) `atmos toolchain lock` refuses to run in this mode, so a refresh must turn frozen mode off explicitly** <-
- **c) A request for `latest` is rejected, because it is not an exact version** <-
- d) A frozen install records the installed version in `.tool-versions` and adds any missing lock entries
- e) Frozen mode re-hashes every extracted cached binary against the lockfile on each run before it is used
- f) Frozen mode takes effect only when `toolchain.use_lock_file: true` is set as well in `atmos.yaml`

> **Explanation:** Frozen mode requires a lockfile entry with URL and checksum for every requested version on the current
> platform, cache hits included, refuses lock refreshes, and accepts only exact versions. It leaves both `.tool-versions`
> and the lockfile unchanged. It validates archive checksums on download but does not re-hash extracted cached binaries,
> and it implies lockfile verification even when `use_lock_file` is `false`.

---

### Question 28
<!-- objective: 6.2 -->

A pipeline running in a checkout of `acme/infra` runs:

```bash
atmos pro lock --component vpc --stack plat-ue2-dev --ttl 600 --message "Deploy $GITHUB_RUN_ID"
```

What does the lock cover?

- a) Every component in `plat-ue2-dev`, because Atmos Pro locks a whole stack at a time
- **b) Only `vpc` in `plat-ue2-dev` of `acme/infra`, so `rds` in the same stack stays unlocked** <-
- c) `vpc` in `plat-ue2-dev` of every repository, because the key is only the stack and component
- d) `vpc` in `plat-ue2-dev`, and the command can run from any folder because `workspace_id` names the repository

> **Explanation:** The lock key is `<owner>/<repo>/<stack>/<component>`, with owner and name read from the local Git
> remote, so a lock covers one component instance in one stack of one repository. Other components of the stack are not
> locked, repositories with the same stack names do not collide, and the command fails outside a Git checkout because it
> cannot read the repository.

---

### Question 29
<!-- objective: 1.2 -->

A commit adds a new Terraform component `dns` and configures it in stack `dev`. What is the `affected` value of `dns`
in the output of `atmos describe affected --base <parent commit>`?

- **a) `stack.metadata`, because `metadata` is the first section Atmos processes** <-
- b) `component`, because the Terraform component folder is new in HEAD
- c) `added`, the reason for components that do not exist in the base commit
- d) None, because a new component is listed only with `--include-dependents`

> **Explanation:** A newly added component differs in every section it defines, and `affected` holds the first one Atmos
> processes, `stack.metadata`; the other reasons, including `component`, appear in `affected_all`. There is no `added`
> reason, and new components are always reported, without any dependents flag.

---

### Question 30
<!-- objective: 6.3 -->

A team sets up Atmos Pro in a repository. Which description of the four GitHub Actions workflows is accurate?

- **a) Affected Stacks and Upload Instances run on repository events, while Atmos Pro dispatches Plan and Apply** <-
- b) Plan runs by itself on every `pull_request` push, and Atmos Pro then reads its uploaded results
- c) Upload Instances runs once at install time, and later inventories come from the Affected Stacks uploads
- d) Apply runs `atmos terraform apply` with the saved planfile that Atmos Pro passes to it as an input

> **Explanation:** Affected Stacks runs `atmos describe affected --upload` on pull requests and merges, and Upload
> Instances runs `atmos list instances --upload` on merges to the default branch and on a daily schedule. Atmos Pro
> dispatches the Plan workflow (`atmos terraform plan`) and the Apply workflow, which runs `atmos terraform deploy`
> for each approved component. Every workflow needs `id-token: write`.

---

### Question 31
<!-- objective: 1.3 -->

In a GitHub Actions pull request job with `ci.enabled: true`, one step runs `atmos describe affected` and another runs
`atmos list affected`. Neither passes `--base`, `--ref` or `--sha`. Which base does each command use?

- a) Both use the fork point of the pull request, because they share the CI base detection
- b) Both use `refs/remotes/origin/HEAD`, because CI detection runs only with the `--ci` flag
- c) `list affected` reads `GITHUB_BASE_REF`, while `describe affected` uses `refs/remotes/origin/HEAD`
- **d) `describe affected` detects the fork point, while `list affected` uses `refs/remotes/origin/HEAD`** <-

> **Explanation:** Only `describe affected` resolves its base from the CI environment when `ci.enabled` is `true`; for an
> open pull request that is the fork point. `list affected` does not call that detection and still compares with
> `refs/remotes/origin/HEAD`, whatever `ci.enabled` says. It does not read `GITHUB_BASE_REF`, and the `--ci` flag is not
> what turns the detection on.

---

### Question 32
<!-- objective: 2.1 -->

`atmos.yaml` contains only `ci: {enabled: true}`, with no other `ci` keys and no planfile settings. A pull request
job runs `atmos terraform plan`. Which TWO does Atmos produce? (Select TWO)

- **a) A job summary in `$GITHUB_STEP_SUMMARY`** <-
- b) A commit status for the component
- **c) Output variables in `$GITHUB_OUTPUT`** <-
- d) A pull request comment with the plan output
- e) A planfile upload to the GitHub Artifacts store

> **Explanation:** Once `ci.enabled` is `true`, job summaries and output variables default to on. Commit statuses
> (`ci.checks.enabled`) and pull request comments (`ci.comments.enabled`) default to off because they have side effects
> and need extra permissions. Without `components.terraform.planfiles`, planfile storage operations are skipped.

---

### Question 33
<!-- objective: 5.2 -->

A repository uses a `steps` Git hook for `pre-commit` that runs a shell check over the files it finds. A developer has
staged one change and left other edits unstaged, and runs `git commit` from a subdirectory. What do the steps see?

- a) Only the staged snapshot, because Atmos stashes unstaged edits before the steps run
- b) The staged file list as `$@` in the first `shell` step, so the check can loop over it
- **c) The working-tree files, unstaged edits included; staged paths must be queried from the index** <-
- d) The subdirectory as the working directory, because steps run where `git commit` was invoked

> **Explanation:** Hook steps read working-tree files: Atmos does not stash unstaged changes or limit checks to staged
> content, and Git's `pre-commit` hook passes no filenames, so a check that needs staged paths queries the Git index.
> The steps run from the repository root even when the hook is invoked from a subdirectory.

---

### Question 34
<!-- objective: 1.3 -->

A script parses the output of `atmos list affected --format=json`. What does the command produce when nothing is
affected?

- a) `[]` on stdout with exit code 0, the same output as `atmos describe affected`
- **b) Nothing on stdout, "No affected components found" on stderr, and exit code 0** <-
- c) Nothing on stdout and exit code 1, so the step fails unless it allows the error
- d) The message "No affected components found" on stdout, which breaks JSON parsing

> **Explanation:** With no affected components, `list affected` writes no data and prints its message as a UI message on
> stderr, exiting 0, so a script must handle empty input. `describe affected` prints `[]` in the same situation. The
> command does not fail, and the message does not go to stdout.

---

### Question 35
<!-- objective: 2.5 -->

A workflow sets `ci.checks.enabled: true` and grants `checks: write`, `contents: read` and `id-token: write`. The plans
succeed, but no Atmos statuses appear on the pull request. What is the cause?

- **a) Atmos posts commit statuses, which need `statuses: write`, and denied calls are logged as warnings only** <-
- b) Check runs also need `pull-requests: write`, because Atmos attaches its statuses to the pull request
- c) A denied status call fails the step with a 403, so `ci.checks.enabled` is not being loaded at all
- d) Statuses are posted only by `atmos terraform deploy`, because plans report through the summary

> **Explanation:** `ci.checks` posts GitHub commit statuses through the Commit Status API, which needs `statuses: write`;
> `checks: write` covers check runs and does not replace it. Status failures are logged at warning level, so the plan
> step still succeeds. Pull request permissions are for comments, and plans post statuses too.

---

### Question 36
<!-- objective: 3.2 -->

A workflow step runs checks concurrently:

```yaml
- name: gates
  type: parallel
  steps:
    - name: vet
      command: tflint --recursive
      type: shell
    - name: scan
      command: trivy config .
      type: shell
    - name: publish
      needs: [vet, scan]
      command: make publish
      type: shell
```

`scan` fails while `vet` is still running. What happens?

- a) `vet` is cancelled at once and `publish` is skipped, because `fail_fast` is the default mode
- b) `vet` finishes and `publish` still runs, because `needs` only orders when a child starts
- **c) `vet` runs to completion, `publish` is skipped, and the `gates` step fails as a whole** <-
- d) `vet` finishes, `publish` is skipped, and `gates` succeeds because one child passed

> **Explanation:** The default `fail.mode` of a `parallel` step is `wait_all`: running children finish, a child whose
> `needs` sibling failed or was skipped is skipped, and the parent fails if any child failed. Cancelling running children
> is `fail_fast`, and letting the parent succeed despite failures is `best_effort`; neither is the default.

---

### Question 37
<!-- objective: 3.2 -->

A custom command opens a cache console:

```yaml
steps:
  - type: shell
    tty: true
    command: redis-cli -u "$REDIS_URL"
```

The `redis-cli` prompt renders correctly, but typed keys never reach it. What is the fix?

- a) Remove `tty: true`, because a plain shell step forwards keystrokes to its process by default
- b) Run the command with `--mask=false`, because masking reads the terminal input of `tty` steps
- c) Set `output: log` on the step so Atmos stops capturing the session
- **d) Add `interactive: true`, because `tty: true` alone does not forward keystrokes** <-

> **Explanation:** `tty: true` allocates a pseudo-terminal so full-screen tools render, and `interactive: true` attaches
> stdin and lets the child handle Ctrl-C; a full session needs both. Plain shell steps do not attach your stdin, secret
> masking stays on under `tty` on macOS and Linux without blocking input, and output modes do not apply to TTY steps.

---

### Question 38
<!-- objective: 2.5 -->

An apply-on-merge workflow uses this concurrency setting:

```yaml
concurrency:
  group: deploy-prod
  cancel-in-progress: false
```

Three pull requests merge within a minute. What can happen?

- a) The three runs queue in order, and each one applies after the previous one finishes
- b) No run is canceled, because `cancel-in-progress: false` keeps every pending run
- **c) The second run waits as pending, and the third trigger cancels it, so one run is dropped** <-
- d) The group acts as a first-in, first-out queue of up to 100 runs, since that is the default

> **Explanation:** A concurrency group holds one running and one pending run by default (`queue: single`); a third trigger
> cancels the pending run regardless of `cancel-in-progress`, so intermediate runs can be dropped. `queue: max` allows up
> to 100 pending runs but is still not a FIFO deployment queue, and it is not the default.

---

### Question 39
<!-- objective: 5.3 -->

A CI job (no TTY) needs to start the container components of stack `ci` with `atmos container up`. Which statement is
correct?

- a) Without a TTY, omitting the component selects every container component of the stack
- b) A bulk run stops at the first component that fails, and the remaining ones are not attempted
- c) `--labels=tier=web,team=api` selects every component that carries either of the two labels
- **d) With no component and no selector, the command errors, so pass `--all --stack ci` instead** <-

> **Explanation:** The stack and component picker is a TTY-only feature, so in CI the command needs a component or an
> explicit selector such as `--all` (scoped with `--stack`), `--tags` or `--labels`. Bulk runs are continue-on-error and
> exit non-zero with an aggregated summary. `--labels` matches all of the given pairs, while `--tags` matches any.

---

### Question 40
<!-- objective: 5.4 fixture: q0040 -->

The stack manifest `stacks/deploy/test.yaml` contains:

```yaml
vars:
  stage: test
  region: us-west-2
components:
  emulator:
    sandbox:
      driver: floci/aws
      region: "{{ .vars.region }}"
      services: [s3, sqs]
```

What does `atmos describe component sandbox -s test --query .region` show?

- a) `"{{ .vars.region }}"`, because templates are not rendered in emulator sections
- **b) `"us-west-2"`, and `atmos list components` shows `sandbox` with the type `emulator`** <-
- c) An error, because an emulator needs `cloud: aws` next to its `driver`
- d) `null`, because emulator settings must be placed under `vars` to be merged

> **Explanation:** Emulator settings such as `driver` and `region` are first-class component sections, siblings of
> `metadata`, and templates in them are rendered, so the region resolves to `us-west-2`. `cloud` is optional because it is
> derived from the driver, and putting the settings under `vars` would make them ordinary variables instead.

---

### Question 41
<!-- objective: 1.4 fixture: q0041 -->

Stack `staging` defines:

```yaml
components:
  terraform:
    network: {}
    cluster:
      dependencies:
        components: [{name: network}]
    web:
      dependencies:
        components: [{name: cluster}, {name: billing-db}]
```

`billing-db` does not exist anywhere, and stack `prod` defines only `network` and `cluster`. `atmos validate stacks`
passes. Which command succeeds?

- a) `atmos list dependencies`
- b) `atmos list dependencies network -s staging`
- c) `atmos list dependencies cluster -s staging`
- **d) `atmos list dependencies cluster -s staging --direction forward`** <-

> **Explanation:** `list dependencies` fails with "dependency target not found" only when the broken component is in the
> evaluated scope. Following `cluster` forward reaches only `network`, so it succeeds. Listing every stack includes
> `web`, and the default view of `network` or `cluster` also follows reverse dependencies, which reach `web` and its
> missing target.

---

### Question 42
<!-- objective: 1.4 -->

Component `app` in stack `prod` declares `dependencies.components: [{name: vpc, stack: dev}]`. A pull request changes
the `vars` of `vpc` in `dev`, and a job runs `atmos describe affected --include-dependents --stack dev`. Is `app` in
`prod` reported as a dependent of `vpc`?

- a) Yes, because `--stack` filters only the top-level affected list and leaves the dependents alone
- **b) No, because `--stack dev` also limits the dependents to `dev`; it appears without `--stack`** <-
- c) No, because dependents in other stacks are never reported, with or without `--stack`
- d) Only when `--flatten` is added, which lifts dependents from all stacks into the list

> **Explanation:** With `--include-dependents`, `--stack` filters the dependents as well as the affected list, so the
> cross-stack dependent `app` in `prod` is reported only when `--stack` is not set. Cross-stack dependents are reported in
> that case, and `--flatten` only reshapes the entries that remain after filtering.

---

### Question 43
<!-- objective: 6.3 -->

A team adds a new input to the workflow configuration under `settings.pro` in a stack manifest and merges the change.
How does the new input reach Atmos Pro?

- a) Atmos Pro clones the repository when a webhook arrives and renders `settings.pro` from the stacks
- b) `list instances --upload` sends each instance's full `vars` and `settings` for Atmos Pro to render
- c) The upload is keyed by `settings.pro.workspace_id`, so any later upload from any folder carries it
- **d) Atmos renders `settings.pro` and uploads it, and Atmos Pro uses the last uploaded configuration** <-

> **Explanation:** Atmos Pro dispatches workflows from the event configuration the CLI last uploaded: Atmos renders
> `settings.pro` and sends it with `describe affected --upload` or `list instances --upload`, which is why Upload
> Instances runs on merges and on a schedule. Atmos Pro does not read the stacks itself, each uploaded instance carries
> only its `settings.pro` subtree, and the repository is identified from the local Git checkout.

---

### Question 44
<!-- objective: 2.5 -->

A team migrated from the legacy GitHub actions, where two privileged components had
`settings.github.actions_enabled: false`. The native CI matrix job now includes those components. How should the team
keep them out?

- a) Keep the setting, because native CI honors it once `ci.enabled: true` is set in `atmos.yaml`
- b) Build the matrix with `--labels='!ci=manual'`, which excludes the components labeled manual
- **c) Default `ci: auto` in `_defaults.yaml`, override it with `ci: manual`, and pass `--labels=ci:auto`** <-
- d) Label them `network: private`, which Atmos uses to detect that the runner cannot reach them

> **Explanation:** Native CI does not read `settings.github.actions_enabled`. Set a default label, override it on the
> excluded components, and build the matrix with `atmos describe affected --format=matrix --labels=ci:auto`. Label
> matching is positive only, so exclusions come from defaults and overrides, and labels do not detect network access.

---

### Question 45
<!-- objective: 2.6 -->

A Gitea Actions workflow runs `atmos terraform deploy` after a merge, and no planfile store is configured. What does the
deploy do?

- a) It finds the plan reviewed in the merged pull request, as on GitHub, once the token can read pull requests
- **b) It plans the merged commit fresh and applies it, and no plans persist between jobs** <-
- c) It downloads the reviewed plan from GitHub artifact storage, which Gitea runners select automatically
- d) It verifies the reviewed plan as soon as `--verify-plan` is added to the deploy step in the workflow

> **Explanation:** Gitea cannot map a merge commit back to its pull request, so a deploy plans the merged commit fresh
> instead of verifying a reviewed plan, and workflows must not pass `--verify-plan` there. Gitea does not use GitHub
> artifact storage automatically, and without a configured store Atmos skips planfile upload and download.

---

### Question 46
<!-- objective: 3.3 -->

A custom command declares `component: {type: migration}`, an argument with `provides: component` and a flag with
`provides: stack`. Where does Atmos read the component's configuration, and how does a step read one of its variables?

- a) From `components.terraform.<name>`, read in a step as `{{ .ComponentConfig.vars.x }}`
- b) From `components.migration.<name>`, read in a step as `{{ .ComponentConfig.vars.x }}`
- c) From `components.terraform.<name>`, read in a step as `{{ .Component.vars.x }}`
- **d) From `components.migration.<name>`, read in a step as `{{ .Component.vars.x }}`** <-

> **Explanation:** A `component:` section registers a custom component type, reads its configuration from
> `components.<type>.<component>` (base path `components/<type>` by default) and exposes it as `{{ .Component.* }}`.
> `components.terraform` and `{{ .ComponentConfig.* }}` belong to the legacy `component_config:` section, which works
> only for Terraform components.

---

### Question 47
<!-- objective: 2.6 -->

A team replaces `cloudposse/github-action-terraform-plan-storage`, which kept plans in S3 with a DynamoDB metadata
table. What is the native replacement?

- **a) Built-in planfile storage under `components.terraform.planfiles`, with no metadata table** <-
- b) Built-in planfile storage, keeping the DynamoDB table where native storage writes plan metadata
- c) An `azure/blob` or `aws/s3` store type, both native, together with the existing metadata table
- d) The `atmos terraform planfile` commands in a separate job, because a plan never stores itself

> **Explanation:** Native CI replaces that action with built-in planfile storage, configured under
> `components.terraform.planfiles` with the `aws/s3`, `github/artifacts` and `local/dir` store types and no metadata table.
> There is no native Azure Blob store, and with storage configured, `atmos terraform plan` in CI uploads its plan
> itself.

---

### Question 48
<!-- objective: 1.4 -->

A pull request deletes the configuration of component `legacy-queue` from stack `prod`. After the merge, the deploy job
runs `atmos terraform destroy --affected`. What happens to `legacy-queue`?

- **a) It is not destroyed, because deleted components are filtered out of `--affected`** <-
- b) It is destroyed, because `--affected` selects the components reported with `deleted: true`
- c) It is destroyed from a checkout of the base commit that Atmos prepares for deleted components
- d) It is destroyed together with the other affected Terraform components and Helmfile releases

> **Explanation:** `destroy --affected` runs only Terraform components that still exist in the current configuration and
> filters out components reported as deleted. To decommission a component, destroy it before removing its configuration,
> or use the deletion workflow with the configuration and code of the comparison commit. Detection never destroys
> anything by itself, and Helmfile releases are not selected.

---

### Question 49
<!-- objective: 4.2 -->

A Terraform component has this hook:

```yaml
hooks:
  save-docs:
    events: [after.terraform.apply]
    kind: git
    commit:
      message: "Refresh rendered docs of {{ .component }}"
      paths: ["docs/rendered/{{ .stack }}"]
    push: true
```

Which statement about it is correct?

- a) It fails validation, because `repository` must name an entry under `git.repositories`
- b) It pushes after every apply and creates an empty commit when no file changed
- c) Its failures are only warnings by default, the same as scanner kinds such as `trivy`
- **d) It targets the current repository and pushes only when it created a commit** <-

> **Explanation:** With `repository` omitted, a `kind: git` hook commits to the repository the component lives in; it
> creates no empty commits and pushes only after creating one. Unlike the advisory scanner kinds, `kind: git` defaults to
> `on_failure: fail`, because a dropped commit or push loses artifacts.

---

### Question 50
<!-- objective: 3.3 fixture: q0050 -->

`atmos.yaml` defines a command group `release` with a nested group `images`, whose subcommands are `publish` and
`sign-images`. `sign-images` sets `internal: true`. Which statement is true?

- **a) `atmos release images --help` omits it, but `atmos release images sign-images` still runs** <-
- b) `atmos release images sign-images` fails, because internal commands run only as dependencies
- c) `atmos release images --help` lists it, and only shell completion leaves it out
- d) The setting is ignored, because the custom command key for this is `hidden: true`

> **Explanation:** `internal: true` hides a command from help listings and shell completion but keeps it directly runnable,
> with its own `--help` intact; it suits commands that serve as dependencies of other commands. A parent's internal
> subcommands are listed with `atmos release images --help=hidden`. The key is `internal`; there is no `hidden` key.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|---|--------|
| 1 | a,c | 2 | a | 3 | a | 4 | d | 5 | c |
| 6 | c | 7 | c | 8 | c | 9 | a,c,e | 10 | a |
| 11 | b | 12 | b | 13 | a,c | 14 | b | 15 | b |
| 16 | a,d | 17 | d | 18 | a | 19 | b | 20 | c |
| 21 | c | 22 | b | 23 | a | 24 | d | 25 | a,b |
| 26 | c | 27 | a,b,c | 28 | b | 29 | a | 30 | a |
| 31 | d | 32 | a,c | 33 | c | 34 | b | 35 | a |
| 36 | c | 37 | d | 38 | c | 39 | d | 40 | b |
| 41 | d | 42 | b | 43 | d | 44 | c | 45 | b |
| 46 | d | 47 | a | 48 | a | 49 | d | 50 | a |
