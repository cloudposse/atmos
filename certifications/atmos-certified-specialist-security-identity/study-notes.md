# Study Notes

These notes teach the 28 objectives of the Atmos Certified Specialist - Security & Identity (ACS-SEC-001), domain by
domain and in objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material is
assumed: when a section needs a basic fact, it gets a one-line reminder and the notes move on to identity chains,
credential flows, failure modes and the checks that catch them. Where a docs page and the binary disagree, these notes
describe what the binary and its source do. Read the linked docs pages for each section, and try the offline checks
(`atmos auth validate`, `atmos describe component`, `atmos validate`, `atmos policy check`) on one of the
[example projects](/examples).

## 1. Atmos Auth: providers and identities (30%)

### 1.1 Auth in `atmos.yaml` and in stacks

Atmos Auth has two building blocks:

| Block | Question it answers | Examples |
|---|---|---|
| **Provider** | How do you sign in? | `aws/iam-identity-center`, `aws/saml`, `github/oidc`, `azure/oidc`, `gcp/adc`, `atmos/pro` |
| **Identity** | What do you become? | `aws/permission-set`, `aws/assume-role`, `azure/subscription`, `gcp/service-account` |

An identity gets its credentials from a provider (`via.provider`) or from another identity (`via.identity`). The
`auth` section also holds `integrations` (ECR, EKS, GKE, GitHub tokens), `keyring`, `logs` and `realm`.

```yaml
# atmos.yaml
auth:
  providers:
    acme-sso:
      kind: aws/iam-identity-center
      region: us-east-2
      start_url: https://acme-example.awsapps.com/start
  identities:
    core-admin:
      kind: aws/permission-set
      default: true
      via: { provider: acme-sso }
      principal: { name: PlatformAdmin, account: { name: core-identity } }
    prod-deploy:
      kind: aws/assume-role
      via: { identity: core-admin }
      principal: { assume_role: "arn:aws:iam::444455556666:role/TerraformDeploy" }
```

**Where `auth` can live in stacks.** Top-level `auth` in a stack manifest applies to every `terraform`, `helmfile`,
`packer`, `ansible`, `kubernetes`, `helm` and `aws/cloudformation` component of the stack (not `container` or
`emulator`); a component-type section (`terraform: auth:`) applies to that type; a component's `auth` applies to it
alone. A component entry with the same name as a global identity is deep merged into it, field by field:

```yaml
# stacks/prod.yaml
components:
  terraform:
    route53:
      auth:
        identities:
          prod-deploy:
            principal: { assume_role: "arn:aws:iam::444455556666:role/DnsDeploy" }
```

`route53` keeps `kind: aws/assume-role` and `via.identity: core-admin` from `atmos.yaml` and gets the new role. Other
components in the same stack keep the global role. A component can also define a complete new identity (kind, via,
principal); it then exists only in that component's merged auth, not in its neighbors.

**Default identity markers.** `identities.<name>: {default: true}` in a stack layer selects an existing identity:

- The name must exist in the active global configuration (`atmos.yaml` or the active profile). An unknown name is an
  error ("Component default identity ... is not defined") in `atmos auth validate --stack` and in the component's
  run, but `atmos validate stacks` passes. An unknown name with `default: false` is silently dropped.
- Names match case-insensitively: `CORE-ADMIN: {default: true}` selects `core-admin`.
- `default: false` on a global default demotes it for that component only.

**Default precedence.** A component-level default beats a component-type default, which beats a stack-level default,
so exactly one default survives. Through `metadata.inherits`, the derived component's marker wins and the inherited
one becomes `default: false`; a sibling that inherits the same base without its own marker keeps the base default.

Two defaults at the same level conflict: a terminal prompts, a run without one fails and hints `--identity=<name>`.
Atmos never falls back to the SDK default credential chain (it could target the wrong account), and `atmos auth
validate` does not report the duplicate. With no default and no `--identity`, a run without a terminal fails with
"no default identity" before Terraform starts.

**Choosing the identity for one run.** `--identity=<name>` or `ATMOS_IDENTITY=<name>` beats every `default: true`.
`--profile` selects a configuration profile, not an identity, and `required: true` never makes an identity primary.
`--identity=false` (also `0`, `no`, `off`) turns Atmos Auth off so the cloud SDKs use their own credential chain.

**Credential realms** isolate cached credentials between projects that reuse identity names. Set `auth.realm` or
`ATMOS_AUTH_REALM`; the environment variable wins. Realm values use lowercase letters, digits, `-` and `_` (at most 64
characters, no leading, trailing or doubled separators). Changing the realm hides previously cached credentials, so
users log in again.

See [Auth configuration](/cli/configuration/auth), [Stack auth](/stacks/auth),
[Default Identity Precedence](/stacks/auth#default-identity-precedence) and
[Credential Realm Isolation](/stacks/auth#credential-realm-isolation).

### 1.2 AWS kinds and identity chains

Only these AWS kinds are registered. Any other spelling, such as `aws-sso` or a bare `aws`, fails
`atmos auth validate` with "unsupported provider kind".

| Kind | Type | Required fields and behavior |
|---|---|---|
| `aws/iam-identity-center` | Provider | `region` and `start_url` (a missing `start_url` fails validation offline) |
| `aws/saml` | Provider | `url`, `region`; `driver` is `Browser`, `GoogleApps`, `Okta` or `ADFS`, case-sensitive |
| `aws/permission-set` | Identity | `principal.name` and `principal.account` (`name` or a quoted `id`) via an SSO provider |
| `aws/assume-role` | Identity | `principal.assume_role`; optional `principal.session_name` |
| `aws/assume-root` | Identity | `via.identity`, `principal.target_principal`, `principal.task_policy_arn` |
| `aws/user` | Identity | Long-lived IAM user keys; break-glass access |
| `aws/ambient` | Identity | Real AWS credentials from the SDK default chain (IRSA, instance profile, ECS task role) |
| `aws/credential-process` | Identity | Runs an external helper that prints `credential_process` JSON |

**A hub-and-spoke chain.** Sign in once to a hub identity, then assume a role per target account:

```yaml
auth:
  identities:
    hub:
      kind: aws/permission-set
      via: { provider: acme-sso }
      principal:
        name: HubAccess
        account: { id: "111122223333" }       # quote the ID
    stage-deploy:
      kind: aws/assume-role
      via: { identity: hub }
      principal:
        assume_role: arn:aws:iam::222233334444:role/Deploy
        session_name: stage-deploy             # shows in CloudTrail
```

- **Permission set.** `account.name` is resolved through the SSO ListAccounts API at login; `account.id` is used
  directly. An unquoted 12-digit `id` is a YAML number and fails validation ("Account name or ID is required").
- **SSO provisioning.** `auto_provision_identities: true` (default `false`) discovers every account and permission set
  assigned to the user at login and creates identities named `<account-name>/<permission-set-name>`. It needs
  `sso:ListAccounts` and `sso:ListAccountRoles`; when they are missing, provisioning fails gracefully and the manual
  identities remain. Manually configured identities win over provisioned ones.
- **SAML.** The provider must be followed by an `aws/assume-role` identity: Atmos reads that identity's
  `principal.assume_role` to pick the role from the assertion. A SAML provider outside a chain fails ("SAML provider
  must be part of a chain"). A wrong `driver` value (`okta`) passes `auth validate` and fails only at login.
- **Assume role.** Without `session_name`, the session is `atmos-<identity>-<unix-timestamp>`. `auth validate` does
  not reject an `aws/assume-role` without `via`; authentication fails later ("identity has no via configuration").
- **Assume root** (centralized root access through `sts:AssumeRoot`). `task_policy_arn` must be an AWS-managed root task
  policy (`arn:aws:iam::aws:policy/root-task/...`); a general policy such as `AdministratorAccess` fails validation.
  The session is capped at the 15-minute AssumeRoot maximum with a warning.
- **IAM user.** Keys come from static `credentials` in `atmos.yaml` (including `!env`), then keys stored by `atmos auth
  user configure`, then the browser sign-in flow (`webflow_enabled`, default `true`); never from exported variables,
  `~/.aws/credentials` or IMDS.
- **Credential process.** Atmos runs the helper through the shell (`sh -c`, or `%COMSPEC% /S /C` on Windows), uses
  its credentials as returned (no STS call, never an MFA prompt), stores them in its managed AWS files and never in the
  keyring, reuses them while at least 15 minutes remain, and runs the helper on every call when there is no
  `Expiration`. The helper must finish within one minute (not configurable). `session`, `via`, `principal` and
  static key fields are rejected on this kind: the helper owns the session.
- **Ambient.** To chain `aws/assume-role` from runtime credentials, the base must be `aws/ambient`. Generic `ambient`
  returns no credentials and rejects `via`. An `aws/ambient` identity can declare `env` entries; for subprocesses,
  identity `env` beats global `env` in `atmos.yaml`, which beats the inherited shell environment.

**Chain rules.** Chains can be arbitrarily deep, and a cycle (`a` via `b`, `b` via `a`) fails `auth validate`
("identity cycle detected"). Before authenticating the first step, Atmos validates every identity in the chain, so a
broken target identity is reported before an earlier helper or login runs.

See [Auth providers](/cli/configuration/auth/providers), [Auth identities](/cli/configuration/auth/identities) and
[Identity Chaining](/cli/configuration/auth/identities#identity-chaining).

### 1.3 Azure, GCP, GitHub and Atmos Pro

**Azure kinds.**

| Kind | Type | Notes |
|---|---|---|
| `azure/interactive` | Provider | Browser login; needs `tenant_id`; `client_id` defaults to the Azure CLI public client |
| `azure/device-code` | Provider | Device code login; needs `tenant_id` |
| `azure/cli` | Provider | Reuses the Azure CLI session; needs `tenant_id` |
| `azure/oidc` | Provider | Workload identity federation from CI; needs `spec.tenant_id` and `spec.client_id` |
| `azure/subscription` | Identity | Must use `via.provider`; `principal.subscription_id` is required |
| `azure/pim-role` | Identity | Activates a PIM role; may chain with `via.identity` |

- `azure/oidc` reads `client_id` only from its `spec`; an `AZURE_CLIENT_ID` in the environment does not satisfy it.
- There is no service-principal provider kind: `azure/service-principal` is rejected as unsupported.
- `spec.cloud_environment` accepts exactly `public` (default), `usgovernment` (Azure Government, GCC High) or `china`.
  Azure CLI names such as `AzureUSGovernment` fail validation. Keep it aligned with `backend.azurerm.environment`.
- When Atmos runs Terraform with an Azure identity, an `azure/oidc` provider gives `ARM_USE_OIDC=true` and
  `ARM_CLIENT_ID`; `azure/interactive`, `azure/device-code` and `azure/cli` give `ARM_USE_CLI=true`, so the providers
  use the Azure CLI token cache that Atmos writes. Atmos never sets `ARM_CLIENT_SECRET`, clears conflicting Azure
  credential variables such as `ARM_USE_MSI`, and exports `ARM_ENVIRONMENT` only for sovereign clouds.
- An `azure/pim-role` activation needs a justification: `--justification`, then `ATMOS_AUTH_JUSTIFICATION`, then
  `principal.justification`, then a prompt. Without a terminal and without a value, the command fails fast. An
  already active role files no new request.

**GCP kinds:** providers `gcp/adc` and `gcp/workload-identity-federation` (needs `project_number`,
`workload_identity_pool_id`, `workload_identity_provider_id`); identities `gcp/service-account` (impersonation) and
`gcp/project` (project, region and zone context only).

- In GitHub Actions the WIF provider needs no `token_source`: Atmos detects the Actions OIDC request variables and
  builds the audience from the three IDs. `project_id` cannot replace `project_number`. `service_account_email` is
  optional; without it the federated token is used directly.
- A service account email must end in `.iam.gserviceaccount.com`. `project_id` is optional (taken from the email), the
  base identity needs `roles/iam.serviceAccountTokenCreator`, and tokens last one hour by default.

**GitHub OIDC for AWS.** Chain an `aws/assume-role` from a `github/oidc` provider:

```yaml
auth:
  providers:
    gha:
      kind: github/oidc
      region: us-east-2
      spec: { audience: sts.amazonaws.com }   # required, no default
  identities:
    ci-deploy:
      kind: aws/assume-role
      default: true
      via: { provider: gha }
      principal: { assume_role: "arn:aws:iam::555566667777:role/GitHubDeploy" }
```

The provider works only in GitHub Actions (`GITHUB_ACTIONS=true` plus the token request variables, which exist only
with `permissions: id-token: write`). It does not run in other CI systems or on a laptop. No `atmos auth login` step is
needed in the workflow: the token exchange happens when Atmos runs the Terraform command. Select a component's identity
in its `auth` section; `settings.identity` is not read.

**Atmos Pro.** The `atmos/pro` provider authenticates the CLI to Atmos Pro, not to a cloud. Its identity is a
passthrough that must use `via.provider`. The provider validates without `spec.workspace_id`, because
`ATMOS_PRO_WORKSPACE_ID` can supply it at login. With a `github/sts` integration, a workflow step can run
`atmos auth env --identity=pro --format=github --login` to mint a short-lived GitHub token for later steps. The token
is exported as `ATMOS_PRO_GITHUB_TOKEN` unless the integration's `spec.token_env` names another variable
(for example `GH_TOKEN`). The workflow needs only `id-token: write`.

See [Auth providers](/cli/configuration/auth/providers), [Azure authentication](/tutorials/azure-authentication),
[GitHub Actions authentication](/integrations/github-actions/authentication) and
[GitHub STS](/cli/configuration/auth#github-sts-atmos-pro).

### 1.4 `auth login`, `whoami`, `list`, `validate`, `logout`

**`atmos auth login`** picks the identity in this order: explicit `--identity=<name>`, then `--tags` (comma
separated, matches any tag), then `ATMOS_IDENTITY`, then the default. One tag match logs in directly; several show a
picker limited to the matches. A bare `--identity` forces the picker even with a default, and fails without a
terminal (hint: set `ATMOS_IDENTITY`).

**`atmos auth whoami`** is a script check: exit 0 only with valid credentials, exit 1 when they are missing, expired
or rejected by the cloud. When the check endpoint is unreachable, unexpired cached credentials still exit 0 with a
warning. It reports; it does not refresh.

**`atmos auth list`** prints providers and identities (default format `tree`). In `json` and `yaml`, secret values
(keys containing `secret`, `password`, `token`, `access_key`, `private_key` and similar, plus strings shaped like
`AKIA...`/`ASIA...` key IDs) become `[redacted]`; `region`, `endpoint_url`, booleans and numbers are shown as they are.

**`atmos auth validate`** is offline and has two modes:

| Command | Checks |
|---|---|
| `atmos auth validate` | `atmos.yaml` (plus overlays and profiles) only; every identity must be complete there |
| `atmos auth validate --stack dev` | Each component's merged auth in stack `dev`, statically |
| `atmos auth validate --stack dev --component api` | Only components named `api` (`-c` is `--component` here) |
| `atmos auth validate --component api` | Error: `--component requires --stack` |

Scoped validation does not render templates or YAML functions: a `principal` value such as `{{ .vars.sub_id }}` or
`!terraform.output` fails with "cannot fully validate ... unresolved dynamic auth value", even though
`describe component` shows the rendered value. When a stack supplies part of an identity, use `--stack` instead of
adding a placeholder to `atmos.yaml`. There is no `atmos auth switch` command.

**`atmos auth logout`.**

| Command | Removes | Keeps |
|---|---|---|
| `atmos auth logout dev-admin` | Session data of that identity (SSO tokens, temporary credentials, its profile in the provider files) | Keychain credentials, `atmos.yaml`, other identities, the IdP browser session, files other tools wrote |
| `... --provider acme-sso` | Every identity of the provider and the provider directory | Keychain credentials |
| `... --keychain` | Also keychain credentials, after a confirmation | Configuration |

Without a terminal, `--keychain` needs `--force`; otherwise the command fails with "Logout cancelled" and removes
nothing, not even session data. `--dry-run` deletes nothing.

See [auth usage](/cli/commands/auth/usage), [auth login](/cli/commands/auth/login),
[auth validate](/cli/commands/auth/validate) and [auth logout](/cli/commands/auth/logout).

### 1.5 `auth env`, `exec`, `shell`, `console`

| Command | What it does | Authenticates? |
|---|---|---|
| `atmos auth env` | Prints environment variables for an identity | Only with `--login`, and only when cached credentials are missing or expired |
| `atmos auth exec -- <cmd>` | Runs one command with the identity's environment | Yes |
| `atmos auth shell` | Starts a subshell with the identity's environment | Yes |
| `atmos auth console` | Opens the cloud web console signed in as the identity | Yes |

- `eval "$(atmos auth env)"` in a shell profile is safe at start-up: it never prompts, and tools fail with normal
  credential errors until you log in.
- For AWS, these commands never put access keys in the environment. They export `AWS_SHARED_CREDENTIALS_FILE`,
  `AWS_CONFIG_FILE` and `AWS_PROFILE` (plus region) that point at Atmos-managed files under
  `~/.config/atmos/aws/<provider>/`. Subprocesses also get conflicting credential variables cleared and
  `AWS_EC2_METADATA_DISABLED=true`.
- `--format=github` writes `KEY=value` lines to the file named by `$GITHUB_ENV` (or `--output-file`); with neither,
  the command fails.
- `atmos auth exec` needs `--`: everything after it goes to the command unchanged (including `-h`), positional
  arguments before `--` are rejected, and Atmos flags such as `--identity` go before `--`. It exits with the command's
  status (`128+N` for a signal). On SIGTERM, Atmos forwards it and waits up to 30 seconds, then exits.
- `--identity=false` is honored only by `auth exec` (runs with the current environment and no Atmos credentials);
  `login`, `logout`, `whoami`, `env`, `shell` and `console` reject it.
- `atmos auth shell` increments `ATMOS_SHLVL`, starts a login shell on Linux and macOS, and picks the shell from
  `--shell`, then `ATMOS_SHELL`/`$SHELL`, then `bash`, then `sh`. Auth variables override variables already in your
  environment. Leave it with `exit` or Ctrl-D; Ctrl-C belongs to the shell.
- `atmos auth console`: the session length comes from `--duration`, then the provider's `console.session_duration`,
  then one hour (AWS maximum 12 hours). The sign-in URL itself must be used within 15 minutes. `--print-only` prints
  the URL without opening a browser.

See [auth env](/cli/commands/auth/env), [auth exec](/cli/commands/auth/exec), [auth shell](/cli/commands/auth/shell)
and [auth console](/cli/commands/auth/console).

### 1.6 Keyring, auth logs, required identities, user credentials

**Keyring backends** (`auth.keyring.type`, overridden by `ATMOS_KEYRING_TYPE`; default `system`):

| Type | Storage | Notes |
|---|---|---|
| `system` | OS keychain | When unavailable (a container without D-Bus), Atmos uses a no-op store and continues with files and environment |
| `file` | AES-256 encrypted file under the XDG data directory (`spec.path` to move it) | Password from the variable named by `spec.password_env` (default `ATMOS_KEYRING_PASSWORD`), else a prompt with a TTY, else an error; at least 8 characters |
| `memory` | Process memory | Lost when the process exits |

An unknown `type` logs "unknown keyring type" and uses the system keyring. A `file` keyring that cannot be opened falls
back to the system keyring, then the no-op store. For headless CI with persistent storage, use `file` and export the
password variable.

**Auth logs.** `auth.logs.level` accepts exactly `Debug`, `Info`, `Warn` or `Error` (case-sensitive; `debug` or
`Warning` fail validation). It raises verbosity only around auth operations, prefixes lines with `atmos-auth`, never
logs secrets, and restores the main log level afterwards. When it is unset, auth uses the main Atmos log level.

**Required identities.** `required: true` authenticates an identity automatically before Terraform runs, as a
secondary: its profile is written to the shared credentials file, so Terraform provider aliases for other accounts can
use it. It never makes an identity primary; the primary is still `--identity` or the default. Failures of non-primary
required identities are warnings. If no identity is default and no `--identity` is given, a run without a terminal
still fails with "no default identity".

**`atmos auth user configure`** stores IAM user keys for `kind: aws/user` identities only. It writes to the backend
that `auth.keyring` or `ATMOS_KEYRING_TYPE` selects (nothing persists with `memory`), under the current realm, needs a
terminal, and never edits `atmos.yaml`. When `atmos.yaml` already has both keys, it stores nothing. For `aws/user`,
the GetSessionToken duration comes from `session.duration` in YAML, then the duration stored by `configure`, then
12 hours. Out-of-range values are clamped with a warning: 15 minutes minimum, 12 hours maximum without MFA, 36 hours
with `mfa_arn`.

See [Keyring](/cli/configuration/auth/keyring), [Auth logs](/cli/configuration/auth/logs),
[Required identities](/cli/configuration/auth/required) and [auth user configure](/cli/commands/auth/user/configure).

### 1.7 Centralized configuration and migration

**One central auth file.** Put providers and identities in a private repository and import them into every project:

```yaml
# atmos.yaml in a project repository
import:
  - path: "git::https://github.com/example-org/platform-auth.git//aws/engineers/auth.yaml?ref=v2.1.0"
    skip_if_missing: false     # fail closed
```

- A **string** import entry fails open: when it cannot be resolved, Atmos logs `failed to resolve import` and continues
  with an empty `auth` section. Even `atmos auth validate` then reports the configuration as valid.
- An **object** entry is required by default (`skip_if_missing: false`), so a missing central file stops
  configuration loading. Use it for configuration that matters.
- A `git::` subdirectory import is re-cloned on every command; `imports.ttl` caches it. `ttl` does not make an import
  required.
- The clone authenticates with `ATMOS_PRO_GITHUB_TOKEN`, `ATMOS_GITHUB_TOKEN`, `GITHUB_TOKEN`, then `gh auth token`.

**Where credentials go.** Atmos never writes `~/.aws/credentials` or `~/.aws/config`. It writes its own files under the
XDG config directory, and only processes that inherit `AWS_SHARED_CREDENTIALS_FILE`, `AWS_CONFIG_FILE` and
`AWS_PROFILE` (from `auth exec`, `auth shell`, `auth env` or Terraform runs) use them. A plain `aws s3 ls` in another
shell does not see them.

**Migrating from Leapp.**

| Leapp | Atmos Auth |
|---|---|
| Provider (start URL, region) | `auth.providers.<name>` with `kind: aws/iam-identity-center` |
| Session account | `principal.account.name` |
| Identity (permission set name) | `principal.name` of an `aws/permission-set` identity |
| Named profile | The identity key under `auth.identities` |

All identities share one provider through `via.provider`, which must match the provider key exactly: `acme_sso` versus
`acme-sso` fails `auth validate` with "referenced provider ... does not exist". MFA needs no setting; the SSO browser
login handles it.

See [Centralized auth configuration](/tutorials/centralized-auth-config),
[Migrating from Leapp](/tutorials/migrating-from-leapp) and [Imports configuration](/cli/configuration/imports).

## 2. Profiles and tool credentials (10%)

### 2.1 Profiles

Reminder: a profile is a directory of configuration fragments that overrides the base `atmos.yaml`.

**Which profile is active.** Exactly one source wins: `--profile`, then `ATMOS_PROFILE`, then `profiles.default` in
the base `atmos.yaml`. An explicit profile replaces the default profile; it is not layered on top of it. A
`profiles.default` written inside a profile's own files is ignored for selection.

**Where profiles are found** (higher wins for the same name; only the winning directory is used):

| Priority | Location | `profile show` location type |
|---|---|---|
| 1 | `profiles.base_path` | (configured) |
| 2 | `.atmos/profiles/` | `project-hidden` |
| 3 | `$XDG_CONFIG_HOME/atmos/profiles/` | `xdg` |
| 4 | `profiles/` | `project` |

- Every `*.yaml`/`*.yml` file in the profile directory is merged (atmos.yaml first), with no import needed. Maps deep
  merge, so a profile's `auth.yaml` adds identities next to the base ones.
- Pin a profile for a project with a committed `.env` containing `ATMOS_PROFILE=<name>` and `env: !include .env` in
  `atmos.yaml`. An exported `ATMOS_PROFILE` or `--profile` still overrides it.
- A bare `--profile` opens a picker; without a terminal it fails at once ("interactive mode not available").
- When `--identity <name>` names an identity that only a profile defines, a terminal offers to re-run with that
  profile; without one the error lists the profile and the exact flag. An explicit `--profile` or `ATMOS_PROFILE`
  suppresses the suggestion; `profiles.default` does not.
- Prefer `--profile=ci` (with `=`). The space form `atmos --profile ci ...` placed before the subcommand can be parsed
  as the `atmos ci` command when the profile name matches a command name.

```shell
atmos profile list                     # table, json or yaml; also lists XDG profiles
atmos profile show ci --format json    # location type, path, files, metadata
atmos describe config --profile=ci     # the merged configuration with ci applied
```

`profile show` of an unknown name fails with "profile not found"; `profile list --format text` is an error.

See [Profiles](/cli/configuration/profiles), [profile list](/cli/commands/profile/profile-list) and
[profile show](/cli/commands/profile/profile-show).

### 2.2 AWS credential process

`atmos aws credential-process` serves an Atmos identity to the AWS CLI and SDKs through the standard
`credential_process` setting:

```ini
# ~/.aws/config
[profile stage-deploy]
credential_process = atmos --chdir=/work/infra --profile=platform aws credential-process --identity=stage-deploy
```

- **Identity resolution:** `--identity`, then `ATMOS_IDENTITY`, then the single `default: true` identity. It never
  opens a picker, so a bare `--identity` and `--identity=false` are errors.
- **Interactive login is never prompted** (the AWS CLI captures stderr). An expired SSO session or a needed MFA code
  fails at once with a hint. Fix it with `atmos auth login --identity=<name>`; `aws sso login` does not help because
  Atmos keeps its own SSO token cache.
- **`--min-validity`** (default `15m`, env `ATMOS_AWS_CREDENTIAL_PROCESS_MIN_VALIDITY`) is the minimum remaining
  lifetime for cached credentials to be reused. It needs a unit; `0` reuses any unexpired credentials. It is not a
  requested session length.
- **Output:** one JSON document on stdout with `Version: 1`, printed unmasked; `Expiration` is RFC3339 in UTC;
  long-lived keys omit `SessionToken` and `Expiration`. Logs go to stderr.
- **Finding the project:** the AWS CLI runs the helper from any directory. Add `--chdir=<project>` to the line or
  export `ATMOS_CLI_CONFIG_PATH`. `AWS_CONFIG_FILE`, the AWS profile name and `AWS_SDK_LOAD_CONFIG` do not tell Atmos
  where its configuration is.
- Atmos `--profile=platform` selects an Atmos configuration profile; `aws --profile stage-deploy` selects the
  `[profile ...]` section. They are unrelated.

See [aws credential-process](/cli/commands/aws/credential-process).

### 2.3 EKS, ECR, AKS, ACR and GKE credentials

Integrations live under `auth.integrations`, bind to an identity with `via.identity` (or to a provider with
`via.provider` when the provider itself yields credentials), and auto-provision during `atmos auth login` unless
`spec.auto_provision: false`.

```yaml
auth:
  integrations:
    stage/eks:
      kind: aws/eks
      via: { identity: stage-deploy }
      spec: { cluster: { name: stage-main, region: us-east-2, alias: stage } }
    stage/ecr:
      kind: aws/ecr
      via: { identity: stage-deploy }
      spec: { registry: { account_id: "222233334444", region: us-east-2 } }
```

| Command | Credentials used |
|---|---|
| `atmos aws ecr login <integration>` | The integration's identity; a failure is fatal |
| `atmos aws ecr login --identity <name>` | Runs every `aws/ecr` and `aws/ecr-public` integration of that identity |
| `atmos aws ecr login --registry <url>` | Ambient AWS credentials |
| `atmos aws ecr login --public` | Ambient AWS credentials unless `--identity`; always `us-east-1` |
| `atmos aws eks update-kubeconfig --integration <name>` | The integration's identity (Go SDK, no AWS CLI) |
| `atmos aws eks token --cluster-name <n> --region <r>` | ExecCredential for kubectl |
| `atmos azure acr login --registry <name>` | Ambient Azure credentials |
| `atmos azure aks update-kubeconfig --integration <name>` | The integration's identity |
| `atmos gcp gke token --identity <name>` | A fresh token per kubectl call |

- **EKS** needs `eks:DescribeCluster` and `sts:GetCallerIdentity` (the token is a pre-signed GetCallerIdentity URL).
  Kubernetes access itself comes from the cluster's access entries or RBAC mapping.
- **Kubeconfig location.** Login writes the cluster entry to Atmos's own kubeconfig (`~/.config/atmos/kube/config`)
  but cannot set `KUBECONFIG` in your parent shell; plain `kubectl` keeps using `~/.kube/config`. `auth exec`,
  `auth shell` and `auth env` expose `KUBECONFIG`.
- **ECR and Docker credential helpers.** When Docker's `credHelpers` maps a registry to `ecr-login`, Atmos writes
  nothing for it, and the helper uses its own credentials, not the Atmos identity.
- **Auto-provisioned** registry logins during `auth login` are non-fatal (logged); explicit integration runs are fatal.
  `auth validate` does not check integrations.
- **AKS** uses an Entra ID token for the AKS server application, emitted by `atmos azure aks token`; it works only on
  clusters with Entra ID integration.
- **ACR in another tenant** (`tenant_id` on the integration) needs an interactive provider (`azure/device-code` or
  `azure/interactive`); `azure/cli` and `azure/oidc` are bound to their tenant.
- **GKE** never writes a token to the kubeconfig: the entry calls `atmos gcp gke token`, which suppresses integration
  auto-provisioning. The identity needs `container.clusters.get`.

See [ECR authentication](/tutorials/ecr-authentication),
[EKS kubeconfig authentication](/tutorials/eks-kubeconfig-authentication), [aws ecr login](/cli/commands/aws/ecr-login), [azure acr login](/cli/commands/azure/acr-login) and
[gcp gke](/cli/commands/gcp/gke).

## 3. State access and cross-account permissions (10%)

### 3.1 Backend access across accounts

Reminder: the S3 backend can assume a role with `backend.s3.assume_role.role_arn`; that role reaches the state bucket,
independent of the role Terraform providers use for resources.

**Order during `terraform plan`/`apply` with `provision.backend.enabled: true`:** Atmos Auth authenticates the
component's identity, the backend provisioner runs with that identity as base credentials (then assumes any
`backend.assume_role.role_arn`), `terraform init` runs, then the command. Static backend keys, if present, win over the
identity. Provider roles are never used for the backend.

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-tfstate-use2
      region: us-east-2
      assume_role: { role_arn: "arn:aws:iam::111122223333:role/StateWriter" }
  provision: { backend: { enabled: true } }
```

- **Explicit commands.** `atmos terraform backend create|update|delete` authenticate with the component's default
  identity (`--identity` overrides, `--identity=false` uses ambient credentials). `backend list` and
  `backend describe` do not authenticate. Backend `!env` values resolve after authentication, with the component `env`
  checked before the process environment. Nested `!terraform.state` and `!terraform.output` are not evaluated, so no
  read access to other state is needed.
- **Permissions** for S3 provisioning: `s3:CreateBucket`, `s3:PutBucketVersioning`, `s3:PutBucketTagging`, plus the
  encryption and public-access-block actions. No DynamoDB table or KMS key is created; encryption is SSE-S3 (AES-256).
  Cross-account provisioning also needs `sts:AssumeRole` on the state role.
- **Backend types.** Only `s3` and `azurerm` are provisioned.
- **Existing backends.** The automatic hook checks existence first and skips an existing bucket. If the check itself
  fails (for example access denied on HeadBucket), it defers to `terraform init` instead of trying to create.
  The explicit `backend create` re-applies the secure defaults to an existing bucket (with a warning).
- **azurerm.** With `use_azuread_auth: true`, shared-key access is disabled only on a storage account the provisioner
  creates. The account it creates (Standard_LRS, Microsoft-managed keys, public network access enabled with Entra ID
  gating) is for bootstrap and test; manage production state storage with a full module.

See [Backends](/components/terraform/backends), [provision.backend](/stacks/components/provision/backend) and
[terraform backend](/cli/commands/terraform/terraform-backend).

### 3.2 Reading state and outputs with the right credentials

| Function | How it reads | Backend section used | Target `env` |
|---|---|---|---|
| `!terraform.state` | Reads the backend directly | `remote_state_backend` if set, else `backend` | S3 only: whitelisted AWS variables |
| `!terraform.output` | Runs `terraform init` and `terraform output` | Always the primary `backend` | Exports the whole target `env` section |

**Credentials for an S3 `!terraform.state` read**, lowest to highest precedence: the process environment, the
backend's `profile`, whitelisted variables from the target component's `env` (`AWS_PROFILE`, `AWS_REGION`,
`AWS_DEFAULT_REGION`, `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE`, `AWS_ENDPOINT_URL_S3`,
`AWS_ENDPOINT_URL_STS`, `AWS_USE_FIPS_ENDPOINT`), then the active Atmos identity. The backend role is assumed on top.
GCS and azurerm reads take no credentials from the target `env`. For GCS, `impersonate_service_account` is not
implemented for state reads, so the base credentials need bucket access.

**Read-only role.** Give readers a role through `remote_state_backend`, using the same key shape as the backend (if
the backend sets `assume_role.role_arn`, override `assume_role.role_arn`; a root `role_arn` next to a nested one
loses):

```yaml
terraform:
  remote_state_backend:
    s3:
      assume_role: { role_arn: "arn:aws:iam::111122223333:role/StateReader" }
```

This helps `!terraform.state` only; `!terraform.output` keeps using the primary backend's role.

**Whose identity reads the state.** During `atmos describe stacks` without `--identity`, a `!terraform.state` read
authenticates with the target stack's own default identity, so per-account stacks resolve cross-account values.
`--stack` limits what is evaluated but a reference to another stack still reads that account; use
`--skip=terraform.state` or `--process-functions=false` to avoid reads.

**Degraded reads (edition 2026-12).** With `--error-mode=warn` (or `silent`) on `describe`, an S3 or Azure access
denial or expired, invalid or empty AWS credentials show the value as `(computed)` and continue; `strict` fails. GCS
403s, missing credential chains, network errors and wrong bucket names still fail, `!terraform.output` is never
degraded, and a `//` default does not cover access failures.

See [!terraform.state](/functions/yaml/terraform.state), [Remote State](/components/terraform/remote-state) and
[Stack auth](/stacks/auth).

### 3.3 Provider roles per account, read vs write access

**Provider roles** come from the `providers` section, written to `providers_override.tf.json`:

```yaml
components:
  terraform:
    route53:
      providers:
        aws: { assume_role: { role_arn: "arn:aws:iam::999988887777:role/DnsAdmin" } }
```

- A component override changes only the role for that component's resources. The backend role (state access) stays,
  and the stack-level provider `region` is kept by the deep merge.
- The override file is written with mode `0600`, and a stale one is removed when the current stack has no providers,
  so an earlier stack's roles do not leak into another run.
- With a non-ambient AWS identity, Atmos sets `AWS_PROFILE` to the identity and points the AWS file variables at its
  managed files, clears `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` and IRSA variables, and sets
  `AWS_EC2_METADATA_DISABLED=true`. Each per-account provider role must therefore trust the identity's role.

**Read and write roles on stores.** An `aws/ssm` store can split access:

```yaml
stores:
  shared-outputs:
    kind: aws/ssm
    identity: core-admin
    options:
      region: us-east-2
      read_role_arn: arn:aws:iam::111122223333:role/ParamReader
      write_role_arn: arn:aws:iam::111122223333:role/ParamWriter
```

- `read_role_arn` is assumed for reads (`!store`, `get`, existence checks, key listing); `write_role_arn` for writes
  and deletes (for example the store hook after apply). Each is assumed on top of the store's `identity` (or the
  default AWS chain) with session name `atmos-ssm-session`. A missing role means the base credentials are used; there
  is no fallback from one role to the other.
- Existence checks and listing do not decrypt; value reads decrypt, so the read role needs `kms:Decrypt` on the key of
  SecureString parameters.
- These options belong to `aws/ssm`. On `aws/asm` they are silently ignored.

See [Providers (stacks)](/stacks/providers) and [Stores configuration](/cli/configuration/stores).

## 4. Secrets and stores (15%)

### 4.1 `atmos secret`

Reminder: a store holds machine data read with `!store`; a store with `secret: true` becomes a secret backend that
only `!secret` and `atmos secret` can read.

**Two tracks.**

| Track | Backends | Configured in |
|---|---|---|
| 1. Secret stores | AWS SSM, AWS Secrets Manager, HashiCorp Vault, Azure Key Vault, GCP Secret Manager, 1Password | `stores:` with `secret: true` |
| 2. SOPS providers | `sops/age`, `sops/aws-kms`, `sops/gcp-kms`, `sops/azure-kv`, `sops/gpg` | `secrets.providers` (atmos.yaml, stack or component) |

SOPS files are decrypted and re-encrypted in-process (no `sops` binary). For `sops/age`, the age key comes from
`age_key.value`, then `store`, then `file`, then `SOPS_AGE_KEY_FILE`/`SOPS_AGE_KEY`. The KMS kinds authenticate with
the provider's `identity`, then `--identity`/`ATMOS_IDENTITY`, then the component's identity, then the ambient cloud
chain; `sops/age` and `sops/gpg` ignore `identity`. A stack or component provider beats an `atmos.yaml` provider with
the same name.

**Declarations and scopes.**

```yaml
# stacks/prod.yaml
secrets:
  vars:
    METRICS_TOKEN:             # top level: stack scope, shared by every component
      store: vault-secrets
components:
  terraform:
    billing:
      secrets:
        vars:
          STRIPE_KEY: { store: vault-secrets, required: true }   # component level: instance scope
          LICENSE_KEY: { sops: team-sops, scope: global }        # global is honored anywhere
```

- Scope comes from position: top-level `secrets.vars` is `stack`, a component block is `instance`. An explicit
  `scope` must match the position (`scope: stack` under a component fails stack processing), except `global`.
- Re-declaring a stack secret under one component moves only that component to instance scope.

**Commands.**

| Command | Behavior |
|---|---|
| `secret init` | Prompts for missing declared values; `--input FILE` is non-interactive; keeps initialized values unless `--force`; undeclared keys warned and skipped (`--mode=strict` rejects them); `--all` cannot combine with `--stack`/`--component` |
| `secret keygen [VAULT]` | `sops/age` only: appends the private key to the vault's key location without overwriting, records the public recipient in `.sops.yaml` (safe to commit); with several vaults, name one |
| `secret set`/`get`/`delete` | Write, read or remove one declared value |
| `secret list` | Never reads values: SOPS shows `initialized`/`missing`, remote stores `unknown` until `--verify` (an existence check), selector-based declarations `unresolved` |
| `secret import` | File mode is lenient (undeclared keys warned and skipped); `--from-stack`/`--from-component`/`--from-key` copies a legacy `!store` value without deleting it; `--dry-run` reads the source but writes nothing |
| `secret push` | Strict: fails on the first undeclared key before writing anything |
| `secret pull` | Writes declared values to a local `.env` or JSON file in cleartext, for local development |
| `secret validate` | CI gate on `required: true` only; `--stack` checks stack and global scope, instance scope needs `--component` |

See [Secrets configuration](/cli/configuration/secrets), [Secret scopes](/cli/configuration/secrets#secret-scopes) and
[secret usage](/cli/commands/secret/usage).

### 4.2 `!secret`, `secret exec`, `secret shell`

`!secret NAME` reads a declared secret. The declaration is mandatory: an undeclared name fails ("secret is not
declared ... declare it under the component's secrets.vars"), even in a masked `describe`. The options are
`| path <yq>` (extract a field), `| raw` (the stored payload byte for byte, not combinable with `path`) and
`| default <value>`; bad options fail when the stack is processed.

`!secret` has no `| query` (that is `!store`). Use `| raw` when a value must stay a string but might look like JSON;
bare `!secret` may decode it into a map, number or boolean.

**For non-Terraform components** (Helmfile, Packer, Ansible, custom types), put `!secret` in the component's `env`, not
in `vars`: `env` goes to the subprocess environment, while the varfile those tools get is plaintext on disk.

```yaml
components:
  helmfile:
    ingress:
      secrets:
        vars:
          TLS_API_TOKEN: { store: vault-secrets }
      env:
        TLS_API_TOKEN: !secret TLS_API_TOKEN
```

**`atmos secret exec -- <cmd>`** sets each declared secret as an environment variable named exactly like the
declaration, runs the command, and returns its exit code. A secret that cannot be read is skipped with a warning.
**`atmos secret shell`** does the same for an interactive shell (`--shell`, then `$SHELL`, then `bash`, then `sh`;
positional arguments before `--` are rejected). For both:

- Values are cleartext in the child and not masked in its output.
- Without `--component`, only stack-scoped and global secrets are injected.
- A declared secret beats an OS or global `env` variable of the same name.

See [!secret](/functions/yaml/secret), [secret exec](/cli/commands/secret/exec) and
[secret shell](/cli/commands/secret/shell).

### 4.3 Stores and `atmos store`

Store kinds: `aws/ssm`, `aws/asm`, `azure/keyvault`, `gcp/secretmanager`, `redis`, `artifactory`, `github/actions`
(the legacy `type` field still works; `kind` wins). A store may name an Atmos `identity` to authenticate.

- **A broken store does not stop Atmos.** A store that cannot be built (for example `kind: aws/parameter-store`) is
  skipped with a warning; stacks that do not use it process normally, and a function that references it fails with
  `store not found`. Marking a plaintext backend (Redis, Artifactory) `secret: true` is also a warning, and that store
  is dropped.
- **SSM key layout.** The key is `prefix`, the stack split on `stack_delimiter` (default `-`), the component split on
  `/`, and the key: prefix `/acme`, stack `core-use2-prod`, component `vpc`, key `vpc_id` gives
  `/acme/core/use2/prod/vpc/vpc_id`.
- **Secret SSM values** are written as `SecureString`, strings verbatim; maps, lists and empty strings are
  JSON-encoded. Atmos readers decode JSON documents, so use `| raw` when exact bytes matter.
- **Azure Key Vault** `labels` (tags) and `expires` affect writes only; a relative `expires` such as `90d` is recomputed
  on every write; `0d` is invalid.
- **GitHub Actions store:** values can be read back only inside a runner. The token comes from `token`, then
  `ATMOS_PRO_GITHUB_TOKEN`, `ATMOS_GITHUB_TOKEN`, `GITHUB_TOKEN`. With `environment:` set it targets environment-level
  secrets and checks the job's environment through the OIDC token (needs `id-token: write`, skipped without it);
  mismatches are warnings. Only `api.github.com` is supported.

**`atmos store` commands** (`set`, `get`, `delete`, `list`) build the key from whichever of `--stack` and
`--component` you pass (both, one, or neither for a store-global value), so `get` must use the same combination as the
`set`. `atmos store set` may write to a `secret: true` store (for example a generated password), but it bypasses
declaration and scope tracking; use `atmos secret` for tracked secrets.

See [Stores configuration](/cli/configuration/stores), [store usage](/cli/commands/store/usage),
[store set](/cli/commands/store/set) and [store get](/cli/commands/store/get).

### 4.4 `!store` and `!store.get`

| Form | Arguments | Key |
|---|---|---|
| `!store <store> <component> <key>` | 3 | Current stack |
| `!store <store> <stack> <component> <key>` | 4 | Named stack |
| `!store.get <store> <key>` | 2 | Exact key, no stack or component |

- `!store` takes 3 or 4 positionals; options follow `|`: `default` and `query` only (`| query .subnets[0]`).
- Prefer the 3-argument form for the current stack over `{{ .stack }}`; it needs no template and is faster. Templates
  inside arguments are rendered before the function runs.
- The stack and component arguments are raw key-path segments; they need not be a real stack or component.
- `!store.get` still prepends the store's configured `prefix` on SSM and the other prefixed backends; do not repeat
  the prefix in the key.
- `| default` covers a failed lookup such as a missing key (cold start). It never hides an authentication failure of
  the store's identity. Without a default, a missing key fails.
- Values from `!store` and `!store.get` are cleartext and not masked automatically. Sensitive values belong in a
  `secret: true` store read with `!secret`; `!store` on such a store is an error.

See [!store](/functions/yaml/store) and [!store.get](/functions/yaml/store.get).

### 4.5 Masking

Masking is on by default and routes every output channel (including `describe` JSON) through the masker.

```yaml
settings:
  terminal:
    mask:
      enabled: true
      replacement: "[HIDDEN]"            # default is <MASKED>
      patterns:
        - 'orbit-key-[a-z0-9]{12}'       # added to the built-in patterns
      literals:
        - "legacy-admin-pw"              # exact strings
```

- Built-in patterns cover tokens such as `AKIA...` access key IDs and `ghp_...` GitHub tokens; values of variables
  such as `AWS_SECRET_ACCESS_KEY` and `GITHUB_TOKEN` are registered from the environment. AWS secret keys are not
  matched by a pattern.
- A pattern that can match `\r` or `\n` must have a finite maximum length: `tok\s+[a-z]+` is skipped with a warning
  (the value stays visible), `tok[ \t]+[0-9]+` works.
- Inspection commands (`describe`, `list`) render a declared `!secret` as the placeholder without contacting the
  backend, so you can inspect stacks without cloud credentials. `--mask=false` retrieves and reveals. `terraform
  plan/apply` and `secret get` always retrieve; masking only changes display.
- Turning masking off (`--mask=false`, `ATMOS_MASK=false` or `enabled: false`) also stops automatic `TF_VAR_` delivery
  of sensitive Terraform outputs, so they land in the generated `.tfvars.json` on disk. Declared `!secret` values keep
  their handling.

See [Masking](/cli/configuration/settings/mask).

## 5. Policies and validation (25%)

### 5.1 The policy system

Policies are YAML or JSON documents in `policy.d/` (or `ATMOS_POLICY_DIR`), separate from `atmos.yaml` and stacks.

```yaml
# policy.d/guardrails.yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: guardrails
spec:
  policies:
    no-shell-exec:
      on: function
      action: deny
      reason: Stack configuration must not run shell commands.
      rule: input.name == 'exec'
```

**Loading rules.**

- Only top-level `.yaml`, `.yml` and `.json` files are read, in filename order; subdirectories are not searched; one
  document per file; templates and imports are not expanded.
- A missing default `policy.d/` means no policies. An existing directory with no rules (only a README, or rules only in
  a subfolder) blocks every command ("configured directory contains no policies"). A missing explicit
  `ATMOS_POLICY_DIR` is an error.
- The default `policy.d/` is found next to the selected configuration. A working directory with its own `atmos.yaml`
  is its own project root, so a parent's `policy.d/` does not apply. There is no flag for the directory.

**Exit codes.** A denial exits `77` and names the rule (`guardrails/no-shell-exec`). An invalid bundle or an
evaluation error exits `1`.

**Inputs and selectors.** `match` selects instances by literal `labels`, `tags` and similar metadata, and is accepted
only on kinds that have an instance: `component.command`, `operation` and `terraform.plan`. On `command`, `function`,
`atmos.affected`, `source`, `plugin`, `file` or `auth` it invalidates the bundle. A plain `tags:` list matches ANY tag;
`tags: !all [pci, restricted]` requires every tag (`!all` and `!any` are selector syntax, not YAML functions).

**Expression variables.** `input` (the kind's data), `params` (the rule's `with`), `ci` (snapshot, `null` outside CI),
`request`, plus context facts: `env`, `atmos`, `runtime`, `time`, `checks`. Reading an absent optional field is an
evaluation error (exit 1), not a non-match; guard with `has(input.stack) && input.stack == 'prod'`. An unset variable
is absent while an empty one is `""`; environment checks are a guardrail against accidents, not a security boundary.

**Sources.** `on: source` rules with `allowed_roots` confine files such as `!include` targets. Relative roots resolve
from the policy file's directory (`../stacks`, not `stacks`), and each root must exist. Source rules run while
manifests load, so one bad include blocks every command that loads stacks.

**Schedule checks.** A `kind: schedule` check must end after it starts; an overnight window (`22:00` to `06:00`)
invalidates the bundle. Split it into two checks joined with OR. Start is inclusive, end exclusive, timezone UTC by
default.

See [Policies](/policies), [Policy configuration](/policies/configuration), [Sources](/policies/sources),
[Inputs](/policies/inputs) and [Context](/policies/context).

### 5.2 Admission, approval, affected, CI and hook policies

| Kind | Gate | Notes |
|---|---|---|
| `function` | Before a YAML function or template call runs | Blocks only commands that actually execute it |
| `command` | Before a CLI command's argument validation | `command_path` excludes `atmos`; help is not gated |
| `component.command` | During stack resolution, before tools run | Also reached by `describe component` (empty `command`) |
| `auth` | Before authentication and cache access | Sees `identity`, root `provider`, full chain `identities` |
| `atmos.affected` | During `describe affected`, `list affected`, `--affected` runs | Compares before/after instances |
| `operation` | Lifecycle events such as `after.terraform.plan` | Supports `action: hooks` |

- **Function rules.** Denying `!exec` fails `describe stacks` and the `describe component` of a stack that uses it,
  but `validate stacks`, other stacks and `--process-functions=false` are unaffected.
- **Labels must be literal.** A template label (`stage: "{{ .vars.stage }}"`) on an instance makes a selector rule fail
  with an evaluation error (exit 1) instead of a non-match.
- **Destroy detection.** `command` and `component.command` inputs carry `destroy`: true for `terraform destroy` and
  `helmfile destroy`, and for Terraform commands with a truthy `-destroy`. It is false for `helm delete` and cannot see
  that a saved planfile came from `plan -destroy`; govern that with plan rules.
- **Auth rules** see the whole chain, so a chain through `prod-admin` can be denied even when the target is `dev`.
  Cached credentials do not bypass a denial.
- **Built-in command denials** happen before `atmos.yaml` loads: in GitHub Actions they emit one `::error` annotation
  per rule, with no CI configuration needed and no file location.

**Approvals.** `action: require_approval` with `provider: github-actions` needs unique individual `reviewers` (no
teams) and a `minimum` between 1 and the number of reviewers. The latest decisive review per reviewer counts: it must
be `APPROVED` for the current head and not from the PR author; `DISMISSED` or `CHANGES_REQUESTED` revoke it, and
comment-only reviews do not count. An outstanding approval fails the command (rerun later); an approval never
overrides another rule's deny. The job needs only `contents: read` and `pull-requests: read`.

```yaml
    prod-apply-review:
      on: component.command
      match: { labels: { stage: prod } }
      rule: input.command == 'apply'
      action: require_approval
      approvals:
        - id: platform-leads
          provider: github-actions
          spec: { reviewers: [octo-lead, octo-sre], minimum: 1 }
```

**Affected rules** run only with affected analysis; `--stack`, filters and `--error-mode=warn` do not narrow them. Both
Git worktrees must be clean, templates and YAML functions stay unevaluated, and denials do not print inventory values.

**CI requirements.** `required_ci` entries are checked after the selector and before the predicate, so `rule: false`
does not bypass them. Outside CI, `ci` is `null`, so a rule that requires GitHub data blocks local runs too.

**Policy-selected hooks** (`on: operation`, `action: hooks`, definitions in `spec.hooks`): `required: true` runs even
with `--skip-hooks`; `require_success: true` makes a failure block regardless of `on_failure`. Hook tools use
`spec.tools` pins, not component overrides. A failed post-apply hook does not roll the apply back, and `--dry-run`
reports hooks without running them.

See [Admission](/policies/admission), [Approvals](/policies/approvals), [Affected](/policies/affected),
[CI](/policies/ci) and [Hooks](/policies/hooks).

### 5.3 Terraform plan policies

`on: terraform.plan` rules read the native JSON of the saved plan (`terraform show -json`).

```yaml
    no-db-deletes:
      on: terraform.plan
      action: deny
      reason: Databases cannot be deleted or replaced by a plan.
      rule: >-
        has(input.resource_changes) && input.resource_changes.exists(r,
          r.type == 'aws_db_instance' && 'delete' in r.change.actions)
```

- A replacement's actions are `['delete', 'create']`, so `'delete' in r.change.actions` catches deletes and
  replacements; `== ['delete']` catches only pure deletes.
- Optional fields can be absent (even `resource_changes` on an empty plan): guard them with `has()`. Unknown values
  appear in `after_unknown` and do not prove compliance. Sensitive values are not redacted in this input. There is no
  fallback to parsing console output.
- **When they run:** after `plan` exits 0 or 2, before the requested planfile is published; and again on
  `apply --from-plan` or `apply --planfile`, against a private copy that is then applied. On failure, an existing output
  planfile is left unchanged. `plan -destroy` plans get the same checks.
- **Limits:** plan rules gate saved-plan creation and application, not `state rm` or `import`; use `operation` rules
  for other events. A fork-PR rule runs after planning, so untrusted code must not be planned with privileged
  credentials in the first place.
- **Migrating a `plan+` wrapper** that only reported OPA results: a native `action: deny` rule blocks. Keep advisory
  checks in hooks with `on_failure: warn`. Plan JSON has no stack `vars` or Spacelift labels; OPA gets only
  `data.atmos_context.params` and the instance identity, tags and labels in `data.atmos_context.request.subject`.
- `when: ci` belongs to stack hooks only; on a policy rule it is an unknown field that invalidates the bundle.
  `--skip-hooks` does not skip plan policies.

See [Terraform plan policies](/policies/terraform-plan) and
[Terraform policy checks](/tutorials/terraform-policy-checks).

### 5.4 Engines, Starlark, plugins, retries, `atmos policy`

| Engine | Rule field | Selects the action when |
|---|---|---|
| `cel` (default) | `rule` | The expression is true |
| `starlark` | `rule` (a function body) | It returns `True` |
| `opa` | `opa.query`, `opa.modules` | The query is true or a nonempty collection |
| `jsonschema` | `schema.path` | The input FAILS the schema |

- **JSON Schema** files go in a subdirectory of `policy.d/` (a top-level `.json` is parsed as a policy and breaks the
  bundle); `schema.path` is relative to the policy file and must stay inside the policy directory. Default dialect:
  Draft 2020-12.
- **OPA** defaults to `rego_version: 0`; Rego v1 syntax needs `rego_version: 1`. Modules compile at load, so a syntax
  error blocks every command. An undefined query is an evaluation error.
- **Starlark** must return a real boolean and read data by indexing (`ctx.input["command_path"]`); attribute access is
  an error. Limits: 64 KiB of source, 100,000 steps; no `load`, `print`, files, network or environment access.
- **Plugin rules** run in a `source` phase (registry, before access) and a `package` phase (manifest name, version,
  capabilities, before install or activation). `name` is empty in the source phase, so package allowlists test
  `input.phase == 'package'`. A passing rule cannot weaken `plugins.policy` signature checks.
- **Retries** (`action: retry` on error events such as `terraform.init.error` or `terraform.*.error`):
  `with.max_attempts` includes the first attempt; conditions go in `rule`; a matching `deny` stops retries; the first
  matching retry rule (filename, then rule name) supplies the budget and replaces the component's own `retry` for that
  invocation. Denials are never retried, and plan exit code 2 is not an error.

**The `atmos policy` commands** are offline authoring tools that read `policy.d/` without loading `atmos.yaml` or
stacks, and are not blocked by admission rules:

```shell
atmos policy list                  # rules as written
atmos policy check                 # validate the bundle, evaluate on: file rules
atmos policy check --syntax-only   # definitions only, no file reads
atmos policy test cases.json       # fixtures supply context and CI data
```

`policy check` compiles every rule but evaluates only `on: file` rules (against `files.include` relative to `--root`);
a file rule that matches nothing is an error. `--explain` (or `ATMOS_EXPLAIN`) on any command prints gate and rule
outcomes to stderr without input values; it does not turn a run into a preview.

See [Validation engines](/policies/validation-engines), [Starlark](/policies/starlark), [Plugins](/policies/plugins),
[Retries](/policies/retries) and [atmos policy](/cli/commands/policy).

### 5.5 Component validation with JSON Schema and OPA

Reminder: `settings.validation` attaches checks to a component; they run in `atmos validate component` and before the
component is provisioned.

```yaml
components:
  terraform:
    vpc:
      settings:
        validation:
          shape: { schema_type: jsonschema, schema_path: vpc/shape.json }
          rules: { schema_type: opa, schema_path: vpc/rules.rego, module_paths: [shared], timeout: 10 }
          experimental: { schema_type: opa, schema_path: vpc/new.rego, disabled: true }
```

- **Ad hoc checks need both flags.** `--schema-path` with `--schema-type` runs that schema and ignores
  `settings.validation` entirely, including its `module_paths` (pass `--module-paths`). With only one flag, Atmos
  falls back to `settings.validation`; a component without it validates nothing and reports success.
- `disabled: true` skips an entry, but the same file passed with both flags still runs.
- **OPA contract:** `package atmos` with messages in a rule named `errors` (Atmos queries `data.atmos.errors`). A
  different package or a `deny` rule fails as "invalid Rego policy". Files ending `_test.rego` in module folders are
  not loaded; module folders are read recursively; `module_paths` resolve from `schemas.opa.base_path`.
- **What the policy sees:** the whole resolved component (`vars`, `settings`, `metadata`, `env`, `backend` and more),
  plus `process_env` (added only during validation, not shown by `describe`). In `validate component`, `cli_args` is
  `null` and `tf_cli_vars` is `{}`, so a rule on `terraform apply` arguments passes validation and blocks only the real
  run.
- **Timeout:** 20 seconds by default; `--timeout` beats the entry `timeout`. A timeout hints at Rego syntax or
  `re_match` escaping (`\\.` in a Rego string).
- `--schemas-jsonschema-dir` and `--schemas-opa-dir` beat `schemas.*.base_path` and their environment variables.

See [Validating](/validation/validating), [JSON Schema](/validation/json-schema), [OPA](/validation/opa) and
[validate component](/cli/commands/validate/component).

### 5.6 Terraform variables, stacks, schemas, EditorConfig

**Terraform variables in OPA.** `tf_cli_vars` holds only `-var` values from the command line; stack `vars` do not
appear there. `TF_CLI_ARGS` variables arrive separately as `env_tf_cli_vars` (raw arguments in `env_tf_cli_args`), are
type-converted (`count=5` becomes the integer `5`), and exist only when `TF_CLI_ARGS` is set.

| Command | Validates |
|---|---|
| `atmos validate stacks` | Manifests against the manifest schema, including the shape of each `settings.validation` entry (`schema_type` is `jsonschema` or `opa`, `schema_path` required); it does not check that the policy file exists or run it |
| `atmos validate schema [key]` | Files matched by `schemas.<key>` (`schema` plus `matches` globs) and the built-in `config` entry for `atmos.yaml`; `jsonschema`, `opa` and `cue` keys are skipped |
| `atmos validate config` | Only the built-in config entry |
| `atmos validate editorconfig` | Files against `.editorconfig` |
| `atmos validate` | Schema, stacks, EditorConfig and GitHub Actions workflows in order; runs every check, prints a summary, fails if any failed; EditorConfig is `skipped` without an `.editorconfig`; no component validation |

- **Manifest schema pinning.** `validate stacks` uses the schema bundled with the binary. Pin `schemas.atmos.manifest`
  to an immutable release URL to upgrade the binary without absorbing new fields; the floating `1.0` URL follows the
  latest release.
- **EditorConfig settings** in `atmos.yaml`: `validate.editorconfig.disable_indent_size: true` (and the other
  `disable_*` keys) equal the `--disable-*` flags; `validate.editorconfig.exclude` takes globs, while the command's
  `--exclude` takes a regex.
- **`--affected`** narrows validators to changed files but widens them when shared rules change: a relevant stack or
  configuration change revalidates every manifest, and a changed schema or `.editorconfig` revalidates all its files.
  Locally, uncommitted and untracked files count.

See [Terraform variables](/validation/terraform-variables), [validate stacks](/cli/commands/validate/stacks),
[validate schema](/cli/commands/validate/schema) and [validate editorconfig](/cli/commands/validate/editorconfig).

## 6. Security and compliance analysis, supply chain (10%)

### 6.1 `atmos aws security analyze`

Both AWS security commands require `aws.security.enabled: true` (default `false`); without it they stop before
authenticating with exit code 2.

```yaml
aws:
  security:
    enabled: true
    identity: sec-audit          # delegated administrator account
    region: us-east-2            # aggregation region
    tag_mapping: { stack_tag: "atmos:stack", component_tag: "atmos:component" }
    frameworks: [cis-aws, soc2]
```

- **Mapping.** Atmos maps a finding's resource to a component and stack through the `atmos:stack` and
  `atmos:component` tags (exact), then falls back to heuristics such as naming conventions (low confidence). Tag
  resources through Terraform.
- **Filtering happens after fetching.** Security Hub knows nothing about stacks: Atmos fetches up to `--max-findings`
  (default 500, `0` means unlimited, a warning when truncated), maps them, then applies `--stack`/`--component` and
  drops unmapped findings. Use `--max-findings 0` when filtering a large account.
- Only active findings are reported (workflow `NEW` or `NOTIFIED`, record state `ACTIVE`). `--severity` defaults to
  `critical,high`.
- **Formats:** `markdown` (default), `json`, `yaml`, `csv`, `sarif` (SARIF 2.1.0 for code scanning) and `ocsf` (OCSF
  1.4.0 for SIEMs); `--file` writes to a file.
- `--ai` needs `ai.enabled: true`; analysis works without AI.

```shell
atmos aws security analyze --stack core-use2-prod --max-findings 0 --format sarif --file out/findings.sarif
```

See [aws security analyze](/cli/commands/aws/security/analyze) and
[AWS security configuration](/cli/configuration/aws/security).

### 6.2 `atmos aws compliance report`

- `--framework` takes one of `cis-aws`, `pci-dss`, `soc2`, `hipaa`, `nist` (NIST 800-53); an unknown value fails
  before AWS is contacted. Without it, Atmos reports each framework in `aws.security.frameworks` (only `cis-aws`
  when the list is empty).
- The report reads Security Hub's enabled standards. If the standard is not enabled, Atmos warns "No compliance data
  available" and moves on, so an empty report can mean the standard is off. Atmos does not enable it.
- It counts failing findings of every severity, groups them by control ID, and scores passing controls over total
  controls. There is no `--severity`, `--source` or `--region` flag. `--controls CIS.1.1,CIS.1.4` narrows the report.
- Region: `aws.security.region`, else the identity's region, else `us-east-1`. Credentials: `--identity`, else
  `aws.security.identity`.
- The report does not filter findings by stack.

See [aws compliance report](/cli/commands/aws/compliance/report).

### 6.3 SBOM

`atmos sbom generate` (experimental) builds a software bill of materials from Atmos lock files and receipts.

| Flag | Values |
|---|---|
| `--format` | `cyclonedx-json` (default, CycloneDX 1.6) or `spdx-json` (SPDX 2.3) |
| `--output` | File; stdout by default |
| `--scope` | `terraform` (default: provider locks and `modules -json`, Terraform 1.10+, initialized dirs) or `dependencies` (toolchain and versions locks) |
| `--mode` | `provenance` (default, with coverage diagnostics) or `ntia` (refuses incomplete evidence) |
| `--upload` | Publishes through the detected CI provider |

- Vendored sources (`vendor.lock.yaml`, including OCI) and workdir receipts are always included, whatever the scope.
- `--mode ntia` requires `--subject-name`, `--subject-version` and `--subject-supplier`, works only with the
  `terraform` scope, and fails on missing provider checksums or module evidence.
- `--upload` on GitHub Actions creates a workflow artifact, not a dependency-graph submission; `run:` steps need the
  `cloudposse/atmos/actions/github-runtime` action. The document is still written first; outside CI `--upload` fails.
- Integrity evidence is a Git commit, an OCI digest or a content SHA-256, never cache metadata; credentials and query
  strings are removed from source references; Helm, Helmfile and container images are reported as out of scope.

From scripts, `atmos.sbom("generate", flags = {...})` runs the same command.

See [sbom](/cli/commands/sbom/usage) and [atmos.sbom](/functions/automation/atmos.sbom).

### 6.4 Signing and verifying artifacts

`atmos artifacts` (experimental) publishes versioned artifacts to repositories configured under `artifacts`.

```yaml
artifacts:
  verification:
    require_signature: true
    trusted_identities:
      - identity: https://github.com/example-org/release/.github/workflows/publish.yml@refs/heads/main
        issuer: https://token.actions.githubusercontent.com
  repositories:
    releases:
      kind: oci/registry
      identity: registry-writer
      options: { registry: ghcr.io, prefix: example-org/bundles }
```

- **`artifacts sign`** accepts only a digest reference (`name@sha256:...`); `name:version` is rejected. It uses managed
  Cosign with public Sigstore keyless signing (a login flow locally, workload identity in CI with `id-token: write`),
  records the signer in the public transparency log (`--yes` accepts that without a prompt), adds evidence without
  changing digests, and does not verify policy. Registry authentication is separate from the signing identity.
- **`artifacts verify`** always needs a trusted valid signature: with no trusted identities or keys it fails as
  `unchecked`. `artifacts inspect` reports `unchecked` and exits 0.
- **Trust levels combine without weakening.** When global and repository `verification` both list trust, both sets
  must be satisfied (one signer per set). `require_signature` applies if either level sets it; a repository
  `require_signature: false` under a global `true` is rejected by the artifact commands.
- A `trusted_keys` signature never satisfies an identity requirement, and a checksum is never a signature. `pull` and
  `copy` verify before writing when policy requires it, and `--force` never bypasses verification.

See [artifacts sign](/cli/commands/artifacts/sign), [artifacts verify](/cli/commands/artifacts/verify) and
[Artifacts configuration](/cli/configuration/artifacts).

## Key Concepts Cheat Sheet

### Atmos Auth

| Concept | Remember |
|---|---|
| Provider vs identity | Provider signs in; identity is what you become; `via.provider` or `via.identity` |
| AWS kinds | `aws/iam-identity-center`, `aws/saml`; `aws/permission-set`, `aws/assume-role`, `aws/assume-root`, `aws/user`, `aws/ambient`, `aws/credential-process` |
| Not kinds | `aws-sso`, `aws`, `azure/service-principal` |
| Component auth | Deep merged per component; new identities stay in that component |
| Default markers | Must name an existing identity; case-insensitive; component beats type beats stack |
| Two defaults, same level | Prompt with a TTY, error without; never the SDK chain |
| Override per run | `--identity` or `ATMOS_IDENTITY`; `--identity=false` disables auth |
| SAML | Must chain to `aws/assume-role`; `driver` is case-sensitive and checked at login |
| Credential process | Shell, no STS, no keyring, 15 minutes reuse, 1 minute timeout, no `session` |
| `required: true` | Secondary auto-authentication, never primary |
| Keyring | `system` default; `file` with password env; `memory` per process |
| `auth.logs.level` | `Debug`, `Info`, `Warn`, `Error`, exact case |
| Realm | `ATMOS_AUTH_REALM` beats `auth.realm`; changing it means log in again |
| String import | Fails open; object form fails closed |
| AWS files | Never `~/.aws`; Atmos-managed files through `AWS_*_FILE` and `AWS_PROFILE` |

### Commands

| Task | Command |
|---|---|
| Validate global auth offline | `atmos auth validate` |
| Validate merged stack auth | `atmos auth validate --stack prod -c api` |
| Script check for login | `atmos auth whoami` (exit 0 or 1) |
| Run one tool | `atmos auth exec --identity stage-deploy -- aws s3 ls` |
| Export to later CI steps | `atmos auth env --format=github` |
| Remove keychain keys in CI | `atmos auth logout ops --keychain --force` |
| AWS CLI integration | `credential_process = atmos --chdir=<dir> aws credential-process --identity=<name>` |
| Gate required secrets | `atmos secret validate --stack prod --component api` |
| Secrets for a tool | `atmos secret exec --stack prod --component api -- ./run.sh` |
| Lint policies offline | `atmos policy check` |
| Explain policy decisions | `atmos terraform plan vpc -s prod --explain` |
| Ad hoc component check | `atmos validate component vpc -s prod --schema-path vpc/x.rego --schema-type opa` |
| Findings for code scanning | `atmos aws security analyze --format sarif --max-findings 0` |
| Compliance for one framework | `atmos aws compliance report --framework cis-aws` |
| SBOM | `atmos sbom generate --format spdx-json --output sbom.json` |

### State, secrets and stores

| Concept | Remember |
|---|---|
| Provisioner credentials | Component identity, then the backend role; never provider roles |
| Provisioned backends | `s3` and `azurerm` |
| `!terraform.state` | Backend read; `remote_state_backend`; whitelisted target `env` on S3 only |
| `!terraform.output` | Terraform run; primary `backend`; whole target `env` |
| Read-only role | Same key shape as the backend role |
| SSM roles | `read_role_arn` for reads, `write_role_arn` for writes, no fallback; SSM only |
| Secret scope | Top level `stack`, component `instance`, explicit `global` anywhere |
| `push` vs `import` | Push strict, import lenient |
| `!secret` options | `path`, `raw`, `default` |
| `!store` options | `default`, `query`; 3 or 4 positionals |
| `!store` values | Cleartext, not masked |
| Masking off | Sensitive outputs land in `.tfvars.json` |

### Policies and validation

| Concept | Remember |
|---|---|
| Exit codes | `77` denial; `1` invalid bundle or evaluation error |
| `policy.d/` | Top-level files only; empty existing directory blocks everything |
| `match` | Only `component.command`, `operation`, `terraform.plan` |
| `tags:` list | Any; `!all [..]` for every tag |
| Missing field | Evaluation error; guard with `has()` |
| JSON Schema engine | Action when the input fails the schema |
| OPA in policies | `rego_version: 0` by default |
| Plan deletes | `'delete' in r.change.actions` |
| Approvals | Individual logins, latest decisive review, never override a deny |
| `max_attempts` | Includes the first attempt |
| Component OPA | `package atmos`, rule `errors` |
| `validate component` flags | Both `--schema-path` and `--schema-type`, or neither |
| `tf_cli_vars` | Only `-var` values |
| `validate stacks` | Checks entry shape, not policy files |
