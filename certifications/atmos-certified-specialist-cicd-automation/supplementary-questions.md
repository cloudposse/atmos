# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as tool pins across stack scopes, stored-plan resolution after merges and merge queues,
`type: exec` steps, hook outcomes for detailed exit codes, Atmos Pro workflow inputs, GitHub Enterprise API URLs,
layered Git hooks, base refs in shallow checkouts, PR comment identity, matrix output for deleted components, hook
working directories, inherited file and folder dependencies, cross-file workflow dependencies, retry defaults and CI
template paths, all under the `2026-12` edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.1 fixture: q0201 -->

The repository's `.tool-versions` file pins `terraform 1.10.0`. The `staging` stack manifest declares tools at three
levels:

```yaml
vars:
  stage: staging
dependencies:
  tools:
    jq: "1.7.1"
terraform:
  dependencies:
    tools:
      terraform: "1.9.8"
      tflint: "0.50.0"
components:
  terraform:
    billing:
      dependencies:
        tools:
          terraform: "1.5.7"
```

What does `atmos describe component billing -s staging` show under `dependencies.tools`, and which Terraform version
does `billing` run with?

- **a) `jq` 1.7.1, `terraform` 1.5.7 and `tflint` 0.50.0; `billing` runs Terraform 1.5.7** <-
- b) Only `terraform` 1.5.7, because a component's tool map replaces inherited maps; it runs 1.5.7
- c) `jq` 1.7.1, `terraform` 1.9.8 and `tflint` 0.50.0, because the type level wins for its own type
- d) `jq` 1.7.1, `terraform` 1.5.7 and `tflint` 0.50.0, but `billing` runs 1.10.0 from `.tool-versions`

> **Explanation:** Tool dependencies deep-merge from the most general scope to the most specific one, so `billing`
> keeps `jq` and `tflint` from the outer scopes while its own `terraform` pin wins. Explicit `dependencies.tools`
> always override the `.tool-versions` entry for the same tool, so the project file does not decide the version here.
> The component map is merged rather than substituted, and the component-type level is less specific than the
> component itself.

---

### Question 2
<!-- objective: 2.3 -->

A GitHub Actions pipeline plans components on pull requests with automatic planfile uploads, and runs
`atmos terraform deploy` after the merge or from a merge queue. Which THREE statements describe how the deploy finds
a stored plan? (Select THREE)

- a) A `key_pattern` option on the planfile store can replace the `<stack>/<component>/<sha>` part of the key
- **b) A plan stored for the deploy's exact checked-out SHA wins, with no source-tree or PR lookups** <-
- **c) A permission error or a corrupt artifact ends the search; only a not-found result tries another source** <-
- d) When a queue commit holds two PRs that change the same component, Atmos combines their planfiles
- e) For a post-merge deploy, Atmos falls back to the latest head of any open PR that changes the component
- **f) After a squash merge with identical sources, a source-tree reference finds the PR plan while the artifact exists** <-

> **Explanation:** Plans are keyed by the checked-out commit with the fixed layout
> `<stack>/<component>/<sha>.tfplan.tar`; an exact-SHA plan always wins, and the source-tree reference published by
> the automatic upload covers squash, merge and rebase landings with identical contents. Only an artifact-not-found
> result moves on to another source. The key layout is not configurable for planfiles, Atmos never combines planfiles
> from several PRs (generate and review a plan on the queue commit instead), and it uses only the PR whose
> `merge_commit_sha` equals the checkout, never an arbitrary PR's latest head.

---

### Question 3
<!-- objective: 3.2 -->

A custom command opens an SSM session with a shell step that sets `tty: true` and `interactive: true`. The team
wants native terminal behavior and changes the step to `type: exec`. Which TWO statements are true of the new step?
(Select TWO)

- **a) It must be the final step, and Atmos checks that before any step of the command runs** <-
- b) It can be followed by a `when: always` cleanup step that runs after the session closes
- c) It keeps the step's `retry` and `timeout` fields, which work the same as on a shell step
- **d) Atmos applies no secret masking to the session's output** <-
- e) Atmos stays the parent process of the session and increments `ATMOS_SHLVL` for it

> **Explanation:** An `exec` step replaces the Atmos process, so it must be the last step (validated before anything
> runs) and its output is not masked. Nothing can run after process replacement, so a later cleanup step is rejected
> rather than run. Supervisor-only fields such as `tty`, `interactive`, `retry`, `timeout` and `output` are rejected
> on an `exec` step, and `ATMOS_SHLVL` is not incremented because the session replaces Atmos instead of nesting
> under it.

---

### Question 4
<!-- objective: 4.1 -->

The `vpc` component has two hooks on `after.terraform.plan`: `post-summary` with no `when`, and `page-oncall` with
`when: failure`. CI runs the plan with Terraform's `-detailed-exitcode` option. Which statement is correct?

- a) `page-oncall` runs whenever the run exits with code 2, because hooks treat every non-zero exit as a failure
- b) Both hooks run when the plan finds changes, because the plan completed but exited with a non-zero code
- c) `post-summary` runs for any exit code 2, including an authentication error raised before Terraform starts
- **d) `post-summary` runs once for a plan with changes, and `page-oncall` runs if authentication fails with code 2** <-

> **Explanation:** A plan that returns detailed exit code 2 with `-detailed-exitcode` in effect is a successful
> operation for hooks: success hooks (the default `when`) run once and failure hooks do not. Any other failure that
> exits with 2, such as an authentication error before Terraform runs, is a failure, so failure hooks run. Hooks do
> not treat every non-zero code as a failure, never run both outcomes for one plan, and do not treat every exit code 2
> as "changes detected".

---

### Question 5
<!-- objective: 6.1 fixture: q0205 -->

In the `live` stack, the `api-blue` instance carries the label `cost-center: payments`. A mixin passes that label to
the Atmos Pro plan workflow as an input:

```yaml
# stacks/mixins/pro.yaml
settings:
  pro:
    enabled: true
    pull_request:
      synchronize:
        workflows:
          plan.yaml:
            inputs:
              component: "{{ .atmos_component }}"
              cost_center: <value>
```

Which `<value>` makes Atmos upload `cost_center: payments` for `api-blue`?

- a) `'{{ .metadata.labels.cost-center }}'`, because a dotted path reaches any label key
- b) `'{{ .metadata.labels.cost_center }}'`, because Atmos turns hyphens in label keys into underscores
- **c) `'{{ index .metadata.labels "cost-center" }}'`, which Atmos renders before the upload** <-
- d) `'{{ .metadata.labels.costCenter }}'`, because label keys are exposed to templates in camelCase

> **Explanation:** A Go template field name cannot contain a hyphen, so the dotted `cost-center` path fails to parse
> with "bad character U+002D '-'". The `index` function looks the key up as a string, and Atmos renders the input
> while it processes the stack, before the upload. Atmos does not rename label keys, so the underscore and camelCase
> paths find no label and render `<no value>`.

---

### Question 6
<!-- objective: 2.1 -->

On a GitHub Enterprise Server runner, `GITHUB_API_URL` is set to the enterprise API URL. The platform team wants
Atmos CI reporting to go through an internal API proxy instead, and exports `ATMOS_CI_GITHUB_API_URL` with the
proxy's URL. Which statement is correct?

- **a) Atmos reports through the proxy, and a malformed proxy URL fails the command instead of being skipped** <-
- b) Atmos keeps the runner's `GITHUB_API_URL`, which wins when both variables are set
- c) Nothing changes; the CI API base URL comes only from `ci.github.api_url` in `atmos.yaml`
- d) Atmos uses the proxy, but a malformed URL only logs a warning and falls back to `api.github.com`

> **Explanation:** `ATMOS_CI_GITHUB_API_URL` overrides the GitHub REST API base URL of the GitHub CI provider and
> takes precedence over `GITHUB_API_URL`. An invalid value is an error that fails the command, so the token is never
> sent to an unintended host, and there is no silent fallback to the public API. The setting is an environment
> variable; `atmos.yaml` has no `ci.github.api_url` key.

---

### Question 7
<!-- objective: 5.2 fixture: q0207 -->

`atmos.yaml` imports `config/git-hooks.yaml` and also defines the same Git hook:

```yaml
# config/git-hooks.yaml
git:
  hooks:
    pre-commit:
      command: atmos workflow lint -f quality
# atmos.yaml (after `import: [config/git-hooks.yaml]`)
git:
  hooks:
    pre-commit:
      steps:
        - name: fmt-check
          type: shell
          command: terraform fmt -check -recursive
```

What does `atmos describe config --query .git.hooks` show for `pre-commit`, and what does the hook run?

- a) Both `command` and `steps`; the hook runs the imported command first and then the shell step
- b) Both keys, deep-merged; the hook runs only the `steps`, because steps take priority over a command
- **c) Only `steps`; the hook runs the shell step and never the imported command** <-
- d) Only `command`, because imports are merged after the main file

> **Explanation:** When several configuration sources define the same hook, a later `steps:` replaces an earlier
> `command:` (and a later `command:` replaces earlier `steps:`), so the merged hook has only `steps` and Atmos never
> runs both forms. The two forms are not kept side by side with a priority rule. Imports are merged first and the
> importing `atmos.yaml` last, so the main file's form wins here.

---

### Question 8
<!-- objective: 1.1 -->

A CI job checks out a feature branch. The clone has the remote-tracking ref `origin/main` but no local `main` branch.
`atmos describe affected --base main` fails with "git reference not found on local filesystem". What is the
simplest correct fix?

- a) Add `--clone-target-ref=true`; the default mode cannot use remote-tracking refs
- b) Set `ci.enabled: true`, so that the explicit `--base` triggers the CI auto-fetch of the target branch
- c) Write the base as `--base refs/heads/main`, the fully qualified form that the default mode requires
- **d) Pass `--base origin/main`, which already resolves in the local `.git` directory** <-

> **Explanation:** Without `--repo-path` or `--clone-target-ref`, the base must resolve in the local `.git`, and
> `origin/main` (or `refs/remotes/origin/main`) already does. Atmos does not fall back from `main` to `origin/main`,
> and `refs/heads/main` names the same missing local branch. Cloning the target is unnecessary here, and the CI
> auto-fetch recovery applies only to a base resolved by CI auto-detection, not to an explicit `--base`.

---

### Question 9
<!-- objective: 2.2 -->

`atmos.yaml` sets `ci.comments.enabled: true` and leaves `ci.comments.behavior` unset. A pull request plans `vpc`
and `dns` in `plat-ue2-dev` and `vpc` in `plat-ue2-prod`. A new commit then re-runs the same three plans. What does
the pull request show?

- a) One Atmos comment per pull request, rewritten with all three summaries
- **b) Three comments, one per component and stack, each updated in place by the second run** <-
- c) Six comments, because the default behavior is `create`, which posts a new comment on every run
- d) Two comments, one per stack, each listing the summaries of the components planned in that stack

> **Explanation:** The default behavior is `upsert`, and each comment carries an HTML marker for the command,
> component and stack, so every component-stack pair keeps its own comment that later plans update. Atmos does not
> aggregate plans into one comment per pull request or per stack. `create` is not the default, and it is the only
> value that always posts a new comment.

---

### Question 10
<!-- objective: 1.1 -->

A pull request removes the `legacy-queue` component from the `prod` stack. The pipeline fans out with
`atmos describe affected --format=matrix`, and the job for a deleted component must run a destroy instead of a plan.
How does `legacy-queue` appear in the matrix?

- a) It is left out, because a deleted component has no folder for a matrix job to run in
- **b) As an ordinary entry; the job must read `deleted` from the JSON output to tell it apart** <-
- c) As an entry with `deleted: true` and `deletion_type`, which the job can test in its `if:`
- d) As an entry with `affected: deleted`, so the job can branch on the reason it was affected

> **Explanation:** Every matrix entry has only `stack`, `component`, `component_path` and `component_type`, and a
> component deleted from HEAD is included like any other entry. The `deleted` and `deletion_type` fields, and the
> `affected` reason, exist only in the JSON or YAML output of `describe affected`, so a pipeline that treats
> deletions differently must read that output. The matrix neither drops deleted components nor adds fields to them.

---

### Question 11
<!-- objective: 4.2 -->

An `after.terraform.apply` hook of `kind: step` on the `lambda` component packages files with
`with: { working_directory: build }`. A teammate changes the value to `./build` "for clarity". The CI job runs
`atmos` from the repository root. What changes?

- **a) The step now resolves against `build` under the repository root instead of the component's `build` folder** <-
- b) Nothing; `./build` and `build` both resolve against the component's working directory
- c) Nothing; both values resolve against the Atmos `base_path`, as they do for workflow shell steps
- d) The step now uses the in-repo component folder instead of its provisioned working copy

> **Explanation:** In `kind: step` and `kind: steps` hooks, a bare relative value such as `build` is joined to the
> component's working directory, while a `./`- or `../`-prefixed value resolves against the directory Atmos was run
> from, here the repository root. The two forms are therefore not equivalent, and `./build` leaves the component
> entirely rather than switching between its working copy and its source folder. Resolving against `base_path` is the
> rule for workflow and custom command steps, not for hooks.

---

### Question 12
<!-- objective: 1.2 fixture: q0212 -->

The `staging` stack manifest sets path dependencies outside any component:

```yaml
vars:
  stage: staging
dependencies:
  folders: [config/global]
terraform:
  dependencies:
    files: [config/providers.json]
components:
  terraform:
    vpc:
      vars: {}
    eks:
      dependencies:
        folders: [charts/eks]
```

What does `atmos describe component <name> -s staging` show under `dependencies` for `vpc` and `eks`?

- **a) `vpc`: the providers file and `config/global`; `eks`: the providers file and `charts/eks`** <-
- b) `vpc`: the providers file and `config/global`; `eks`: the providers file, `config/global` and `charts/eks`
- c) `vpc`: nothing; `eks`: only `charts/eks`; stack-level `dependencies` hold only `tools`
- d) `vpc`: only `config/global`; `eks`: only `charts/eks`; `terraform.dependencies` takes only `tools`

> **Explanation:** `dependencies.files` and `dependencies.folders` set at stack level and under `terraform:` merge
> into every Terraform component, so a change to either path marks `vpc` affected without any component setting.
> Lists are replaced rather than appended, so the `folders` list of `eks` replaces the inherited `config/global`
> while it still inherits the providers file. Neither scope is limited to `tools`.

---

### Question 13
<!-- objective: 3.1 -->

With `workflows.base_path: stacks/workflows`, the workflow `deploy-net` in `stacks/workflows/network/deploy.yaml`
must run `lint-all` first. `lint-all` is defined in `stacks/workflows/quality.yaml`. Which
`dependencies.workflows` entry in `deploy-net` works?

- a) `- lint-all`, which Atmos finds by scanning every workflow manifest, like `atmos workflow lint-all`
- b) `- {name: lint-all, file: ../quality.yaml}`, which is relative to the declaring manifest's folder
- c) `- {name: lint-all, file: stacks/workflows/quality.yaml}`, a path from the repository root
- **d) `- {name: lint-all, file: quality.yaml}`** <-

> **Explanation:** A plain string resolves only within the same manifest as the declaring workflow, and there is no
> implicit scan of `workflows.base_path` for dependency names. An object entry with `file:` is resolved exactly like
> `atmos workflow <name> -f <file>`, relative to `workflows.base_path`, so `quality.yaml` is the right value. A path
> relative to the declaring manifest or a repository-root path would be joined to the workflows base path and miss
> the file.

---

### Question 14
<!-- objective: 3.2 -->

A workflow step calls an internal endpoint that is down for the whole run. The step has no `timeout` and this
policy:

```yaml
retry:
  backoff_strategy: exponential
  initial_delay: 5s
```

How many attempts does Atmos make?

- a) Three, the default `max_attempts`, waiting 5s and then 10s between them
- b) One, because a policy without `max_attempts` keeps the default of a single attempt
- **c) No fixed number: the policy retries until the run is stopped from outside** <-
- d) Three with a constant 5s delay, because `exponential` takes effect only with a `multiplier`

> **Explanation:** Only an omitted or empty `retry` runs a step once; a non-empty policy without `max_attempts`
> retries without an attempt limit, bounded only by `max_elapsed_time` or the step `timeout`, neither of which is
> set here. There is no default of three attempts, and the exponential strategy has a default multiplier of 2, so it
> does not need an explicit one. Set `max_attempts` or `max_elapsed_time` to bound such a policy.

---

### Question 15
<!-- objective: 2.2 -->

The repository-root `atmos.yaml` sets `base_path: platform`, `ci.templates.base_path: ci/templates` and
`ci.templates.terraform.plan: plan.md`. The CI job runs `atmos` from the repository root. Where does Atmos look for
the custom plan summary template?

- a) `<repo>/ci/templates/plan.md`, resolved against the directory where the job runs `atmos`
- **b) `<repo>/platform/ci/templates/plan.md`** <-
- c) `<repo>/platform/.atmos/ci/templates/plan.md`, under the default templates folder
- d) Nowhere: a relative `ci.templates.base_path` is ignored, so the built-in template is used

> **Explanation:** A relative `ci.templates.base_path` resolves against the Atmos `base_path` from `atmos.yaml`, not
> against the repository root or the current working directory, and an absolute path is used as written. There is no
> default templates folder: `.atmos/ci/templates` appears in the docs only as a suggested location. A relative value
> is valid and is not ignored.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a      | 2 | b,c,f  | 3 | a,d    |
| 4 | d      | 5 | c      | 6 | a      |
| 7 | c      | 8 | d      | 9 | b      |
| 10 | b     | 11 | a     | 12 | a     |
| 13 | d     | 14 | c     | 15 | b     |
