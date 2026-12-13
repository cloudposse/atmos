# Atmos Certified Specialist - Security & Identity (ACS-SEC-001) - Practice Exam 1 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 4.1 fixture: q0001 -->

The `staging` stack manifest declares a secret at the top level and again under one component. The store
`vault-ssm` is a `secret: true` store:

```yaml
vars:
  stage: staging
secrets:
  vars:
    QUEUE_PASSWORD:
      store: vault-ssm
components:
  terraform:
    billing:
      secrets:
        vars:
          QUEUE_PASSWORD:
            store: vault-ssm
    scheduler:
      vars:
        name: scheduler
```

Which `scope` does `atmos describe component` show for `QUEUE_PASSWORD` on `billing` and on `scheduler`?

- a) `instance` on both, because re-declaring the secret under `billing` converts it for the whole stack
- b) `global` on both, because a top-level `secrets` block is shared across every stack
- c) `stack` on both, because the top-level declaration takes precedence over the component one
- **d) `instance` on `billing` and `stack` on `scheduler`** <-

> **Explanation:** Scope is derived from where a secret is declared: the top-level block makes it stack-scoped, and
> re-declaring it under `billing` pulls only that component down to its own instance-scoped value. Other components,
> such as `scheduler`, keep the shared stack value, so the re-declaration does not convert the whole stack. The
> `global` scope comes only from an explicit `scope: global`, and the component declaration is not overridden by the
> stack one.

---

### Question 2
<!-- objective: 5.1 fixture: q0002 -->

A policy denies `describe component` for regulated instances. The `dev` stack has three instances:
`ledger` tagged `[pci]`, `vault` tagged `[pci, sensitive]` and `site` tagged `[public]`.

```yaml
spec:
  policies:
    no-describe:
      on: component.command
      match:
        tags: [pci, sensitive]
      action: deny
      reason: Regulated instances are not described here
      rule: input.command_path == ['describe', 'component']
```

Which instances does `atmos describe component <name> -s dev` deny?

- a) Only `vault`, because a plain `tags` list must match every listed tag
- b) All three, because `match` selectors are not applied to `component.command` rules
- **c) `ledger` and `vault`** <-
- d) None, because the bundle is rejected until the list is written as `!any [pci, sensitive]`

> **Explanation:** A plain `match.tags` list matches an instance that has any of the listed tags, so both `ledger`
> and `vault` are denied with exit code 77 and `site` is allowed. Requiring every tag needs the literal selector
> syntax `tags: !all [pci, sensitive]`, which would deny only `vault`. Selectors do apply to `component.command`
> rules, and a plain list is valid without `!any`.

---

### Question 3
<!-- objective: 5.1 fixture: q0003 -->

A project uses the default `policy.d/` directory next to its `atmos.yaml`, with `ATMOS_POLICY_DIR` unset. In which
TWO layouts does `atmos list stacks` fail with `invalid policy: configured directory contains no policies`?
(Select TWO)

- a) The project has no `policy.d/` directory at all
- **b) `policy.d/` holds only a `README.md` that describes the policies** <-
- c) `policy.d/plan.yml` holds a single `on: terraform.plan` rule
- **d) `policy.d/` holds its only rule in `policy.d/guards/commands.yaml`** <-
- e) `policy.d/guard.json` holds a valid `on: command` rule whose `rule` is `"false"`

> **Explanation:** An existing policy directory that yields no rules blocks every command. Only regular `.yaml`,
> `.yml` and `.json` files directly in the directory are loaded, so a lone `README.md` or a rule placed in a
> subdirectory leaves it empty. A missing default directory simply means no policies, a `.yml` plan rule is loaded
> and does not apply to `list stacks`, and a JSON document with a false predicate loads and is not applicable.

---

### Question 4
<!-- objective: 1.1 -->

`atmos.yaml`, the stack and the component each mark some identity with `default: true`. For one run, an operator
must use `prod-admin` as the primary identity regardless of those markers. Which TWO commands do this? (Select TWO)

- a) `ATMOS_AUTH_IDENTITY=prod-admin atmos terraform plan api -s prod`
- **b) `atmos terraform plan api -s prod --identity=prod-admin`** <-
- c) `atmos terraform plan api -s prod --profile=prod-admin`
- d) Mark `prod-admin` with `required: true` in `atmos.yaml`, then run `atmos terraform plan api -s prod`
- **e) `ATMOS_IDENTITY=prod-admin atmos terraform plan api -s prod`** <-

> **Explanation:** The `--identity` flag, and its environment variable `ATMOS_IDENTITY`, take precedence over the
> configured default identity. `ATMOS_AUTH_IDENTITY` is not a variable Atmos reads, and `--profile` selects a
> configuration profile rather than an identity. `required: true` only authenticates an identity as a secondary,
> while the default identity stays the primary.

---

### Question 5
<!-- objective: 1.1 fixture: q0005 -->

`atmos.yaml` defines `core-admin` (an `aws/permission-set`) and this chained identity:

```yaml
live-deployer:
  kind: aws/assume-role
  via:
    identity: core-admin
  principal:
    assume_role: arn:aws:iam::210987654321:role/Deployer
```

In the `live` stack, the `ingress` component sets only this, and `queue` sets no `auth`:

```yaml
auth:
  identities:
    live-deployer:
      principal:
        assume_role: arn:aws:iam::555555555555:role/IngressAdmin
```

What do the merged `auth` sections of `ingress` and `queue` show for `live-deployer`?

- **a) `ingress` gets the `IngressAdmin` role with the global `kind` and `via` kept, and `queue` keeps `Deployer`** <-
- b) `ingress` gets an identity holding only `principal.assume_role`, so `kind` and `via` must be restated there
- c) Both keep `Deployer`, because component `auth` cannot change an identity that `atmos.yaml` defines
- d) Both get `IngressAdmin`, because a component identity override applies to every component in the stack

> **Explanation:** A component-level identity with the same name as a global one is deep-merged into it field by
> field, so `ingress` keeps `kind: aws/assume-role` and `via.identity: core-admin` and gets the new role ARN. The
> merge is per component, so `queue` keeps the global ARN. The component entry neither replaces the whole identity
> nor is ignored.

---

### Question 6
<!-- objective: 5.1 fixture: q0006 -->

A folder `platform/` (no `atmos.yaml` of its own) holds `policy.d/commands.yaml`, which denies every `list`
command, and a separate Atmos project in `platform/sandbox/` with its own `atmos.yaml` and no `policy.d/`. From
`platform/`, an engineer runs `atmos list stacks --chdir sandbox`. What happens?

- a) Denied with exit code 77, because Atmos walks up parent directories to the nearest `policy.d/`
- b) Denied with exit code 77, because the `policy.d/` at the top of the checkout always applies
- **c) It lists the sandbox stacks, because `sandbox/` with its own `atmos.yaml` is its own project root** <-
- d) It lists the sandbox stacks only when `--policy-dir=sandbox/policy.d` is added to override discovery

> **Explanation:** The default `policy.d/` is found next to the configuration Atmos selects, and a working directory
> with its own Atmos configuration is its own project root, so a parent's `policy.d/` does not apply to it. Atmos
> does not search parent directories for policies, and the Git-root fallback is used only when the working
> directory has no Atmos configuration. There is no `--policy-dir` flag; only `ATMOS_POLICY_DIR` overrides
> discovery.

---

### Question 7
<!-- objective: 1.1 fixture: q0007 -->

`atmos.yaml` defines `core-admin` and `live-deployer`. In the `live` stack, the `edge` component declares a new
identity, and the `cache` component declares none:

```yaml
components:
  terraform:
    edge:
      auth:
        identities:
          cdn-admin:
            kind: aws/assume-role
            via:
              identity: core-admin
            principal:
              assume_role: arn:aws:iam::666666666666:role/CdnAdmin
```

Which statement about this configuration is correct?

- a) It fails `atmos auth validate`, because new identities can only be declared in `atmos.yaml`
- **b) `edge` gets `cdn-admin` next to the global identities, while `cache` gets only the global ones** <-
- c) Both `edge` and `cache` get `cdn-admin`, because a component identity is shared across the stack
- d) `cdn-admin` is rejected, because a component identity must chain from a provider, not a global identity

> **Explanation:** A component can define a complete identity in its own `auth.identities`, and it exists only in
> that component's merged auth, so `cache` sees only the global identities. Only stack-level or component-type-level
> `auth` is merged into every component. A component identity may chain from a global identity with `via.identity`,
> and `atmos auth validate --stack live` accepts it.

---

### Question 8
<!-- objective: 4.1 -->

In the `prod` stack, the top-level `secrets.vars` declares `DB_PASSWORD` (`required: true`, initialized) and
`SLACK_WEBHOOK` (optional, not initialized). The `api` component declares `API_KEY` (`required: true`, not
initialized). A CI gate runs `atmos secret validate --stack=prod`. What is the result?

- a) Exit code 1, because the optional `SLACK_WEBHOOK` has no value in its backend
- b) Exit code 1, because `--stack` alone also checks the instance-scoped `API_KEY` of every component
- c) A prompt for the missing `API_KEY` value, after which the command exits with code 0
- **d) Exit code 0, because without `--component` only stack-scoped and global required secrets are checked** <-

> **Explanation:** `secret validate` checks only `required: true` declarations, and with `--stack` alone it checks
> the stack-scoped and global ones, so the initialized `DB_PASSWORD` passes. Instance-scoped secrets such as
> `API_KEY` are checked only when `--component` is given. Optional secrets never change the exit code, and prompting
> for values is what `atmos secret init` does.

---

### Question 9
<!-- objective: 4.2 -->

A component passes `vars.webhook_token: !secret WEBHOOK_TOKEN` to Terraform, which expects a string. After a
rotation, the new token is `12345678`, and Terraform now receives a number. What should the team change?

- **a) Use `!secret WEBHOOK_TOKEN | raw`, which returns the stored payload byte-for-byte** <-
- b) Keep bare `!secret`, because it always returns the stored value as a string
- c) Use `!secret WEBHOOK_TOKEN | raw`, which base64-encodes the payload so it stays a string
- d) Use `!secret WEBHOOK_TOKEN | path "."`, which converts the resolved value to a string

> **Explanation:** Bare `!secret` keeps the store's value contract, and some backends decode payloads that look like
> JSON, so a bare number becomes a number. `| raw` returns the original payload unchanged, which keeps it a string;
> it does not base64-encode anything. `| path` extracts a field from a structured secret and cannot be combined with
> `| raw`.

---

### Question 10
<!-- objective: 4.1 -->

A team moves its secrets to SOPS providers. Which THREE statements are correct? (Select THREE)

- **a) SOPS providers are declared under `secrets.providers`, not under `stores`** <-
- b) An inline `age_key.value` has the lowest precedence, below `SOPS_AGE_KEY_FILE`
- c) A `sops/age` provider uses its `identity` field to fetch the age private key from a cloud KMS
- **d) `atmos secret set` decrypts, changes and re-encrypts the file in-process, without a `sops` binary** <-
- **e) For `sops/aws-kms`, a provider `identity` wins over `--identity`, which wins over the component's identity** <-
- f) A provider in `atmos.yaml` overrides a stack-scoped provider that has the same name

> **Explanation:** SOPS is configured under `secrets.providers` in `atmos.yaml`, a stack or a component, and Atmos
> edits the encrypted file in-process with the SOPS Go SDK. For the cloud-KMS kinds the provider's own `identity`
> comes first, then `--identity` or `ATMOS_IDENTITY`, then the component's effective identity. An inline
> `age_key.value` has the highest precedence, `sops/age` uses local keys and ignores `identity`, and a stack- or
> component-scoped provider takes precedence over an `atmos.yaml` provider of the same name.

---

### Question 11
<!-- objective: 1.1 fixture: q0011 -->

In `atmos.yaml`, neither `core-admin` nor `live-deployer` is a default. The `live` stack has:

```yaml
components:
  terraform:
    gateway/defaults:
      metadata: { type: abstract, component: gateway }
      auth:
        identities:
          core-admin: { default: true }
    gateway:
      metadata: { inherits: [gateway/defaults] }
      auth:
        identities:
          live-deployer: { default: true }
    gateway-ro:
      metadata: { component: gateway, inherits: [gateway/defaults] }
```

Which identity is the default for `gateway` and for `gateway-ro`?

- a) `gateway` has two defaults and prompts at run time, and `gateway-ro` uses `core-admin`
- **b) `gateway` uses `live-deployer`, whose marker supersedes the inherited one, and `gateway-ro` uses `core-admin`** <-
- c) `gateway` uses `core-admin`, because the base component is merged last, and `gateway-ro` too
- d) `gateway` uses `live-deployer`, and `gateway-ro` has none, because `auth` is not inherited

> **Explanation:** Default markers follow component inheritance, and the more specific layer wins: the derived
> `gateway` marks `live-deployer`, so the inherited `core-admin` marker becomes `default: false` and exactly one
> default survives. `gateway-ro` has no marker of its own, so it keeps the base component's `core-admin` default.
> The base is not merged last, and `auth` is inherited through `metadata.inherits`.

---

### Question 12
<!-- objective: 6.1 -->

In a large account, `atmos aws security analyze --stack plat-prod` reports far fewer findings for that stack than
the Security Hub console shows for its resources. What explains this, and what is the fix?

- a) `--stack` becomes a Security Hub filter with a 500-finding limit per stack; add `--component` to split it
- **b) Atmos fetches up to `--max-findings` first and filters by stack after mapping; raise that limit** <-
- c) Unmapped findings are hidden only in Markdown; rerun with `--format json` to keep them under the filter
- d) `--stack` matches findings by the `Stack` tag only in the default region; add `--region` for the others

> **Explanation:** Security Hub has no concept of Atmos stacks, so Atmos fetches findings up to the `--max-findings`
> limit (500 by default), maps them to components, and only then filters by `--stack` and `--component`. Findings cut
> by the limit never reach the filter, so a higher `--max-findings` lets them through. Findings that cannot be mapped
> are dropped by a stack filter in every output format, and `--stack` is never sent to Security Hub as a filter.

---

### Question 13
<!-- objective: 3.1 -->

The `prod` stack sets `provision.backend.enabled: true`, an S3 backend with a nested `assume_role.role_arn` for the
state account, and the component identity `prod-deployer`. The bucket does not exist yet. What happens on the first
`atmos terraform plan vpc -s prod`?

- **a) Atmos authenticates `prod-deployer`, creates the bucket with it and the backend role, then runs `terraform init`** <-
- b) Atmos creates the bucket with the ambient AWS credentials, then authenticates `prod-deployer` for `terraform init`
- c) Atmos authenticates `prod-deployer` and creates the bucket with the role from `providers.aws.assume_role`
- d) `terraform init` creates the bucket from the backend settings, and Atmos then applies its security defaults

> **Explanation:** The automatic flow runs Atmos Auth first, then the backend provisioner, then `terraform init` and
> the command. The provisioner uses the authenticated identity as its base credentials and then assumes the backend's
> own role. Provider roles are never used for the backend, and Atmos, not `terraform init`, creates the bucket.

---

### Question 14
<!-- objective: 4.3 -->

A CI job ran `atmos store set release-meta region eu-west-1 --stack=prod`. Later,
`atmos store get release-meta region --stack=prod --component=api` reports that the key is not found. Why?

- a) `--stack` requires `--component`, so the `set` command silently wrote a store-global value
- b) A stack-scoped value can be read only by the identity that wrote it, so `get` needs `--identity`
- **c) The key is built from the flags given, so `get` must use only `--stack`, like the `set`** <-
- d) `set` rejects keys written without `--component`, so the value was never stored

> **Explanation:** `--stack` and `--component` are optional and independent, and Atmos builds the key from whichever
> of them are given. A value written with only `--stack` is read back with only `--stack`, so adding `--component`
> looks up a different key. Neither flag requires the other, and values without a component or with no flags at all
> are valid.

---

### Question 15
<!-- objective: 2.1 fixture: q0015 -->

The base `atmos.yaml` sets `profiles.default: dev`. `profiles/dev/auth.yaml` adds the identity `dev-reader`, and
`profiles/ci/atmos.yaml` changes terminal settings. A pipeline runs with `ATMOS_PROFILE=ci` and no `--profile` flag.
Which profile is active, and is `dev-reader` defined?

- a) `dev` is loaded first and `ci` on top of it, so `dev-reader` is defined
- b) Only `dev`, because `profiles.default` takes precedence over `ATMOS_PROFILE`, so `dev-reader` is defined
- **c) Only `ci`, so `dev-reader` is not defined** <-
- d) Only `ci`, but `dev-reader` is still defined because default-profile identities always load

> **Explanation:** The active profile comes from one source: the `--profile` flag, then `ATMOS_PROFILE`, then
> `profiles.default`. An explicit selection replaces the default instead of stacking on it, so the `dev` profile and
> its `dev-reader` identity are not loaded. The configured default applies only when neither the flag nor the
> environment variable selects a profile.

---

### Question 16
<!-- objective: 6.1 -->

A team adds `aws.security.region: us-east-1` to `atmos.yaml` but no `enabled` key and no `ai` section, then runs
`atmos aws security analyze --stack prod`. What happens?

- a) It runs with default settings, because every `aws.security` key is optional
- b) It fetches the findings, warns that AI is unavailable and continues without AI analysis
- **c) It stops before authenticating, with an error that AWS security is not enabled** <-
- d) It fails, because the analysis requires an AI provider under `ai.providers`

> **Explanation:** Both AWS security commands require `aws.security.enabled: true`, which defaults to `false`, and
> they fail before authenticating with exit code 2 and a hint to add the key. Analysis works without any AI provider;
> AI is used only with `--ai`, which itself needs `ai.enabled: true`. The warning about continuing without AI applies
> only when `--ai` is given and the analyzer cannot be created.

---

### Question 17
<!-- objective: 1.2 -->

A CI runner on EC2 has an instance profile. The team wants an `aws/assume-role` identity `deployer` that chains
with `via.identity` from the credentials the runner already has. Which base identity should `deployer` chain from?

- a) An identity of `kind: ambient`, because it resolves credentials through the AWS SDK default chain
- b) An identity of `kind: ambient` with `via.provider` set to the runner's instance profile
- c) An identity of `kind: ambient`, which is a short alias of `aws/ambient` kept for brevity
- **d) An identity of `kind: aws/ambient`** <-

> **Explanation:** `aws/ambient` resolves real AWS credentials through the SDK default chain, so an
> `aws/assume-role` identity can chain from it. The generic `ambient` kind is a cloud-agnostic passthrough: it
> returns no credentials and leaves the environment untouched, so it cannot be the base of a role chain. The two are
> different kinds, and an `ambient` identity must not define `via`.

---

### Question 18
<!-- objective: 3.1 -->

`provision.backend.enabled: true` is set, and the state bucket already exists in a shared account. The component
identity lacks `s3:ListBucket`, so the existence check (HeadBucket) returns access denied. What does the automatic
provisioning hook do during `atmos terraform plan`?

- **a) It logs the failed check at debug level and leaves the problem for `terraform init` to report** <-
- b) It treats the failed check as a missing bucket and calls CreateBucket with the component identity
- c) It fails the command before `terraform init` with the access-denied error from the existence check
- d) It re-applies encryption, versioning and tags to the bucket, as it does on every run

> **Explanation:** The hook checks whether the backend exists before creating it. When the check itself fails, it
> logs at debug level and defers to `terraform init`, which reports the real problem; it never tries to create the
> bucket on a failed check. When the bucket does exist, the hook skips it silently instead of reconfiguring it.

---

### Question 19
<!-- objective: 4.4 fixture: q0019 -->

The `params` store is an `aws/ssm` store. In the `staging` stack, the `workers` component sets:

```yaml
vars:
  subnet_ids: !store params {{ printf "core-%s" .vars.stage }} network subnet_ids
```

What does `atmos describe component workers -s staging --skip=store --format json` show for `vars.subnet_ids`?

- a) `!store params {{ printf "core-%s" .vars.stage }} network subnet_ids`, because templates are not rendered
- b) An error, because Go templates are not allowed inside YAML function arguments
- c) No `subnet_ids` key, because `--skip=store` removes the keys whose values call `!store`
- **d) `!store params core-staging network subnet_ids`** <-

> **Explanation:** Atmos renders Go templates in stack values before it runs YAML functions, so the `printf` call
> becomes the stack name `core-staging`. `--skip=store` skips only the store read and shows the already rendered
> expression. Templates are documented inside `!store` arguments, and skipping a function keeps its key.

---

### Question 20
<!-- objective: 6.2 fixture: q0020 -->

An auditor wants the CIS AWS Foundations report limited to controls `CIS.1.4`, `CIS.1.10` and `CIS.3.1`. Which
command produces it?

- **a) `atmos aws compliance report --framework cis-aws --controls CIS.1.4,CIS.1.10,CIS.3.1`** <-
- b) `atmos aws compliance report --framework cis-aws --control CIS.1.4 --control CIS.1.10 --control CIS.3.1`
- c) `atmos aws security analyze --framework cis-aws --controls CIS.1.4,CIS.1.10,CIS.3.1`
- d) `atmos aws compliance report --framework CIS.1.4,CIS.1.10,CIS.3.1`

> **Explanation:** `atmos aws compliance report` takes one comma-separated `--controls` string and narrows the report
> for the selected framework to those controls, so `--controls` combines with `--framework`. There is no repeated
> `--control` flag, `--controls` is not a flag of `aws security analyze`, and `--framework` takes a framework name,
> not control IDs.

---

### Question 21
<!-- objective: 2.1 -->

The base `atmos.yaml` sets `profiles.default: dev`. The identity `prod-deployer` is defined only in the `ci`
profile. A non-interactive CI job runs `atmos terraform plan app -s prod --identity prod-deployer` without
`--profile` and without `ATMOS_PROFILE`. What happens?

- a) Atmos re-runs itself with `--profile ci`, because only one profile defines the identity
- b) It fails with `identity not found` and no hints, because `profiles.default` counts as an explicit choice
- c) It prompts to switch to the `ci` profile and waits for an answer
- **d) It fails with `identity not found`, with hints that name `ci` and the `--profile` flag** <-

> **Explanation:** When `--identity` names an identity that another profile defines, a non-interactive run fails
> and the error is enriched with hints naming the profile and the exact `--profile` flag. Only an interactive
> terminal prompts and re-runs with the picked profile. The suggestion is suppressed by an explicit `--profile` or
> `ATMOS_PROFILE`, but a configured `profiles.default` counts as implicit, so it still fires.

---

### Question 22
<!-- objective: 5.2 -->

A `component.command` rule matched to production instances must deny, with exit code 77, both
`atmos terraform destroy vpc -s prod` and `atmos terraform apply vpc -s prod -destroy -auto-approve`, while other
commands on those instances keep running. Which `rule` does this?

- a) `rule: input.command == 'destroy'`
- **b) `rule: input.destroy == true`** <-
- c) `rule: "'-destroy' in input.args"`
- d) `rule: input.command_path == ['terraform', 'destroy']`

> **Explanation:** `command` and `component.command` inputs carry `destroy`, a boolean Atmos derives from the
> arguments: it is true for `terraform destroy` and for Terraform commands such as `apply` that receive a truthy
> `-destroy` flag. Matching the command name or path misses `apply -destroy`. Argument and flag values are not exposed
> to rules, so `input.args` is a missing field, and that evaluation error blocks every command with exit code 1.

---

### Question 23
<!-- objective: 1.4 -->

A security reviewer runs `atmos auth list --format json`. Which TWO statements about its output are correct?
(Select TWO)

- a) A provider's `region` is shown as `[redacted]`, because it reveals the infrastructure layout
- **b) A provider's `spec.client_secret` is shown as `[redacted]`** <-
- c) A boolean such as `webflow_enabled: false` is shown as the string `[redacted]`
- **d) An identity `spec` value `AKIAIOSFODNN7EXAMPLE` under the key `bootstrap_id` is shown as `[redacted]`** <-
- e) Only the `tree` format redacts, while JSON keeps raw values for scripts

> **Explanation:** In the JSON and YAML formats, values under keys whose names contain fragments such as `secret`,
> `password` or `token` are replaced with `[redacted]`, and so is any string shaped like an AWS access key ID, under
> any key. Non-secret configuration such as `region` is shown as is, booleans and numbers keep their type, and the
> structured formats redact just like the tree format.

---

### Question 24
<!-- objective: 1.3 fixture: q0024 -->

`atmos auth validate` fails with `identity "sub-qa" validation failed: invalid identity config: via.provider is
required` for this configuration:

```yaml
identities:
  sub-dev:
    kind: azure/subscription
    via: { provider: entra }
    principal: { subscription_id: "bbbbbbbb-1111-2222-3333-444444444444" }
  sub-qa:
    kind: azure/subscription
    via: { identity: sub-dev }
    principal: { subscription_id: "cccccccc-1111-2222-3333-444444444444" }
```

Which statement is correct?

- a) Azure identities cannot chain at all, so an `azure/pim-role` must also set `via.provider`
- **b) `azure/subscription` authenticates through `via.provider`; the Azure kind that chains with `via.identity` is `azure/pim-role`** <-
- c) Adding `via.provider: entra` while keeping `via.identity: sub-dev` lets `sub-qa` chain from `sub-dev`
- d) A chained `azure/subscription` identity must repeat the tenant as `principal.tenant_id`

> **Explanation:** An `azure/subscription` identity must name an Azure provider in `via.provider`. To elevate on top
> of an existing Azure identity, an `azure/pim-role` identity chains with `via.identity` and validates. `via.provider`
> and `via.identity` are mutually exclusive, so setting both fails too, and the error is about `via`, not the tenant.

---

### Question 25
<!-- objective: 2.2 -->

`~/.aws/config` contains:

```ini
[profile billing-ops]
credential_process = atmos --chdir=/srv/infra --profile=finance aws credential-process --identity=billing/admin
```

Which statement about the two profile names is correct?

- a) Atmos's `--profile` must equal the AWS profile name, so it must be `--profile=billing-ops`
- b) Atmos reads `AWS_PROFILE=billing-ops` to choose its configuration profile and ignores `--profile=finance`
- c) `--profile=finance` names the identity to serve, so `--identity=billing/admin` is redundant
- **d) `finance` is the Atmos configuration profile that defines the identity; `billing-ops` is the AWS profile** <-

> **Explanation:** Atmos's `--profile` selects the Atmos configuration profile (the same as `ATMOS_PROFILE`), which is
> needed when the identity is defined in a profile. `aws --profile=billing-ops` selects the `[profile billing-ops]`
> section of `~/.aws/config`, and the two names are unrelated. Atmos does not use `AWS_PROFILE` to pick its
> configuration, and the identity is selected with `--identity`.

---

### Question 26
<!-- objective: 3.2 -->

A `gcs` backend sets `impersonate_service_account: tf-reader@shared-state.iam.gserviceaccount.com`. Another
component reads its outputs with `!terraform.state`. Which credentials does that read use?

- **a) The base credentials, which therefore need read access to the state bucket themselves** <-
- b) The `tf-reader` service account, impersonated the same way Terraform's GCS backend does it
- c) None, because the read fails when `impersonate_service_account` is set on the backend
- d) The impersonation target configured for the Google provider in the component's `providers`

> **Explanation:** `!terraform.state` parses `impersonate_service_account` for GCS but does not implement it, so the
> read uses the base credentials, such as the Atmos identity or Application Default Credentials. Those credentials
> need read access to the state bucket. The setting is ignored rather than rejected, and provider configuration is
> not used for state reads.

---

### Question 27
<!-- objective: 1.3 fixture: q0027 -->

`atmos auth validate` fails with `invalid service_account_email format` for this identity:

```yaml
analytics-deployer:
  kind: gcp/service-account
  via:
    provider: gcloud        # kind: gcp/adc
  principal:
    service_account_email: deployer@analytics.example.org
```

Which change fixes it?

- a) Add `principal.project_id: analytics`, which is required when the email uses a custom domain
- **b) Use the account's `@<project>.iam.gserviceaccount.com` email; `project_id` can then be omitted** <-
- c) Grant the ADC user `roles/iam.serviceAccountUser` so it can impersonate any email address
- d) Switch the provider to `gcp/workload-identity-federation`, which accepts Workspace user emails

> **Explanation:** A `gcp/service-account` identity impersonates a service account through the IAM Credentials API,
> and validation requires an email ending in `.iam.gserviceaccount.com`; the project is then taken from the email
> when `project_id` is omitted. Adding `project_id` does not make another domain valid, and the provider kind does not
> change the email check. Minting tokens needs `roles/iam.serviceAccountTokenCreator` on the target account.

---

### Question 28
<!-- objective: 5.3 -->

A `terraform.plan` rule denies S3 buckets without a `team` tag:
`input.resource_changes.exists(r, r.type == 'aws_s3_bucket' && !('team' in r.change.after.tags))`.
Which statement about the rule's input is correct?

- a) Values that Terraform marks as sensitive are redacted before the rule sees the JSON
- b) An empty plan always contains `resource_changes: []`, so the expression needs no guard
- c) A tag value that is unknown until apply passes the rule, because `after` holds a placeholder
- **d) `resource_changes` can be absent for an empty plan, and the missing field blocks the command unless guarded** <-

> **Explanation:** The input is the native JSON that `terraform show -json` returns for the saved plan, and optional
> fields such as `resource_changes` can be absent. A missing-field error blocks the command, so guard it with
> `has(...)` when absence is acceptable. Sensitive markers do not redact values from that JSON, and values unknown
> until apply appear in `change.after_unknown`, so they are not proof of compliance.

---

### Question 29
<!-- objective: 2.3 -->

The integration `dev-ecr` has `auto_provision: true`, but the `dev-admin` identity lacks
`ecr:GetAuthorizationToken`. A developer runs `atmos auth login --identity dev-admin`, and later a script runs
`atmos aws ecr login dev-ecr`. What happens?

- a) Both commands fail, because any integration failure aborts authentication
- b) `auth login` fails, while `aws ecr login dev-ecr` only warns, because explicit runs are best-effort
- **c) `auth login` succeeds and logs the ECR failure, while `aws ecr login dev-ecr` exits with an error** <-
- d) Both succeed, and the failed integration is retried on the next Atmos command

> **Explanation:** Integrations that auto-provision during `atmos auth login` are non-fatal: a failed ECR login is
> logged and the identity login still succeeds. Running a named integration explicitly is fatal and returns the error.
> Nothing retries the integration automatically; rerun the login or the explicit command after fixing permissions.

---

### Question 30
<!-- objective: 5.4 fixture: q0030 -->

A host should allow only listing commands. The policy uses JSON Schema:

```yaml
listing-only:
  on: command
  engine: jsonschema
  schema:
    path: schemas/listing.schema.json
  action: deny
```

```json
{ "type": "object",
  "properties": { "command": { "enum": ["list stacks", "list components"] } } }
```

Which commands does it deny?

- **a) `atmos describe component portal -s dev` is denied, while both `list` commands still run** <-
- b) Both `list` commands are denied, because the action runs when the input matches the schema
- c) Nothing, because a JSON Schema rule also needs a `rule:` expression to select its action
- d) Every command, because a rule without `rule:` acts as a constant `true` predicate

> **Explanation:** With `engine: jsonschema`, the configured action is selected when the input fails the schema, and
> a valid document is not applicable, the opposite of CEL and Starlark, where a true predicate selects it. The two
> listing commands satisfy the `enum`, so they run, and `describe component` fails it and is denied with exit code 77.
> JSON Schema rules use `schema.path` instead of a `rule:` expression.

---

### Question 31
<!-- objective: 1.3 fixture: q0031 -->

`atmos.yaml` has an `atmos/pro` provider `pro` with no `spec`, and two identities:

```yaml
pro-api:
  kind: atmos/pro
  via: { provider: pro }
pro-uploader:
  kind: atmos/pro
  via: { identity: pro-api }
```

`atmos auth validate` fails. Which statement is correct?

- **a) An `atmos/pro` identity must use `via.provider`, and the provider may omit `spec.workspace_id`** <-
- b) The provider fails first, because `spec.workspace_id` is required at validation time
- c) `pro-uploader` is valid, because `atmos/pro` identities chain like `aws/assume-role` identities
- d) The provider yields AWS credentials, so `pro-uploader` must be an `aws/assume-role` identity

> **Explanation:** The `atmos/pro` identity is a passthrough over the `atmos/pro` provider and must define
> `via.provider`, so `pro-uploader` fails validation. The provider validates without `spec.workspace_id`, because the
> workspace ID can come from `ATMOS_PRO_WORKSPACE_ID` at login. The provider authenticates the CLI to Atmos Pro, not to
> a cloud.

---

### Question 32
<!-- objective: 5.4 -->

A pre-merge CI job runs `atmos policy check`. The bundle has `command` rules, `terraform.plan` rules and one
`on: file` rule whose `files.include` is `stack/**/*.yaml`, a typo for `stacks/`. What is the result?

- a) It passes, after evaluating the `command` and `terraform.plan` rules against sample inputs
- b) It passes, because a file rule that matches no documents is skipped
- **c) It fails, because a file rule that matches no documents is an error** <-
- d) It reports findings from the merged stacks, because file checks render templates first

> **Explanation:** `policy check` validates the whole bundle and then evaluates only `on: file` rules against the
> files their globs select. A file rule matching no documents is an error, so glob typos are visible. Other input
> kinds are compiled but not evaluated, and files are checked as written, without stack merging or template
> rendering.

---

### Question 33
<!-- objective: 1.4 -->

Inside an `atmos auth shell` for `dev-admin`, which exports `ATMOS_IDENTITY=dev-admin`, a user in an interactive
terminal runs `atmos auth login --tags billing`. Two identities are tagged `billing`: `billing-ro` and `billing-rw`.
What happens?

- a) It logs in to `dev-admin`, because `ATMOS_IDENTITY` takes precedence over `--tags`
- b) It logs in to `billing-ro` and then `billing-rw`, because every match is authenticated
- **c) It shows a picker limited to `billing-ro` and `billing-rw`** <-
- d) It fails with an error that lists the available tags, because more than one identity matches

> **Explanation:** `auth login` selects the identity from an explicit `--identity`, then `--tags`, then
> `ATMOS_IDENTITY`, then the default, so `--tags` still selects by tag inside an auth shell. Several matches show a
> picker restricted to the matches, and one match logs in directly. Only no match is an error listing the available
> tags.

---

### Question 34
<!-- objective: 5.5 fixture: q0034 -->

The `payments` component in the `qa` stack has no `settings.validation`. The schema `payments/team.json` (under
`schemas.jsonschema.base_path`) requires `settings.team`, which `payments` does not set. What does this command do?

```shell
atmos validate component payments -s qa --schema-path payments/team.json
```

- a) Exits 1 with `missing properties: 'team'`, because `--schema-type` defaults to `jsonschema`
- **b) Exits 0 without running the schema, because ad hoc checks need `--schema-type` given as well** <-
- c) Exits 1, because `validate component` fails for a component with no validation configured
- d) Exits 1 with an error that `--schema-type` is required whenever `--schema-path` is given

> **Explanation:** `validate component` runs an ad hoc check only when both `--schema-path` and `--schema-type` are
> given. With only one of them it falls back to the component's `settings.validation` entries, and `payments` has
> none, so it reports success. Adding `--schema-type jsonschema` runs the schema and fails on the missing `team`.

---

### Question 35
<!-- objective: 1.4 -->

An engineer runs `atmos auth logout --provider corp-sso` without `--keychain`. Several identities use `corp-sso`,
and the default file base path is in use. What does Atmos remove?

- a) Only the provider's own keyring entry, while the identities that use it stay logged in
- **b) The sessions of every identity using `corp-sso` and the provider's whole directory, while keychain entries stay** <-
- c) The keychain entries of the provider and its identities, while the AWS config files are kept
- d) Each identity's profile from the shared files, while the provider directory itself is kept

> **Explanation:** Provider logout logs out every identity that uses the provider and deletes the entire provider
> directory, such as `~/.config/atmos/aws/corp-sso/`. Keychain credentials are preserved unless `--keychain` is added.
> Removing only one profile from the shared files is what an identity logout does.

---

### Question 36
<!-- objective: 1.5 -->

Which command runs `kubectl get pods -h` with the credentials of the `ops` identity?

- a) `atmos auth exec kubectl -- get pods -h --identity=ops`
- b) `atmos auth exec -- kubectl get pods -h --identity=ops`
- c) `atmos auth exec --identity=ops kubectl get pods -h`
- **d) `atmos auth exec --identity=ops -- kubectl get pods -h`** <-

> **Explanation:** Atmos flags such as `--identity` go before `--`, and everything after `--` is passed to the
> command unchanged, including `-h`. Positional arguments before `--` are rejected rather than silently dropped, and
> without `--` the command is rejected too. An `--identity` placed after `--` belongs to `kubectl`.

---

### Question 37
<!-- objective: 5.5 fixture: q0037 -->

The policy `cdn/apply.rego` should block applying the CDN without its WAF:

```rego
package atmos

errors[message] {
  count(input.cli_args) >= 2
  input.cli_args[0] == "terraform"
  input.cli_args[1] == "apply"
  input.vars.waf_enabled == false
  message := "the CDN cannot be applied without the WAF"
}
```

`cdn` in `prod` sets `waf_enabled: false`, but
`atmos validate component cdn -s prod --schema-path cdn/apply.rego --schema-type opa` passes. Why?

- **a) During `validate component`, `cli_args` is null, so the rule can fire only on a real `terraform apply`** <-
- b) `validate component` simulates `terraform plan`, so `cli_args[1]` is `plan` and the rule does not match
- c) `cli_args` starts with `atmos`, so every index in the rule is off by one and never matches
- d) OPA policies receive only `cli_args` and `process_env`, so `input.vars` is always undefined

> **Explanation:** `validate component` runs no Terraform command, so the OPA input's `cli_args` is null and the
> rule's conditions cannot hold. The same policy configured in `settings.validation` runs before Terraform with the
> real arguments, such as `["terraform", "apply"]`, without an `atmos` prefix. The input also carries the
> component's `vars` and other describe fields.

---

### Question 38
<!-- objective: 3.2 -->

Security policy says that a laptop run of `atmos describe stacks` for `dev` must never read Terraform state from
another account. `dev` contains `!terraform.state` references to other stacks. Which command meets the policy?

- a) `atmos describe stacks --stack dev`
- b) `atmos describe stacks --stack dev --skip=terraform.output`
- c) `atmos describe stacks --stack dev --error-mode=strict`
- **d) `atmos describe stacks --stack dev --skip=terraform.state`** <-

> **Explanation:** `--stack` reduces how many components are evaluated, but a `!terraform.state` in the selected stack
> that references another stack still reads that state. Skipping `terraform.state`, or `--process-functions=false`,
> avoids the reads. Skipping `!terraform.output` leaves state reads in place, and the strict error mode only changes
> how failed reads are reported.

---

### Question 39
<!-- objective: 1.5 -->

The `azure/pim-role` identity `prod-owner` sets `principal.justification: Scheduled maintenance`, and the CI job
exports `ATMOS_AUTH_JUSTIFICATION=CHG-4821`. The role is not active. Which justification is filed for this run?

```shell
atmos auth exec --identity prod-owner --justification "INC-77 hotfix" -- az group list
```

- **a) `INC-77 hotfix`, from the flag** <-
- b) `CHG-4821`, because the environment variable takes precedence over the flag
- c) `Scheduled maintenance`, because the identity configuration takes precedence over runtime input
- d) None, because in CI Atmos files the activation with an empty justification

> **Explanation:** The justification is resolved from the `--justification` flag, then `ATMOS_AUTH_JUSTIFICATION`,
> then the identity's `principal.justification`, then an interactive prompt. The per-invocation flag wins. In a
> non-interactive context with none of them, the command fails fast instead of filing an empty justification.

---

### Question 40
<!-- objective: 6.4 -->

A repository's `artifacts.verification` lists `trusted_identities` and `trusted_keys`. Which TWO statements are
correct? (Select TWO)

- a) When no signature exists, a matching `content_digest` counts as verification
- b) `inspect` downloads the payload so it can recompute and check the signatures
- **c) A signature made with a `trusted_keys` public key never satisfies a `trusted_identities` requirement** <-
- d) Repackaging an Atmos package from `tgz` to `zip` invalidates its signature, because the OCI manifest is signed
- **e) `pull` verifies before writing anything when policy requires a signature, and `--force` never skips it** <-

> **Explanation:** A public-key signature never satisfies an identity requirement, and pulling or copying verifies
> before anything is written when policy requires a signature or supplies trust; `--force` does not bypass it. A
> checksum or content digest is never a signature, and `inspect` reads only the Record and storage descriptors.
> Atmos packages are signed at the portable Record, so the evidence survives a change of physical representation.

---

### Question 41
<!-- objective: 1.6 -->

An engineer must troubleshoot SSO token refreshes without making every Atmos command verbose. What should they
configure?

- a) `logs.level: Debug`, because auth messages are only emitted at the main log level
- b) `auth.logs.level: Debug`, which replaces `logs.level` for the whole command run
- **c) `auth.logs.level: Debug` while keeping `logs.level: Info`** <-
- d) `auth.logs.level: Debug`, and rotate tokens afterwards, because Debug auth logs include credential values

> **Explanation:** `auth.logs.level` is a separate setting that raises verbosity only for auth operations, such as
> provider initialization, token refresh and credential resolution, and the main level is restored afterwards. It
> does not replace `logs.level` for the rest of the command. Debug auth output describes API calls without secrets.

---

### Question 42
<!-- objective: 1.6 -->

Which TWO statements about the Atmos Auth keyring are correct? (Select TWO)

- **a) `ATMOS_KEYRING_TYPE` overrides `auth.keyring.type` from `atmos.yaml`** <-
- b) An unknown `type` such as `vault` makes configuration loading fail
- c) The `memory` keyring keeps credentials until `atmos auth logout` removes them
- **d) Without a usable system keyring, Atmos continues with credentials from files and the environment** <-
- e) When the `file` keyring cannot be opened, Atmos falls back to the `memory` keyring

> **Explanation:** The keyring type comes from `ATMOS_KEYRING_TYPE`, then `auth.keyring.type`, then `system`. When
> the system keyring is unavailable, as in a container without D-Bus, Atmos uses a no-op store and continues. An
> unknown type logs a warning and uses the system keyring, the memory keyring loses credentials when the process
> exits, and a failed file keyring falls back to the system keyring, then the no-op store.

---

### Question 43
<!-- objective: 5.1 fixture: q0043 -->

A policy author wants to attach rules to instances labeled `tier: data` with `match.labels`. For which THREE input
kinds is `match` accepted? (Select THREE)

- a) `on: command`
- **b) `on: component.command`** <-
- c) `on: function`
- **d) `on: operation`** <-
- e) `on: atmos.affected`
- **f) `on: terraform.plan`** <-

> **Explanation:** `match` is accepted only on input kinds that carry an instance: `component.command`, `operation`
> and `terraform.plan`. On `command`, `function` or `atmos.affected` it makes the whole bundle invalid, so every
> command fails with `this input has no instance selector`. Use `component.command` for instance admission, and
> inspect the before and after inventory in the expression of an affected rule.

---

### Question 44
<!-- objective: 4.4 -->

The store `kms-params` holds the key `config` for the `kms` component in `prod` as a JSON object with `arn` and
`alias` fields. Which expression returns only the ARN?

- a) `!store kms-params prod kms config .arn`
- **b) `!store kms-params prod kms config | query .arn`** <-
- c) `!store kms-params prod kms config | path .arn`
- d) `!store kms-params prod kms config.arn`

> **Explanation:** `!store` takes three or four positional arguments, and a yq expression is appended with
> `| query`. A fifth positional argument is rejected, `| path` is a `!secret` option rather than a `!store` option,
> and a dotted key looks up a different key name instead of a field.

---

### Question 45
<!-- objective: 5.5 -->

An OPA entry in `settings.validation` sets `timeout: 5`. A teammate runs
`atmos validate component vpc -s prod --timeout 30`, and validation still fails with a timeout error. Which
statement is correct?

- **a) The flag overrides the entry's `timeout`; check the Rego, such as an unescaped backslash in `re_match`** <-
- b) The entry's `timeout: 5` wins over the flag, so the run still stops after five seconds
- c) Without either value OPA runs without a limit, so remove both timeouts to let it finish
- d) The timeout is reported as an ordinary policy violation, so one of the `errors` rules fired

> **Explanation:** `--timeout` overrides the `timeout` of every `settings.validation` entry, which in turn overrides
> the 20-second default. A timeout error comes with a hint to check the Rego syntax and the escaping in `re_match`,
> where a regex backslash must itself be escaped. It is a timeout error, not a policy violation.

---

### Question 46
<!-- objective: 4.5 fixture: q0046 -->

`atmos.yaml` configures masking, and the component `runner` in `ci` sets `deploy_key: "key xk29"` and
`vault_pin: "pin 4471"`:

```yaml
settings:
  terminal:
    mask:
      replacement: "[HIDDEN]"
      patterns:
        - 'key\s+[a-z0-9]+'
        - 'pin[ \t]+[0-9]+'
```

What does `atmos describe component runner -s ci --format json` show?

- a) Nothing, because Atmos stops at startup with an invalid mask pattern error
- b) Both values as `[HIDDEN]`, because `\s` matches only spaces and tabs in mask patterns
- c) Both values in clear text, because one invalid pattern disables all custom patterns
- **d) `deploy_key` in clear text with a warning about a skipped pattern, and `vault_pin` as `[HIDDEN]`** <-

> **Explanation:** A pattern that can match a carriage return or newline must have a finite maximum match length.
> `\s+` can match newlines without a bound, so Atmos skips that pattern with a warning and the command continues,
> while the single-line `[ \t]+` pattern still masks. Use `[ \t]` or `[^\r\n]`, or register known multiline secrets
> as `literals`.

---

### Question 47
<!-- objective: 5.6 fixture: q0047 -->

A project has an `.editorconfig` and no `.github/workflows` directory. One stack manifest sets a component's `vars`
to a list instead of a map. What does `atmos validate` (with no subcommand) report?

- a) A failed stack check and exit code 1, without running the EditorConfig and CI checks
- **b) `schema: passed`, `stacks: failed`, `editorconfig: passed`, `ci: skipped`, and exit code 1** <-
- c) `schema: passed`, `stacks: failed`, `editorconfig: passed`, `ci: failed`, and exit code 1
- d) `schema: passed`, `stacks: failed`, `editorconfig: passed`, `ci: skipped`, `components: failed`

> **Explanation:** The aggregate command runs configuration and schema validation, stack validation, EditorConfig
> validation and GitHub Actions workflow validation in that order, runs every applicable check after a failure, prints
> a summary and exits non-zero if any check failed. The CI check is skipped, not failed, when there are no workflow
> files. Component JSON Schema and OPA validation is not part of it.

---

### Question 48
<!-- objective: 6.3 -->

A release pipeline runs this command, and one provider lock has only `h1:` hashes, without an archive SHA-256
checksum:

```shell
atmos sbom generate --mode ntia --subject-name infra-live --subject-version 4.2.0 \
  --subject-supplier "Acme Corp" --output infra-live.sbom.json
```

What is the result?

- a) The document is written, and the missing checksum is listed as a coverage diagnostic
- b) The document is written once `--scope dependencies` is added to skip provider evidence
- **c) The command fails without emitting a document** <-
- d) The document is written, and that provider is marked unverified in its component entry

> **Explanation:** NTIA mode refuses to emit a document when the Terraform-scope evidence is incomplete, including a
> provider lock without an archive SHA-256 checksum, so it never writes a partial or annotated document. Coverage
> diagnostics belong to the default `provenance` mode.
> NTIA mode works only with the `terraform` scope and requires `--subject-name`, `--subject-version` and
> `--subject-supplier` together.

---

### Question 49
<!-- objective: 3.3 fixture: q0049 -->

The `live` stack sets an S3 backend with `assume_role.role_arn` `arn:aws:iam::100000000001:role/state-rw` and
`terraform.providers.aws` with `region: eu-west-1` and the role `arn:aws:iam::100000000002:role/deployer`. The
`mail` component sets only:

```yaml
providers:
  aws:
    assume_role:
      role_arn: arn:aws:iam::100000000003:role/mail-admin
```

Which configuration does `mail` get?

- a) Provider role `mail-admin` and backend role `mail-admin`, because state is reached with the provider role
- b) Provider role `deployer`, because a stack-level provider role cannot be overridden by one component
- **c) Provider role `mail-admin`, while the backend keeps the stack's `state-rw` role** <-
- d) A validation error, because the backend role must match the provider role of each component

> **Explanation:** The component's `providers.aws.assume_role` overrides the stack's provider role for `mail` only,
> and it configures the provider, not the backend. The backend keeps its own `assume_role` for state access, so `mail`
> still reaches state with `state-rw`. The two roles are independent and usually differ, so nothing requires them to
> match.

---

### Question 50
<!-- objective: 2.3 -->

A GKE integration writes a kubeconfig entry for the `gke-deployer` identity. Which statement describes how
`kubectl` gets credentials?

- a) The access token is written into the kubeconfig user entry and replaced when it expires
- **b) The entry runs `atmos gcp gke token`, which keeps the token out of the kubeconfig and skips provisioning** <-
- c) The entry runs the Google Cloud CLI credential helper, so `gcloud` must be installed on each workstation
- d) Each `atmos gcp gke token` call re-runs every linked integration to refresh the kubeconfig first

> **Explanation:** The kubeconfig holds only the endpoint, the cluster CA, the context and an exec entry that runs
> `atmos gcp gke token`, which returns an ExecCredential and never persists the token in the kubeconfig. That command
> suppresses integration auto-provisioning, so a kubectl call cannot rewrite the kubeconfig. The exec command is
> Atmos, not `gcloud`.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | d | 2 | c | 3 | b,d |
| 4 | b,e | 5 | a | 6 | c |
| 7 | b | 8 | d | 9 | a |
| 10 | a,d,e | 11 | b | 12 | b |
| 13 | a | 14 | c | 15 | c |
| 16 | c | 17 | d | 18 | a |
| 19 | d | 20 | a | 21 | d |
| 22 | b | 23 | b,d | 24 | b |
| 25 | d | 26 | a | 27 | b |
| 28 | d | 29 | c | 30 | a |
| 31 | a | 32 | c | 33 | c |
| 34 | b | 35 | b | 36 | d |
| 37 | a | 38 | d | 39 | a |
| 40 | c,e | 41 | c | 42 | a,d |
| 43 | b,d,f | 44 | b | 45 | a |
| 46 | d | 47 | b | 48 | c |
| 49 | c | 50 | b |  |  |
