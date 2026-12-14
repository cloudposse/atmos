# Atmos Certified Specialist - CloudFormation (ACS-CFN-001) - Practice Exam 3 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 fixture: q0081 -->

The stack manifest `deploy/dev.yaml` sets a region at several scopes:

```yaml
region: us-east-1
aws/cloudformation:
  region: us-east-2
components:
  aws/cloudformation:
    web-defaults:
      metadata: { type: abstract, component: web }
      region: us-west-1
    frontend:
      metadata: { component: web, inherits: [web-defaults] }
      stack_name: dev-frontend
      path: template.yaml
      region: ap-south-1
      overrides:
        region: eu-west-1
    reports:
      metadata: { component: web }
      stack_name: dev-reports
      path: template.yaml
```

What does `atmos describe component <name> -s dev` show for `region`?

- a) `us-east-1` for both, because the stack root region belongs to the environment manifest
- b) `ap-south-1` for `frontend` and `us-east-2` for `reports`
- **c) `eu-west-1` for `frontend` and `us-east-2` for `reports`** <-
- d) `us-west-1` for `frontend` and `us-east-1` for `reports`

> **Explanation:** The region inherits from the lowest to the highest scope: the stack root, the type-level
> `aws/cloudformation.region`, base components, the component's own `region`, and finally its `overrides.region`, so
> `frontend` gets `eu-west-1` and `reports`, which has no region and no base, gets the type default `us-east-2`. The
> stack root is the lowest scope, not the highest. The component's own `ap-south-1` loses to `overrides`, and the
> base value `us-west-1` loses to both.

---

### Question 2
<!-- objective: 2.1 fixture: q0082 -->

An engineer works on a laptop with no AWS credentials. The `queue` component in `dev` uses a local `path:` template
with no `source:` and no output or secret lookups. The engineer wants to see the exact template body Atmos would send.
Which command fits?

- a) `atmos aws cloudformation validate queue -s dev`, which checks the template offline
- **b) `atmos aws cloudformation render queue -s dev`** <-
- c) `atmos aws cloudformation diff queue -s dev`, which needs no credentials when nothing changed
- d) `atmos aws cloudformation get template queue -s dev`, which reads the local template file

> **Explanation:** `render` skips component authentication and creates no CloudFormation client, so a local template
> renders offline. `validate` authenticates and calls the server-side `ValidateTemplate` API, and `diff` always
> authenticates and calls AWS to build a temporary change set. `get template` fetches the deployed stack's template
> from the CloudFormation API, not the local file.

---

### Question 3
<!-- objective: 2.2 -->

A CI job runs change set commands without a terminal on stdin and without `--auto-approve`. Which TWO commands fail
because they need confirmation? (Select TWO)

- a) `atmos aws cloudformation changeset create app -s prod`, which records a change set in AWS
- **b) `atmos aws cloudformation changeset execute app -s prod --changeset-name <name>`** <-
- c) `atmos aws cloudformation plan app -s prod`, because it creates a temporary change set in AWS
- **d) `atmos aws cloudformation changeset delete app -s prod --changeset-name <name>`** <-
- e) `atmos aws cloudformation changeset list app -s prod`

> **Explanation:** Executing and deleting a change set change state, so both prompt on a terminal and fail in a
> non-interactive session unless `--auto-approve` is passed. Creating a change set changes no stack, so it never asks
> and has no `--auto-approve` flag. `plan` and `diff` never ask either, and listing change sets is read-only.

---

### Question 4
<!-- objective: 4.1 fixture: q0084 -->

A team wants a notification after each StackSet rollout and adds this hook to the `guardrails` component:

```yaml
components:
  aws/cloudformation:
    guardrails:
      stack_name: org-guardrails
      path: template.yaml
      hooks:
        announce:
          events:
            - after.aws/cloudformation.stackset-create
          command: echo rolled-out
```

What happens?

- **a) `atmos validate stacks` fails, because no StackSet hook event exists** <-
- b) The hook runs after `stackset create` finishes in every account and region
- c) The hook runs only when `stackset create` is called with `--skip-hooks=false`
- d) Changing the event to `after.aws/cloudformation.apply` makes it run after `stackset create`

> **Explanation:** The `stackset` commands fire no lifecycle hook events, so `validate stacks` rejects
> `after.aws/cloudformation.stackset-create` as an unsupported hook event. The `stackset` verbs do not even register
> `--skip-hooks`, unlike `apply`, `diff`, `delete` and the drift and change set verbs that fire events. An `apply`
> event fires only for `apply` and `deploy`, never for a StackSet operation.

---

### Question 5
<!-- objective: 6.1 -->

The `api` component in `dev` declares these delivery targets:

```yaml
provision:
  default: direct
  targets:
    direct:
      kind: aws/cloudformation
      packaging: artifacts-use1
    artifacts-use1:
      kind: aws/s3
      bucket: acme-cfn-use1
      region: us-east-1
    artifacts-usw2:
      kind: aws/s3
      bucket: acme-cfn-usw2
      region: us-west-2
```

An engineer runs `atmos aws cloudformation backend create api -s dev`. What happens?

- a) Atmos creates `acme-cfn-use1`, the bucket of the first S3 target in alphabetical order
- b) Atmos creates `acme-cfn-use1`, because `provision.default` names `direct` and it packages there
- c) Atmos needs `--target direct`, and then it creates the packaging bucket of the direct target
- **d) The command fails as ambiguous until `--target` names one of the two S3 targets** <-

> **Explanation:** The `backend` verbs resolve a `kind: aws/s3` target on their own: one S3 target is used
> automatically, and with several, `create`, `update`, `delete` and `describe` fail until `--target` names one. There
> is no alphabetical default, and `provision.default` and the direct target's `packaging` play no part in this choice.
> Passing `--target direct` is an error, because `direct` is not a `kind: aws/s3` target.

---

### Question 6
<!-- objective: 5.1 -->

`atmos aws cloudformation drift detect` on a very large stack gives up after 15 minutes, while the detection in AWS
needs about 30 minutes. What change lets the command wait up to 40 minutes?

- a) Pass `--timeout 40m` to `atmos aws cloudformation drift detect`
- b) Pass `--fail-on-drift`, which keeps polling until drift is found
- c) Nothing, because the 15-minute drift wait in Atmos is a fixed limit
- **d) Set `timeout: 40m` on the component or on its inherited defaults** <-

> **Explanation:** Without a configured `timeout`, `drift detect` polls every 3 seconds and stops after 15 minutes; a
> component `timeout` supplies the operation deadline and replaces that default wait limit. The `drift detect` command
> has no `--timeout` flag. `--fail-on-drift` only turns found drift into a non-zero exit code, and the 15-minute limit
> is a default, not a fixed value.

---

### Question 7
<!-- objective: 5.1 -->

Which THREE statements about the drift commands are true? (Select THREE)

- **a) `drift describe` fires the `before` and `after.aws/cloudformation.drift-describe` events and accepts `--skip-hooks`** <-
- b) `drift detect --dry-run` starts the detection in AWS but skips the lifecycle hooks
- **c) `drift describe --all -s prod` shows the stored drift results of every CloudFormation component in `prod`** <-
- d) `drift detect --all -s prod` also runs drift detection for the Terraform components declared in the `prod` stack
- **e) `drift detect --affected --base origin/main --fail-on-drift` checks the affected components in dependency order** <-
- f) `drift detect` also fires the `drift-describe` events, because it prints the overall drift result

> **Explanation:** Both drift commands fire their own lifecycle events and accept `--skip-hooks`, and both take the
> bulk selection flags, so `--all -s prod` and `--affected --base origin/main` select CloudFormation components in
> dependency order. `--dry-run` validates static configuration only and calls no AWS API, so it starts nothing.
> Selection is limited to CloudFormation components, and `drift detect` fires only the `drift-detect` events, never
> the `drift-describe` ones.

---

### Question 8
<!-- objective: 2.4 fixture: q0088 -->

`deploy/dev.yaml` and `deploy/prod.yaml` declare the same two components (only `vars.stage` differs):

```yaml
components:
  aws/cloudformation:
    portal:
      metadata:
        tags: [edge]
        labels: { team: web, tier: gold }
      stack_name: "portal-{{ .vars.stage }}"
      path: template.yaml
    ledger:
      metadata:
        tags: [finance]
        labels: { team: web, tier: silver }
      stack_name: "ledger-{{ .vars.stage }}"
      path: template.yaml
```

Which TWO statements about `atmos aws cloudformation validate ... --dry-run` are true? (Select TWO)

- **a) `validate --tags=edge --dry-run`, with no `--all` and no `-s`, checks `portal` in both `dev` and `prod`** <-
- b) `--tags=edge` selects nothing unless `--all` or `--affected` is also passed
- c) `validate portal --tags=edge -s dev --dry-run` narrows the run to `portal` in `dev`
- **d) `--tags=edge,finance` matches either tag, while `--labels=team=web,tier=silver` must match both pairs** <-
- e) `--all --tags=finance --labels=tier=gold` selects both `ledger` and `portal`, the union of the two filters

> **Explanation:** `--tags` and `--labels` are bulk selections by themselves, and without `-s` they select matching
> components in every stack. Tags match any listed value, labels must match every pair, and combining them keeps only
> components that match both, so `finance` with `tier=gold` selects nothing. A component argument cannot be combined
> with `--all`, `--affected`, `--tags` or `--labels`, so that command fails.

---

### Question 9
<!-- objective: 5.1 -->

A team pages on-call with this hook on the `network` component and runs
`atmos aws cloudformation drift detect --all -s prod` every night:

```yaml
hooks:
  page-oncall:
    kind: command
    events: [after.aws/cloudformation.drift-detect]
    command: ./scripts/page.sh
    when: failure
```

A stack reports `DRIFTED`, but nobody is paged. What fixes this?

- a) Use `when: always`, because drift hooks support only the `always` predicate
- **b) Run `drift detect` with `--fail-on-drift`, so found drift counts as a failure** <-
- c) Move the hook to `before.aws/cloudformation.drift-detect`, because after hooks never run on failure
- d) Add `--skip-hooks=false`, because bulk runs skip after hooks by default

> **Explanation:** After hooks run with the operation's outcome, and a `DRIFTED` result is a successful run unless
> `--fail-on-drift` turns it into an error, so `when: failure` matches only with that flag. Hooks support the standard
> `when` predicates, not only `always`. After hooks do run when the operation fails, a before hook runs before any
> result exists, and bulk runs do not skip hooks by default.

---

### Question 10
<!-- objective: 1.2 fixture: q0090 -->

The default list merge strategy is in effect, and `deploy/dev.yaml` declares:

```yaml
components:
  aws/cloudformation:
    service-defaults:
      metadata: { type: abstract, component: service }
      parameters: { Environment: shared, LogRetention: "30" }
      capabilities: [CAPABILITY_IAM, CAPABILITY_AUTO_EXPAND]
      tags: { owner: platform, cost-center: shared }
    payments:
      metadata: { component: service, inherits: [service-defaults] }
      stack_name: dev-payments
      path: template.yaml
      parameters: { Environment: dev, Port: 8443 }
      capabilities: [CAPABILITY_NAMED_IAM]
      tags: { cost-center: payments }
```

Which THREE statements about `atmos describe component payments -s dev` are true? (Select THREE)

- **a) `parameters.LogRetention` is `"30"`, inherited from `service-defaults`** <-
- **b) `capabilities` is `[CAPABILITY_NAMED_IAM]` only** <-
- c) `parameters.Environment` is `shared`, because the base component is applied last
- **d) `tags` holds `owner: platform` and `cost-center: payments`** <-
- e) `capabilities` holds all three values, appended from the base and the component
- f) `parameters.Port` is the string `"8443"`, because CloudFormation parameters are strings

> **Explanation:** The `parameters` and `tags` maps deep-merge, with the derived component's values winning, so
> `LogRetention` comes from the base, `Environment` is `dev`, and `cost-center` is `payments` next to the inherited
> `owner`. Lists are replaced under the default list merge strategy, so only `CAPABILITY_NAMED_IAM` remains. `describe`
> shows the merged YAML value, the number `8443`; Atmos converts scalars to strings only when it builds the API request.

---

### Question 11
<!-- objective: 2.1 fixture: q0091 -->

With `templates.settings.enabled: true`, the `assets` component in `dev` declares an inline template whose bucket name
is `"{{ .vars.stage }}-site-assets"`. A developer runs
`atmos aws cloudformation render assets -s dev --dry-run` to preview the bucket name. What is printed?

- **a) No template, just a stderr line saying the configuration was validated without AWS calls** <-
- b) The template with `{{ .vars.stage }}` left as is, because a dry run skips Go templates
- c) The rendered template, after Atmos authenticates once to confirm that the credentials work
- d) The rendered template, after the before hooks run so that generated files exist

> **Explanation:** `--dry-run` on any CloudFormation verb validates static configuration only: it does not evaluate
> templates or YAML functions, authenticate, download sources, run hooks or call AWS. For `render` this means no
> template is printed at all, only the "Dry run: render assets in dev" line. Run `render` without `--dry-run` to see
> the rendered `dev-site-assets` name.

---

### Question 12
<!-- objective: 5.2 -->

A CI job deploys with `atmos aws cloudformation deploy app -s prod`. The team wants the job log to show each stack
event of that deployment while it runs. What else does the step need?

- **a) Nothing; `deploy` streams the events of the operation it started until the stack finishes** <-
- b) A `watch app -s prod` step in parallel, because `deploy` prints only its final status
- c) The `--ci` flag, which turns on event streaming for the apply that `deploy` runs
- d) A `logs app -s prod --follow` step, because `deploy` returns once the change set starts

> **Explanation:** `apply` and `deploy` execute the change set and then stream the stack events of the operation they
> started until it completes, so the job log already shows them. `watch` exists to attach to an operation that the
> current command did not start, such as one from the AWS Console. `--ci` only enables CI integration such as job
> summaries, and `deploy` does not return when the change set starts.

---

### Question 13
<!-- objective: 1.2 fixture: q0093 -->

`deploy/dev.yaml` (`vars.stage: dev`) declares two components that use the same template:

```yaml
components:
  aws/cloudformation:
    api:
      stack_name: "{{ .vars.stage }}-orders-api"
      path: template.yaml
    worker:
      metadata:
        component: api
      path: template.yaml
```

`api` resolves to the stack name `dev-orders-api`. What happens with `worker`?

- a) It deploys as a CloudFormation stack named `worker`, after the component
- b) It deploys as `dev-worker`, built from the Atmos stack and component names
- c) `atmos validate stacks` fails and reports that `worker` has no `stack_name`
- **d) Its operations fail, even with `--dry-run`, because `stack_name` has no default** <-

> **Explanation:** Atmos never derives a CloudFormation stack name from the component or the Atmos stack, so every
> real component must set `stack_name`, and Go templates such as `{{ .vars.stage }}` are supported in it. The missing
> name is caught when an operation runs, including `render` and `--dry-run`, with "component is missing a
> 'stack_name'". `validate stacks` passes this manifest.

---

### Question 14
<!-- objective: 3.1 -->

A script needs the `VpcId` Output of every CloudFormation component in `prod`. An engineer runs
`atmos aws cloudformation output --all -s prod VpcId`. What happens?

- a) Atmos prints the `VpcId` value of each component that declares it
- b) Atmos ignores the key and prints every Output of every selected component
- **c) Argument validation rejects the key; use `--format=json` and read it from the document** <-
- d) Atmos treats `VpcId` as a component name and selects only that component

> **Explanation:** With `--all`, `--affected`, `--tags` or `--labels`, `output` accepts no positional arguments, so
> the key fails argument validation before any AWS call. A bulk `json` run prints one document keyed by stack and
> component, from which a script can pick `VpcId`. The key is neither ignored nor treated as a component filter.

---

### Question 15
<!-- objective: 6.1 -->

The `edge` component in `prod` declares three `kind: aws/s3` targets, each with its own `auth.identity`. One target
names an identity that does not exist. What does `atmos aws cloudformation backend list edge -s prod` do?

- a) It stops at the failing target, before printing any row
- b) It skips the failing target silently and exits 0
- **c) It prints all rows, the failing one as an `error:` row, then exits non-zero** <-
- d) It prints all rows, because `backend list` uses the component's identity for every target

> **Explanation:** `backend list` resolves each target's identity separately and checks each bucket, so a failed target
> becomes an error row while healthy targets still print. After the rows, the command exits non-zero, naming the failed
> targets and hinting to run `backend describe --target <name>`. It neither aborts early, nor hides the failure, nor
> uses one identity for all targets.

---

### Question 16
<!-- objective: 2.2 -->

A release manager runs `atmos aws cloudformation changeset create app -s prod`, but the stack already matches the
desired template and parameters. What happens?

- a) Atmos keeps the `FAILED` change set as an audit record of the review
- **b) Atmos deletes the empty change set, reports that it was not kept, and exits 0** <-
- c) The command exits non-zero because CloudFormation marks the change set as `FAILED`
- d) Atmos keeps an empty change set that `changeset execute` can run as a no-op

> **Explanation:** CloudFormation reports a change set without changes as `FAILED`, so Atmos deletes it, prints
> "No changes; changeset not kept", and treats the run as a success. Nothing is kept, so there is no audit record and
> nothing for `changeset execute` to run.

---

### Question 17
<!-- objective: 2.2 -->

An operator copies a change set name from a chat message, with a typo, and runs
`atmos aws cloudformation changeset delete app -s prod --changeset-name <typo> --auto-approve`. What happens?

- a) Nothing is deleted and the command exits 0, like `delete` on a missing stack
- b) Atmos deletes the newest change set of the stack instead
- **c) It fails with `changeset not found` and a hint to run `changeset list`** <-
- d) Atmos lists the stack's change sets and asks which one to delete

> **Explanation:** Atmos looks the change set up first, because the AWS delete call would succeed for a missing name,
> and reports "aws/cloudformation changeset not found" with a hint to list the valid names. Only the stack-level
> `delete` treats a missing target as success. There is no fallback to another change set and no selection prompt.

---

### Question 18
<!-- objective: 4.1 -->

A teardown pipeline runs `atmos aws cloudformation stackset delete baseline -s prod --auto-approve`, but a previous
run already deleted the StackSet. What happens?

- a) The command fails with exit 1, so the step needs `continue-on-error`
- b) Atmos registers the StackSet again with `stackset create`, then deletes it
- **c) Atmos reports that the StackSet does not exist and exits 0** <-
- d) Atmos deletes a regular stack with the same name instead

> **Explanation:** A missing StackSet is not an error: `stackset delete` prints that there is nothing to delete and
> exits 0, the same as `delete` does for a missing stack, so the pipeline can re-run safely. Atmos never creates a
> StackSet during a delete, and it calls only StackSet APIs, never the API of a regular stack.

---

### Question 19
<!-- objective: 2.3 -->

A team adds `termination_protection: true` to the `vault` component without changing its template or parameters, and
runs `atmos aws cloudformation apply vault -s prod --auto-approve`. What happens?

- a) Atmos stops as soon as it finds no change, so protection waits for the next template change
- **b) Atmos prints `No changes`, deletes the empty change set, enables protection and shows outputs** <-
- c) Atmos executes the empty change set anyway, so that the new setting reaches the stack
- d) Atmos exits non-zero so that the CI job notices that nothing was deployed

> **Explanation:** For an empty change set, `apply` prints `No changes` and deletes it, but it still runs the
> follow-up steps: it enables configured termination protection and shows the stack outputs, then exits 0. The empty
> change set is never executed, and a no-op run is a success, not a failure.

---

### Question 20
<!-- objective: 1.2 fixture: q0100 -->

A team is migrating away from `timeout_in_minutes`. During the migration, `deploy/dev.yaml` declares:

```yaml
timeout: 2h
aws/cloudformation:
  timeout_in_minutes: 45
components:
  aws/cloudformation:
    batch-defaults:
      metadata: { type: abstract, component: batch }
      timeout: 20m
    ingest:   { metadata: { component: batch }, stack_name: dev-ingest, path: template.yaml }
    export:   { metadata: { component: batch, inherits: [batch-defaults] }, stack_name: dev-export, path: template.yaml }
    archive:  { metadata: { component: batch }, stack_name: dev-archive, path: template.yaml, timeout: 10m, timeout_in_minutes: 99 }
```

What does `atmos describe component <name> -s dev` show for `timeout` of `ingest`, `export` and `archive`?

- **a) `45m`, `20m` and `10m`** <-
- b) `2h`, `20m` and `99m`
- c) `45m`, `45m` and `10m`
- d) `2h`, `2h` and `99m`

> **Explanation:** The deprecated `timeout_in_minutes: N` is normalized at its own scope to `timeout: Nm`, so the type
> level supplies `45m`, which beats the stack root `2h` for `ingest`. `export` inherits `20m` from its base, which beats
> the type level. When both spellings are set at the same scope, `timeout` wins, so `archive` keeps `10m`.

---

### Question 21
<!-- objective: 4.1 -->

The `baseline` StackSet was created outside Atmos with the `SERVICE_MANAGED` permission model and still has stack
instances. The component's StackSet target, however, declares `permission_model: SELF_MANAGED`. What happens on
`atmos aws cloudformation stackset delete baseline -s prod --auto-approve`?

- a) Atmos trusts the target's `SELF_MANAGED` model and deletes the instances before the StackSet
- b) Atmos removes the instances through Organizations deployment targets, then the StackSet
- c) Atmos refuses every service-managed StackSet, even one without instances
- **d) Atmos describes the existing StackSet and rejects the delete before removing anything** <-

> **Explanation:** `stackset delete` consults no target: it describes the existing StackSet to learn its permission
> model, and a `SERVICE_MANAGED` StackSet that still has instances is rejected before anything is deleted. Remove those
> instances with AWS CloudFormation first. An empty service-managed StackSet can still be deleted with Atmos.

---

### Question 22
<!-- objective: 3.1 -->

A stack declares two Outputs, `VpcId` and `VPCId`. What does
`atmos aws cloudformation output net -s dev --format=dotenv --uppercase` do?

- **a) It fails with an error that names both keys** <-
- b) It prints one `VPCID` entry; the later key silently overwrites the earlier one
- c) It prints both keys unchanged, because `--uppercase` affects only stack and component names
- d) It prints both entries with uppercased values, because `--uppercase` applies to values

> **Explanation:** `--uppercase` uppercases Output keys, and because keys are case-sensitive, two keys that differ only
> in case would collide, so the command fails and names both instead of dropping a value. It changes keys, not values.
> In a bulk `json` or `yaml` run, the stack and component names are the ones it leaves alone.

---

### Question 23
<!-- objective: 1.3 fixture: q0103 -->

With `templates.settings.enabled: true`, the `flag` component in `dev` (`vars.stage: dev`) uses the string form:

```yaml
components:
  aws/cloudformation:
    flag:
      stack_name: "{{ .vars.stage }}-flag"
      template: |
        Resources:
          Flag:
            Type: AWS::SSM::Parameter
            Properties:
              Name: "/{{ .vars.stage }}/release-flag"
              Type: String
              Value: !env RELEASE_FLAG
```

What does the template body that Atmos sends to CloudFormation contain?

- **a) `Name: "/dev/release-flag"` and the literal text `Value: !env RELEASE_FLAG`** <-
- b) `Name: "/dev/release-flag"` and the value of `RELEASE_FLAG` from the environment
- c) Both lines unchanged, because a string-form template is sent exactly as written
- d) Nothing, because Atmos rejects a string-form template that contains a YAML tag

> **Explanation:** Go templates are rendered in both the string and map forms of an inline template, but YAML functions
> are evaluated only for values in the map form, so `!env` stays literal text inside the string. Use the map form, or
> include a file with `| eval`, to evaluate `!env`. A YAML tag inside the string is just text to Atmos.

---

### Question 24
<!-- objective: 3.2 -->

The consumer component `app` resolves `region: us-west-2` and reads `!aws.cloudformation.output vpc VpcId`. The
producer `vpc` in the same Atmos stack resolves `region: us-east-1`. Where does the lookup read the Output?

- a) In `us-west-2`, so the reference needs a fourth argument that names `us-east-1`
- b) Nowhere, because cross-region references are not supported; copy the value into `vars`
- **c) In `us-east-1`, the producer's resolved region, with no extra setting** <-
- d) In the region from `settings.aws_cloudformation.region`, which must be set on the consumer

> **Explanation:** The lookup uses the producer's resolved `region`, the same inherited value its CloudFormation
> commands use, so a consumer in another region reads it with no extra setting. The function takes only a component,
> an optional stack and an Output key, with no region argument. The `settings.aws_cloudformation.region` spelling is
> deprecated and would not describe the producer anyway.

---

### Question 25
<!-- objective: 4.2 -->

The `baseline` component resolves `region: us-west-2`. Its StackSet target lists
`regions: [us-east-1, eu-west-1, ap-southeast-2]`. In which region does `stackset create` create the StackSet itself?

- a) In `us-east-1`, the first entry of the target's `regions` list
- b) In all three listed regions, with one StackSet per region
- **c) In `us-west-2`, the component's resolved region** <-
- d) In the region given by a `region` key on the StackSet target

> **Explanation:** The CloudFormation client for the `stackset` commands uses the component's resolved region, so the
> StackSet (its administration side) lives in `us-west-2`, while `regions` only says where stack instances go. One
> StackSet named after `stack_name` is created, with instances per region. A StackSet target has no `region` key that
> Atmos reads.

---

### Question 26
<!-- objective: 5.3 fixture: q0106 -->

An engineer suspects that someone edited a deployed stack by hand and wants to diff the template submitted to
CloudFormation against the local `template.yaml` of the `cache` component, comments and key order included. Which
command fits?

- a) `atmos aws cloudformation get template cache -s dev`, which prints the submitted body byte for byte
- **b) `atmos aws cloudformation get template cache -s dev --original`** <-
- c) `atmos aws cloudformation render cache -s dev`, which shows the deployed template
- d) `atmos aws cloudformation output cache -s dev --format=yaml`, which includes the template body

> **Explanation:** `get template --original` fetches the user-submitted body and prints it exactly as CloudFormation
> returned it, so it can be diffed against the source file. Without `--original`, Atmos fetches the processed template
> and re-serializes it as pretty-printed YAML. `render` reads only the local template, and `output` prints Outputs,
> not templates.

---

### Question 27
<!-- objective: 3.3 -->

`atmos aws cloudformation list -s prod` marks the stack `legacy-dns` as `managed`, although it was created by hand
years ago and Atmos never deployed it. Why?

- a) The stack carries a tag written by an earlier Atmos import
- **b) Its name equals a `stack_name` configured in `prod`** <-
- c) `list` checks AWS CloudTrail to see which tool created the stack
- d) `managed` means the stack has a change set that Atmos created

> **Explanation:** `managed` only means that the stack's name equals the `stack_name` of an `aws/cloudformation`
> component in the given Atmos stack, or in any stack when `--stack` is omitted. Atmos does not check tags, history or
> change sets, so a hand-made stack with a matching name is `managed`, and a stack whose component was removed is
> `unmanaged`.

---

### Question 28
<!-- objective: 1.3 fixture: q0108 -->

A template ported from Rain is used through `path: template.yaml` by the `alerts` component:

```yaml
Description: Alerting stack ported from a Rain project
Resources:
  Channel:
    Type: AWS::SNS::Topic
    Properties:
      TopicName: !Rain::Env ALERT_TOPIC
```

Which statement is true?

- **a) `render` fails locally and names the `!env` replacement, while `validate stacks` and `plan --dry-run` pass** <-
- b) `atmos validate stacks` reports the Rain directive in the template file
- c) Atmos reads `ALERT_TOPIC` from the environment for `!Rain::Env`, as Rain did
- d) Nothing fails locally; CloudFormation rejects the body as YAML that is not well-formed

> **Explanation:** Every command that reads the template, such as `render`, `validate`, `plan` or `apply`, detects
> Rain directives before any AWS call and names the Atmos-native replacement for each. `validate stacks` and
> `--dry-run` never open the template file, so they do not report it. Atmos does not preprocess Rain directives, so it
> never resolves `!Rain::Env` itself.

---

### Question 29
<!-- objective: 6.2 fixture: q0109 -->

The `cdn` component uses a local template with no `source:` and sets:

```yaml
provision:
  workdir:
    enabled: true
```

What happens when the team runs `atmos aws cloudformation render cdn -s dev`?

- a) Atmos copies the local template folder into a per-instance workdir, as for Terraform
- **b) It fails, as does every other CloudFormation command for `cdn`, even with `--dry-run`** <-
- c) Atmos ignores the setting and reads `components/cloudformation/cdn` directly
- d) Atmos expects a `vendor.yaml` entry for `cdn` and pulls it into the workdir

> **Explanation:** CloudFormation workdirs apply only to `source:` downloads, and CloudFormation never copies local
> components into workdirs, so every command for this component fails before any AWS call, including `render` and
> `--dry-run`. The setting is not ignored. CloudFormation components do not support `vendor.yaml` with
> `atmos vendor pull`; remove the setting or add a `source:`.

---

### Question 30
<!-- objective: 2.3 -->

The `app` stack in `prod` is in `UPDATE_COMPLETE`. To keep its log bucket, an operator runs
`atmos aws cloudformation delete app -s prod --retain-resources=LogsBucket --auto-approve`. What happens?

- a) Atmos deletes the stack and keeps `LogsBucket` in place
- b) Atmos deletes the stack and then warns that the flag was ignored
- c) Atmos deletes the stack; `LogsBucket` goes on the next `delete` without the flag
- **d) Atmos refuses the flag, before deleting anything, as the stack is not in `DELETE_FAILED`** <-

> **Explanation:** `--retain-resources` is valid only for a stack in `DELETE_FAILED`, which is how CloudFormation
> defines the option, and Atmos checks the live status first and refuses the flag for any other status before anything
> is deleted. When a delete ends in `DELETE_FAILED`, the hint names the resources that could not be deleted and shows
> the retry with `--retain-resources`. Retained resources stay in place; a later delete does not remove them.

---

### Question 31
<!-- objective: 1.3 -->

A team is replacing Rain directives with their Atmos-native equivalents. Which TWO replacements match the migration
guide? (Select TWO)

- **a) `!Rain::Env NAME` -> a template parameter fed by `!env NAME` in the component's `parameters:`** <-
- b) `!Rain::Include file.yaml` -> list the fragment in the `import:` section of the stack manifest
- **c) `!Rain::S3 path` -> `archive` and `publish` hook steps, with the bucket and key passed in `parameters:`** <-
- d) `!Rain::S3 path` -> nothing, because an `aws/s3` packaging target uploads local code for the template automatically
- e) `!Rain::Module` -> Atmos expands Rain modules natively while it renders the template

> **Explanation:** `!Rain::Env` becomes a CloudFormation parameter fed by `!env`, and `!Rain::S3` becomes packaging hook
> steps that upload the asset, with its location passed to the template through `parameters:`. A packaging target
> uploads only the template body, never local code. `import:` merges stack manifests, so `!Rain::Include` maps to
> `!include` inside a template included with `| eval`, and Rain modules have no Atmos equivalent.

---

### Question 32
<!-- objective: 1.4 -->

A CloudFormation component uses `path: cdk.out/App.template.json` and a hook bound to
`before.aws/cloudformation.apply` that runs `npm run synth` with `on_failure: fail`. The `cdk.out` folder does not
exist before the run. What happens on `atmos aws cloudformation apply app -s dev`?

- **a) Atmos authenticates, provisions the source, runs the hook, and then reads the new template** <-
- b) Atmos reads the template before the hooks run, so a second run deploys the fresh synthesis
- c) Atmos runs the hooks before authentication, so `npm run synth` cannot use AWS credentials
- d) If synthesis fails, Atmos falls back to the template left in `cdk.out` by an earlier run

> **Explanation:** For template-consuming commands, Atmos authenticates, provisions the component source and runs the
> before hooks, and only then reads file templates and stack policies, so a hook can generate the template that the
> same invocation submits. A failed hook with `on_failure: fail` stops the operation before any old template is read or
> submitted.

---

### Question 33
<!-- objective: 2.4 fixture: q0113 -->

The CloudFormation component `reporting` declares a Terraform prerequisite:

```yaml
components:
  aws/cloudformation:
    reporting:
      stack_name: dev-reporting
      path: template.yaml
      dependencies:
        components:
          - component: database
            kind: terraform
```

What does `atmos aws cloudformation apply --all -s dev` do about `database`?

- **a) Nothing; deploy it first with `atmos terraform apply`, or run `atmos stack deploy`** <-
- b) It runs `atmos terraform apply database` first, then deploys `reporting`
- c) It fails, because `reporting` depends on a component of another kind
- d) It deploys `database` too when `--include-dependents` is added to the run

> **Explanation:** The CloudFormation bulk commands select only CloudFormation components and order them among
> themselves, so a cross-kind dependency is neither deployed nor treated as an error. Deploy the Terraform prerequisite
> first, or use `atmos stack deploy`, which orders components across kinds. `--include-dependents` adds dependent
> CloudFormation components to an affected run, never Terraform ones.

---

### Question 34
<!-- objective: 4.2 -->

An S3 delivery target declares `auth.identity: shared-services`, and that identity's session has expired. What
happens when `apply` needs to upload an oversized template through this target?

- a) Atmos falls back to the component's identity and prints a warning
- b) Atmos falls back to the AWS SDK default credential chain for the upload
- c) Atmos retries the upload with the identity used by the component's hooks
- **d) The command stops with a target authentication error and no fallback** <-

> **Explanation:** An authentication failure for a target stops the command, and Atmos does not retry with the
> component's credentials. The SDK default chain applies only when Atmos authentication is disabled with
> `--identity=false`, and target authentication is kept separate from component hooks and secret lookups.

---

### Question 35
<!-- objective: 3.3 fixture: q0115 -->

The deployed stack `network-dev` of the `network` component contains a nested stack resource `SubnetsStack` of type
`AWS::CloudFormation::Stack`. What does `atmos aws cloudformation tree network -s dev` print?

- a) `network-dev`, then each nested stack's full ARN on a child line
- b) A tree of Atmos components ordered by their `dependencies.components`
- c) Every nested stack at any depth, including those still in `CREATE_IN_PROGRESS`
- **d) `network-dev`, then `SubnetsStack` followed by its nested stack name in parentheses** <-

> **Explanation:** `tree` walks the deployed stack's resources and recurses into each created
> `AWS::CloudFormation::Stack`, up to 10 levels deep. The root line is the stack name, and each nested stack shows its
> logical ID in the parent and its stack name in parentheses, never the ARN. A nested stack still in
> `CREATE_IN_PROGRESS` has no physical ID yet and is omitted, and Atmos component dependencies play no part.

---

### Question 36
<!-- objective: 2.4 -->

The `dev` stack contains Terraform and CloudFormation components. An engineer runs
`atmos stack destroy --all --stack=dev --max-concurrency=3` without `--auto-approve`. What happens?

- a) The run proceeds with three workers, because CloudFormation destroy never prompts
- b) Atmos falls back to one worker, so that the prompts can still read stdin
- c) Atmos skips the CloudFormation components with a notice and destroys the rest
- **d) Atmos rejects the plan before anything runs, because some components prompt** <-

> **Explanation:** `stack destroy` runs CloudFormation components through `atmos aws cloudformation destroy`, which
> prompts like Terraform destroy, and concurrent workers have no stdin. With `--max-concurrency` above 1, such a plan is
> rejected before any component runs unless `--auto-approve` is set or the run is a `--dry-run`. Atmos neither drops to
> one worker nor skips the CloudFormation components.

---

### Question 37
<!-- objective: 5.3 fixture: q0117 -->

A team wants Atmos to wait as long as CloudFormation needs for the `search` component and sets `timeout: 0s` on it.
What happens?

- a) The deadline is disabled, so Atmos waits until CloudFormation finishes
- **b) Even `render` and `--dry-run` fail; omit `timeout` to keep the default waits** <-
- c) Atmos ignores the value with a warning and applies the default wait limits
- d) Atmos rejects it, but `timeout: -1` would be accepted as an unlimited deadline

> **Explanation:** `timeout` must be a positive duration, and `0s`, negative values and unparsable values are rejected
> locally before any AWS call, so even `render` and `--dry-run` fail with "duration must be positive". No value
> disables the deadline; without `timeout`, the default wait limits apply. An invalid value is never silently ignored.

---

### Question 38
<!-- objective: 6.2 -->

A new account has no packaging bucket yet. The component sets `provision.backend.enabled: true`, declares one
`kind: aws/s3` target, and its template is larger than the inline limit. The pipeline first runs
`atmos aws cloudformation plan app -s dev`. What happens?

- a) `plan` creates the packaging bucket, because `provision.backend.enabled` is `true`
- b) The upload creates the bucket implicitly when the bucket does not exist yet
- **c) `plan` stops before uploading; only `apply` and `deploy` create the bucket** <-
- d) `plan` sends the template inline, because only `apply` uses the packaging bucket

> **Explanation:** With `provision.backend.enabled: true`, only `apply` and `deploy` create a missing packaging bucket.
> `validate`, `diff`/`plan` and `changeset create` can upload an oversized template but never create the bucket, so
> they stop with a hint to run `backend create` or `apply`. The upload never creates a bucket, and an oversized
> template cannot be sent inline.

---

### Question 39
<!-- objective: 3.2 -->

The producer stack's `DbEndpointSecret` Output references a `NoEcho` parameter, and a consumer component reads it with
`!aws.cloudformation.output`. Which TWO statements are true? (Select TWO)

- **a) The consumer receives the real value, not a masked placeholder** <-
- **b) `atmos describe component` on the consumer can show that value** <-
- c) The function returns `<MASKED>` for Outputs that reference a `NoEcho` parameter
- d) The function also needs `cloudformation:GetTemplate`, to read the `NoEcho` metadata of the producer
- e) The function reads the Outputs recorded by the last `apply` instead of calling AWS each time

> **Explanation:** Internal lookups return real values, and presentation masking applies only to the `output` command,
> so a command that describes the consumer can expose the secret; keep secrets out of CloudFormation Outputs. The
> function calls `DescribeStacks` live on every evaluation and does not read the deployed template, so
> `GetTemplate` is needed only for masking in the `output` command.

---

### Question 40
<!-- objective: 4.2 -->

An engineer runs `atmos aws cloudformation apply app -s dev --identity=false`. The component's direct target declares
`auth.identity: deployer`. What happens to authentication?

- a) The target's declared identity still wins, because target auth outranks the flag
- **b) The AWS SDK default chain is used, with a warning for that target** <-
- c) The command fails, because the target requires its declared identity
- d) Atmos prints the bypass warning before every API call it makes

> **Explanation:** `--identity=false` (or `ATMOS_IDENTITY=false`) disables Atmos authentication for delivery targets
> too, so the AWS SDK default credential chain applies even when a target declares an identity. Atmos warns once per
> target that declares one, not on every call, and the declared identity does not override the flag.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | c | 11 | a | 21 | d | 31 | a,c |
| 2 | b | 12 | a | 22 | a | 32 | a |
| 3 | b,d | 13 | d | 23 | a | 33 | a |
| 4 | a | 14 | c | 24 | c | 34 | d |
| 5 | d | 15 | c | 25 | c | 35 | d |
| 6 | d | 16 | b | 26 | b | 36 | d |
| 7 | a,c,e | 17 | c | 27 | b | 37 | b |
| 8 | a,d | 18 | c | 28 | a | 38 | c |
| 9 | b | 19 | b | 29 | b | 39 | a,b |
| 10 | a,b,d | 20 | a | 30 | d | 40 | b |
