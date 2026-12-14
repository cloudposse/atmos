# Atmos Certified Specialist - CloudFormation (ACS-CFN-001) - Practice Exam 2 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 4.1 -->

A release pipeline runs `atmos aws cloudformation stackset update network-baseline -s core-gbl-root --auto-approve`.
The StackSet has instances in six regions, and the next pipeline step reads resources from those instances. What
does Atmos do after it sends the update?

- a) It returns as soon as AWS accepts the request, so the pipeline has to poll the operation itself
- b) It waits for the operation and exits 0 on STOPPED, because no instance reported a failure
- **c) It polls the operation until it ends, and fails the command on FAILED or STOPPED** <-
- d) It waits for the first region only and lets AWS finish the other regions in the background

> **Explanation:** StackSet operations are asynchronous, so Atmos polls each operation every 3 seconds until it
> reaches SUCCEEDED, FAILED or STOPPED, and a FAILED or STOPPED operation fails the command with the final status.
> The command does not return when AWS accepts the request, a STOPPED operation is not treated as success, and
> Atmos waits for the whole operation, not for one region.

---

### Question 2
<!-- objective: 6.2 -->

The `vpc` component sets `source.uri: s3://acme-cfn-templates/vpc.yaml?region=us-east-2`, and nothing has been
downloaded yet on a fresh CI runner. Which TWO commands download the source before they run? (Select TWO)

- **a) `atmos aws cloudformation render vpc -s dev`** <-
- b) `atmos aws cloudformation delete vpc -s dev`
- **c) `atmos aws cloudformation fmt vpc -s dev`** <-
- d) `atmos aws cloudformation output vpc -s dev`
- e) `atmos aws cloudformation plan vpc -s dev --dry-run`

> **Explanation:** `render` and `fmt` load the template, so they provision a configured source first, with the
> component's identity for a private S3 source, even though they make no CloudFormation API call. `delete` and
> `output` act on the deployed stack by name and never need the template, and a dry run never downloads a source.

---

### Question 3
<!-- objective: 4.1 -->

A team retires the `audit-roles` StackSet with `atmos aws cloudformation stackset delete audit-roles -s core-gbl-root
--auto-approve`. The StackSet has instances in three member accounts. What happens to the stacks that those instances
created in the member accounts?

- a) They are detached from the StackSet and kept, so their resources stay in place
- b) They are kept when `--retain-resources` is passed, and deleted without it
- **c) They are deleted with their resources, region by region, before the StackSet is deleted** <-
- d) The StackSet is deleted first, and AWS removes the instance stacks in the background

> **Explanation:** `stackset delete` removes every instance together with its stack and resources (Atmos does not
> ask CloudFormation to retain the stacks), waits for each region's deletion, and only then deletes the StackSet.
> There is no option to keep the instance stacks, `--retain-resources` exists only on the top-level `delete` for a
> `DELETE_FAILED` stack, and the StackSet cannot be deleted while it still has instances.

---

### Question 4
<!-- objective: 5.1 fixture: q0044 -->

A nightly CI job must fail when the `vpc` stack in the `prod` Atmos stack has drifted, and succeed otherwise. Which
command should the job run?

- a) `atmos aws cloudformation drift detect vpc -s prod`
- **b) `atmos aws cloudformation drift detect vpc -s prod --fail-on-drift`** <-
- c) `atmos aws cloudformation drift describe vpc -s prod --fail-on-drift`
- d) `atmos aws cloudformation drift detect vpc -s prod --ci`

> **Explanation:** `drift detect` exits 0 and only prints the drift status unless `--fail-on-drift` is set; with
> the flag it exits non-zero when the stack is DRIFTED. `drift describe` has no `--fail-on-drift` flag, and `--ci`
> only turns on CI integration such as summaries, so it does not change the exit code on drift.

---

### Question 5
<!-- objective: 4.1 -->

A component declares this StackSet target:

```yaml
provision:
  targets:
    org-wide:
      kind: aws/stackset
      permission_model: SERVICE_MANAGED
      accounts: ["111111111111", "222222222222"]
      regions: [us-east-1, eu-west-1]
```

What happens when `atmos aws cloudformation stackset create guardrails -s core-gbl-root` runs?

- a) The StackSet is created, then the instance request fails and leaves an empty StackSet
- b) Atmos maps the account IDs to their organizational units and deploys to those units
- c) Atmos rejects SERVICE_MANAGED in every form, even a target with no accounts or regions
- **d) It fails before anything is created, because instance targeting needs SELF_MANAGED** <-

> **Explanation:** Atmos supports instance targeting only for SELF_MANAGED StackSets, so a SERVICE_MANAGED target
> that lists both accounts and regions is rejected before CreateStackSet runs and no empty StackSet is left behind.
> Atmos does not translate accounts into organizational units, and a SERVICE_MANAGED target without both fields can
> still create an empty StackSet.

---

### Question 6
<!-- objective: 3.1 -->

The deployed `vpc` template declares an Output named `VpcId`. An engineer runs
`atmos aws cloudformation output vpc VPCId -s dev`. What happens?

- a) It prints an empty line and exits 0, because the key has no value on the stack
- b) It prints the `VpcId` value, because Output keys are matched case-insensitively
- **c) It fails with an error that names `VPCId` and lists the stack's Output keys** <-
- d) It fails with a plain "output not found" error that does not list any keys

> **Explanation:** Output keys are case-sensitive, and a key the stack does not have is an error that names the
> requested key and lists the available ones, so `VPCId` fails when the template declares `VpcId`. A missing key
> never prints an empty value with exit 0, and the error is not a bare "not found" message.

---

### Question 7
<!-- objective: 1.1 fixture: q0047 -->

`atmos.yaml` sets `components."aws/cloudformation".base_path: components/cloudformation`, and the stack manifest
`stacks/deploy/dev.yaml` declares:

```yaml
components:
  aws/cloudformation:
    checkout-api:
      metadata:
        component: cdk-service
      stack_name: checkout-api
      path: synth/Checkout.template.json
```

Which file does Atmos read as the template?

- a) `components/cloudformation/synth/Checkout.template.json`
- **b) `components/cloudformation/cdk-service/synth/Checkout.template.json`** <-
- c) `stacks/deploy/synth/Checkout.template.json`
- d) `components/cloudformation/checkout-api/synth/Checkout.template.json`

> **Explanation:** `path` is resolved relative to the component directory, which is the base path joined with
> `metadata.component` (or with the instance name when no `metadata.component` is set). It is not relative to the
> base path itself or to the stack manifest, and the instance name is not used when `metadata.component` is set.

---

### Question 8
<!-- objective: 1.1 fixture: q0048 -->

A stack manifest declares a CloudFormation component and a Terraform component:

```yaml
region: us-east-1
vars:
  stage: dev
components:
  aws/cloudformation:
    queue:
      stack_name: dev-queue
      path: template.yaml
      vars:
        region: eu-west-1
  terraform:
    vpc:
      vars:
        name: vpc
```

What is the resolved `region` of `queue`, and what does `vpc` get in `vars`?

- a) `eu-west-1`; `vpc` gets `vars.region: us-east-1` from the stack root
- b) `eu-west-1`; `vpc` gets no `vars.region`
- c) `us-east-1`; `vpc` gets `vars.region: us-east-1` from the stack root
- **d) `us-east-1`; `vpc` gets no `vars.region`** <-

> **Explanation:** A CloudFormation component's region comes only from the `region` scopes (stack root, type
> defaults, base components, the component and `overrides`), so `vars.region` does not set it and the stack-root
> `us-east-1` applies. The stack-root `region` is a CloudFormation default and is not copied into the `vars` of the
> stack's Terraform components, so `vpc` keeps only `name` and `stage`.

---

### Question 9
<!-- objective: 1.2 fixture: q0049 -->

A component sets `capabilities: [CAPABILITY_IAM, CAPABILITY_RESOURCE_POLICY]`, and `atmos validate stacks` passes.
What happens when the engineer runs `atmos aws cloudformation render iam-roles -s dev`?

- a) It prints the template, and CloudFormation rejects the value later in the change set
- **b) It fails before any AWS call, naming the value and listing the valid capabilities** <-
- c) It prints the template, because `validate stacks` has already accepted the list
- d) It drops the unknown value with a warning and keeps only `CAPABILITY_IAM`

> **Explanation:** Atmos accepts only `CAPABILITY_IAM`, `CAPABILITY_NAMED_IAM` and `CAPABILITY_AUTO_EXPAND` and checks
> each configured value locally, so an unknown value fails every operation that builds the stack spec, including
> `render`. The schema behind `validate stacks` only requires a list of strings, the value is never passed on to AWS,
> and it is not dropped silently.

---

### Question 10
<!-- objective: 3.1 -->

The deployed `db` template declares a `NoEcho` parameter `MasterPassword`, and its `Cluster` resource sets
`MasterUserPassword: !Ref MasterPassword`. It has two Outputs: `ClusterEndpoint` with the value
`!GetAtt Cluster.Endpoint.Address`, and `Port` with the literal value `"5432"`. Masking is on. What does
`atmos aws cloudformation output db -s prod` mask?

- a) Neither Output, because neither one references `MasterPassword` directly
- **b) `ClusterEndpoint` only, because it reads a resource that uses the NoEcho parameter** <-
- c) Both Outputs, because a stack with any NoEcho parameter has every Output masked
- d) Neither Output, because only keys that look secret, such as `*Password`, are masked

> **Explanation:** Atmos reads the deployed template and masks every Output that depends on a NoEcho parameter,
> directly or through a resource or condition that uses it, so `ClusterEndpoint` is masked through `Cluster`. A
> literal Output such as `Port` has no such dependency and is shown. Masking does not need a direct reference, does
> not blank every Output of the stack, and is not based on the Output key's name.

---

### Question 11
<!-- objective: 5.1 -->

The `platform` component's stack contains two nested stacks (`AWS::CloudFormation::Stack` resources). Someone changes
a security group inside one nested stack in the console, and the team then runs
`atmos aws cloudformation drift detect platform -s prod`. Which stacks does the drift result cover?

- a) The parent and both nested stacks, because Atmos walks nested stacks as `logs` does
- b) The parent and both nested stacks, because AWS checks nested stacks in one detection
- **c) Only the parent stack; the nested stacks are not checked** <-
- d) The nested stacks only when `--all` is passed, because `--all` expands nested stacks

> **Explanation:** Atmos calls DetectStackDrift once, on the component's own stack, and CloudFormation does not detect
> drift on the nested stacks of the stack it checks, so drift inside a nested stack must be detected on that nested
> stack directly. `logs` and `tree` walk nested stacks, but drift detection does not, and `--all` selects Atmos
> components, not nested stacks.

---

### Question 12
<!-- objective: 2.1 fixture: q0052 -->

A catalog manifest imported by the `dev` and `prod` stacks declares:

```yaml
components:
  aws/cloudformation:
    alerts:
      stack_name: "{{ .vars.stage }}-alerts"
      path: "{{ .vars.stage }}.yaml"
```

The component directory holds `dev.yaml` and `prod.yaml`, and Go templates are enabled. What does
`atmos aws cloudformation render alerts -s dev` print?

- a) An error, because Atmos looks for a file literally named `{{ .vars.stage }}.yaml`
- b) An error, because Go templates are rendered in `stack_name` but not in `path`
- **c) The contents of `dev.yaml`, because the `path` value is rendered with the stack's configuration** <-
- d) Nothing, because a per-stack template needs one component per file, selected with `--tags`

> **Explanation:** The `path` value is stack configuration, so its Go template is rendered and the `dev` stack reads
> `dev.yaml`, while the file itself is still used as written. Atmos does not look for a literal `{{ }}` file name,
> templates are not limited to `stack_name`, and no extra component or `--tags` selection is needed.

---

### Question 13
<!-- objective: 5.2 -->

During a long deployment, an engineer wants a live per-resource timeline and runs
`atmos aws cloudformation logs app -s dev --follow --chart`. What happens?

- **a) It is rejected before it runs, because `--follow` and `--chart` cannot be combined** <-
- b) The command streams a flat event list, and `--chart` is ignored while following
- c) The command redraws the per-resource chart each time a new event arrives
- d) The command fails because `--chart` is a `watch` flag and `logs` does not accept it

> **Explanation:** `--follow` and `--chart` are mutually exclusive, so the command fails with an invalid flag
> combination before it does anything. `--chart` is not silently ignored, there is no live chart mode, and both flags
> belong to `logs`, not to `watch`.

---

### Question 14
<!-- objective: 5.2 -->

The `platform` stack has a nested stack named `platform-subnets`. What does
`atmos aws cloudformation logs platform -s prod --chart` print for the nested stack's resources?

- a) A per-minute histogram of how many events each stack emitted
- b) One row per resource, each prefixed with the full ARN of its stack
- c) One row per stack, with all of that stack's status changes in order
- **d) One row per resource, named `platform-subnets/<LogicalId>`, with its statuses** <-

> **Explanation:** `--chart` groups events by logical resource ID, one row per resource with its status transitions
> in order, and rows from nested stacks are prefixed with the stack name. A stack ARN replaces the name only when two
> different stacks share a name. The chart is not a histogram, and it does not group by stack alone.

---

### Question 15
<!-- objective: 3.2 -->

Which THREE values correctly read an Output of an `aws/cloudformation` component? (Select THREE)

- **a) `subnet_ids: !aws.cloudformation.output network SubnetIds`** <-
- b) `zone_id: !aws.cloudformation.output dns.ZoneId`
- **c) `zone_id: !aws.cloudformation.output dns core-gbl-dns ZoneId`** <-
- d) `queue_arn: !aws.cloudformation.output jobs-queue .Outputs.QueueArn`
- **e) `queue_arn: !aws.cloudformation.output jobs {{ .stack }} QueueArn`** <-
- f) `subnet_ids: !aws.cloudformation.output network PrivateSubnetIds plat-ue2-dev`

> **Explanation:** The function takes two arguments (component and Output key, in the current stack) or three
> (component, Atmos stack and key), and the stack can be a template such as `{{ .stack }}`. A single dotted argument
> is rejected, the key is a direct lookup with no YQ expression support, and putting the stack last makes Atmos read
> `PrivateSubnetIds` as the stack and `plat-ue2-dev` as the key.

---

### Question 16
<!-- objective: 1.3 fixture: q0056 -->

An inline map template in a stack manifest contains:

```yaml
template:
  Resources:
    ExecRole:
      Type: AWS::IAM::Role
      Properties:
        AssumeRolePolicyDocument: {}
    Worker:
      Type: AWS::Lambda::Function
      Properties:
        Role: !GetAtt ExecRole.Arn
```

What does `atmos describe component worker -s dev` show for `Worker.Properties.Role`?

- a) An error, because CloudFormation short-form tags are unknown tags in a stack manifest
- b) The string `ExecRole.Arn`, because the tag is dropped and only its argument is kept
- c) The role's ARN, because Atmos resolves `!GetAtt` while it renders the stack
- **d) `{"Fn::GetAtt": ["ExecRole", "Arn"]}`** <-

> **Explanation:** In the map form of an inline template, Atmos accepts CloudFormation short-form intrinsics and
> rewrites them to the long form, and the dotted `!GetAtt ExecRole.Arn` becomes the two-element list. The tags are
> not rejected, the argument is not kept as a plain string, and Atmos never resolves an intrinsic to a value.

---

### Question 17
<!-- objective: 1.2 fixture: q0057 -->

Which TWO statements about a CloudFormation component's `parameters` are true? (Select TWO)

- **a) In the map form, `Zones: [us-east-1a, us-east-1b]` is sent as `us-east-1a,us-east-1b`** <-
- b) A parameter set to `null` is sent as an empty string, so `null` and `""` behave the same
- c) The map form keeps a deployed value with `DbPassword: {UsePreviousValue: true}`
- **d) A list entry with `ParameterKey` and `UsePreviousValue: true` keeps the deployed value** <-
- e) A list entry may set both `UsePreviousValue: true` and a `ParameterValue`, and the `ParameterValue` wins

> **Explanation:** Atmos converts map-form scalars to strings and joins list values with commas, and the list form
> keeps a deployed value with `UsePreviousValue: true` and no `ParameterValue`. A `null` value is an error (write `""`
> for an empty string), a map value in the map form is rejected, and an entry that sets both `UsePreviousValue` and
> `ParameterValue` is rejected before any AWS call.

---

### Question 18
<!-- objective: 2.1 fixture: q0058 -->

The `catalog` component's template file is about 64 KB, and the component declares no provision targets. An engineer
runs `atmos aws cloudformation validate catalog -s dev --dry-run` and then
`atmos aws cloudformation render catalog -s dev`. What are the results?

- a) Both pass, because template validation accepts a body of any size
- **b) Validate fails because packaging needs a `kind: aws/s3` target, and render prints the template** <-
- c) Both fail, because a template over 51,200 bytes cannot be rendered without an S3 target
- d) Validate passes because `fmt` uploads the template first, and render prints the template

> **Explanation:** CloudFormation accepts at most 51,200 bytes of inline template body, so `validate`, like `diff`,
> `apply` and `changeset create`, must upload a larger template through a `kind: aws/s3` target, and the dry run
> already reports that the target is missing. `render` only prints the template and never packages it, and `fmt` is
> not a packaging operation.

---

### Question 19
<!-- objective: 1.3 fixture: q0059 -->

A `template: |` string in a stack manifest must pass the SSM dynamic reference `{{resolve:ssm:/shared/ami-id}}` to
CloudFormation unchanged. Go templates are enabled. Which line does that?

- **a) `Value: '{{ "{{" }}resolve:ssm:/shared/ami-id}}'`** <-
- b) `Value: '{{resolve:ssm:/shared/ami-id}}'`
- c) `Value: '\{{resolve:ssm:/shared/ami-id}}'`
- d) `Value: !Sub '{{resolve:ssm:/shared/ami-id}}'`

> **Explanation:** Dynamic references use the same `{{ }}` delimiters as Go templates, so the opening braces must be
> escaped once with `{{ "{{" }}` for Atmos to emit the reference literally. Written as is, with a backslash, or inside
> `!Sub`, the braces still reach the Go template engine, which fails with `function "resolve" not defined`.

---

### Question 20
<!-- objective: 5.3 -->

An engineer changes only the `stack_policy.body` of the `db` component, with no template or parameter change, and runs
`atmos aws cloudformation apply db -s prod --auto-approve`. What happens?

- a) Atmos reports no changes and keeps the old policy until the next template change
- b) The change set carries the new policy, and CloudFormation installs it on execution
- **c) Atmos reports no changes, deletes the empty change set and still installs the new stack policy** <-
- d) The command fails, because a change set cannot be empty when only the policy differs

> **Explanation:** A policy-only change produces an empty change set, and for a no-op deployment Atmos still calls
> SetStackPolicy, so `get policy` shows the new policy afterwards. Change sets carry no stack policy, the no-op path
> does not skip the policy step, and an empty change set is reported as no changes rather than as a failure.

---

### Question 21
<!-- objective: 6.1 fixture: q0061 -->

A CI job runs `atmos aws cloudformation backend create cfn-artifacts -s shared` to keep the packaging bucket's
settings in line. The bucket already exists. What must the job add?

- **a) `--auto-approve`, because re-applying settings to an existing bucket asks for confirmation** <-
- b) Nothing; the job should run `backend describe` first, because `create` fails on an existing bucket
- c) `--force`, because overwriting an existing bucket's encryption and tags is destructive
- d) Nothing, because a non-interactive session skips the prompt and proceeds automatically

> **Explanation:** `backend create` and `backend update` share one create-or-update path: a new bucket is created
> without a prompt, but for an existing bucket Atmos asks before it re-applies versioning, encryption, public-access
> blocking and tags, so a non-interactive job needs `--auto-approve`. The command does not fail on an existing bucket,
> CI does not skip the prompt, and `--force` belongs to `backend delete`.

---

### Question 22
<!-- objective: 3.2 -->

The producer `vpc` lives in the network account and declares a default direct target:

```yaml
provision:
  default: network
  targets:
    network:
      kind: aws/cloudformation
      auth:
        identity: network-admin
```

The consumer `app` sets `vpc_id: !aws.cloudformation.output vpc VpcId`. Both identities are defined. An engineer runs
`atmos describe component app -s dev --identity dev-admin`. Which identity reads the Output?

- a) `dev-admin`, because an explicit `--identity` overrides every declared target identity
- b) `network-admin`, and if it fails to authenticate, Atmos retries with `dev-admin`
- **c) `network-admin`, the identity declared by the producer's default direct target** <-
- d) The identity of the producer's `kind: aws/s3` target, which stores the template

> **Explanation:** Output references authenticate as the producer: the identity declared by its default direct target
> takes precedence over the consumer's `--identity` or `ATMOS_IDENTITY`. An authentication failure stops the lookup
> instead of falling back to the caller's credentials, and S3, Git and StackSet targets never affect output
> references.

---

### Question 23
<!-- objective: 4.1 fixture: q0063 -->

Which TWO commands resolve a `kind: aws/stackset` provision target and accept `--target`? (Select TWO)

- **a) `atmos aws cloudformation stackset create`** <-
- b) `atmos aws cloudformation stackset delete`
- **c) `atmos aws cloudformation stackset update`** <-
- d) `atmos aws cloudformation stackset instances`
- e) `atmos aws cloudformation backend create`

> **Explanation:** Only `stackset create` and `stackset update` need the target's accounts, regions, permission model
> and roles, so only they resolve a StackSet target and take `--target`. `stackset delete` and `stackset instances`
> act on the StackSet named by `stack_name` and need no StackSet target, and `backend create` resolves a
> `kind: aws/s3` target.

---

### Question 24
<!-- objective: 1.4 fixture: q0064 -->

A project pinned to edition `2026-12` declares four hooks on its `network` component across its stack manifests, each
with one `events` entry. `atmos validate stacks` fails. Which entry causes the failure?

- a) `events: [before.aws/cloudformation.plan]`
- b) `events: [after.aws/cloudformation.deploy]`
- **c) `events: [after.aws/cloudformation.destroy]`** <-
- d) `events: [after.aws/cloudformation.drift-detect]`

> **Explanation:** `plan` and `deploy` are registered event aliases of `diff` and `apply`, and `drift-detect` is a
> CloudFormation event of its own. `destroy` is a CLI alias of `delete`, but it is not a hook event, and under
> edition 2026-12 an unregistered event fails stack validation with "unsupported hook event".

---

### Question 25
<!-- objective: 6.1 -->

Which statement about `--dry-run` on the `atmos aws cloudformation backend` commands is true?

- a) `backend describe --dry-run` reports whether the bucket exists without calling AWS
- b) `backend create --dry-run` authenticates the S3 target identity but makes no S3 calls
- c) With two `kind: aws/s3` targets and no `--target`, a dry run reports the first target
- **d) `create`, `update` and `delete` honor it, and none of them logs in or calls AWS** <-

> **Explanation:** The `create`, `update` and `delete` verbs resolve the component and its `kind: aws/s3` target from
> static configuration, print the planned action, and neither authenticate nor call AWS. `describe` and `list` have
> no dry-run path, and a dry run fails on an ambiguous target the same way a real run does.

---

### Question 26
<!-- objective: 3.3 fixture: q0066 -->

The `us-east-2` region of an account holds 40 CloudFormation stacks, and six of them match components of the Atmos
stack `plat-ue2-dev`. The active identity's region is `us-east-2`. What does
`atmos aws cloudformation list --stack plat-ue2-dev` print?

- a) The six stacks of `plat-ue2-dev` components, each marked `managed`
- b) Only stacks that Atmos created, from every Atmos stack in the account
- c) The stacks of every region in the account, marked against `plat-ue2-dev`
- **d) All 40 stacks, each marked managed or unmanaged against `plat-ue2-dev`** <-

> **Explanation:** `list` returns every stack of one account and region, whatever created it, and `--stack` only
> chooses which Atmos stack's components decide the `managed` annotation. It does not filter the AWS stacks, unmanaged
> stacks are listed too, and it queries one region rather than all of them.

---

### Question 27
<!-- objective: 2.2 -->

`atmos aws cloudformation changeset create queue -s prod` runs for a component that has never been deployed, and the
change set computes successfully. What remains in the account afterwards?

- a) Nothing; as with `plan`, the change set and placeholder stack are deleted after printing
- b) Only the change set; the empty `REVIEW_IN_PROGRESS` placeholder stack is removed
- c) The change set and its stack, until Atmos executes the change set after a timeout
- **d) The change set and its `REVIEW_IN_PROGRESS` stack, both kept for `changeset execute`** <-

> **Explanation:** A successful named change set is kept, and so is the `REVIEW_IN_PROGRESS` stack of a never-deployed
> component, because `changeset execute` needs it. Only a change set that fails to compute is deleted along with its
> placeholder, the `plan` preview cleanup does not apply, and nothing runs the change set until someone executes it.

---

### Question 28
<!-- objective: 5.3 -->

A component sets `timeout: 20m`, and a retry policy matches errors of `aws/cloudformation` apply. The 20-minute
deadline expires while `atmos aws cloudformation apply` is waiting for the stack update. What does Atmos do?

- a) It retries `apply` with a fresh 20-minute deadline, because the retry policy matches
- **b) It stops without retrying, and the stack's status should be checked before running `apply` again** <-
- c) It cancels the AWS update, so CloudFormation rolls the stack back to its last state
- d) It keeps waiting until the policy's `max_elapsed_time`, which extends the timeout

> **Explanation:** Atmos retries an attempt only while the operation context is still live and never retries a
> deadline or cancellation error, so expiry ends the command. The AWS operation keeps running, so check the stack
> before retrying. Expiry does not cancel or roll back the update, and a policy's `max_elapsed_time` cannot extend the
> component deadline.

---

### Question 29
<!-- objective: 2.2 -->

A component sets `termination_protection: true`. The team deploys it only with `changeset create` and, after review,
`changeset execute`. What happens after a successful execute?

- **a) Atmos enables termination protection, and a failure to enable it fails the command** <-
- b) Nothing; only `apply` turns on termination protection, so the stack stays unprotected
- c) Atmos tries to enable protection and prints only a warning if that call fails
- d) Protection waits for the next `apply`, which has to run after every execute

> **Explanation:** After a successful named CREATE or UPDATE, `changeset execute` enables configured termination
> protection the same way `apply` does, and a failure to enable it fails the command even though the deployment
> completed. Protection is not limited to `apply`, a failure is not a warning, and no extra `apply` is needed.

---

### Question 30
<!-- objective: 2.3 -->

An engineer runs `atmos aws cloudformation apply cache -s dev` in a terminal for a component that has never been
deployed, reviews the predicted changes and answers no. What does Atmos do?

- a) It keeps the change set so the engineer can run it later with `changeset execute`
- **b) It deletes the change set and the empty stack this run registered, and reports the abort** <-
- c) Nothing needs cleanup, because the prompt is shown before the change set is created
- d) It deletes the change set and any `REVIEW_IN_PROGRESS` stack of that name, even an older one

> **Explanation:** Declining the prompt deletes the preview change set, removes the empty `REVIEW_IN_PROGRESS` stack
> that this invocation registered (while it is still in that state), and returns a user-aborted error saying no changes
> were made. The change set is not kept for later, it already exists when the prompt appears, and stacks this run did
> not create are preserved.

---

### Question 31
<!-- objective: 2.3 -->

A cleanup script runs `atmos aws cloudformation delete legacy-queue -s dev --auto-approve --retain-resources=Queue`,
but the `legacy-queue` stack was already deleted by hand. What happens?

- **a) It reports that the stack does not exist and exits 0** <-
- b) It fails with a "stack not found" error, so CI catches the typo
- c) It prints a warning and exits non-zero to flag the no-op
- d) It fails, because `--retain-resources` needs a stack in `DELETE_FAILED`

> **Explanation:** `--auto-approve` skips the confirmation, and deleting a stack that does not exist is not an error:
> Atmos prints that there is nothing to delete and exits 0, also when `--retain-resources` or
> `--disable-termination-protection` is passed. It does not fail as "not found", it does not turn the no-op into a
> non-zero exit, and the `DELETE_FAILED` check applies only to a stack that exists.

---

### Question 32
<!-- objective: 2.4 fixture: q0072 -->

An engineer wants to apply every CloudFormation component of `dev` and adds `--include-dependents` to be safe:
`atmos aws cloudformation apply --all -s dev --include-dependents`. What happens?

- **a) It is rejected before anything runs: `--include-dependents` requires `--affected`** <-
- b) It runs every component, and `--include-dependents` is ignored because `--all` covers it
- c) It applies every component, then re-applies the components that depend on them
- d) It is treated as `--all --affected`, so it selects affected components and dependents

> **Explanation:** `--include-dependents` only works with `--affected`, so combining it with `--all` (or with only
> `--tags` or `--labels`) is rejected as an invalid flag combination before anything runs. Atmos rejects it rather
> than silently ignoring it, nothing is applied twice, and `--all` and `--affected` are mutually exclusive.

---

### Question 33
<!-- objective: 4.2 fixture: q0073 -->

Which TWO provision target kinds can `atmos aws cloudformation apply --target <name>` deliver to without creating or
changing a CloudFormation stack? (Select TWO)

- **a) `kind: aws/s3`** <-
- b) `kind: aws/cloudformation`
- **c) `kind: git`** <-
- d) `kind: aws/stackset`
- e) `kind: aws/cloudformation`, in a target named `default`

> **Explanation:** An S3 target only uploads the template and reports its S3 URI and HTTPS URL, and a Git target
> commits the template for a separate pipeline, so neither changes a stack or prompts for one. A
> `kind: aws/cloudformation` target deploys through a change set, also when it is named `default` and replaces the
> implicit target, and `apply` rejects a `kind: aws/stackset` target.

---

### Question 34
<!-- objective: 2.4 -->

A CI job runs `atmos stack deploy -s dev`, without `--auto-approve`, on a stack with Terraform and CloudFormation
components. How are the CloudFormation components deployed?

- **a) Each runs `atmos aws cloudformation deploy` in its own Atmos process, which needs no prompt** <-
- b) Each runs `atmos aws cloudformation apply`, which waits for a confirmation per component
- c) They wait in CI until `stack deploy --auto-approve` passes the approval to each child
- d) `stack deploy` calls the CloudFormation API for all of them in its own process

> **Explanation:** The CloudFormation deploy handler runs `atmos aws cloudformation deploy` in a separate Atmos
> process, and `deploy` defaults `--auto-approve` to true, so no prompt is shown. The handler is not `apply`,
> `stack deploy --auto-approve` adds nothing because no built-in deploy handler defines approval arguments, and the
> command does not call CloudFormation itself.

---

### Question 35
<!-- objective: 4.2 -->

A component declares:

```yaml
provision:
  default: artifacts
  targets:
    artifacts:
      kind: aws/s3
      bucket: acme-cfn-artifacts
      region: us-east-1
    direct:
      kind: aws/cloudformation
```

Which target do `atmos aws cloudformation apply app -s dev --target direct` and
`atmos aws cloudformation apply app -s dev` use?

- **a) `direct` with the flag, and `artifacts` without it** <-
- b) `artifacts` in both runs, because `provision.default` wins over `--target`
- c) `direct` in both runs, because a direct target always outranks an S3 target
- d) `direct` with the flag, and the implicit direct target without it

> **Explanation:** `--target` selects the target for one invocation, otherwise `provision.default` is used, and only
> with neither does Atmos deploy through the implicit `default` target. `provision.default` does not override the
> flag, a direct target does not outrank the configured default, and the implicit target is not used while
> `provision.default` is set.

---

### Question 36
<!-- objective: 2.4 fixture: q0076 -->

The `dev` stack declares two components (other keys omitted):

```yaml
components:
  aws/cloudformation:
    web:
      metadata:
        labels:
          team: web
    api:
      metadata:
        labels:
          team: api
      tags:
        team: web
```

Which components does `atmos aws cloudformation apply --labels team=web -s dev` select?

- a) `web` and `api`, because `--labels` also matches the stack `tags:` sent to AWS
- **b) Only `web`, because selection reads `metadata.labels`, not stack `tags:`** <-
- c) Only `api`, because stack `tags:` take precedence over `metadata.labels`
- d) The components whose deployed stacks carry the AWS tag `team=web`

> **Explanation:** `--tags` and `--labels` select components by the Atmos `metadata.tags` and `metadata.labels` in the
> stack manifests. The CloudFormation `tags:` map is only sent to AWS as stack tags, it never takes part in selection,
> and selection does not read deployed stacks.

---

### Question 37
<!-- objective: 2.3 fixture: q0077 -->

The `net` component in `prod` sets `metadata.locked: true`. Which THREE commands does Atmos refuse to run for `net`
in `prod`? (Select THREE)

- **a) `atmos aws cloudformation apply net -s prod`** <-
- b) `atmos aws cloudformation plan net -s prod`
- **c) `atmos aws cloudformation deploy net -s prod`** <-
- d) `atmos aws cloudformation validate net -s prod`
- **e) `atmos aws cloudformation delete net -s prod`** <-
- f) `atmos aws cloudformation render net -s prod`

> **Explanation:** A locked component stays available for read-only operations, but operations that would modify
> its infrastructure are blocked. `apply`, its alias `deploy`, and `delete` change the stack, so Atmos refuses them.
> Previewing with `plan`, validating, and rendering do not change the deployed resources, so they still work for a
> locked component.

---

### Question 38
<!-- objective: 3.3 -->

The auth configuration declares exactly one identity with `default: true`, and that identity's region is
`eu-west-1`. An engineer runs `atmos aws cloudformation list` with no flags. Which credentials and region does it use?

- **a) The `default: true` identity, in the identity's region `eu-west-1`** <-
- b) The identity of the first `aws/cloudformation` component it finds, in that component's region
- c) The `default: true` identity, in `us-east-1` unless `--region` is set
- d) The SDK's environment credentials, because identities need an explicit `--identity`

> **Explanation:** `list` takes no component, so it uses the single `default: true` identity the way the component
> verbs do, and its region is `--region`, then the active identity's region, then the AWS SDK's standard chain. No
> component's identity or region is involved, there is no fixed `us-east-1` default, and `--identity` is not
> required when a default identity exists.

---

### Question 39
<!-- objective: 1.4 -->

A component packages its Lambda code with this hook:

```yaml
hooks:
  package-lambda:
    events: [before.aws/cloudformation.diff, before.aws/cloudformation.apply]
    kind: steps
    with:
      - type: archive
        source: src/
        destination: handler.zip
```

The team now creates named change sets in CI and executes them after review. What must change so the archive is
built and uploaded for each change set?

- a) Nothing, because `changeset create` fires the apply events as part of the apply flow
- **b) Add `before.aws/cloudformation.changeset-create` to the hook's `events`** <-
- c) Add only `before.aws/cloudformation.changeset-execute`, which also fires on create
- d) Run `changeset create --dry-run` first, which runs the hooks without calling AWS

> **Explanation:** The change set events are separate from `apply`, so a hook listed only for `diff` and `apply` does
> not run around `changeset create`; add that event, and `changeset-execute` as well when the change set may come from
> another run. The execute event does not fire on create, and `--dry-run` skips hooks entirely.

---

### Question 40
<!-- objective: 6.2 fixture: q0080 -->

`atmos.yaml` sets `components."aws/cloudformation".source.ttl: 1h`. The `vpc` component sets
`source.uri: s3://acme-private-cfn-templates/vpc.yaml?region=us-east-2` and no `ttl` of its own. The source was
downloaded 20 minutes ago, and the shell now has no AWS credentials. What happens on
`atmos aws cloudformation render vpc -s dev`?

- a) It fails, because Atmos authenticates to S3 on every run to check the cached object
- b) Atmos downloads again, because a component without its own `ttl` refreshes on every run
- c) Atmos downloads again, because the project TTL applies only to Git sources
- **d) Atmos reuses the cached template without downloading or authenticating** <-

> **Explanation:** The project `source.ttl` is the default for components that do not set their own, so the source is
> still fresh after 20 minutes, and a fresh cached source needs no download and no authentication. Atmos does not
> check S3 on every run, a component without a `ttl` inherits the project default, and the TTL is not limited to Git
> sources.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c | 2 | a,c | 3 | c |
| 4 | b | 5 | d | 6 | c |
| 7 | b | 8 | d | 9 | b |
| 10 | b | 11 | c | 12 | c |
| 13 | a | 14 | d | 15 | a,c,e |
| 16 | d | 17 | a,d | 18 | b |
| 19 | a | 20 | c | 21 | a |
| 22 | c | 23 | a,c | 24 | c |
| 25 | d | 26 | d | 27 | d |
| 28 | b | 29 | a | 30 | b |
| 31 | a | 32 | a | 33 | a,c |
| 34 | a | 35 | a | 36 | b |
| 37 | a,c,e | 38 | a | 39 | b |
| 40 | d | | | | |
