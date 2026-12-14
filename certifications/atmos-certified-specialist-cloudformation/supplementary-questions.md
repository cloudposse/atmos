# Atmos Certified Specialist - CloudFormation (ACS-CFN-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as how the operation `timeout` behaves, what a StackSet takes from the component and its
target, deleting a shared packaging bucket, a stack without Outputs, `fmt --check` in CI, the legacy region setting,
preview changesets, Output values as strings, a failed changeset execution, target identities, single-file and
directory sources, stack tags in the AWS CLI list form, when a stack policy is installed, reading drift details and
the `template`/`path` rule, all under the `2026-12` edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.3 -->

A CloudFormation component sets `timeout: 20m`, and an engineer deploys it with
`atmos aws cloudformation apply`. Which THREE statements about this deadline are correct? (Select THREE)

- a) The component `timeout` replaces an earlier deadline set by the caller, so the operation always gets 20 minutes
- **b) When the deadline expires, Atmos stops waiting, but the AWS operation is not cancelled or rolled back** <-
- **c) `after` hooks still run, with the operation's outcome, when the deadline expires** <-
- d) Each API call gets its own 20-minute deadline, so a long apply can run well past 20 minutes in total
- **e) For an interactive apply, the time spent reviewing the preview and confirming counts toward it** <-
- f) The deadline bounds only waiting for completion, not the API calls or the changeset preparation

> **Explanation:** A configured `timeout` gives one shared deadline that covers the operation's API calls, changeset
> preparation and waiting for completion, so neither a per-call deadline nor a wait-only deadline is right. For an
> interactive apply, reviewing the preview and confirming also count toward it, and `after` hooks still run with the
> outcome. Expiry cancels only Atmos's own requests and its waiting, not the CloudFormation operation, so check the
> stack's status before retrying. A caller's earlier deadline still takes precedence over the component `timeout`.

---

### Question 2
<!-- objective: 4.1 -->

A component declares `stack_name: org-guardrails`, `role_arn: arn:aws:iam::111111111111:role/cfn-deployer`, and one
`kind: aws/stackset` target with `administration_role_arn` and `execution_role_name`. An engineer runs
`atmos aws cloudformation stackset create guardrails -s core-gbl-root`. Which statement is correct?

- a) The StackSet is named `guardrails` after the component, and `stack_name` names only direct stacks
- b) The component's `role_arn` is sent as the StackSet administration role in place of the target's ARN
- c) Accounts added to the target's `accounts` list later get instances on the next `stackset update`
- **d) The StackSet is named `org-guardrails`, and the target supplies its administration role** <-

> **Explanation:** The stackset commands name the StackSet with the component's `stack_name` (`stackset delete` and
> `stackset instances` use it directly), and the create request takes the administration role and execution role
> name from the StackSet target, not from the component's `role_arn`, which is the role CloudFormation assumes for a
> direct stack. `stackset update` updates the existing instances without changing their account or region
> membership, so it does not add instances for newly listed accounts.

---

### Question 3
<!-- objective: 6.1 fixture: q0163 -->

Components in several stacks package oversized templates into one shared `kind: aws/s3` target bucket,
`acme-shared-cfn-templates`, each with its own `prefix`. To clean up the `network` component's packaged templates,
an engineer runs `atmos aws cloudformation backend delete network -s dev --force`. What happens?

- a) Atmos deletes only the objects under the `network` prefix and keeps the shared bucket
- b) Atmos removes the current objects but keeps their noncurrent versions, so the bucket stays
- **c) Atmos deletes every object, version and delete marker in the whole bucket, then the bucket itself** <-
- d) Atmos refuses because other components still use the bucket, and names them in the error

> **Explanation:** `backend delete` is irreversible: it lists every object in the bucket, including all versions and
> delete markers, deletes them in batches, and finally deletes the empty bucket. The target's `prefix` only places
> uploads and does not scope the deletion, so templates that other components packaged into the same bucket are
> deleted too. Atmos does not check which other components use the bucket, so run it only for a bucket that belongs
> to the component alone.

---

### Question 4
<!-- objective: 3.1 -->

A deployed stack, `dev-iam-baseline`, declares no `Outputs`. A pipeline runs
`atmos aws cloudformation output iam-baseline -s dev`, once with the default format and once with `--format=json`.
What do the two runs print?

- a) Both runs fail, because a stack without Outputs is treated like a stack that is not deployed
- b) The default run prints an empty `KEY`/`VALUE` table, and the JSON run prints nothing at all
- **c) The default run says the stack has no outputs, and the JSON run prints an empty `{}` object** <-
- d) The default run says the stack has no outputs, and the JSON run fails with a missing-key error

> **Explanation:** With the default `table` format, a deployed stack without Outputs prints the message
> `Stack dev-iam-baseline has no outputs` instead of an empty table. `--format=json` and the other structured formats
> still print an empty document, so pipelines keep getting parseable output, and the command succeeds. Only a stack
> that is not deployed (for example `REVIEW_IN_PROGRESS` or a failed create) is an error, and a missing-key error
> applies only when a specific key is requested.

---

### Question 5
<!-- objective: 2.1 fixture: q0165 -->

The `queue` component points at this template with `path: template.yaml`:

```yaml
Resources:
    Jobs:
        Type: AWS::SQS::Queue   # work queue
```

A CI job runs `atmos aws cloudformation fmt queue -s dev --check`. What does the command do?

- a) Prints a unified diff of the formatting changes it would make, and exits 0
- b) Rewrites the file with two-space indentation, then exits non-zero so the CI job notices
- c) Prints `queue: formatted` because only the indentation differs, and exits 0
- **d) Prints the file path with `not formatted`, leaves the file as is, and exits non-zero** <-

> **Explanation:** With `--check`, `fmt` never writes. An unformatted template prints its path followed by
> `not formatted`, and a single-component run exits non-zero with an error that the template is not formatted;
> a formatted one prints `already formatted` and exits 0. It does not print a diff, and the `formatted` line appears
> only after a real write without `--check`, which rewrites the file in place.

---

### Question 6
<!-- objective: 1.1 fixture: q0166 -->

A stack manifest still uses the deprecated region setting on two components (templates omitted):

```yaml
aws/cloudformation:
  region: eu-north-1
components:
  aws/cloudformation:
    queue:
      stack_name: dev-queue
      settings:
        aws_cloudformation:
          region: ap-south-1
    topic:
      stack_name: dev-topic
      region: eu-central-1
      settings:
        aws_cloudformation:
          region: ap-south-1
```

Which regions does `atmos describe component` resolve for `queue` and `topic`?

- **a) `queue`: `ap-south-1`; `topic`: `eu-central-1`** <-
- b) `queue`: `eu-north-1`; `topic`: `eu-central-1`
- c) `queue`: `ap-south-1`; `topic`: `ap-south-1`
- d) `queue`: `eu-north-1`; `topic`: `ap-south-1`

> **Explanation:** The legacy `settings.aws_cloudformation.region` still works with a deprecation warning, and Atmos
> normalizes it to `region` in each scope before the scopes merge. A component-level legacy value therefore still
> beats the type default `eu-north-1`, and when both spellings appear at the same scope, `region` wins over the legacy
> key. Migrate with `atmos doctor --only=cloudformation-region --fix`.

---

### Question 7
<!-- objective: 2.2 -->

Before an approval, a reviewer runs `atmos aws cloudformation plan vpc -s prod` against an existing stack. Which
statement about the changeset that this involves is correct?

- a) `plan` keeps its changeset, so `changeset execute` can run the reviewed change later
- **b) `plan` creates a temporary changeset, shows it, and deletes it, even when it is empty** <-
- c) `plan` renders the template locally like `render`; only `diff` creates a changeset in AWS
- d) `plan` deletes the changeset only when it has changes, and keeps an empty one as a record

> **Explanation:** `plan` is an alias for `diff`: both authenticate, create a temporary changeset, display the
> predicted changes and always delete the changeset, including an empty one and one whose rendering failed. A
> cleanup failure is returned as an error, so a preview never reports success while leaving a changeset behind.
> Only `changeset create` keeps a changeset for `changeset execute`.

---

### Question 8
<!-- objective: 3.2 -->

The producer template of the `vpc` component declares this Output:

```yaml
Outputs:
  PrivateSubnetIds:
    Value: !Join [",", [!Ref SubnetA, !Ref SubnetB]]
```

A Terraform component reads it with `subnet_ids: !aws.cloudformation.output vpc PrivateSubnetIds`. What value does
`subnet_ids` receive?

- a) A YAML list of two subnet IDs, because Atmos splits comma-separated Output values
- **b) One string such as `subnet-0a1,subnet-0b2`, exactly as `DescribeStacks` reports it** <-
- c) A list, when the key is written as a YQ expression such as `.PrivateSubnetIds | split(",")`
- d) A list, because Atmos decodes JSON-like Output values before passing them on

> **Explanation:** CloudFormation reports every Output value as a string, and the function returns that value
> unchanged: Atmos does not split, decode or convert it. The `output-key` argument is a direct key lookup, and YQ
> expressions are not supported in it. Split the string in the consumer, or export the subnets as separate Outputs.

---

### Question 9
<!-- objective: 2.2 -->

An engineer executes a reviewed changeset:

```bash
atmos aws cloudformation changeset execute app -s staging --changeset-name "$CHANGESET" --auto-approve
```

A resource fails, and CloudFormation rolls the stack back to `UPDATE_ROLLBACK_COMPLETE`. What does the command do?

- a) Exits 0, because the stack ended in a `_COMPLETE` status after the rollback
- b) Returns when CloudFormation accepts the execution, without waiting for the outcome
- **c) Streams stack events until the rollback ends, then exits non-zero** <-
- d) Deletes the stack after the failed update, so the next attempt starts from scratch

> **Explanation:** `changeset execute` streams stack events until the operation finishes and exits non-zero when the
> stack ends in a failed status such as `UPDATE_ROLLBACK_COMPLETE`, even though the rollback itself completed. It
> does not return at the start of the execution, and nothing deletes the stack automatically after a failed update.

---

### Question 10
<!-- objective: 4.2 -->

A component's resolved identity is `platform-ci`. It declares a direct `kind: aws/cloudformation` target that
authenticates as `prod-deployer`, and a `kind: aws/s3` packaging target with `auth: identity: shared-services`. No
`--identity` flag or `ATMOS_IDENTITY` is set. Which TWO operations authenticate as `shared-services`? (Select TWO)

- a) Downloading the component's private `s3://` template `source` before an operation
- **b) Uploading a template above the inline size limit to the packaging bucket** <-
- c) Creating and executing the changeset of a direct `apply` of the component
- **d) Creating the missing bucket automatically when `provision.backend.enabled` is `true`** <-
- e) Listing the stack instances with `atmos aws cloudformation stackset instances`

> **Explanation:** An S3 target's `auth` applies to S3 uploads, automatic bucket creation and the `backend` commands.
> A source download uses the component's resolved identity, direct stack operations such as an `apply` changeset use
> the selected or default `aws/cloudformation` target's identity, and `stackset instances` uses the component or CLI
> identity.

---

### Question 11
<!-- objective: 6.2 -->

A component uses a directory source and sets no `path`:

```yaml
components:
  aws/cloudformation:
    network:
      stack_name: dev-network
      source:
        uri: github.com/acme/cfn-templates.git//network
        version: v2.0.0
```

The `network` directory holds `template.yaml`, `policy.json` and `README.md`. What happens when an engineer runs
`atmos aws cloudformation apply network -s dev`?

- **a) After the download, the command fails with a hint to set `path` explicitly** <-
- b) Atmos uses `template.yaml`, the conventional template file name in a source directory
- c) Atmos uses the only `.yaml` file in the result and ignores `policy.json` and `README.md`
- d) Atmos rejects the component before downloading, because `path` is required with `source`

> **Explanation:** Atmos infers the template only when the provisioned result contains exactly one regular file at
> its root, and it inspects the result, never file names or extensions. A directory with several files is ambiguous,
> so the operation fails with a hint to set `path`, which is then relative to the downloaded directory. `path` is not
> required with every `source`: a single-file source can omit it.

---

### Question 12
<!-- objective: 1.2 fixture: q0172 -->

A team moves a stack from the AWS CLI and copies its tags in the CLI's list form:

```yaml
components:
  aws/cloudformation:
    logs:
      stack_name: dev-logs
      tags:
        - Key: owner
          Value: payments
        - Key: env
          Value: dev
```

What happens, and how can the team keep using its AWS CLI tags file `tags.json`?

- a) Atmos accepts the list form like the AWS CLI does, so `tags.json` can be included as it is
- b) Atmos skips the list with a warning and deploys the stack without tags until it is fixed
- c) Atmos converts the `Key`/`Value` list into a map, so `tags.json` can be included as it is
- **d) The list is rejected before any AWS call; reshape `tags.json` into a map with `!include` and a YQ expression** <-

> **Explanation:** Stack `tags` must be a map of tag names to values. The list form is rejected, by
> `atmos validate stacks` and by every operation before any AWS call, so a stack is never deployed untagged by
> accident, and Atmos does not convert it. To reuse the file, reshape it with an `!include` YQ expression such as
> `".[] as $t ireduce ({}; .[$t.Key] = $t.Value)"`.

---

### Question 13
<!-- objective: 2.3 -->

A component sets `stack_policy.file: policy.json`, which denies `Update:Replace` on a database. The existing stack is
updated with `atmos aws cloudformation apply db -s prod`. When does Atmos install the stack policy?

- a) It sends the policy in the CreateChangeSet request, so the policy is evaluated with the change set
- **b) Before it executes the change set, so the policy already governs this update of the stack** <-
- c) After the update finishes, so the policy protects the next update but not this one
- d) Only on the first create; later updates keep the policy that the first deployment installed

> **Explanation:** CreateChangeSet and ExecuteChangeSet have no stack policy parameter, so Atmos installs the policy
> itself. On an existing stack it does so before executing the change set, so the policy already governs that
> update. On a new stack there is nothing to attach the policy to yet, so Atmos installs it after the create
> succeeds, and it keeps installing the configured policy before each later update.

---

### Question 14
<!-- objective: 5.1 -->

`atmos aws cloudformation drift describe flags -s dev` prints only these lines for a stack with six resources:

```text
  MODIFIED   AWS::SSM::Parameter          FeatureFlag
    /Value: expected enabled, actual disabled (NOT_EQUAL)
```

What does the output tell you?

- **a) The template sets `enabled`, the live value is `disabled`, and the rest are `IN_SYNC`** <-
- b) The live value is `enabled`, the template sets `disabled`, and the rest are `IN_SYNC`
- c) This run started a new detection, which found drift only on the `FeatureFlag` resource
- d) The template sets `enabled`, the live value is `disabled`, and the rest were not checked

> **Explanation:** `drift describe` prints only resources whose status is not `IN_SYNC`, so the five unlisted
> resources are in sync; a resource that was not checked would be printed with its status. Each property line shows
> the expected value from the template and parameters, then the actual value in the deployed resource. The command
> reads the results of the last detection and does not start one; `drift detect` does that.

---

### Question 15
<!-- objective: 1.2 fixture: q0175 -->

A component sets both template fields, and `components/cloudformation/cache/template.yaml` defines a DynamoDB table:

```yaml
components:
  aws/cloudformation:
    cache:
      stack_name: dev-cache
      path: template.yaml
      template:
        Resources:
          Queue:
            Type: AWS::SQS::Queue
```

What happens?

- **a) `atmos validate stacks` fails, and every operation stops with a mutually-exclusive error** <-
- b) The inline `template` wins, so Atmos deploys the queue and ignores the file
- c) `path` wins, because a file reference takes precedence over an inline body
- d) Atmos merges the file and the inline map, so the stack gets the table and the queue

> **Explanation:** `template` (an inline body) and `path` (a file reference) are mutually exclusive. The stack
> schema rejects the component, so `atmos validate stacks` fails, and operations such as `render` or `deploy` fail
> with an error that `template` and `path` are mutually exclusive. Atmos never picks one of them and never merges
> the two.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b,c,e  | 2 | d      | 3 | c      |
| 4 | c      | 5 | d      | 6 | a      |
| 7 | b      | 8 | b      | 9 | c      |
| 10 | b,d   | 11 | a     | 12 | d     |
| 13 | b     | 14 | a     | 15 | a     |
