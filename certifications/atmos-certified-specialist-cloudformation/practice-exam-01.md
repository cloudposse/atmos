# Atmos Certified Specialist - CloudFormation (ACS-CFN-001) - Practice Exam 1 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.1 fixture: q0001 -->

A nightly job runs only `atmos aws cloudformation drift describe network -s prod`. Three days ago an engineer
changed a resource of the `prod-network` stack in the AWS Console, but every nightly report since then still shows
the same results as before the change. What explains this, and what fixes it?

- a) `drift describe` starts a new detection only when the stored results are a week old; lower that window
- **b) `drift describe` only reads the last completed detection; run `drift detect` before `drift describe`** <-
- c) `drift describe` fails when no fresh detection exists, and the job ignores its non-zero exit code
- d) Replace the job with `drift detect`, which prints every drifted property next to the stack status

> **Explanation:** `drift describe` reads the per-resource results of the most recently completed drift detection
> (`DescribeStackResourceDrifts`) and never triggers a new one, so the job must run `drift detect` first. There is no
> age window after which describe detects by itself, and a stack with no results at all is reported with a message
> suggesting `drift detect`, not with an error. `drift detect` prints only the overall drift status and the number of
> drifted resources, so `drift describe` is still the command that shows the property differences.

---

### Question 2
<!-- objective: 6.1 fixture: q0002 -->

A platform team wants one command that reports every template-packaging bucket used by the CloudFormation
components of the `dev` stack. They try `atmos aws cloudformation backend list -s dev`. Which statement about the
`backend` commands is correct?

- **a) Every `backend` verb needs a component argument and `--stack`, because `kind: aws/s3` targets are declared per component** <-
- b) `backend list -s dev` reports every packaging bucket in the stack, the same way `atmos terraform backend list` does
- c) The `backend` verbs manage the bucket named in the component's `backend_type: s3` and `backend.s3` sections
- d) The packaging bucket holds each CloudFormation stack's state file, which `backend list` shows per component

> **Explanation:** The `backend` verbs manage the S3 bucket that a component declares as a `kind: aws/s3` delivery
> target under `provision.targets`, so each verb is scoped to one component and its stack; there is no stack-wide
> form like `atmos terraform backend list`. They do not read Terraform-style `backend_type` or `backend` sections, and
> the bucket holds packaged templates, not stack state, because CloudFormation keeps the stack state itself.

---

### Question 3
<!-- objective: 4.1 -->

A component's `kind: aws/stackset` delivery target uses the default permission model and sets
`regions: ["us-east-1", "eu-west-1"]`, but no `accounts`. What does
`atmos aws cloudformation stackset create baseline -s org` do?

- **a) It creates the StackSet without stack instances; instances must be added with AWS CloudFormation directly** <-
- b) It fails validation before any AWS call, because a StackSet target must always list `accounts`
- c) It creates the StackSet and an instance in each listed region for every member account in the AWS Organization
- d) It creates an empty StackSet, and a later `stackset update` adds the instances once `accounts` is set

> **Explanation:** `stackset create` always creates the StackSet, but it creates stack instances only when the target
> lists both `accounts` and `regions`; with only one of them it stops after the empty StackSet, and Atmos has no
> separate command to add instances (use `CreateStackInstances` or the console). Omitting one list is allowed and is
> not a validation error, Atmos does not drive organization-wide auto-deployment, and `stackset update` never adds or
> removes instances.

---

### Question 4
<!-- objective: 6.1 -->

Before deploying, a pipeline runs `atmos aws cloudformation backend describe vpc -s dev`. The component's
`kind: aws/s3` target names a bucket that nobody has created yet. What does the command do?

- **a) It reports the target, bucket and region and shows that the bucket does not exist, without creating it** <-
- b) It creates the missing bucket with versioning and public access blocks, the same way `backend update` does
- c) It refuses to run until `--force` is passed, because it inspects a bucket that might be removed
- d) It lists the bucket's versioning, encryption and lifecycle settings, each one marked as missing

> **Explanation:** `backend describe` is a read-only existence check: the result shows the target name, bucket, region
> and whether the bucket exists, and it never creates the bucket; `backend create` or `backend update` does that.
> `--force` belongs to `backend delete`, and describe does not report the bucket's versioning, encryption or lifecycle
> configuration.

---

### Question 5
<!-- objective: 5.1 fixture: q0005 -->

A team adds this hook to page the on-call engineer when drift detection fails:

```yaml
components:
  aws/cloudformation:
    bucket:
      hooks:
        drift-page:
          kind: command
          events: [after.aws/cloudformation.drift.detect]
          command: ./page-oncall.sh
          when: failure
```

What does `atmos validate stacks` report?

- a) Success, because the dotted name is an accepted alias of the drift detection event
- **b) An `unsupported hook event` error, because the event is `after.aws/cloudformation.drift-detect`** <-
- c) Success, but the hook never fires, because an unknown event is ignored at run time
- d) An error, because both drift commands share a single event, `after.aws/cloudformation.drift`

> **Explanation:** The drift events use a hyphen in the command part: `after.aws/cloudformation.drift-detect` (and its
> `before.` twin), plus `drift-describe`. A hook that declares the dotted spelling is not accepted as an alias and is not silently
> ignored: `atmos validate stacks` fails with `unsupported hook event` and names the hook. There is no shared
> `aws/cloudformation.drift` event; detect and describe have separate events.

---

### Question 6
<!-- objective: 2.1 fixture: q0006 -->

The `alerts` component in the `qa` stack has an inline template written as a JSON string:

```yaml
components:
  aws/cloudformation:
    alerts:
      stack_name: "{{ .vars.stage }}-alerts"
      template: '{"Resources": {"AlertTopic": {"Type": "AWS::SNS::Topic", "Properties": {"TopicName": "{{ .vars.stage }}-pager"}}}}'
```

A script pipes `atmos aws cloudformation render alerts -s qa` into `jq`. What does `render` write to stdout?

- a) A JSON document with `component`, `stack` and `template` fields, where `template` holds the body as a string
- b) The template converted to YAML, because Atmos normalizes every inline string template to YAML before printing
- **c) Only the template body, still JSON, with `TopicName` rendered as `qa-pager`** <-
- d) Nothing, because `render` prints the template on stderr together with its status lines

> **Explanation:** `render` writes only the template body to stdout, so the output can be piped; notices and errors go
> to stderr. An inline string template is printed as written after Go-template rendering, so a JSON string stays
> JSON with `{{ .vars.stage }}` replaced by `qa`. There is no wrapper document with component and stack fields, and a
> JSON string body is not converted to YAML.

---

### Question 7
<!-- objective: 2.1 fixture: q0007 -->

The `logs` component uses `path: template.yaml`, and the file looks like this:

```yaml
# Log archive - do not remove this comment
Resources:
    Archive:
        Type: AWS::S3::Bucket
        Properties:
            BucketName: !Sub "${AWS::StackName}-archive"
    Reader:
        Type: AWS::IAM::Role
Outputs:
    ArchiveArn:
        Value: !GetAtt Archive.Arn
```

What does `atmos aws cloudformation fmt logs -s dev` (without `--check`) do to the file?

- a) Re-indents it to 2 spaces and sorts the keys of every mapping alphabetically
- b) Re-indents it and rewrites `!Sub` and `!GetAtt` into their long `Fn::` forms
- c) Runs the external `cfn-format` binary and fails on runners where it is not installed
- **d) Re-indents it to 2 spaces and keeps the comment, the key order and the short-form tags** <-

> **Explanation:** `fmt` is a native YAML round-trip: it re-emits the file with consistent 2-space indentation and
> keeps comments, key order and short-form tags such as `!Sub` and `!GetAtt` as written. It does not sort keys, does
> not convert short-form intrinsics to the long form, and needs no external binary. It also does not call
> CloudFormation, and it works only on templates referenced by `path:`.

---

### Question 8
<!-- objective: 2.1 fixture: q0008 -->

A component has this inline template, with no `Resources` section:

```yaml
components:
  aws/cloudformation:
    exports:
      stack_name: "{{ .vars.stage }}-exports"
      template: |
        Parameters:
          Owner:
            Type: String
        Outputs:
          OwnerName:
            Value: !Ref Owner
```

Which TWO statements are true? (Select TWO)

- **a) `atmos validate stacks` passes, because the stack schema does not check template sections** <-
- b) `atmos validate stacks` fails with an error about the missing `Resources` section
- **c) `atmos aws cloudformation render exports -s dev` fails locally with an error about the missing `Resources` section** <-
- d) The problem shows up only as a `ValidateTemplate` API error, when `atmos aws cloudformation validate` runs against AWS
- e) `atmos aws cloudformation fmt exports -s dev --check` reports the template as `not formatted` and exits non-zero

> **Explanation:** The stack schema does not run CloudFormation template checks, so `atmos validate stacks` passes.
> The `render`, `validate`, `diff` and `apply` operations check an inline template locally, before any AWS call, and
> fail with "inline template is missing a top-level 'Resources' section", so the error never waits for the
> `ValidateTemplate` API. `fmt` formats only `path:` files and never reports an inline template as `not formatted`.

---

### Question 9
<!-- objective: 3.1 fixture: q0009 -->

A deploy script needs the `VpcId` Output of the `vpc` component in a shell variable, with nothing but the raw
value, as in `VPC_ID=$(...)`. Which command prints exactly that?

- a) `atmos aws cloudformation output vpc -s dev --key VpcId`
- **b) `atmos aws cloudformation output vpc VpcId -s dev`** <-
- c) `atmos aws cloudformation output vpc -s dev --format=env`
- d) `atmos aws cloudformation output vpc VpcId -s dev --format=json`

> **Explanation:** The Output key is the optional second positional argument, and with the default `table` format a
> single key is written bare on one line on stdout, which is safe for command substitution. There is no `--key` flag,
> `--format=env` prints `KEY=value` entries instead of the raw value, and `--format=json` JSON-encodes the value, so a
> string arrives wrapped in quotes.

---

### Question 10
<!-- objective: 1.1 fixture: q0010 -->

A project's `atmos.yaml` has no `components` block for CloudFormation. Its stack manifests declare components under
`components: aws/cloudformation:`, each with `path: template.yaml`. Where does Atmos look for the component folders?

- a) Under `components/aws/cloudformation`, which mirrors the `aws/cloudformation` type key
- **b) Under `components/cloudformation`, the default base path for the type** <-
- c) Nowhere, because CloudFormation components need an explicit `base_path` to be discovered
- d) Under `components/cfn`, because the type key is shortened to `cfn` in folder names

> **Explanation:** When `atmos.yaml` has no `components."aws/cloudformation"` block, the CloudFormation base path
> defaults to `components/cloudformation`, and the type key in both `atmos.yaml` and stack manifests is
> `aws/cloudformation`. The default does not mirror the type key as `components/aws/cloudformation`, an explicit base
> path is not required for discovery, and `cfn` is neither the type key nor a folder convention.

---

### Question 11
<!-- objective: 6.2 -->

A component pulls its template with `source:` from a private bucket in `us-east-2`. The download must use the
component's resolved Atmos identity. Which `source.uri` meets the requirement?

- **a) `s3://acme-cfn-templates/vpc.yaml?region=us-east-2`** <-
- b) `https://acme-cfn-templates.s3.us-east-2.amazonaws.com/vpc.yaml`
- c) `s3://acme-cfn-templates/vpc.yaml?aws_profile=prod-deployer`
- d) `https://acme-cfn-templates.s3.amazonaws.com/vpc.yaml?region=us-east-2`

> **Explanation:** An `s3://` URI (or the `s3::https://...` form) is downloaded with S3 authentication using the
> component's resolved identity, with credentials scoped to the download, and `?region=` points at a bucket outside
> the identity's default region. A plain `https://` URL is fetched with HTTP retrieval and no S3 authentication, and
> credential query parameters such as `aws_profile` are rejected; credentials come from Atmos Auth.

---

### Question 12
<!-- objective: 1.1 fixture: q0012 -->

A developer used to Terraform `generate` blocks writes this CloudFormation component:

```yaml
components:
  aws/cloudformation:
    topic:
      stack_name: "{{ .vars.stage }}-topic"
      path: template.yaml
      generate:
        template.yaml:
          Resources:
            Topic:
              Type: AWS::SNS::Topic
```

What happens when the team runs `atmos validate stacks`?

- **a) It fails with an error, because CloudFormation components do not support a `generate` section** <-
- b) It passes, and the next lifecycle command writes `template.yaml` into the component folder
- c) It passes, and Atmos ignores `generate` because `path` already references a template file
- d) It fails only because `generate` and `path` use the same file name; renaming the file fixes it

> **Explanation:** Stack processing rejects a `generate` section on a CloudFormation component (also in its
> `overrides` or the type-level section), so `validate stacks` and even `describe component` fail; the hint points to
> an inline `template:` or a file referenced with `path:`. The section is never written to disk, is not silently
> ignored, and is rejected whatever file names it uses.

---

### Question 13
<!-- objective: 3.1 -->

`atmos aws cloudformation output` refuses a stack that is not deployed. In which THREE stack statuses does it fail
with a "not deployed" error instead of printing Outputs? (Select THREE)

- **a) `REVIEW_IN_PROGRESS`, left by a `diff` on a component that was never applied** <-
- b) `UPDATE_ROLLBACK_COMPLETE`, after a failed update restored the previous version
- **c) `ROLLBACK_COMPLETE`, after the first create failed and rolled back** <-
- d) `UPDATE_COMPLETE_CLEANUP_IN_PROGRESS`, while a successful update removes replaced resources
- **e) `CREATE_FAILED`** <-
- f) `UPDATE_COMPLETE`

> **Explanation:** A `REVIEW_IN_PROGRESS` stub, a create that failed and rolled back, and a failed create carry no
> deployed resources, so `output` stops with a "not deployed" error and a hint to apply or delete the stack first. A
> stack in `UPDATE_ROLLBACK_COMPLETE` still runs its previous working version, and a stack cleaning up after a
> successful update or in `UPDATE_COMPLETE` is deployed, so their Outputs are read normally.

---

### Question 14
<!-- objective: 5.2 fixture: q0014 -->

Atmos Auth resolves `platform-dev` as the identity of the `api` component, and the component declares a default
direct target in the `prod` stack:

```yaml
provision:
  default: prod
  targets:
    prod:
      kind: aws/cloudformation
      auth:
        identity: prod-deployer
```

An engineer runs `atmos aws cloudformation watch api -s prod` with no `--identity` flag and no `ATMOS_IDENTITY`.
Which identity does Atmos use to read the stack's events?

- a) `platform-dev`, because `watch` only reads events and target auth covers change sets
- b) `platform-dev` first, then `prod-deployer` if the stack is not found with the first identity
- c) Neither; `watch` uses the AWS SDK default credential chain, as `--identity=false` does
- **d) `prod-deployer`, the identity declared by the default direct target, as for `apply`** <-

> **Explanation:** Target authentication covers every direct stack operation, not only creating and executing
> change sets: with no explicit identity, Atmos authenticates as the identity declared by the selected or default
> `kind: aws/cloudformation` target, so reading events with `watch` (or `logs`) uses `prod-deployer`. Atmos never
> tries a second identity after a failure, and the SDK default credential chain is used only when authentication is
> disabled with `--identity=false`.

---

### Question 15
<!-- objective: 1.1 fixture: q0015 -->

A stack manifest sets defaults for every CloudFormation component in the type-level `aws/cloudformation:` section
(next to `vars:` and `components:`). Which TWO entries does `atmos validate stacks` accept there? (Select TWO)

- **a) `region: us-east-2`** <-
- b) `parameters: {Environment: prod}`
- **c) A `provision:` map with an `artifacts` target of `kind: aws/s3`** <-
- d) `tags: {owner: platform, cost-center: shared}`
- e) `capabilities: [CAPABILITY_IAM, CAPABILITY_NAMED_IAM]`

> **Explanation:** The type-level `aws/cloudformation:` section takes only shared defaults such as `region`,
> `timeout`, `vars`, `env`, `settings`, `hooks`, `auth`, `dependencies`, `source` and `provision`; the region becomes
> the default of every CloudFormation component, and the `artifacts` target is merged into each component's
> `provision.targets`. CloudFormation-specific component fields such as `parameters`, `tags` and `capabilities` are
> rejected there by the schema (`additionalProperties ... not allowed`) and belong on the components.

---

### Question 16
<!-- objective: 2.2 -->

The `queue` component has never been deployed. A developer runs `atmos aws cloudformation diff queue -s dev` to
preview it, and CloudFormation registers an empty stack for the preview. What happens to that stack?

- a) It stays in `REVIEW_IN_PROGRESS` until someone runs `atmos aws cloudformation delete queue -s dev`
- b) No stack is registered, because `diff` refuses to preview a stack that does not exist yet
- c) `diff` deletes it, together with any other `REVIEW_IN_PROGRESS` stack of the component that it finds
- **d) `diff` removes it after the preview, because this run created it and it is still in `REVIEW_IN_PROGRESS`** <-

> **Explanation:** Previewing a new stack creates a CREATE change set, which registers an empty `REVIEW_IN_PROGRESS`
> stack; `diff` (and its alias `plan`) removes that placeholder after the preview, but only when this invocation
> created it and it is still in that state. A stack that already existed, including a stub left by
> `changeset create`, is never deleted by a preview, and no manual `delete` is needed for a `diff` placeholder.

---

### Question 17
<!-- objective: 1.2 fixture: q0017 -->

The `cache` component is configured like this and is applied to the `prod` stack:

```yaml
components:
  aws/cloudformation:
    cache:
      metadata:
        labels: {team: data, cost-center: analytics}
        tags: [production, tier-1]
      vars:
        owner: data-team
      stack_name: "{{ .vars.stage }}-cache"
      path: template.yaml
```

Which stack tags does Atmos send to CloudFormation for `prod-cache`?

- a) `team` and `cost-center`, because `metadata.labels` become stack tags by default
- **b) None, because only the component's `tags:` map is sent to CloudFormation as tags** <-
- c) `production` and `tier-1`, because `metadata.tags` values are sent as stack tags
- d) `owner`, because the component's `vars` are added the way Terraform `default_tags` work

> **Explanation:** Atmos `metadata.labels` and `metadata.tags` are selection metadata for commands such as `--labels`
> and `--tags`; they never flow into CloudFormation stack tags on their own. Every stack tag must be declared in the
> component's `tags:` map, and `vars` are not sent as tags either, so this component has no stack tags at all.

---

### Question 18
<!-- objective: 4.1 -->

`stackset create` created the `baseline` StackSet with instances in two accounts. Someone then adds a third account
to the target's `accounts` list and runs `atmos aws cloudformation stackset update baseline -s org`. What happens?

- a) Atmos creates an instance in the new account and then updates the two existing instances
- b) Atmos reconciles membership, adding the new account and removing instances that are no longer listed
- **c) The StackSet and its two existing instances are updated, and no instance is created for the new account** <-
- d) The command fails because the StackSet already exists; delete it and run `stackset create` again

> **Explanation:** `stackset update` sends the component's current template, parameters and capabilities to the
> existing StackSet and waits until the update reaches the instances it already has. It does not add or remove
> instances, so the new account gets nothing; instances are created only by `stackset create` or directly in AWS.
> `update` is the verb for an existing StackSet, so it does not require deleting and re-creating it.

---

### Question 19
<!-- objective: 1.3 fixture: q0019 -->

`atmos.yaml` sets `templates.settings.enabled: true`. The `reports` component uses `path: template.yaml`, and the
file contains:

```yaml
Resources:
  Store:
    Type: AWS::S3::Bucket
    Properties:
      BucketName: "{{ .vars.stage }}-reports"
```

What does `atmos aws cloudformation render reports -s staging` print for `BucketName`?

- a) `staging-reports`, because enabled Go templating also renders template files
- b) An error, because Atmos rejects a template file that contains `{{` delimiters
- **c) `"{{ .vars.stage }}-reports"`, because a file referenced by `path:` is used as written** <-
- d) `-reports`, because the file is rendered without the stack's `vars` in scope

> **Explanation:** A template file referenced by `path:` is sent exactly as written: Atmos renders neither Go
> templates nor YAML functions in it, whatever `templates.settings.enabled` says, so the delimiters stay literal and
> CloudFormation would receive them. The same text in an inline `template:` is rendered per stack (here
> `staging-reports`); use an inline template, or `template: !include <file> | eval`, when a template needs per-stack
> values. The file is not rejected and is not rendered with an empty context.

---

### Question 20
<!-- objective: 2.2 -->

A reviewer approved a change set created with `atmos aws cloudformation changeset create app -s prod`. Before it is
executed, a developer edits the component's `template.yaml`. What does
`atmos aws cloudformation changeset execute app -s prod --changeset-name <name>` deploy?

- a) The edited template, because `changeset execute` re-renders `template.yaml` and updates the change set first
- b) Nothing, because `changeset execute` fails when `template.yaml` changed after the change set was created
- c) The reviewed template, but without the component's `stack_policy`, which change sets cannot carry
- **d) The template stored in the reviewed change set; the edit needs a new change set** <-

> **Explanation:** Named `changeset execute` does not read the template file: it executes the template stored in the
> reviewed change set, so an edit made afterwards needs a new change set. It loads only a configured `stack_policy`,
> which it installs before updating an existing stack (or after a successful create), even though `CreateChangeSet`
> itself has no policy parameter. Atmos does not re-render or compare the file at execute time.

---

### Question 21
<!-- objective: 5.2 -->

An engineer wants to capture the event history of the `prod-app` stack in a file using only stdout redirection,
as in `> events.txt`. Which statement is correct?

- **a) `logs` writes every event to stdout, including FAILED ones, while `watch` prints its events on stderr** <-
- b) Both `logs` and `watch` write their event lines to stdout, so either command fills `events.txt` on its own
- c) `logs` writes successful events to stdout but sends FAILED events to stderr as errors
- d) `watch` writes events only to the Atmos log file, so neither command fills `events.txt`

> **Explanation:** `logs` is a pipeable data command, so it writes every event line, FAILED ones included, to stdout.
> `watch` is live human-facing status: it prints events on the UI channel (stderr), with a spinner on a terminal, so
> redirecting only its stdout captures no events. Neither command splits events across channels by outcome or writes
> them only to a log file.

---

### Question 22
<!-- objective: 2.3 -->

A GitHub Actions job runs `atmos aws cloudformation apply app -s prod` without `--auto-approve`. Stdin is not a
terminal. What happens?

- a) Apply waits for an answer on stdin until the job's timeout cancels it
- b) Apply approves on its own, because it detects `CI=true` in the environment
- c) Apply creates and prints the change set, then fails at the prompt and leaves the change set behind
- **d) Apply fails before it creates a change set, asking for `--auto-approve`** <-

> **Explanation:** Without `--auto-approve` and without a terminal on stdin, `apply` cannot ask, so it fails fast with
> an error that requires `--auto-approve` in a non-interactive session, before it packages or creates anything in AWS.
> It does not hang waiting for input, a `CI` variable does not approve the operation (only the flag, or `deploy`,
> whose flag defaults to `true`, does), and no change set is left behind.

---

### Question 23
<!-- objective: 2.3 -->

The `ledger` stack was applied with `termination_protection: true`. To retire it, an engineer sets
`termination_protection: false`, runs `atmos aws cloudformation apply ledger -s prod`, and then runs
`atmos aws cloudformation delete ledger -s prod`. What happens?

- a) `delete` succeeds, because the second `apply` turned termination protection off
- **b) `delete` is still refused until it is run with `--disable-termination-protection`** <-
- c) `delete` turns protection off by itself, because the configuration now says `false`
- d) `delete` succeeds with `--auto-approve`, which also bypasses termination protection

> **Explanation:** `apply` only ever turns termination protection on, never off, so the live stack is still protected.
> `delete` checks both the component setting and the live stack, refuses a protected stack with a "termination
> protection enabled" error, and points to `--disable-termination-protection`; it never disables protection silently.
> `--auto-approve` only skips the confirmation prompt.

---

### Question 24
<!-- objective: 4.1 -->

A `kind: aws/stackset` target sets `permission_model: self_managed`, in lower case. What happens when the team runs
`atmos aws cloudformation stackset create baseline -s org`?

- **a) Atmos rejects the value before any AWS call and names `SERVICE_MANAGED` and `SELF_MANAGED` as valid** <-
- b) Atmos accepts it, because permission model values are matched without regard to case
- c) Atmos sends the value to AWS, and the `CreateStackSet` call returns a validation error
- d) Atmos ignores the unknown value and falls back to the default permission model, which is `SERVICE_MANAGED`

> **Explanation:** `permission_model` must be exactly `SELF_MANAGED` or `SERVICE_MANAGED`; any other value is rejected
> locally, before any AWS call (a static dry run reports it too), with a hint that lists the valid models. The match
> is not case-insensitive, the value never reaches the API, and an omitted `permission_model` defaults to
> `SELF_MANAGED`, not `SERVICE_MANAGED`.

---

### Question 25
<!-- objective: 3.1 -->

A read-only CI role is allowed `cloudformation:DescribeStacks` and nothing else. Output masking is left at its
default. What happens when the role runs `atmos aws cloudformation output app -s prod`?

- a) It prints all Outputs, because reading stack Outputs needs only `DescribeStacks`
- b) It prints the Outputs unmasked, with a warning that `NoEcho` metadata was unreadable
- **c) It fails before printing any value, because masking also needs `cloudformation:GetTemplate`** <-
- d) It takes `NoEcho` metadata from the local template file, so no other permission is needed

> **Explanation:** With masking enabled, presenting Outputs reads the deployed template's `NoEcho` metadata, so the
> command needs both `cloudformation:DescribeStacks` and `cloudformation:GetTemplate`. When that metadata cannot be
> read, presentation stops before any value is printed; there is no unmasked fallback. The check uses the deployed
> template, not a local file or a source download, and `--mask=false` turns presentation masking off.

---

### Question 26
<!-- objective: 1.3 fixture: q0026 -->

The stack manifest `stacks/deploy/dev.yaml` and the template file look like this:

```yaml
# stacks/deploy/dev.yaml
components:
  aws/cloudformation:
    worker:
      template: !include ../../components/cloudformation/worker/template.yaml | eval
```

```yaml
# components/cloudformation/worker/template.yaml
Resources:
  Worker:
    Type: AWS::Lambda::Function
    Properties:
      Code:
        ZipFile: !include ./src/index.py
      Tags: !include ./tags.yaml
```

Where does Atmos look for `./src/index.py`, and what does `Code.ZipFile` contain?

- a) In `stacks/deploy/src/`, next to the manifest with the outer `!include`; the file's text
- b) In `components/cloudformation/worker/src/`; an error, because only YAML and JSON files can be included
- **c) In `components/cloudformation/worker/src/`; the file's text as a string** <-
- d) In `components/cloudformation/worker/src/`; the text, which `!include` would also load without `| eval`

> **Explanation:** With `| eval`, a nested `!include` inside the template resolves `./` and `../` relative to the
> template file itself, not the stack manifest, and a non-YAML file loads as a string, which is how a handler lands
> in `ZipFile`; a nested YAML file such as `tags.yaml` loads as structured data. Without `| eval`, the included
> template is data and its `!include` tags are not evaluated, because `| eval` is a deliberate opt-in.

---

### Question 27
<!-- objective: 4.2 -->

A StackSet target is written like this:

```yaml
provision:
  targets:
    org-baseline:
      kind: aws/stackset
      accounts: [111111111111, 222222222222]
      regions: ["us-east-1"]
```

What happens when the team runs `atmos aws cloudformation stackset create baseline -s org`?

- a) Atmos converts both numbers to 12-digit strings and creates the two instances
- b) Atmos drops the numeric entries and creates the StackSet without instances
- **c) Atmos rejects the list before creating anything and asks for quoted account IDs** <-
- d) Atmos passes the numbers through, and the `CreateStackInstances` call is rejected by AWS

> **Explanation:** Account IDs must be quoted 12-digit strings, such as `accounts: ["111111111111"]`. An unquoted YAML
> number, a mixed-type list or a malformed region is rejected before Atmos creates or updates a StackSet, because
> silently dropping values could create an empty StackSet; a static dry run reports the same error. Atmos neither
> converts the numbers nor leaves the check to AWS.

---

### Question 28
<!-- objective: 1.4 -->

A `kind: steps` hook on `before.aws/cloudformation.apply` archives `src/` with an `archive` step and uploads the zip
with a `publish` step to the S3 key in `vars.artifact_key`. The template passes the `ArtifactBucket` and
`ArtifactKey` parameters to the Lambda's `Code.S3Bucket` and `Code.S3Key`. After a code change, the team applies again
with the same `artifact_key`, and the function still runs the old code. Why?

- a) The stack's `kind: aws/s3` packaging target uploads only the template, so the zip must also be listed there
- **b) CloudFormation updates the function only when `S3Key` changes, so each release needs a new artifact key** <-
- c) `publish` rewrote `Code.S3Key` to a content-hash key, so the template still points at the previous upload
- d) A `before` hook runs after the change set is created, so the upload must move to an `after.` event

> **Explanation:** Because the template only passes the key along, CloudFormation sees no change to `Code.S3Key` and
> leaves the function untouched even though new code was uploaded under the same key; use a new key per release.
> `publish` uploads the archive (skipping unchanged content) but never rewrites template references, and the `aws/s3`
> packaging target is for the template body only. `before` hooks run before the change set is created, which is why
> the docs package assets there.

---

### Question 29
<!-- objective: 1.4 fixture: q0029 -->

The `dev` stack manifest declares hooks at three levels:

```yaml
hooks:
  slack: {events: [after.aws/cloudformation.apply], kind: command, command: ./notify.sh}
aws/cloudformation:
  hooks:
    guard: {events: [before.aws/cloudformation.diff], kind: command, command: cfn-guard}
components:
  aws/cloudformation:
    queue:
      path: template.yaml
      hooks:
        bundle: {events: [before.aws/cloudformation.apply], kind: command, command: ./bundle.sh}
```

Which hooks does `atmos describe component queue -s dev` show for the component?

- a) Only `bundle`, because a CloudFormation component uses just its own `hooks`
- b) `bundle` and `slack`, because the schema rejects `hooks` under `aws/cloudformation:`
- c) `bundle` and `guard`, because top-level `hooks` apply only to Terraform components
- **d) `bundle`, `guard` and `slack`** <-

> **Explanation:** A CloudFormation component's hooks are merged from the stack's top-level `hooks:`, the type-level
> `aws/cloudformation: hooks:` section and the component's own `hooks:`, so all three appear. The schema accepts
> `hooks` in the type-level section, and top-level hooks are not limited to Terraform components.

---

### Question 30
<!-- objective: 5.3 fixture: q0030 -->

The `db` component sets a `stack_policy` in its configuration. An auditor wants to see the stack policy CloudFormation
is actually enforcing on the deployed `prod-db` stack right now. Which command shows it?

- **a) `atmos aws cloudformation get policy db -s prod`** <-
- b) `atmos describe component db -s prod --query .stack_policy`
- c) `atmos aws cloudformation get template db -s prod`
- d) `atmos aws cloudformation render db -s prod`

> **Explanation:** `get policy` reads the policy CloudFormation enforces on the deployed stack (`GetStackPolicy`),
> which can differ from the configured `stack_policy`; when the stack has no policy it says so instead of printing an
> empty body. `describe component` shows the configured value, not the live one, `get template` returns the deployed
> template rather than its policy, and `render` prints the local template.

---

### Question 31
<!-- objective: 6.1 -->

Which TWO settings does `atmos aws cloudformation backend create` apply to the template-packaging bucket?
(Select TWO)

- **a) Bucket versioning** <-
- b) Default encryption with SSE-KMS and the AWS managed `aws/s3` key
- **c) All four S3 Block Public Access settings** <-
- d) A lifecycle rule that expires noncurrent object versions
- e) S3 Object Lock in governance mode

> **Explanation:** `backend create` enables versioning, AES-256 (SSE-S3) default encryption and all four Block Public
> Access settings on the packaging bucket. It does not configure SSE-KMS, a lifecycle rule for noncurrent versions, or
> Object Lock.

---

### Question 32
<!-- objective: 2.3 fixture: q0032 -->

Which TWO statements about the `deploy` and `destroy` verbs of `atmos aws cloudformation` are true? (Select TWO)

- **a) `destroy` is an alias of `delete`, so on a terminal it prompts unless `--auto-approve` is passed** <-
- b) `deploy` skips the change set and updates the stack directly, which saves time in CI pipelines
- **c) `deploy` is `apply` with `--auto-approve` defaulting to `true`; `--auto-approve=false` makes it ask** <-
- d) `destroy` deletes without a prompt, because for automation its `--auto-approve` flag defaults to `true`
- e) `destroy` exists only as `atmos stack destroy`; under `atmos aws cloudformation` the only verb is `delete`

> **Explanation:** `destroy` is registered as an alias of `delete`, so it behaves exactly like `delete`, including the
> confirmation prompt on a terminal. `deploy` is `apply` with `--auto-approve` defaulting to `true`, and
> `deploy --auto-approve=false` shows the changes and asks like `apply`. `deploy` uses the same change set flow as
> `apply` instead of updating the stack directly, `destroy` has no `--auto-approve` default of its own, and
> `atmos aws cloudformation destroy` exists next to `atmos stack destroy`.

---

### Question 33
<!-- objective: 5.3 -->

A team writes a retry policy for CloudFormation failures. Its pipelines run both `atmos aws cloudformation deploy`
and `atmos aws cloudformation plan`. Which statement about the error events is correct?

- a) A `deploy` failure emits `aws/cloudformation.deploy.error`, which a rule on `apply.error` never matches
- **b) A `deploy` failure emits `aws/cloudformation.apply.error`, and `plan` emits `aws/cloudformation.diff.error`** <-
- c) A `plan` failure emits `aws/cloudformation.plan.error`, which a rule on `diff.error` never matches
- d) Both commands emit one shared `aws/cloudformation.error` event, so a rule cannot tell them apart

> **Explanation:** Error events use canonical lifecycle names, so CloudFormation `deploy` failures emit
> `aws/cloudformation.apply.error` and `plan` failures emit `aws/cloudformation.diff.error`; alias spellings are also
> accepted in selectors and normalized. A rule on `apply.error` therefore covers `deploy`, and a rule on `diff.error`
> covers `plan`. There is no single shared `aws/cloudformation.error` event: each error event names the operation
> that failed.

---

### Question 34
<!-- objective: 4.2 -->

A component deploys through a direct target selected by `provision.default: shared`:

```yaml
provision:
  default: shared
  targets:
    shared:
      kind: aws/cloudformation
      auth:
        identity: shared-deployer
```

During an incident, an engineer runs `atmos aws cloudformation apply app -s prod --identity=break-glass`. Which
identity performs the stack operations?

- a) `shared-deployer`, because a target's declared `auth.identity` always takes precedence
- b) `shared-deployer`, because `--identity` is ignored when the selected target has an `auth` block
- c) Both: Atmos signs in as `break-glass` and then assumes `shared-deployer` from it for the target
- **d) `break-glass`, because an explicit `--identity` overrides the target's declared identity** <-

> **Explanation:** A target's `auth` block supplies the default identity for its destination, but an explicit
> `--identity` (or `ATMOS_IDENTITY`) overrides it for direct stack operations, S3 uploads and StackSet create or
> update. The declared identity is used only when no identity is requested, `--identity` is not ignored because the
> target has `auth`, and Atmos does not chain one identity into the other.

---

### Question 35
<!-- objective: 3.2 -->

A consumer component reads five different Outputs of the `vpc` producer in the same stack. Which statement about the
`DescribeStacks` calls is correct?

- a) `!aws.cloudformation.output` caches each producer's Outputs for the whole command, so five tags cost one call
- **b) Each `!aws.cloudformation.output` evaluation makes its own call; `atmos.Component` caches the producer per command** <-
- c) `atmos.Component` calls `DescribeStacks` once per template expression, so it costs more calls than the tag
- d) `atmos.Component` stores results on disk and reuses them in later Atmos commands until the stack changes

> **Explanation:** Atmos does not cache `!aws.cloudformation.output`: every evaluation calls `DescribeStacks` again and
> returns the value deployed at that moment. `atmos.Component` resolves `.outputs` through the same lookup but caches
> the component's sections for the duration of one Atmos command, which is the documented choice for several values
> from one producer. That cache lives in memory for one command, not on disk across commands.

---

### Question 36
<!-- objective: 4.2 fixture: q0036 -->

A component's direct target declares two identities and selects neither:

```yaml
provision:
  default: shared
  targets:
    shared:
      kind: aws/cloudformation
      auth:
        identities:
          shared-admin: {}
          shared-audit: {}
```

What happens when `atmos aws cloudformation plan ledger -s prod` runs without `--identity`?

- a) Atmos uses `shared-admin`, the first identity declared under `auth.identities`
- b) Atmos uses the component's own identity for the target without a warning
- **c) The command fails before any AWS call, because nothing selects an identity for the target** <-
- d) Atmos asks which identity to use in a terminal, and fails only when no terminal is attached

> **Explanation:** When a target declares `auth.identities`, something must select one: `auth.identity`, exactly one
> entry with `default: true`, or `--identity` on the command; otherwise validation fails before any AWS call (a dry
> run reports it too). Atmos does not pick the first entry or fall back to the component's identity, and a target that
> marks two identities `default: true` is an error rather than a prompt, unlike duplicate defaults at the component
> level.

---

### Question 37
<!-- objective: 3.2 -->

In the `dev` stack, `app` sets `parameters.VpcId: !aws.cloudformation.output vpc VpcId` and declares no
dependencies. Neither stack exists yet. A pipeline runs
`atmos aws cloudformation apply --all -s dev --auto-approve`. What must the team do so that `vpc` is deployed first?

- **a) Declare `vpc` in the `dependencies.components` of `app`** <-
- b) Nothing, because Atmos adds a graph edge for every `!aws.cloudformation.output` reference
- c) Nothing, because a bulk apply resolves every YAML function before it deploys anything
- d) Use `--affected` instead of `--all`, because affected runs order components by their output references

> **Explanation:** Bulk runs build their order from declared dependencies (`dependencies.components`, or the legacy
> `settings.depends_on`), not from output references, and each component's YAML functions are resolved only when its
> own node runs, after its dependencies completed. Without a declared dependency `app` can run before `vpc` exists.
> `--affected` changes which components are selected, not how output references are ordered.

---

### Question 38
<!-- objective: 3.3 -->

A script runs `atmos aws cloudformation list -s dev --status create_complete,CREATED`. What happens?

- a) Atmos lists the stacks in `CREATE_COMPLETE` and silently ignores `CREATED`
- b) Atmos sends both values to AWS, and `ListStacks` answers with a `ValidationError`
- **c) Atmos fails before authenticating, naming `CREATED` and listing every valid status** <-
- d) Atmos fails on `create_complete`, because status values must be written in upper case

> **Explanation:** `--status` values are matched case-insensitively against the CloudFormation stack statuses, so
> `create_complete` is valid, and they are validated locally first: an unknown value fails at once with an error that
> names it and lists every valid status, before authentication and before any AWS call. Unknown values are never
> ignored or passed to the API.

---

### Question 39
<!-- objective: 2.4 fixture: q0039 -->

In the `dev` stack, `api` declares `dependencies.components: [{name: vpc}]`. In which order do
`atmos aws cloudformation apply --all -s dev` and `atmos aws cloudformation delete --all -s dev` process the two
components?

- a) Both commands run alphabetically: `api` first, then `vpc`
- b) Both commands run prerequisites first: `vpc`, then `api`
- c) Both commands run `api` and `vpc` in parallel, since they share a stack
- **d) `apply` runs `vpc` then `api`; `delete` runs `api` then `vpc`** <-

> **Explanation:** With `--all`, `apply` (like `deploy`, `diff`, `validate` and `render`) processes the selected
> components in dependency order, prerequisites first, while `delete --all` runs in reverse dependency order, consumers
> first, so a producer is never deleted before the stacks that read from it. The order comes from the dependency
> graph, not from names, and the components run one after another, not in parallel.

---

### Question 40
<!-- objective: 2.1 fixture: q0040 -->

In the `dev` stack, `web` uses an unformatted `template.yaml`, `web-canary` sets `metadata.component: web` and uses
the same file, `data` uses a well-formatted file, and `alarms` has an inline `template:`. Which THREE statements about
`atmos aws cloudformation fmt --all -s dev --check` are true? (Select THREE)

- **a) It checks every selected template and fails once at the end, listing the unformatted file** <-
- b) It stops at the first unformatted template and exits non-zero without ever checking the `data` template
- **c) `web` and `web-canary` share one check, because the file is identified by its resolved path** <-
- **d) `alarms` is skipped with a warning instead of failing the run** <-
- e) It calls the CloudFormation `ValidateTemplate` API on each template before it checks the formatting
- f) It first uploads every template larger than 51,200 bytes to the component's `aws/s3` packaging target

> **Explanation:** In a bulk check, `fmt --check` prints a line for each selected template and fails once at the end
> with one error that lists every unformatted file, rather than stopping at the first one. Components that point at
> the same file share one check per run, and a component with an inline `template:` is skipped with a warning because
> there is no file to format. Formatting never calls CloudFormation and never uploads templates to a packaging target.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | b | 11 | a | 21 | a | 31 | a,c |
| 2 | a | 12 | a | 22 | d | 32 | a,c |
| 3 | a | 13 | a,c,e | 23 | b | 33 | b |
| 4 | a | 14 | d | 24 | a | 34 | d |
| 5 | b | 15 | a,c | 25 | c | 35 | b |
| 6 | c | 16 | d | 26 | c | 36 | c |
| 7 | d | 17 | b | 27 | c | 37 | a |
| 8 | a,c | 18 | c | 28 | b | 38 | c |
| 9 | b | 19 | c | 29 | d | 39 | d |
| 10 | b | 20 | d | 30 | a | 40 | a,c,d |
