# Resources

Study links for the Atmos Certified Specialist - CloudFormation (ACS-CFN-001), organized by exam domain in the same
order as the exam guide. Each domain lists the atmos.tools docs pages first, then the CLI reference pages, then runnable
examples from the Atmos repository. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It assumes the Associate
material plus the basics of AWS CloudFormation, so the links here go deeper: `aws/cloudformation` components and their
stack sections, `render`, `validate` and `fmt`, plan/diff and change sets, apply, deploy and delete, bulk runs,
outputs and `!aws.cloudformation.output`, `list` and `tree`, StackSets and delivery targets, drift, `logs`, `watch`
and `get`, the packaging backend and template sources. The `atmos aws cloudformation` commands are marked experimental
in this version. A few docs passages are under review; where the study notes say "check the current docs", the exam
does not test that point.

## General

Refresh the Associate material first, then use the CloudFormation stack configuration page and the command overview
as the backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Atmos Certified Specialist - Security & Identity resources](/certifications/atmos-certified-specialist-security-identity/resources) -
  optional background on Atmos Auth identities and masking, which delivery targets and output references build on.
- [Atmos Certified Specialist - CI/CD & Automation resources](/certifications/atmos-certified-specialist-cicd-automation/resources) -
  optional background on CI integration, `atmos stack` commands and retry policies.
- [Using CloudFormation](/components/cloudformation) - what a CloudFormation component is and when to use one.
- [CloudFormation components](/stacks/components/aws-cloudformation) - every stack section, hooks, sources, delivery
  targets and target authentication on one page.
- [atmos aws cloudformation](/cli/commands/aws/cloudformation) - the command family, execution controls, bulk selection
  and CI summaries.
- [Migrating from Rain](/migration/rain) - the CloudFormation workflow in Atmos, contrasted with Rain.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.
- [Global flags](/cli/global-flags) - `--identity` (including `--identity=false`), `--chdir` and the logging flags.
- [Environment variables](/cli/environment-variables) - the `ATMOS_*` variables, including CI mode with `ATMOS_CI`.

### Examples

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [cloudformation](/examples/cloudformation) - a CloudFormation component deployed against a local AWS emulator, with
  lifecycle hooks; `render` and `fmt` run without any emulator.
- [cloudformation-advanced](/examples/cloudformation-advanced) - build, test, archive, publish and deploy a Lambda
  application through CloudFormation.
- [cdk-cloudformation](/examples/cdk-cloudformation) - an AWS CDK application synthesized by a before hook and
  deployed as a CloudFormation component.

## 1. CloudFormation components and stack configuration

### Docs

- [Using CloudFormation](/components/cloudformation) - the `aws/cloudformation` component type and its SDK-based
  execution.
- [CloudFormation configuration](/cli/configuration/components/aws-cloudformation) - `base_path` and `source.ttl` in
  `atmos.yaml`.
- [Region resolution](/cli/configuration/components/aws-cloudformation#region-resolution) and
  [Region inheritance](/cli/configuration/components/aws-cloudformation#region-inheritance) - the region order and the
  five inheritance scopes, including the deprecated `settings.aws_cloudformation.region`.
- [Component environment variables](/cli/configuration/components/aws-cloudformation#component-environment-variables)
  and [Account selection](/cli/configuration/components/aws-cloudformation#account-selection) - why `env.AWS_REGION`
  does not select the region, and which account a component deploys into.
- [Available configuration sections](/stacks/components/aws-cloudformation#available-configuration-sections) - the
  shared Atmos sections a CloudFormation component uses.
- [CloudFormation-specific sections](/stacks/components/aws-cloudformation#cloudformation-specific-sections) -
  `template`/`path`, `stack_name`, `parameters`, `capabilities`, `tags`, `stack_policy`, `role_arn`,
  `termination_protection` and `timeout`.
- [Operation timeout](/stacks/components/aws-cloudformation#operation-timeout) - `timeout`, its inheritance and the
  deprecated `timeout_in_minutes`.
- [Parameters](/stacks/components/aws-cloudformation#parameters) - value conversion, parameter files and
  `UsePreviousValue`.
- [Component directory structure](/stacks/components/aws-cloudformation#component-directory-structure) - where local
  templates and policies live.
- [Inline templates and templating](/stacks/components/aws-cloudformation#inline-templates-and-templating) - Go
  templates, YAML functions and short-form intrinsics in inline templates.
- [Keep the template in a file and still use YAML functions](/stacks/components/aws-cloudformation#keep-the-template-in-a-file-and-still-use-yaml-functions) -
  `!include ... | eval`, nested includes and dynamic references.
- [Included content is data](/functions/yaml/include#included-content-is-data) - the `!include` contract without
  `| eval`.
- [Rain directives](/migration/rain#rain-directives) - the native replacement for every Rain directive.
- [Parameter files and Rain config files](/migration/rain#parameter-files-and-rain-config-files) - reusing parameter
  files with `!include`.
- [Lifecycle hooks](/stacks/components/aws-cloudformation#lifecycle-hooks) - the CloudFormation hook events and when
  template-consuming commands read the template.
- [Asset packaging hooks](/stacks/components/aws-cloudformation#asset-packaging-hooks) - `archive` and `publish`
  steps for Lambda code.
- [Supported lifecycle events](/stacks/hooks#supported-lifecycle-events) and
  [Event validation and editions](/stacks/hooks#event-validation-and-editions) - registered events and what happens to
  an unknown one.
- [kind: steps hooks](/stacks/hooks#kind-steps-run-ordered-steps) - ordered steps inside a hook.
- [archive step](/steps/type/archive) and [publish step](/steps/type/publish) - packaging and uploading artifacts.
- [Deploy AWS CDK with lifecycle hooks](/tutorials/deploy-cdk-with-hooks) - the native CloudFormation track with a
  synthesis hook.
- [Stack auth](/stacks/auth) - component-level identities and defaults.
- [Component metadata](/stacks/components/component-metadata) - `metadata.component`, `inherits`, `type: abstract`
  and `locked`.

### CLI reference

- [describe component](/cli/commands/describe/component) - the merged sections of a CloudFormation component.
- [validate stacks](/cli/commands/validate/stacks) - schema validation of stack manifests.
- [describe config](/cli/commands/describe/config) - the merged `atmos.yaml`, including the CloudFormation base path.
- [doctor](/cli/commands/doctor) - migrating the deprecated region and timeout keys.

### Examples

- [cloudformation](/examples/cloudformation) - a component with a template file, parameters and hooks.
- [cdk-cloudformation](/examples/cdk-cloudformation) - a `path:` that points at a hook-generated template.
- [cloudformation-advanced](/examples/cloudformation-advanced) - the asset-packaging pattern with `archive` and
  `publish`.

## 2. The deploy lifecycle

### Docs

- [Execution controls](/cli/commands/aws/cloudformation#execution-controls) - `--identity`, `--dry-run`, `--ci` and
  `--skip-hooks`.
- [Bulk selection](/cli/commands/aws/cloudformation#bulk-selection) - `--all`, `--affected`, `--tags`, `--labels` and
  dependency order.
- [CI summaries](/cli/commands/aws/cloudformation#ci-summaries) - which verbs write job summaries.
- [Dry run](/stacks/components/aws-cloudformation#dry-run) - the static checks of `--dry-run`.
- [Component dependencies](/stacks/dependencies/components) - `dependencies.components` and ordering.
- [Retry policies](/policies/retries) - retrying CloudFormation SDK calls from CI.
- [CI configuration](/cli/configuration/ci) - `ci.enabled` and summary settings.

### CLI reference

- [render](/cli/commands/aws/cloudformation/render) - print the template, offline.
- [validate](/cli/commands/aws/cloudformation/validate) - the server-side `ValidateTemplate` check.
- [fmt](/cli/commands/aws/cloudformation/fmt) - format file templates, or check them with `--check`.
- [diff](/cli/commands/aws/cloudformation/diff) and [plan](/cli/commands/aws/cloudformation/plan) - preview through a
  temporary change set.
- [changeset](/cli/commands/aws/cloudformation/changeset) - the named change set verbs.
- [changeset create](/cli/commands/aws/cloudformation/changeset/create) - what is kept and what is deleted.
- [changeset execute](/cli/commands/aws/cloudformation/changeset/execute) - executing a reviewed change set.
- [changeset list](/cli/commands/aws/cloudformation/changeset/list) - the change sets of a component's stack.
- [changeset delete](/cli/commands/aws/cloudformation/changeset/delete) - deleting a named change set and its
  placeholder stack.
- [apply](/cli/commands/aws/cloudformation/apply) - how apply runs, confirmation, no-op and failed creates.
- [deploy](/cli/commands/aws/cloudformation/deploy) - apply with `--auto-approve` on by default.
- [delete](/cli/commands/aws/cloudformation/delete) - termination protection, missing stacks and `--retain-resources`.
- [atmos stack deploy](/cli/commands/stack/stack-deploy) - ordering across component kinds.
- [atmos stack plan](/cli/commands/stack/stack-plan) - planning CloudFormation components with the other kinds.
- [atmos stack destroy](/cli/commands/stack/stack-destroy) - destroying in reverse order, with approval arguments.
- [describe affected](/cli/commands/describe/affected) - how affected components are found for `--affected`.

### Examples

- [cloudformation](/examples/cloudformation) - `render`, `fmt`, `validate`, `plan`, `apply` and `delete` against a
  local emulator.
- [cdk-cloudformation](/examples/cdk-cloudformation) - preview, apply and named change sets of a synthesized template.

## 3. Outputs and data sharing

### Docs

- [!aws.cloudformation.output](/functions/yaml/aws.cloudformation.output) - forms, requirements, authentication and
  lookups.
- [atmos.Component with aws/cloudformation components](/functions/template/atmos.Component#using-atmoscomponent-with-awscloudformation-components) -
  `.outputs` for CloudFormation producers.
- [Caching the result of atmos.Component](/functions/template/atmos.Component#caching-the-result-of-atmoscomponent-function) -
  the per-command cache.
- [Output references](/stacks/components/aws-cloudformation#output-references) - the producer's identity rule.
- [Sharing state](/stacks/sharing-state) - choosing between output functions, templates and stores.
- [Masking](/cli/configuration/settings/mask) - presentation masking and `--mask=false`.

### CLI reference

- [output](/cli/commands/aws/cloudformation/output) - one key, formats, bulk documents and `--uppercase`.
- [Stack state](/cli/commands/aws/cloudformation/output#stack-state) and
  [Masking](/cli/commands/aws/cloudformation/output#masking) - not-deployed statuses and NoEcho masking.
- [list](/cli/commands/aws/cloudformation/list) - AWS stacks annotated as managed or unmanaged.
- [tree](/cli/commands/aws/cloudformation/tree) - the nested-stack tree of a deployed stack.
- [atmos list components](/cli/commands/list/components) - configured components, without AWS calls.

### Examples

- [cloudformation](/examples/cloudformation) - deploy the demo to the local emulator, then read it with `output`,
  `list` and `tree`.

## 4. StackSets and multi-account

### Docs

- [Delivery targets](/stacks/components/aws-cloudformation#delivery-targets) - the four target kinds and target
  selection.
- [StackSet targets](/stacks/components/aws-cloudformation#stackset-targets) - `accounts`, `regions`,
  `permission_model` and the role settings.
- [Target authentication](/stacks/components/aws-cloudformation#target-authentication) - `auth` on a target and the
  CLI override.
- [Identity by operation](/stacks/components/aws-cloudformation#identity-by-operation) - which identity each operation
  uses.
- [Target validation](/stacks/components/aws-cloudformation#validation) - static checks of target `auth` and direct
  targets.
- [Disabling authentication](/stacks/components/aws-cloudformation#disabling-authentication) - `--identity=false`.
- [Stack auth](/stacks/auth) and [Auth configuration](/cli/configuration/auth) - the identities targets refer to.

### CLI reference

- [stackset](/cli/commands/aws/cloudformation/stackset) - the StackSet verbs and their configuration.
- [Target resolution](/cli/commands/aws/cloudformation/stackset#target-resolution) - which verbs resolve a StackSet
  target.
- [stackset create](/cli/commands/aws/cloudformation/stackset/create) - the StackSet and its initial instances.
- [stackset update](/cli/commands/aws/cloudformation/stackset/update) - updating existing instances.
- [stackset delete](/cli/commands/aws/cloudformation/stackset/delete) - instances first, then the StackSet.
- [stackset instances](/cli/commands/aws/cloudformation/stackset/instances) - listing stack instances.
- [apply](/cli/commands/aws/cloudformation/apply) - `--target` and publish-only targets.

## 5. Operations

### Docs

- [Operation timeout](/stacks/components/aws-cloudformation#operation-timeout) - the deadline and the default wait
  limits.
- [Retry policies](/policies/retries) - events, failure input and retry settings.
- [Events](/policies/retries#events), [Failure input](/policies/retries#failure-input) and
  [SDK execution boundaries](/policies/retries#sdk-execution-boundaries) - how CloudFormation SDK calls are retried.
- [Policy configuration](/policies/configuration) - where retry policies live.
- [Component retry](/stacks/components/terraform/retry) - the subprocess `retry` block, for contrast.
- [Reacting to success or failure](/stacks/hooks#reacting-to-success-or-failure) - `when:` on after hooks.

### CLI reference

- [drift](/cli/commands/aws/cloudformation/drift) - the drift verbs.
- [drift detect](/cli/commands/aws/cloudformation/drift/detect) - starting a detection and `--fail-on-drift`.
- [drift describe](/cli/commands/aws/cloudformation/drift/describe) - reading the last results.
- [logs](/cli/commands/aws/cloudformation/logs) - event history, `--chart` and `--follow`.
- [watch](/cli/commands/aws/cloudformation/watch) - waiting for an operation to finish.
- [get](/cli/commands/aws/cloudformation/get) - reading the deployed stack.
- [get template](/cli/commands/aws/cloudformation/get/template) - the processed and the original template.
- [get policy](/cli/commands/aws/cloudformation/get/policy) - the enforced stack policy.

### Examples

- [cloudformation](/examples/cloudformation) - a stack to deploy to the local emulator and then inspect with `logs`,
  `watch` and `get`.

## 6. Backend and sources

### Docs

- [S3 targets](/stacks/components/aws-cloudformation#s3-targets) - bucket, prefix and object keys.
- [Automatic bucket provisioning](/stacks/components/aws-cloudformation#automatic-bucket-provisioning) - which
  commands create a missing bucket.
- [Choosing the packaging bucket](/stacks/components/aws-cloudformation#choosing-the-packaging-bucket) - the selection
  order and `packaging`.
- [Source provisioning](/stacks/components/aws-cloudformation#source-provisioning) - source formats and fields.
- [Private S3 sources](/stacks/components/aws-cloudformation#private-s3-sources) - authenticated downloads.
- [Caching and refresh](/stacks/components/aws-cloudformation#caching-and-refresh) - `source.ttl`.
- [Component directories](/stacks/components/aws-cloudformation#component-directories) and
  [Workdirs](/stacks/components/aws-cloudformation#workdirs) - where sources are downloaded.
- [Source-based version pinning](/design-patterns/version-management/source-based-versioning) - pinning template
  versions per environment.

### CLI reference

- [backend](/cli/commands/aws/cloudformation/backend) - target resolution, dry run and automatic provisioning.
- [backend create](/cli/commands/aws/cloudformation/backend/create) - creating or reconciling the bucket.
- [backend describe](/cli/commands/aws/cloudformation/backend/describe) - the existence check.
- [backend update](/cli/commands/aws/cloudformation/backend/update) - the shared create-or-update path.
- [backend delete](/cli/commands/aws/cloudformation/backend/delete) - deleting the bucket with `--force`.
- [backend list](/cli/commands/aws/cloudformation/backend/list) - every S3 target of a component.
- [source](/cli/commands/aws/cloudformation/source) - automatic provisioning and the source verbs.
- [source pull](/cli/commands/aws/cloudformation/source/pull) - downloading a source explicitly.
- [source describe](/cli/commands/aws/cloudformation/source/describe) and
  [source list](/cli/commands/aws/cloudformation/source/list) - inspecting source configuration.
- [source delete](/cli/commands/aws/cloudformation/source/delete) - removing a download.

### Examples

- [cloudformation-advanced](/examples/cloudformation-advanced) - an artifact bucket deployed as its own
  CloudFormation component, and a `publish` step that uploads to it through a named target.
