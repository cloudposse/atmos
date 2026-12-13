# Atmos Certified Specialist - Security & Identity (ACS-SEC-001) - Practice Exam 4 - Full Exam Simulation (50 Questions)

## Exam Information

- **Time Limit:** 100 minutes
- **Passing Score:** 750/1000
- **Question Count:** 50
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 2.1 fixture: q0151 -->

The base `atmos.yaml` defines the provider `acme-sso` and the identity `platform-admin`. The project also has an
`audit` profile with two files:

```text
profiles/
  audit/
    atmos.yaml        # only metadata.description
    identities.yaml   # auth.identities.security-auditor
```

Which identities does `atmos describe config --profile=audit` show?

- **a) Both `platform-admin` and `security-auditor`** <-
- b) Only `platform-admin`, because Atmos reads only the `atmos.yaml` file of a profile
- c) Only `platform-admin`, until the profile's `atmos.yaml` imports `identities.yaml`
- d) Only `security-auditor`, because a profile's `auth` section replaces the base identities

> **Explanation:** Atmos loads every YAML file in an active profile's folder (its `atmos.yaml` first) and deep-merges
> them into the configuration, so the profile adds `security-auditor` next to the base `platform-admin`, and
> `atmos profile show audit` lists both files. Extra files are not ignored, they need no import from the profile's
> `atmos.yaml`, and maps such as `auth.identities` are merged rather than replaced.

---

### Question 2
<!-- objective: 4.2 -->

Which TWO statements about `atmos secret exec` and `atmos secret shell` are correct? (Select TWO)

- **a) Secret values reach the child process in cleartext and are not masked in its output** <-
- b) `atmos secret shell --stack=dev zsh` launches zsh instead of the default shell
- **c) A declared secret replaces an inherited OS variable that has the same name** <-
- d) Secrets are written to a temporary `.env` file whose path is exported to the child
- e) In GitHub Actions, each injected value is also appended to the `$GITHUB_ENV` file

> **Explanation:** Both commands set each resolved secret as an environment variable named after its declaration, in
> cleartext and without masking in the child's output, layered over the inherited environment so that a declared
> secret replaces an OS variable of the same name. Positional arguments before `--` are rejected by `secret shell`,
> so the shell is chosen with `--shell`. No temporary `.env` file is used, and nothing is written to `$GITHUB_ENV`:
> the values exist only in the child's environment.

---

### Question 3
<!-- objective: 5.1 fixture: q0153 -->

A project's only stack is `staging`. Its `policy.d/freeze.yaml` contains:

```yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: freeze
spec:
  policies:
    production-cli:
      on: command
      action: deny
      rule: input.stack == 'production'
```

What happens when a developer runs `atmos list stacks`?

- a) It prints `staging`, because a missing `stack` field makes the comparison false
- **b) It fails with a policy evaluation error and exit code 1** <-
- c) It is denied by `freeze/production-cli` (exit 77)
- d) It fails and prints the command input so the author can see which field is missing

> **Explanation:** The `command` input carries the command name and path but no `stack`, and reading an absent field in
> CEL is an evaluation error, which blocks the command with exit code 1; `has(input.stack) && ...` would let it pass.
> A missing field does not quietly become false, exit code 77 is reserved for denials rather than evaluation errors,
> and the error withholds the input details instead of printing them.

---

### Question 4
<!-- objective: 1.1 fixture: q0154 -->

`atmos.yaml` defines the providers `northwind-sso` (IAM Identity Center) and `gha` (`github/oidc`), the identity
`hub-admin` on `northwind-sso`, and this identity for CI:

```yaml
data-admin:
  kind: aws/assume-role
  default: true
  via:
    provider: gha
  principal:
    assume_role: arn:aws:iam::567856785678:role/DataAdmin
```

To chain `data-admin` from `hub-admin` for one component, the `prod` stack sets:

```yaml
components:
  terraform:
    app:
      auth:
        identities:
          data-admin:
            via:
              identity: hub-admin
```

What does `atmos auth validate --stack prod` report?

- a) Valid: the component's `via` block replaces the global `via` block
- **b) An error: the merged identity sets both `via.provider` and `via.identity`** <-
- c) Valid: when both are set, `via.identity` takes precedence over `via.provider`
- d) An error: a component cannot change how a global identity is chained

> **Explanation:** Component `auth` is deep-merged into the global identity key by key, so the merged `via` keeps
> `provider: gha` and gains `identity: hub-admin`, and validation requires exactly one of the two. The `via` block
> is not replaced, neither key takes precedence over the other, and a component may re-chain a global identity:
> changing `via.identity` on an identity that already uses `via.identity` validates.

---

### Question 5
<!-- objective: 5.2 fixture: q0155 -->

A policy blocks `atmos describe component` for production instances:

```yaml
    no-inspect:
      on: component.command
      match:
        labels:
          env: prod
      action: deny
      rule: input.command_path == ['describe', 'component']
```

In the `uat` stack, the `billing` component sets `metadata.labels.env: "{{ .vars.stage }}"`, and `vars.stage` is
`uat`. What does `atmos describe component billing -s uat` do?

- a) It prints the component, because the label renders to `uat`, which does not match `prod`
- b) It prints the component, because a label that is not a literal value is treated as a non-match
- **c) It fails with a policy evaluation error (exit 1), because selector labels must be literal values** <-
- d) It is denied by the `no-inspect` rule (exit 77), because an unresolved label counts as a match

> **Explanation:** Selector collection does not run templates or YAML functions, and metadata used by selectors must
> be literal, so an unresolved label produces an evaluation error that blocks the command. The template is not
> rendered first, the error is not turned into a quiet non-match, and evaluation errors do not use the denial exit
> code 77.

---

### Question 6
<!-- objective: 5.2 -->

A plan policy rejects fork pull requests and declares:

```yaml
      required_ci:
        - provider: github-actions
          schema: github-actions/v1
          dataset: event
```

A developer runs `atmos terraform plan` on a laptop, outside any CI provider, for a component the rule applies to.
What happens?

- a) The rule is skipped, because `required_ci` limits a rule to runs inside a detected CI provider
- b) The rule does not apply when its predicate is false, so the missing event is never checked
- c) Atmos supplies an empty event object, so the predicate evaluates and the plan is allowed
- **d) The command is blocked, because the required GitHub event data is unavailable outside CI** <-

> **Explanation:** Outside a detected CI provider `ci` is `null`, and `required_ci` is checked after the selector and
> before the predicate, so missing required data blocks the command, including local runs. `required_ci` does not
> make a rule CI-only, a false predicate does not bypass a missing requirement, and missing data is never replaced
> by an empty event.

---

### Question 7
<!-- objective: 5.3 -->

A team enforces native plan policies from `policy.d/` and wants Infracost estimates only in CI. A teammate suggests
adding `when: ci` to the plan policy rules as well, so that laptops skip them. Which statement is correct?

- a) Adding `when: ci` to a policy rule limits the rule to CI runs, as it does for stack hooks
- **b) Put `when: ci` on the stack hook; policy rules do not accept `when`** <-
- c) Running `atmos terraform plan --skip-hooks` locally skips both the hook and the plan policies
- d) A stack hook with `when: local` disables the plan policies locally

> **Explanation:** The `when: ci` and `when: local` conditions belong to stack hooks, such as a `kind: infracost` hook
> on `after.terraform.plan`. Native `policy.d` rules and governing `spec.hooks` definitions reject `when`, so the
> bundle would fail to load, `--skip-hooks` does not bypass plan policies, and a hook's local or CI condition never
> restricts them.

---

### Question 8
<!-- objective: 5.2 -->

A governing policy uses `on: operation` with `action: hooks` and defines its hooks in `spec.hooks`. Which TWO
statements are correct? (Select TWO)

- **a) A hook requirement with `required: true` still runs when the command is given `--skip-hooks`** <-
- **b) With `require_success: true`, a failing hook blocks the command whatever its `on_failure` says** <-
- c) A hook in `spec.hooks` installs its tools using the component's own dependency version overrides
- d) If a required-success hook fails after an apply, Atmos rolls the apply back
- e) With `--dry-run`, the selected hooks run so that their results can be previewed

> **Explanation:** Skip flags cannot suppress a requirement marked `required: true`, and `require_success: true` makes
> a hook failure block the command regardless of `on_failure`. Governing hooks use the `spec.tools` pins without
> merging component overrides, a failed post-apply hook fails the command but does not roll back the completed
> apply, and a dry run reports the selected hooks without executing them.

---

### Question 9
<!-- objective: 6.1 fixture: q0159 -->

A security team wants the results of `atmos aws security analyze` in GitHub code scanning, and a second copy in
their SIEM. Which formats fit?

- a) `--format json` for code scanning and `--format csv` for the SIEM
- b) `--format markdown --file report.md`, since markdown is what code scanning renders
- **c) `--format sarif` for code scanning and `--format ocsf` for the SIEM** <-
- d) `--format sarif` for code scanning and `--format json --source siem` for the SIEM

> **Explanation:** `sarif` emits a SARIF 2.1.0 document for GitHub code scanning and other SARIF viewers, and `ocsf`
> emits OCSF 1.4.0 Detection Findings for SIEM and security data lake ingestion. Code scanning does not ingest plain
> JSON or Markdown (the default format), and `--source` filters finding sources such as `security-hub` or
> `inspector`; it has no `siem` value.

---

### Question 10
<!-- objective: 3.1 -->

The `vpc` component's stack configuration reads values from another account with `!terraform.state`. An operator
runs `atmos terraform backend create vpc -s prod` with an identity that can create the state bucket but cannot read
other components' state. What happens to the `!terraform.state` expressions?

- **a) They are not evaluated, so backend creation needs no access to other state** <-
- b) They run first, and a missing or unreadable producer state blocks backend creation
- c) They run with the backend's `role_arn`, so that role needs read access to the producer state
- d) They run with the identity, and a denied read fails the command before the bucket is created

> **Explanation:** Manual backend create, update and delete render the component without evaluating nested
> `!terraform.state` and `!terraform.output` functions (only backend `!env` values are resolved), because provisioning
> a backend must not depend on other state. Nothing is read first, so a missing producer state cannot block the
> command, and neither the backend role nor the identity is used for those reads.

---

### Question 11
<!-- objective: 1.1 -->

Two repositories on one laptop both define an identity named `prod-admin` for different AWS accounts. The
`payments` repository sets `auth.realm: payments` in `atmos.yaml`, and its CI job exports
`ATMOS_AUTH_REALM=payments-ci`. Which statement is correct?

- a) `auth.realm` in `atmos.yaml` wins over `ATMOS_AUTH_REALM`, so CI also uses `payments`
- b) A realm value such as `Payments_Prod` is accepted, because Atmos lowercases realm names
- **c) CI uses `payments-ci`, and any realm change requires a new `atmos auth login`** <-
- d) When the realm changes, Atmos moves the cached credentials into the new realm on the next run

> **Explanation:** `ATMOS_AUTH_REALM` takes precedence over `auth.realm`, and changing the realm makes previously cached
> credentials inaccessible, so users must log in again. Realm values allow only lowercase letters, digits, `-` and `_`,
> so `Payments_Prod` is rejected rather than lowercased, and Atmos does not migrate cached credentials to a new realm.

---

### Question 12
<!-- objective: 1.2 fixture: q0162 -->

An identity is defined like this:

```yaml
    staging-ops:
      kind: aws/permission-set
      via:
        provider: corp-sso
      principal:
        name: OpsEngineer
        account:
          id: 444455556666
```

What does `atmos auth validate` report?

- a) It validates, because Atmos converts the numeric account ID to a string
- **b) It fails, because the unquoted ID is a YAML number and the account name or ID is missing** <-
- c) It validates, and `atmos auth login` then looks up the account name for the ID through SSO
- d) It validates, and the account is taken from the provider's default account at login

> **Explanation:** A permission-set identity needs `principal.account.name` (resolved through SSO) or `account.id`
> (used directly) as a string, so the unquoted number fails with "Account name or ID is required"; writing
> `id: "444455556666"` validates. The number is not converted, a string `id` is used directly without any name
> lookup, and there is no provider default account that fills in a missing account.

---

### Question 13
<!-- objective: 4.1 -->

A legacy stack reads `!store team-vault legacy common api_token`. The store is now `secret: true`, and the team has
declared `COMMON_API_TOKEN`. They run:

```shell
atmos secret import COMMON_API_TOKEN \
  --from-stack=legacy --from-component=common --from-key=api_token \
  --stack=prod --component=gateway
```

What does the command do?

- **a) It copies the value to the declaration's coordinate and leaves the legacy key as it is** <-
- b) It moves the value to the declaration's coordinate and deletes the legacy key afterwards
- c) It fails, because `--from-stack=legacy` must name a stack that exists in the project
- d) It writes the value to a local `.env` file that `atmos secret push` then uploads

> **Explanation:** Store-coordinate import works like `terraform import`: it reads the old coordinate and writes the
> value to the declaration's computed coordinate, and the source is never modified or deleted. `--from-stack` and
> `--from-component` are raw path segments transcribed from the `!store` expression, so they need not name real
> stacks or components, and the value goes straight to the declared backend rather than to a local file.

---

### Question 14
<!-- objective: 6.2 -->

A team compares `atmos aws compliance report --framework cis-aws` with `atmos aws security analyze`. How does the
compliance report count failures and compute its score?

- **a) It counts failing findings of every severity, groups them by control, and scores passing controls over all controls** <-
- b) It counts only CRITICAL and HIGH findings, the same default severity filter as `analyze`
- c) It scores passing findings over all findings returned for the standard, without grouping
- d) It counts the severities passed with `--severity` and groups the findings by account

> **Explanation:** The report queries failing findings of all five severities for the framework's standard,
> de-duplicates them by security control ID, and scores passing controls over the standard's total controls. The
> `critical,high` default belongs to `analyze`, the score is based on controls rather than findings, and the report
> command has no `--severity` flag.

---

### Question 15
<!-- objective: 3.2 -->

A repository that does not use Atmos Auth yet gives the target component an `env` section to reach its account:

```yaml
components:
  terraform:
    account-map:
      env:
        AWS_PROFILE: core-root
        AWS_STS_REGIONAL_ENDPOINTS: regional
        HTTPS_PROXY: http://proxy.internal:3128
```

Other components read it with `!terraform.state` and with `!terraform.output`. Which statement is correct?

- a) Both functions pass the whole `env` section to the AWS client that reads the state
- b) `!terraform.state` honors all three variables, and `!terraform.output` ignores `env`
- **c) `!terraform.state` honors only `AWS_PROFILE`; `!terraform.output` exports the whole `env`** <-
- d) Both functions honor only `AWS_PROFILE`, because the same whitelist applies to each

> **Explanation:** The in-process `!terraform.state` reader takes only a whitelist of credential and endpoint variables
> (such as `AWS_PROFILE`, `AWS_REGION` and `AWS_ENDPOINT_URL_S3`) from the target's `env`, and
> `AWS_STS_REGIONAL_ENDPOINTS` is intentionally not honored. `!terraform.output` runs Terraform as a subprocess and
> exports the target's entire `env` section to it, so neither "both see everything" nor "both use the whitelist" is
> right.

---

### Question 16
<!-- objective: 2.2 -->

Developers use an Atmos identity from the AWS CLI with
`credential_process = atmos aws credential-process --identity=app-sandbox`. The AWS CLI runs the helper from any
directory, so Atmos cannot find the project's `atmos.yaml`. Which TWO changes let Atmos find it? (Select TWO)

- **a) Add `--chdir=/path/to/infrastructure` before `aws credential-process` in the profile line** <-
- b) Set `AWS_CONFIG_FILE` to the path of the project's `atmos.yaml` file
- **c) Export `ATMOS_CLI_CONFIG_PATH=/path/to/infrastructure` in the shell that runs `aws`** <-
- d) Name the AWS profile after the project folder, so `aws --profile` tells Atmos where to look
- e) Export `AWS_SDK_LOAD_CONFIG=1` so that the helper loads the shared project configuration

> **Explanation:** Atmos locates `atmos.yaml` the usual way, so `--chdir` on the `credential_process` line or
> `ATMOS_CLI_CONFIG_PATH` in the shell that runs `aws` both work. `AWS_CONFIG_FILE` tells the AWS CLI where its own
> config is, so pointing it at `atmos.yaml` breaks the AWS CLI, the AWS profile name is not passed to Atmos, and
> `AWS_SDK_LOAD_CONFIG` affects AWS SDK config loading, not Atmos discovery.

---

### Question 17
<!-- objective: 1.2 -->

Security wants CloudTrail to show a predictable role session name for the `prod-deployer` identity of kind
`aws/assume-role`. Where is it set, and what does Atmos use when it is not set?

- a) `session.session_name` next to `session.duration`; AWS records an empty name without it
- b) Nowhere; Atmos always uses the SSO user's email address as the role session name
- **c) `principal.session_name`; without it Atmos uses `atmos-<identity>-<unix-time>`** <-
- d) `via.session_name` on the chained identity; the provider name is used without it

> **Explanation:** `principal.session_name` sets the STS role session name that CloudTrail records, sanitized to the
> characters STS allows, and without it Atmos generates `atmos-<identity-name>-<unix-timestamp>`. The field is not
> under `session` or `via`, the email address is not used, and the session name is never left empty.

---

### Question 18
<!-- objective: 6.3 -->

A repository has a `vendor.lock.yaml`, a `.tools/toolchain.lock.yaml` and initialized Terraform components. A team
runs `atmos sbom generate --scope dependencies`. What does the SBOM include?

- a) Only the toolchain and version-track lock evidence, because this scope drops vendored sources
- b) Terraform providers and modules plus the toolchain lock, because both scopes add Terraform evidence
- c) Modules parsed from the `.tf` files, because this scope reads Terraform without running it
- **d) Vendored sources plus toolchain and version-track evidence, without Terraform evidence** <-

> **Explanation:** Atmos-managed sources from `vendor.lock.yaml` are always included whatever the scope, and
> `--scope dependencies` adds toolchain and `versions.lock.yaml` evidence instead of Terraform evidence. Vendored
> sources are not dropped, Terraform providers and modules belong to the default `terraform` scope, and module
> inventory always comes from running the configured command's `modules -json`, not from parsing `.tf` files.

---

### Question 19
<!-- objective: 3.2 -->

A multi-account repository runs `atmos describe stacks` without `--identity`. Each stack declares its own default
identity, and components read other stacks' values with `!terraform.state`. Which credentials does each read use?

- a) The credentials already present in the shell that runs `atmos describe stacks`
- **b) The default identity of the stack that holds the target component** <-
- c) The default identity of the first stack processed, reused for every later read
- d) None, because `describe stacks` shows every state read as `(computed)` instead

> **Explanation:** Without `--identity`, a `!terraform.state` read authenticates with the target stack's own default
> identity, which is how a multi-account repository resolves cross-account values. Atmos does not fall back to the
> shell's ambient credentials or reuse one stack's identity for all, and `(computed)` appears only when a read is
> still refused in the default warn mode, not for every read.

---

### Question 20
<!-- objective: 5.4 fixture: q0170 -->

A developer ports a CEL rule to Starlark:

```yaml
    no-stack-listing:
      on: command
      engine: starlark
      action: deny
      reason: Stack listing is disabled
      rule: |
        return ctx.input.command_path == ["list", "stacks"]
```

What happens when developers run `atmos list stacks` and `atmos list components`?

- **a) Both commands fail with a policy evaluation error and exit code 1** <-
- b) `list stacks` is denied (exit 77) and `list components` runs
- c) Both commands run, because a missing attribute is `None`, which counts as `False`
- d) Both fail before evaluation, because Atmos rejects the bundle as an invalid policy

> **Explanation:** Starlark rules read Atmos data by dictionary indexing, such as `ctx.input["command_path"]`, so
> attribute access is an evaluation error for every command it runs on, and evaluation errors block with exit code 1.
> With indexing, the rule would deny `list stacks` with exit code 77 and allow `list components`. A missing attribute
> is not converted to `None` or `False`, and the bundle itself loads; the failure happens during evaluation.

---

### Question 21
<!-- objective: 4.2 fixture: q0171 -->

`team-secrets` is a `secret: true` `aws/ssm` store. The `prod` stack contains:

```yaml
    billing-api:
      secrets:
        vars:
          POSTGRES:
            store: team-secrets
      vars:
        db_user: !secret POSTGRES | query ".username"
```

What does `atmos describe component billing-api -s prod` do on a laptop without AWS credentials?

- a) Prints `<MASKED>` for `db_user`, because `| query` is accepted as an alias of `| path`
- b) Prints the whole masked secret, because unknown modifiers after `!secret` are ignored
- c) Prints `<MASKED>`, and the bad modifier is only reported when Terraform plans the component
- **d) Fails when the stack is processed, because `!secret` accepts `| path`, not `| query`** <-

> **Explanation:** `!secret` accepts the modifiers `| path`, `| raw` and `| default`, and `| query` belongs to `!store`,
> so the stack fails with "expected path, raw, or default option" before any backend is contacted; `| path ".username"`
> would print `<MASKED>`. There is no alias, unknown modifiers are not ignored, and the error is not deferred to plan
> time.

---

### Question 22
<!-- objective: 3.3 -->

A read-only role for an SSM store should be as narrow as possible. The store's `SecureString` parameters are
encrypted with a customer managed KMS key. Which operations need `kms:Decrypt` on that key?

- a) Every SSM call, including existence checks and listing keys under a path
- b) None, because Atmos reads `SecureString` parameters without decrypting them
- c) Only listing keys, which the write role performs when it checks for existing values
- **d) Reading values (for example with `!store`), but not existence checks or key listing** <-

> **Explanation:** The SSM store reads values with decryption enabled, so reads need `kms:Decrypt`, while existence
> checks and key listing call SSM with decryption disabled and need no access to the key. Not every call decrypts,
> value reads do decrypt, and listing is a read operation that never decrypts.

---

### Question 23
<!-- objective: 2.2 -->

A developer's AWS SSO session for the identity `app-sandbox` has expired. Running `aws s3 ls --profile app-sandbox`,
which uses `atmos aws credential-process`, fails at once. What should the developer do?

- a) Run `aws sso login --profile app-sandbox`, then retry
- b) Retry and watch stderr, where Atmos prints a device code while the `aws` command waits
- **c) Run `atmos auth login --identity=app-sandbox`, then retry the `aws` command** <-
- d) Wait, because the AWS CLI keeps retrying the helper until the browser login completes

> **Explanation:** The AWS CLI captures the helper's stderr, so Atmos prompts only when stdin and stderr are terminals
> and otherwise fails fast with a hint; logging in with `atmos auth login` first and retrying fixes it. Atmos keeps its
> own SSO token cache, so `aws sso login` does not help, no device code is shown while the `aws` command waits, and the
> AWS CLI does not retry the helper.

---

### Question 24
<!-- objective: 1.3 -->

A team targets Azure Government (GCC High) with an `azure/interactive` provider. Which `spec.cloud_environment`
value is valid?

- **a) `usgovernment`** <-
- b) `AzureUSGovernment`
- c) `gcchigh`
- d) `us-gov`

> **Explanation:** `cloud_environment` accepts exactly `public` (the default), `usgovernment` (Azure Government and GCC
> High) and `china`, and it selects the login endpoint, token scopes, blob storage suffix and portal URL. The Azure
> CLI cloud name, a separate GCC High value and other spellings fail `atmos auth validate` with an unknown
> `cloud_environment` error instead of falling back to `public`.

---

### Question 25
<!-- objective: 5.4 -->

An engineer wants to see why a Terraform plan in `prod` is blocked by policy, without changing what the command does.
Which statement about `--explain` is correct?

- a) It evaluates the policies and reports the outcome without running the command
- b) It prints each rule outcome together with the input values that the rule matched
- **c) It adds diagnostics on stderr while the command runs and is enforced as usual** <-
- d) It applies only to the top-level command, so nested Atmos runs need their own flag

> **Explanation:** `--explain` (or `ATMOS_EXPLAIN`) reports reached gates, rule outcomes, selector exclusions and hook
> and approval decisions on stderr while preserving normal execution, enforcement and stdout. It is not a preview flag
> (combine it with `--dry-run` where supported), it never prints input values or function arguments, and Atmos
> exports `ATMOS_EXPLAIN=true` to the processes it starts so nested Atmos commands explain too.

---

### Question 26
<!-- objective: 6.4 -->

A release job runs `atmos artifacts sign builds/api:2.4.0 --repository=shared`. What happens?

- a) Atmos resolves `2.4.0` to its current digest and signs that digest
- **b) The command fails, because sign accepts only `name@sha256:<digest>` references** <-
- c) Atmos signs the artifact and rewrites its manifest with the embedded signature
- d) The command fails, because only the content digest of the files can be signed

> **Explanation:** Signing must bind to an immutable subject, so `atmos artifacts sign` accepts only digest references
> and rejects `name:version`. The digest can be the repository-resolved digest or the Record digest, which select the
> same subject, and signing stores evidence beside the artifact without changing the artifact or any of its digests.

---

### Question 27
<!-- objective: 4.4 -->

Which TWO statements about `!store` and `!store.get` are correct? (Select TWO)

- **a) `!store.get` takes only a store name and a key, with no stack or component argument** <-
- **b) The stack and component arguments of `!store` are raw key segments that need not name a real stack** <-
- c) `!store.get` resolves a key that does not start with `/` relative to the current stack
- d) The four-argument form is `!store <store> <component> <stack> <key>`
- e) `!store` returns a value only for components that already have applied Terraform state in the target stack

> **Explanation:** `!store.get` takes exactly two positional arguments and adds no stack or component, and the stack and
> component arguments of `!store` are only segments of the key path (legacy values often use segments that are not
> real stacks or components). `!store.get` never adds the current stack, the four-argument order is store, stack,
> component, key, and `!store` reads the store, not Terraform state.

---

### Question 28
<!-- objective: 1.3 -->

A team adds a `github/oidc` provider so that pipelines can assume an AWS role without long-lived keys. Which
statement is correct?

- **a) It works only in GitHub Actions jobs that grant `permissions: id-token: write`** <-
- b) It works in any GitHub Actions job, because every runner can request an OIDC token
- c) It works with the repository `GITHUB_TOKEN` secret in place of `id-token: write`
- d) It works on a laptop after `gh auth login`, which supplies the OIDC request token

> **Explanation:** The provider requires `GITHUB_ACTIONS=true` and the runner's OIDC request variables, which GitHub
> provides only when the job has `id-token: write`; outside GitHub Actions it fails with an error that OIDC is only
> available there. A job without that permission gets no request variables, and neither the `GITHUB_TOKEN` secret
> nor a local `gh auth login` supplies them.

---

### Question 29
<!-- objective: 2.3 -->

A developer's `~/.docker/config.json` maps `210987654321.dkr.ecr.eu-west-1.amazonaws.com` to the `ecr-login`
credential helper in `credHelpers`. They run `atmos aws ecr login` for that registry with an Atmos identity. What
happens?

- a) Atmos replaces the `credHelpers` entry with a static token from the identity
- b) Atmos passes the identity's credentials to `docker-credential-ecr-login`
- **c) Atmos writes nothing for it, and Docker keeps calling the helper with its own credentials** <-
- d) The login fails, because Atmos cannot write while a helper owns the registry

> **Explanation:** A helper that fetches registry credentials itself cannot store them, so Atmos prints a note, writes
> nothing for that registry, and the login succeeds. Docker then calls `docker-credential-ecr-login`, which uses the
> AWS credentials in Docker's own environment rather than the Atmos identity; to use the identity, run Docker under
> `atmos auth exec` or `atmos auth shell`, or remove the `credHelpers` entry.

---

### Question 30
<!-- objective: 4.3 fixture: q0180 -->

The `atmos.yaml` defines a store with a mistyped kind:

```yaml
stores:
  platform/params:
    kind: aws/parameter-store
    options:
      region: ap-southeast-2
```

In the `prod` stack, `frontend` uses no store, and `backend` sets
`vpc_id: !store platform/params prod network vpc_id`. What do `atmos describe component frontend -s prod` and
`atmos describe component backend -s prod` do?

- **a) `frontend` works with a warning; `backend` fails with `store not found`** <-
- b) Both fail, because one invalid store aborts configuration loading
- c) Both work, because Atmos treats the unknown kind as `aws/ssm`
- d) `frontend` works; `backend` resolves `vpc_id` to `null` with a warning

> **Explanation:** A store that cannot be built is skipped with "Skipping store: no backend registered for this kind"
> and left out of the registry, so stacks that do not use it process normally, and only a function that references it
> fails with `store not found`. One bad store does not abort configuration loading, an unknown kind is not mapped to
> `aws/ssm`, and the reference fails rather than resolving to `null`.

---

### Question 31
<!-- objective: 1.4 fixture: q0181 -->

A CI job should validate only the auth of the `payments` component, so it runs
`atmos auth validate --component payments`. What happens?

- a) It validates the merged auth of `payments` in every stack that defines it
- b) It validates the identities that `atmos.yaml` assigns to the `payments` component
- c) It ignores `--component` and validates only the global `atmos.yaml` configuration
- **d) It fails with `--component requires --stack`, without validating anything** <-

> **Explanation:** `--component` (alias `-c`) only narrows scoped validation, which needs `--stack`, so the command
> fails with exit code 1; `atmos auth validate --stack prod --component payments` validates the merged auth of that
> component across component types in that stack. It does not search every stack, does not read component identities
> from `atmos.yaml`, and the flag is not silently ignored.

---

### Question 32
<!-- objective: 5.5 fixture: q0182 -->

`schemas/opa/gateway/private.rego` contains:

```rego
package atmos

deny[msg] {
  input.vars.public_endpoint == true
  msg := "gateway endpoints must stay private in prod"
}
```

The `gateway` component in `prod` sets `public_endpoint: false`. What does
`atmos validate component gateway -s prod --schema-path gateway/private.rego --schema-type opa` report?

- **a) An `invalid Rego policy` error, because Atmos queries `data.atmos.errors`** <-
- b) Success, because the `deny` rule produces no message for this component
- c) `OPA policy violations detected`, since `deny` is undefined here
- d) Success, because `--schema-path` files may use any rule name

> **Explanation:** Atmos evaluates `data.atmos.errors`, so a policy must be in `package atmos` and put its messages in
> a rule named `errors`; with only `deny`, the query is undefined and validation fails with `invalid Rego policy` even
> though no condition matched. An undefined result is not treated as success or as a violation, and `--schema-path`
> does not change the fixed query.

---

### Question 33
<!-- objective: 2.3 -->

An `azure/acr` integration sets `spec.registry.tenant_id` to a partner's tenant, where the developer is a guest.
Which providers can the integration's identity use for this login?

- a) Any Azure provider kind, because `tenant_id` makes Atmos sign in to the partner tenant
- b) `azure/oidc` only, because a federated token is accepted by any Entra tenant
- **c) Only `azure/device-code` or `azure/interactive` providers, through the cached sign-in** <-
- d) Any kind, because Atmos ignores `tenant_id` and uses the provider's own tenant

> **Explanation:** For another tenant, Atmos gets a new token from the identity's cached sign-in, which only the
> `azure/device-code` and `azure/interactive` providers keep. With `azure/cli` or `azure/oidc` providers the login
> fails instead of exchanging a token from the wrong tenant, and `tenant_id` is used, not ignored.

---

### Question 34
<!-- objective: 4.3 -->

Through Atmos, a team stores three values in a `secret: true` `aws/ssm` store: the string `s3cr3t`, a map with
`user` and `pass` keys, and an empty string. An ECS task reads the parameters directly. Which statement about the
stored values is correct?

- a) Every value is JSON-encoded, so ECS reads `"s3cr3t"` with the quotes
- b) Every value is written verbatim, including the map, which is flattened to `key=value` lines
- c) The empty string is written as a zero-length `SecureString` parameter
- **d) The string is written verbatim; the map and the empty string are JSON-encoded** <-

> **Explanation:** A secret SSM store writes strings verbatim as `SecureString`, so AWS-native consumers read the exact
> bytes, while maps, lists and empty strings stay JSON-encoded because SSM rejects zero-length values. Strings are not
> quoted, maps are not flattened, and an empty string cannot be stored as a zero-length parameter.

---

### Question 35
<!-- objective: 1.4 -->

A cleanup job in CI, with no terminal, runs `atmos auth logout ci-deployer --keychain`. What happens?

- a) Keychain credentials and session data are deleted without a prompt, since there is no terminal
- **b) It fails and asks for `--force`, and no credentials or session data are removed** <-
- c) It skips the keychain but still clears the session data
- d) It deletes the keychain entries only when `--dry-run` is also given to bypass the prompt

> **Explanation:** `--keychain` requires confirmation, and without a terminal and without `--force` the command fails
> with a hint to use `--force` before any cleanup runs, so even session data stays. It never deletes silently, it does
> not fall back to a session-only logout, and `--dry-run` previews without deleting anything; CI uses
> `--keychain --force`.

---

### Question 36
<!-- objective: 5.5 fixture: q0186 -->

The `release` component in `prod` has a `settings.validation` entry for this OPA policy:

```rego
package atmos

errors["prod changes need a CHANGE_TICKET environment variable"] {
  not input.process_env.CHANGE_TICKET
}
```

`atmos validate component release -s prod` fails when `CHANGE_TICKET` is unset and passes when it is exported. While
debugging, `atmos describe component release -s prod --query .process_env` prints `null`. Why?

- a) `process_env` is a stack section, and nobody declared it in the `release` component
- b) The policy must read `input.env` instead
- c) `--query` cannot read keys that start with `process_`, so the result is always `null`
- **d) Atmos adds `process_env` to the component only while it validates it** <-

> **Explanation:** Atmos injects the process environment as `process_env` when it validates a component, so OPA and
> JSON Schema policies can see it, but `describe component` does not show it. It is not a section you declare in
> YAML, `input.env` is the component's own `env` section, and `--query` reads any key. Callers control the
> environment, so such checks are guardrails rather than a security boundary.

---

### Question 37
<!-- objective: 5.4 -->

Which TWO statements about the `atmos policy` commands are correct? (Select TWO)

- **a) They read `policy.d/` without loading `atmos.yaml` and do not enforce command admission on themselves** <-
- **b) `atmos policy test` evaluates supplied fixtures and never collects live CI facts or reviews** <-
- c) `atmos policy check` re-collects current PR reviews to re-evaluate a pending approval
- d) `atmos policy list` resolves remote policy libraries and runs each predicate to show its result
- e) A denying `on: command` rule that matches `policy` also blocks `atmos policy list`

> **Explanation:** The policy commands are offline authoring tools that read the literal documents from `policy.d/` or
> `ATMOS_POLICY_DIR`, and they skip admission on themselves so a broken or denying bundle can still be inspected;
> `policy test` uses only the supplied fixtures, with no network calls or hook execution. `policy check` validates the
> bundle without collecting reviews, `policy list` neither resolves remote libraries nor runs predicates, and a
> command rule cannot block these commands.

---

### Question 38
<!-- objective: 5.6 fixture: q0188 -->

The `atmos.yaml` contains:

```yaml
schemas:
  ownership:
    schema: schemas/ownership.json
    matches:
      - teams/*.yaml
```

`schemas/ownership.json` requires an `owner` field, and `teams/payments.yaml` has none. Which statement is correct?

- a) `atmos validate stacks` also fails, because it runs every `schemas` entry
- b) `atmos validate schema` checks only `ownership`; `atmos.yaml` needs its own `schemas.config` entry
- c) `atmos validate schema config` fails, because it runs the `ownership` entry too
- **d) `atmos validate schema` fails on `payments.yaml`; `validate stacks` passes** <-

> **Explanation:** `atmos validate schema` runs every custom entry plus the built-in `config` entry, so it reports the
> missing `owner` and also validates `atmos.yaml`, while `atmos validate stacks` runs none of these entries. The
> built-in entry needs no configuration, and `atmos validate schema config` (or `atmos validate config`) runs only that
> entry, so it passes.

---

### Question 39
<!-- objective: 1.5 -->

A GitHub Actions step runs `atmos auth env --identity ci-deployer --format=github` without `--output-file`. What
does it do?

- **a) Writes `KEY=value` lines to the file in `$GITHUB_ENV` for later steps** <-
- b) Prints `::set-output` commands to stdout for the runner to capture
- c) Writes the variables to `$GITHUB_OUTPUT` as outputs of the current step
- d) Prints `export KEY='value'` lines, since `GITHUB_ENV` is only a fallback

> **Explanation:** With `--format=github` and no `--output-file`, Atmos writes `KEY=value` lines (heredoc syntax for
> multiline values) to the file named by `$GITHUB_ENV`, with credential file permissions, so later steps see the
> variables. It does not print workflow commands or write step outputs, and when neither `GITHUB_ENV` nor
> `--output-file` is set the command fails instead of falling back to stdout.

---

### Question 40
<!-- objective: 1.4 -->

At the end of the day, a developer runs `atmos auth logout dev-admin` without `--keychain`. Which THREE statements
are correct? (Select THREE)

- **a) Session data such as AWS SSO tokens and temporary credentials is cleared** <-
- **b) Keychain credentials such as IAM user access keys are preserved** <-
- **c) The browser session with the identity provider stays signed in** <-
- d) Credentials that other tools wrote to `~/.aws/credentials` are deleted too
- e) The `dev-admin` identity is removed from `atmos.yaml` until it is added again
- f) Every other identity that uses the same provider is logged out as well

> **Explanation:** A default logout clears session data and keeps keychain credentials for a fast next login, and it
> does not sign you out of the identity provider's web session, which is a separate manual step. Credentials stored
> outside Atmos and the configuration in `atmos.yaml` are never removed, and other identities of the same provider are
> not affected (that is what `--provider` is for).

---

### Question 41
<!-- objective: 1.5 -->

A provider sets `console.session_duration: 4h`. An engineer runs
`atmos auth console --identity prod-viewer --duration 2h --print-only` and pastes the URL into a browser 30 minutes
later. What happens?

- a) The console opens for 4 hours, because the provider setting overrides `--duration`
- **b) The URL has expired: the sign-in token is valid for 15 minutes, whatever the session length** <-
- c) The console opens for 2 hours, because the URL stays valid for the session duration
- d) The console opens for the identity's `session.duration`, which governs console sessions

> **Explanation:** The AWS sign-in token in the generated URL must be used within 15 minutes, a limit AWS enforces and
> Atmos cannot configure. Separately, the console session length comes from `--duration` when it is given, otherwise
> from `console.session_duration`, otherwise 1 hour, so the flag beats the provider setting, and `session.duration`
> governs CLI credentials rather than console sessions.

---

### Question 42
<!-- objective: 1.6 -->

A component's auth defines two identities, `core-network` and `prod-network`, both with `required: true` and
neither marked `default`. A CI job with no terminal runs `atmos terraform plan` for it without `--identity`. What
happens?

- **a) The run fails with a no-default-identity error; neither identity becomes primary** <-
- b) `core-network` becomes primary because it is the first required identity listed
- c) Both identities are authenticated, and `AWS_PROFILE` is left unset for Terraform
- d) The run fails, because only one identity in a component may set `required: true`

> **Explanation:** `required` only auto-authenticates identities as secondaries, and the primary comes from
> `--identity` or the default identity, so with neither the run fails with the no-default-identity error. No required
> identity is promoted to primary in its place, the run does not continue without a primary profile, and several
> identities may be required at once.

---

### Question 43
<!-- objective: 4.4 -->

A component reads a database password with `!store.get shared-params /prod/db/password` from a plain SSM store that
is not marked `secret: true`. How does the value appear in `atmos describe component` output?

- a) Masked, because every value read through a store is registered with the masker
- b) Masked, because SSM keeps `SecureString` values encrypted with KMS
- **c) In cleartext, unless it happens to match a mask pattern or literal** <-
- d) Masked once `settings.terminal.mask.enabled: true` is set in `atmos.yaml`

> **Explanation:** `!store` and `!store.get` return values in cleartext without registering them with the masker, so
> only a matching pattern or literal would hide one; sensitive values belong in a `secret: true` store read with
> `!secret`, which masks them automatically. Masking follows the secret registry, not the backend's encryption, and
> `settings.terminal.mask.enabled` (already `true` by default) masks only registered secrets, patterns and literals.

---

### Question 44
<!-- objective: 1.7 -->

A Leapp session shows Provider `northwind`, Session `shared-services`, Identity `PlatformEngineer` and Named Profile
`northwind-shared`. When migrating it to Atmos Auth, which mapping is correct?

- a) `northwind-shared` becomes `principal.name`, and `PlatformEngineer` the identity key
- b) `PlatformEngineer` becomes the provider name, and `shared-services` the permission set
- c) Each Leapp session gets its own `aws/iam-identity-center` provider in `auth.providers`
- **d) `northwind-shared` is the identity key, and `PlatformEngineer` goes in `principal.name`** <-

> **Explanation:** The Leapp provider becomes one `aws/iam-identity-center` provider, the session's account becomes
> `principal.account.name`, the Leapp Identity is the permission set in `principal.name`, and the Named Profile becomes
> the identity's key under `auth.identities`. The Named Profile is not the permission set, the Leapp Identity is not a
> provider, and all identities share one provider through `via.provider`.

---

### Question 45
<!-- objective: 5.6 -->

A CI job runs `atmos terraform apply` with `TF_CLI_ARGS="-var replicas=3"`. An OPA policy for the component must
check that value. Which statement is correct?

- a) The value is the string `"3"`, because environment variables always arrive as strings
- **b) `input.env_tf_cli_vars.replicas` is the number 3, separate from `tf_cli_vars`** <-
- c) It is merged into `input.tf_cli_vars` with the `-var` values
- d) Only the raw `env_tf_cli_args` list is provided, so the policy must parse it itself

> **Explanation:** Variables from `TF_CLI_ARGS` appear in `env_tf_cli_vars`, converted to numbers, booleans or objects
> when possible, and the raw arguments in `env_tf_cli_args`; both sections exist only when `TF_CLI_ARGS` is set. They
> are not left as strings, they are kept apart from the command-line `-var` values in `tf_cli_vars`, and the parsed
> map is provided in addition to the raw list.

---

### Question 46
<!-- objective: 5.2 -->

A rule uses `action: require_approval` with a `github-actions` approval requirement in Native CI. Which THREE
statements are correct? (Select THREE)

- **a) `reviewers` lists individual GitHub logins; organization and team names are rejected** <-
- **b) Only each reviewer's latest decisive review counts, and it must approve the current head** <-
- **c) The job needs only `contents: read` and `pull-requests: read` with `GITHUB_TOKEN`** <-
- d) A satisfied approval overrides a `deny` from another rule for the same command
- e) An outstanding approval pauses the job until a designated reviewer approves the PR
- f) A comment-only review from a designated reviewer counts as an approval

> **Explanation:** Requirements name unique user logins with a `minimum` no larger than the list, and Atmos counts the
> latest decisive review per login, which must be `APPROVED` for the current head and not from the PR author. Reading
> reviews needs only read scopes with `GITHUB_TOKEN`. Approval cannot override another policy's denial, an outstanding
> approval fails the current command (rerun the job after the review), and comment-only reviews never grant approval.

---

### Question 47
<!-- objective: 1.7 fixture: q0197 -->

A project's `atmos.yaml` imports the central auth configuration, which a Git submodule provides:

```yaml
import:
  - "shared/auth/platform-auth.yaml"
```

A new developer has not initialized the submodule, so the file is missing. What does `atmos auth validate` report
in that checkout?

- a) It fails with an import error until the submodule is initialized
- b) It reports the missing import as an auth error, while other commands only warn
- **c) It warns about the import and reports the configuration as valid, with no identities** <-
- d) It reports the configuration as valid, using the identities of the last successful import

> **Explanation:** A string import is optional: when it cannot be resolved, Atmos logs `failed to resolve import` and
> continues with an empty `auth` section and exit code 0, so `atmos auth validate` has nothing to reject and a later
> `atmos auth login` finds no identity. Nothing fails until the file exists, auth validation does not check imports,
> and no earlier copy is reused. To make central auth mandatory, use an object entry with `skip_if_missing: false`,
> which aborts configuration loading.

---

### Question 48
<!-- objective: 6.4 -->

The global `artifacts.verification` sets `require_signature: true` and trusts the release workflow identity. The
`vendor-mirror` repository adds its own `trusted_identities` and sets `verification.require_signature: false`. What
happens when the team uses an artifact command on that repository?

- a) The two trust lists merge, so a signature from either signer is enough
- **b) The command rejects the repository, which cannot weaken `require_signature`** <-
- c) The repository setting wins, so artifacts from `vendor-mirror` need no signature
- d) Atmos logs a warning and applies the global `require_signature: true` instead

> **Explanation:** A repository can add requirements but never weaken the global policy, so `require_signature: false`
> under a global `true` is an invalid artifact configuration that the artifact commands reject. When both levels define
> trust, an artifact must satisfy both trust sets rather than a merged list, the repository does not override the
> global setting, and the weakening is an error, not a warning.

---

### Question 49
<!-- objective: 1.7 -->

After `atmos auth login --identity dev-admin`, a developer opens a new terminal and runs a plain `aws s3 ls`, which
finds no credentials. Why?

- a) `atmos auth login` writes a `[profile dev-admin]` block to `~/.aws/config` only after a shell restart
- b) The credentials were written to `~/.aws/atmos`, which the AWS CLI does not read
- c) The login wrote `~/.aws/credentials`, but `AWS_PROFILE` must be set to `default`
- **d) Atmos keeps credentials in its own files, used only by processes given its AWS variables** <-

> **Explanation:** Atmos deliberately never writes `~/.aws/credentials` or `~/.aws/config`; it stores credentials in
> Atmos-managed files under its XDG config directory, and only processes that inherit `AWS_SHARED_CREDENTIALS_FILE`,
> `AWS_CONFIG_FILE` and `AWS_PROFILE` (from `atmos auth exec`, `shell`, `env` or Terraform runs) use them. This keeps
> developers' own profiles intact and keeps tools in a shell from being signed in by accident; `~/.aws/atmos` is a
> legacy path that only triggers a warning.

---

### Question 50
<!-- objective: 3.3 -->

A CI job exports static `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` for a legacy tool and runs on an EC2 runner
with an instance profile. Terraform runs through Atmos with an `aws/assume-role` identity, and the AWS provider's
`assume_role` targets a per-account role. Which credentials does the provider start that role chain from?

- a) The static keys exported in the job, which take precedence over any profile
- **b) The identity's credentials, through the `AWS_PROFILE` and files that Atmos sets** <-
- c) The instance profile, which Atmos keeps as a fallback if the identity profile fails
- d) None, because the provider's role replaces the identity and needs no trust from it

> **Explanation:** For a non-ambient AWS identity, Atmos sets `AWS_PROFILE`, `AWS_SHARED_CREDENTIALS_FILE` and
> `AWS_CONFIG_FILE` to its managed files, clears static and IRSA credential variables, and sets
> `AWS_EC2_METADATA_DISABLED=true`, so the provider's `assume_role` chains from the identity. The static keys are
> removed, the instance profile is not a fallback, and each per-account role must trust the identity's role.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a | 2 | a,c | 3 | b |
| 4 | b | 5 | c | 6 | d |
| 7 | b | 8 | a,b | 9 | c |
| 10 | a | 11 | c | 12 | b |
| 13 | a | 14 | a | 15 | c |
| 16 | a,c | 17 | c | 18 | d |
| 19 | b | 20 | a | 21 | d |
| 22 | d | 23 | c | 24 | a |
| 25 | c | 26 | b | 27 | a,b |
| 28 | a | 29 | c | 30 | a |
| 31 | d | 32 | a | 33 | c |
| 34 | d | 35 | b | 36 | d |
| 37 | a,b | 38 | d | 39 | a |
| 40 | a,b,c | 41 | b | 42 | a |
| 43 | c | 44 | d | 45 | b |
| 46 | a,b,c | 47 | c | 48 | b |
| 49 | d | 50 | b | | |
