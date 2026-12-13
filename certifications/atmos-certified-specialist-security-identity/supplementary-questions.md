# Atmos Certified Specialist - Security & Identity (ACS-SEC-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as undefined component default identities, ambient-credential commands, identity `env`
precedence, kind-specific identity rules, SAML driver names, pinned profiles, backend hardening and state-read
credentials, secret status and Key Vault write options, policy schedules, command admission and plan-rule trust
boundaries, and security finding limits, all under the `2026-12` edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 fixture: q0201 -->

`atmos.yaml` defines the identities `platform-admin` (marked `default: true`) and `data-admin`. To make the `rds`
component use `data-admin` in the `prod` stack, an engineer adds this to the stack manifest, with a typo:

```yaml
components:
  terraform:
    rds:
      auth:
        identities:
          data-admn:
            default: true
```

What happens?

- a) `atmos validate stacks` fails, because the stack schema checks identity names against `atmos.yaml`
- b) Atmos creates `data-admn` for `rds`, chained from the provider of the global default identity
- **c) `atmos validate stacks` passes, but `atmos auth validate --stack prod` reports the undefined identity** <-
- d) Atmos drops the unknown marker and runs `rds` with `platform-admin`, the default from `atmos.yaml`

> **Explanation:** A component entry that only sets `default: true` must name an identity from the active global auth
> configuration, so `auth validate --stack prod` (and any run of `rds`) fails with "Component default identity
> "data-admn" is not defined". The stack schema does not cross-check identity names, so `validate stacks` passes. A
> bare marker never creates a new identity, and Atmos does not fall back to the global default; only an undefined
> `default: false` marker is silently dropped.

---

### Question 2
<!-- objective: 2.3 -->

A CI runner already has ambient cloud credentials: an instance role for AWS and a workload identity for Azure. Which
THREE commands use those ambient credentials rather than an Atmos identity? (Select THREE)

- **a) `atmos aws ecr login --registry 123456789012.dkr.ecr.us-east-2.amazonaws.com`** <-
- b) `atmos aws ecr login build/ecr`, where `build/ecr` is an `aws/ecr` integration
- **c) `atmos azure acr login --registry acmebuild.azurecr.io`** <-
- d) `atmos aws eks update-kubeconfig --integration=prod/eks/main`
- **e) `atmos aws ecr login --public`** <-
- f) `atmos azure aks update-kubeconfig --cluster-name=prod-aks --resource-group=prod-rg --identity=azure-prod`

> **Explanation:** The ad-hoc `--registry` modes of `aws ecr login` and `azure acr login` use the AWS or Azure SDK
> default credential chain, and `aws ecr login --public` does the same unless `--identity` is added. A named ECR
> integration and the EKS `--integration` mode authenticate the integration's linked Atmos identity, and AKS
> `--identity` names an Atmos identity explicitly, so none of them use the runner's ambient credentials.

---

### Question 3
<!-- objective: 4.1 -->

A project declares secrets in three ways: some in a SOPS file, some in an `aws/ssm` store, and one whose `store:` is
chosen with an `!exec` selector. An auditor with no cloud credentials runs `atmos secret list` without flags. What
does the `STATUS` column show?

- **a) SOPS secrets show `initialized` or `missing`, SSM secrets `unknown`, and the selector one `unresolved`** <-
- b) Every secret shows `unknown`, since both SOPS and SSM status checks wait for `--verify` and credentials
- c) SSM secrets it cannot reach show `missing`, and SOPS secrets are decrypted to confirm each stored value
- d) Nothing: the command fails, since listing must authenticate an identity before it reads declarations

> **Explanation:** `secret list` never retrieves or decrypts a value and needs no credentials by default. SOPS status
> comes from the file's cleartext key names, so it is always accurate; remote stores show `unknown` until `--verify`
> contacts them, and a selector that needs a deferred function shows `unresolved`. Unreachable remote secrets are not
> reported as `missing`, SOPS values are never decrypted, and listing does not require an identity.

---

### Question 4
<!-- objective: 5.1 fixture: q0204 -->

A team adds this file to `policy.d/` so that production applies run only at night, Berlin time:

```yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: release-window
spec:
  policies:
    night-only:
      on: component.command
      checks:
        quiet_hours:
          kind: schedule
          timezone: Europe/Berlin
          start_time: '23:00'
          end_time: '05:00'
      rule: input.command == 'apply' && !checks.quiet_hours
      action: deny
```

What happens the next time anyone runs `atmos list components`?

- **a) It fails, as do other commands, until the window is split into two checks combined with OR** <-
- b) It lists the components, and Atmos wraps the window past midnight to allow applies from 23:00 to 05:00
- c) It lists the components, but the check never matches, so every apply is denied by day and by night
- d) It lists the components, since an invalid check blocks only the `component.command` gate it is on

> **Explanation:** A `schedule` check must end after it starts, so the overnight window makes the policy invalid
> ("time window must end after start; split overnight windows") and the bundle fails to load for every command,
> including `list components`. Atmos does not wrap a window past midnight, the rule never gets to deny or allow an
> apply, and the load error is not limited to the gate the rule names. The fix is two
> checks, such as 23:00-23:59 and 00:00-05:00, combined with OR.

---

### Question 5
<!-- objective: 5.2 fixture: q0205 -->

The project's `policy.d/commands.yaml` contains:

```yaml
spec:
  policies:
    no-listing:
      on: command
      action: deny
      reason: listing is turned off in this repository
      rule: input.command_path[0] == 'list'
```

The `qa` stack has a `web` component with `vars.tier: edge`. What do `atmos list stacks --help`, `atmos list
stacks` and `atmos describe component web -s qa --query .vars.tier` produce?

- a) Help and `list stacks` both exit with 77, and `describe component` prints `edge`
- b) All three succeed, as `command_path[0]` is `atmos`, so it is never equal to `list`
- c) Help prints, `list stacks` exits with code 1, and `describe component` prints `edge`
- **d) Help prints, `list stacks` exits with code 77, and `describe component` prints `edge`** <-

> **Explanation:** Help rendering is not a command admission target, so `--help` prints normally, while running
> `list stacks` is denied with the rule's reason and the policy denial exit code `77`, not the generic error code
> `1`. `command_path` lists the command names without `atmos`, so its first element is `list` for list commands and
> `describe` for the third command, which is allowed.

---

### Question 6
<!-- objective: 1.1 -->

`atmos.yaml` sets a global `env` with `AWS_REGION: us-east-1` and defines this identity:

```yaml
auth:
  identities:
    local-emulator:
      kind: aws/ambient
      principal:
        region: us-west-2
      env:
        - key: AWS_REGION
          value: eu-north-1
```

The shell exports `AWS_REGION=ap-south-1`. What does `atmos auth exec --identity local-emulator -- printenv
AWS_REGION` print?

- a) `ap-south-1`, because a variable exported in the shell wins over all Atmos configuration
- **b) `eu-north-1`, because the identity's `env` takes precedence over all three other sources** <-
- c) `us-east-1`, because the global `env` in `atmos.yaml` is applied after identity settings
- d) `us-west-2`, because `principal.region` sets the region variables after identity `env`

> **Explanation:** For subprocesses started with an `aws/ambient` identity, identity `env` wins over the global `env`
> in `atmos.yaml`, which wins over the inherited shell environment, and identity `env` also overrides the region
> variables that `principal.region` sets. The shell value has the lowest precedence, the global `env` is not applied
> last, and `principal.region` does not override identity `env`.

---

### Question 7
<!-- objective: 5.3 -->

A `terraform.plan` policy should block any plan that deletes or replaces an RDS cluster. Its rule is:

```yaml
rule: |
  has(input.resource_changes) && input.resource_changes.exists(r,
    r.type == 'aws_rds_cluster' && r.change.actions == ['delete'])
```

A plan that replaces the cluster because its `engine` changed passes the gate. Which change to the condition fixes it?

- a) Add `|| r.change.actions == ['update']`, as Terraform records a replacement as an update
- b) Test `r.change.after == null` instead, as a replacement plans a `null` value for the resource
- **c) Test `'delete' in r.change.actions` instead of comparing the whole list with `['delete']`** <-
- d) Test the plan's console summary for the text `must be replaced`, which Atmos passes as input

> **Explanation:** A replacement's action list contains both `delete` and `create`, so a membership test catches
> deletion and replacement, while equality with `['delete']` matches only a pure deletion. A replacement is not
> recorded as `['update']`, `change.after` is `null` only for a deletion, and the rule receives the native plan JSON
> from `terraform show -json`, never a parsed console summary.

---

### Question 8
<!-- objective: 3.1 -->

A stack enables `provision.backend.enabled: true` for an `azurerm` backend that sets `use_azuread_auth: true`. The
storage account it names already exists, was created years ago with shared-key access allowed, and has no state
container yet. What does the backend provisioner do?

- a) It disables shared-key access on the existing account, then creates the missing container
- b) It stops with an error, since an Entra ID backend must not use an account that allows shared keys
- c) It changes nothing, since the provisioner skips any storage account that already exists
- **d) It applies blob data protection and creates the container, leaving shared-key access as is** <-

> **Explanation:** With `use_azuread_auth: true` the provisioner disables shared-key access only on a storage account
> it creates; an existing account keeps its setting, and Atmos applies versioning and soft delete and creates the
> missing container. It does not change the existing account's keys, refuse to continue, or skip an existing account
> whose backend is incomplete. Harden an existing account separately, for example in its Terraform module.

---

### Question 9
<!-- objective: 4.3 -->

An Azure Policy requires every Key Vault secret to carry tags and an expiration date. A store is configured as:

```yaml
stores:
  prod/kv:
    kind: azure/keyvault
    options:
      vault_url: "https://acme-prod-kv.vault.azure.net/"
      labels:
        owner: platform
      expires: 90d
```

Which TWO statements are true? (Select TWO)

- **a) `labels` are written as Key Vault secret tags, so Atmos writes can satisfy the tag requirement** <-
- b) `expires` also filters reads, so `!store` and listing skip secrets whose expiration date has passed
- **c) Each time Atmos rewrites a secret, its expiration is set to 90 days after that write** <-
- d) Changing the value to `expires: 0d` turns expiration off for this store while keeping its tags
- e) A fixed date that is already in the past, such as `2020-01-01`, makes the store fail to initialize

> **Explanation:** `labels` become secret tags and `expires` sets an expiration on every write, which is how Atmos
> writes pass such a policy; a relative value like `90d` is recalculated on each write, so a rewrite renews it. Both
> options affect writes only, so reads, existence checks, listing and deletion are unchanged. `0d` is an invalid
> duration that makes the store fail to initialize, while a past fixed date is accepted with a logged warning.

---

### Question 10
<!-- objective: 1.2 fixture: q0210 -->

`atmos.yaml` contains this identity, which wraps a corporate credential helper:

```yaml
auth:
  identities:
    vault-broker:
      kind: aws/credential-process
      credentials:
        credential_process: "aws-vault-helper export --role deploy"
        region: eu-central-1
      session:
        duration: 8h
```

What does `atmos auth validate` report?

- **a) It fails, because this kind rejects `session`: the helper owns the session lifetime** <-
- b) It passes, and Atmos passes the 8-hour duration to the helper as an extra argument
- c) It passes with a warning that `session` is ignored, and the helper's lifetime applies
- d) It passes, and Atmos re-runs the helper to keep credentials valid for 8 hours in total

> **Explanation:** An `aws/credential-process` identity is standalone: Atmos rejects `session` (as well as `via`,
> `principal` and access-key fields) on this kind with "must not define session; the credential_process command owns
> the session lifetime". Atmos neither forwards a duration to the helper nor silently ignores the setting, and it
> does not stretch credentials across re-runs; longer credentials must be configured in the helper itself.

---

### Question 11
<!-- objective: 6.1 fixture: q0211 -->

`atmos.yaml` sets `aws.security.max_findings: 50`. A pipeline exports findings for code scanning with:

```bash
atmos aws security analyze --format sarif --max-findings 0 --file findings.sarif
```

How many findings can the SARIF file contain?

- a) At most 50, because `0` tells Atmos to fall back to `aws.security.max_findings`
- b) At most 500, because `0` on the flag resets the limit to the built-in default
- c) At most 50, and findings past the limit are dropped without any log message
- **d) Every matching finding, because an explicit `0` on the flag means no limit** <-

> **Explanation:** An explicitly passed `--max-findings` wins over `aws.security.max_findings`, and `0` means
> unlimited, which the docs recommend for `json`, `sarif` and `ocsf` exports. `0` is not a request for the config
> value or the default of 500, and when a limit does cut results, Atmos logs a warning that more findings exist, so
> truncation is never silent.

---

### Question 12
<!-- objective: 3.2 -->

A team that is not yet on Atmos Auth sets `env.AWS_PROFILE` per organization, so that `!terraform.state` reads
another account's S3 state with the target component's profile. They plan to move one organization's state to an
`azurerm` backend and select its credentials the same way, with `ARM_*` variables in that organization's `env`.
What should they expect?

- **a) Only the S3 reader honors the target's `env`; `azurerm` and `gcs` reads ignore it** <-
- b) Atmos maps the target's `ARM_*` variables the same way it maps `AWS_PROFILE` for S3
- c) Every variable in the target's `env` reaches the backend reader, for any backend type
- d) No state reader honors it; only `!terraform.output` uses the target component's `env`

> **Explanation:** The target-`env` credential overlay is implemented only for the S3 backend reader, and even there
> only a whitelist of AWS credential and endpoint variables is read; the `gcs` and `azurerm` readers do not honor
> the target's `env`. Arbitrary variables are never passed to the in-process reader, and the overlay exists so that
> `!terraform.state` on S3 matches what `!terraform.output` already does through its subprocess. Atmos Auth is the
> long-term fix.

---

### Question 13
<!-- objective: 2.1 fixture: q0213 -->

A repository commits `team.env` containing `ATMOS_PROFILE=ci`, and its base `atmos.yaml` contains
`env: !include team.env`. Both `profiles/ci/` and `profiles/dev/` exist. A CI job runs `atmos terraform plan eks -s
dev` with nothing exported, and a developer runs the same command after `export ATMOS_PROFILE=dev`. Which profiles
apply?

- a) Neither run uses a profile, because the `env` section only reaches Terraform subprocesses
- b) Both runs use `ci`, because a value pinned in `atmos.yaml` beats the shell environment
- **c) The CI job uses `ci`, and the developer's run uses `dev`** <-
- d) The CI job uses `ci`, and the developer's run fails because two profile sources conflict

> **Explanation:** Atmos promotes `ATMOS_`-prefixed variables from the `env` section before it resolves the profile,
> so the included `team.env` pins `ci` for every command. An exported `ATMOS_PROFILE` (or a `--profile` flag) still
> wins over the pinned value, so the developer gets `dev` without any conflict error. The `env` section is therefore
> not limited to subprocesses for `ATMOS_` variables.

---

### Question 14
<!-- objective: 1.2 fixture: q0214 -->

A provider is configured as:

```yaml
auth:
  providers:
    corp-saml:
      kind: aws/saml
      region: eu-west-1
      url: https://acme-example.okta.com/app/amazon_aws/exk1a2b3c4/sso/saml
      driver: okta
```

An identity chains from `corp-saml`. What happens?

- a) `atmos auth validate` rejects the provider, because the driver is not one of the supported names
- **b) `atmos auth validate` passes, and a login through `corp-saml` fails with an unsupported driver error** <-
- c) Atmos normalizes `okta` to `Okta`, so validation and login both proceed with the Okta driver
- d) Atmos treats `okta` as an alias of `Browser`, so the login opens the browser flow instead

> **Explanation:** SAML driver names are case-sensitive (`Browser`, `GoogleApps`, `Okta`, `ADFS`), and Atmos checks
> an explicit driver only when the provider authenticates, so a stale driver on an unused provider cannot break other
> identities. `auth validate` therefore passes, and the login fails with "unsupported SAML driver". The value is not
> case-normalized, and an explicit but unknown driver is not mapped to another driver such as `Browser`.

---

### Question 15
<!-- objective: 5.3 -->

A privileged job runs `atmos terraform plan` for every pull request, including pull requests from forks, with
deployment credentials. The team adds a `terraform.plan` rule that requires the GitHub Actions `event` dataset and
denies when the pull request's head repository differs from the base repository. Does that make the job safe for
fork pull requests?

- a) Yes, because the rule denies the job before Terraform runs any code from the fork
- **b) No, because the rule runs after planning, so fork code already ran with those credentials** <-
- c) Yes, because the plan is evaluated in a private copy that a compromised runner cannot alter
- d) Yes, because plan rules gate every Terraform command the job runs, including `import`

> **Explanation:** A fork rule is a plan gate, not a sandbox: it runs after planning and before saved-plan apply, so
> untrusted code has already executed with the privileged credentials; such pull requests must not be planned with
> those credentials at all. Private plan copies protect against plan-path substitution, not a compromised runner, and
> plan rules govern saved-plan creation and application only; operation rules cover other lifecycle operations.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c      | 2 | a,c,e  | 3 | a      |
| 4 | a      | 5 | d      | 6 | b      |
| 7 | c      | 8 | d      | 9 | a,c    |
| 10 | a     | 11 | d     | 12 | a     |
| 13 | c     | 14 | b     | 15 | b     |
