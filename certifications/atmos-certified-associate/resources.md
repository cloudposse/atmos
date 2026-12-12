# Resources

Study links for the Atmos Certified Associate (ACA-001), organized by exam domain in the same order as the exam
guide. Each domain lists the atmos.tools docs pages first, then runnable examples from the Atmos repository, then
the GitHub sources behind the behavior. The exam tests Atmos v1.236.x. When a docs page and your own `atmos` run
disagree, trust the run and check the source.

## General

Start here if you are new to Atmos, then come back to these pages as quick references while you study.

### Getting started

- [Get Started with Atmos](/intro) - the entry point to the docs: what Atmos is and where to go next.
- [Install Atmos](/install) - install options for macOS, Linux, Windows and containers.
- [Learn Atmos](/learn) - the guided learning path, from core concepts to your first stack.
- [Your First Stack](/learn/first-stack) - build a small, working stack step by step.
- [YAML in Atmos](/learn/yaml) - the YAML features and pitfalls that matter when you write stack manifests.
- [Quick Start](/quick-start) - the hands-on tutorials (simple and advanced) that build a full project.
- [Atmos FAQ](/faq) - short answers to common adoption and usage questions.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Stacks Cheatsheet](/cheatsheets/stacks) - stack manifest syntax at a glance.
- [Components Cheatsheet](/cheatsheets/components) - component layout and stack configuration at a glance.
- [CLI Commands Cheat Sheet](/cheatsheets/commands) - the everyday commands and their arguments.
- [Vendoring Cheatsheet](/cheatsheets/vendoring) - vendor manifest and commands at a glance.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - condensed, task-focused references for each Atmos subsystem.

## 1. Atmos concepts and project configuration

### Docs

- [Core Concepts](/learn/concepts-overview) - components, stacks and configuration, and how they relate.
- [Why Atmos?](/learn/why-atmos) - the problems Atmos solves by separating reusable code from its configuration.
- [Thinking Like Atmos](/learn/mindset) - the mental model: write components once, configure them per environment.
- [CLI Configuration](/cli/configuration) - the `atmos.yaml` file: how Atmos finds it, `base_path` and the main sections.
- [Component Configuration](/cli/configuration/components) - where Atmos looks for each component type.
- [Terraform Configuration](/cli/configuration/components/terraform) - `components.terraform` settings such as `base_path` and command behavior.
- [Stack Behavior](/cli/configuration/stacks) - `stacks.base_path`, `included_paths`, `excluded_paths`, `name_template` and `name_pattern`.
- [Stack Names](/stacks/name) - the `name` field and how it ranks against `name_template` and `name_pattern`.
- [Imports (CLI configuration)](/cli/configuration/imports) - split `atmos.yaml` into several files and merge them with `import`.
- [atmos describe config](/cli/commands/describe/config) - print the final, merged CLI configuration.
- [Edition](/cli/configuration/edition) - pin the project to an edition so upgrades do not change defaults.
- [Toolchain Configuration](/cli/configuration/toolchain) - declare and pin the tools (Terraform, OpenTofu, kubectl and more) Atmos installs.
- [atmos toolchain](/cli/commands/toolchain/usage) - the toolchain commands and how they keep local and CI versions aligned.
- [atmos toolchain install](/cli/commands/toolchain/install) - install the tools a project needs.
- [Version Pinning](/cli/configuration/version/use) - pin the Atmos version itself, with automatic install and re-run.

### Examples

- [quick-start-simple](/examples/quick-start-simple) - a minimal project: `atmos.yaml`, one component and three stacks.
- [stack-names](/examples/stack-names) - name stacks with the explicit `name` field.
- [demo-context](/examples/demo-context) - compute stack names with `name_template`.
- [cli-config-imports](/examples/cli-config-imports) - the string and object forms of `import` in `atmos.yaml`.
- [toolchain](/examples/toolchain) - registries, aliases and pinned tool versions.

### GitHub sources

- [pkg/config/load.go](https://github.com/cloudposse/atmos/blob/main/pkg/config/load.go) - how Atmos finds, loads and merges `atmos.yaml`.
- [pkg/config/imports.go](https://github.com/cloudposse/atmos/blob/main/pkg/config/imports.go) - CLI configuration imports.
- [pkg/config/default.go](https://github.com/cloudposse/atmos/blob/main/pkg/config/default.go) - built-in configuration defaults.
- [pkg/datafetcher/schema/atmos/config/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/atmos/config/1.0.json) - JSON schema for `atmos.yaml`.
- [pkg/toolchain](https://github.com/cloudposse/atmos/tree/main/pkg/toolchain) - the toolchain implementation.
- [atmos-config skill](/ai/skills/atmos-config) - condensed reference for `atmos.yaml` discovery, precedence and merging.
- [atmos-toolchain skill](/ai/skills/atmos-toolchain) - condensed reference for the toolchain.

## 2. Stacks: imports, inheritance and deep merge

### Docs

- [Atmos Stacks](/learn/stacks) - what a stack is and how it configures components for one environment.
- [Import Basics](/learn/imports-basics) - reuse configuration across stacks with imports.
- [Inheritance Basics](/learn/inheritance-basics) - how imported and local values deep-merge, and component variations.
- [Organizing Stacks](/learn/organizing-stacks) - catalog, mixins and deploy folders for a maintainable layout.
- [Stack Configuration](/stacks) - the reference index of every stack manifest section.
- [Import Stack Configurations](/stacks/imports) - `import` syntax, paths, globs, and import order.
- [Configure Variables](/stacks/vars) - `vars` at global, component-type and component scope.
- [Configure Settings](/stacks/settings) - `settings` for integrations and custom metadata.
- [Configure Environment Variables](/stacks/env) - `env` passed to the component process.
- [Override Configurations](/stacks/overrides) - `overrides` that apply only to components in the current manifest and its imports.
- [Configure Locals](/stacks/locals) - file-scoped `locals` that are not inherited across imports.
- [atmos describe locals](/cli/commands/describe/locals) - display the locals Atmos resolves in a stack.
- [Settings (atmos.yaml)](/cli/configuration/settings) - global settings, including the list merge strategy.
- [Stack Catalogs](/howto/catalogs) - put reusable component defaults in a catalog for import.
- [Stack Mixins](/howto/mixins) - small reusable fragments imported into many stacks.
- [Inherit Configurations](/howto/inheritance) - how inheritance works in stacks.
- [Component Overrides pattern](/design-patterns/configuration-composition/component-overrides) - apply configuration to one group of components only.
- [DRY Configuration with Locals](/design-patterns/configuration-composition/locals) - the locals design pattern.
- [Configuration Catalog Patterns](/design-patterns/component-catalog) - catalog layouts used in real projects.
- [Stack Organization Patterns](/design-patterns/stack-organization) - common folder structures for stacks.
- Glossary: [Imports](/terms/imports), [Inheritance](/terms/inheritance), [Catalog](/terms/catalog), [Mixins](/terms/mixins), [Stack Manifest](/terms/stack-manifest).

### Examples

- [demo-stacks](/examples/demo-stacks) - catalog defaults imported and overridden per environment.
- [quick-start-simple](/examples/quick-start-simple) - catalog plus three deploy stacks that import it.
- [locals](/examples/locals) - file-scoped locals and computed values.
- [demo-env](/examples/demo-env) - a global `env` section in `atmos.yaml`, exported with `atmos env`.
- [quick-start-advanced](/examples/quick-start-advanced) - a larger catalog with defaults per component.

### GitHub sources

- [pkg/merge/merge.go](https://github.com/cloudposse/atmos/blob/main/pkg/merge/merge.go) - the deep-merge implementation and list merge strategies.
- [internal/exec/stack_processor_merge.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_merge.go) - merge of global, component-type and component sections.
- [internal/exec/stack_processor_process_stacks_helpers_overrides.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_process_stacks_helpers_overrides.go) - how `overrides` are applied.
- [internal/exec/stack_processor_locals.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_locals.go) - how `locals` are resolved.
- [pkg/datafetcher/schema/atmos/manifest/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/atmos/manifest/1.0.json) - JSON schema for stack manifests.
- [atmos-stacks skill](/ai/skills/atmos-stacks) - condensed reference for stack manifests.
- [atmos-imports skill](/ai/skills/atmos-imports) - condensed reference for imports.
- [atmos-design-patterns skill](/ai/skills/atmos-design-patterns) - condensed reference for catalog, mixin and inheritance patterns.

## 3. Components

### Docs

- [Atmos Components](/components) - what components are and the component types Atmos supports.
- [Terraform/OpenTofu](/components/terraform) - Terraform components and how Atmos runs them.
- [Root Modules](/components/terraform/root-modules) - why a component is a Terraform root module and where Atmos finds it.
- [Terraform Stack Configuration](/components/terraform/stack-config) - full reference for configuring Terraform components in stacks.
- [Configuring Components in Stacks](/stacks/components) - the component sections of a stack manifest.
- [Terraform Components in stacks](/stacks/components/terraform) - the `components.terraform` section.
- [Component names](/stacks/components/name) - the component instance name versus the implementation folder.
- [Configure Component Metadata](/stacks/components/component-metadata) - `metadata.component`, `inherits`, `type: abstract`, `enabled` and `locked`.
- [Inheritance Behavior](/cli/configuration/stacks/inherit) - which sections are inherited through `metadata.inherits`.
- [Abstract Component pattern](/design-patterns/inheritance-patterns/abstract-component) - base components that cannot be deployed.
- [Component Inheritance pattern](/design-patterns/inheritance-patterns/component-inheritance) - derive a component from another one.
- [Multiple Component Instances pattern](/design-patterns/inheritance-patterns/multiple-component-instances) - several instances of one Terraform folder.
- [Multiple Inheritance pattern](/design-patterns/inheritance-patterns/multiple-inheritance) - inherit from several base components in order.
- [State Backends](/components/terraform/backends) - backend types and how Atmos configures state.
- [Generate Terraform Backend](/stacks/backend) - the `backend` and `backend_type` sections and the generated backend file.
- [Terraform Backend Configuration](/stacks/components/terraform/backend) - per-component backend settings.
- [Workspaces](/components/terraform/workspaces) - how Atmos computes the Terraform workspace and how to override it.
- [atmos terraform workspace](/cli/commands/terraform/workspace) - select the computed workspace for a component.
- [Using Helmfile](/components/helmfile), [Using Packer](/components/packer), [Using Ansible](/components/ansible) - the other common component types.
- [Component Best Practices](/best-practices/components) - recommended ways to build and size components.
- Glossary: [Component](/terms/component), [Component Instance](/terms/component-instance), [Abstract Component](/terms/abstract-component).

### Examples

- [quick-start-simple](/examples/quick-start-simple) - `metadata.component` points the `station` component at the `weather` folder.
- [demo-context](/examples/demo-context) - an abstract component in the catalog and `backend_type` in defaults.
- [backend-provisioning](/examples/backend-provisioning) - manage a component's state backend with Atmos.
- [demo-library](/examples/demo-library) - a library of reusable components.
- [demo-helmfile](/examples/demo-helmfile), [packer-docker](/examples/packer-docker), [demo-ansible](/examples/demo-ansible) - one example per non-Terraform component type.

### GitHub sources

- [pkg/component/metadata.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/metadata.go) - reading component metadata.
- [internal/exec/stack_processor_process_stacks_helpers_inheritance.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_process_stacks_helpers_inheritance.go) - `metadata.inherits` processing.
- [internal/exec/stack_processor_backend.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_processor_backend.go) - backend and `backend_type` merging.
- [internal/exec/stack_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/stack_utils.go) - `BuildTerraformWorkspace`, the workspace name logic.
- [pkg/component](https://github.com/cloudposse/atmos/tree/main/pkg/component) - the component type registry and providers.
- [atmos-components skill](/ai/skills/atmos-components) - condensed reference for components, abstract components and inheritance.

## 4. The CLI workflow

### Docs

- [Atmos CLI](/cli) - the CLI entry point and the interactive stack picker.
- [atmos terraform](/cli/commands/terraform/usage) - how Atmos wraps Terraform and OpenTofu commands for a component in a stack.
- [atmos terraform plan](/cli/commands/terraform/plan) - plan a component in a stack, including planfiles.
- [atmos terraform apply](/cli/commands/terraform/apply) - apply a component, with or without a planfile.
- [atmos terraform deploy](/cli/commands/terraform/deploy) - apply with auto-approve in one step.
- [atmos describe](/cli/commands/describe/usage) - the describe command family.
- [atmos describe component](/cli/commands/describe/component) - the final, merged configuration of one component in one stack.
- [atmos describe stacks](/cli/commands/describe/stacks) - the merged configuration of all stacks, with filters.
- [atmos list](/cli/commands/list/usage) - the list command family.
- [atmos list stacks](/cli/commands/list/stacks) - list stacks, or the stacks of one component.
- [atmos list components](/cli/commands/list/components) - list components.
- [atmos list instances](/cli/commands/list/list-instances) - list every component instance across stacks.
- [atmos validate](/cli/commands/validate/usage) - the validate command family.
- [atmos validate stacks](/cli/commands/validate/stacks) - validate all stack manifests against the schema.
- [Global Flags](/cli/global-flags) - flags such as `--chdir`, `--base-path`, `--config`, `--logs-level` that apply to every command.
- [CLI Commands Cheat Sheet](/cheatsheets/commands) - the commands of this domain on one page.

### Examples

- [quick-start-simple](/examples/quick-start-simple) - run `plan`, `apply` and `describe` without cloud credentials.
- [demo-stacks](/examples/demo-stacks) - compare `describe component` output across three environments.

### GitHub sources

- [internal/exec/terraform.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/terraform.go) - `atmos terraform` execution.
- [cmd/terraform](https://github.com/cloudposse/atmos/tree/main/cmd/terraform) - the Terraform subcommands and their flags.
- [internal/exec/describe_component.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_component.go) - `atmos describe component`.
- [internal/exec/describe_stacks.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/describe_stacks.go) - `atmos describe stacks`.
- [cmd/list](https://github.com/cloudposse/atmos/tree/main/cmd/list) - the list commands.
- [internal/exec/validate_stacks.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_stacks.go) - `atmos validate stacks`.
- [atmos-terraform skill](/ai/skills/atmos-terraform) - condensed reference for the Terraform commands.
- [atmos-introspection skill](/ai/skills/atmos-introspection) - condensed reference for describe and list.
- [atmos-validation skill](/ai/skills/atmos-validation) - condensed reference for validation.

## 5. Vendoring, workflows and custom commands

### Docs

- [Vendoring](/vendor) - why and how Atmos copies third-party components and other artifacts into your repo.
- [Vendor Configuration](/vendor/vendor-config) - the `vendor.yaml` manifest.
- [Sources](/vendor/config/sources) - the `sources` list: `source`, `version`, `targets`, `included_paths`, `excluded_paths`, tags.
- [Vendor URL Syntax](/vendor/url-syntax) - Git, HTTP, S3, OCI and local source URLs.
- [Component Manifest (Legacy)](/vendor/component-manifest) - the older per-component `component.yaml`.
- [Vendor Configuration (atmos.yaml)](/cli/configuration/vendor) - where Atmos finds the vendor manifest.
- [atmos vendor](/cli/commands/vendor/usage) - the vendor command family.
- [atmos vendor pull](/cli/commands/vendor/pull) - pull all sources or a filtered set (`--component`, `--tags`).
- [Workflows](/workflows) - workflow files and their structure.
- [Workflow definition](/workflows/workflow) - the fields of one workflow and its steps.
- [Workflow stack](/workflows/stack) - set the stack for a workflow or a step.
- [atmos workflow](/cli/commands/workflow) - run a workflow, choose the file, and start from a given step.
- [Workflows (atmos.yaml)](/cli/configuration/workflows) - `workflows.base_path`.
- [atmos describe workflows](/cli/commands/describe/workflows) - show all configured workflows.
- [Custom Commands](/cli/configuration/commands) - add commands to the CLI in `atmos.yaml`.
- [Custom command entry](/cli/configuration/commands/command) - the fields of one custom command.
- [arguments](/cli/configuration/commands/arguments), [flags](/cli/configuration/commands/flags), [steps](/cli/configuration/commands/steps), [env](/cli/configuration/commands/env) - the main parts of a custom command.
- [Nested commands](/cli/configuration/commands/commands) - subcommands under a custom command.

### Examples

- [demo-vendoring](/examples/demo-vendoring) - a `vendor.yaml` that pulls modules from GitHub, S3 and OCI with pinned versions.
- [demo-component-versions](/examples/demo-component-versions) - pin vendored components to versions.
- [demo-workflows](/examples/demo-workflows) - a workflow file that runs Atmos commands in sequence.
- [workflow-retries](/examples/workflow-retries) - retry settings for workflow steps.
- [custom-commands](/examples/custom-commands) - arguments, flags, nested subcommands and shell steps.

### GitHub sources

- [internal/exec/vendor.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/vendor.go) - `atmos vendor pull`.
- [internal/exec/vendor_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/vendor_utils.go) - reading and filtering vendor manifests.
- [pkg/datafetcher/schema/vendor/package/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/vendor/package/1.0.json) - JSON schema for `vendor.yaml`.
- [internal/exec/workflow.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/workflow.go) - `atmos workflow`.
- [pkg/workflow](https://github.com/cloudposse/atmos/tree/main/pkg/workflow) - workflow step execution.
- [cmd/cmd_utils.go](https://github.com/cloudposse/atmos/blob/main/cmd/cmd_utils.go) - how custom commands from `atmos.yaml` are added to the CLI.
- [atmos-vendoring skill](/ai/skills/atmos-vendoring), [atmos-workflows skill](/ai/skills/atmos-workflows), [atmos-custom-commands skill](/ai/skills/atmos-custom-commands) - condensed references for this domain.

## 6. YAML functions and templates (basics)

### Docs

- [Atmos Functions](/functions) - overview of YAML functions and template functions.
- [Atmos YAML Functions](/functions/yaml) - the list of YAML functions and where they can be used.
- [!env](/functions/yaml/env) - read an environment variable, with an optional default.
- [!exec](/functions/yaml/exec) - run a command and use its output.
- [!include](/functions/yaml/include) - insert the content of a local or remote file, or a value from it.
- [!include.raw](/functions/yaml/include.raw) - insert a file as a raw string.
- [!terraform.output](/functions/yaml/terraform.output) - read a component output by running `terraform output`.
- [!terraform.state](/functions/yaml/terraform.state) - read a component output directly from the state backend.
- [Sharing State Between Components](/stacks/share-data) - compare the ways to pass data between components.
- [Using !terraform.output](/stacks/sharing-state/terraform-output) - tutorial for `!terraform.output`.
- [Using !terraform.state](/stacks/sharing-state/terraform-state) - tutorial for `!terraform.state`.
- [Stack Manifest Templating](/templates) - Go templates in stack manifests and when they are evaluated.
- [Templates (atmos.yaml)](/cli/configuration/templates) - enable and configure template processing.
- [Template functions](/functions/template) - `atmos.Component` and the other template functions.

### Examples

- [demo-env](/examples/demo-env) - `!exec` reads a token from a command in `atmos.yaml`.
- [quick-start-advanced](/examples/quick-start-advanced) - `!terraform.state` passes outputs between components.
- [terraform-component-mocks](/examples/terraform-component-mocks) - `!terraform.state` with mock fallbacks.
- [scaffolding-yaml-functions](/examples/scaffolding-yaml-functions) - `!env` and `!include` in scaffold templates.
- [locals](/examples/locals) - Go templates that use locals.

### GitHub sources

- [pkg/function/env.go](https://github.com/cloudposse/atmos/blob/main/pkg/function/env.go) - `!env`.
- [pkg/function/exec.go](https://github.com/cloudposse/atmos/blob/main/pkg/function/exec.go) - `!exec`.
- [pkg/function/include.go](https://github.com/cloudposse/atmos/blob/main/pkg/function/include.go) - `!include`.
- [internal/exec/yaml_func_terraform_output.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_terraform_output.go) - `!terraform.output`.
- [internal/exec/yaml_func_terraform_state.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_terraform_state.go) - `!terraform.state`.
- [internal/exec/template_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/template_utils.go) - Go template processing of stack manifests.
- [atmos-yaml-functions skill](/ai/skills/atmos-yaml-functions), [atmos-templates skill](/ai/skills/atmos-templates) - condensed references for this domain.
