# Study Notes

These notes teach the 23 objectives of the Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001), domain by
domain and in objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material is
assumed: when a section needs a basic fact, it gets a one-line reminder and the notes move on to what a pipeline owner
must get right - what counts as a change, which job writes what, what is stored or cached where, the order things run
in, and what a command does not do. Where a docs page and the binary disagree, these notes describe what the binary
and its source do. Read the linked docs pages for each section, and try the offline checks (`atmos describe affected`
in a scratch Git repository, `atmos list dependencies`, `atmos describe workflows`, `atmos describe config`,
`atmos validate ci` and `--help=all`) on one of the [example projects](/examples).

## 1. Change detection (20%)

### 1.1 `describe affected`: the base, the checkout and the output

`atmos describe affected` answers "which component instances does this change touch?". It works in three steps:

1. It processes the **HEAD** stacks from the working directory, so an uncommitted edit to a stack manifest counts.
2. It makes the **base** commit available - by default as a temporary Git worktree (`git worktree add --detach`)
   from the local `.git`, not as a copy of the repository - and processes the stacks of that commit too.
3. It compares the deep-merged component sections of both sides and checks which files changed between the HEAD
   commit and the base commit. File-based reasons (component folders, `dependencies.files`) come from that commit
   diff, so an uncommitted `.tf` edit is not reported until it is committed.

| Where the base comes from | Flag | What it needs |
|---|---|---|
| Local checkout (default) | none | The base ref or SHA must already exist in the local `.git` |
| Fresh clone of the target | `--clone-target-ref` | Network access; `--ssh-key` and `--ssh-key-password` for private SSH remotes |
| An existing clone on disk | `--repo-path <dir>` | A clone of the target repository at the wanted ref |

**Choosing the base.** There is one flag, `--base`. Its value type is detected: 7 to 40 hex characters is a commit
SHA, anything else is a Git ref. A branch named only with hex characters (`beef1234`) is taken as a SHA, so pass the
full ref (`--base refs/heads/beef1234`). The old `--ref` and `--sha` flags are deprecated. The precedence is:

1. `--base`
2. deprecated `--ref` / `--sha`
3. CI auto-detection - only when `ci.enabled: true` in `atmos.yaml`
4. `refs/remotes/origin/HEAD`

An explicit base always wins, also inside CI. In the default mode the base must resolve locally: in a clone that has
only `origin/main` (no local `main` branch), `--base main` fails with "git reference not found on local filesystem",
while `--base origin/main` works. Atmos does not fall back from `main` to `origin/main`.

**Two trees, not a fork point.** `--base main` compares HEAD with the **tip** of `main`. If `main` gained commits after
the branch was cut, the components those commits changed are reported too. To see only the branch's own change, pass
the merge-base commit:

```shell
atmos describe affected --base "$(git merge-base origin/main HEAD)" --format json
```

**CI auto-detection on GitHub Actions** (with `ci.enabled: true` and no `--base`):

| Event | Base |
|---|---|
| `pull_request` (open) | `git merge-base(HEAD, origin/<target>)`, the fork point; a shallow checkout is fetched automatically |
| `pull_request` (closed and merged) | Anchored on the merge commit (or `base.sha` for fast-forward merges), never on the moving target tip |
| `push` | The event's `before` SHA; a push that creates a branch (all-zero `before`) uses `refs/remotes/origin/HEAD` |
| `merge_group` | `merge_group.base_sha` from the event |
| Anything else (`workflow_dispatch`, `schedule`) | `refs/remotes/origin/HEAD`, with no merge-base |

The `Auto-detected CI base` log line names the provider, event, base and source. The automatic fetch of the target
branch only helps a base that CI detection resolved; an explicit `--base` is not fetched for you.

**Output.** Each entry describes one component in one stack:

| Field | Meaning |
|---|---|
| `component`, `stack`, `component_type`, `component_path` | What is affected |
| `affected` | The first changed section in processing order |
| `affected_all` | Every changed section of that component (one entry per component, stack and type) |
| `file` / `folder` | The `dependencies` entry that matched (for a glob, the pattern itself) |
| `deleted`, `deletion_type` | `true` and `component` or `stack` for removed instances |
| `dependents` | Nested dependents, only with `--include-dependents` |
| `settings` | The `settings` section, only with `--include-settings` |

`--include-settings` adds the section to each entry; it does not change the reasons. When a commit changes both `vars`
and `settings` of one component, the entry has `affected: stack.vars` and both reasons in `affected_all`.

**Deletions.** A component removed from a stack that still exists gets `affected: deleted`, `deleted: true`,
`deletion_type: component`. A deleted stack manifest gives one entry per non-abstract component with
`affected: deleted.stack` and `deletion_type: stack`. Deletions are reported by default. When the base has no Atmos
stacks at all (a branch that introduces Atmos), the base is treated as empty and every HEAD component is affected,
with a warning.

**Formats and files.**

| Need | Use |
|---|---|
| JSON or YAML to stdout | `--format json` (default) or `--format yaml` |
| JSON or YAML to a file | `--file affected.json` |
| A GitHub Actions matrix | `--format matrix` |
| `matrix=` and `count=` lines for `$GITHUB_OUTPUT` | `--format matrix --output-file "$GITHUB_OUTPUT"` |

- Matrix entries have only `stack`, `component`, `component_path` and `component_type`. A deleted component is an
  ordinary entry with no deletion marker, so a pipeline that treats deletions differently reads `deleted` from JSON.
- `--format matrix` ignores `--query` silently. Narrow a matrix with `--stack`, `--tags` or `--labels`.
- `--output-file` is accepted only with `--format matrix`; with JSON it fails ("--output-file is only supported with
  --format=matrix").
- With `ci.enabled: true`, the matrix is written to `$GITHUB_OUTPUT` automatically when no `--output-file` is given.

**`--upload`** sends the result to Atmos Pro (see 6.3). It always includes dependents and settings, uploads the
unfiltered set, and rejects `--tags`, `--labels` and `--flatten`; run a second `describe affected` for the matrix.

See [describe affected](/cli/commands/describe/affected) and
[CI auto-detection](/cli/commands/describe/affected#ci-auto-detection).

### 1.2 What marks a component affected

**Reasons.** The `affected` value tells you why:

| Reason | Cause |
|---|---|
| `stack.metadata` | The merged `metadata` changed; also the headline reason of a newly added component |
| `component` | A file in the component's own folder changed |
| `component.module` | A file of a local Terraform module the component calls changed |
| `stack.vars`, `stack.env`, `stack.settings`, ... | That merged section changed |
| `stack.dependencies` | The `dependencies` section itself was edited (for example a new `files` entry) |
| `file` / `folder` | A path listed in `dependencies.files` / `dependencies.folders` changed |
| `secret.file` | A SOPS file behind one of the component's declared secrets changed |
| `deleted`, `deleted.stack` | The instance or its whole stack was removed |
| `dependent` | A dependent lifted into the top-level list (`--flatten`, or selector promotion) |

**Sections compared.** By default Atmos compares `vars`, `env`, `settings`, `metadata`, `providers`,
`required_providers`, `required_version`, `generate`, `backend`, `backend_type`, `remote_state_backend`,
`remote_state_backend_type`, `auth`, `command`, `dependencies`, `source` and `provision`. It does not compare
`locals`, `overrides`, `inheritance`, `retry` or `hooks`, because their effect either shows up in the merged sections
or is execution-time behavior. `describe.affected.sections` in `atmos.yaml` replaces the default list (a hook change
then reports as `stack.hooks` when `hooks` is listed):

```yaml
# atmos.yaml
describe:
  affected:
    sections: [vars, env, providers, hooks]
```

The comparison is on merged values, not on YAML text. Moving `vars` into an imported catalog file, reordering keys or
adding comments reports nothing when the merged result is the same. A component folder change does not stop the
section checks: a commit that changes code and `vars` gives `affected_all` with both `component` and `stack.vars`.

**Local modules.** A `module` block with a relative `source` and no `version` is a local module. When it lives under
the Terraform components base path (for example `components/terraform/shared-net`), a change to it marks every caller
with `component.module`, with no `dependencies` entry. Registry modules (a block with `version`) are never watched,
and neither is an upstream release. Keep shared local modules under the components base path, or list their folder in
`dependencies.folders`.

**File and folder dependencies.**

```yaml
components:
  terraform:
    lambda-api:
      dependencies:
        folders: [services/api]              # any change at any depth
        files:
          - config/api/**/*.json             # string entries are glob patterns
          - literal: config/env[2].yaml      # match a name that contains glob characters
```

- Folder entries are recursive.
- String entries in both keys are globs; use `{literal: "..."}` for a path with `[`, `*` or `?` in its name.
- Relative paths resolve against the directory `atmos` runs from, not `base_path`, the stack file or the component
  folder. With `base_path: infra` and `atmos` run from the repository root, `config/app.json` means the root file.
- Atmos reports the first matching entry once (`file` or `folder`).
- `dependencies` set at the top of a stack manifest or under `terraform:` merge into every component of that scope;
  a component's own `files` or `folders` list replaces the inherited list for that key.
- Entries on an abstract base are inherited by the components that inherit it. The base itself is never reported.

**What never marks a component.** `metadata.enabled: false` on an existing component does not create a `deleted`
record: the disabled component is left out of the output. A pipeline that destroys only on `deleted: true` never sees
it. A file outside the component folder, the components base path and the `dependencies` lists is not watched. Store-
backed secrets produce no `secret.file` reason, because there is no file to diff.

See [Component dependencies](/stacks/dependencies/components), [Dependencies](/stacks/dependencies) and
[describe configuration](/cli/configuration/describe).

### 1.3 `atmos list affected`

`atmos list affected` shows the same change detection as a table, and differs in ways that matter in CI:

| | `describe affected` | `list affected` |
|---|---|---|
| Base flags | `--base` (plus deprecated `--ref` / `--sha`) | `--ref` (`ATMOS_AFFECTED_REF`) or `--sha` (`ATMOS_AFFECTED_SHA`); the SHA wins when both are set |
| CI auto-detection | Yes, with `ci.enabled: true` | No: always `refs/remotes/origin/HEAD` without a flag |
| Default format | JSON | Table |
| Formats | json, yaml, matrix | table, json, yaml, csv, tsv |
| Dependents | Nested under `dependents` (top-level rows only with `--flatten`) | One row per dependent, reason `dependent` |
| Tag and label env vars | `ATMOS_TAGS`, `ATMOS_LABELS` | `ATMOS_COMPONENT_TAGS`, `ATMOS_COMPONENT_LABELS` |
| Nothing affected | Prints `[]` | Empty stdout, "No affected components found" on stderr, exit 0 |

- There is no matrix output on `list affected`: `--format matrix` (and `tree`) fail with "unsupported format", even
  though `--help` lists them. Build job matrices with `describe affected --format=matrix`.
- `--format json` rows have only the column keys. Add template columns to expose other fields, for example
  `--columns 'C={{ .component }},S={{ .stack }},D={{ .depth }},X={{ .is_dependent }}'`. Column values must be
  templates; bare names such as `component` are not field references.
- With `--include-dependents`, `depth` is `0` for a directly affected row, `1` for a direct dependent and so on.
- `--sort 'stack:asc,component:desc'` and `--delimiter` (CSV/TSV) exist only here.
- `--exclude-locked` (env `ATMOS_AFFECTED_EXCLUDE_LOCKED`) exists on both commands. Deleted components are judged by
  their base metadata, so a component that was locked before its deletion is dropped too.
- `--stack` matches the stack name exactly here, even though the help calls it a pattern.

A script that pipes `atmos list affected --format json` into `jq` must handle empty input.

See [list affected](/cli/commands/list/affected).

### 1.4 Dependents and deploy order

Component dependencies are declared under `dependencies.components` with `name` (the component instance name),
optional `stack` (cross-stack), `kind` and `required` (default `true`):

```yaml
components:
  terraform:
    api-gateway:
      dependencies:
        components:
          - name: cluster                 # same stack
          - name: dns-zone
            stack: core-ue1-network       # another stack
          - name: tracing
            required: false               # ordering only when the target exists
```

**Three tools:**

| Tool | Answers | Shape |
|---|---|---|
| `atmos describe dependents cluster -s dev` | Which components depend directly on `cluster` | Direct dependents only |
| `atmos list dependencies api -s dev --direction forward` | What `api` needs, transitively | Tree by default |
| `atmos list dependencies cluster -s dev --direction reverse` | Everything that depends on `cluster`, transitively | Tree by default |

- `describe dependents` is not transitive: if `api` depends on `cluster` and `ui` depends on `api`, the dependents of
  `cluster` include `api` but not `ui`.
- `list dependencies --format json` lists only direct edges (`depends_on` and, for a requested reverse direction,
  `required_by`); the key of a direction that was not requested is omitted. The full chain is visible in the tree.
- `--stack` on `list dependencies` accepts a glob (`-s 'p*'`). `--tags` and `--labels` choose only the top-level
  entries; their subtrees still show the full graph. Tags match any value; labels must all match.
- A required target that does not exist passes `atmos validate stacks` and does not break `describe dependents`.
  `atmos list dependencies` fails with "dependency target not found" when the broken component is in the evaluated
  scope (all stacks, or a closure that reaches it), and succeeds for scopes that never reach it.

**Impact propagation.** Dependents are not affected by themselves. `describe affected --include-dependents` nests
each dependent under the affected entry (with `included_in_dependents` on entries that also appear as someone's
dependent), and `--flatten` lifts them into the top level as `affected: dependent`. `--stack dev` limits the
dependents to `dev` too, so a `prod` component that depends on a `dev` component appears only without `--stack`.

**Running in order.** The multi-component Terraform flags use the dependency graph:

| Flag | Effect |
|---|---|
| `--all`, `--components`, `--query` | Select components; run them in dependency order |
| `--affected` | Run the affected components; combine with `--stack`, `--tags`, `--labels`, never with `--all`, `--components` or `--query` |
| `--include-dependencies` | Add the prerequisites of the selection, even from other stacks or outside the selectors |
| `--max-concurrency <n>` | Run independent components in parallel |

- `destroy --all` / `--affected` runs in reverse dependency order (dependents first).
- With `--max-concurrency` above 1, a concurrent `apply` or `destroy` needs `-auto-approve` (for `apply`,
  `components.terraform.apply_auto_approve: true` also counts); otherwise it refuses to start.
- `terraform destroy --affected` is not a deletion selector: it keeps only Terraform components that still exist in
  the current configuration and filters out deleted entries. Destroy a component before removing its configuration,
  or run a deletion workflow that checks out the configuration and code of the comparison commit.
- `--include-dependencies` requires a multi-component selection and warns with `destroy`.

See [describe dependents](/cli/commands/describe/dependents),
[list dependencies](/cli/commands/list/dependencies) and [terraform usage](/cli/commands/terraform/usage).

## 2. CI integration (25%)

### 2.1 Native CI and `atmos ci`

**The master switch.** `ci.enabled: true` in `atmos.yaml` turns on every native CI write: job summaries, output
variables, annotations, statuses, comments and log groups. Its default is `false` and Atmos never turns it on by
itself. Running inside GitHub Actions (`GITHUB_ACTIONS=true`, `CI=true`) only enables CI mode and provider detection;
`--ci` / `ATMOS_CI=true` force CI mode and the provider. Without `ci.enabled: true`, no writes happen, and per-feature
keys such as `ci.summary.enabled: true` do nothing.

```yaml
# atmos.yaml
ci:
  enabled: true
  checks:
    enabled: true          # opt-in
  comments:
    enabled: true          # opt-in
```

| Feature | Default once `ci.enabled: true` |
|---|---|
| Job summary (`ci.summary.enabled`) | On |
| Output variables (`ci.output.enabled`) | On |
| Annotations (`ci.annotations.enabled`) | On |
| Log groups (`ci.groups.mode`) | `auto` |
| Commit statuses (`ci.checks.enabled`) | Off |
| PR comments (`ci.comments.enabled`) | Off |
| Planfile upload | Only when `components.terraform.planfiles` is configured |

**Providers.** GitHub Actions and Gitea Actions are detected natively. Anywhere else (Jenkins, a laptop with
`--ci`, or `CI=true` with no recognized platform) Atmos uses the `generic` provider: with `ci.enabled: true` it appends
the summary Markdown to the file named by `ATMOS_CI_SUMMARY` and `key=value` outputs to the file named by
`ATMOS_CI_OUTPUT`; without those variables both go to stderr. The generic provider posts nothing anywhere.

For GitHub Enterprise Server, `ATMOS_CI_GITHUB_API_URL` overrides the API base URL and wins over `GITHUB_API_URL`. An
invalid value fails the command instead of sending the token to an unintended host. There is no `atmos.yaml` key for
it.

**`atmos ci context`** prints the provider-native CI snapshot that policies see, under one top-level `ci` key. On
GitHub Actions it reads allow-listed variables and the `GITHUB_EVENT_PATH` payload, makes no API calls and needs no
token; tokens and arbitrary variables are never included. Outside a detected CI provider it prints `{"ci": null}` and
exits 0. It runs no component operation, and a successful inspection does not mean a policy's `required_ci` passes.

**`atmos ci status`** shows the current branch's checks, its pull request and related PRs, like `gh pr status`. It
works locally or in CI when `GITHUB_TOKEN` is set and the directory is a Git repository with a remote. It has no
command-specific flags.

**`atmos ci validate`** (alias `atmos validate ci`) lints GitHub Actions workflows with actionlint, offline:

- With no arguments it checks every `.yml` / `.yaml` file in `./.github/workflows` of the current directory (other
  files are ignored; it never walks up to an ancestor). File arguments select files.
- `--workflow-path <dir>` validates another directory recursively and cannot be combined with file arguments.
- `--exclude '<glob>'` (repeatable, repository-relative) skips files such as intentionally broken fixtures.
- `--affected` (with `--base`) validates only changed workflows; a change to the actionlint config validates all.
- `--format` is `text`, `rich` or `sarif`. SARIF goes to stdout and still exits 1 on findings; it publishes no
  annotations and uploads nothing, so a separate step uploads it to Code Scanning.
- Only actionlint's built-in checks run; the ShellCheck and Pyflakes integrations are disabled, so results do not
  depend on host tools. A repository `.github/actionlint.yaml` is found by actionlint's own project discovery, which
  needs a Git checkout.
- In GitHub Actions, findings become inline annotations only with `ci.enabled: true` (then on by default;
  `ci.annotations.enabled: false` turns them off).

**Fork posting gate.** Under `pull_request_target` and `workflow_run`, for a pull request from another repository
(or with a deleted or unreadable head), Atmos holds PR and commit comments, statuses, `ci.env` / `ci.path` exports and
SARIF uploads: a held call warns, renders locally and the command continues. Job summaries, outputs, annotations, log
groups and masks are never held. A plain `pull_request` event is not gated (GitHub already gives forks a read-only
token). The opt-out is `ci.allow_unsafe_fork_execution` / `ATMOS_ALLOW_UNSAFE_FORK_EXECUTION` (default `false`); it
also releases the `atmos git clone` gate.

See [Native CI](/ci), [CI configuration](/cli/configuration/ci), [ci context](/cli/commands/ci/context),
[ci status](/cli/commands/ci/status) and [ci validate](/cli/commands/ci/validate).

### 2.2 Summaries, comments, checks, log groups, outputs and templates

**Coverage by component type.**

| Type | Summaries | Output variables | Statuses, PR comments, stored plans |
|---|---|---|---|
| Terraform | Yes | Yes | Yes |
| CloudFormation | Yes | Yes (`output_<Key>` per stack Output after apply) | No |
| Kubernetes, Helm, Helmfile | Yes (Helmfile includes masked command output) | No | No |

**PR comments** (`ci.comments.enabled: true`, needs `pull-requests: write`):

- Posted only by `plan` in a pull-request context, never by apply or deploy.
- They reuse the rendered plan summary; there is no comment template. With `ci.summary.enabled: false` no plan
  comment is posted.
- Each comment carries a marker for command, component and stack, so every component-stack pair keeps its own comment.
- `ci.comments.behavior`: `upsert` (default, update or create), `create` (always new), `update` (update or fail). An
  unknown value is an error.

**Commit statuses** (`ci.checks.enabled: true`) use the Commit Status API, so the job needs `statuses: write`
(`checks: write` does not cover it). Besides the component status, Atmos posts `add`, `change` and `destroy` statuses
only when that count is above zero; each of `ci.checks.statuses.component/add/change/destroy` defaults to `true` and
can be turned off alone. The name is `<context_prefix>/<command>/<stack>/<component>` (plus `/add`, `/change`,
`/destroy`), and a later run replaces the status with the same name. A denied status call is only a warning: the
plan still succeeds, but no statuses appear.

**Output variables** (`$GITHUB_OUTPUT` on GitHub). Terraform writes `has_changes`, `has_errors`, `exit_code`,
`resources_to_create`, `resources_to_change`, `resources_to_replace`, `resources_to_destroy` (plus `success` for apply
and test, and `stack`, `component`, `command`, `summary`). Some docs pages list other names; use these.

```yaml
ci:
  enabled: true
  output:
    variables: [has_changes, resources_to_destroy]   # allow-list; empty or missing means all
```

- After a successful apply or deploy, each Terraform output is exported as `output_<name>` (`vpc_arn` becomes
  `output_vpc_arn`). These bypass the allow-list and are never written after `plan`.
- To turn outputs off, set `ci.output.enabled: false`; an empty list means "all".

**Multi-component runs.** `atmos terraform plan --all` (or `--components`, `--query`) writes one aggregate summary
after every worker finishes, and aggregate outputs once: `exit_code` is `1` if any component failed, else `2` if any
changed, else `0`; `component` is `aggregate`; `stack` is the requested stack or `all`. Components blocked by a failed
dependency are counted as skipped, separately from failures.

**Log groups.** `ci.groups.mode` (needs `ci.enabled: true` and a provider that supports groups):

| Mode | Grouping |
|---|---|
| `auto` (default) | The finest useful level: one group per workflow or custom-command step |
| `invocation` | Every top-level `atmos` command, including `describe` and `list` |
| `off` | No groups |

Providers do not nest groups, so the outermost group wins and a nested `atmos terraform apply` inside a step stays
flat. Labels are masked and omit flag values. Group markers go to **stdout** (annotations and masks to stderr), so a
step that pipes `atmos describe stacks --format json` into a parser should set `ci.groups.mode: off` or
`ATMOS_CI_GROUPS_MODE=off`.

**Templates.**

```yaml
ci:
  templates:
    base_path: ci/templates          # relative to the Atmos base_path; no default
    terraform:
      plan: pr-plan.md               # deploy uses the apply template
      apply: release.md
```

- A relative `ci.templates.base_path` resolves against the Atmos `base_path`, not the job's directory or the
  repository root.
- Terraform lookup order: the file named under `ci.templates.terraform.<command>`, then
  `<base_path>/terraform/<command>.md`, then the built-in template. A missing configured Terraform file falls through
  silently; a missing configured `ci.templates.container.*` or `ci.templates.artifacts.*` file is an error.
- `atmos terraform deploy` summaries use the **apply** template (there is no deploy key); single-component `destroy`
  has its own `destroy` template.

See [Job summaries](/ci/job-summaries), [summary](/cli/configuration/ci/summary),
[comments](/cli/configuration/ci/comments), [checks](/cli/configuration/ci/checks),
[groups](/cli/configuration/ci/groups), [output](/cli/configuration/ci/output) and
[templates](/cli/configuration/ci/templates).

### 2.3 Planfile storage

Native planfile storage hands the plan from the pull-request job to the deploy job. Configure it under
`components.terraform.planfiles`:

```yaml
components:
  terraform:
    planfiles:
      default: artifacts
      stores:
        artifacts:
          type: github/artifacts
        bucket:
          type: aws/s3
          identity: plans-writer        # its own Atmos Auth identity
          options: { bucket: example-plans, region: us-east-2 }
```

Store types are `aws/s3`, `github/artifacts` and `local/dir`. Without `planfiles` configuration, storage is skipped
silently.

**Selection order:** `--store` / `ATMOS_PLANFILE_STORE` (planfile commands only), then `default`, then the first
available name in `priority`, then environment detection (`ATMOS_PLANFILE_BUCKET`, then GitHub Actions selects
`github/artifacts`), then local `.atmos/planfiles`. Environment detection is used only when neither `default` nor
`priority` is set, so a config that defines an S3 store without `default` or `priority` still uses GitHub Artifacts
in GitHub Actions. An unknown `default`, an exhausted `priority` list or a store that cannot be initialized is an
error; Atmos never silently redirects plans to another backend.

**Upload vs download checks.** A GitHub Artifacts upload needs a token plus `ACTIONS_RUNTIME_TOKEN` and
`ACTIONS_RESULTS_URL`; a download needs only the token. With `priority: [github, local]` and no runtime credentials,
the plan uploads to `local` and the deploy then looks in GitHub Artifacts. Name one store with `default` to keep both
sides on the same store.

**Runtime credentials.** GitHub gives `ACTIONS_RUNTIME_TOKEN` and `ACTIONS_RESULTS_URL` to `uses:` steps only. When a
`run:` step stores GitHub Artifacts planfiles, add `cloudposse/atmos/actions/github-runtime`: its default
`mode: output` exposes masked step outputs (`runtime-token`, `results-url`) that you pass with `env:` to only the
steps that need them; `mode: env` exports them to every later step. S3 and local stores need neither.

**Store identity.** A store's `identity` authenticates that store independently of the component (an Azure component
can store plans in S3 through an `aws/assume-role` identity). Without it, the store uses the component's identity.
The CI hooks and the `atmos terraform planfile` commands both use it. Under `priority`, an S3 store whose identity
cannot produce AWS credentials is skipped.

**What is stored.** The planfile and `.terraform.lock.hcl` are bundled into one tar archive with SHA256 checksums,
under the fixed key `<stack>/<component>/<sha>.tfplan.tar` (not configurable).

**Deploy and verification.** `atmos terraform deploy` downloads the stored plan (a failed download is only a warning)
and verifies it; verification runs on `deploy` only, never on `apply`.

| Setting | Effect |
|---|---|
| CI default with storage configured | Verify mode `fail`: a stored plan is required |
| `verify: warn` | A missing plan applies a fresh plan with a warning |
| `required` unset | Tracks verify: required only when verify resolves to `fail` |
| `--verify-plan=false` (or verify `off`) | Nothing is downloaded, verified or required, even with `required: true` |
| `--verify-plan` / `ATMOS_TERRAFORM_VERIFY_PLAN=true` | Forces `fail`; an error when no storage is configured |
| `verify: fail` in config without storage | Only a warning; the deploy runs unverified |

Precedence is CLI flag, then config, then the CI default.

**Finding the right plan.** A plan stored for the deploy's exact commit SHA always wins. After a merge, Atmos looks
up the PR whose merge commit is the checked-out SHA (which is why the apply job has `pull-requests: read`); after a
squash merge with identical source contents it can follow the source-tree reference the upload published, while the
original artifact exists. Only "artifact not found" moves to another source; a permission error or a corrupt artifact
does not. Atmos never combines plans or picks "the latest PR head": when a merge-queue commit holds two PRs that
change one component, plan and review on the queue commit.

See [Planfile storage](/ci/planfile-storage) and [Terraform planfiles](/components/terraform/planfiles).

### 2.4 The CI cache

The CI cache saves the Atmos XDG cache root (`~/.cache/atmos` by default, honoring `ATMOS_XDG_CACHE_HOME` /
`XDG_CACHE_HOME`, overridable with `ci.cache.root`) between runs. That root holds the toolchain install path, so warm
runs skip tool downloads.

```yaml
ci:
  enabled: true
  cache:
    enabled: true       # master switch, default false
    auto: both          # off (default), restore, save, both
```

- `ci.cache.enabled: true` alone restores and saves nothing: `auto` defaults to `off`. `both` restores at start and
  saves at exit (also on SIGINT/SIGTERM). The `atmos ci cache` subcommands also need `enabled: true`.
- The auth session caches (`aws-sso`, `azure-device-code`, `aws-webflow`, `auth`) are always excluded, whatever
  `ci.cache.paths` says, with no opt-out.
- Entries are write-once: a save is skipped when the key was an exact hit at restore or was already saved in this
  run, so automatic and manual saves never double up.
- The default key is the `toolchain.lock.yaml` hash plus OS and architecture, with a prefix restore key (same
  OS/arch, no hash). A new lockfile gives a new key.
- Other keys: `paths`, `key`, `restore_keys`, `compression`.

**Commands.**

| Command | Where it works | Notes |
|---|---|---|
| `atmos ci cache restore` / `save` | Inside a runner only | Use the runtime cache API |
| `atmos ci cache list` | Workstation or CI with a GitHub token | `--key` filters by prefix |
| `atmos ci cache delete --key=<key>` | Workstation or CI with a GitHub token | Exact key; a missing key is a no-op |
| `atmos ci cache paths` | Any OS or CI system | Prints key, paths and restore-keys; `--format` `github` (default), `json`, `yaml`, `env` |

**Wiring in GitHub Actions.** Runtime cache credentials are withheld from `run:` steps. Two wirings expose no runtime
token to your steps:

1. `uses: cloudposse/atmos/actions/cache@v1` - Atmos derives key and paths, `actions/cache` stores (recommended).
2. `atmos ci cache paths --format=github`, then `actions/cache` reading the `key`, `path` and `restore-keys` outputs.

Using `github-runtime` with `atmos ci cache restore` / `save` also works but puts the token into those steps
(`mode: output`) or every later step (`mode: env`). Because `@actions/glob` honors `!` exclusions only best effort,
the docs recommend the Atmos-managed backend when the auth-cache exclusion must be guaranteed.

See [CI cache configuration](/cli/configuration/ci/cache) and [ci cache](/cli/commands/ci/cache).

### 2.5 GitHub Actions pipelines

**Setup.** Run jobs in the official image `ghcr.io/cloudposse/atmos:<version>` as the job `container:`; it includes
Atmos, its toolchain and the Docker CLI. There is no `latest` tag, so pin the version, typically through a repository
variable. Use `cloudposse/github-action-setup-atmos` only where the container does not fit (other tools needed,
self-hosted runners with a specific OS).

**Permissions per feature.**

| Feature | Permission |
|---|---|
| Checkout | `contents: read` |
| Cloud auth through OIDC, Atmos Pro | `id-token: write` |
| PR comments | `pull-requests: write` (there is no `comments: write` scope) |
| Commit statuses | `statuses: write` |
| Merged-PR plan lookup on deploy | `pull-requests: read` |
| Job summaries, output variables | None |

Drop a permission when its feature is off.

**Authentication.** No `atmos auth login` step is needed: with `id-token: write` and `ATMOS_PROFILE` naming the
profile that holds the `github/oidc` provider and CI identity, Atmos exchanges the OIDC token when it runs the
Terraform command. Select a component's identity in its `auth` section.

**The three pipelines.**

```yaml
# deploy job of an affected pipeline (excerpt)
needs: affected
if: ${{ needs.affected.outputs.count != '0' }}
strategy:
  matrix: ${{ fromJson(needs.affected.outputs.matrix) }}   # from describe affected --format=matrix
  fail-fast: false
```

- **Plan on pull request:** `atmos terraform plan <component> -s <stack>` with `GITHUB_TOKEN` in the step env.
- **Apply on merge:** a `push` to the default branch runs `atmos terraform deploy`, which plans fresh and applies with
  `-auto-approve`; with storage configured it verifies against the PR plan found through the merged PR.
- **Deploy affected / all:** `describe affected --format=matrix` or `list instances --format=matrix`. With
  `ci.enabled: true` both write `matrix=` and `count=` to `$GITHUB_OUTPUT` automatically; otherwise pass
  `--output-file="$GITHUB_OUTPUT"`. Only one destination is used. Skip empty matrices with `count != '0'`.

`list instances --format=matrix` accepts `--stack` globs, `--output-file` and `--process-functions=false`, but rejects
`--tags`, `--labels`, `--query`, `--filter`, `--include-dependencies` and `--include-dependents`.

**Selecting components for CI.** Native CI ignores the legacy `settings.github.actions_enabled`. Give every component a
default label (`metadata.labels.ci: auto` in `_defaults.yaml`), override it with `ci: manual` where needed, and select
with `--labels=ci:auto` (`:` and `=` are equivalent). Label matching is positive only, so exclusions come from the
default plus overrides. Labels select; they do not detect network access or enforce permissions. To forbid a
component in GitHub Actions entirely, attach an OPA policy through `settings.validation` that checks
`input.process_env.GITHUB_ACTIONS == "true"`: it fails validation (it does not skip the job), and it blocks manual
`workflow_dispatch` runs too.

**Approvals and ordering.** `environment: prod` on the deploy job uses a GitHub environment: secrets and variables per
environment, required reviewers (set in repository settings) and deployment history. The GitHub environment and the
Atmos stack are independent; nothing requires the same name.

- A `concurrency` group is not a queue: with the default `queue: single` it holds one running and one pending run, and
  a third trigger cancels the pending one. `cancel-in-progress: true` also cancels a running apply and can leave a
  state lock. `queue: max` allows up to 100 pending runs, is still not FIFO and cannot be combined with
  `cancel-in-progress: true`.
- State locking only prevents concurrent writers. After an interrupted apply, inspect the resources, confirm the
  earlier run has stopped, then `atmos terraform force-unlock` and retry.
- Environments gate jobs and merge queues order merges; neither orders deployments. Use an explicit promotion
  workflow or a deployment controller when order matters.

See [GitHub Actions](/integrations/github-actions), [Setup Atmos](/integrations/github-actions/setup-atmos),
[Plan on pull request](/integrations/github-actions/plan-on-pull-request),
[Apply on merge](/integrations/github-actions/apply-on-merge),
[Deploy affected](/integrations/github-actions/deploy-affected),
[Deployment approvals](/integrations/github-actions/deployment-approvals) and
[Authentication](/integrations/github-actions/authentication).

### 2.6 Gitea Actions and migrating from the legacy actions

**Detection.** Atmos selects its Gitea provider whenever `GITEA_ACTIONS=true`, even though the Gitea runner also sets
`GITHUB_ACTIONS=true` (the GitHub provider declines then). It reads `GITEA_*` metadata first and falls back to the
compatible `GITHUB_*` variables. There is no `ci.provider` key.

**Token and API.**

- Atmos reads `ATMOS_CI_GITEA_TOKEN`, then `GITEA_TOKEN`, and never sends `GITHUB_TOKEN` to Gitea.
- Store the secret as `ATMOS_CI_GITEA_TOKEN`: Gitea reserves secret names starting with `GITEA_` or `GITHUB_`.
- Scopes: `write:repository` (statuses), `write:issue` (PR comments), `read:user` (so Atmos updates only its own
  comments). Summaries and outputs need none.
- The API URL comes from `ATMOS_CI_GITEA_API_URL`, the runner's API URL, or the server URL plus `/api/v1`. HTTP is
  allowed only with `ATMOS_CI_GITEA_ALLOW_INSECURE=true` (for a local emulator). Without a usable URL the command still
  writes summaries and outputs and skips statuses and comments.

| Supported on Gitea | Not available on Gitea |
|---|---|
| Commit statuses (`atmos/plan/<stack>/<component>`) | Deployment approvals (`environment:` is ignored) |
| Marker-based PR comment updates (own comments) | OIDC cloud auth (`github/oidc`); use secrets or non-OIDC identities |
| Output and environment files, log groups | Merge queues, remote Actions cache |
| Job summaries when the runner supplies a summary file | Checks annotations, commit comments, merged-PR plan lookup |

- **Apply after merge.** Gitea cannot map a merge commit to its PR, so `atmos terraform deploy` plans the merged
  commit fresh and applies it; do not pass `--verify-plan`. GitHub Artifacts are not selected in Gitea runners, so
  plans persist between jobs only with a configured shared store (S3 for example); without one Atmos skips upload and
  download.
- **Validation.** `atmos validate ci` checks `.github/workflows` by default. Pass `--workflow-path .gitea/workflows`
  for Gitea workflows; Gitea-only extensions (for example `uses:` with an absolute URL) may be reported. Gitea uses the
  first existing directory of its workflow list, `.gitea/workflows` before `.github/workflows`, so adding a
  `.gitea/workflows` folder can hide the `.github/workflows` files from Gitea.

**Migrating from the legacy GitHub actions.**

| Legacy action | Native replacement |
|---|---|
| affected-stacks | `atmos describe affected --format=matrix` |
| terraform-plan | `atmos terraform plan` (job summary) |
| terraform-apply | `atmos terraform apply` / `deploy` |
| terraform-plan-storage (S3/Azure Blob plus DynamoDB/CosmosDB) | `components.terraform.planfiles` with `aws/s3`, `github/artifacts` or `local/dir`; no metadata table |
| drift-detection | A scheduled workflow running `atmos terraform plan` |
| drift-remediation | `atmos terraform deploy` triggered from an issue |
| component-updater | `atmos vendor update --pull-request` |
| get-setting | `atmos list settings --query` or `atmos describe component --query` |

There is no native Azure Blob store. The documented order: set up Atmos and pin its version, enable the needed `ci`
features, configure authentication and permissions (and review planfile storage before replacing an apply-stored-plan
workflow), replace the wrapper actions, then run a PR plan and check its outputs, comments, checks and stored plan
before enabling deployment. Existing workflows with the legacy actions keep working during the migration.

See [Gitea Actions](/integrations/gitea-actions), [Gitea setup](/integrations/gitea-actions/setup),
[Gitea plan on pull request](/integrations/gitea-actions/plan-on-pull-request) and
[Migrate legacy actions](/ci/migrate-legacy-actions).

## 3. Workflows, steps and custom commands (20%)

### 3.1 Workflows

Workflow manifests live under `workflows.base_path` (env `ATMOS_WORKFLOWS_BASE_PATH`, flag `--workflows-dir`), each
with a top-level `workflows:` map. Run one with `atmos workflow <name> -f <file>` (`--file` is optional when the name
is unique). `atmos list workflows` and `atmos describe workflows` read them offline.

```yaml
# stacks/workflows/release.yaml
workflows:
  ship:
    description: Plan and apply the edge components
    env: { AWS_REGION: us-east-2 }
    steps:
      - name: plan
        command: terraform plan edge-vpc       # workflow steps default to type: atmos
      - command: terraform apply edge-vpc -auto-approve
      - type: shell
        command: ./scripts/smoke.sh
```

**Step names.** An unnamed step is named `step<N>` by its 1-based position in the whole list (named steps count too),
so the steps above are `plan`, `step2`, `step3`; nested steps get `<parent>_step<N>`. `atmos describe workflows
--output all` shows the generated names.

**Resuming.** `--from-step <name>` drops every earlier step. A failed step's error carries a ready-to-run hint,
`atmos workflow <name> -f <file> --from-step '<step>'` (plus `-s '<stack>'` when a stack applied), and the failed
command's exit code is propagated. There is no checkpoint and no resume subcommand. An unknown step name fails with
the list of available steps.

**Stacks and identities.** Stack precedence, lowest to highest: a stack in the step command, the workflow `stack`,
the step `stack`, the command-line `--stack`. Identity works the other way: `--identity` is only a default for steps
that do not set their own `identity`.

**Selectors.** `atmos workflow ship --tags ... --labels ...` forwards the selectors to every `type: atmos` step (tags
match any, labels match all). They do not choose which steps run, and `type: shell` steps do not receive them.

**Environment.** Each step is a separate subprocess, so a shell `export` or a step `env` affects only that step. For
the next steps use a `type: env` step (with `export: false` the value reaches `{{ .env.NAME }}` templates only).
Precedence, later wins: system environment, global `env` in `atmos.yaml`, workflow `env`, values from earlier
`type: env` steps, step `env`, then the identity environment when the step uses an `identity`.

**Dependencies.**

```yaml
workflows:
  publish:
    dependencies:
      tools: { jq: "1.7.1" }
      workflows:
        - lint                                  # same manifest only
        - { name: build, file: build.yaml }     # another manifest, resolved like -f
    steps:
      - type: shell
        command: ./publish.sh
```

- A plain name resolves only in the same file; another file needs `file:` (relative to `workflows.base_path`).
- Dependencies run before the steps, through a DAG, concurrently by default. Entries with the same name and
  parameters run once; the same name with different `flags` or `args` runs twice.
- Failure mode is one run-wide setting from the direct entries: `best_effort` if any entry sets it (failures logged
  as warnings, steps still run), else `fail_fast`, else the default `wait_all` (a failure skips its dependents and the
  combined error is returned at the end).
- Tools under the default `toolchain.install: auto`: a workflow installs every missing `.tool-versions` tool before
  its first step, and `dependencies.tools` overrides the `.tool-versions` entry for the same tool (also across alias
  and `owner/repo` names). `system`, `ref:` and `path:` entries are skipped. With `install: never` nothing is
  installed and a missing `dependencies.tools` entry is an error.

**Containers.** A workflow `container` runs `type: shell` steps in one persistent sandbox. A step `container` is
merged onto it: scalar fields (`image`, `shell`, `user`, `cleanup`, ...) overlay and inherit, while `mounts`, `ports`,
`env` and `run_args` replace the inherited value when the step gives one. `container: false` runs a step on the host.

**Output mode.** Workflow `output` sets the default for its steps, and a step `output` overrides it: `raw` (default),
`log`, `viewport` or `none`. Other words (`capture`, `stream`) are invalid here; they are `exec.run` modes in scripts.

See [Workflows](/workflows), [workflow](/workflows/workflow), [atmos workflow](/cli/commands/workflow) and
[Workflows configuration](/cli/configuration/workflows).

### 3.2 Step types and step options

Steps are shared by workflows, custom commands and hook `kind: step` / `kind: steps`. The `type` selects the
behavior: command execution (`atmos`, `shell`, `exec`, `script`, `http`, `container`), orchestration (`parallel`,
`matrix`, `test`, `env`, `require`, `sleep`), interactive input (`choose`, `input`, `confirm`, `filter`, `file`,
`write`) and output (`log`, `table`, `markdown`, `spin` and more).

**`when` and `continue`.**

- `when` is checked **before** a step, against the run status so far. Omitted means success-only. Predicates:
  `success`, `failure`, `always`, `never`, `ci`, `local`; other strings are CEL. A condition that does not mention
  `success`, `failure`, `always` or CEL `status` is evaluated as success-only, so after a failure `when: ci` is
  skipped while `when: always` and `when: failure` run. The run still exits with the original failure.
- `continue` (for example `continue: always`) is checked **after** a step, against its own outcome. It forgives the
  step's failure like `continue-on-error`: the status stays `success`, so a later `when: failure` step does not run.

**`retry`.**

```yaml
- name: push-image
  type: shell
  command: ./push.sh
  timeout: 5m                    # one deadline for all attempts and waits
  retry:
    max_attempts: 4              # includes the first attempt
    backoff_strategy: exponential
    initial_delay: 2s            # there is no "delay" key
```

- An omitted or empty `retry` runs once. Any non-empty policy without `max_attempts` retries without limit, bounded
  only by `max_elapsed_time` or `timeout`.
- Defaults: `backoff_strategy: constant`, no initial delay, exponential `multiplier: 2`. Explicit zeros such as
  `max_attempts: 0` are invalid.
- An unknown key (`delay`) is rejected when the manifest loads, and the whole file is skipped: `describe workflows`
  warns "Skipping invalid workflow file" and lists no workflow from it.
- For `shell`, `atmos`, `script` and `tflint`, `timeout` bounds the whole step; for `http` it is per attempt.

**Preconditions.** `preconditions: {tools: [stringer]}` (without `when`) makes the step implicitly
`when: "!preconditions.success"`: it is skipped when every tool is on `PATH` and runs when one is missing (to install
it). The check is live, with no stored state. `type: require` is the hard gate that fails the run.

**Outputs.** A successful named `shell` or `atmos` step exposes `{{ .steps.<name>.value }}` (trimmed output) and
`.metadata.stdout` / `.metadata.stderr` (raw streams) without any `outputs` block. Declared `outputs` are evaluated
once after success; a bad output template fails the step without rerunning the command.

**`parallel`.** Children run concurrently (bounded by `max_concurrency`) with `fail.mode: wait_all` by default: a
child whose `needs` sibling failed or was skipped is skipped, and the parent fails if any child failed. Interactive
children (`confirm`, or `tty` / `interactive`) are rejected.

**Working directory.** For `shell`, `exec` and `atmos` steps in a workflow, a relative value resolves against the
Atmos `base_path`, and a step value replaces the workflow one (`base_path: infra`, workflow `tools`, step `scripts`
runs in `infra/scripts`). Extended types (`archive`, `file`, `junit`, `workdir`, `container`) resolve against the
current directory and fall back to the workflow value.

**TTY, interactive and exec.**

| Option | Effect |
|---|---|
| `tty: true` | A pseudo-terminal for full-screen tools; masking kept on macOS/Linux; no `output` mode and an empty value |
| `tty: true` + `interactive: true` | Keystrokes forwarded (sessions such as `psql`); the child handles Ctrl-C |
| `type: exec` | Replaces the Atmos process: must be the last step (checked before any step runs), no masking, no `retry`, `timeout`, `tty`, `interactive` or `output` |

**Interactive steps without a TTY (CI).** A step with a `default` uses it without prompting; without a `default` it
fails at once with `interactive terminal required for step`. `default`, `prompt`, `options` and `placeholder`
evaluate `!env` and `!exec`, so `default: !env TARGET_ACCOUNT dev` lets one workflow prompt locally and run
unattended in CI.

See [Steps](/steps), [Step types](/steps/type), [retry](/steps/retry), [continue](/steps/continue),
[preconditions](/steps/preconditions), [outputs](/steps/outputs),
[working directory](/steps/working-directory) and [identity](/steps/identity).

### 3.3 Custom commands

```yaml
# atmos.yaml
commands:
  - name: ops
    description: Operations helpers
    commands:
      - name: rollout
        description: Roll out a service
        aliases: [ro]
        identity: ops-deployer
        working_directory: tools          # relative to base_path
        arguments:
          - name: service                 # no required/default: required
          - name: region
            required: false               # optional: empty string when omitted
        flags:
          - name: replicas
            shorthand: r
            type: int                     # string (default), bool or int
            default: 2
        env:
          - key: ROLLOUT_SERVICE
            value: "{{ .Arguments.service }}"
        steps:
          - ./rollout.sh {{ .Flags.replicas }}   # string steps run in a shell
```

**Arguments.** An argument with neither `required` nor `default` is **required** (the loader writes `required: true`).
Only `required: false` makes it optional. A missing required argument is an error, not a prompt.

**Flags.** `type: int` registers a real integer flag: a non-integer value is rejected and `{{ .Flags.replicas }}` and
`ctx.flags` hold an integer. A flag without a default is `0`; `values:` is allowed only on string flags. A `default`
must match the type (`default: 2` on a string flag is invalid): Atmos warns "Skipping invalid custom command" at
startup, every other command keeps working, and running the broken one fails with a hint to quote the value. An
unknown `type` disables only that command. For a hyphenated flag name use `{{ index .Flags "dry-run" }}`.

**Steps.** String steps and structured steps without `type` run in a **shell** in custom commands (in workflows the
default is `atmos`). String steps have no fields, so `when` needs the structured form.

**Identity.** Every custom command, nested ones included, gets an `--identity` flag that overrides its configured
`identity` for one run (`-i` too, except under `ansible`, where `-i` stays the inventory flag). The command identity
applies to all its steps; for a different identity per step, use a workflow.

**Working directory.** A relative command `working_directory` resolves against `base_path`; unset means the
directory Atmos was invoked from. A relative step value resolves against the command's directory, and a nested
command inherits its parent's.

**Custom component types.**

```yaml
commands:
  - name: deploy-app
    component:
      type: webapp             # reads components.webapp.<name>, base path components/webapp
    arguments:
      - name: component
        provides: component
    flags:
      - name: stack
        shorthand: s
        provides: stack
    steps:
      - type: shell
        command: ./deploy.sh {{ .Component.vars.image_tag }}
```

`{{ .Component.* }}` holds `component`, `component_type`, `atmos_stack`, `vars`, `settings` and `env`. The component's
`env` is exported as real environment variables to every step (a secret from `!secret` stays out of the command
text), and the command's own `env` is applied after it, so it wins on the same key. The legacy `component_config:`
gives `{{ .ComponentConfig.* }}` for Terraform components only.

**Dependencies, aliases, internal.**

- `dependencies.commands` run other custom commands in-process (resolved across all merged `atmos.d` files);
  `dependencies.workflows` entries always need `file:`. They run concurrently and once each, before the steps.
- `aliases:` on a command adds names to the same in-process command; `atmos list aliases` shows them as `custom`,
  top-level `aliases:` entries (which run another command as a subprocess) as `configured`, and Atmos's own as
  `built-in`.
- `internal: true` hides a command from help listings and completion, but it stays runnable; list them with
  `atmos <parent> --help=hidden`.

See [Custom commands](/cli/configuration/commands), [arguments](/cli/configuration/commands/arguments),
[flags](/cli/configuration/commands/flags), [component](/cli/configuration/commands/component),
[identity](/cli/configuration/commands/identity) and [steps](/cli/configuration/commands/steps).

### 3.4 Atmos scripting

The Atmos Automation Language is Starlark embedded in Atmos. It runs as `type: script` steps
(`interpreter: starlark`), as lifecycle hooks, as custom-command steps and as standalone CLI apps.

**Template rendering.** Atmos renders a script step's `script` body as a Go template before the interpreter runs, so
`{{ ... }}` in Starlark text is substituted or fails. Tag the body `!literal` to run it as written; a file loaded with
`!include` is still rendered, while `!include.raw` is not. `!literal` affects only the field it tags.

**Inputs.**

| Context | Inputs |
|---|---|
| Custom command script step | `ctx.flags` and `ctx.arguments` with declared types (int, bool) |
| Workflow script step | `ctx.arguments` empty; `ctx.flags` holds string workflow flags, always with `stack` |
| Standalone app with `cli.command` | Typed `args` and `flags` dictionaries passed to `run` / `validate` |
| Standalone script without `cli.command` | Raw `ctx.args` |

`ctx` values are read-only, and positional arguments are always strings.

**Standalone CLI apps.**

```python
#!/usr/bin/env atmos
def main(args, flags):
    ui.success("{} in {}".format(args["service"], flags["stage"]))

cli.command(
    description = "Report a service",
    args = [cli.arg("service")],
    flags = [cli.flag("stage", default="dev", choices=["dev", "prod"], env="REPORT_STAGE")],
    run = main,
)
```

- Precedence for a flag value: the command line, then the `env` binding, then `default`. A required flag cannot have
  a default, and a bool flag cannot be required (the script fails when it loads).
- Usage errors (unknown flag, missing argument, value outside `choices`, `validate` returning `False`) print the usage
  and a hint and exit **2**. A `fail()` in the script's own code, `validate` included, exits **1**. `--help` runs
  neither `validate` nor `main`.
- A bool flag never consumes the next word (`--verbose=false`, not `--verbose false`). Int flags take base-10 digits
  only (`0x10` is rejected, `010` is 10). Flag names are case-insensitive. A `string_list` value from the environment
  splits on commas, not spaces.
- Atmos global flags go between `atmos` and the script path (`atmos --chdir=tools ./report.star api`); everything
  after the path belongs to the script. Write `--profile=dev` and `--identity=name` there, because a space-separated
  value would be read as the script path. `atmos report` (no slash, no `.star`) is an Atmos command name, never a
  script.

**Containers and dry runs.** Embedded Starlark runs inside the Atmos process, so a Starlark script step under an
enabled workflow or step `container` fails validation before the workflow starts; set `container: false` on it.
`atmos workflow --dry-run` parses every Starlark step (syntax errors are reported) but runs no code and starts no
processes.

**Testing.** A `type: test` step groups checks: `fail.mode: wait_all` by default (independent checks finish, then the
group fails), `output: failures` by default (`all` shows passing logs), and a child with no `when` still runs after an
earlier check failed. Interactive steps, `exec` and nested `test` groups are not allowed as checks.

See [Scripting](/scripting), [Language](/scripting/language),
[Standalone CLI apps](/scripting/standalone-cli-apps), [Testing](/scripting/testing),
[Scripting workflows](/scripting/workflows) and [script step](/steps/type/script).

## 4. Hooks and lifecycle (10%)

### 4.1 Hook events

| Family | Events |
|---|---|
| Terraform | `before` / `after` `.terraform.` `init`, `plan`, `apply`, `destroy`, `test`, `output`, `refresh` (`deploy` normalizes to `apply`) |
| Kubernetes | `render`, `diff` (`plan` normalizes to it), `apply` (`deploy`), `delete`, `validate` |
| Native Helm | `template`, `diff`, `apply` (`deploy`), `delete` (`atmos helm destroy` is an alias of `delete`) |
| Helmfile | `template`, `diff`, `apply` (`sync` and `deploy` normalize to it), `destroy`, `version` |
| CloudFormation | `diff` (`plan`), `apply` (`deploy`), `delete`, drift and changeset events |

Aliases are normalized on both sides, so one hook on `after.terraform.apply` also fires for
`atmos terraform deploy`, and `after.helmfile.apply` fires for `atmos helmfile sync`. The legacy hyphenated form
(`after-terraform-apply`) is still accepted.

**Validation (edition 2026-12).** Event names must be registered: a typo such as `after.terraform.aply` fails
`atmos validate stacks` and every stack processing with "unsupported hook event", even with `when: never`. Templated
names are not rendered and are rejected too. Pinning an edition before 2026-10-19 (`edition: "2026-10-18"`) restores
the old behavior (typos accepted and skipped); the switch is the edition transition `hooks.registered_events`, not a
YAML key. A hook with no `events` list matches every event.

**When each event runs.**

- `before/after.terraform.init` fire only around an explicit `atmos terraform init`. The implicit init inside `plan`,
  `apply` and `deploy` does not fire them: attach pre-Terraform checks (a `tflint` lint, for example) to
  `before.terraform.plan` / `before.terraform.apply`.
- `before.terraform.init` and `before.terraform.destroy` run after authentication, provisioning and configuration
  generation. `before.terraform.test` runs after provisioning but **before** authentication, so it can start an
  emulator the component's identity needs.
- In multi-component runs, stack hooks fire per component in dependency order (reversed for `destroy --all`).
- Aggregate events (`after.terraform.plan.aggregate`, `after.helm.apply.aggregate`, ...) go only to native CI
  bindings, which need `ci.enabled: true` and CI mode. A stack hook declared on an aggregate event validates but does
  not run.

**Outcomes.** `before.*` events always run with status `success`, so `when: failure` on a before-hook never runs;
react to a failed apply with `after.terraform.apply` and `when: failure` or `always`. A plan that exits `2` because
of `-detailed-exitcode` (changes) is a success for hooks: success hooks run, failure hooks do not, and the command
keeps exit 2. Any other failure with exit 2 (an authentication error) is a failure.

See [Hooks](/stacks/hooks).

### 4.2 Hook kinds, scoping and overrides

| Kind | Does |
|---|---|
| `command` | Runs any binary; `format: sarif` gives scanner-style CI reporting |
| `store` | Writes Terraform outputs to a store |
| `git` | Commits (and with `push: true` pushes) generated files |
| `infracost`, `trivy`, `checkov`, `kics`, `tflint` | Named tools with defaults; scanners report SARIF findings |
| `tfmigrate` | State migrations |
| `step`, `steps` | One step or an ordered list of steps (parameters under `with`) |

**Merging.** Hooks merge by name, field by field: global `hooks`, then `terraform.hooks`, then the component, then
`overrides`. Lists are replaced, not appended.

```yaml
# stacks/_defaults.yaml
hooks:
  cost: { events: [after.terraform.plan], kind: infracost }
  scan: { events: [after.terraform.plan], kind: trivy }

# stacks/prod.yaml
components:
  terraform:
    edge-vpc:
      hooks:
        cost:
          events: [after.terraform.apply]   # keeps kind: infracost; events replaced
        scan: !unset                         # removes the inherited hook
```

- `!unset` is the way to drop an inherited hook. `cost: {}` changes nothing, `cost: null` leaves the key in place, and
  `events: []` makes the hook match **every** event.
- `when: never` keeps a hook in the config without running it.

**Named-kind defaults.** Each field you set replaces only that field: setting `args` on `trivy` discards all default
args (restate the ones you need), `env` replaces the default env (a `checkov` hook loses `SSL_CERT_FILE` unless you
restate it), and setting only `on_failure` keeps `command` and `args`. Kinds are registered in Go; there is no YAML way
to define a kind.

**`on_failure` vs `when`.** `on_failure` (`warn` default; `fail`; `ignore`) decides what happens when the **hook**
fails. `when` decides whether the hook runs, from the **operation's** outcome. With `on_failure: fail`, a failed
before-hook stops the operation before Terraform starts, and a failed after-hook fails the command after the operation
already ran (nothing is rolled back). In `--all` runs it stops the traversal; finished components stay finished.
`kind: git` defaults to `on_failure: fail`.

**`kind: git`.** Omitted `repository` means the current repository; a name targets `git.repositories.<name>`. No
changes means no empty commit, a push happens only after a new commit, and commits carry `Atmos-Stack`,
`Atmos-Component` and `Atmos-Source-SHA` trailers. It is unrelated to local Git hooks.

**Step paths.** In `kind: step` / `kind: steps` hooks, relative paths resolve against the component's working
directory when `with.working_directory` is unset. A bare value (`build`) is component-relative, `./build` or
`../build` is relative to where Atmos was run, and an absolute path is used as-is. This rule exists only for hooks.

**Custom scanners.** `kind: command` with `format: sarif` gets the scanner reporting (summary, annotations, Code
Scanning upload, all gated by `ci.*`). SARIF is read from `$ATMOS_OUTPUT_FILE`, or `results: <file>` inside
`$ATMOS_OUTPUT_DIR` (a fresh temp dir per invocation).

**Tools for hooks.** Declare them in the component's `dependencies.tools`. A pre-flight check runs once per command:
it installs missing declared tools, puts pinned versions on `PATH` and confirms every runnable hook's binary resolves;
a missing binary aborts before Terraform starts. Tools only in `.tool-versions` join `PATH` if already installed
(unless `toolchain.install: always`). Hooks whose `when` cannot match (`when: ci` outside CI) are skipped in
pre-flight.

See [Hooks](/stacks/hooks).

### 4.3 Lifecycle hooks in scripting, and skipping hooks

A Starlark lifecycle hook is a `kind: step` hook with `type: script`; the script settings go under `with`. There is
no `kind: script` (validation rejects it).

```yaml
components:
  terraform:
    orders-api:
      hooks:
        owner-gate:
          events: [before.terraform.plan]
          kind: step
          type: script
          with:
            interpreter: starlark
            script: |
              if not ctx.component.vars.get("team"):
                  fail("vars.team is required on " + ctx.component.name)
              ui.success("team ok")
```

**Context.** `ctx.component` is the execution snapshot (name, stack, path, vars, settings, metadata, env); it holds no
Terraform state or outputs. `ctx.component.name` is the stack component name, not its `metadata.component` folder.
`ctx.operation` gives `command`, `status`, `exit_code` and `error`; `stdout` and `stderr` are `None` because hooks do
not capture the parent's output. Read another component with `components.get(name, stack, type)`. Aggregate hooks
have `ctx.component == None`. Outcome variables `ATMOS_HOOK_STATUS`, `ATMOS_HOOK_EXIT_CODE` and `ATMOS_HOOK_ERROR` are
available to every hook kind.

- `print()` writes to stdout and lands in piped data (`atmos terraform output ... | jq`). Use `ui.info`,
  `ui.success` or `ui.warning` (stderr) for messages.
- A hook that runs the command it is attached to starts itself again. `ATMOS_HOOK_DEPTH` counts nesting; depth 8 is
  allowed and the ninth nested hook fails with "hook recursion limit exceeded" (a constant, not a setting). Nested
  `atmos.*` calls inherit `--profile` and `--identity`.
- `kind: steps` runs in order and stops at the first failing step; `on_failure` then decides the operation. A
  hook-level `retry` reruns the **whole** list from the first step, and `env` step state resets on every attempt and
  never reaches the wrapped Terraform command.

**Skipping hooks.**

```shell
atmos terraform apply --all --skip-hooks=scan    # skip the hook named scan everywhere
atmos terraform plan edge-vpc -s prod --skip-hooks   # skip all hooks (also =true or =*)
ATMOS_SKIP_HOOKS=cost atmos terraform plan edge-vpc -s prod
```

- Names match hook map keys, not kinds: `--skip-hooks=trivy` skips a hook named `trivy`, not every `kind: trivy`.
- In `--all` runs the skip applies to every visited component. Skipped hooks are logged at INFO.
- The flag is per invocation: it does not reach an `atmos terraform` command that a hook's step runs. An exported
  `ATMOS_SKIP_HOOKS` variable, however, is inherited by child processes like any environment variable.
- `atmos init --skip-hooks` reads `ATMOS_INIT_SKIP_HOOKS`, not `ATMOS_SKIP_HOOKS`.

See [Lifecycle hooks](/scripting/lifecycle-hooks) and [Hooks](/stacks/hooks).

## 5. Toolchain, Git and reproducible environments (15%)

### 5.1 The toolchain

```yaml
# atmos.yaml
toolchain:
  file_path: .tool-versions          # default
  lock_file: toolchain.lock.yaml     # commit a project lockfile (relative to base_path)
  install: auto                      # never | declared | auto | always
  frozen_lock_file: false            # set true in CI
  aliases:
    tg: gruntwork-io/terragrunt
  registries:
    - name: corp
      type: aqua
      source: https://mirror.example.com/aqua-registry/pkgs
      priority: 50
    - name: aqua-public               # list it again: configuring registries drops the implicit one
      type: aqua
      source: https://github.com/aquaproj/aqua-registry/tree/main/pkgs
      priority: 10
  verification:
    checksums: required
    signatures: when_available
```

**Install policy** (`toolchain.install`, env `ATMOS_TOOLCHAIN_INSTALL` wins):

| Value | Installs automatically |
|---|---|
| `never` | Nothing; a missing `dependencies.tools` entry is an error |
| `declared` | Explicit `dependencies.tools`; workflows also install every `.tool-versions` tool |
| `auto` (default) | `declared` plus the run's own executable (and `helm` for Helmfile) when `.tool-versions` pins it |
| `always` | Every `.tool-versions` tool for every run |

Projects pinned to an edition before 2026-10-09 get `declared` (`describe config --query .toolchain.install` shows it).
An unknown value fails at config load, so every command fails, `validate stacks` included.

**Versions.** `dependencies.tools` deep-merges from global to type to component, the most specific winning per tool,
and explicit `dependencies.tools` always override `.tool-versions`. Only `atmos toolchain install tool@version` records
a version in `.tool-versions`; automatic installs (component runs, `toolchain exec`, version switching) never change
it. `atmos toolchain exec` installs a missing tool even with `--dry-run`.

**Aliases.** Resolved before any registry lookup; configured aliases beat built-in ones; several names may point at
one `owner/repo`. Because `tf`, `terraform` and `hashicorp/terraform` are the same tool, two `.tool-versions` lines for
them with different versions are an error (the same version is de-duplicated).

**Registries.** `atmos-builtin` is always included at priority 100. Without `toolchain.registries`, Atmos adds
`aqua-public` at priority 10; once you configure any registry, it is not added, so list it yourself. Higher priority
is checked first, an omitted priority is 0, and overriding a built-in entry needs priority above 100.

**Lockfile.** By default `toolchain.lock.yaml` sits at `<install_path>/toolchain.lock.yaml` in the XDG cache
(`~/.cache/atmos/toolchain`), outside the repository. Set `lock_file` to commit one; a relative value resolves against
`base_path`.

- `atmos toolchain lock` fills or refreshes entries for tools in `.tool-versions`: it downloads each artifact to
  compute a real checksum and never touches installed binaries. `install` writes entries only when it installs, and
  skips installed tools unless `--reinstall`.
- `frozen_lock_file: true` (or `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true`) requires a URL and checksum for every tool and
  the current `GOOS_GOARCH` platform, even for cached binaries; a lockfile made only on `darwin_arm64` fails a
  `linux_amd64` runner before any download. Frozen mode changes neither `.tool-versions` nor the lockfile, rejects
  `latest` and development refs, implies verification even with `use_lock_file: false`, and blocks
  `atmos toolchain lock` (refresh with `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=false atmos toolchain lock`). It does not
  rehash extracted cached binaries.

**Verification.** `checksums` and `signatures` are separate policies (`when_available` default, `required`,
`disabled`). With `required` policies and `verifier_install: path_only`, installation fails when metadata is missing or
a verifier CLI (`cosign`, `slsa-verifier`, `gh`, `minisign`) is not on `PATH`. GitHub artifact attestations use
`gh attestation verify`; Sigstore signatures use `cosign verify-blob`. `verifier_trust` affects only verifiers Atmos
installed itself.

See [toolchain](/cli/commands/toolchain/usage), [Toolchain configuration](/cli/configuration/toolchain),
[registries](/cli/configuration/toolchain/registries), [aliases](/cli/configuration/toolchain/aliases),
[verification](/cli/configuration/toolchain/verification), [toolchain install](/cli/commands/toolchain/install),
[toolchain exec](/cli/commands/toolchain/exec) and [toolchain lock](/cli/commands/toolchain/lock).

### 5.2 `atmos git` and Git hooks

```yaml
# atmos.yaml
git:
  repositories:
    fleet-manifests:                  # any logical name
      uri: https://github.com/example-org/fleet-manifests.git
      branch: main
      auth: { identity: gitops-writer }
      commit:
        signing: always               # auto | always | never
        author: { name: atmos-bot, email: bot@example.com }
  hooks:
    pre-commit:
      steps:
        - type: shell
          command: atmos validate stacks
```

**Repositories.** Entries deep-merge across imported configuration like other settings, so a shared file can define
the URI and branch and the main `atmos.yaml` add only `commit.author`. Never embed credentials in `uri`.

**Auth order** per operation: the global `--identity`, then `git.repositories.<name>.auth.identity`, then the ambient
broker (an auto-provisioned `github/sts` integration or an ambient `GITHUB_TOKEN`), then your inherited environment.
Integrations are never named in `git` config: naming an identity brings its linked integrations.

**Commands.**

- **`git clone`** reconciles: an existing clean workdir is fetched and fast-forwarded. A named repository goes to
  `$XDG_CACHE_HOME/atmos/git/repositories/<name>` (captured by the CI cache); with CI checkout enabled and no argument,
  the current repository is checked out into the working directory; a URI goes to `<cwd>/<repo-name>`; `--workdir`
  overrides all forms. Native args after `--` apply only to a fresh clone. Clone deep enough for `describe affected`.
- **`git commit`** stages all changes without `--path`; with `--path` only those paths, and dirty files elsewhere fail
  the commit. Nothing to commit exits 0 with no empty commit. `commit.author` is passed per invocation, only when Git
  has no author. `signing: auto` passes no flag, `always` passes `-S`, `never` passes `--no-gpg-sign`.
- **`git push`** never forces. A rejected push runs `pull --rebase` and retries (4 attempts by default). A custom
  `push.retry` applies only when you push by repository name; an explicit policy does not inherit omitted defaults, and
  `max_attempts` counts the first attempt.

**Local Git hooks.**

- `atmos git hooks install` writes `.git/hooks/<hook>` shims that call `atmos git hooks run`. It refuses when
  `core.hooksPath` is set (for example by Husky), even with `--force`. Without `--force` it does not overwrite a custom
  hook; with `--force` a pre-commit-framework hook is backed up first. It does not convert `.pre-commit-config.yaml`.
  `uninstall` removes only Atmos shims.
- A hook has exactly one of `command` or a non-empty `steps` list. When two config sources define the same hook, the
  later form replaces the earlier one entirely; both never run.
- Steps run in order from the repository root, stop at the first failure and exit with its code, so Git blocks the
  operation. Checks read working-tree files: nothing is stashed and `pre-commit` gets no file list. `needs`, `when`,
  `continue`, `identity` and background execution are rejected in hook steps. Stdin hooks (`pre-push`) get the saved
  input in a file named by `ATMOS_GIT_HOOK_STDIN`.

See [Git configuration](/cli/configuration/git), [git usage](/cli/commands/git/usage),
[git clone](/cli/commands/git/clone), [git commit](/cli/commands/git/commit) and [git hooks](/cli/commands/git/hooks).

### 5.3 Containers and devcontainers

**Container components** are stack-scoped, persistent containers declared under `components.container`, with
first-class `image`, `build`, `run` and `env` sections:

```yaml
components:
  container:
    web-base:
      metadata: { type: abstract }
      run:
        ports: [{ host: 8080, container: 80 }]
        healthcheck: { test: ["CMD", "true"], retries: 4 }
    web:
      metadata: { inherits: [web-base] }
      component: web
      build:
        context: site                    # relative to the component directory
        dockerfile: docker/Dockerfile    # relative to build.context
        tags: [ghcr.io/example-org/web:1.4, 222233334444.dkr.ecr.us-east-2.amazonaws.com/web:1.4]
      run:
        ports: [{ host: "127.0.0.1:9000", container: 80 }]   # replaces the inherited list
      env: { LOG_LEVEL: debug }
```

- `metadata.inherits` deep-merges every top-level section; lists are replaced, maps merge (the healthcheck above is
  inherited).
- `env` is injected into the running container (not `run.env`), resolved with secrets; the stack-level `env` merges in
  with the component value winning.
- Relative paths resolve against the component directory (`components/container/<component>` by default), and
  `build.dockerfile` against `build.context`. A JIT `source:` component uses its workdir.
- `atmos container push` pushes every `build.tags` entry (falling back to `image` without tags), in order, failing
  fast at the first registry error; log in first (`--identity` or `docker login`).
- Verbs: `build`, `push`, `pull`, `up`, `down`, `start`, `stop`, `restart`, `rm`, `run`, `exec`, `attach`, `logs`,
  `ps`, `list`. Without a TTY, a verb needs a component or a selector (`--all`, `--tags`, `--labels`); bulk runs try
  every component and fail at the end with a summary; teardown verbs run in reverse order. `run`, `exec` and `attach`
  stay single-component.

**Devcontainers** are named configurations in `atmos.yaml`:

```yaml
devcontainer:
  toolbox:
    settings: { runtime: podman }      # auto (default), docker or podman
    spec:
      - !include .devcontainer/devcontainer.json
      - { containerEnv: { STAGE: dev } }  # later entries win per key
```

- `spec` may be a list of maps merged in order. Unsupported devcontainer.json fields (`features`,
  `postCreateCommand`) are ignored. The merged spec needs `image` or `build` (`build.dockerfile`; `context` defaults to
  `.`). `name` defaults to the devcontainer key.
- Settings come only from `atmos.yaml`; there are no `ATMOS_DEVCONTAINER_*` overrides.
- Runtime: an explicit `settings.runtime` wins over `ATMOS_CONTAINER_RUNTIME` and fails if unavailable (no fallback);
  with `auto` or unset, the variable applies, then detection tries Docker first, then Podman.
- `atmos devcontainer exec <name> -- <cmd>` needs a running container. Default mode masks secrets; `--interactive`
  gives a TTY without masking; experimental `--pty` gives both (macOS and Linux only), and is also needed for masking
  in `attach` / `shell`. `remove` keeps the image and named volumes.

See [Container components](/stacks/components/container), [container usage](/cli/commands/container/usage),
[devcontainer](/cli/commands/devcontainer) and [Devcontainer configuration](/cli/configuration/devcontainer).

### 5.4 Local cloud emulators

```yaml
components:
  emulator:
    sandbox-aws:
      driver: floci/aws                # required; selects image and target
      region: "{{ .vars.region }}"     # templates render in emulator sections
      container:
        healthcheck: { disable: true } # opt out of the default readiness probe
```

- Settings are first-class sections beside `metadata` (`driver`, `cloud`, `region`, `project`, `services`,
  `ephemeral`, `container`); `cloud` is derived from the driver. `atmos list components` shows type `emulator`.
- Drivers include `floci/aws` (port 4566), `floci/gcp`, `floci/az`, `k3s` (6443), `openbao` (8200), `registry` (5000)
  and `mockoon/1password-connect`. The host port is auto-assigned unless pinned.
- A non-empty `container.ports` replaces the driver's port list, so include the API port; for `k3s`, `6443/tcp` must
  be present. Omitting `host` lets the runtime pick a port. Pin `container.image` by digest for reproducible CI.

**Consuming an emulator.**

| Target | How |
|---|---|
| `aws`, `gcp`, `azure`, `kubernetes` | An emulator identity (`kind: aws/emulator`, ...) with `emulator: <component name>` and no `via`; it injects the endpoint, test keys and region |
| `vault`, `registry`, `onepassword` | No identity: the stack-scoped `!emulator` function (`endpoint`, `url`, `host`, `port`, `env.<VAR>`), which resolves only while the emulator runs |
| A store in `atmos.yaml` | No stack context: pin `container.ports` (`host: 8200`) and point the store at a static address |

```yaml
# atmos.yaml
auth:
  identities:
    local-sandbox:
      kind: aws/emulator
      emulator: sandbox-aws
```

`atmos auth validate` rejects an emulator identity without `emulator`, with `via`, or of an unsupported kind such as
`vault/emulator`.

**Lifecycle.** `atmos emulator up` blocks until the container is healthy when a health check applies (Floci, the
registry and Mockoon ship one; OpenBao and k3s rely on init/unseal and the API wait). Every built-in driver defaults to
restart policy `unless-stopped`. State persists by default in a host directory
`$XDG_CACHE_HOME/atmos/emulator/atmos-<stack>-emulator-<component>`: `down` keeps it, `reset` deletes it (with a prompt
unless `--force` or `ATMOS_EMULATOR_RESET_FORCE=true`), and `up --ephemeral` starts a throwaway instance
(`ephemeral: false` is the default).

See [Emulator components](/stacks/components/emulator) and [emulator usage](/cli/commands/emulator/usage).

## 6. Atmos Pro (10%)

### 6.1 What Atmos Pro adds and how to configure it

Atmos Pro is a GitHub App installed on the organization that turns GitHub Actions into an ordered, drift-aware
deployment engine. Your workflows still run on your runners with your OIDC cloud roles; Atmos Pro never holds cloud
credentials. It receives what the CLI uploads (affected stacks, instance inventories, plan results), dispatches plan
and apply workflows in dependency order, and tracks statuses, approvals, locks and drift. Uploads are rejected for
repositories where the app is not installed.

**Authentication.** Atmos Pro issues no API keys. In GitHub Actions the CLI exchanges a GitHub OIDC token for a
short-lived Atmos Pro token, so the job needs `id-token: write`. The request URL and token come automatically from
`ACTIONS_ID_TOKEN_REQUEST_URL` / `ACTIONS_ID_TOKEN_REQUEST_TOKEN`. `settings.pro.token` / `ATMOS_PRO_TOKEN` is only for
integrations outside GitHub Actions that do their own exchange; when set it is used directly and the OIDC exchange is
skipped.

```yaml
# atmos.yaml
settings:
  pro:
    workspace_id: ws-7f3a          # the only required setting; not a secret
```

`ATMOS_PRO_WORKSPACE_ID` works too. `max_payload_bytes` and `exec.sync_timeout` are optional tuning.

**Workflow dispatch configuration** lives in stack `settings.pro`, usually in a mixin:

```yaml
settings:
  pro:
    enabled: true
    pull_request:
      synchronize:                  # also opened and reopened
        workflows:
          plan.yml:
            inputs:
              component: "{{ .atmos_component }}"
              stack: "{{ .atmos_stack }}"
              runner: !labels runner ubuntu-latest
      merged:
        workflows:
          apply.yml:
            inputs:
              component: "{{ .atmos_component }}"
              stack: "{{ .atmos_stack }}"
```

- Atmos renders templates and YAML functions in `settings.pro` while processing the stack, before upload; GitHub
  evaluates its own `${{ inputs.* }}` later. `{{ .atmos_component }}` is the instance name; `{{ .component }}` is the
  `metadata.component` implementation several instances can share.
- `{{ .metadata.labels.runner }}` fails when the label is missing (before dispatch); `!labels runner ubuntu-latest`
  falls back. The runner label must match an existing runner; Atmos Pro does not create runners.
- `pull_request.merged` is synthesized from a closed PR with `merged: true` and is where apply belongs (also for PRs
  merged by a merge queue). `release.released` fires for stable releases and promoted pre-releases only.
- `merge_group` is a sibling of `pull_request`, `release` and `drift_detection`; `checks_requested` is its only
  activity. Without `merge_group.checks_requested.workflows`, Atmos Pro falls back to
  `pull_request.synchronize.workflows` for the queue commit. Apply still runs from `pull_request.merged`. Workflow
  file names mean nothing to Atmos Pro.

**Execution metadata** (time, CPU, memory) is uploaded automatically when Atmos detects a recognized CI environment
and Atmos Pro credentials are configured; there is no switch. A few commands wait for delivery
(`settings.pro.exec.sync_timeout`, default `10s`, values below are raised to 10s); a failure only warns.

See [Atmos Pro](/pro) and [Pro settings](/cli/configuration/settings/pro).

### 6.2 `atmos pro commit`, `lock` and `unlock`

**Locks.**

```shell
atmos pro lock --component edge-vpc --stack plat-ue2-prod --ttl 1800 --message "release 42"
atmos pro unlock -c edge-vpc -s plat-ue2-prod
```

- No positional arguments: `--component` / `-c` and `--stack` / `-s` are both required. `lock` also takes `--ttl` /
  `-t` (seconds, default **30**) and `--message` / `-m` (default "Locked by Atmos"). Pass a TTL that covers a long
  apply and unlock when done.
- The key is `<owner>/<repo>/<stack>/<component>`, with owner and repo read from the local Git remote: one component
  instance in one stack of one repository. The command must run in a checkout.

**`atmos pro commit`** solves a GitHub rule: commits pushed with `GITHUB_TOKEN` do not trigger new workflow runs, so
an autofix job cannot trigger validation of its own fix. `atmos pro commit` sends the staged changes to Atmos Pro,
which creates the commit through its GitHub App, so CI runs normally. The job needs only `contents: read` and
`id-token: write`.

```yaml
- run: terraform fmt -recursive components/
- run: atmos pro commit --message "Apply terraform fmt" --all   # --all stages everything, like git add -A
```

- `--message` / `-m` is required (500 characters max); `--comment` (2000 max) posts a PR comment with the commit.
  `--add <pattern>` or `--all` / `-A` stage files first; otherwise the already staged changes are sent.
- The target is the PR head branch from `GITHUB_HEAD_REF`, which exists only on `pull_request` events; elsewhere the
  command fails. It also fails early without the OIDC variables or a workspace ID.
- Loop prevention is built in: when the actor is `atmos-pro[bot]`, it exits successfully without committing. An
  `if: github.actor != 'atmos-pro[bot]'` guard only saves the job run.
- Skipped with a warning: paths under `.github/` (workflow injection), files over 2 MiB, absolute paths, `..`,
  symlinks and submodules. Deletions are sent, a rename counts as one change toward the 200-file limit, and the command
  works from any directory of the repository.

See [pro usage](/cli/commands/pro/usage), [pro commit](/cli/commands/pro/commit), [pro lock](/cli/commands/pro/lock)
and [pro unlock](/cli/commands/pro/unlock).

### 6.3 Deployments, drift and approvals

**The four workflows** (each needs `id-token: write`):

| Workflow | Runs | Trigger |
|---|---|---|
| Affected Stacks | `atmos describe affected --upload` (checkout with `fetch-depth: 0`) | Pull requests and merges |
| Upload Instances | `atmos list instances --upload` | Merges to the default branch and a daily schedule |
| Plan | `atmos terraform plan` per affected component | Dispatched by Atmos Pro |
| Apply | `atmos terraform deploy` per approved component | Dispatched by Atmos Pro |

Atmos Pro never reads your stack manifests: it dispatches from the event configuration the CLI last uploaded. A change
to `settings.pro` (a new workflow input) reaches Atmos Pro only with the next upload, which is why Upload Instances
runs on merges and on a schedule. Repository identity (URL, owner, name) comes from the local Git checkout.

**Instance inventory.** `atmos list instances --upload` sends every non-abstract instance, disabled ones included,
each with its component, stack, type and only the `settings.pro` subtree (no `vars` or `env`). Before upload Atmos
collapses `metadata.enabled` over `settings.pro.enabled` over `settings.pro.drift_detection.enabled`: an outer disable
wins, an instance with no `pro` block is uploaded as disabled, and `drift_detection.enabled` defaults to `false`.

- The upload is always unfiltered: `--tags`, `--labels` and `--include-dependencies` are rejected with `--upload`.
- For stacks that read Terraform state, `--skip terraform.state --skip terraform.output` avoids backend reads while
  `!labels` and `!template` still run. `--process-functions=false` would leave every function unevaluated and
  `--process-templates=false` would leave `{{ .atmos_component }}` unrendered.
- Payloads above `settings.pro.max_payload_bytes` (default 3 MiB) are split into batches with `batch_id`,
  `batch_index`, `batch_total`. On HTTP 413 Atmos restarts the **whole** upload with a halved budget, at most three
  times (never below 64 KiB). One component too large on its own fails with a hint.

**Drift.** Drift results come from plans run with `--upload-status`:

```shell
atmos terraform plan edge-vpc -s plat-ue2-prod --upload-status
```

Atmos adds `-detailed-exitcode` and uploads the exit code with the stack, component, Git SHA and `ATMOS_PRO_RUN_ID`.
Status upload applies to `plan` and `apply` only, and only when the component sets `settings.pro.enabled: true`
explicitly (otherwise it warns and skips). An upload failure is a warning and never changes the Terraform result.

**Approvals.** Combine Atmos Pro with GitHub environments to require verified Atmos Pro dispatches and independent
human approval before the Apply workflow runs. The GitHub rules from 2.5 still apply: environments gate jobs, they do
not order deployments.

See [Atmos Pro](/pro), [list instances](/cli/commands/list/list-instances) and
[Deployment approvals](/integrations/github-actions/deployment-approvals).

## Key Concepts Cheat Sheet

### Change detection

| Concept | Remember |
|---|---|
| `--base` value | 7 to 40 hex characters is a SHA; otherwise a ref |
| Base precedence | `--base`, `--ref`/`--sha`, CI detection (needs `ci.enabled`), `refs/remotes/origin/HEAD` |
| Default mode | Base must exist in local `.git`; `origin/main` works without a local `main` |
| `--base main` | Tip of `main`, not the fork point |
| Uncommitted changes | Stack config counts; file reasons need a commit |
| `affected` / `affected_all` | First reason / every reason, one entry per component |
| Matrix | 4 fields, no deletion marker, ignores `--query` |
| `--output-file` | Matrix only; `--file` for JSON/YAML |
| Local modules | Under the components base path, no `version`: `component.module` |
| Dependency paths | Globs, recursive folders, relative to where `atmos` runs |
| Disabled component | No `deleted` record; left out |
| `list affected` | `--ref`/`--sha`, no CI detection, no matrix, `ATMOS_COMPONENT_TAGS` |
| `describe dependents` | Direct only |
| `destroy --affected` | Existing Terraform components only, reverse order |

### CI

| Concept | Remember |
|---|---|
| `ci.enabled` | Default `false`; required for every write |
| On by default | Summary, outputs, annotations, groups (`auto`) |
| Opt-in | Checks, comments, planfile storage |
| Comments | Plan only, reuse the summary, one per component and stack |
| Statuses | `statuses: write`; per-operation only when count > 0; failures warn |
| Output names | `has_changes`, `has_errors`, `exit_code`, `resources_to_*`, `output_<name>` after apply |
| Aggregate `exit_code` | 1 failure, 2 changes, 0 none |
| Group markers | stdout; `ci.groups.mode: off` before piping |
| Templates base path | Relative to Atmos `base_path`; deploy uses apply template |
| Store selection | `--store`, `default`, `priority`, env detection, local |
| Verify | Deploy only; `--verify-plan` needs storage; `--verify-plan=false` skips all |
| CI cache | `enabled` plus `auto`; auth caches always excluded; write-once keys |
| Image | `ghcr.io/cloudposse/atmos:<version>`, no `latest` |
| Gitea | `ATMOS_CI_GITEA_TOKEN`, no OIDC, no environments, fresh plan on merge |

### Commands

| Task | Command |
|---|---|
| Affected matrix to step outputs | `atmos describe affected --format=matrix --output-file "$GITHUB_OUTPUT"` |
| Only the branch's own changes | `atmos describe affected --base "$(git merge-base origin/main HEAD)"` |
| Affected table with dependents | `atmos list affected --include-dependents` |
| Transitive dependents | `atmos list dependencies cluster -s dev --direction reverse` |
| Deploy-all matrix | `atmos list instances --format=matrix --stack 'prod-*'` |
| Lint workflows to SARIF | `atmos validate ci --format=sarif` |
| Lint Gitea workflows | `atmos validate ci --workflow-path .gitea/workflows` |
| Cache key for actions/cache | `atmos ci cache paths --format=github` |
| Resume a workflow | `atmos workflow ship -f release --from-step step3` |
| Hidden custom commands | `atmos ops --help=hidden` |
| Skip one hook | `atmos terraform plan edge-vpc -s prod --skip-hooks=scan` |
| Refresh a frozen lockfile | `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=false atmos toolchain lock` |
| Lock for 30 minutes | `atmos pro lock -c edge-vpc -s prod --ttl 1800` |
| Drift status | `atmos terraform plan edge-vpc -s prod --upload-status` |

### Automation and environments

| Concept | Remember |
|---|---|
| Default step type | Workflows `atmos`; custom commands `shell` |
| Unnamed steps | `step<N>` by position in the whole list |
| `--identity` in workflows | Default only; step identity wins (`--stack` is the opposite) |
| Workflow env order | System, global, workflow, `type: env`, step, identity |
| `when` vs `continue` | Before (run status) vs after (own outcome) |
| `retry` | Non-empty without `max_attempts` is unlimited; `timeout` covers all attempts |
| Argument `required` | Omitted with no default means required |
| Script exit codes | Usage errors 2, `fail()` 1 |
| Hook kinds | `command`, `store`, `git`, `infracost`, `trivy`, `checkov`, `kics`, `tflint`, `tfmigrate`, `step`, `steps` |
| Remove an inherited hook | `!unset` (`events: []` matches everything) |
| Init hooks | Explicit `atmos terraform init` only |
| `on_failure` | Hook failure (`warn` default; `git` is `fail`) |
| Install policy | `auto` default; `declared` before edition 2026-10-09 |
| Registries | `atmos-builtin` 100; `aqua-public` 10 only when none configured |
| Git hooks | One form per hook; later source replaces; refuses `core.hooksPath` |
| Emulator identity | `emulator:` required, no `via`; aws, gcp, azure, kubernetes |
| Pro auth | OIDC with `id-token: write`; `workspace_id` only required |
| `pro lock` TTL | 30 seconds by default |
