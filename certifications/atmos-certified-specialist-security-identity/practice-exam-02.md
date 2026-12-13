# Atmos Certified Specialist - Security & Identity (ACS-SEC-001) - Practice Exam 2 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.1 fixture: q0051 -->

A project keeps its policies in `policy.d/` next to `atmos.yaml` (`base_path: "./"`), and its stack manifests in
`stacks/`. The prod stack reads `!include ./catalog/owner.yaml`. The team adds this file:

```yaml
# policy.d/includes.yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: includes
spec:
  policies:
    stay-in-stacks:
      on: source
      allowed_roots: [stacks]
      action: deny
      rule: >-
        input.operation == 'include' &&
        input.scheme == 'file' && !input.within_allowed_roots
```

What happens when they run `atmos describe component web -s prod`?

- a) The include is allowed, because relative roots resolve from `base_path`, where `stacks/` exists
- b) The include is denied, because the root resolves from the importing manifest to `stacks/stacks`
- **c) The command fails while loading the policy, because the root resolves to a missing `policy.d/stacks`** <-
- d) The include is denied with exit code 77, because a root that does not exist never contains a path

> **Explanation:** Relative `allowed_roots` are anchored to the policy file's directory, and every root must be an
> existing directory, so `[stacks]` points to `policy.d/stacks` and every command fails with "allowed root must
> exist". Roots do not resolve from `base_path` or from the manifest that performs the include, and a missing root
> is a configuration error rather than a root that silently never matches. Writing `[../stacks]` confines the
> includes to `stacks/` as intended.

---

### Question 2
<!-- objective: 1.1 fixture: q0052 -->

A platform team adds this provider and identity to `atmos.yaml` and runs `atmos auth validate` in CI before anyone
logs in:

```yaml
auth:
  providers:
    acme-sso:
      kind: aws/iam-identity-center
      region: eu-west-1
  identities:
    platform-admin:
      kind: aws/permission-set
      default: true
      via:
        provider: acme-sso
      principal:
        name: PlatformAdmin
        account:
          id: "210987654321"
```

What is the result?

- a) It passes, because Atmos discovers the start URL from the Identity Center instance in `eu-west-1`
- **b) It fails, reporting that `start_url` is required for the IAM Identity Center provider** <-
- c) It passes, and the missing value is reported only when `atmos auth login` opens the browser
- d) It passes with a warning, because only `region` is required for an IAM Identity Center provider

> **Explanation:** An `aws/iam-identity-center` provider requires `kind`, `region` and `start_url`, and the offline
> validator rejects the provider when `start_url` is missing. Atmos does not discover the portal URL from the
> region, it does not defer the check to login, and `region` alone is not enough.

---

### Question 3
<!-- objective: 1.1 fixture: q0053 -->

In `atmos.yaml`, the permission-set identity `core-admin` has `default: true`, and no other identity is a default.
The prod stack contains:

```yaml
components:
  terraform:
    network:
      vars:
        cidr: 10.20.0.0/16
    dns:
      auth:
        identities:
          core-admin:
            default: false
      vars:
        zone: prod.acme.example
```

A CI job with no terminal runs `atmos terraform plan dns -s prod` without `--identity` or `ATMOS_IDENTITY`. What
happens?

- a) Atmos skips Atmos Auth for `dns`, and Terraform uses the AWS SDK default credential chain
- **b) The run fails before Terraform starts, because `dns` has no default identity and no terminal to ask** <-
- c) Atmos ignores `default: false` at component level, so `dns` still authenticates as `core-admin`
- d) Atmos picks the first identity in alphabetical order, so `dns` authenticates as `core-admin`

> **Explanation:** The component's `default: false` merges over the global identity, so `describe component dns`
> shows `core-admin.default` as `false` while `network` keeps `true`. With no default, no identity flag and no
> terminal, Atmos fails with a "no default identity" error instead of prompting. It falls back to the SDK chain
> only for `--identity=false` or an empty auth configuration, and it never picks an identity alphabetically.

---

### Question 4
<!-- objective: 4.1 -->

A repository has one secrets vault, `local-age`, of kind `sops/age`, and it has no key yet. A developer runs
`atmos secret keygen` with no arguments. Which TWO statements are true? (Select TWO)

- **a) The private identity is appended to the vault's key file, keeping the identities already there** <-
- b) A `--sink` flag selects whether the private key goes to a file or to the OS keychain
- **c) The public recipient is added to `.sops.yaml` as a creation rule and printed, and is safe to commit** <-
- d) The same command also generates the wrapping key for a vault of kind `sops/aws-kms`
- e) With several SOPS vaults configured and no argument, keygen generates and records a key for each vault in turn

> **Explanation:** The private age identity is appended to `spec.age_key_file` or the SOPS-standard keys file, and
> the public recipient goes into `.sops.yaml` (or `spec.recipients_file`) and to stdout, since it only encrypts.
> There is no `--sink` flag: the vault definition decides where each half lands. KMS-backed kinds bring externally
> managed keys, so keygen does not generate them, and with several vaults you must name one.

---

### Question 5
<!-- objective: 4.1 fixture: q0055 -->

A component declares a secret against a `secret: true` store:

```yaml
components:
  terraform:
    billing:
      secrets:
        vars:
          STRIPE_API_KEY:
            store: team-secrets
            scope: stack
```

What does `atmos describe component billing -s prod` do?

- a) It succeeds, and the secret is stored once per stack because an explicit `scope` overrides position
- **b) It fails with a scope conflict, because a component-level declaration implies the `instance` scope** <-
- c) It logs a warning and stores the secret per instance, the scope that the position implies
- d) It succeeds, and the conflict is reported only when `atmos secret validate` runs

> **Explanation:** An explicit `scope` must match the declaration's position: a component-level block implies
> `instance`, so `scope: stack` there fails stack processing with "secret scope conflicts with declaration
> position". Only `scope: global` is honored at either position. The conflict is an error, not a warning, and plain
> `describe component` already reports it.

---

### Question 6
<!-- objective: 5.1 -->

A security owner writes a CEL admission rule that denies production applies started by a coding agent, detected
through the `CLAUDECODE` environment variable. On most machines the variable is not set. Which statement is correct?

- **a) The rule should test `has(env.CLAUDECODE)` first, because an unset variable is absent from `env`** <-
- b) The rule can compare `env.CLAUDECODE == '1'` alone, because unset variables read as empty strings
- c) The rule should read `input.env.CLAUDECODE`, because the policy input carries the process environment
- d) The rule proves who ran the command, because Atmos pins the environment before configuration loads

> **Explanation:** In the shared policy context an unset variable is absent and only an explicitly empty one is
> `""`, so CEL needs `has(env.CLAUDECODE) && env.CLAUDECODE == '1'`. The environment lives in the context (`env` in
> CEL, `data.atmos_context.env` in OPA), not in `input`. Atmos does pin the environment early, but callers control
> their environment, so the check is a guardrail against accidents, not proof of identity.

---

### Question 7
<!-- objective: 1.2 -->

A company signs in to AWS through Okta with an `aws/saml` provider. The SAML assertion offers several AWS roles.
How does Atmos decide which role to take from the assertion?

- **a) From `principal.assume_role` of the `aws/assume-role` identity that follows the provider in the chain** <-
- b) Interactively at login, from the list of roles in the assertion, the way saml2aws presents them
- c) From a `role_arn` field set on the `aws/saml` provider next to its `url` and `driver`
- d) From an `aws/permission-set` identity chained to the provider, matched by permission set name

> **Explanation:** Before the SAML login, Atmos reads `principal.assume_role` from the next identity in the chain,
> which must be an `aws/assume-role` identity, and selects that role from the assertion. A SAML provider outside a
> chain fails with "no role to assume for assertion". There is no picker and no `role_arn` provider field, and
> permission-set identities belong to IAM Identity Center, not SAML.

---

### Question 8
<!-- objective: 1.2 fixture: q0058 -->

After a refactor, `atmos.yaml` contains an SSO provider, a permission-set identity `base` on that provider, and
these two identities:

```yaml
    deployer:
      kind: aws/assume-role
      via:
        identity: auditor
      principal:
        assume_role: arn:aws:iam::200000000002:role/Deployer
    auditor:
      kind: aws/assume-role
      via:
        identity: deployer
      principal:
        assume_role: arn:aws:iam::300000000003:role/Auditor
```

What does `atmos auth validate` report?

- **a) It fails offline with an identity cycle error for the circular chain** <-
- b) It passes, because cycles are detected only when `atmos auth login` walks the chain
- c) It passes, and Atmos breaks the loop at login by starting from the default identity
- d) It fails, because a chain may hold at most two identities after the provider

> **Explanation:** The validator walks every `via.identity` reference and rejects a circular chain with "identity
> cycle detected", without contacting AWS. Cycles are not left for login time, and Atmos never breaks a loop on
> its own. Chains can be arbitrarily deep: `base` to `deployer` to `auditor` would be valid once the loop is removed.

---

### Question 9
<!-- objective: 1.3 -->

A repository uses the `atmos/pro` provider with a `github/sts` integration. A workflow step mints a GitHub token
with `atmos auth env --identity=atmos-pro --format=github --login`, and a later `actions/checkout` step must read
the token as `GH_TOKEN`. What is needed?

- a) Nothing extra, because the minted token is exported as `GITHUB_TOKEN` by default
- b) `spec.token_env: GH_TOKEN` on the `atmos/pro` provider, plus `contents: write` for the job
- **c) `spec.token_env: GH_TOKEN` on the integration; the job needs only `id-token: write`** <-
- d) A repository secret holding a PAT, because the minted token cannot be passed to later steps

> **Explanation:** `token_env` is a `github/sts` integration field that names the variable the raw token is exported
> under; it defaults to `ATMOS_PRO_GITHUB_TOKEN`, and the `github` format writes it to `$GITHUB_ENV` for later
> steps. The only workflow permission needed is `id-token: write`. The default is not `GITHUB_TOKEN`, `token_env`
> is not a provider field, and no PAT is required.

---

### Question 10
<!-- objective: 5.2 -->

A rule with `on: auth` denies any authentication whose chain contains `prod-admin`. The identity `dev` is chained
`sso -> prod-admin -> dev`, and a developer still has valid cached credentials for `dev` from before the rule was
added. What happens on `atmos auth exec --identity dev -- aws s3 ls`?

- a) It is allowed, because `auth` rules see only the name of the target identity, which is `dev`
- b) It is allowed while the cached credentials last, because cached credentials are reused before the gate
- **c) It is denied, because the rule sees the whole resolved chain and runs before cached credential reuse** <-
- d) It is denied only if the rule adds a `match` selector on the identity, which `auth` rules need

> **Explanation:** An `auth` rule receives the target `identity`, the root `provider` and the complete chain in
> `identities`, so a chain through `prod-admin` is denied even when the target is named `dev`. The gate runs before
> authentication and before cached credential reuse, so cached credentials do not bypass it. Auth rules have no
> instance selectors such as `match`.

---

### Question 11
<!-- objective: 3.1 -->

A component's stack configuration marks the identity `state-admin` as its default. An engineer runs
`atmos terraform backend create vpc --stack dev` and later `atmos terraform backend describe vpc --stack dev`.
Which statement is correct?

- a) `backend create` uses ambient AWS credentials, because Atmos Auth applies only to plan and apply
- b) `backend describe` authenticates as `state-admin`, because it must read the bucket to show it
- **c) `backend create` authenticates as `state-admin`, unless `--identity` names another identity** <-
- d) `--identity` on `backend create` sets the IAM role that the backend's `role_arn` field assumes

> **Explanation:** Backend create, update and delete authenticate with the component's default identity from the
> merged component and global auth, and `--identity` overrides it (`--identity=false` disables Atmos Auth).
> `backend list` and `backend describe` only render configuration and do not authenticate. The flag selects an
> Atmos identity for the base credentials; it does not rewrite the backend's role.

---

### Question 12
<!-- objective: 4.1 -->

A bootstrap job runs `atmos secret init --stack prod --component api --input prod.env`. The component declares
`API_KEY` (already initialized) and `DB_PASSWORD` (not initialized). The file sets `API_KEY` and `LEGACY_TOKEN`,
which is not declared, and does not mention `DB_PASSWORD`. What happens?

- a) `API_KEY` is overwritten from the file, `DB_PASSWORD` is prompted for, and `LEGACY_TOKEN` fails the run
- **b) `API_KEY` stays unchanged, `DB_PASSWORD` is left alone, and `LEGACY_TOKEN` is skipped with a warning** <-
- c) `API_KEY` stays unchanged, `DB_PASSWORD` fails the run as missing, and `LEGACY_TOKEN` is skipped
- d) Nothing is written, because undeclared keys are rejected unless the job passes `--mode=warn`

> **Explanation:** With an input file, an already-initialized secret is left unaffected unless `--force` is given,
> and a declared secret that is absent from the file is skipped without a prompt. Undeclared keys are warned about
> and skipped in the default `warn` mode; only `--mode=strict` rejects them before anything is written.

---

### Question 13
<!-- objective: 2.1 fixture: q0063 -->

A project has these files, and nobody passes `--profile` or sets `ATMOS_PROFILE`:

```yaml
# atmos.yaml (excerpt)
profiles:
  default: laptop
auth:
  keyring:
    type: memory
```

```yaml
# profiles/laptop/atmos.yaml
profiles:
  default: pipeline
auth:
  keyring:
    type: system
```

```yaml
# profiles/pipeline/atmos.yaml
auth:
  keyring:
    type: file
```

Which keyring type does `atmos describe config` show?

- a) `file`, because Atmos follows `profiles.default` from `laptop` on to `pipeline`
- b) `file`, because a profile's own `profiles.default` replaces the base default
- c) No value, because Atmos rejects a chain of default profiles as a cycle
- **d) `system`, because only the base configuration selects the default profile** <-

> **Explanation:** The default profile comes from `profiles.default` in the base configuration, so `laptop` is
> loaded and sets `system`. A `profiles.default` written inside a profile is merged into the config but never used
> for selection, so `pipeline` is not applied and no chain or cycle is resolved. Only `--profile` or
> `ATMOS_PROFILE` would select `pipeline`.

---

### Question 14
<!-- objective: 5.3 -->

A team replaces a community `plan+` wrapper, which ran OPA on the plan and printed violations without failing, with
a native rule that uses `engine: opa`, `on: terraform.plan` and `action: deny`. Which statement about the migration
is correct?

- **a) A plan that violates the native rule is now blocked, so warning-only checks belong in hooks** <-
- b) With OPA, `action: deny` only warns until the rule also sets an enforcing mode
- c) `atmos policy check` re-evaluates the last saved binary plan, as the wrapper did
- d) The native rule shells out to the `opa` CLI, so runners must keep it installed

> **Explanation:** The wrapper only reported violations, while a native `action: deny` rule blocks the plan, so
> advisory checks should stay in hooks to keep the old warning-only behavior. `deny` blocks without any extra
> setting, `atmos policy check` validates definitions and file inputs but does not inspect an existing binary
> plan, and the OPA engine is embedded.

---

### Question 15
<!-- objective: 6.1 -->

Several Security Hub findings were suppressed by the security team after review. An engineer then runs
`atmos aws security analyze --stack prod-use1`. How are the suppressed findings handled?

- **a) They are not returned, because Atmos asks only for active findings in status `NEW` or `NOTIFIED`** <-
- b) They are returned with a `suppressed` tag, so reviewers can see what was hidden
- c) They come back when `--severity` includes `informational`, which also selects archived findings
- d) They are returned like any other finding, because analyze ignores the workflow status

> **Explanation:** The Security Hub query filters on workflow status `NEW` or `NOTIFIED` and record state `ACTIVE`,
> so suppressed, resolved and archived findings are excluded. There is no `suppressed` tag in the output, and the
> severity filter is separate from workflow status.

---

### Question 16
<!-- objective: 6.2 -->

`atmos.yaml` sets `aws.security.enabled: true`. An auditor asks for an ISO 27001 report, and an engineer runs
`atmos aws compliance report --framework iso27001`. What happens?

- a) Atmos falls back to `cis-aws` and notes the unknown framework in the report header
- **b) The command fails with an invalid-framework error before it contacts AWS** <-
- c) Atmos queries Security Hub for an `iso27001` standard and prints an empty report
- d) Atmos splits the value on commas and reports each framework it recognizes

> **Explanation:** `--framework` accepts one of `cis-aws`, `pci-dss`, `soc2`, `hipaa` or `nist`, and the value is
> checked before authentication, so an unknown name fails at once. There is no silent fallback to `cis-aws`, no
> pass-through of arbitrary standard names, and the flag takes a single framework rather than a list.

---

### Question 17
<!-- objective: 1.3 fixture: q0067 -->

A GitHub Actions workflow deploys to GCP with this provider, and the workflow grants `id-token: write`:

```yaml
auth:
  providers:
    gh-wif:
      kind: gcp/workload-identity-federation
      spec:
        project_id: acme-platform
        workload_identity_pool_id: ci-pool
        workload_identity_provider_id: github
```

What does `atmos auth validate` report?

- a) It passes, because `project_id` is enough to build the federation audience
- **b) It fails, because `project_number` is required to build the federation audience** <-
- c) It fails, because `token_source` must be set to `type: url` inside GitHub Actions
- d) It fails, because `service_account_email` is required to finish the token exchange

> **Explanation:** The provider builds the OIDC audience from `project_number`, the pool ID and the provider ID, so
> all three are required and `project_id` cannot replace the number. In GitHub Actions `token_source` is
> auto-detected from `ACTIONS_ID_TOKEN_REQUEST_URL`, and `service_account_email` is optional: without it the
> federated token is used directly.

---

### Question 18
<!-- objective: 5.4 fixture: q0068 -->

A command rule uses `engine: jsonschema` with `schema.path: guard.schema.json`, and the schema sits next to the
policy as `policy.d/guard.schema.json`. Every Atmos command now fails with
`invalid policy: document "guard.schema.json" ... field type not found`. What is the fix?

- a) Move the schema to `schemas/guard.schema.json` at the project root and set `schema.path: ../schemas/guard.schema.json`
- b) Rename the file to `guard.schema.yaml`, because only `.json` files are parsed as Policy documents
- c) Write `schema.path` relative to `base_path`, as `policy.d/guard.schema.json`
- **d) Move the schema to `policy.d/schemas/` and set `schema.path: schemas/guard.schema.json`** <-

> **Explanation:** Every top-level `.json`, `.yaml` or `.yml` file in `policy.d/` is read as a Policy manifest, so
> schemas belong in a subdirectory, and `schema.path` is relative to the policy document's directory. A path that
> leaves the policy directory fails with "schema.path must stay inside the policy directory", and a top-level
> `.yaml` schema breaks the bundle the same way. The path is not resolved from `base_path`.

---

### Question 19
<!-- objective: 3.1 -->

A team enables `provision.backend.enabled: true` for an `azurerm` backend, and Atmos creates the storage account
and the state container. A security reviewer asks how a state blob that was overwritten or deleted by mistake can be
recovered. Which protection does the provisioner configure?

- a) Geo-redundant storage, so a copy of every state blob also survives in the paired Azure region
- b) A time-based immutability policy that blocks overwriting a state blob for 30 days
- **c) Blob versioning plus soft delete for blobs and containers with a 30-day retention** <-
- d) None, because the provisioner only creates the container and leaves data protection to a module

> **Explanation:** The `azurerm` provisioner enables blob versioning, the analog of S3 versioning, and soft delete
> for blobs and containers with a 30-day retention, so overwritten or deleted state can be recovered. The account it
> creates uses locally redundant `Standard_LRS` storage, not geo-redundant storage, and no immutability policy is set.
> Data protection is part of the provisioner's own hardcoded defaults rather than something left to a module.

---

### Question 20
<!-- objective: 3.1 -->

An identity auto-provisions an S3 state backend through `provision.backend`. Which THREE IAM actions does the
documented policy for that identity include? (Select THREE)

- **a) `s3:CreateBucket`** <-
- b) `dynamodb:CreateTable` for the state lock table
- **c) `s3:PutBucketVersioning`** <-
- d) `kms:CreateKey` for the bucket encryption key
- **e) `s3:PutBucketTagging`** <-
- f) `s3:PutBucketPolicy` to deny insecure transport

> **Explanation:** The documented policy allows `s3:CreateBucket`, `s3:HeadBucket`, `s3:PutBucketVersioning`,
> `s3:PutBucketEncryption`, `s3:PutBucketPublicAccessBlock` and `s3:PutBucketTagging`. The provisioner creates no
> DynamoDB lock table, encrypts with AES-256 (SSE-S3) rather than a new KMS key, and does not write a bucket policy.

---

### Question 21
<!-- objective: 1.4 fixture: q0071 -->

`atmos.yaml` declares an `azure/subscription` identity, `platform-sub`, with `default: true` and no `principal`.
Each stack supplies the subscription for its components:

```yaml
components:
  terraform:
    keyvault:
      auth:
        identities:
          platform-sub:
            principal:
              subscription_id: "b1b2c3d4-0000-4000-8000-000000000002"
```

A CI step runs `atmos auth validate` and fails with "subscription_id is required in principal". What should the
team do?

- a) Add a placeholder `subscription_id` to the identity in `atmos.yaml` so the global check passes
- b) Fix the stack manifests, because the global check merges them and one stack lacks the subscription
- **c) Run `atmos auth validate --stack <stack>` to check each component's merged auth** <-
- d) Run `atmos auth login --identity platform-sub` first, because validation needs live credentials

> **Explanation:** Without `--stack`, validation reads only `atmos.yaml` with its overlays and profiles, so an
> identity completed by stack manifests fails there. With `--stack`, each concrete component's auth is merged with
> the global auth and checked statically, which passes. The docs advise this instead of a placeholder principal,
> and validation never needs a login.

---

### Question 22
<!-- objective: 6.2 -->

`atmos.yaml` still sets `aws.security.region: us-east-1` from an older setup, but Security Hub findings are now
aggregated in `us-east-2`. An engineer wants `atmos aws compliance report` to query that region. Which approach
works?

- a) Pass `--region us-east-2` to `atmos aws compliance report`, as with `atmos aws security analyze`
- b) Export `AWS_REGION=us-east-2`, which Atmos reads before `aws.security.region`
- **c) Change `aws.security.region` to `us-east-2`, since `report` has no `--region` flag** <-
- d) Pass `--identity` for an identity in `us-east-2`, whose region the report uses first

> **Explanation:** `report` has no `--region` flag; it queries `aws.security.region`, then the region of the
> authenticated identity, then `us-east-1`. `AWS_REGION` is not consulted before the configured region, and the
> identity's region is only a fallback when `aws.security.region` is unset, so here it would not be used.

---

### Question 23
<!-- objective: 1.4 -->

A CI script contains `atmos auth login --identity`, copied from a laptop alias, with no value after the flag. The
identity `ci-deployer` is marked `default: true`. What happens in the CI job?

- a) It logs in as `ci-deployer`, because a bare flag falls back to the default without a terminal
- b) It disables Atmos Auth, because a bare `--identity` is read the same as `--identity=false`
- c) It logs in as the first configured identity in alphabetical order
- **d) It fails, because a bare `--identity` forces the selector, which needs a terminal** <-

> **Explanation:** A bare `--identity` forces the interactive selector even when a default exists. Without a
> terminal it fails with a hint to set `ATMOS_IDENTITY=<name>` instead of using the default. It is not the same as
> `--identity=false`, and Atmos never chooses an identity alphabetically.

---

### Question 24
<!-- objective: 5.4 -->

A platform team wants only approved plugin packages and writes this rule:

```yaml
    approved-packages:
      on: plugin
      action: deny
      with:
        allowed_plugins: [corporate-oidc, cost-report]
      rule: "!(input.name in params.allowed_plugins)"
```

What is the problem?

- a) None, because `name` comes from the project's plugin alias in both phases, so approved plugins pass
- b) Approved plugins pass, but a catalog that lists them also approves their registries automatically
- **c) Every plugin is denied in the `source` phase, where `name` is empty, so the rule must check the phase** <-
- d) Only `atmos plugin build` is denied, because build is the only operation that reads the manifest name

> **Explanation:** Plugin rules run in a `source` phase before registry access and a `package` phase with the
> inspected manifest, and `name` is empty in the source phase, so a name allowlist must select
> `input.phase == 'package'`. Names are the manifest's `metadata.name`, not the project alias, an approved catalog
> never approves a package registry, and `atmos plugin build` is not a guarded operation.

---

### Question 25
<!-- objective: 2.1 fixture: q0075 -->

A project has `profiles/ci/` with `atmos.yaml` and `auth.yaml`. Which TWO statements about the profile commands are
true? (Select TWO)

- a) `atmos profile show ci` prints the full merged Atmos configuration with the `ci` profile applied
- **b) `atmos profile list` also lists profiles found in `$XDG_CONFIG_HOME/atmos/profiles/`** <-
- c) `atmos profile list --format text` prints a plain list of profile names for scripts
- **d) `atmos profile show ci` reports where the profile was found and which files it contains** <-
- e) `atmos profile show staging`, an undefined name, falls back to the default profile

> **Explanation:** Profile discovery includes the XDG user directory, so `profile list` shows those profiles next to
> the project ones; `profile show` reports where one profile was found and the files it contains. The
> merged result comes from `atmos describe config --profile ci`, not `profile show`. `profile list` accepts only
> `table`, `json` and `yaml` and exits with code 2 on `text`, and an unknown name fails with "profile not found".

---

### Question 26
<!-- objective: 5.2 fixture: q0076 -->

`policy.d/functions.yaml` holds a `function` rule with `rule: input.name == 'exec'` and `action: deny`. The dev
stack sets `api.vars.build_id: !exec echo b42`, and the prod stack sets `build_id: b41`. Which TWO commands are
denied with exit code 77? (Select TWO)

- **a) `atmos describe stacks`** <-
- b) `atmos validate stacks`
- **c) `atmos describe stacks --stack dev`** <-
- d) `atmos describe stacks --stack prod`
- e) `atmos list stacks`

> **Explanation:** Function rules are checked each time a function is called, so only runs that evaluate the dev
> stack's `!exec` are denied: `describe stacks` evaluates every stack, and `--stack dev` selects the stack that holds
> the call. With `--stack prod`, the dev components are not evaluated, so the command prints prod's `b41`.
> `validate stacks` and `list stacks` do not execute YAML functions, so the rule never fires for them.

---

### Question 27
<!-- objective: 6.3 -->

A GitHub Actions job runs this in an ordinary `run:` step:

```bash
atmos sbom generate --format spdx-json --output dist/infra.spdx.json --upload
```

What does `--upload` do?

- a) It submits the SBOM's dependencies to GitHub's dependency graph through the SBOM REST API
- b) It replaces the file output, so `dist/infra.spdx.json` is not written once the upload succeeds
- c) It publishes a workflow artifact using `GITHUB_TOKEN` alone, with no other step needed first
- **d) It publishes a workflow artifact, which needs the `github-runtime` action first in this kind of step** <-

> **Explanation:** On GitHub Actions `--upload` publishes the rendered document as a workflow artifact, and ordinary
> `run:` steps need the `cloudposse/atmos/actions/github-runtime` action to expose the artifact runtime
> credentials. GitHub's SBOM API has no endpoint for submitting an SBOM, so nothing reaches the dependency graph.
> The document is still written to `--output`; the upload is added on top.

---

### Question 28
<!-- objective: 4.2 -->

A job runs `atmos secret exec --stack prod --component api -- ./migrate.sh`. The component declares `DB_PASSWORD`
and `API_KEY`, but `DB_PASSWORD` has not been initialized yet. The script exits with code 3. What happens?

- **a) `DB_PASSWORD` is skipped with a warning, the script runs, and Atmos exits with code 3** <-
- b) Atmos stops before running the script, because every declared secret must resolve first
- c) The script runs with `API_KEY` exported as `TF_VAR_API_KEY`, and Atmos exits with code 3
- d) The script runs without `DB_PASSWORD`, and Atmos exits with code 0 because Atmos itself succeeded

> **Explanation:** A secret that cannot be read is skipped with a warning and the command still runs, so scripts
> must handle a missing variable. Each variable is named exactly like its declaration, with no `TF_VAR_` prefix, and
> the command's exit code becomes the exit code of `atmos secret exec`.

---

### Question 29
<!-- objective: 2.3 -->

An identity is used for the Atmos EKS kubeconfig integration and for `atmos aws eks token`. Which TWO IAM
permissions does it need for Atmos to generate the kubeconfig and the token? (Select TWO)

- a) `eks:ListClusters`, to find the cluster in the account
- **b) `eks:DescribeCluster`** <-
- c) `eks:AccessKubernetesApi`, to call the Kubernetes API through IAM
- **d) `sts:GetCallerIdentity`** <-
- e) `ecr:GetAuthorizationToken`, to fetch images for the cluster

> **Explanation:** `eks:DescribeCluster` returns the endpoint and certificate authority for the kubeconfig, and the
> token is a pre-signed `sts:GetCallerIdentity` URL. Clusters are named explicitly rather than listed, access inside
> the cluster comes from EKS access entries or RBAC rather than an IAM action Atmos calls, and ECR tokens are for
> registry login.

---

### Question 30
<!-- objective: 1.5 -->

A developer adds `eval $(atmos auth env)` to `.zshrc`. The default identity's cached credentials expired overnight.
What happens the next morning?

- a) Each new terminal opens a browser login, because the cached credentials have expired
- **b) New shells start without a prompt, and tools fail with credential errors until a login** <-
- c) The exports reach the shell without `eval`, because Atmos edits the parent environment
- d) After each later `atmos auth login`, the profile line must be evaluated again to pick it up

> **Explanation:** Without `--login`, `atmos auth env` only prints exports that point to credential files and never
> authenticates, which is why it is safe in a shell profile. Tools fail with ordinary credential errors until
> `atmos auth login` refreshes the files, and no re-evaluation is needed afterwards. A child process cannot change
> its parent's environment, so `eval` is required.

---

### Question 31
<!-- objective: 5.5 fixture: q0081 -->

`schemas.opa.base_path` is `schemas/opa`. The `network` component in the dev stack has this validation entry, and
`network/network.rego` imports `data.common.limits` from `schemas/opa/common/limits.rego`:

```yaml
      settings:
        validation:
          nat-policy:
            schema_type: opa
            schema_path: network/network.rego
            module_paths:
              - common
```

`atmos validate component network -s dev` passes, but the command below fails with `nat_count 3 is not allowed`:

```bash
atmos validate component network -s dev --schema-path network/network.rego --schema-type opa
```

Why?

- a) The flags merge with the entry, but `module_paths` then resolve from the policy file's folder
- b) The import of `data.common.limits` is a Rego syntax error when the policy is passed by flag
- c) A relative `--schema-path` skips `schemas.opa.base_path`, so a different policy file is used
- **d) With both flags, `settings.validation` is ignored, so `common` is not loaded without `--module-paths`** <-

> **Explanation:** When `--schema-path` and `--schema-type` are both given, Atmos validates with the flags alone and
> ignores `settings.validation`, including its `module_paths`, so the import is undefined and the helper rule is
> false. Adding `--module-paths common` makes it pass. Module paths resolve from `schemas.opa.base_path`, the
> undefined import is not a syntax error, and the same policy file is used.

---

### Question 32
<!-- objective: 5.5 fixture: q0082 -->

The OPA module folder `schemas/opa/shared/` holds a helper module and a leftover file `tags_test.rego`:

```rego
package atmos

errors[msg] {
  input.vars.stage == "dev"
  msg := "dev stacks are blocked"
}
```

The `vpc` component's validation entry lists `module_paths: [shared]`. What does
`atmos validate component vpc -s dev` report when the component meets the main policy?

- a) It fails with `dev stacks are blocked`, because every `.rego` file in a module folder is loaded
- b) It fails, because files ending in `_test.rego` run as OPA unit tests during validation
- **c) It passes, because files ending in `_test.rego` are not loaded from module paths** <-
- d) It passes, because only `.rego` files in subfolders of a module path are loaded

> **Explanation:** The module loader excludes names that match `*_test.rego`, so OPA test files can sit next to
> shared modules without being evaluated; the same content under another name would fail the component. Test files
> are not run during validation, and module folders are loaded recursively, including their top level.

---

### Question 33
<!-- objective: 5.5 -->

A CI runner exports `ATMOS_SCHEMAS_OPA_BASE_PATH=policies/opa`. One job runs
`atmos validate component vpc -s prod --schemas-opa-dir policies/opa-next`. Which directory is used for OPA
policies?

- a) `policies/opa`, because the environment variable takes precedence over the command flag
- **b) `policies/opa-next`, resolved from the Atmos base path, because the flag overrides the variable** <-
- c) `policies/opa-next`, resolved from the folder of the stack manifest that defines `vpc`
- d) The directory set in `schemas.atmos.manifest`, which governs every component schema lookup

> **Explanation:** `--schemas-opa-dir` overrides both `schemas.opa.base_path` and its environment variable for one
> invocation, and relative directories resolve from the Atmos base path. They do not resolve from a stack
> manifest's folder, and `schemas.atmos.manifest` is the stack manifest schema, not a component schema directory.

---

### Question 34
<!-- objective: 6.4 -->

A release job in GitHub Actions runs `atmos artifacts sign builds/app@sha256:<digest> --repository=releases --yes`.
Which statement is correct?

- **a) Cosign signs keylessly with the job's workload identity, which needs `id-token: write`** <-
- b) The repository's Atmos Auth identity is the signing identity recorded in the transparency log
- c) `--yes` keeps the signing event out of the public transparency log for private releases
- d) A successful signature also proves that the artifact satisfies the repository's trust policy

> **Explanation:** Signing uses the managed Cosign with public Sigstore keyless signing, and in GitHub Actions it can
> use the workload identity when the job has `id-token: write`. Registry authentication is separate from the
> signing identity, `--yes` only accepts the transparency log publication without a prompt, and signing does not
> verify anything: `atmos artifacts verify` does.

---

### Question 35
<!-- objective: 4.3 -->

A workflow generates a database password and writes it with `atmos store set` to `app-secrets`, a store marked
`secret: true`. Which statement is correct?

- a) The write is refused, because a `secret: true` store accepts writes only from `atmos secret`
- **b) The write succeeds, but it skips the declaration and scope tracking of `atmos secret`** <-
- c) The write succeeds and adds a `secrets.vars` declaration for the value automatically
- d) The write succeeds only after the value is declared under a component's `secrets.vars`

> **Explanation:** Atmos deliberately allows `atmos store set` and `type: store` steps to write to a `secret: true`
> store, for example for a generated password, but such a write bypasses declarations and scopes. It neither
> requires nor creates a declaration; values that must be tracked should be written with `atmos secret`. Reads
> through `!store` and `!store.get` are what a secret store refuses.

---

### Question 36
<!-- objective: 2.1 fixture: q0086 -->

A CI step with no terminal runs `atmos describe config --profile`, with no value after the flag. The base
configuration sets `profiles.default: dev`. What happens?

- a) It falls back to the `dev` profile, because no terminal is available for the picker
- **b) It fails at once with an interactive-mode error instead of waiting for input** <-
- c) It waits on standard input for a profile name until the job times out
- d) It activates a `profiles/__SELECT__` directory, reserved for non-interactive runs

> **Explanation:** A bare `--profile` opens a multi-select picker, and without a terminal it fails immediately with
> "interactive mode not available" (exit code 2) rather than hanging or using `profiles.default`. `__SELECT__` is
> the sentinel behind the bare flag, so a directory with that name is skipped by discovery and can never be
> activated.

---

### Question 37
<!-- objective: 1.2 -->

An `aws/iam-identity-center` provider sets `auto_provision_identities: true`. Which TWO statements are true?
(Select TWO)

- a) Auto-provisioning is on by default for IAM Identity Center providers
- **b) Provisioned identities are named `<account-name>/<permission-set-name>`** <-
- c) Discovery needs `iam:ListRoles` in every member account that the user can reach
- d) When the discovery permissions are missing, `atmos auth login` fails for every identity
- **e) An identity configured by hand takes precedence over a provisioned one** <-

> **Explanation:** At login Atmos creates one identity per account and permission set, named
> `<account-name>/<permission-set-name>`, and injects them before the user's own imports so manual identities win.
> The option defaults to `false`, it needs `sso:ListAccounts` and `sso:ListAccountRoles` on the permission set used
> to log in rather than `iam:ListRoles`, and without them provisioning fails gracefully and falls back to the
> configured identities.

---

### Question 38
<!-- objective: 1.5 -->

A CI job runs `atmos auth exec --identity ops -- ./long-sync.sh`, and the script traps and ignores `SIGTERM`. The
job is cancelled, and the runner sends `SIGTERM` to Atmos. What happens?

- **a) Atmos forwards it, waits up to 30 seconds, then exits; the script may keep running** <-
- b) Atmos forwards it, then sends `SIGKILL` after 30 seconds, so the script always stops
- c) Atmos forwards it, waits 2 seconds, then exits with status 1 whatever the script does
- d) Atmos exits at once with status 143 and leaves the script for the runner to stop

> **Explanation:** Atmos forwards `SIGTERM` to the command and waits up to 30 seconds; after that it stops waiting
> and exits, so a command that ignores the signal can remain running. Atmos does not escalate to `SIGKILL`, the
> 2-second delay belongs to the `SIGHUP` escalation of `auth shell`, and while the command runs Atmos passes on its
> exit status (`128+N` for a signal).

---

### Question 39
<!-- objective: 5.6 fixture: q0089 -->

A shared `.editorconfig`, which the team may not change, sets `indent_size = 4` for `*.yaml`, and the stack
manifests use two-space indentation, so `atmos validate editorconfig` fails with "Wrong amount of left-padding
spaces". Which change makes the command pass while keeping the other EditorConfig checks?

- a) Add `disable_indent_size = true` to the `[*.yaml]` section of `.editorconfig`
- b) Add `schemas.editorconfig.disable_indent_size: true` to `atmos.yaml`
- c) Add `settings.validation.editorconfig.disable_indent_size: true` to each stack manifest
- **d) Add `validate.editorconfig.disable_indent_size: true` to `atmos.yaml`** <-

> **Explanation:** EditorConfig checks are switched off project-wide in `atmos.yaml` under `validate.editorconfig`,
> the configuration form of the `--disable-indent-size` flag. `disable_indent_size` is not an EditorConfig
> property, there is no `schemas.editorconfig` section for it, and component `settings.validation` is for JSON
> Schema and OPA checks.

---

### Question 40
<!-- objective: 1.2 -->

A team signs in through a corporate helper with an `aws/credential-process` identity whose
`credentials.credential_process` runs `corp-aws-login --account=prod`. Which THREE statements are true?
(Select THREE)

- **a) Atmos writes the helper's credentials to its managed AWS files and never to the keyring** <-
- b) Atmos calls STS `GetSessionToken` on the returned keys and prompts for an MFA code
- **c) Cached credentials are reused while at least 15 minutes of their lifetime remain** <-
- d) The command line is split into arguments without a shell, the same way the AWS CLI runs it
- **e) The helper must finish within one minute, and that limit is not configurable** <-
- f) A slow helper can be given more time with `spec.timeout` on the identity

> **Explanation:** Helper output is written with its expiration to the Atmos-managed AWS files, never to the
> keyring, and reused while 15 minutes or more remain; output without `Expiration` runs the helper every time. The
> one-minute limit is fixed. Credentials are used as returned, with no STS call and no MFA prompt from Atmos, and
> the command runs through `sh -c` (or `%COMSPEC%` on Windows), unlike the AWS CLI.

---

### Question 41
<!-- objective: 5.6 -->

A security team wants to upgrade the `atmos` binary without `atmos validate stacks` silently accepting manifest
fields added in the new release. Which configuration matches the docs?

- a) Point `schemas.atmos.manifest` at the floating `.../atmos-manifest/1.0/atmos-manifest.json`, which is frozen
- b) Leave it unset, because CLI validation fetches the floating URL, which changes only when they publish it
- c) Set `schemas.atmos.manifest` to the `atmos://` schema URI, which keeps editors and the CLI on one version
- **d) Pin `schemas.atmos.manifest` to a release URL such as `.../atmos-manifest/1.219.0/...` and bump it deliberately** <-

> **Explanation:** A pinned release URL is an immutable snapshot of the manifest schema, so new fields arrive only
> when the team bumps the version. The floating `1.0` URL tracks the latest release, CLI validation uses the schema
> bundled with the installed binary by default, and the `atmos://` URI is for Atmos itself, not for editors.

---

### Question 42
<!-- objective: 1.6 -->

A headless CI runner with persistent storage uses this keyring:

```yaml
auth:
  keyring:
    type: file
    spec:
      password_env: KEYRING_PASS
```

How is the keyring password supplied?

- a) In `spec.password` next to `password_env`, which Atmos reads first
- **b) By exporting `KEYRING_PASS` in the job, with at least 8 characters** <-
- c) Not at all, because the file is written unencrypted when no password is set
- d) Through the password prompt, which waits on the runner's standard input

> **Explanation:** The file keyring reads its password from the variable named by `spec.password_env` (default
> `ATMOS_KEYRING_PASSWORD`), then prompts only if a terminal is available, and otherwise fails; passwords shorter
> than 8 characters are rejected. There is no `spec.password` field, and the file is never written unencrypted.

---

### Question 43
<!-- objective: 3.2 -->

A project pinned to edition `2026-12` has `vpc_id: !terraform.state vpc .vpc_id // "vpc-pending"` in a component.
The current identity gets HTTP 403 from the prod S3 state bucket. What does
`atmos describe stacks --error-mode=warn` show for `vpc_id` in prod?

- a) `vpc-pending`, because the `//` default covers any failed state read in warn mode
- b) Nothing, because a `//` default turns an access failure into a hard error in every mode
- c) Nothing, because only GCS backends are degraded on an access failure in warn mode
- **d) `(computed)`, and the command continues without using the `//` default** <-

> **Explanation:** From edition `2026-12-02`, warn and silent error modes degrade a `!terraform.state` value to
> `(computed)` when an S3 or Azure backend denies access or AWS credentials are unusable, while `strict` fails. The
> `//` default still covers only a component that is not provisioned or a missing output, never an access failure.
> A GCS 403 is not degraded.

---

### Question 44
<!-- objective: 1.6 -->

`atmos.yaml` sets `auth.keyring.type: file`. An engineer runs `atmos auth user configure --identity=breakglass`,
where `breakglass` is an `aws/user` identity without keys in `atmos.yaml`. Where are the access keys stored?

- a) In the OS keychain, because `user configure` always writes to the system keyring
- b) In `atmos.yaml`, in the identity's `credentials` block, replacing any old keys
- **c) In the encrypted keyring file, the backend that `atmos auth login` reads** <-
- d) In `~/.aws/credentials`, in a profile named after the identity

> **Explanation:** The command stores the keys in the backend selected by `auth.keyring` (or `ATMOS_KEYRING_TYPE`),
> under the resolved realm, which is the same place `atmos auth login` reads. It writes to the OS keychain only
> for the `system` type, it never edits `atmos.yaml`, and it does not write a shared AWS credentials profile.

---

### Question 45
<!-- objective: 2.2 -->

A developer's `~/.aws/config` profile has `credential_process = atmos aws credential-process`. `ATMOS_IDENTITY` is
not set, and `atmos.yaml` has three AWS identities, none marked as default. What happens when the developer runs
`aws s3 ls --profile atmos` in a terminal?

- a) Atmos shows the identity selector in the terminal, as other auth commands do
- b) Atmos uses ambient AWS credentials, as if `--identity=false` had been passed
- **c) The command fails at once and names the fix, without prompting** <-
- d) Atmos prints credentials for the first of the three identities

> **Explanation:** The credential process resolves `--identity`, then `ATMOS_IDENTITY`, then the single default
> identity, and never opens the selector because the AWS CLI captures its output. With nothing resolved it fails
> immediately with a hint. `--identity=false` is an error for this command, and it never picks an identity on its
> own.

---

### Question 46
<!-- objective: 4.4 -->

A component reads `vpc_id: !store ssm-prod vpc vpc_id | default "vpc-pending"`, and the store `ssm-prod` has an
Atmos Auth identity. Which statement about the default is correct?

- a) It is returned for any failed lookup, including when the store's identity cannot authenticate
- b) It is returned only when the store is unreachable, not when the key does not exist yet
- c) It is unnecessary for a missing key, because without it a missing key resolves to `null`
- **d) It covers a key that is not written yet, but an authentication failure still fails the function** <-

> **Explanation:** `| default` covers a failed value lookup, such as the cold-start case where the producer has not
> been provisioned, but authentication and permission failures for the store are returned before defaults apply.
> It is meant for missing values rather than connection problems, and without a default a missing key makes the
> function fail.

---

### Question 47
<!-- objective: 5.6 -->

A pull request changes `stacks/orgs/acme/prod.yaml` and the repository's `.editorconfig`. CI runs
`atmos validate stacks --affected` and `atmos validate editorconfig --affected`. Which statement is correct?

- **a) Stack validation covers every stack manifest, and EditorConfig validation covers the whole project** <-
- b) Stack validation covers only `prod.yaml`, and EditorConfig validation covers only `.editorconfig`
- c) Stack validation covers only `prod.yaml`, and EditorConfig validation covers the whole project
- d) Stack validation covers every stack manifest, but EditorConfig validation checks only `.editorconfig`

> **Explanation:** After a relevant stack change, `validate stacks --affected` validates all stack manifests so
> imports and duplicate-component checks stay correct. Changing the EditorConfig rule file validates the complete
> project, because the rule can apply to every file. Narrowing to the changed files happens only when the shared
> rules or configuration are untouched.

---

### Question 48
<!-- objective: 3.3 -->

An `aws/ssm` store sets `read_role_arn: arn:aws:iam::123456789012:role/SsmReader` and
`write_role_arn: arn:aws:iam::123456789012:role/SsmWriter`. A store hook writes outputs after apply, and stacks
read values with `!store`. Which roles are assumed?

- **a) `!store` reads assume `SsmReader`, and the hook's writes assume `SsmWriter`** <-
- b) Both assume `SsmWriter`, because the write role also covers reads on the same store
- c) Reads use the caller's own credentials, and only the hook assumes a role, `SsmWriter`
- d) `!store` reads assume `SsmWriter` during `terraform apply` and `SsmReader` elsewhere

> **Explanation:** The SSM store assumes `read_role_arn` for reads, key checks and listing, and `write_role_arn` for
> writes and deletes, so readers and writers can be split by role. The write role is not used for reads, reads do
> assume the read role when it is set, and the choice depends on the operation, not on the Atmos command.

---

### Question 49
<!-- objective: 1.7 fixture: q0099 -->

While migrating from Leapp, an engineer writes this configuration:

```yaml
auth:
  providers:
    northwind-sso:
      kind: aws/iam-identity-center
      region: ca-central-1
      start_url: https://northwind.awsapps.com/start
  identities:
    sandbox-admin:
      kind: aws/permission-set
      default: true
      via:
        provider: northwind_sso
      principal:
        name: SandboxAdmin
        account:
          id: "445566778899"
```

What does `atmos auth validate` report?

- **a) It fails offline, reporting that the referenced provider `northwind_sso` does not exist** <-
- b) It passes, because provider references treat `_` and `-` as the same character
- c) It passes, and the mismatch surfaces only when `atmos auth login` contacts the provider
- d) It passes with a warning, and the identity falls back to the only configured provider

> **Explanation:** `via.provider` must match a key under `auth.providers` exactly, and the validator reports the
> near-miss offline as a missing provider, the cause of the "Provider not found" issue in the Leapp guide. Provider
> names are not matched fuzzily, the check does not wait for login, and Atmos never falls back to another provider.

---

### Question 50
<!-- objective: 4.5 fixture: q0100 -->

`atmos.yaml` sets `settings.terminal.mask.replacement: "[hidden]"`, and a store `payments-vault` of kind `aws/ssm`
is marked `secret: true`. The component declares `PAYMENT_TOKEN` against that store and sets
`payment_token: !secret PAYMENT_TOKEN`. An engineer with no AWS credentials runs
`atmos describe component checkout -s prod`. What happens?

- a) It fails, because rendering `!secret` needs read access to `payments-vault`
- b) It shows the real token, because masking covers logs but not `describe` output
- c) It shows `[hidden]`, and even `--mask=false` would only show `[hidden]` without a lookup
- **d) It shows `[hidden]` without a lookup; `--mask=false` would retrieve the real token** <-

> **Explanation:** In inspection commands with masking enabled, `!secret` resolves to the mask replacement without
> contacting the backend, so a stack can be inspected with no cloud credentials. `--mask=false` retrieves and
> reveals the value, which then needs access to the store. Value-producing commands such as `terraform plan` always
> retrieve the secret, and masking only controls display.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c | 2 | b | 3 | b |
| 4 | a,c | 5 | b | 6 | a |
| 7 | a | 8 | a | 9 | c |
| 10 | c | 11 | c | 12 | b |
| 13 | d | 14 | a | 15 | a |
| 16 | b | 17 | b | 18 | d |
| 19 | c | 20 | a,c,e | 21 | c |
| 22 | c | 23 | d | 24 | c |
| 25 | b,d | 26 | a,c | 27 | d |
| 28 | a | 29 | b,d | 30 | b |
| 31 | d | 32 | c | 33 | b |
| 34 | a | 35 | b | 36 | b |
| 37 | b,e | 38 | a | 39 | d |
| 40 | a,c,e | 41 | d | 42 | b |
| 43 | d | 44 | c | 45 | c |
| 46 | d | 47 | a | 48 | a |
| 49 | a | 50 | d | | |
