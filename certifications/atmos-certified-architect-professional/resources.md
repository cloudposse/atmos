# Resources

Study links for the Atmos Certified Architect - Professional (ACAP-001), organized by exam domain in the same order as
the exam guide. Each domain lists the atmos.tools docs pages first, then runnable examples from the Atmos repository,
then the GitHub sources behind the behavior. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It assumes the
Associate material, so the links here go deeper: design patterns, composition across many files, state and
dependencies, upgrades and operations. When a docs page and your own `atmos` run disagree, trust the run and check the
source.

## General

Refresh the Associate material first, then use the pattern library and best practices as the backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Design Patterns](/design-patterns) - the index of every pattern the first domains are built on.
- [Best Practices](/best-practices) - the opinionated guidance behind most "which design is better" questions.
- [Stack best practices](/best-practices/stacks) - import depth, file layout and naming advice for large repos.
- [Component best practices](/best-practices/components) - how to size and split components.
- [Terraform best practices](/best-practices/terraform) - state, providers and module rules for root modules.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Stacks Cheatsheet](/cheatsheets/stacks) - stack manifest syntax at a glance.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - condensed, task-focused references for each Atmos subsystem.
- [atmos-design-patterns skill](/ai/skills/atmos-design-patterns) - a condensed reference for the pattern library.

## 1. Design patterns and stack organization

### Docs

- [Component Catalog](/design-patterns/component-catalog) - one folder of reusable defaults per component, imported by
  every stack that deploys it.
- [Component Catalog with Mixins](/design-patterns/component-catalog/with-mixins) - small per-component variations
  layered on top of the catalog defaults.
- [Mixins](/design-patterns/component-catalog/mixins) - region and stage mixins that set shared variables.
- [Component Catalog Template](/design-patterns/component-catalog/template) - one templated manifest imported many
  times with `context`, and why it is harder to discover.
- [Basic Stack Organization](/design-patterns/stack-organization/basic-stack-organization) - one manifest per
  environment, the starting point before layers.
- [Layered Stack Configuration](/design-patterns/stack-organization/layered-stack-configuration) - group components
  into layers owned by different teams.
- [Organizational Hierarchy](/design-patterns/stack-organization/organizational-hierarchy-configuration) - organization,
  tenant, account and region folders with `_defaults` at each level.
- [Multi-Region Configuration](/design-patterns/stack-organization/multi-region-configuration) - repeat a stage across
  regions with region mixins.
- [Multi-Cloud Configuration](/design-patterns/stack-organization/multi-cloud-configuration) - AWS, Azure and GCP
  hierarchies in one repository.
- [Blueprint Configuration](/design-patterns/stack-organization/blueprint-configuration) - reusable stack blueprints
  that set global variables for a whole environment.
- [Defaults Pattern](/design-patterns/stack-organization/defaults-pattern) - `_defaults.yaml` as a naming convention
  and how to exclude it from stack discovery.
- [Inline Component Configuration](/design-patterns/inline-component-configuration) - configure a component directly in
  the stack manifest, and when that is enough.
- [Partial Component Configuration](/design-patterns/configuration-composition/partial-component-configuration) - split
  one component's configuration across several manifests.
- [Multiple Component Instances](/design-patterns/inheritance-patterns/multiple-component-instances) - deploy one
  Terraform folder many times in the same stack.
- [Stack Names](/stacks/name) - the `name` field, `name_template` and `name_pattern`, and their precedence.
- [Stacks configuration](/cli/configuration/stacks) - `included_paths`, `excluded_paths` and the naming settings in
  `atmos.yaml`.
- [Component Metadata](/stacks/components/component-metadata) - `metadata.component`, `metadata.name`, `type`,
  `labels` and `tags`.
- [Imports](/stacks/imports) - import forms, globs and how import order shapes the result.

### Examples

- [quick-start-advanced](/examples/quick-start-advanced) - a full organization hierarchy with catalog, mixins and
  `_defaults` files.
- [demo-stacks](/examples/demo-stacks) - stack inheritance across a few environments.
- [stack-names](/examples/stack-names) - explicit stack names with the `name` field.
- [demo-context](/examples/demo-context) - stack names computed with `name_template`.

### GitHub sources

- [pkg/stack](https://github.com/cloudposse/atmos/tree/main/pkg/stack) - the stack processor package: loading,
  imports and merging of stack manifests.
- [internal/exec/stack_processor_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_utils.go) -
  the core of stack manifest processing.
- [pkg/naming](https://github.com/cloudposse/atmos/tree/main/pkg/naming) - stack name and workspace naming
  resolution.
- [pkg/datafetcher/schema/atmos/manifest/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/atmos/manifest/1.0.json) -
  the JSON schema for stack manifests.
- [atmos-stacks skill](/ai/skills/atmos-stacks) - condensed reference for stack structure.
- [Stack organization reference](/ai/skills/atmos-design-patterns/references/stack-organization.md) - the skill's
  notes on hierarchy and layers.

## 2. Advanced composition

### Docs

- [Inheritance (how-to)](/howto/inheritance) - single, multilevel and multiple inheritance with worked examples.
- [Component Inheritance](/design-patterns/inheritance-patterns/component-inheritance) - the pattern view of
  `metadata.inherits`.
- [Multiple Inheritance](/design-patterns/inheritance-patterns/multiple-inheritance) - combine several base components
  and how their order decides the result.
- [Abstract Component](/design-patterns/inheritance-patterns/abstract-component) - blueprint components that cannot
  be deployed.
- [Component Overrides](/design-patterns/configuration-composition/component-overrides) - the pattern view of
  `overrides`.
- [Overrides](/stacks/overrides) - the sections `overrides` can set, and how scope and import order apply.
- [Locals (pattern)](/design-patterns/configuration-composition/locals) - when locals help and when they hide
  configuration.
- [Locals](/stacks/locals) - file-scoped locals, their resolution order and what they can reference.
- [Generate](/stacks/generate) - the `generate` section: file names, map values and template strings.
- [Generate files command](/cli/commands/terraform/generate/files) - `atmos terraform generate files` with `--all` and
  `--clean`.
- [Describe locals](/cli/commands/describe/locals) - inspect resolved locals for a stack.
- [Inherit settings](/cli/configuration/stacks/inherit) - `stacks.inherit.metadata` and what it controls.
- [Settings](/cli/configuration/settings) - `list_merge_strategy` and other merge settings in `atmos.yaml`.
- [Templates](/templates) - how Go templates render in stack manifests, including import templates.

### Examples

- [conditional-imports](/examples/conditional-imports) - a label as a feature flag to select configuration.
- [remote-stack-imports](/examples/remote-stack-imports) - imports from remote sources.
- [locals](/examples/locals) - file-scoped locals and their resolution.
- [generate-files](/examples/generate-files) - the `generate` section writing files into components.

### GitHub sources

- [internal/exec/stack_processor_process_stacks_helpers_inheritance.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_process_stacks_helpers_inheritance.go) -
  how `metadata.inherits` is resolved and merged.
- [internal/exec/stack_processor_merge.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_merge.go) -
  the merge of global, inherited and component sections.
- [pkg/merge](https://github.com/cloudposse/atmos/tree/main/pkg/merge) - the deep merge implementation and list
  strategies.
- [pkg/stack/imports](https://github.com/cloudposse/atmos/tree/main/pkg/stack/imports) - local, remote and conditional
  (`when`) imports.
- [pkg/locals/resolver.go](https://github.com/cloudposse/atmos/blob/main/pkg/locals/resolver.go) - dependency
  ordering and cycle detection for locals.
- [pkg/terraform/generate](https://github.com/cloudposse/atmos/tree/main/pkg/terraform/generate) - the file generator
  behind the `generate` section.
- [atmos-imports skill](/ai/skills/atmos-imports) - condensed reference for imports.
- [Inheritance and deep merge reference](/ai/skills/atmos-stacks/references/inheritance-deep-merge.md) - the skill's
  notes on inheritance order.

## 3. Terraform with Atmos

### Docs

- [Backends](/components/terraform/backends) - backend configuration, merge across scopes and the generated backend
  file.
- [Backend (stacks)](/stacks/backend) - `backend_type`, `backend` and `remote_state_backend` in manifests.
- [atmos terraform backend](/cli/commands/terraform/terraform-backend) - create, describe and delete the state
  backend explicitly, outside the automatic provisioning before `init`.
- [provision.backend](/stacks/components/provision/backend) - the stack settings that turn backend provisioning on.
- [Workdir provisioning](/stacks/components/provision/workdir) - isolated working directories per component instance.
- [terraform backend command](/cli/commands/terraform/terraform-backend) - create, list, describe, update and delete
  provisioned backends.
- [Workspaces](/components/terraform/workspaces) - how Atmos computes the workspace and the state key prefix.
- [Providers](/components/terraform/providers) - provider configuration and aliases from stacks.
- [Providers (stacks)](/stacks/providers) - the `providers` section and how it merges.
- [Remote State](/components/terraform/remote-state) - reading another component's state from Terraform code.
- [Terraform usage](/cli/commands/terraform/usage) - multi-component flags such as `--all`, `--affected`, `--query`
  and the dependency flags.
- [terraform migrate](/cli/commands/terraform/migrate) - tfmigrate integration and history mode.
- [migrate plan](/cli/commands/terraform/migrate-plan) - preview a state migration.
- [migrate apply](/cli/commands/terraform/migrate-apply) - run a state migration.
- [Planfiles](/components/terraform/planfiles) - planfile names, reuse and storage.
- [terraform plan](/cli/commands/terraform/plan) - plan flags, including skipping the planfile.
- [terraform apply](/cli/commands/terraform/apply) - `--from-plan` and `--planfile`.
- [terraform deploy](/cli/commands/terraform/deploy) - apply without a prompt, and plan verification.
- [terraform clean](/cli/commands/terraform/clean) - what `clean` removes and the flags that widen it.
- [generate varfile](/cli/commands/terraform/generate/varfile) - write the varfile without running Terraform.
- [generate planfile](/cli/commands/terraform/generate/planfile) - export a plan as JSON or YAML.
- [Planfile storage](/ci/planfile-storage) - stored planfiles in CI and verification on apply.
- [Terraform component configuration](/cli/configuration/components/terraform) - `components.terraform` settings such
  as backend file generation and init behavior.
- [HCL Stacks](/components/terraform/hcl-stacks) - adapt Terraform Stacks HCL files into Atmos stacks.
- [Rename a component safely](/tutorials/atmos-component-migrations-in-yaml) - keep state while renaming components
  and stacks.

### Examples

- [backend-provisioning](/examples/backend-provisioning) - provisioned state backends.
- [hooks-tfmigrate](/examples/hooks-tfmigrate) - the `tfmigrate` hook before plan and apply.
- [hooks-tfmigrate-advanced](/examples/hooks-tfmigrate-advanced) - more migration actions and hook modes.
- [hcl-stacks](/examples/hcl-stacks) - one HCL component configuration in three Atmos stacks.

### GitHub sources

- [pkg/provisioner/backend](https://github.com/cloudposse/atmos/tree/main/pkg/provisioner/backend) - S3 and azurerm
  backend provisioning.
- [pkg/terraform/output/backend.go](https://github.com/cloudposse/atmos/blob/main/pkg/terraform/output/backend.go) -
  backend and provider override generation.
- [internal/exec/stack_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_utils.go) - the
  workspace builder entry point.
- [pkg/terraform/tfmigrate](https://github.com/cloudposse/atmos/tree/main/pkg/terraform/tfmigrate) - tfmigrate
  configuration and history.
- [plugins/stack-adapter](https://github.com/cloudposse/atmos/tree/main/plugins/stack-adapter) - the HCL stacks
  adapter plugin.
- [atmos-terraform skill](/ai/skills/atmos-terraform) - condensed reference for Terraform commands.
- [atmos-terraform-state-migrations skill](/ai/skills/atmos-terraform-state-migrations) - condensed reference for
  state migrations.

## 4. Data sharing and dependencies

### Docs

- [Sharing State](/stacks/sharing-state) - the options for passing outputs between components, and how to choose.
- [Using !terraform.state](/stacks/sharing-state/terraform-state) - read outputs straight from the backend.
- [Using !terraform.output](/stacks/sharing-state/terraform-output) - read outputs through Terraform.
- [Remote State Module](/stacks/sharing-state/remote-state-module) - the Terraform module that reads Atmos config.
- [Using stores](/stacks/sharing-state/stores) - publish and read values through stores.
- [!terraform.state](/functions/yaml/terraform.state) - the function reference: backends, expressions and errors.
- [!terraform.output](/functions/yaml/terraform.output) - the function reference and its costs.
- [!store](/functions/yaml/store) - read a value that a component published.
- [Stores configuration](/cli/configuration/stores) - store kinds and options in `atmos.yaml`.
- [Remote State (stacks)](/stacks/remote-state) - `remote_state_backend` settings.
- [Mocks](/stacks/components/mocks) - component-owned fallback outputs for unprovisioned components.
- [Hooks](/stacks/hooks) - lifecycle hooks, including the store hook that writes outputs.
- [Dependencies](/stacks/dependencies) - the `dependencies` section overview.
- [Component dependencies](/stacks/dependencies/components) - `dependencies.components`, files and folders.
- [settings.depends_on](/stacks/settings/depends_on) - the deprecated form and its migration.
- [describe dependents](/cli/commands/describe/dependents) - list the components that depend on one component.
- [list dependencies](/cli/commands/list/dependencies) - dependency trees and execution levels.

### Examples

- [terraform-component-mocks](/examples/terraform-component-mocks) - consume outputs from real state or from mocks.
- [auth-stores](/examples/auth-stores) - stores that authenticate with Atmos identities.

### GitHub sources

- [internal/exec/yaml_func_terraform_state.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_terraform_state.go) -
  the `!terraform.state` function.
- [internal/exec/yaml_func_terraform_output.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_terraform_output.go) -
  the `!terraform.output` function.
- [internal/exec/yaml_func_store.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_store.go) -
  the `!store` function.
- [pkg/store](https://github.com/cloudposse/atmos/tree/main/pkg/store) - store providers and the store registry.
- [pkg/dependency](https://github.com/cloudposse/atmos/tree/main/pkg/dependency) - the dependency graph, filters and
  topological sort.
- [internal/exec/describe_dependents.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_dependents.go) -
  the `describe dependents` command.
- [terraform-yaml-stack-config remote-state module](https://github.com/cloudposse/terraform-yaml-stack-config/tree/main/modules/remote-state) -
  the Terraform module that reads remote state from Atmos stacks.
- [atmos-stores skill](/ai/skills/atmos-stores) - condensed reference for stores.

## 5. Version management and vendoring at scale

### Docs

- [Versioning Schemes](/design-patterns/version-management/versioning-schemes) - naming schemes for
  versioned components.
- [Continuous Version Deployment](/design-patterns/version-management/continuous-version-deployment) - one version,
  promoted through environments; the recommended default.
- [Folder-Based Versioning](/design-patterns/version-management/folder-based-versioning) - one folder per version.
- [Release Tracks and Channels](/design-patterns/version-management/release-tracks-channels) - environments follow a
  named track.
- [Strict Version Pinning](/design-patterns/version-management/strict-version-pinning) - exact pins per environment,
  and their costs.
- [Source-Based Versioning](/design-patterns/version-management/source-based-versioning) - the component `source`
  field and just-in-time provisioning.
- [Git Flow: Branches as Channels](/design-patterns/version-management/git-flow-branches-as-channels) - branch-based
  promotion.
- [Vendoring Components](/design-patterns/version-management/vendoring-components) - vendoring as a versioning
  approach.
- [Vendor overview](/vendor) - what vendoring is for and how manifests fit together.
- [Vendor manifest](/vendor/vendor-config) - `vendor.yaml` structure and lookup.
- [Vendor sources](/vendor/config/sources) - `source`, `version`, `targets`, globs, tags and retry.
- [Vendor imports](/vendor/config/imports) - split a manifest into imported files.
- [Vendor configuration](/cli/configuration/vendor) - `vendor.base_path`, the lock file, concurrency and update
  groups.
- [vendor pull](/cli/commands/vendor/pull) - pull sources, with lock enforcement.
- [vendor update](/cli/commands/vendor/vendor-update) - find newer versions and update the manifest.
- [vendor diff](/cli/commands/vendor/vendor-diff) - compare two versions of a source before upgrading.
- [vendor verify](/cli/commands/vendor/vendor-verify) - check files on disk against `vendor.lock.yaml`.
- [Native pull requests for component updates](/changelog/component-updater-pull-requests) - `vendor update
  --pull-request` in CI.

### Examples

- [demo-vendoring](/examples/demo-vendoring) - a vendor manifest with several source types.
- [demo-component-versions](/examples/demo-component-versions) - components pinned to versions.
- [source-provisioning](/examples/source-provisioning) - versions set with the `source` field.

### GitHub sources

- [pkg/vendoring](https://github.com/cloudposse/atmos/tree/main/pkg/vendoring) - vendoring: resolution, diff,
  update and the lock file.
- [cmd/vendor](https://github.com/cloudposse/atmos/tree/main/cmd/vendor) - the vendor subcommands.
- [atmos-vendoring skill](/ai/skills/atmos-vendoring) - condensed reference for vendoring.
- [Vendor manifest reference](/ai/skills/atmos-vendoring/references/vendor-manifest.md) - the skill's notes on
  `vendor.yaml`.
- [Version management reference](/ai/skills/atmos-design-patterns/references/version-management.md) - the skill's
  notes on versioning patterns.

## 6. Platform-wide design

### Docs

- [Auth configuration](/cli/configuration/auth) - providers, identities, integrations and keyring in `atmos.yaml`.
- [Auth providers](/cli/configuration/auth/providers) - SSO, SAML, OIDC and cloud provider kinds.
- [Auth identities](/cli/configuration/auth/identities) - identity kinds and chaining with `via`.
- [Stack auth](/stacks/auth) - `auth` in stacks and the default identity precedence.
- [Profiles](/cli/configuration/profiles) - per-use-case configuration such as developer and CI.
- [Validation overview](/validation/validating) - JSON Schema, OPA and EditorConfig checks.
- [JSON Schema validation](/validation/json-schema) - schema checks for component configuration.
- [OPA validation](/validation/opa) - Rego policies attached with `settings.validation`.
- [validate component](/cli/commands/validate/component) - validate one component in a stack.
- [validate stacks](/cli/commands/validate/stacks) - validate every manifest.
- [Policies](/policies) - lifecycle policies: inputs, actions and where they run.
- [Policy configuration](/policies/configuration) - `policy.d/`, `ATMOS_POLICY_DIR` and enforcement.
- [Terraform plan policies](/policies/terraform-plan) - rules over saved plans.
- [Affected change policies](/policies/affected) - rules over `describe affected` results.
- [describe affected](/cli/commands/describe/affected) - affected components, base resolution in CI and evaluated
  sections.
- [Describe configuration](/cli/configuration/describe) - `describe.affected.sections`.
- [CI](/ci) - native CI: summaries, checks, comments and component selection.
- [CI configuration](/cli/configuration/ci) - the `ci` section in `atmos.yaml`.
- [Deploy affected](/integrations/github-actions/deploy-affected) - a matrix of affected components.
- [Apply on merge](/integrations/github-actions/apply-on-merge) - apply after merge with plan verification.

### Examples

- [demo-auth](/examples/demo-auth) - an `auth` section validated without cloud access.
- [config-profiles](/examples/config-profiles) - shared base configuration with profiles for local and CI.
- [planfile-store-identity](/examples/planfile-store-identity) - a planfile store with its own identity.
- [demo-opa](/examples/demo-opa) - OPA policies that block provisioning.
- [policies](/examples/policies) - a local policy walkthrough.

### GitHub sources

- [pkg/auth](https://github.com/cloudposse/atmos/tree/main/pkg/auth) - providers, identities and the auth manager.
- [internal/exec/validate_component.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_component.go) -
  component validation with JSON Schema and OPA.
- [pkg/policy](https://github.com/cloudposse/atmos/tree/main/pkg/policy) - the policy engine.
- [internal/exec/describe_affected.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_affected.go) -
  the `describe affected` command.
- [atmos-auth skill](/ai/skills/atmos-auth) - condensed reference for auth.
- [atmos-validation skill](/ai/skills/atmos-validation) - condensed reference for validation.
- [atmos-ci skill](/ai/skills/atmos-ci) - condensed reference for native CI.

## 7. Operations, upgrades and troubleshooting

### Docs

- [Migrate from native Terraform](/migration/native-terraform) - adopt Atmos around existing root modules.
- [Migrate from Terraform workspaces](/migration/terraform-workspaces) - move workspace logic into stacks.
- [Brownfield](/components/terraform/brownfield) - keep the backend and workspace, and the `static` remote state.
- [Edition](/cli/configuration/edition) - pin defaults to a date and how the pin resolves.
- [Edition history](/cli/editions) - every journaled default and behavior change.
- [describe edition](/cli/commands/describe/edition) - the active pin and the defaults it keeps.
- [list editions](/cli/commands/list/editions) - list or compare journal entries.
- [Experimental features](/cli/configuration/settings/experimental) - how experimental features are allowed or
  blocked.
- [Version constraint](/cli/configuration/version/constraint) - require a range of Atmos versions.
- [Version use](/cli/configuration/version/use) - run a pinned Atmos version automatically.
- [doctor](/cli/commands/doctor) - checks, fixes and output formats.
- [Debugging](/troubleshoot/debugging) - a step-by-step approach to wrong values and failing commands.
- [Diagnostics](/cli/configuration/diagnostics) - JSONL events for subprocesses.
- [Profiler configuration](/cli/configuration/profiler) - the `profiler` section.
- [Profiling](/troubleshoot/profiling) - heatmap and pprof profiling.
- [describe config](/cli/commands/describe/config) - the merged CLI configuration.
- [describe component](/cli/commands/describe/component) - `--provenance` and the processing flags.

### Examples

- [native-terraform](/examples/native-terraform) - two migration strategies from `.tfvars` to stacks.
- [terraform-component-mocks](/examples/terraform-component-mocks) - mocks for planning before dependencies exist.

### GitHub sources

- [pkg/edition](https://github.com/cloudposse/atmos/tree/main/pkg/edition) - edition resolution and behavior
  transitions.
- [pkg/edition/journal.yaml](https://github.com/cloudposse/atmos/blob/main/pkg/edition/journal.yaml) - the journal
  of default changes.
- [pkg/version/constraint.go](https://github.com/cloudposse/atmos/blob/main/pkg/version/constraint.go) - version
  constraint checks.
- [pkg/doctor](https://github.com/cloudposse/atmos/tree/main/pkg/doctor) - doctor checks and repairs.
- [pkg/diagnostics](https://github.com/cloudposse/atmos/tree/main/pkg/diagnostics) - diagnostic events.
- [pkg/profiler](https://github.com/cloudposse/atmos/tree/main/pkg/profiler) - the profiler.
- [atmos-migration skill](/ai/skills/atmos-migration) - condensed reference for migrations.
- [From native Terraform](/ai/skills/atmos-migration/references/from-native-terraform.md) - the skill's notes on
  native Terraform migration.
- [atmos-diagnostics skill](/ai/skills/atmos-diagnostics) - condensed reference for diagnostics.
