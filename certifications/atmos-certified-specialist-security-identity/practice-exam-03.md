# Atmos Certified Specialist - Security & Identity (ACS-SEC-001) - Practice Exam 3 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.1 fixture: q0101 -->

A platform team adds this source policy in `policy.d/paths.yaml`:

```yaml
spec:
  policies:
    stay-local:
      on: source
      allowed_roots: [../stacks]
      action: deny
      reason: local includes are limited to the stacks folder
      rule: >-
        input.operation == 'include' &&
        input.scheme == 'file' && !input.within_allowed_roots
```

In `stacks/sandbox.yaml`, the `api` component sets `settings_file: !include ../common/limits.yaml`. In
`stacks/live.yaml`, it sets `settings_file: !include ./catalog/limits.yaml`. What happens when an engineer runs
`atmos describe component api -s live`?

- a) It succeeds, because source rules are checked only for the component and stack being described
- **b) It is denied with exit code 77, because the sandbox include is checked when the manifests load** <-
- c) It succeeds, and only `atmos validate stacks` reports the include in the sandbox manifest
- d) It succeeds, and the sandbox include resolves to an empty value with a policy warning

> **Explanation:** Source rules run while Atmos loads the stack manifests, so the out-of-root include in the sandbox
> manifest blocks every command that loads stacks, including a describe of the `live` stack, `list stacks` and
> `validate stacks`. The check is not limited to the described stack, `validate stacks` is denied in the same way
> rather than being the only command that reports it, and a denied include blocks the command instead of producing
> an empty value.

---

### Question 2
<!-- objective: 1.1 fixture: q0102 -->

`atmos.yaml` defines the identity `core-admin` (`aws/permission-set`, `default: true`) and the identity
`billing-writer` (`aws/assume-role` via `core-admin`). The `qa` stack contains:

```yaml
components:
  terraform:
    ledger:
      auth:
        identities:
          Billing-Writer:
            default: true
```

What does `atmos auth validate --stack qa` report?

- a) An error: identity names are case-sensitive, so `Billing-Writer` is an undefined identity
- **b) Valid: the marker refers to `billing-writer`, because identity names are case-insensitive** <-
- c) Valid, but the component now has a second identity named `Billing-Writer` with no `kind`
- d) An error: a component cannot mark a default identity when `atmos.yaml` already has one

> **Explanation:** Identity names are case-insensitive, so Atmos aligns the stack's spelling with the inherited
> `billing-writer` identity during auth merging and the scoped validation passes. The marker does not create a second
> identity without a `kind`, and it is not treated as undefined, which only happens for a name that matches no
> identity in any case. A component-level default supersedes the default from `atmos.yaml` instead of conflicting
> with it.

---

### Question 3
<!-- objective: 3.1 -->

The S3 backend of `vpc` sets `bucket: !env TFSTATE_BUCKET`. The component's `env` section sets
`TFSTATE_BUCKET: acme-dev-tfstate`, the shell exports `TFSTATE_BUCKET=acme-sandbox-tfstate`, and the component
has a default identity. Which bucket does `atmos terraform backend create vpc -s dev` use, and when is it resolved?

- a) `acme-sandbox-tfstate`, resolved before authentication from the process environment
- b) `acme-sandbox-tfstate`, because the shell environment wins over the component `env`
- **c) `acme-dev-tfstate`, resolved after authentication with the component `env` checked first** <-
- d) Neither: `!env` is not supported in backend sections, so the backend command fails

> **Explanation:** For manual backend commands, `!env` values in the backend configuration are resolved after
> authentication, and the component's `env` section is checked before the process environment, so the component
> value wins. Resolution does not happen before authentication, the shell value does not override the component
> `env`, and `!env` is supported in backend sections.

---

### Question 4
<!-- objective: 2.1 fixture: q0104 -->

`atmos.yaml` sets `profiles.base_path: teams/profiles`. Two profile folders named `ci` exist:
`teams/profiles/ci/atmos.yaml` defines the identity `pipeline-runner`, and `profiles/ci/atmos.yaml` defines the
identity `legacy-runner`. Which identities does `atmos describe config --profile=ci` show?

- a) Only `legacy-runner`, because `profiles/` is the default profile directory
- b) Both identities, because the two `ci` folders are merged in priority order
- c) Only `legacy-runner`, because `profiles/` beats a custom base path
- **d) Only `pipeline-runner`, because `profiles.base_path` has top priority** <-

> **Explanation:** Profile discovery checks `profiles.base_path`, then `.atmos/profiles/`, then the XDG user folder,
> then `profiles/`, and when a name exists in several locations the higher-priority folder is used for that name.
> The two folders are not merged, and the visible `profiles/` folder is the lowest-priority location rather than
> the winner.

---

### Question 5
<!-- objective: 2.2 -->

A long data job uses this AWS CLI profile:

```ini
[profile data-loader]
credential_process = atmos aws credential-process --identity data-loader --min-validity 45m
```

Which statement about `--min-validity 45m` is correct?

- a) It sets the session duration Atmos requests from STS for the identity
- **b) Cached credentials with under 45 minutes left are refreshed, not reused** <-
- c) `ATMOS_AWS_CREDENTIAL_PROCESS_MIN_VALIDITY` overrides it when both are set
- d) The command fails when the source can only mint credentials shorter than 45m

> **Explanation:** `--min-validity` is the minimum remaining lifetime for cached credentials to be reused, so
> credentials with less time left are refreshed before they expire. It does not set the STS session duration, the
> environment variable is only the default that the flag overrides, and when a source can only issue shorter
> credentials Atmos prints what it received instead of failing.

---

### Question 6
<!-- objective: 5.2 fixture: q0106 -->

The policy directory contains this rule:

```yaml
no-local-describe:
  on: component.command
  match:
    labels:
      tier: production
  action: deny
  reason: Production billing is described only from the pipeline
  rule: input.command == '' && input.command_path == ['describe', 'component']
```

In the `live` stack, `billing` sets `metadata.labels.tier: production`; in the `uat` stack it sets `tier: uat`.
What happens when a developer runs `atmos describe component billing` for each stack?

- a) Both succeed, because `describe component` runs no tool and skips `component.command`
- **b) `live` is denied with exit code 77, and `uat` prints the merged configuration** <-
- c) Both are denied, because the rule matches the empty `command` of every describe
- d) Neither is denied until the selector is changed to match the stack name `live`

> **Explanation:** Commands that resolve a component without running its tool still pass the `component.command`
> gate, and `describe component` arrives with an empty `command` and `command_path: ["describe", "component"]`. The
> `match.labels` selector picks instances by their resolved `metadata.labels`, so only the `live` instance is denied.
> Describe is not exempt from the gate, the selector keeps the `uat` instance out of the rule, and selectors match
> labels rather than stack names.

---

### Question 7
<!-- objective: 1.1 -->

`atmos.yaml` marks both `dev-admin` and `dev-reader` with `default: true`. A CI job without a terminal runs
`atmos terraform plan app -s dev` with no `--identity` flag and no `ATMOS_IDENTITY`. What happens?

- a) Atmos uses `dev-admin`, the first identity marked as default in file order
- b) Atmos skips both and falls back to the AWS SDK default credential chain
- **c) It fails, listing both defaults with a hint to pass `--identity=<name>`** <-
- d) `atmos auth validate` would reject this configuration before any plan ran

> **Explanation:** Two defaults at the same level conflict: in a terminal Atmos asks which to use, and without one it
> fails with the list of defaults and a hint to pass an identity or remove a default. It never picks one by file
> order, and it does not fall back to the SDK credential chain, which could reach the wrong account. `atmos auth
> validate` does not flag duplicate defaults, so the conflict shows only at run time.

---

### Question 8
<!-- objective: 1.2 fixture: q0108 -->

A security team adds this identity to reach root on a member account:

```yaml
member-root:
  kind: aws/assume-root
  via:
    identity: mgmt-security
  principal:
    target_principal: "200000000002"
    task_policy_arn: arn:aws:iam::aws:policy/AdministratorAccess
```

What does `atmos auth validate` report?

- **a) It fails: `task_policy_arn` must be an AWS-managed `root-task` policy** <-
- b) It passes: any IAM policy ARN can scope the root session
- c) It fails: `aws/assume-root` must chain from a provider with `via.provider`
- d) It passes, but warns that root sessions are capped at 15 minutes by AWS

> **Explanation:** `aws/assume-root` accepts only the AWS-managed root task policies under
> `arn:aws:iam::aws:policy/root-task/`, such as `S3UnlockBucketPolicy`, so a general policy fails validation. Any IAM
> policy cannot scope the root session, the identity correctly chains with `via.identity` (which the docs require),
> and the 15-minute cap is applied at authentication rather than reported by validation.

---

### Question 9
<!-- objective: 5.2 -->

A repository adds `on: atmos.affected` rules to its policy directory. Which TWO statements are true? (Select TWO)

- **a) They run for `describe affected`, `list affected` and `terraform plan --affected`, and filters do not narrow them** <-
- **b) Staged, unstaged or untracked changes in either Git worktree block their evaluation** <-
- c) They also run on a direct `atmos helm deploy app -s prod` through an implicit Git comparison
- d) They compare rendered values, including YAML function results and live Terraform outputs
- e) A denial prints the inventory values that triggered it so that reviewers can see the change

> **Explanation:** Affected rules run on the shared affected analysis of those three commands, and `--stack`,
> tag or label filters, queries and `--error-mode=warn` do not bypass them; both Git worktrees must also be clean.
> Commands that do not request affected analysis, such as a direct Helm deploy, do not run them. Values are merged
> static configuration with templates and YAML functions unevaluated, and the gate does not print inventory values
> in evaluation errors.

---

### Question 10
<!-- objective: 4.1 -->

A file `secrets.env` holds four keys. `DB_URL` and `API_KEY` are declared for the `api` component in `prod`;
`LEGACY_TOKEN` and `DEBUG` are not declared. How do `atmos secret push` and file-mode `atmos secret import` handle
this file for that component and stack?

- a) Both write the two declared keys, then fail because two keys are undeclared
- b) `push` writes the declared keys and then fails on the first undeclared key
- c) Both fail unless `--mode=warn` is passed to accept the undeclared keys
- **d) `push` writes nothing and fails; `import` writes two keys and skips two** <-

> **Explanation:** `push` is strict: it checks every key against the declarations first and fails on the first
> undeclared key before writing anything. File-mode `import` is lenient: it warns about each undeclared key, skips
> it, writes the declared keys and reports a summary. Push does not write the declared keys first, import does not
> fail on undeclared keys, and `--mode` is not a flag that changes this.

---

### Question 11
<!-- objective: 3.2 -->

`!terraform.state` reads the S3 state of a component in another account. The shell has `AWS_PROFILE=dev`, the
target's backend sets `profile: ops-ro`, the target component's `env` sets `AWS_PROFILE: prod-state`, and an
Atmos Auth identity is active. Which credentials are the source for the state read?

- **a) The Atmos Auth identity, which has the highest precedence of the four** <-
- b) The backend `profile`, because it is what `terraform init` would also use
- c) `prod-state` from the target's `env`, which overrides every other source
- d) The shell's `AWS_PROFILE`, because the read runs in the Atmos process

> **Explanation:** Credentials for the in-process S3 reader resolve from the process environment, then the backend
> `profile`, then the whitelisted keys of the target component's `env`, and an active Atmos Auth identity wins
> outright. The backend profile and the target's `env` are used only when no identity is active, and the shell
> environment has the lowest precedence.

---

### Question 12
<!-- objective: 5.2 -->

A GitHub Actions job runs `atmos terraform destroy vpc -s prod`, and a `command` rule denies it. The project's
`atmos.yaml` has no `ci` section. How does the denial appear in the workflow run?

- a) As a failed commit status on the pull request, posted by Native CI
- b) As a job summary, as soon as `ci.enabled: true` is set in `atmos.yaml`
- c) As an annotation pointing at the stack file that defines `vpc` in `prod`
- **d) As one `::error` annotation per denying rule, with no file location** <-

> **Explanation:** Built-in command admission runs before `atmos.yaml` loads, so a denial cannot post commit
> statuses or job summaries. When a CI provider is detected, Atmos emits one error annotation per denying rule, with
> the rule's reason as the message, and needs no CI configuration. The annotation has no file location, because the
> command is denied before any stack is read.

---

### Question 13
<!-- objective: 1.2 -->

The identity `prod-admin` (`aws/assume-role`) chains via `corp-base` (`aws/credential-process`, which runs an
internal helper). `prod-admin` has an invalid configuration. What happens when an engineer runs
`atmos auth exec --identity prod-admin -- aws sts get-caller-identity`?

- a) The helper runs first, and the error appears when the role step is reached
- b) Only the target is validated, after the helper returns
- **c) The error is reported before the `corp-base` helper ever runs** <-
- d) Nothing is validated at run time; only `atmos auth validate` catches it

> **Explanation:** Before authenticating any step, Atmos validates every identity in the chain, so a misconfigured
> later identity is reported before the root helper runs. Validation is not lazy per step, it covers every identity
> rather than only the target, and it happens at run time as well as in `atmos auth validate`.

---

### Question 14
<!-- objective: 1.3 fixture: q0114 -->

A GitHub Actions workflow exports `AZURE_CLIENT_ID` for the app registration. `atmos.yaml` contains this provider
and an `azure/subscription` identity that uses it:

```yaml
auth:
  providers:
    entra-pipeline:
      kind: azure/oidc
      spec:
        tenant_id: "aaaaaaaa-0000-4000-8000-000000000001"
```

What does `atmos auth validate` report?

- a) Valid, because `AZURE_CLIENT_ID` in the environment supplies the client ID
- **b) An error: `azure/oidc` requires `spec.client_id` in its spec** <-
- c) Valid, because the client ID defaults to the Azure CLI public client
- d) An error: an `azure/subscription` identity cannot chain from OIDC

> **Explanation:** `azure/oidc` requires both `spec.tenant_id` and `spec.client_id`, the app registration with
> federated credentials, and the environment variable does not satisfy the missing spec field. The Azure CLI public
> client default applies to `azure/interactive` and `azure/device-code`, not to OIDC, and an `azure/subscription`
> identity can use an OIDC provider.

---

### Question 15
<!-- objective: 6.1 -->

Security Hub reports a finding on an S3 bucket. With the default `aws.security.tag_mapping`, how does
`atmos aws security analyze` decide which component and stack manage the bucket?

- **a) From the `atmos:stack` and `atmos:component` tags, then naming heuristics** <-
- b) From the `Stack` and `Component` tags; untagged findings are left unmapped
- c) From resource naming conventions first, with tags only as a tiebreaker
- d) From the Terraform state of every component, matched by resource ARN

> **Explanation:** Atmos looks up the resource tags first, by default `atmos:stack` and `atmos:component`, which give
> an exact mapping; only when the tags are missing does it fall back to heuristics such as naming conventions, at low
> confidence. The default keys are not `Stack` and `Component`, untagged findings still get the heuristic mapping,
> and naming is a fallback rather than the first choice.

---

### Question 16
<!-- objective: 2.3 -->

An EKS integration auto-provisions during `atmos auth login --identity dev-admin`. Right after login, the engineer
runs `kubectl get pods` in the same shell, and kubectl talks to the wrong cluster. Why?

- a) `auth login` exported `KUBECONFIG`, but only for the current terminal tab
- b) Atmos merged the entry into `~/.kube/config` under a different context name
- c) The kubeconfig is written only by `atmos aws eks update-kubeconfig`, not by login
- **d) Login wrote Atmos's own kubeconfig but did not set `KUBECONFIG` in the shell** <-

> **Explanation:** Login writes the cluster entry to an Atmos-managed kubeconfig, by default
> `~/.config/atmos/kube/config`, but a child process cannot change the parent shell, so plain `kubectl` keeps using
> its usual file. `atmos auth exec`, `atmos auth shell` and `atmos auth env` expose `KUBECONFIG`. Atmos does not merge
> into `~/.kube/config` by default, and the integration does write the entry during login.

---

### Question 17
<!-- objective: 4.2 fixture: q0117 -->

The store `vault-ssm` is `kind: aws/ssm` with `secret: true`. The `staging` stack contains:

```yaml
components:
  terraform:
    payments:
      secrets:
        vars:
          STRIPE_KEY:
            store: vault-ssm
      vars:
        stripe_key: !secret STRIPE_KEY
        webhook_secret: !secret STRIPE_WEBHOOK
```

With masking on and no AWS credentials, what does `atmos describe component payments -s staging` show?

- a) Both values as a masked placeholder, without contacting the SSM store
- b) `stripe_key` masked, and `webhook_secret` auto-declared against `vault-ssm`
- **c) An error: `STRIPE_WEBHOOK` is not declared under `secrets.vars`** <-
- d) An error from SSM, because describe must read each secret to mask it

> **Explanation:** Atmos looks up the declaration of every `!secret` before the masked fast path, so the undeclared
> name fails the command even though describe never contacts the backend for declared secrets. A declared secret
> alone would show a masked placeholder without an SSM call, and Atmos never auto-declares a secret against a store.

---

### Question 18
<!-- objective: 4.2 -->

A Helmfile component needs a database password from the declared secret `DB_PASSWORD`. Where do the docs say to
reference it?

- **a) In the component's `env` with `!secret`, read with `requiredEnv` in Helmfile** <-
- b) In `vars` with `!secret`, since masking keeps it out of the values file
- c) In `vars` with `!secret`, which Atmos delivers as a `TF_VAR_` variable
- d) Only by wrapping `atmos helmfile apply` in `atmos secret exec` every time

> **Explanation:** For Helmfile, Packer and Ansible, resolved `env` values are injected into the tool's process
> environment, while the variables file Atmos writes for them is plaintext on disk. Masking affects output, not
> that file, `TF_VAR_` delivery is Terraform's mechanism, and the `env` section is the documented pattern rather
> than an `atmos secret exec` wrapper.

---

### Question 19
<!-- objective: 3.2 -->

For the `vpc` component, `backend.s3.assume_role.role_arn` is a read-write role and
`remote_state_backend.s3.assume_role.role_arn` is a read-only role. Another component sets
`vpc_id: !terraform.output vpc vpc_id`. Which role does that read use?

- **a) The read-write role, because `!terraform.output` runs Terraform with `backend`** <-
- b) The read-only role, because every remote read uses `remote_state_backend`
- c) Neither: `!terraform.output` asks the AWS provider and needs no state access
- d) The read-only role, which also replaces `backend` for Terraform runs

> **Explanation:** `!terraform.output` runs `terraform init` and `terraform output` with the target's primary
> `backend` section, so a read-only `remote_state_backend` helps `!terraform.state` but not this function. Not every
> remote read switches to `remote_state_backend`, the function reads state through Terraform, and
> `remote_state_backend` never replaces `backend` for Terraform runs.

---

### Question 20
<!-- objective: 1.3 -->

Atmos prepares the environment for Terraform when a component uses an Azure identity. Which TWO statements are
true? (Select TWO)

- **a) With an `azure/oidc` provider it sets `ARM_USE_OIDC=true` and `ARM_CLIENT_ID`** <-
- b) It exports `ARM_ENVIRONMENT=public` when the provider uses the commercial cloud
- **c) With `azure/interactive`, `azure/device-code` or `azure/cli` it sets `ARM_USE_CLI=true`** <-
- d) With `azure/oidc` it exports the app's client secret as `ARM_CLIENT_SECRET`
- e) With an `azure/cli` provider it sets `ARM_USE_MSI=true` for managed identity

> **Explanation:** OIDC providers get `ARM_USE_OIDC=true` and the client ID, and the CLI-cache providers get
> `ARM_USE_CLI=true` so the Azure providers use the MSAL cache Atmos writes. `ARM_ENVIRONMENT` is exported only for
> sovereign clouds, not for `public`. OIDC is secretless federation, and `ARM_CLIENT_SECRET` and `ARM_USE_MSI` are
> among the variables Atmos clears from the environment it prepares.

---

### Question 21
<!-- objective: 1.3 fixture: q0121 -->

`atmos.yaml` contains this provider and an `aws/assume-role` identity that uses it:

```yaml
auth:
  providers:
    gha:
      kind: github/oidc
      region: ap-southeast-2
```

What does `atmos auth validate` report?

- **a) An error: `spec.audience` is required and has no default** <-
- b) Valid: the audience defaults to `sts.amazonaws.com` for AWS roles
- c) Valid: `region` is enough for an AWS role assumed through GitHub
- d) Valid: the audience is read from `ACTIONS_ID_TOKEN_REQUEST_URL`

> **Explanation:** A `github/oidc` provider must set `spec.audience` to the value the cloud trust policy expects,
> for AWS usually `sts.amazonaws.com`, and validation fails without it. There is no default audience, `region` only
> selects the STS endpoint, and the request URL variable is the token endpoint rather than the audience.

---

### Question 22
<!-- objective: 1.2 -->

Which THREE sources does Atmos use to obtain credentials for an `aws/user` break-glass identity? (Select THREE)

- **a) Static `access_key_id` and `secret_access_key` in `atmos.yaml`, including `!env` references** <-
- b) `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` already exported in the shell
- **c) Keys stored in the keyring by `atmos auth user configure`** <-
- d) The default profile in `~/.aws/credentials` on the engineer's machine
- **e) The browser OAuth2 PKCE flow through the AWS sign-in service** <-
- f) The EC2 instance profile, read through the instance metadata service

> **Explanation:** An `aws/user` identity uses static keys from `atmos.yaml`, then keys stored in the keyring, then the
> browser PKCE flow, which is on by default. Atmos does not consult ambient credentials for this kind: exported
> variables are read only through an explicit `!env` reference, and the shared credentials file and the instance
> profile are not used.

---

### Question 23
<!-- objective: 5.3 -->

A Rego plan check used with Spacelift reads Spacelift labels and a `pci_compliant` stack variable from its input.
The team moves the module unchanged into an `on: terraform.plan` rule. Why does it not work?

- a) Atmos adds stack `vars` to the plan input, but not under the Spacelift key
- **b) Native plan JSON has no stack metadata, and Atmos does not add vars to `input`** <-
- c) `data.atmos_context.request.subject` holds every `settings` value instead
- d) The rule must first call `atmos describe component` to collect the labels

> **Explanation:** Those fields are not part of native Terraform plan JSON, and the OPA engine exposes only the rule's
> literal `with` parameters and the instance identity, tags and labels through `data.atmos_context`. Atmos does not
> merge stack `vars` into the input, the request subject does not carry all settings, and predicates cannot run
> commands to collect more input. Config-only checks belong in component OPA validation.

---

### Question 24
<!-- objective: 4.3 -->

The store `infra/ssm` is `kind: aws/ssm` with `prefix: /acme` and no `stack_delimiter`. A store hook writes the key
`vpc_id` for the component `vpc` in the stack `plat-ue2-prod`. An external tool must read the same parameter.
Which name does it use?

- a) `/acme/plat-ue2-prod/vpc/vpc_id`
- **b) `/acme/plat/ue2/prod/vpc/vpc_id`** <-
- c) `/plat/ue2/prod/vpc/vpc_id/acme`
- d) `/acme/vpc/plat-ue2-prod/vpc_id`

> **Explanation:** The SSM key joins the prefix, the stack name split on the stack delimiter, the component split on
> `/`, and the key, with `/`. The SSM store defaults the delimiter to `-`, so the stack becomes three segments rather
> than one, and the prefix is the first segment, not the last.

---

### Question 25
<!-- objective: 4.4 -->

A catalog file imported into many stacks gives `eks` the `vpc_id` that `vpc` publishes to the store `ops/ssm` in
the same stack. Which form do the docs prefer?

- a) `!store ops/ssm {{ .stack }} vpc vpc_id`, required when the file is imported into many stacks
- b) `!store ops/ssm {{ .atmos_stack }} vpc vpc_id`, since `.stack` names the importing file
- **c) `!store ops/ssm vpc vpc_id`, which reads the current stack without a template** <-
- d) `!store ops/ssm vpc vpc_id`, which reads a store-global key that has no stack

> **Explanation:** The form without a stack argument reads the component's key in the current stack, the same as
> passing `{{ .stack }}`, but it is simpler and faster because it needs no Go template. The template form is not
> required for shared catalog files, `.stack` and `.atmos_stack` both give the current stack, and the short form is
> not a store-global lookup.

---

### Question 26
<!-- objective: 4.5 fixture: q0126 -->

`atmos.yaml` and the `test` stack contain:

```yaml
settings:
  terminal:
    mask:
      replacement: "#hidden#"
      patterns: ['zt-key-[0-9]{6}']
      literals: ["opensesame-99"]
# stacks/test.yaml, component notifier:
vars:
  partner_key: zt-key-482913
  old_password: opensesame-99
  ci_token: ghp_0123456789abcdefghijklmnopqrstuvwxyz
```

What does `atmos describe component notifier -s test --format json` show for these variables?

- a) `#hidden#` for `partner_key` and `old_password`; the GitHub token is shown as-is
- b) `#hidden#` for `partner_key` only, because `literals` are regular expressions
- c) All three in cleartext, because masking does not apply to JSON output
- **d) `#hidden#` for `partner_key`, `old_password` and the GitHub token** <-

> **Explanation:** Custom patterns and literals are added to the built-in patterns rather than replacing them, so the
> GitHub token is still masked, and `replacement` changes the text for every masked value. Literals are exact string
> matches, not regular expressions, and masking applies to every output format, including JSON.

---

### Question 27
<!-- objective: 6.2 -->

`atmos aws compliance report --framework pci-dss` produces no data for PCI DSS, while Security Hub holds findings
for other standards. What is the likely cause?

- a) Atmos evaluated the PCI controls itself and found no failing resources
- **b) The PCI DSS standard is not enabled in Security Hub, so it was skipped** <-
- c) The command failed, because Atmos could not enable the standard itself
- d) PCI DSS data appears only with `--format json`; markdown leaves it out

> **Explanation:** The report reads Security Hub's enabled standards, and when the requested standard is not enabled
> Atmos warns that no compliance data is available for that framework and moves on instead of failing. It does not
> evaluate controls itself or enable standards, and the output format does not decide whether the data exists.

---

### Question 28
<!-- objective: 6.3 fixture: q0128 -->

A compliance team asks for an SPDX document from `atmos sbom generate`. Which statement is correct?

- a) SPDX is the default; pass `--format cyclonedx-json` to get CycloneDX
- b) `--format spdx-tag-value` and `--format cyclonedx-xml` are also accepted
- **c) Pass `--format spdx-json`; without `--output` it goes to stdout** <-
- d) `--output` is required; its file extension selects the format

> **Explanation:** `--format` accepts only `cyclonedx-json`, the default, and `spdx-json`, and the document is
> written to stdout unless `--output` names a file. CycloneDX is the default rather than SPDX, any other format value
> is rejected as unsupported, and the file extension does not choose the format.

---

### Question 29
<!-- objective: 2.2 -->

Which TWO statements about the output of `atmos aws credential-process` are true? (Select TWO)

- **a) The JSON document always has `Version` set to `1`** <-
- b) The secret values are masked like the rest of Atmos output
- **c) Long-lived keys are printed without `SessionToken` and `Expiration`** <-
- d) `Expiration` is printed in the time zone of the local machine
- e) It prints `export AWS_ACCESS_KEY_ID=...` lines for the shell to evaluate

> **Explanation:** The command prints one JSON document in the AWS process-credential format with `Version` 1, and
> long-lived keys omit the session token and expiration. The credentials are printed unmasked because delivering
> them is the purpose of the command, `Expiration` is an RFC3339 timestamp in UTC, and no shell export lines are
> printed.

---

### Question 30
<!-- objective: 5.4 fixture: q0130 -->

A policy file adds this OPA rule, without `rego_version`, and the module below:

```yaml
no-workflow-list:
  on: command
  engine: opa
  opa:
    query: data.atmos.cli.denials
    modules: [rego/cli.rego]
  action: deny
```

```rego
package atmos.cli

denials contains msg if {
  input.command == "list workflows"
  msg := "workflow listing is disabled"
}
```

What happens when an engineer runs `atmos list stacks`?

- a) It succeeds; the module is compiled only when `list workflows` is run
- b) It succeeds; Atmos detects the Rego v1 syntax from the `if` keyword
- **c) It fails with a Rego parse error until the rule sets `rego_version: 1`** <-
- d) It succeeds; a query that is undefined counts as no violations

> **Explanation:** The default `rego_version` is 0, legacy syntax, and modules are compiled when the policy bundle
> loads, so the v1 module breaks every command until the rule sets `rego_version: 1`. Atmos does not detect the
> version per file or compile lazily per command, and an undefined query is an evaluation error rather than a pass.

---

### Question 31
<!-- objective: 1.5 -->

Which TWO statements about `atmos auth shell` are true? (Select TWO)

- **a) Each nested Atmos shell increments `ATMOS_SHLVL`** <-
- b) Pressing Ctrl-C at the prompt ends the authenticated session
- **c) Without shell arguments after `--`, it starts a login shell on Linux and macOS** <-
- d) Variables already set in your environment win over the auth variables
- e) `--shell` defaults to `/bin/sh` and ignores the `$SHELL` variable

> **Explanation:** `ATMOS_SHLVL` tracks the nesting depth, and with no arguments after `--` Atmos starts a login
> shell. Ctrl-C belongs to the shell, so you leave with `exit` or Ctrl-D, and authentication variables take
> precedence over existing values. The shell comes from `--shell`, then `$SHELL`, then `bash`, then `sh`.

---

### Question 32
<!-- objective: 1.4 fixture: q0132 -->

`atmos.yaml` defines the identity `ops-sub` (`azure/subscription`, `default: true`) via an `azure/interactive`
provider, without a `principal`. The `sbx` stack sets `vars.subscription_id` and contains:

```yaml
components:
  terraform:
    aks-core:
      auth:
        identities:
          ops-sub:
            principal:
              subscription_id: "{{ .vars.subscription_id }}"
```

`atmos describe component aks-core -s sbx` shows the rendered subscription ID. What does
`atmos auth validate --stack sbx` report?

- a) Valid: it renders templates the same way `describe component` does
- b) Valid: dynamic values are treated as resolved and skipped
- c) An error: `principal.subscription_id` is missing from `atmos.yaml`
- **d) An error: it cannot fully validate the templated value** <-

> **Explanation:** Scoped validation is a static check that does not evaluate templates or YAML functions, so a dynamic
> auth value produces a cannot fully validate error instead of being accepted. It does not render templates like
> describe, it does not skip dynamic values, and with `--stack` the principal supplied by the stack counts, so
> `atmos.yaml` does not need its own placeholder.

---

### Question 33
<!-- objective: 1.4 -->

A script runs `atmos auth whoami --identity dev-admin` to decide whether to log in. The laptop is offline, and the
cached AWS credentials expire in two hours. What happens?

- a) It exits 1, because STS cannot confirm the credentials are valid
- b) It refreshes the credentials, then exits 0 once the network returns
- **c) It exits 0 based on the cached expiration and warns on stderr** <-
- d) It exits 0 silently, as it also does for expired credentials

> **Explanation:** `whoami` exits 1 only for a definite answer: no credentials, or credentials that are expired or
> rejected. When STS cannot be reached, the result falls back to the cached expiration, so unexpired credentials exit
> 0 with a warning. It reports rather than refreshes, and expired credentials exit 1.

---

### Question 34
<!-- objective: 4.3 -->

Which THREE statements about a store with `kind: github/actions` are true? (Select THREE)

- **a) The token falls back to `ATMOS_PRO_GITHUB_TOKEN`, `ATMOS_GITHUB_TOKEN`, then `GITHUB_TOKEN`** <-
- **b) With `environment:` set, the job needs `id-token: write` for Atmos to check the environment** <-
- **c) A repository mismatch found during a read in a runner is reported as a warning** <-
- d) GitHub Enterprise Server is supported by pointing the store's API URL option at the server
- e) `environment: production` makes Atmos write organization-level secrets
- f) `atmos store list` cannot enumerate the keys of a GitHub Actions store

> **Explanation:** Without a `token` option the store tries the three variables in that order, the environment check
> reads the `environment` claim of the Actions OIDC token and is skipped silently without `id-token: write`, and
> alignment problems are warnings, never errors. Only `api.github.com` is targeted, `environment` selects
> environment-level secrets instead of repository secrets, and GitHub Actions supports key enumeration.

---

### Question 35
<!-- objective: 6.3 -->

Which statement about the evidence and scope of `atmos sbom generate` is correct?

- **a) Source integrity is a Git commit, OCI digest or content-tree SHA-256, never cache metadata** <-
- b) Presigned source URLs keep their query tokens so the sources can be fetched again
- c) Container images of deployed workloads are inventoried with their package contents
- d) A cached download's metadata counts as integrity evidence when no commit exists

> **Explanation:** Atmos uses a Git commit, an OCI manifest digest or a content-tree SHA-256 as integrity evidence
> and never treats cache metadata as a guarantee. It removes credentials and query strings from source references
> before they reach locks or SBOM output, and it reports container images and their contents as outside the initial
> scope instead of inventorying them.

---

### Question 36
<!-- objective: 5.4 -->

A retry policy on `terraform.init.error` sets `with.max_attempts: 3`. The `vpc` component also has its own `retry`
with `max_attempts: 5`, and the policy matches the first init failure. How many init attempts can run at most?

- a) Eight: the policy budget is added to the component's budget
- b) Four: the first attempt plus three retries from the policy
- c) Five: the component's own `retry` always wins over a policy
- **d) Three: the policy budget replaces it and counts the first attempt** <-

> **Explanation:** `with.max_attempts` includes the first attempt, and a selected retry policy replaces that
> invocation's component retry budget; the component `retry` is only the fallback when no policy matches the first
> failure. Budgets are not added together, three attempts do not mean three retries, and the component setting does
> not win over a matching policy.

---

### Question 37
<!-- objective: 6.4 -->

No `artifacts.verification` trusted identities or keys apply to the repository `shared`. A signed artifact exists
there. What do `atmos artifacts verify` and `atmos artifacts inspect` report for it?

- **a) verify fails with status `unchecked`; inspect reports `unchecked` and exits 0** <-
- b) Both succeed, because the artifact carries a signature from the publisher
- c) Both fail with status `unchecked` until a trust policy is configured
- d) verify succeeds because a catalog entry vouches for it; inspect fails

> **Explanation:** Verify always requires a trusted, valid signature, so with no trust configured it fails with
> `unchecked` and never reports success. Inspect lists signature evidence as untrusted and reports `unchecked`
> without failing, because only a configured policy that fails makes it exit nonzero. Catalog entries and labels
> never establish trust.

---

### Question 38
<!-- objective: 3.3 -->

The store `shared/ssm` (`kind: aws/ssm`) sets `identity: ops-base` and `read_role_arn`, but no `write_role_arn`.
Which credentials does a write to this store, for example from a store hook, use?

- a) The `read_role_arn` role, assumed as a fallback for writes
- b) The read role, passed to the AWS SDK as `AWS_PROFILE`
- c) The `ops-base` identity is skipped; writes use the default AWS chain
- **d) The `ops-base` credentials directly, with no role assumed** <-

> **Explanation:** The SSM store assumes `read_role_arn` or `write_role_arn` through STS on top of its base
> credentials, here the `ops-base` identity, and when the role for an operation is not set it uses the base
> credentials directly. There is no fallback from one role to the other, roles are assumed with STS rather than
> passed as a profile, and the store identity is not skipped.

---

### Question 39
<!-- objective: 5.5 fixture: q0139 -->

The `qa` stack contains this entry, and `schemas/jsonschema/network/cost.json` requires `vars.cost_center`, which
`network` does not set:

```yaml
settings:
  validation:
    cost-tags:
      schema_type: jsonschema
      schema_path: network/cost.json
      disabled: true
```

An engineer runs `atmos validate component network -s qa`, then the same command with
`--schema-path network/cost.json --schema-type jsonschema`. What happens?

- a) Both fail: `disabled` is not a valid key in a `settings.validation` entry
- b) Both pass: a disabled entry turns validation off for the component
- **c) The first passes; the second fails with `missing properties: 'cost_center'`** <-
- d) Both fail: the entry still runs, and `enabled: false` is the key that skips it

> **Explanation:** `validate component` skips an entry with `disabled: true`, but schemas passed explicitly with
> `--schema-path` and `--schema-type` still run. `disabled` is an accepted entry key, it does not switch off
> validation for explicit flags, and `enabled` is not an accepted key at all.

---

### Question 40
<!-- objective: 5.5 fixture: q0140 -->

The `edge` component in `qa` sets `settings.team: networking` and `vars.owner: networking`, and its
`settings.validation` entry points at this JSON Schema:

```json
{
  "type": "object",
  "required": ["settings"],
  "properties": {
    "settings": {"type": "object", "required": ["owner"]}
  }
}
```

What does `atmos validate component edge -s qa` report?

- a) It passes, because the schema root is `vars` and `vars.owner` is set
- **b) It fails at `/settings`, which has no `owner` key** <-
- c) It passes, because `settings` is removed before schema validation
- d) It fails, because Draft-07 schemas cannot use a nested `required`

> **Explanation:** A component JSON Schema validates the whole resolved component section, including `settings`,
> `vars`, `metadata` and `env`, so the schema can require keys in `settings` even though they never reach
> Terraform. The root is not the `vars` map, `settings` is not stripped, and nested `required` keywords are valid.

---

### Question 41
<!-- objective: 5.3 -->

Terraform plan policies are configured. Which TWO statements describe when they are evaluated? (Select TWO)

- **a) After `plan` exits 0 or 2, the requested plan file is published only if policies pass** <-
- b) The plan is checked by parsing the console output that Terraform prints after `plan`
- **c) `apply --from-plan` re-evaluates a private copy and applies that copy only if it passes** <-
- d) When the policies fail, Atmos deletes an existing output plan file
- e) Plans created with `plan -destroy` skip plan policies, so their deletions are applied as saved

> **Explanation:** Plan policies run on the saved plan after Terraform's `plan` exits 0 or 2, and a saved-plan apply
> evaluates a private copy again before applying that same copy. There is no fallback to parsing console output, an
> existing output file is left unchanged on failure, and destroy plans get the same checks as ordinary plans.

---

### Question 42
<!-- objective: 1.5 -->

A GitHub Actions step runs `atmos auth env --identity data-sync --format=credential-process` for an AWS identity.
The runner sets `GITHUB_ENV`, and the step passes no `--output-file`. Where do the credentials go?

- **a) To stdout as one JSON document, because this format never uses `$GITHUB_ENV`** <-
- b) To the `$GITHUB_ENV` file, as with `--format=github`, for the later steps
- c) Nowhere: without `--login`, the command prints file paths and no credentials
- d) To `~/.aws/credentials`, where the AWS CLI in later steps can read them

> **Explanation:** The `credential-process` format prints the AWS process-credential JSON, like
> `atmos aws credential-process`, and unlike `--format=github` it never falls back to `$GITHUB_ENV`: without
> `--output-file` it prints to stdout, and with one it writes an owner-only `0600` file. It authenticates whenever
> the cached credentials are missing or about to expire, so it does not need `--login`, and it does not write to
> `~/.aws/credentials`.

---

### Question 43
<!-- objective: 1.5 -->

A CI job sets `ATMOS_IDENTITY=false`. Which auth command still runs, using the current environment and no Atmos
credentials?

- **a) `atmos auth exec -- terraform version`** <-
- b) `atmos auth shell`, which opens an unauthenticated shell
- c) `atmos auth env`, which prints nothing and exits with 0
- d) `atmos auth whoami`, which reports an identity named `false`

> **Explanation:** Among the auth subcommands, only `auth exec` honors a disabled identity: it runs the command with
> the current environment plus the global `env` from `atmos.yaml`. `login`, `logout`, `whoami`, `env`, `shell` and
> `console` return an error instead, and none of them looks up an identity named `false`.

---

### Question 44
<!-- objective: 1.6 fixture: q0144 -->

`atmos.yaml` contains:

```yaml
auth:
  logs:
    level: info
  identities:
    runner:
      kind: aws/ambient
```

What does `atmos auth validate` report?

- a) Valid: the level is case-insensitive like the main `logs.level`
- b) Valid, but auth logs fall back to `Info` with a warning
- **c) An error: the level must be exactly `Debug`, `Info`, `Warn` or `Error`** <-
- d) An error: `auth.logs` accepts only `Trace` or `Debug` for credential flows

> **Explanation:** `auth.logs.level` accepts only `Debug`, `Info`, `Warn` or `Error`, compared with exactly that case,
> so `info` fails validation. The value is not matched case-insensitively, there is no silent fallback, and `Trace`
> is not one of the accepted levels.

---

### Question 45
<!-- objective: 2.3 -->

A team writes kubeconfig entries with `atmos azure aks update-kubeconfig`, and kubectl calls
`atmos azure aks token`. Which statement about the token is correct?

- a) It uses the cluster's local admin certificate from the ARM API
- b) It shells out to `az aks get-credentials` and `kubelogin`
- c) It works the same for clusters that use only local Kubernetes accounts
- **d) It is an AAD token for the AKS server app, so AAD integration is needed** <-

> **Explanation:** When the identity authenticates, Atmos also acquires a token scoped to the AKS server application,
> and the token command returns it as an ExecCredential, so only clusters with Azure AD integration are supported.
> It does not use the local admin certificate, it never calls `az` or `kubelogin`, and clusters with only local
> accounts are rejected.

---

### Question 46
<!-- objective: 5.6 fixture: q0146 -->

`schemas.opa.base_path` is `schemas/opa`. The file `schemas/opa/dns/zone.rego` exists, but `dns/records.rego` and
the folder `lib/dns` do not. Which `settings.validation` entry for `dns` makes `atmos validate stacks` fail?

- a)
```yaml
zone-rules:
  schema_type: opa
  schema_path: dns/records.rego
```
- b)
```yaml
zone-rules:
  schema_type: opa
  schema_path: dns/zone.rego
  description: zone checks
  timeout: 10
```
- c)
```yaml
zone-rules:
  schema_type: opa
  schema_path: dns/zone.rego
  module_paths: [lib/dns]
```
- **d)** <-
```yaml
zone-rules:
  schema_type: rego
  schema_path: dns/zone.rego
```

> **Explanation:** `validate stacks` checks the shape of each entry through the manifest schema, and `schema_type`
> must be `jsonschema` or `opa`, so `rego` fails. It does not check that policy or module files exist and does not
> run them, so the missing file and module folder surface only in `validate component`, and `description` and
> `timeout` are accepted entry keys.

---

### Question 47
<!-- objective: 1.6 -->

An `aws/user` identity sets `session.duration: 24h` in `atmos.yaml` and has no `mfa_arn`. Its keyring entry from
`atmos auth user configure` stores a duration of `8h`. Which session duration does Atmos request?

- a) 8h, because the keyring value overrides `atmos.yaml`
- **b) 12h: the YAML value wins and is clamped to the no-MFA maximum** <-
- c) None: `auth validate` rejects 24h for an identity without MFA
- d) 24h, because IAM users can hold sessions of up to 36 hours

> **Explanation:** The duration comes from `atmos.yaml` first, then the keyring, then the 12-hour default, and values
> outside the AWS limits are clamped with a warning: 15 minutes to 12 hours without MFA, up to 36 hours with an MFA
> device. The keyring value does not win, 24h is clamped rather than rejected, and 36 hours requires MFA.

---

### Question 48
<!-- objective: 4.5 -->

The `app` component reads the sensitive output `db_password` of `rds` (`sensitive = true`) with
`!terraform.output`. To debug, an engineer runs `atmos terraform apply app -s dev --mask=false`. What changes
besides the terminal display?

- a) Nothing; masking only affects what the terminal shows, never any files
- b) Declared `!secret` values are now also written to the generated varfile
- **c) The sensitive output is not sent as `TF_VAR_` and may land in `.tfvars.json`** <-
- d) Nothing; sensitive outputs always travel as `TF_VAR_`, whatever the mask setting

> **Explanation:** With masking off, Atmos does not register sensitive outputs as secrets, so a consuming variable is
> no longer moved to `TF_VAR_` delivery and stays in the generated `.tfvars.json` file. Masking therefore affects
> files as well as display, declared secrets keep their no-secrets-on-disk handling, and `TF_VAR_` delivery of
> sensitive outputs depends on masking being enabled.

---

### Question 49
<!-- objective: 3.3 -->

In the `dev` stack, `dns` sets `providers.aws.assume_role.role_arn`; in the `sandbox` stack, `dns` has no
`providers` section. An engineer runs `dns` in `dev` and then in `sandbox` from the same component folder. What
happens to `providers_override.tf.json`?

- a) It is kept from the `dev` run, so the dev role applies until deleted by hand
- **b) It is removed for `sandbox`; when written, it has owner-only `0600` mode** <-
- c) It is kept, but Terraform ignores override files when no providers are set
- d) It is rewritten as an empty file with world-readable `0644` mode

> **Explanation:** Atmos writes the providers override with mode 0600 and removes a stale file when the current stack
> has no `providers` section, so an earlier stack's provider role cannot apply to another stack. The file is not kept
> for manual cleanup, Terraform would load any override file present, and it is not rewritten as an empty
> world-readable file.

---

### Question 50
<!-- objective: 5.6 fixture: q0150 -->

The `dev` stack sets `vars.app_version: "1.8.0"` for `release` and attaches this OPA policy through
`settings.validation`:

```rego
package atmos

errors["app_version must be passed with -var on the command line"] {
  not input.tf_cli_vars.app_version
}
```

What does `atmos validate component release -s dev` report?

- **a) It fails: `tf_cli_vars` holds only `-var` values, and validate passes none** <-
- b) It passes, because the stack's `vars.app_version` fills `tf_cli_vars`
- c) It passes, because `TF_VAR_app_version` in the environment fills `tf_cli_vars`
- d) It fails until the engineer adds `-var app_version=1.8.0` to `validate component`

> **Explanation:** `tf_cli_vars` contains only variables passed with `-var` on the Terraform command line, so a stack
> value does not satisfy the policy and `validate component`, which passes no `-var`, always fails it. Stack `vars`
> and `TF_VAR_` variables do not populate `tf_cli_vars`, and `validate component` has no `-var` option to simulate
> one.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b | 2 | b | 3 | c |
| 4 | d | 5 | b | 6 | b |
| 7 | c | 8 | a | 9 | a,b |
| 10 | d | 11 | a | 12 | d |
| 13 | c | 14 | b | 15 | a |
| 16 | d | 17 | c | 18 | a |
| 19 | a | 20 | a,c | 21 | a |
| 22 | a,c,e | 23 | b | 24 | b |
| 25 | c | 26 | d | 27 | b |
| 28 | c | 29 | a,c | 30 | c |
| 31 | a,c | 32 | d | 33 | c |
| 34 | a,b,c | 35 | a | 36 | d |
| 37 | a | 38 | d | 39 | c |
| 40 | b | 41 | a,c | 42 | a |
| 43 | a | 44 | c | 45 | d |
| 46 | d | 47 | b | 48 | c |
| 49 | b | 50 | a | | |
