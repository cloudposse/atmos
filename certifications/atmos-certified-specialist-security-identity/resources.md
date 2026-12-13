# Resources

Study links for the Atmos Certified Specialist - Security & Identity (ACS-SEC-001), organized by exam domain in the
same order as the exam guide. Each domain lists the atmos.tools docs pages first, then runnable examples from the Atmos
repository, then the GitHub sources behind the behavior. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It
assumes the Associate material, so the links here go deeper: identity chains across clouds, credential storage, state
access between accounts, secrets, policies and supply-chain evidence. When a docs page and your own `atmos` run
disagree, trust the run and check the source. A few auth pages still show old kind names such as `aws-sso`; the
registered kinds are listed on the providers and identities pages.

## General

Refresh the Associate material first, then use the auth, secrets and policy references as the backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Atmos Certified Architect - Professional resources](/certifications/atmos-certified-architect-professional/resources) -
  optional background on identity topology, backends and where validation runs at platform scale.
- [Auth configuration](/cli/configuration/auth) - the entry point to providers, identities, integrations and the
  keyring.
- [Secrets configuration](/cli/configuration/secrets) - the two secret backend tracks and how declarations work.
- [Policies](/policies) - the policy system: input kinds, actions and where each gate runs.
- [Validating](/validation/validating) - JSON Schema, OPA and EditorConfig validation at a glance.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.
- [Environment variables](/cli/environment-variables) - every `ATMOS_*` variable, including the auth, keyring, mask
  and policy ones.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - condensed, task-focused references for each Atmos subsystem.
- [atmos-auth skill](/ai/skills/atmos-auth) - a condensed reference for providers, identities, chaining and the auth
  commands.

## 1. Atmos Auth: providers and identities

### Docs

- [Auth configuration](/cli/configuration/auth) - the `auth` section, integrations, disabling auth and the related
  environment variables.
- [GitHub STS integration](/cli/configuration/auth#github-sts-atmos-pro) - mint short-lived GitHub tokens through
  Atmos Pro and hand them to later workflow steps.
- [Auth providers](/cli/configuration/auth/providers) - IAM Identity Center, SAML, GitHub OIDC, Azure, GCP and Atmos
  Pro providers with their required fields.
- [Sovereign clouds](/cli/configuration/auth/providers#sovereign-clouds-gcc-high-china) - `cloud_environment` for
  Azure Government and Azure China.
- [Auth identities](/cli/configuration/auth/identities) - every identity kind, `via` chaining, sessions and
  component-level overrides.
- [Credential process identity](/cli/configuration/auth/identities#credential-process) - external helpers such as
  aws-vault or corporate SAML tools as an identity.
- [Identity chaining](/cli/configuration/auth/identities#identity-chaining) - provider to identity to identity chains
  and cycle detection.
- [Stack auth](/stacks/auth) - `auth` at the stack, component-type and component level.
- [Default identity precedence](/stacks/auth#default-identity-precedence) - which default survives across layers and
  what happens with two defaults.
- [Credential realm isolation](/stacks/auth#credential-realm-isolation) - `auth.realm`, `ATMOS_AUTH_REALM` and the
  naming rules.
- [Keyring](/cli/configuration/auth/keyring) - `system`, `file` and `memory` credential storage.
- [Auth logs](/cli/configuration/auth/logs) - auth-specific log levels.
- [Required identities](/cli/configuration/auth/required) - secondary identities authenticated automatically for
  provider aliases.
- [auth usage](/cli/commands/auth/usage) - the `atmos auth` command family and `--identity=false`.
- [auth login](/cli/commands/auth/login) - identity selection order, `--tags` and the bare `--identity` picker.
- [auth whoami](/cli/commands/auth/whoami) - exit codes for scripted credential checks.
- [auth list](/cli/commands/auth/list) - providers and identities with redacted secrets.
- [auth validate](/cli/commands/auth/validate) - offline validation of `atmos.yaml` and, with `--stack`, of merged
  stack auth.
- [auth logout](/cli/commands/auth/logout) - identity, provider and keychain logout.
- [auth env](/cli/commands/auth/env) - export identity variables to a shell or to `$GITHUB_ENV`.
- [auth exec](/cli/commands/auth/exec) - run one command with identity credentials, signals and exit codes.
- [auth shell](/cli/commands/auth/shell) - an authenticated subshell and its environment.
- [auth console](/cli/commands/auth/console) - a signed-in cloud web console URL and session durations.
- [auth user configure](/cli/commands/auth/user/configure) - store IAM user keys for `aws/user` identities.
- [Azure authentication](/tutorials/azure-authentication) - Azure providers, subscriptions and Terraform environment
  variables end to end.
- [GitHub Actions authentication](/integrations/github-actions/authentication) - OIDC from workflows without a login
  step.
- [Centralized auth configuration](/tutorials/centralized-auth-config) - one private repository of auth config imported
  by every project.
- [Migrating from Leapp](/tutorials/migrating-from-leapp) - map Leapp sessions to providers and identities.
- [Imports configuration](/cli/configuration/imports) - string versus object imports, `skip_if_missing` and import
  caching.

### Examples

- [demo-auth](/examples/demo-auth) - an `auth` section with `github/oidc`, `aws/saml` and `aws/iam-identity-center`
  providers, validated without cloud access.
- [config-profiles](/examples/config-profiles) - a shared base configuration with profiles for local use and CI.

### GitHub sources

- [pkg/auth](https://github.com/cloudposse/atmos/tree/main/pkg/auth) - the auth manager, providers, identities and
  credential handling.
- [pkg/auth/registry/builtins.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/registry/builtins.go) - the
  registered provider and identity kinds.
- [pkg/auth/providers](https://github.com/cloudposse/atmos/tree/main/pkg/auth/providers) - SSO, SAML, GitHub OIDC,
  Azure, GCP and Atmos Pro providers.
- [pkg/auth/identities](https://github.com/cloudposse/atmos/tree/main/pkg/auth/identities) - permission set, assume
  role, assume root, user, ambient, credential process, Azure and Atmos Pro identities.
- [pkg/auth/validation/validator.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/validation/validator.go) -
  offline checks: provider references, cycles and log levels.
- [pkg/auth/config_helpers.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/config_helpers.go) - how stack
  and component auth merge with the global configuration and default markers.
- [pkg/auth/manager_chain.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/manager_chain.go) - chain
  resolution and validation before authentication.
- [pkg/auth/hooks.go](https://github.com/cloudposse/atmos/blob/main/pkg/auth/hooks.go) - authentication before
  Terraform runs, primary and required identities.
- [pkg/auth/credentials](https://github.com/cloudposse/atmos/tree/main/pkg/auth/credentials) - keyring backend
  selection and fallbacks.
- [pkg/keyring](https://github.com/cloudposse/atmos/tree/main/pkg/keyring) - the encrypted file keyring.
- [pkg/auth/realm](https://github.com/cloudposse/atmos/tree/main/pkg/auth/realm) - realm precedence and naming rules.
- [pkg/auth/cloud/aws](https://github.com/cloudposse/atmos/tree/main/pkg/auth/cloud/aws) - Atmos-managed AWS files
  and the environment prepared for subprocesses.
- [pkg/auth/cloud/azure](https://github.com/cloudposse/atmos/tree/main/pkg/auth/cloud/azure) - Azure environment
  variables and cloud environments.
- [cmd/auth](https://github.com/cloudposse/atmos/tree/main/cmd/auth) - the `atmos auth` subcommands.

## 2. Profiles and tool credentials

### Docs

- [Profiles](/cli/configuration/profiles) - profile discovery, precedence, activation and the identity-to-profile
  suggestion.
- [profile usage](/cli/commands/profile/usage) - the `atmos profile` command family.
- [profile list](/cli/commands/profile/profile-list) - list discovered profiles and their locations.
- [profile show](/cli/commands/profile/profile-show) - show one profile's location, files and metadata.
- [aws credential-process](/cli/commands/aws/credential-process) - serve Atmos identities to the AWS CLI and SDKs.
- [aws ecr login](/cli/commands/aws/ecr-login) - ECR and ECR Public login by integration, identity or registry.
- [aws eks token](/cli/commands/aws/eks-token) - the ExecCredential token kubectl calls.
- [aws eks update-kubeconfig](/cli/commands/aws/eks/update-kubeconfig) - kubeconfig modes, including integration and
  identity mode.
- [azure acr login](/cli/commands/azure/acr-login) - ACR login, integrations and cross-tenant registries.
- [azure aks update-kubeconfig](/cli/commands/azure/aks/update-kubeconfig) - AKS kubeconfig from an Azure identity.
- [azure aks token](/cli/commands/azure/azure-aks-token) - the Entra ID token for AKS.
- [gcp gke](/cli/commands/gcp/gke) - GKE kubeconfig with tokens supplied by Atmos.
- [gcp gke token](/cli/commands/gcp/gke/token) - the token command the GKE kubeconfig calls.
- [ECR authentication](/tutorials/ecr-authentication) - ECR integrations, Docker config and credential helpers.
- [EKS kubeconfig authentication](/tutorials/eks-kubeconfig-authentication) - EKS integrations, the Atmos kubeconfig
  and IAM permissions.

### Examples

- [config-profiles](/examples/config-profiles) - profile directories that override `atmos.yaml` for different uses.
- [demo-auth](/examples/demo-auth) - identities a profile or credential process can serve.

### GitHub sources

- [pkg/config/profiles.go](https://github.com/cloudposse/atmos/blob/main/pkg/config/profiles.go) - active profile
  selection and loading of profile files.
- [pkg/profile](https://github.com/cloudposse/atmos/tree/main/pkg/profile) - profile discovery locations and
  precedence.
- [cmd/profile](https://github.com/cloudposse/atmos/tree/main/cmd/profile) - the `profile list` and `profile show`
  commands.
- [cmd/aws/credential_process.go](https://github.com/cloudposse/atmos/blob/main/cmd/aws/credential_process.go) - the
  credential process command and its identity resolution.
- [pkg/auth/cloud/aws/credentialprocess](https://github.com/cloudposse/atmos/tree/main/pkg/auth/cloud/aws/credentialprocess) -
  cache reuse and `--min-validity`.
- [pkg/auth/integrations](https://github.com/cloudposse/atmos/tree/main/pkg/auth/integrations) - ECR, EKS, ACR, AKS,
  GKE and GitHub STS integrations.
- [cmd/aws](https://github.com/cloudposse/atmos/tree/main/cmd/aws), [cmd/azure](https://github.com/cloudposse/atmos/tree/main/cmd/azure)
  and [cmd/gcp](https://github.com/cloudposse/atmos/tree/main/cmd/gcp) - the cloud tool-credential commands.
- [atmos-profiles skill](/ai/skills/atmos-profiles) - condensed reference for profiles.
- [atmos-aws-ecr skill](/ai/skills/atmos-aws-ecr) - condensed reference for ECR login.
- [atmos-aws-eks skill](/ai/skills/atmos-aws-eks) - condensed reference for EKS kubeconfig and tokens.

## 3. State access and cross-account permissions

### Docs

- [Backends](/components/terraform/backends) - backend configuration and the generated backend file.
- [Backend (stacks)](/stacks/backend) - `backend_type`, `backend` and `remote_state_backend` in manifests.
- [provision.backend](/stacks/components/provision/backend) - automatic backend provisioning, secure defaults and the
  required IAM permissions.
- [terraform backend](/cli/commands/terraform/terraform-backend) - create, list, describe, update and delete backends,
  and which identity each subcommand uses.
- [Configure the Terraform backend](/quick-start/advanced/configure-terraform-backend) - the quick-start walkthrough of
  backend setup.
- [!terraform.state](/functions/yaml/terraform.state) - direct backend reads and their credential precedence.
- [!terraform.output](/functions/yaml/terraform.output) - outputs through Terraform and the target's `env`.
- [Remote State](/components/terraform/remote-state) - reading another component's state from Terraform code.
- [Remote state (stacks)](/stacks/remote-state) - `remote_state_backend` settings for read-only access.
- [describe stacks](/cli/commands/describe/stacks) - per-stack identities for state reads, `--skip` and error modes.
- [Providers (stacks)](/stacks/providers) - the `providers` section and per-component provider roles.
- [Providers](/components/terraform/providers) - provider configuration and aliases from stacks.
- [Stores configuration](/cli/configuration/stores) - store identities and the SSM read and write roles.

### Examples

- [backend-provisioning](/examples/backend-provisioning) - provision and manage an S3 state backend with
  `atmos terraform backend` against a local AWS sandbox.
- [auth-stores](/examples/auth-stores) - stores that authenticate with named Atmos identities.
- [planfile-store-identity](/examples/planfile-store-identity) - a planfile store with its own identity, independent
  of the component's identity.

### GitHub sources

- [pkg/provisioner/backend](https://github.com/cloudposse/atmos/tree/main/pkg/provisioner/backend) - S3 and azurerm
  backend provisioning.
- [pkg/provisioner/backend_hook.go](https://github.com/cloudposse/atmos/blob/main/pkg/provisioner/backend_hook.go) -
  the automatic provisioning hook before `terraform init`.
- [cmd/terraform/backend](https://github.com/cloudposse/atmos/tree/main/cmd/terraform/backend) - the
  `atmos terraform backend` subcommands and their authentication.
- [internal/terraform_backend/terraform_backend_s3.go](https://github.com/cloudposse/atmos/blob/main/internal/terraform_backend/terraform_backend_s3.go) -
  S3 state reads: role selection and the target `env` whitelist.
- [internal/terraform_backend](https://github.com/cloudposse/atmos/tree/main/internal/terraform_backend) - state
  readers for every backend type.
- [internal/exec/yaml_func_terraform_state.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/yaml_func_terraform_state.go) -
  the `!terraform.state` function and degraded reads.
- [internal/exec/deferred_auth.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/deferred_auth.go) -
  per-target-stack authentication during describe.
- [pkg/component/terraform/provider.go](https://github.com/cloudposse/atmos/blob/main/pkg/component/terraform/provider.go) -
  writing and removing `providers_override.tf.json`.
- [pkg/store/providers/aws_ssm_param_store.go](https://github.com/cloudposse/atmos/blob/main/pkg/store/providers/aws_ssm_param_store.go) -
  SSM read and write roles, key layout and decryption.
- [atmos-terraform skill](/ai/skills/atmos-terraform) - condensed reference for Terraform commands and backends.

## 4. Secrets and stores

### Docs

- [Secrets configuration](/cli/configuration/secrets) - secret stores, SOPS providers, declarations and migration from
  `!store`.
- [Secret scopes](/cli/configuration/secrets#secret-scopes) - instance, stack and global scope and how position
  decides them.
- [secret usage](/cli/commands/secret/usage) - the `atmos secret` command family.
- [secret init](/cli/commands/secret/init) - initialize declared secrets, interactively or from a file.
- [secret keygen](/cli/commands/secret/keygen) - generate an age key for a SOPS vault.
- [secret set](/cli/commands/secret/set) - write one declared secret.
- [secret get](/cli/commands/secret/get) - read one declared secret.
- [secret list](/cli/commands/secret/list) - declaration status without reading values.
- [secret delete](/cli/commands/secret/delete) - remove a secret value.
- [secret import](/cli/commands/secret/import) - adopt values from a file or from a legacy `!store` location.
- [secret push](/cli/commands/secret/push) - upload a file of values, strictly.
- [secret pull](/cli/commands/secret/pull) - download values to a local file for development.
- [secret validate](/cli/commands/secret/validate) - fail CI when required secrets are missing.
- [!secret](/functions/yaml/secret) - read a declared secret, with `path`, `raw` and `default`.
- [secret exec](/cli/commands/secret/exec) - run a command with declared secrets in its environment.
- [secret shell](/cli/commands/secret/shell) - an interactive shell with declared secrets.
- [Stores configuration](/cli/configuration/stores) - store kinds, secret stores, key layout and backend options.
- [Secret stores](/cli/configuration/stores#secret-stores) - what `secret: true` changes for a store.
- [store usage](/cli/commands/store/usage) - the `atmos store` commands and how keys are built.
- [store set](/cli/commands/store/set) - write a value, scoped by stack and component.
- [store get](/cli/commands/store/get) - read a value with the same scope used to write it.
- [store list](/cli/commands/store/list) - enumerate keys where the backend allows it.
- [store delete](/cli/commands/store/delete) - delete a value.
- [!store](/functions/yaml/store) - read values that components published, with `default` and `query`.
- [!store.get](/functions/yaml/store.get) - read a value by exact key.
- [Using stores](/stacks/sharing-state/stores) - publishing outputs to stores and reading them back.
- [Masking](/cli/configuration/settings/mask) - masking settings, custom patterns and literals, and the effect of
  turning masking off.

### Examples

- [sops-secrets](/examples/sops-secrets) - the full declarative secrets lifecycle with a SOPS age backend and no cloud
  credentials.
- [onepassword-secrets](/examples/onepassword-secrets) - declarative secrets backed by 1Password against a local mock.
- [secrets-masking](/examples/secrets-masking) - built-in and custom masking in terminal output.
- [auth-stores](/examples/auth-stores) - stores that authenticate with Atmos identities.

### GitHub sources

- [pkg/secrets](https://github.com/cloudposse/atmos/tree/main/pkg/secrets) - declarations, scopes, resolution and
  import.
- [cmd/secret](https://github.com/cloudposse/atmos/tree/main/cmd/secret) - the `atmos secret` subcommands.
- [pkg/store](https://github.com/cloudposse/atmos/tree/main/pkg/store) - store providers and the store registry.
- [pkg/store/registry.go](https://github.com/cloudposse/atmos/blob/main/pkg/store/registry.go) - how stores are built,
  skipped or rejected as secret backends.
- [pkg/store/deferred](https://github.com/cloudposse/atmos/tree/main/pkg/store/deferred) - `!store` lookups, defaults
  and authentication errors.
- [cmd/store](https://github.com/cloudposse/atmos/tree/main/cmd/store) - the `atmos store` subcommands.
- [pkg/function/parser/parser.go](https://github.com/cloudposse/atmos/blob/main/pkg/function/parser/parser.go) -
  argument and option parsing for `!secret` and `!store`.
- [pkg/io/masker.go](https://github.com/cloudposse/atmos/blob/main/pkg/io/masker.go) - the masker and its replacement
  text.
- [pkg/io/global.go](https://github.com/cloudposse/atmos/blob/main/pkg/io/global.go) - built-in patterns, environment
  secrets and custom pattern checks.
- [atmos-secrets skill](/ai/skills/atmos-secrets) - condensed reference for declarative secrets.
- [atmos-stores skill](/ai/skills/atmos-stores) - condensed reference for stores.

## 5. Policies and validation

### Docs

- [Policies](/policies) - input kinds, actions and where each gate runs.
- [Policy configuration](/policies/configuration) - `policy.d/`, `ATMOS_POLICY_DIR`, discovery and the document
  schema.
- [Sources](/policies/sources) - `on: source` rules and `allowed_roots`.
- [Inputs](/policies/inputs) - expression variables, the input of each kind and missing values.
- [Context](/policies/context) - environment, runtime and time facts, and schedule and version checks.
- [Admission](/policies/admission) - `function`, `command`, `component.command` and `auth` rules, exit code 77.
- [Destroy detection](/policies/admission#destroy-detection) - how the `destroy` input is derived.
- [Approvals](/policies/approvals) - GitHub review requirements and how reviews are verified.
- [Affected](/policies/affected) - rules over `describe affected` before and after objects.
- [CI](/policies/ci) - the CI snapshot, `required_ci` and the fork pull request rule.
- [Hooks](/policies/hooks) - governing hooks selected by `on: operation` rules.
- [Terraform plan](/policies/terraform-plan) - rules over saved plans and when they run.
- [Terraform policy checks](/tutorials/terraform-policy-checks) - migrating plan wrappers and OPA checks to native
  plan policies.
- [Validation engines](/policies/validation-engines) - CEL, Starlark, OPA, JSON Schema and file checks.
- [Starlark](/policies/starlark) - Starlark rule bodies and their limits.
- [Plugins](/policies/plugins) - source and package phases for plugin rules.
- [Retries](/policies/retries) - `action: retry` on error events and retry budgets.
- [Examples](/policies/examples) - ready-made rules for common guardrails.
- [Library](/policies/library) - the policy library with tested scenarios and a field explorer.
- [atmos policy](/cli/commands/policy) - `list`, `check`, `schema`, `test` and `--explain`.
- [Validating](/validation/validating) - the validation overview.
- [JSON Schema validation](/validation/json-schema) - schema checks for component configuration.
- [OPA validation](/validation/opa) - Rego policies attached with `settings.validation`.
- [validate component](/cli/commands/validate/component) - ad hoc and configured component validation flags.
- [Terraform variables](/validation/terraform-variables) - `tf_cli_vars` and `env_tf_cli_vars` in OPA input.
- [validate usage](/cli/commands/validate/usage) - the aggregate `atmos validate` command and `--affected`.
- [validate stacks](/cli/commands/validate/stacks) - manifest validation against the manifest schema.
- [validate schema](/cli/commands/validate/schema) - custom schema entries and the built-in config check.
- [validate editorconfig](/cli/commands/validate/editorconfig) - EditorConfig checks and their flags.
- [EditorConfig validation](/validation/editorconfig-validation) - the EditorConfig guide.
- [Schemas configuration](/cli/configuration/schemas) - schema base paths and pinning the manifest schema.
- [Validate configuration](/cli/configuration/validate) - `validate.editorconfig` settings in `atmos.yaml`.

### Examples

- [policies](/examples/policies) - inspect and test a policy, then see it block a destructive command without
  Terraform or cloud credentials.
- [demo-opa](/examples/demo-opa) - OPA policies that validate a component before it is provisioned.
- [demo-schemas](/examples/demo-schemas) - JSON Schema validation of YAML files.
- [hooks-checkov](/examples/hooks-checkov) - a plan hook that runs Checkov and summarizes SARIF findings.

### GitHub sources

- [pkg/policy](https://github.com/cloudposse/atmos/tree/main/pkg/policy) - the policy engine, loading and engines.
- [pkg/policy/planfile](https://github.com/cloudposse/atmos/tree/main/pkg/policy/planfile) - saved-plan extraction and
  the plan guard.
- [pkg/policy/recovery](https://github.com/cloudposse/atmos/tree/main/pkg/policy/recovery) - retry policy evaluation.
- [pkg/hooks/policy.go](https://github.com/cloudposse/atmos/blob/main/pkg/hooks/policy.go) - policy-selected hook
  requirements.
- [cmd/policy](https://github.com/cloudposse/atmos/tree/main/cmd/policy) - the `atmos policy` commands.
- [pkg/datafetcher/schema/policy](https://github.com/cloudposse/atmos/tree/main/pkg/datafetcher/schema/policy) - the
  JSON Schema of policy documents.
- [internal/exec/validate_component.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_component.go) -
  component validation with JSON Schema and OPA.
- [internal/exec/validate_utils.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_utils.go) -
  the OPA query, module loading and timeouts.
- [internal/exec/validate_schema.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_schema.go) -
  `atmos validate schema`.
- [internal/exec/validate_stacks.go](https://github.com/cloudposse/atmos/blob/main/internal/exec/validate_stacks.go) -
  `atmos validate stacks`.
- [pkg/datafetcher/schema/atmos/manifest/1.0.json](https://github.com/cloudposse/atmos/blob/main/pkg/datafetcher/schema/atmos/manifest/1.0.json) -
  the stack manifest schema, including `settings.validation` entries.
- [atmos-validation skill](/ai/skills/atmos-validation) - condensed reference for validation.
- [atmos-hooks skill](/ai/skills/atmos-hooks) - condensed reference for hooks.

## 6. Security and compliance analysis, supply chain

### Docs

- [aws security](/cli/commands/aws/security) - the AWS security command group.
- [aws security analyze](/cli/commands/aws/security/analyze) - findings mapped to components and stacks, filters and
  output formats.
- [AWS security configuration](/cli/configuration/aws/security) - `aws.security`: identity, region, tag mapping and
  frameworks.
- [aws compliance](/cli/commands/aws/compliance) - the compliance command group.
- [aws compliance report](/cli/commands/aws/compliance/report) - framework reports from Security Hub standards.
- [sbom](/cli/commands/sbom/usage) - `atmos sbom generate`: formats, scopes, NTIA mode and upload.
- [atmos.sbom](/functions/automation/atmos.sbom) - run SBOM generation from an automation script.
- [Artifacts](/artifacts) - versioned artifacts and their repositories.
- [artifacts usage](/cli/commands/artifacts/usage) - the `atmos artifacts` command family and evidence model.
- [artifacts sign](/cli/commands/artifacts/sign) - keyless signing of an immutable digest.
- [artifacts verify](/cli/commands/artifacts/verify) - require a trusted, valid signature.
- [artifacts inspect](/cli/commands/artifacts/inspect) - metadata and signature evidence without the payload.
- [Artifacts configuration](/cli/configuration/artifacts) - repositories and the global and per-repository trust
  policy.

### Examples

- [artifacts](/examples/artifacts) - publish, list and restore an artifact in a local repository.
- [hooks-trivy](/examples/hooks-trivy) - a plan hook that runs `trivy config` and summarizes SARIF findings.
- [hooks-kics](/examples/hooks-kics) - a plan hook that runs KICS and summarizes SARIF findings.

### GitHub sources

- [pkg/aws/security](https://github.com/cloudposse/atmos/tree/main/pkg/aws/security) - finding fetch, component
  mapping, output formats and compliance scoring.
- [cmd/aws/security](https://github.com/cloudposse/atmos/tree/main/cmd/aws/security) - the `analyze` command.
- [cmd/aws/compliance](https://github.com/cloudposse/atmos/tree/main/cmd/aws/compliance) - the `report` command.
- [pkg/sbom](https://github.com/cloudposse/atmos/tree/main/pkg/sbom) - SBOM evidence collection and rendering.
- [cmd/sbom](https://github.com/cloudposse/atmos/tree/main/cmd/sbom) - the `sbom generate` command.
- [pkg/artifact](https://github.com/cloudposse/atmos/tree/main/pkg/artifact) - artifact repositories, signing and
  verification.
- [pkg/artifact/policy.go](https://github.com/cloudposse/atmos/blob/main/pkg/artifact/policy.go) - how global and
  repository trust sets combine.
- [pkg/artifact/config/verification.go](https://github.com/cloudposse/atmos/blob/main/pkg/artifact/config/verification.go) -
  verification settings and the no-weakening rule.
- [cmd/artifacts](https://github.com/cloudposse/atmos/tree/main/cmd/artifacts) - the `atmos artifacts` subcommands.
- [atmos-aws-security skill](/ai/skills/atmos-aws-security) - condensed reference for security finding analysis.
- [atmos-aws-compliance skill](/ai/skills/atmos-aws-compliance) - condensed reference for compliance reports.
- [atmos-sbom skill](/ai/skills/atmos-sbom) - condensed reference for SBOM generation.
