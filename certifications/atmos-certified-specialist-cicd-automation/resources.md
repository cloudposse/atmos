# Resources

Study links for the Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001), organized by exam domain in the
same order as the exam guide. Each domain lists the atmos.tools docs pages first, then runnable examples from the Atmos
repository, then the GitHub sources behind the behavior. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It
assumes the Associate material, so the links here go deeper: change detection, native CI reporting, planfile storage,
the CI cache, workflow and step semantics, hooks, the toolchain, reproducible environments and Atmos Pro. When a docs
page and your own `atmos` run disagree, trust the run and check the source. A few CI pages still list output variable
names that Atmos does not write (such as `has_additions`); the output configuration page and the Terraform CI plugin
source show the real set.

## General

Refresh the Associate material first, then use the CI, workflow and hook references as the backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Atmos Certified Specialist - Security & Identity resources](/certifications/atmos-certified-specialist-security-identity/resources) -
  optional background on CI authentication, policies and secrets that pipelines depend on.
- [Atmos Certified Architect - Professional resources](/certifications/atmos-certified-architect-professional/resources) -
  optional background on stack organization and platform design at scale.
- [Native CI](/ci) - what Atmos writes in CI, the quick start and how components are kept out of CI.
- [Workflows](/workflows) - the workflow model: files, steps, dependencies and containers.
- [Steps](/steps) - the step library shared by workflows, custom commands and hooks.
- [Hooks](/stacks/hooks) - lifecycle events, hook kinds, conditions and skipping.
- [toolchain](/cli/commands/toolchain/usage) - the tool manager behind workflows, hooks and CI images.
- [Atmos Pro](/pro) - what Atmos Pro adds to GitHub Actions and the workflows it needs.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.
- [Environment variables](/cli/environment-variables) - every `ATMOS_*` variable, including the CI, toolchain, hook
  and Atmos Pro ones.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - condensed, task-focused references for each Atmos subsystem.
- [atmos-ci skill](/ai/skills/atmos-ci) - a condensed reference for native CI, matrices, planfiles and approvals.

## 1. Change detection

### Docs

- [describe affected](/cli/commands/describe/affected) - base selection, checkout modes, output fields, reasons,
  deletions, formats and `--upload`.
- [CI auto-detection](/cli/commands/describe/affected#ci-auto-detection) - how the base is resolved for each GitHub
  Actions event.
- [list affected](/cli/commands/list/affected) - the table view of change detection, its columns, formats and
  dependent rows.
- [Dependencies](/stacks/dependencies) - the `dependencies` section: `tools`, `components`, `files` and `folders`.
- [Component dependencies](/stacks/dependencies/components) - `dependencies.components` entries, cross-stack and
  optional dependencies, file and folder watching.
- [describe configuration](/cli/configuration/describe) - `describe.affected.sections` and the other describe
  settings.
- [describe dependents](/cli/commands/describe/dependents) - the direct dependents of a component.
- [list dependencies](/cli/commands/list/dependencies) - dependency trees in both directions, scope and selectors.
- [terraform usage](/cli/commands/terraform/usage) - multi-component flags: `--all`, `--affected`,
  `--include-dependencies`, `--max-concurrency`.
- [terraform destroy](/cli/commands/terraform/destroy) - reverse dependency order and what `--affected` destroys.

### Examples

- [stack-lifecycle](/examples/stack-lifecycle) - a Terraform, Helm and Kubernetes dependency chain declared with
  `dependencies.components`.
- [task-runner-dependencies](/examples/task-runner-dependencies) - the dependency graph that orders workflow and
  custom command dependencies.

### GitHub sources

- [internal/exec/describe_affected.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected.go) -
  flags, base precedence, matrix output and the Atmos Pro upload.
- [internal/exec/describe_affected_components.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected_components.go) -
  affected reasons and the ordered list of compared sections.
- [internal/exec/describe_affected_deleted.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected_deleted.go) -
  deleted component and deleted stack detection.
- [internal/exec/describe_affected_utils_optimized.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected_utils_optimized.go) -
  component folder, local module and file and folder dependency matching.
- [pkg/ci/base.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/base.go) - SHA versus ref detection for
  `--base`.
- [pkg/ci/providers/github/base.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/providers/github/base.go) -
  the base resolved for each GitHub Actions event.
- [pkg/git/worktree.go](https://github.com/cloudposse/atmos/blob/main/pkg/git/worktree.go) - the temporary worktree
  for the base commit.
- [pkg/list/list_affected.go](https://github.com/cloudposse/atmos/blob/main/pkg/list/list_affected.go) -
  `atmos list affected`: base flags, rows and empty results.
- [pkg/matrix/matrix.go](https://github.com/cloudposse/atmos/blob/main/pkg/matrix/matrix.go) - matrix entries and the
  `matrix=` / `count=` output.
- [internal/exec/describe_dependents.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_dependents.go) -
  `atmos describe dependents`.
- [pkg/list/dependencies](https://github.com/cloudposse/atmos/tree/main/pkg/list/dependencies) - `atmos list
  dependencies` trees and structured output.
- [pkg/scheduler](https://github.com/cloudposse/atmos/tree/main/pkg/scheduler) - dependency-ordered and concurrent
  multi-component runs.
- [pkg/component/terraform/affected.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/terraform/affected.go) -
  which affected entries `terraform --affected` keeps.

## 2. CI integration

### Docs

- [Native CI](/ci) - coverage by component type, the quick start and keeping privileged components out of CI.
- [CI configuration](/cli/configuration/ci) - `ci.enabled`, CI detection, providers, the generic provider and the
  fork posting gate.
- [ci](/cli/commands/ci) - the `atmos ci` command family.
- [ci context](/cli/commands/ci/context) - the CI snapshot policies see.
- [ci status](/cli/commands/ci/status) - checks and pull requests for the current branch.
- [ci validate](/cli/commands/ci/validate) - actionlint checks, `--exclude`, `--workflow-path`, `--affected` and
  SARIF.
- [Job summaries](/ci/job-summaries) - per-type summaries, aggregate summaries and template overrides.
- [summary](/cli/configuration/ci/summary) - `ci.summary` settings.
- [comments](/cli/configuration/ci/comments) - PR comments, behaviors and permissions.
- [checks](/cli/configuration/ci/checks) - commit statuses, per-operation statuses and permissions.
- [groups](/cli/configuration/ci/groups) - log group modes and where markers are written.
- [output](/cli/configuration/ci/output) - output variables, the allow-list and aggregate outputs.
- [templates](/cli/configuration/ci/templates) - template base path, lookup order and strict types.
- [Planfile storage](/ci/planfile-storage) - stores, selection order, store identities, runtime credentials and plan
  resolution across PRs and merge queues.
- [Terraform planfiles](/components/terraform/planfiles) - `verify` and `required` and how they interact.
- [CI cache configuration](/cli/configuration/ci/cache) - `ci.cache` keys, exclusions, write-once keys and GitHub
  wirings.
- [ci cache](/cli/commands/ci/cache) - the cache lifecycle and its subcommands.
- [ci cache paths](/cli/commands/ci/cache/paths) - key, paths and restore-keys for a native cache action.
- [ci cache save](/cli/commands/ci/cache/save) - saving inside a runner.
- [ci cache restore](/cli/commands/ci/cache/restore) - restoring inside a runner.
- [ci cache list](/cli/commands/ci/cache/list) - listing entries through the REST API.
- [ci cache delete](/cli/commands/ci/cache/delete) - deleting one entry by exact key.
- [GitHub Actions](/integrations/github-actions) - the container image and the recommended workflows.
- [Setup Atmos](/integrations/github-actions/setup-atmos) - the Atmos container versus the setup action.
- [Plan on pull request](/integrations/github-actions/plan-on-pull-request) - the plan workflow and its permissions.
- [Apply on merge](/integrations/github-actions/apply-on-merge) - `atmos terraform deploy` after merge and stored plan
  lookup.
- [Deploy affected](/integrations/github-actions/deploy-affected) - fan out with `describe affected --format=matrix`.
- [Deploy all](/integrations/github-actions/deploy-all) - fan out with `list instances --format=matrix`.
- [Deployment approvals](/integrations/github-actions/deployment-approvals) - GitHub environments, concurrency
  groups, interrupted applies and deployment order.
- [Authentication](/integrations/github-actions/authentication) - permissions per feature and OIDC without a login
  step.
- [Validate workflows](/integrations/github-actions/validate-workflows) - `atmos validate ci` in a workflow.
- [list instances](/cli/commands/list/list-instances) - matrix output, selectors it rejects and `--upload`.
- [terraform deploy](/cli/commands/terraform/deploy) - plan and apply in one command, with plan verification.
- [Gitea Actions](/integrations/gitea-actions) - provider detection, capabilities and limits.
- [Gitea setup](/integrations/gitea-actions/setup) - token, secret name, scopes and API URL.
- [Gitea plan on pull request](/integrations/gitea-actions/plan-on-pull-request) - statuses and comments on Gitea.
- [Gitea apply on merge](/integrations/gitea-actions/apply-on-merge) - why the merged commit is planned fresh.
- [Gitea validate workflows](/integrations/gitea-actions/validate-workflows) - linting `.gitea/workflows`.
- [Migrate legacy actions](/ci/migrate-legacy-actions) - mapping each legacy action to a native command and the
  migration order.

### Examples

- [gitea-actions](/examples/gitea-actions) - the recommended CI workflows on a local Gitea server, with no GitHub
  account or cloud credentials.
- [planfile-store-identity](/examples/planfile-store-identity) - a planfile store that authenticates with its own
  identity.
- [terraform-tests](/examples/terraform-tests) - `ci.enabled` with summaries and outputs for Terraform tests.
- [container-step](/examples/container-step) - native CI summaries for container builds and pushes.

### GitHub sources

- [pkg/ci](https://github.com/cloudposse/atmos/tree/main/pkg/ci) - CI detection, providers, the executor and storage.
- [pkg/ci/mode.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/mode.go) - `ci.enabled` and the per-feature
  defaults.
- [pkg/ci/executor.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/executor.go) - handler execution, the
  generic provider and planfile store detection.
- [pkg/ci/plugins/terraform](https://github.com/cloudposse/atmos/tree/main/pkg/ci/plugins/terraform) - Terraform
  summaries, output variables, statuses and planfile handling.
- [pkg/ci/plugins/terraform/comments.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/plugins/terraform/comments.go) -
  comment markers and behaviors.
- [pkg/ci/plugins/terraform/templates](https://github.com/cloudposse/atmos/tree/main/pkg/ci/plugins/terraform/templates) -
  the built-in plan, apply, destroy and test templates.
- [pkg/ci/templates/loader.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/templates/loader.go) - template
  base path and lookup order.
- [pkg/ci/loggroup.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/loggroup.go) - log group modes.
- [pkg/ci/planfile_store.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/planfile_store.go) - planfile store
  selection.
- [pkg/ci/plugins/terraform/planfile](https://github.com/cloudposse/atmos/tree/main/pkg/ci/plugins/terraform/planfile) -
  plan verification and the stored-plan layout.
- [pkg/ci/artifact](https://github.com/cloudposse/atmos/tree/main/pkg/ci/artifact) - the GitHub Artifacts, S3 and local
  backends.
- [pkg/ci/cache](https://github.com/cloudposse/atmos/tree/main/pkg/ci/cache) - cache configuration, keys and
  exclusions.
- [pkg/ci/validate/githubactions/actionlint.go](https://github.com/cloudposse/atmos/blob/main/pkg/ci/validate/githubactions/actionlint.go) -
  workflow discovery and the actionlint options.
- [pkg/ci/providers/github](https://github.com/cloudposse/atmos/tree/main/pkg/ci/providers/github) and
  [pkg/ci/providers/gitea](https://github.com/cloudposse/atmos/tree/main/pkg/ci/providers/gitea) - the two native CI
  providers.
- [cmd/ci](https://github.com/cloudposse/atmos/tree/main/cmd/ci) - the `atmos ci` subcommands.
- [actions/github-runtime/action.yml](https://github.com/cloudposse/atmos/blob/main/actions/github-runtime/action.yml) -
  the action that exposes runtime credentials to `run:` steps.
- [actions/cache/action.yml](https://github.com/cloudposse/atmos/blob/main/actions/cache/action.yml) - the composite
  cache action.
- [pkg/list/list_instances.go](https://github.com/cloudposse/atmos/blob/main/pkg/list/list_instances.go) - the
  instance matrix and the Atmos Pro inventory upload.

## 3. Workflows, steps and custom commands

### Docs

- [workflow](/workflows/workflow) - the fields of one workflow definition.
- [Workflow dependencies](/workflows/dependencies) - tools, named workflow and command dependencies, and failure
  modes.
- [Workflow env](/workflows/env) - workflow-level environment variables.
- [Workflow stack](/workflows/stack) - stack precedence across command, workflow, step and flag.
- [Workflow container](/workflows/container) - the shared sandbox and step-level overrides.
- [Workflow output](/workflows/output) - output modes for workflow steps.
- [Workflow working directory](/workflows/working-directory) - workflow-level working directories.
- [atmos workflow](/cli/commands/workflow) - running workflows, `--from-step`, `--dry-run`, selectors and
  `--identity`.
- [Workflows configuration](/cli/configuration/workflows) - `workflows.base_path` and the environment order.
- [Step types](/steps/type) - every step type.
- [retry](/steps/retry) - retry policies, defaults and timeouts.
- [continue](/steps/continue) - forgiving a step's own failure.
- [preconditions](/steps/preconditions) - skipping a step when tools are already present.
- [outputs](/steps/outputs) - step values and declared outputs.
- [working directory](/steps/working-directory) - how step working directories resolve.
- [identity](/steps/identity) - step identities and the command-line default.
- [tty](/steps/tty) and [interactive](/steps/interactive) - terminals and keystrokes for command steps.
- [env step](/steps/type/env) - passing values to later steps.
- [parallel step](/steps/type/parallel) - concurrent children, `needs` and failure modes.
- [exec step](/steps/type/exec) - replacing the Atmos process.
- [script step](/steps/type/script) - Starlark steps, template rendering and the script context.
- [test step](/steps/type/test) - grouped checks and their failure policy.
- [Custom commands](/cli/configuration/commands) - the custom command fields, aliases and internal commands.
- [arguments](/cli/configuration/commands/arguments) - positional arguments, required and defaults.
- [flags](/cli/configuration/commands/flags) - flag types, defaults and validation.
- [component](/cli/configuration/commands/component) - custom component types and their `env`.
- [identity](/cli/configuration/commands/identity) - command identities and the automatic `--identity` flag.
- [steps](/cli/configuration/commands/steps) - custom command steps, conditions, TTY and exec.
- [dependencies](/cli/configuration/commands/dependencies) - command and workflow dependencies of a custom command.
- [working directory](/cli/configuration/commands/working-directory) - command and step working directories.
- [Scripting](/scripting) - the Atmos Automation Language and where it runs.
- [Language](/scripting/language) - the script context, inputs and process boundaries.
- [Standalone CLI apps](/scripting/standalone-cli-apps) - `cli.command`, flags, exit codes and global flags.
- [Testing](/scripting/testing) - test steps for automation.
- [Scripting workflows](/scripting/workflows) - script steps in workflows, containers and dry runs.
- [Scripting custom commands](/scripting/custom-commands) - script steps in custom commands.
- [Automation functions](/functions/automation) - the function reference for scripts.
- [cli.flag](/functions/automation/cli.flag) - flag types, choices, environment bindings and required flags.

### Examples

- [demo-workflows](/examples/demo-workflows) - run several Atmos commands in sequence with one command.
- [workflow-retries](/examples/workflow-retries) - retry policies on workflow steps.
- [parallel-steps](/examples/parallel-steps) - `parallel` and `matrix` steps with `needs` and failure behavior.
- [interactive-workflows](/examples/interactive-workflows) - prompts that also run unattended.
- [container-sandbox](/examples/container-sandbox) - a whole workflow inside one container sandbox.
- [background-steps](/examples/background-steps) - a background container service used by later steps.
- [task-runner-dependencies](/examples/task-runner-dependencies) - dependency DAGs, deduplication and failure modes.
- [custom-commands](/examples/custom-commands) - custom commands in `atmos.yaml`.
- [custom-components](/examples/custom-components) - custom component types defined by custom commands.
- [starlark-commands](/examples/starlark-commands) - a custom subcommand written in Starlark.
- [starlark-script](/examples/starlark-script) - a standalone CLI app built with `cli.command`.
- [tests](/examples/tests) - test steps in custom commands.
- [http-webhooks](/examples/http-webhooks) - the `http` step type.

### GitHub sources

- [pkg/workflow](https://github.com/cloudposse/atmos/tree/main/pkg/workflow) - step names, containers and the test
  runner.
- [internal/exec/workflow.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/workflow.go) and
  [internal/exec/workflow_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/workflow_utils.go) -
  running workflows, resume hints, environment order and identities.
- [pkg/taskgraph](https://github.com/cloudposse/atmos/tree/main/pkg/taskgraph) - dependency graphs, deduplication
  and failure modes.
- [pkg/retry](https://github.com/cloudposse/atmos/tree/main/pkg/retry) - retry policy parsing and defaults.
- [pkg/condition/evaluate.go](https://github.com/cloudposse/atmos/blob/main/pkg/condition/evaluate.go) - `when`
  predicates and the implicit success rule.
- [pkg/schema/task_validate.go](https://github.com/cloudposse/atmos/blob/main/pkg/schema/task_validate.go) - step
  validation, including `parallel` children.
- [pkg/customcommand](https://github.com/cloudposse/atmos/tree/main/pkg/customcommand) - custom command arguments and
  flags.
- [pkg/config/command_arguments.go](https://github.com/cloudposse/atmos/blob/main/pkg/config/command_arguments.go) -
  the default for `required` on arguments.
- [cmd/cmd_utils.go](https://github.com/cloudposse/atmos/blob/main/cmd/cmd_utils.go) - custom command execution,
  steps, identities and working directories.
- [pkg/script/starlark](https://github.com/cloudposse/atmos/tree/main/pkg/script/starlark) - the Starlark interpreter
  and its standard library, including `cli`.
- [atmos-workflows skill](/ai/skills/atmos-workflows) - condensed reference for workflows.
- [atmos-steps skill](/ai/skills/atmos-steps) - condensed reference for step types and options.
- [atmos-custom-commands skill](/ai/skills/atmos-custom-commands) - condensed reference for custom commands.
- [atmos-starlark skill](/ai/skills/atmos-starlark) - condensed reference for the Automation Language.
- [atmos-tests skill](/ai/skills/atmos-tests) - condensed reference for test steps.

## 4. Hooks and lifecycle

### Docs

- [Hooks](/stacks/hooks) - events, validation, kinds, merging, step hooks, tools and skipping hooks.
- [Reacting to success or failure](/stacks/hooks#reacting-to-success-or-failure) - `when` predicates and outcome
  variables.
- [Lifecycle hooks](/scripting/lifecycle-hooks) - Starlark hooks, the hook context, exit code 2 and recursion.
- [!unset](/functions/yaml/unset) - removing an inherited hook or other key.
- [Edition](/cli/configuration/edition) - pinning an edition and the transitions it controls.

### Examples

- [starlark-hooks](/examples/starlark-hooks) - an ownership check written as a Starlark lifecycle hook.
- [hooks-custom-command](/examples/hooks-custom-command) - a `kind: command` hook running a custom script.
- [hooks-tflint](/examples/hooks-tflint) - the `tflint` hook kind.
- [hooks-trivy](/examples/hooks-trivy) - a scanner hook that summarizes SARIF findings.
- [hooks-infracost](/examples/hooks-infracost) - cost estimates after a plan.
- [hooks-tfmigrate](/examples/hooks-tfmigrate) - state migrations as a hook.

### GitHub sources

- [pkg/hooks](https://github.com/cloudposse/atmos/tree/main/pkg/hooks) - hook selection, preflight, skipping and
  execution.
- [pkg/hooks/events/builtins.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/events/builtins.go) - the
  registered lifecycle events and aliases.
- [pkg/hooks/event_validation.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/event_validation.go) -
  event validation and the edition switch.
- [pkg/hooks/kind.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/kind.go) - kind defaults and how
  fields override them.
- [pkg/hooks/kinds](https://github.com/cloudposse/atmos/tree/main/pkg/hooks/kinds) - the built-in hook kinds.
- [pkg/hooks/recursion.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/recursion.go) - the hook depth
  limit.
- [pkg/hooks/script_context.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/script_context.go) - the
  context a hook script receives.
- [atmos-hooks skill](/ai/skills/atmos-hooks) - condensed reference for hooks.

## 5. Toolchain, Git and reproducible environments

### Docs

- [toolchain](/cli/commands/toolchain/usage) - the `atmos toolchain` command family.
- [Toolchain configuration](/cli/configuration/toolchain) - paths, lockfile, frozen mode and the install policy.
- [registries](/cli/configuration/toolchain/registries) - registry types, priorities and the built-in registry.
- [aliases](/cli/configuration/toolchain/aliases) - alias resolution and precedence.
- [verification](/cli/configuration/toolchain/verification) - checksum and signature policies and verifier CLIs.
- [toolchain install](/cli/commands/toolchain/install) - installing tools and recording versions.
- [toolchain exec](/cli/commands/toolchain/exec) - running a pinned tool version.
- [toolchain lock](/cli/commands/toolchain/lock) - filling and refreshing the lockfile.
- [Dependencies](/stacks/dependencies) - `dependencies.tools` scopes and their merge.
- [Git configuration](/cli/configuration/git) - repositories, auth, commits, pushes, workdirs and local Git hooks.
- [git usage](/cli/commands/git/usage) - the `atmos git` command family.
- [git clone](/cli/commands/git/clone) - clone destinations and reconcile behavior.
- [git commit](/cli/commands/git/commit) - staging, signing and authors.
- [git push](/cli/commands/git/push) - retries and repository policies.
- [git hooks](/cli/commands/git/hooks) - installing and running local Git hooks.
- [git hooks install](/cli/commands/git/hooks/install) - shims, `core.hooksPath` and the pre-commit framework.
- [Container components](/stacks/components/container) - `image`, `build`, `run` and `env` sections.
- [container usage](/cli/commands/container/usage) - paths, pushes, selectors and bulk runs.
- [devcontainer](/cli/commands/devcontainer) - the devcontainer commands and runtimes.
- [devcontainer exec](/cli/commands/devcontainer/exec) - output modes and masking.
- [Devcontainer configuration](/cli/configuration/devcontainer) - named configurations, `spec` and settings.
- [Emulator components](/stacks/components/emulator) - drivers, identities, `!emulator`, health checks and
  persistence.
- [emulator usage](/cli/commands/emulator/usage) - the `atmos emulator` commands.
- [emulator up](/cli/commands/emulator/up) - starting an emulator, readiness and `--ephemeral`.
- [emulator reset](/cli/commands/emulator/reset) - deleting persisted state.

### Examples

- [toolchain](/examples/toolchain) - registries, aliases and toolchain tools in custom commands and workflows.
- [gitops](/examples/gitops) - `atmos git` commands against a deployment repository.
- [local-gitops](/examples/local-gitops) - a full GitOps loop on a laptop.
- [container-component](/examples/container-component) - stack-scoped persistent containers.
- [container-step](/examples/container-step) - building, pushing and running containers from steps.
- [devcontainer](/examples/devcontainer) - a devcontainer configured in `atmos.yaml`.
- [devcontainer-build](/examples/devcontainer-build) - a devcontainer built from a custom Dockerfile.
- [emulator-aws](/examples/emulator-aws) - a Terraform component against a local AWS sandbox.
- [emulator-k8s](/examples/emulator-k8s) - a Helm release on a local Kubernetes sandbox.

### GitHub sources

- [pkg/toolchain](https://github.com/cloudposse/atmos/tree/main/pkg/toolchain) - installs, execution, locking and
  frozen mode.
- [pkg/toolchain/registry](https://github.com/cloudposse/atmos/tree/main/pkg/toolchain/registry) - registry loading
  and priorities.
- [pkg/toolchain/verification](https://github.com/cloudposse/atmos/tree/main/pkg/toolchain/verification) -
  verification policies.
- [pkg/toolchain/installer](https://github.com/cloudposse/atmos/tree/main/pkg/toolchain/installer) - downloads,
  checksums and lockfile updates.
- [pkg/dependencies](https://github.com/cloudposse/atmos/tree/main/pkg/dependencies) - `dependencies.tools` and
  `.tool-versions` resolution.
- [cmd/toolchain](https://github.com/cloudposse/atmos/tree/main/cmd/toolchain) - the toolchain subcommands.
- [pkg/git](https://github.com/cloudposse/atmos/tree/main/pkg/git) - the Git service, worktrees and providers.
- [pkg/git/hooks](https://github.com/cloudposse/atmos/tree/main/pkg/git/hooks) - local Git hook installation and
  execution.
- [cmd/git](https://github.com/cloudposse/atmos/tree/main/cmd/git) - the `atmos git` subcommands.
- [pkg/container](https://github.com/cloudposse/atmos/tree/main/pkg/container) - runtimes and container operations.
- [pkg/devcontainer](https://github.com/cloudposse/atmos/tree/main/pkg/devcontainer) - devcontainer configuration
  loading and lifecycle.
- [pkg/emulator](https://github.com/cloudposse/atmos/tree/main/pkg/emulator) - drivers, specs and persistence.
- [pkg/auth/identities/emulator](https://github.com/cloudposse/atmos/tree/main/pkg/auth/identities/emulator) -
  emulator identities.
- [atmos-toolchain skill](/ai/skills/atmos-toolchain) - condensed reference for the toolchain.
- [atmos-git skill](/ai/skills/atmos-git) - condensed reference for `atmos git` and Git hooks.
- [atmos-container skill](/ai/skills/atmos-container) - condensed reference for container components.
- [atmos-devcontainer skill](/ai/skills/atmos-devcontainer) - condensed reference for devcontainers.
- [atmos-emulator skill](/ai/skills/atmos-emulator) - condensed reference for emulators.

## 6. Atmos Pro

### Docs

- [Atmos Pro](/pro) - the GitHub App, the four workflows, approvals, locking and drift detection.
- [Pro settings](/cli/configuration/settings/pro) - `workspace_id`, authentication, event activities, workflow
  inputs, merge queues, drift detection and uploads.
- [pro usage](/cli/commands/pro/usage) - the `atmos pro` command family.
- [pro commit](/cli/commands/pro/commit) - server-side commits, loop prevention and skipped files.
- [pro lock](/cli/commands/pro/lock) - locking a component in a stack.
- [pro unlock](/cli/commands/pro/unlock) - releasing a lock.
- [list instances](/cli/commands/list/list-instances) - the instance inventory upload and the enabled hierarchy.
- [Deployment approvals](/integrations/github-actions/deployment-approvals) - GitHub environments as approval gates.
- [!labels](/functions/yaml/labels) - reading a component label with a fallback, for runner inputs.

### Examples

- [gitea-actions](/examples/gitea-actions) - the native workflows that Atmos Pro builds on, run locally.

### GitHub sources

- [pkg/pro](https://github.com/cloudposse/atmos/tree/main/pkg/pro) - the Atmos Pro API client, authentication and
  uploads.
- [pkg/pro/commit.go](https://github.com/cloudposse/atmos/blob/main/pkg/pro/commit.go) - `atmos pro commit`: branch,
  loop prevention and file filters.
- [pkg/pro/chunked_upload.go](https://github.com/cloudposse/atmos/blob/main/pkg/pro/chunked_upload.go) - batched
  uploads and the retry on HTTP 413.
- [internal/exec/pro.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/pro.go) - locks, unlocks and
  status uploads.
- [cmd/pro_lock.go](https://github.com/cloudposse/atmos/blob/main/cmd/pro_lock.go),
  [cmd/pro_unlock.go](https://github.com/cloudposse/atmos/blob/main/cmd/pro_unlock.go) and
  [cmd/pro_commit.go](https://github.com/cloudposse/atmos/blob/main/cmd/pro_commit.go) - the `atmos pro` flags.
- [pkg/proexec](https://github.com/cloudposse/atmos/tree/main/pkg/proexec) - execution metadata uploads.
- [atmos-pro skill](/ai/skills/atmos-pro) - condensed reference for Atmos Pro.
