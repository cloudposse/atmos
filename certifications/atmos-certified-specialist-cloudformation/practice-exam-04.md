# Atmos Certified Specialist - CloudFormation (ACS-CFN-001) - Practice Exam 4 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

The `reports` CloudFormation component sets no `region` in any manifest it inherits from. Its stack manifest
contains:

```yaml
components:
  aws/cloudformation:
    reports:
      stack_name: dev-reports
      path: template.yaml
      env:
        AWS_REGION: eu-west-1
```

The active identity resolves to region `us-east-2`. In which region does
`atmos aws cloudformation apply reports -s dev` create the stack?

- a) `eu-west-1`, because the component's `env` block is the most specific region setting
- b) `eu-west-1`, because Atmos exports `env` to the `aws cloudformation` CLI process it runs
- c) None: Atmos stops before authenticating, because the stack configuration resolves no region
- **d) `us-east-2`: the `env` entry does not select the region, and Atmos warns that it is ignored** <-

> **Explanation:** Atmos resolves the region from the component's `region`, then the active identity's region, then
> the AWS SDK default chain. It builds the SDK client in-process from the identity and runs no `aws` CLI, so an
> `AWS_REGION` entry in the component's `env` block never selects the region; Atmos only warns when it differs from the
> resolved one. A missing stack-level region is not an error, because the identity and the SDK chain come next.

---

### Question 2
<!-- objective: 5.2 -->

A platform team adds `atmos aws cloudformation watch` to its incident runbooks. Which THREE statements about `watch`
are true? (Select THREE)

- **a) It can attach to a stack update that was started from the AWS Console or by another pipeline** <-
- b) It fails with an error when the stack has no operation in progress
- **c) When the last operation of the stack has already finished, it returns without waiting** <-
- d) Pressing Ctrl+C while it streams cancels the stack update in CloudFormation
- **e) With `--all`, `--stack` is an optional filter and components are processed in dependency order** <-
- f) It reads the component's local template, provisioning its `source` first, before it attaches to the stack

> **Explanation:** `watch` streams the events of an existing operation until it reaches a terminal status, whoever
> started it, and an operation that has already finished is accepted at once instead of being an error. Bulk
> selection turns `--stack` into an optional filter and keeps dependency order. Ctrl+C only stops Atmos from waiting
> and does not cancel the update in AWS, and `watch` acts on the deployed stack by name, so it never loads the local
> template or provisions a `source`.

---

### Question 3
<!-- objective: 1.2 fixture: q0123 -->

A team moving from Rain keeps two parameter files: `params/staging.json`, an AWS CLI parameter array
(`[{"ParameterKey": ..., "ParameterValue": ...}]`), and `params/rain-config.yaml`:

```yaml
Parameters:
  Environment: staging
  RetentionDays: "14"
Tags:
  owner: messaging
```

How should the stack manifests reuse these files as `parameters`?

- a) Reshape the JSON array into a name-to-value map with a YQ expression, and include the Rain file whole, since Atmos unwraps its `Parameters`
- b) Include the JSON array as-is, and include the Rain file whole, since Atmos detects a Rain config file and unwraps its `Parameters`
- **c) Include the JSON array as-is, and select the Rain section with `!include ../../params/rain-config.yaml .Parameters`** <-
- d) Read both files with `!include.raw`, because `parameters` takes the content of a parameter file as one string

> **Explanation:** `parameters` accepts the AWS CLI list form directly, so `!include ../../params/staging.json` works
> without reshaping. Atmos does not detect Rain config files: including the whole file makes `Parameters` and `Tags`
> two parameters with map values, which fails with "parameter values must be scalars or lists, got a map", so you
> select `.Parameters` (and `.Tags` for `tags`) with a YQ expression. `!include.raw` returns a string, which is not a
> valid `parameters` shape.

---

### Question 4
<!-- objective: 2.2 -->

Before a change window, a reviewer creates a named change set for `vpc` in `prod` and wants to review it together
with any others on the stack. Which TWO statements about `changeset create` and `changeset list` are correct?
(Select TWO)

- a) `changeset list` also shows the temporary change sets that earlier `plan` runs created for the stack
- **b) `changeset create` prints the predicted changes, the same summary `diff` shows, and the name of the kept change set** <-
- c) `changeset create` prints only the change set ARN, so `changeset list` is needed to see the predicted changes
- **d) `changeset list vpc -s prod` prints one line per change set of that stack, or one line saying there are none** <-
- e) `changeset list` with no component and no selection flags lists every change set in the account and region

> **Explanation:** `changeset create` shows the predicted changes with the same summary as `diff` and, when the change
> set is kept, prints its name for a later `changeset execute`. `changeset list` queries the component's own stack and
> prints the name, status and description of each change set, or a single "no changesets" line. The change sets that
> `plan` and `diff` create are deleted after rendering, so they are not listed, and `list` needs a component or a
> selection flag rather than scanning the whole account.

---

### Question 5
<!-- objective: 5.1 -->

An engineer edits `components/cloudformation/queue/template.yaml` to raise `VisibilityTimeout`, commits the change
without deploying it, and runs `atmos aws cloudformation drift detect queue -s prod`. Nobody changed the live queue.
What does the drift check report?

- a) `DRIFTED`, with the queue `MODIFIED`, because drift detection compares live resources with the local template
- b) `DRIFTED`, after Atmos downloads the component `source` and renders the local template for the comparison
- **c) No drift, because CloudFormation compares the live queue with the template of the deployed stack** <-
- d) An error, because the local template no longer matches the deployed one and has to be applied first

> **Explanation:** `drift detect` and `drift describe` act on the deployed stack by name: Atmos does not load, render
> or provision the local template for them. CloudFormation compares the live resources with the template and
> parameters stored in the deployed stack, so an unapplied local edit is neither drift nor an error. Use `plan` or
> `diff` to preview a local template change.

---

### Question 6
<!-- objective: 4.1 fixture: q0126 -->

A CI pipeline, where stdin is not a terminal, runs these two commands without `--auto-approve`:

```shell
atmos aws cloudformation stackset update guardrails -s org
atmos aws cloudformation stackset instances guardrails -s org
```

What happens?

- a) Both run, because Atmos skips the confirmation prompt when stdin is not a terminal
- **b) `stackset update` fails, asking for `--auto-approve`; `stackset instances` runs, as it changes nothing** <-
- c) Both fail with a confirmation error until `--auto-approve` is added to each of the two commands
- d) Both run, because the `stackset` verbs default `--auto-approve` to true, the same as `deploy`

> **Explanation:** `stackset create`, `update` and `delete` ask for confirmation, and without a terminal and without
> `--auto-approve` they fail with a confirmation-required error before changing anything. `stackset instances` only
> reads the instance list, never asks, and does not even accept `--auto-approve`. Only `deploy` defaults
> `--auto-approve` to true, and the prompt is never skipped silently.

---

### Question 7
<!-- objective: 2.1 -->

A security reviewer asks the team to run `cfn-lint` on every CloudFormation template before deployment. What is the
documented way to do it with Atmos?

- a) Run `atmos aws cloudformation validate`, which runs a bundled `cfn-lint` before calling the API
- b) Run `atmos aws cloudformation fmt --check`, which reports the `cfn-lint` findings of each template
- c) Run `atmos aws cloudformation validate --dry-run`, which lints locally instead of calling AWS
- **d) Declare `cfn-lint` with the toolchain and run it from a hook or a workflow step** <-

> **Explanation:** `validate` sends the template to CloudFormation's `ValidateTemplate` API, which checks syntax and
> discovers required capabilities; it is not a linter and bundles no `cfn-lint`. `fmt --check` only compares each file
> with its formatted form, and `--dry-run` checks static Atmos configuration without calling AWS or linting anything.
> Linters such as `cfn-lint` and `cfn-guard` are declared through the toolchain and run from hooks or workflow steps.

---

### Question 8
<!-- objective: 5.2 fixture: q0128 -->

To post a chat message every time `watch` finishes, a team adds this hook to the `api` component:

```yaml
hooks:
  notify-done:
    events:
      - after.aws/cloudformation.watch
    kind: command
    command: ./notify.sh
```

What happens?

- a) The hook runs after each `watch` reaches a terminal stack status
- b) The hook runs only when `watch` follows an apply, because `watch` reuses the apply events
- **c) `atmos validate stacks` fails with `unsupported hook event`, because `watch` fires no lifecycle events** <-
- d) The configuration is accepted, but the hook never runs for `watch` or for any other command

> **Explanation:** The CloudFormation lifecycle events exist only for `diff`/`plan`, `apply`/`deploy`, `delete`,
> `drift detect`, `drift describe`, `changeset create` and `changeset execute`. `logs` and `watch` fire none, so an
> event named after them is unknown and stack validation rejects it with "unsupported hook event" instead of
> accepting it silently. `watch` does not borrow the apply events either.

---

### Question 9
<!-- objective: 1.2 fixture: q0129 -->

The catalog sets `stack_policy.file: policy.json` for the `ledger` component. The `prod` stack manifest adds an
inline policy for the same component:

```yaml
components:
  aws/cloudformation:
    ledger:
      stack_policy:
        body:
          Statement:
            - Effect: Deny
              Action: "Update:Replace"
              Principal: "*"
              Resource: "LogicalResourceId/{{ .vars.stage }}Table"
```

What does `atmos aws cloudformation plan ledger -s prod --dry-run` do?

- **a) It fails with an error: `stack_policy.file` and `stack_policy.body` are mutually exclusive** <-
- b) It succeeds and uses the inline `body`, because the stack manifest overrides the catalog
- c) It succeeds with one policy that combines the statements of the file and of the `body`
- d) It succeeds and uses the `file`, ignoring the `body` because the body contains a Go template

> **Explanation:** The catalog's `file` and the stack's `body` deep-merge into one `stack_policy` section with both
> keys, and Atmos accepts only one of them, so every CloudFormation command for the component, including `render` and
> `--dry-run`, fails with "are mutually exclusive". Neither form wins, and the statements are not combined. A Go
> template in `body` is fine on its own: the body is rendered like any stack value, so `describe component` shows
> `LogicalResourceId/prodTable`.

---

### Question 10
<!-- objective: 6.1 -->

The `vpc` component declares this target, and nothing else related to the backend:

```yaml
provision:
  targets:
    artifacts:
      kind: aws/s3
      bucket: example-cfn-templates
      region: us-east-1
```

There is no `provision.backend` block and no `backend_type`. What does
`atmos aws cloudformation backend create vpc -s dev` do?

- **a) It provisions the target's bucket; `provision.backend.enabled` matters only to `apply` and `deploy`** <-
- b) It fails until `provision.backend.enabled: true` is set, the same as `atmos terraform backend create`
- c) It fails, because the component has no `backend_type: s3` and no `backend` section with the bucket
- d) It does nothing, because automatic bucket provisioning is off until `provision.backend.enabled: true` is set

> **Explanation:** For CloudFormation, the backend verbs build an S3 backend configuration from the component's
> `kind: aws/s3` target, with provisioning turned on, so no `backend_type`, `backend` section or `provision.backend`
> block is needed. `provision.backend.enabled` only decides whether `apply` and `deploy` create a missing packaging
> bucket automatically. Terraform's backend commands read that setting from the component instead.

---

### Question 11
<!-- objective: 1.3 fixture: q0131 -->

The `resizer` component includes its template file without `| eval`:

```yaml
resizer:
  stack_name: "{{ .vars.stage }}-resizer"
  template: !include ../../components/cloudformation/resizer/template.yaml
```

The template file contains:

```yaml
Resources:
  Function:
    Type: AWS::Lambda::Function
    Properties:
      Role: !GetAtt ExecRole.Arn
      Code:
        ZipFile: !include ./src/index.py
```

What does `atmos describe component resizer -s dev` show under `Properties`?

- a) `ZipFile` holds the content of `src/index.py`, and `Role` is `{"Fn::GetAtt": ["ExecRole", "Arn"]}`
- **b) `ZipFile` is the string `./src/index.py`, and `Role` is `{"Fn::GetAtt": ["ExecRole", "Arn"]}`** <-
- c) Nothing: loading the stack fails, because the included file uses a tag that the manifest cannot resolve
- d) `ZipFile` is the string `./src/index.py`, and `Role` is the plain string `ExecRole.Arn`

> **Explanation:** Without `| eval`, an included file is data: CloudFormation short-form intrinsics such as `!GetAtt`
> are kept in long form, but an Atmos function tag inside the file is dropped and only its argument remains. So the
> nested `!include` leaves the literal path, and the stack loads without an error. With `| eval`, the nested function
> is evaluated and `ZipFile` receives the script's content.

---

### Question 12
<!-- objective: 6.2 fixture: q0132 -->

The catalog declares an abstract base with a map-form source:

```yaml
certs/defaults:
  metadata:
    type: abstract
  source:
    uri: git::https://github.com/example-org/cfn-modules.git//certs
    version: 2.3.0
    included_paths: ["*.yaml"]
  path: template.yaml
```

In the `dev` stack, `certs` inherits `certs/defaults` and sets only
`source: git::https://github.com/example-org/cfn-modules.git//certs?ref=2.4.0`. What does
`atmos describe component certs -s dev` show for `source`?

- a) Only the string `git::https://...//certs?ref=2.4.0`, because a string source replaces the inherited map
- b) Nothing: `validate stacks` and `describe` fail, because a string source cannot override a map-form source
- **c) A map with the child's `uri`, plus the inherited `version: 2.3.0` and `included_paths`** <-
- d) A map with the child's `uri` and the inherited `included_paths`, without `version`, because the URI has a ref

> **Explanation:** A string source is shorthand for a map with only `uri`, so it deep-merges with the inherited map
> instead of replacing it: the child's `uri` wins, and the inherited `version` and `included_paths` stay. The
> configuration is valid, and Atmos does not drop `version` from the merged section; the docs say `version` is
> appended as `?ref=` only when the URI has no ref of its own.

---

### Question 13
<!-- objective: 3.1 -->

A CI step runs `atmos aws cloudformation output --all -s plat-ue2-dev --format=json`, which selects `vpc` and `dns`.
The run fails on `dns`. What is on stdout?

- a) One JSON object per component, one per line, so the `vpc` object is already printed before the failure
- b) One document keyed by component and then by stack, holding only the `vpc` outputs
- c) One document keyed by stack and then by component, holding the outputs read before the failure
- **d) Nothing; on success it would be one document keyed by stack and then by component** <-

> **Explanation:** With more than one component selected, `json` and `yaml` print a single document keyed first by
> Atmos stack and then by component, and they print it only after every selected component succeeded, so a failure
> leaves stdout empty. The output is never JSON Lines and never keyed by component first. Only the streaming formats,
> such as `env` or `dotenv`, print components one at a time, so their earlier output stays on stdout.

---

### Question 14
<!-- objective: 1.3 fixture: q0134 -->

The `network` component in `qa` is written like this, and `components/cloudformation/network/network.yaml` exists:

```yaml
network:
  stack_name: qa-network
  template: network.yaml
```

`atmos validate stacks` passes. What does `atmos aws cloudformation render network -s qa` do?

- **a) It fails, because `template` holds an inline body; the hint suggests `path: network.yaml`** <-
- b) It prints the template, because Atmos loads a `template` value that ends in `.yaml` as a file
- c) It prints the template, resolving `network.yaml` relative to the component directory
- d) It prints nothing and succeeds, and a later `apply` fails when CloudFormation rejects the body

> **Explanation:** `template` always holds an inline template body, never a file name, so the string `network.yaml`
> is parsed as a body and rejected locally, with the explanation that it is not a file path and a hint to use `path`.
> Atmos neither detects the extension nor looks the name up in the component directory. The check runs before any AWS
> client exists, so nothing is left for CloudFormation to reject later.

---

### Question 15
<!-- objective: 4.1 -->

The `baseline` component declares two StackSet targets and no `provision.default`:

```yaml
provision:
  targets:
    workloads:
      kind: aws/stackset
      accounts: ["111111111111"]
      regions: [us-east-1]
    sandbox:
      kind: aws/stackset
      accounts: ["222222222222"]
      regions: [us-west-2]
```

What does `atmos aws cloudformation stackset create baseline -s org` do?

- a) It creates one StackSet for each declared target, `workloads` and `sandbox`
- **b) It fails because the selection is ambiguous, with a hint to pass `--target <name>`** <-
- c) It uses `sandbox`, the first StackSet target in alphabetical order
- d) It falls back to the implicit direct-deploy target and creates a single stack

> **Explanation:** A StackSet target is never implicit: with exactly one `kind: aws/stackset` target, `stackset create`
> and `update` use it, and with two or more they fail as ambiguous until `--target` names one. Atmos neither creates
> several StackSets nor sorts the names to pick one. The implicit direct target belongs to `apply` and `deploy`, and
> the `stackset` verbs never fall back to it.

---

### Question 16
<!-- objective: 4.2 fixture: q0136 -->

The catalog declares the `fleet` StackSet target for `config-rules`:

```yaml
provision:
  targets:
    fleet:
      kind: aws/stackset
      permission_model: SELF_MANAGED
      accounts: ["111111111111", "222222222222"]
      regions: [us-east-1, us-west-2]
```

The `eu` stack imports the catalog and overrides the target:

```yaml
provision:
  targets:
    fleet:
      kind: aws/stackset
      regions: [eu-central-1]
```

How many stack instances does `atmos aws cloudformation stackset create config-rules -s eu` create?

- a) Six: both accounts in `us-east-1`, `us-west-2` and `eu-central-1`, because the region lists are appended
- **b) Two: one in each account, both in `eu-central-1`** <-
- c) None: the override replaces the whole `fleet` map, which then lists no `accounts` to create instances in
- d) One in `eu-central-1`, because a StackSet creates one stack instance for each listed region

> **Explanation:** Maps deep-merge, so `fleet` keeps its `accounts` and `permission_model`, while lists are replaced by
> default, so `regions` becomes only `eu-central-1`. CloudFormation creates one stack instance for each listed account
> in each listed region, so two accounts and one region give two instances. The override neither appends regions nor
> drops the inherited accounts.

---

### Question 17
<!-- objective: 1.4 -->

The `app` component declares five hooks, each bound to a single event. Which TWO hooks run when you run
`atmos aws cloudformation plan app -s dev`? (Select TWO)

- **a) A hook with `events: [before.aws/cloudformation.plan]`** <-
- b) A hook with `events: [before.aws/cloudformation.changeset-create]`
- **c) A hook with `events: [before.aws/cloudformation.diff]`** <-
- d) A hook with `events: [before.aws/cloudformation.deploy]`
- e) A hook with `events: [after.aws/cloudformation.apply]`

> **Explanation:** `plan` is an alias of `diff`, and configured events are normalized the same way, so hooks on
> `before.aws/cloudformation.plan` and on `before.aws/cloudformation.diff` both fire. Although `plan` creates a
> temporary change set, it fires only the diff events; the changeset-create events belong to `changeset create`.
> `deploy` normalizes to `apply`, and the apply events fire only for `apply` and `deploy`.

---

### Question 18
<!-- objective: 2.1 fixture: q0138 -->

The catalog defines `bucket/base` with `metadata.type: abstract`, a `stack_name` and `path: template.yaml`, and the
`dev` stack's `audit-logs` component inherits it. What happens when you run these two commands?

```shell
atmos aws cloudformation render bucket/base -s dev
atmos aws cloudformation validate bucket/base -s dev --dry-run
```

- a) Both fail, with "abstract component cannot be provisioned"
- b) Both succeed, because neither command changes anything in AWS
- c) `render` fails, but `validate --dry-run` succeeds, because a dry run only checks configuration
- **d) `render` prints the template, but `validate --dry-run` fails with "cannot be provisioned"** <-

> **Explanation:** For an abstract component, `render` is the only operation Atmos allows, so the base template can
> still be inspected. Every other verb, `validate` included and even with `--dry-run`, fails with "abstract component
> ... cannot be provisioned". Only bulk runs such as `--all` skip abstract components silently; naming one directly is
> an error.

---

### Question 19
<!-- objective: 4.2 fixture: q0139 -->

The only StackSet target of `baseline` sets `auth: {identity: org-admin}`, and the component's default identity is
`platform-dev`. `stackset create` worked. Now an engineer runs
`atmos aws cloudformation stackset delete baseline -s org --auto-approve`. Which identity does it use?

- a) `org-admin`, because every `stackset` verb authenticates as the StackSet target's identity
- **b) `platform-dev`, the component identity; pass `--identity=org-admin` to delete in the admin account** <-
- c) The identity of the component's `aws/s3` target, because a StackSet deletion also removes its uploaded templates
- d) None: the command fails until `--target` selects the StackSet target and with it the target's identity

> **Explanation:** Only `stackset create` and `stackset update` resolve a StackSet target, so only they authenticate as
> its `auth` identity. `stackset delete` and `stackset instances` use `stack_name` directly with the component or CLI
> identity, so an admin identity declared only on the target must be passed with `--identity`. `stackset delete` has
> no `--target` flag, and S3 target identities apply to uploads, bucket creation and the backend commands.

---

### Question 20
<!-- objective: 2.2 -->

A new `qa` environment has never been deployed. Its `db` component passes the database password like this:

```yaml
parameters:
  - ParameterKey: DbPassword
    UsePreviousValue: true
```

An earlier `changeset create` left the stack in `REVIEW_IN_PROGRESS`, and that change set was deleted. What does
`atmos aws cloudformation plan db -s qa` do?

- **a) It fails before creating a change set, because a first deployment has no previous value** <-
- b) It sends the parameter, and CloudFormation silently falls back to the template's default value
- c) It previews the change with an empty value, because only `apply` checks `UsePreviousValue`
- d) It creates an UPDATE change set that reuses the value kept with the `REVIEW_IN_PROGRESS` placeholder

> **Explanation:** A stack in `REVIEW_IN_PROGRESS` has no resources, so Atmos treats it as not existing and the change
> set would be a CREATE. For a CREATE change set, Atmos rejects `UsePreviousValue` locally, before `CreateChangeSet`,
> in `plan`/`diff`, `apply` and `changeset create` alike, with a hint to supply a `ParameterValue` for the first
> deployment. CloudFormation never receives the parameter, so there is no silent default.

---

### Question 21
<!-- objective: 4.2 fixture: q0141 -->

The StackSet target of the `vault` component declares:

```yaml
org-fleet:
  kind: aws/stackset
  accounts: ["111111111111", "222222222222"]
  regions: [us-east-1]
  auth:
    identity: org-admin
    require_identity: true
```

What happens when the team validates the stacks and runs `stackset create vault -s prod`?

- a) `stackset create` fails when `org-admin` cannot be resolved, instead of using the component identity
- **b) Atmos rejects `require_identity` as an unsupported key of a target `auth` block, before any AWS call** <-
- c) Atmos warns that it ignores `require_identity`, and the target runs as `org-admin`
- d) The key is checked only after `org-admin` logs in, so the error appears after authentication

> **Explanation:** A target's `auth` block accepts only `identity`, `identities`, `providers`, `integrations`,
> `console`, `logs`, `keyring` and `realm`; `require_identity` is a component-level option. Any other key is rejected,
> because an ignored key would silently run the target as the component's identity: `validate stacks` reports it, and
> `stackset create` fails on it before any AWS call, even with `--dry-run`. It is never just a warning, and it does
> not wait for a login.

---

### Question 22
<!-- objective: 5.2 fixture: q0142 -->

The `platform` component's template contains two `AWS::CloudFormation::Stack` resources. During an incident, an
engineer wants the events of the root stack and of both nested stacks in one chronological list. Which command fits?

- a) `atmos aws cloudformation watch platform -s staging`, which merges nested-stack events into its stream
- **b) `atmos aws cloudformation logs platform -s staging`, which follows nested stacks up to 10 levels deep** <-
- c) `atmos aws cloudformation logs`, once for the root and once per nested stack, since it reads one stack
- d) `atmos aws cloudformation tree platform -s staging`, which prints each nested stack's events under its node

> **Explanation:** `logs` follows `AWS::CloudFormation::Stack` resources up to 10 levels deep and sorts all of their
> events by timestamp into one timeline, so no separate call per nested stack is needed. `watch` streams only the
> component's own stack, and `tree` shows the nested-stack hierarchy by name without their events.

---

### Question 23
<!-- objective: 2.2 -->

A reviewer created a change set for the new `search` component in `dev`, which was never deployed, then decided to
abandon the stack and ran `changeset delete` for that change set. `atmos aws cloudformation list` still shows the
stack in `REVIEW_IN_PROGRESS`. What should the reviewer do?

- **a) Run `atmos aws cloudformation delete search -s dev`, because `changeset delete` never deletes the stack** <-
- b) Run `changeset delete` again with `--auto-approve`, which also removes the empty placeholder stack
- c) Run `atmos aws cloudformation plan search -s dev`, because each preview cleans up older placeholders
- d) Nothing: Atmos removes placeholder stacks that have no change sets after 24 hours

> **Explanation:** Deleting the last unexecuted CREATE change set leaves its `REVIEW_IN_PROGRESS` placeholder, which
> still counts against the stack quota. To abandon the stack, run `delete` explicitly; it asks for confirmation and
> waits for the deletion. `plan` and `diff` clean up only the placeholder created by the current preview, and Atmos
> has no timed cleanup.

---

### Question 24
<!-- objective: 3.3 fixture: q0144 -->

Which TWO statements about choosing what `atmos aws cloudformation list` and `tree` inspect are correct?
(Select TWO)

- **a) `tree --all -s dev` renders the nested-stack tree of every component in `dev`, in dependency order** <-
- b) `list vpc -s dev` lists only the CloudFormation stack that belongs to the `vpc` component
- **c) `list` takes no component argument and accepts none of `--all`, `--affected`, `--tags` or `--labels`** <-
- d) `tree` with no component and no selection flags renders every nested stack in the AWS account
- e) `tree` fires `before.aws/cloudformation.tree` and `after.aws/cloudformation.tree`, which hooks can bind to

> **Explanation:** `tree` accepts the selection flags and processes the selected components in dependency order, with
> `--stack` as an optional filter. `list` queries one account and region with `ListStacks`; it has no component
> argument and no selection flags, and its `--stack` only controls the managed annotation. `tree` needs a component
> unless a selection flag is set, and no `tree` lifecycle event exists.

---

### Question 25
<!-- objective: 3.2 -->

The `vpc` component in Atmos stack `plat-ue2-prod` sets `stack_name: network-prod-vpc`. A component in
`plat-ue2-dev` needs the `VpcId` Output of that stack. Which reference reads it?

- a) `!aws.cloudformation.output vpc network-prod-vpc VpcId`
- b) `!aws.cloudformation.output network-prod-vpc VpcId`
- c) `!aws.cloudformation.output vpc {{ .stack }} VpcId`, because the function resolves `.stack` to the producer's stack
- **d) `!aws.cloudformation.output vpc plat-ue2-prod VpcId`** <-

> **Explanation:** In the three-argument form, the middle argument is the Atmos stack: Atmos describes `vpc` in
> `plat-ue2-prod` and reads the CloudFormation stack named by its own `stack_name`. A CloudFormation stack name is
> neither a component nor an Atmos stack, so it selects nothing. Go templates are rendered before the function runs, so
> `{{ .stack }}` becomes the consumer's own stack, `plat-ue2-dev`.

---

### Question 26
<!-- objective: 1.4 -->

The `greeting` component synthesizes its template with AWS CDK in a hook bound to `before.aws/cloudformation.diff`
and `before.aws/cloudformation.apply`, and sets `path: cdk.out/Greeting.template.json`. On a fresh clone,
`atmos aws cloudformation render greeting -s dev` fails because the file does not exist. Why?

- a) The hook also needs `before.aws/cloudformation.render`, the event that `render` fires
- b) `render` fires the diff events only after it has read the template, so the hook runs too late
- c) `render` fires `before.aws/cloudformation.validate`, and the hook does not list that event
- **d) `render` fires no lifecycle events, so synthesize first, or run a real `plan`, before `render`** <-

> **Explanation:** `render` and `validate` fire no lifecycle events, so a hook bound to the diff and apply events does
> not run for them, and the generated `path` must already exist. Run the synthesis, or a real `plan`, which fires the
> diff events before it reads the template. There is no render or validate event to add to the hook.

---

### Question 27
<!-- objective: 2.3 -->

The first `apply` of `cache` in `qa` failed during creation, and the stack is now in `ROLLBACK_COMPLETE`. The
template has been fixed. How does the team deploy it?

- a) Run `apply` again; Atmos deletes the failed stack and recreates it automatically
- **b) Run `atmos aws cloudformation delete cache -s qa`, then run `apply`** <-
- c) Run `apply --auto-approve`, which replaces the failed stack without a prompt
- d) Run `changeset create` and `changeset execute`, as an UPDATE change set repairs it

> **Explanation:** CloudFormation cannot update a stack in `ROLLBACK_COMPLETE`, and Atmos never deletes it on its own:
> `apply`, `diff` and `changeset create` all stop with a hint to delete it. `--auto-approve` only skips the
> confirmation and does not change that check. After `delete`, the next `apply` creates the stack again.

---

### Question 28
<!-- objective: 3.2 -->

A pull-request job without AWS credentials runs `atmos describe stacks`. A Terraform component sets
`cidr: '{{ (atmos.Component "vpc" .stack).vars.cidr }}'`, where `vpc` is an `aws/cloudformation` component. What
happens?

- **a) It fails, because for this producer `atmos.Component` reads the deployed Outputs even for `.vars`** <-
- b) It returns the CIDR, because `atmos.Component` reads Outputs only when the template accesses `.outputs`
- c) It returns the CIDR, because only Terraform producers fetch their outputs before the template selects a field
- d) It fails, because `atmos.Component` cannot resolve components of type `aws/cloudformation` at all

> **Explanation:** For an `aws/cloudformation` producer, `atmos.Component` fetches the deployed stack's Outputs with
> `DescribeStacks` after describing the component, even when the template reads only `.vars`, so a job without
> credentials fails. Share configuration values through imports or inheritance, and keep `atmos.Component` for when
> you also need `.outputs`. The function does support CloudFormation producers; their outputs come from
> CloudFormation instead of `terraform output`.

---

### Question 29
<!-- objective: 3.3 -->

An auditor asks which CloudFormation stacks were deleted last week. Plain `atmos aws cloudformation list` does not
show them. What should the team run?

- a) `atmos aws cloudformation list --status ALL`, a keyword that lists every status, deleted stacks included
- **b) `atmos aws cloudformation list --status DELETE_COMPLETE`, which replaces the default filter** <-
- c) `atmos aws cloudformation list --status DELETE_COMPLETE`, which adds them to the default `*_COMPLETE` set
- d) `atmos aws cloudformation list --all`, which also includes deleted and abandoned stacks

> **Explanation:** Without `--status`, `list` shows every status except `DELETE_COMPLETE`, in-progress and failed
> stacks included, so deleted stacks do not look live. An explicit `--status` replaces that default rather than adding
> to it. An unknown value such as `ALL` is rejected before any AWS call, and `list` has no `--all` flag.

---

### Question 30
<!-- objective: 6.2 -->

`apply` packages the template of `vpc` through this S3 target when needed:

```yaml
artifacts:
  kind: aws/s3
  bucket: example-cfn-artifacts
  region: us-east-1
  prefix: /templates/
```

Which TWO statements are correct? (Select TWO)

- **a) Atmos strips the leading and trailing slashes from `prefix` when it builds the object key** <-
- b) Atmos passes the `s3://` URI of the uploaded object to CloudFormation as the template URL
- **c) Uploading an unchanged template again reuses the existing object instead of adding a version** <-
- d) Packaging also uploads the local Lambda archives and rewrites the paths of nested templates
- e) Because an `aws/s3` target is declared, every `apply` uploads the template before deploying it

> **Explanation:** The prefix loses its leading and trailing slashes, and an object whose key and digest already match
> is reused, so identical templates do not create new versions. CloudFormation receives the HTTPS template URL built
> from the bucket region, not the `s3://` URI. Packaging uploads only the template body, and `apply` uploads it only
> when the template exceeds 51,200 bytes or the S3 target is selected.

---

### Question 31
<!-- objective: 1.4 -->

A team wants the `audit` component to deploy into account `222222222222` instead of the account of its usual
identity. A teammate suggests setting `role_arn: arn:aws:iam::222222222222:role/cfn-exec`. Which statement is
correct?

- a) `role_arn` selects the account: Atmos assumes the role first and calls CloudFormation with its credentials
- b) An `account_id` value on the component selects the account, and `role_arn` is the role Atmos assumes there
- **c) The active identity decides the account; `role_arn` is a role CloudFormation assumes for the stack's resources** <-
- d) The active identity decides the account, and `role_arn` is required, or CloudFormation cannot create resources

> **Explanation:** The account is the active identity's account, so select an identity for `222222222222`: the
> component's default identity, `--identity`, or a delivery target's `auth`. `role_arn` is sent to CloudFormation as
> the service role that CloudFormation assumes to manage the stack's resources; Atmos does not assume it. It is
> optional, because without it CloudFormation uses the role already associated with the stack or the caller's
> credentials, and there is no `account_id` setting.

---

### Question 32
<!-- objective: 5.3 -->

A team needs its CloudFormation deployments to survive occasional `Throttling` errors from the AWS API. Which THREE
statements are correct? (Select THREE)

- **a) CloudFormation components do not use the component `retry` block; only retry policies apply** <-
- b) When no retry policy matches the first failure, the component `retry` block is used as the fallback
- **c) A failed `DescribeStackEvents` poll is retried on its own, without re-running `ExecuteChangeSet`** <-
- d) A matching policy re-runs the whole `apply`, starting again from the creation of the change set
- **e) A rule should match `input.error.code` or `input.error.message`, since `input.output` is empty here** <-
- f) Atmos rolls back the partially applied update before each new attempt, so every retry starts clean

> **Explanation:** The component `retry` block is for components that run a subprocess, and its fallback role exists
> only for them; native CloudFormation uses retry policies. Atmos retries individual SDK calls, each with its own
> budget, so a failed poll never re-runs an operation that already succeeded. SDK failures carry an error code and
> message but no captured output, and policies do not make remote operations transactional or roll anything back.

---

### Question 33
<!-- objective: 2.3 -->

The team retired `legacy-queue` and removed `components/cloudformation/legacy-queue/template.yaml` from the
repository. The stack is still deployed, and the manifest still sets `stack_name` and `path: template.yaml`. What
does `atmos aws cloudformation delete legacy-queue -s prod` do?

- a) It fails reading the template, because `delete` renders and validates the template first
- b) It fails until the file is restored, or until an `apply` recreates it from the deployed stack
- c) It fails, because `delete` sends the local template so that CloudFormation knows what to remove
- **d) It deletes the stack after confirmation, because `delete` acts on the stack by name** <-

> **Explanation:** `delete`, like `output`, drift, `get`, `logs` and `watch`, never loads the template file; it deletes
> the deployed stack named by `stack_name`. A missing local template does not block it, as long as the stack
> configuration itself is still valid. CloudFormation deletes the resources recorded in the stack, not the resources
> of a local template.

---

### Question 34
<!-- objective: 2.4 fixture: q0154 -->

In `dev`, `worker` depends on `queue`. A CI job runs `atmos aws cloudformation apply --all -s dev --auto-approve`,
and `queue` fails. What happens, and how can the team keep going past such a failure?

- **a) The run stops at `queue` and `worker` is never processed; use `atmos stack deploy` for keep-going behavior** <-
- b) Atmos skips `queue` and its dependents, finishes the other components, and exits non-zero at the end
- c) Adding `--failure-mode=keep-going` to `apply --all` makes it continue with the independent components
- d) Adding `--max-concurrency=4` runs independent components in parallel, so one failure does not block them

> **Explanation:** A CloudFormation bulk run is sequential and fail-fast: it stops with "component execution failed"
> at the first failing component, and nothing after it runs. The `aws cloudformation` verbs have no `--failure-mode`,
> `--max-concurrency` or `--log-order` flags. For concurrency or keep-going behavior, use `atmos stack deploy`,
> `plan` or `destroy`.

---

### Question 35
<!-- objective: 2.4 -->

A release manager runs `atmos stack plan -s prod` for a stack with Terraform and CloudFormation components, and later
`atmos stack plan -s prod --dry-run`. Which statement about the CloudFormation components is correct?

- a) `stack plan` stays offline for them, computing their changes from the manifests without AWS calls
- b) `stack plan` keeps their change sets, and a later `stack deploy` executes exactly those change sets
- **c) `stack plan` creates change sets through the native plan but applies nothing; `--dry-run` runs no plan** <-
- d) `stack plan --dry-run` computes their changes without creating change sets or authenticating

> **Explanation:** `stack plan` runs `atmos aws cloudformation plan` for CloudFormation components, so it authenticates
> and creates, then removes, change sets, but never applies them and leaves no approval artifact for `stack deploy`.
> `stack plan --dry-run` only displays the selected commands, dependencies and hook declarations, without running any
> plan or calculating changes.

---

### Question 36
<!-- objective: 6.2 fixture: q0156 -->

`catalog-api` has a 61 KB template and two S3 targets, `artifacts` and `archive`, and no other targets. `plan` fails
with "packaging is ambiguous". Which change makes Atmos package the template through `artifacts`?

- a) Declare `artifacts` before `archive`, because Atmos packages through the first declared S3 target
- b) Add `provision.packaging: artifacts`, which names the bucket for the implicit deploy target
- **c) Add a direct target `deploy: {kind: aws/cloudformation, packaging: artifacts}` and set `provision.default: deploy`** <-
- d) Add `packaging: true` to the `artifacts` target to mark it as the packaging bucket

> **Explanation:** With several S3 targets, the packaging bucket comes from the `packaging` key of the selected
> deployment target. The implicit direct target cannot carry that key, so declare an explicit
> `kind: aws/cloudformation` target with `packaging: artifacts` and make it the default. Declaration order chooses
> nothing, `provision.packaging` leaves the error in place, and `packaging` on an S3 target is rejected, because it
> belongs on the deploy or git target and names an S3 target.

---

### Question 37
<!-- objective: 5.3 fixture: q0157 -->

The `api` stack was deployed from a SAM template with `Transform: AWS::Serverless-2016-10-31`. An engineer wants the
template exactly as it was submitted, with its `Transform` line, to diff it against the source file. Which command
fits?

- a) `atmos aws cloudformation get template api -s prod`, whose default is the submitted template
- b) `atmos aws cloudformation render api -s prod`, because Atmos expands transforms before deploying
- c) `atmos aws cloudformation get template api -s prod --processed`, then remove the expanded resources
- **d) `atmos aws cloudformation get template api -s prod --original`** <-

> **Explanation:** By default, `get template` asks CloudFormation for the processed template, the one after all
> transforms were expanded, and re-serializes it as YAML. `--original` returns the body as submitted, byte for byte,
> including the `Transform` declaration. Transforms are expanded by CloudFormation, not by Atmos `render`, and
> `get template` has no `--processed` flag.

---

### Question 38
<!-- objective: 4.2 fixture: q0158 -->

The `dns` component sets `region: us-east-1`. A teammate adds a direct target to deploy it to another region:

```yaml
provision:
  default: west
  targets:
    west:
      kind: aws/cloudformation
      region: us-west-2
```

What happens when the team runs `atmos aws cloudformation plan dns -s dev --dry-run`, and later `apply`?

- a) The stack moves to `us-west-2`, because the region of the default target overrides the component's
- b) The stack stays in `us-east-1`, and Atmos warns that it ignores the region of the target
- **c) Both fail before any AWS call: a direct target takes only `kind`, `auth` and `packaging`** <-
- d) The stack stays in `us-east-1`; the target's `region` only selects where packaged templates are uploaded

> **Explanation:** An explicit `kind: aws/cloudformation` target accepts only `kind`, `auth` and `packaging`, and Atmos
> rejects any other key before AWS calls, dry runs included, because the key would otherwise be ignored silently. The
> stack region comes from the component's `region`, then the identity's region, then the SDK chain. Only
> `kind: aws/s3` targets take a `region`, for their bucket.

---

### Question 39
<!-- objective: 3.3 fixture: q0159 -->

The `dev` stack configures two CloudFormation components, `catalog` and `checkout`. Only `catalog` has been
deployed. Which statement about the two list commands is correct?

- **a) `atmos list components -s dev` shows both as `aws/cloudformation`; `aws cloudformation list` omits `checkout`** <-
- b) `atmos list components -s dev` shows `checkout` as `unmanaged`, because its stack does not exist yet
- c) `atmos aws cloudformation list` shows both, with `checkout` marked as configured but not yet deployed
- d) `atmos list components -s dev` calls `DescribeStacks` to show the deployment status of each component

> **Explanation:** `atmos list components` reads the stack manifests, like `describe component`, so it shows every
> configured component with its type, without AWS calls or deployment data. `atmos aws cloudformation list` calls
> `ListStacks` and so shows only stacks that exist, marking each one `managed` or `unmanaged` against the configured
> `stack_name` values. A configured component that was never deployed therefore appears only in the first list.

---

### Question 40
<!-- objective: 2.4 -->

A GitHub Actions job (where `CI` is set) uses an `atmos.yaml` with `ci.enabled: true` and
`ci.summary.enabled: true`, and runs:

```shell
atmos aws cloudformation render vpc -s dev
atmos aws cloudformation validate vpc -s dev
atmos aws cloudformation plan vpc -s dev
atmos aws cloudformation changeset create vpc -s dev
```

Which of these commands write a job summary?

- **a) Only `plan`; the other three write no summary** <-
- b) `plan` and `changeset create`, which summarizes the change set it keeps
- c) `validate` and `plan`, because `validate` summarizes the `ValidateTemplate` result
- d) All four, with the commands that change nothing marked as previews

> **Explanation:** CloudFormation writes job summaries only for `diff`/`plan`, `apply`/`deploy`, `delete`,
> `drift detect` and `drift describe`. `render`, `validate`, `fmt`, `changeset create` and `changeset execute` write
> none, and a `--dry-run` run writes none either.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | d | 2 | a,c,e | 3 | c | 4 | b,d |
| 5 | c | 6 | b | 7 | d | 8 | c |
| 9 | a | 10 | a | 11 | b | 12 | c |
| 13 | d | 14 | a | 15 | b | 16 | b |
| 17 | a,c | 18 | d | 19 | b | 20 | a |
| 21 | b | 22 | b | 23 | a | 24 | a,c |
| 25 | d | 26 | d | 27 | b | 28 | a |
| 29 | b | 30 | a,c | 31 | c | 32 | a,c,e |
| 33 | d | 34 | a | 35 | c | 36 | c |
| 37 | d | 38 | c | 39 | a | 40 | a |
