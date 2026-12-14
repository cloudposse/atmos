# Study Notes

These notes teach the 18 objectives of the Atmos Certified Specialist - CloudFormation (ACS-CFN-001), domain by
domain and in objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material and the
basics of AWS CloudFormation (templates, parameters, stacks, change sets) are assumed: the notes move straight to what
an engineer delivering CloudFormation with Atmos must get right - which command, flag or section fits, how component
configuration merges and inherits, what a field does and its default, what a command does and does NOT do (what it
authenticates, what it sends to AWS, what it keeps or deletes), and the order things run in. The `atmos aws
cloudformation` commands are marked experimental in this version; the notes describe their documented behavior.

A few behaviors are under review in this version: the docs and the binary may disagree, and a fix is planned. Where the
notes say **check the current docs**, the exam does not test that point. Read the linked docs pages for each section,
and try the offline checks on the [cloudformation](/examples/cloudformation) and
[cloudformation-advanced](/examples/cloudformation-advanced) examples: `atmos describe component <c> -s <stack>
--format json --query .<section>`, `atmos validate stacks`, `atmos aws cloudformation render <c> -s <stack>`,
`atmos aws cloudformation fmt <c> -s <stack> --check`, any verb with `--dry-run`, and `--help=all` on any command.
None of them creates a CloudFormation client or changes anything in AWS (as long as the stack manifests use no YAML
function that reads AWS, a store or a secret, and no component has an uncached `source`).

## 1. CloudFormation components and stack configuration (20%)

### 1.1 CloudFormation components and the component type in `atmos.yaml`

**A native component type.** CloudFormation components are a built-in Atmos component type. Atmos calls the
CloudFormation API in-process through the AWS SDK for Go v2: no `aws` CLI, no Rain and no `sam` binary is involved.
Every command lives under `atmos aws cloudformation` (alias `cfn`, so `atmos aws cfn output ...` also works).

**The type key is `aws/cloudformation`, with the slash,** in both places it appears:

```yaml
# atmos.yaml
components:
  aws/cloudformation:
    base_path: components/cloudformation   # the default, may be omitted
    source:
      ttl: 1h                               # project default for remote sources (6.2)
```

```yaml
# stacks/deploy/acme-dev.yaml
components:
  aws/cloudformation:
    network:
      stack_name: acme-dev-network
      path: template.yaml
      parameters:
        CidrBlock: "10.20.0.0/16"
```

Neither `cloudformation:` nor `cfn:` is a component-type key. When `atmos.yaml` has no `components."aws/cloudformation"`
block, the base path still defaults to `components/cloudformation`: `atmos describe config --format json --query
'.components["aws/cloudformation"].base_path'` prints `"components/cloudformation"`. Nothing has to be set for
CloudFormation components to be discovered.

**The component directory.** A component's directory is `<base_path>/<metadata.component>`, or
`<base_path>/<instance name>` when no `metadata.component` is set. Its `path:` and `stack_policy.file:` resolve
relative to that directory (not to `base_path` itself, and not to the stack manifest), and hooks run in that
directory. Instance `greeting` with `metadata.component: cdk-app` and `path: cdk.out/App.template.json` reads
`components/cloudformation/cdk-app/cdk.out/App.template.json`. Instances that share a base component share its
directory.

```text
components/cloudformation/
  network/
    template.yaml
    stack-policy.json
```

**Region resolution.** CloudFormation API calls need a region. Most specific wins:

1. The component's resolved `region` (including inherited defaults).
2. The active identity's region.
3. The AWS SDK default chain (`AWS_REGION`, shared config).

An unresolved stack-configuration region is therefore not an error by itself; it defers to the identity and the SDK.

**Region inheritance.** `region` is a CloudFormation stack section of its own and inherits through five scopes, lowest
to highest precedence:

1. Stack root `region`.
2. The stack's type-level `aws/cloudformation.region`.
3. Base components from `metadata.inherits`, in inheritance order.
4. The component's own `region`.
5. The component's `overrides.region`.

```yaml
region: us-east-1                # stack root (lowest)

aws/cloudformation:
  region: us-east-2              # type default

components:
  aws/cloudformation:
    shared:
      metadata: {type: abstract}
      region: us-west-1
    api:
      metadata: {inherits: [shared]}
      overrides:
        region: eu-west-1        # highest: api deploys in eu-west-1
    worker:
      stack_name: acme-worker    # no region, no base: worker uses us-east-2
      path: template.yaml
```

The stack-root `region` is a CloudFormation-only default: it is not copied into the `vars` of the stack's Terraform
components (Terraform provider regions stay Terraform configuration). And a CloudFormation component's region never
comes from `vars.region`: a component with `vars.region: eu-west-1` and a stack root `region: us-east-1` deploys in
`us-east-1`. Output lookups (3.2) use the producer's resolved region.

**The deprecated region key.** `settings.aws_cloudformation.region` still works, with a deprecation warning. Atmos
normalizes it to `region` per scope before the scopes merge, so a legacy value on the component still overrides a
modern type-level `aws/cloudformation.region`. When both spellings appear at the same scope, `region` wins. Migrate
with `atmos doctor --only=cloudformation-region --fix` (add `--dry-run` to preview).

**`env` never selects the region.** Because Atmos builds the SDK client in-process from the identity, an
`AWS_REGION` or `AWS_DEFAULT_REGION` entry in the component's `env:` block does not choose the CloudFormation region.
Atmos warns that the entry is ignored when it differs from the resolved region. Set `region` instead.

**Account selection.** The account a component deploys into is the active identity's account. To deploy into another
account, select an identity for that account: the component's default identity, an explicit `--identity=<name>`, or a
delivery target's `auth` (4.2). There is no `account_id` setting. `role_arn` does not change the account or the
identity Atmos calls the API with: it is the CloudFormation service role, sent as `RoleARN` on the change set and on
`DeleteStack`, which CloudFormation itself assumes to create, update and delete the stack's resources. It is optional:
without it, CloudFormation uses a role previously associated with the stack, or else a temporary session from the
caller's credentials.

**The type-level section.** A stack's `aws/cloudformation:` section holds shared defaults only. The schema accepts
`region`, `timeout` (and the deprecated `timeout_in_minutes`), `vars`, `env`, `settings`, `locals`, `hooks`, `auth`,
`dependencies`, `source` and `provision`. CloudFormation-specific component fields are rejected there by `atmos
validate stacks`:

```yaml
aws/cloudformation:
  region: us-east-2          # accepted: the type default for region
  hooks:                     # accepted: merged into every CloudFormation component
    lint: {...}
  parameters: {...}          # rejected: additionalProperties 'parameters' not allowed
  tags: {...}                # rejected
  capabilities: [...]        # rejected
```

Put shared parameters, tags and capabilities on an abstract base component and inherit it instead.

**No `generate` section.** CloudFormation components do not support `generate` - not on the component, not in its
`overrides`, not in the type-level section. Stack processing fails ("aws/cloudformation components do not support a
'generate' section"), so `atmos validate stacks` and even `atmos describe component` fail. Write the template inline in
`template:` or reference a file with `path:`.

See [CloudFormation configuration](/cli/configuration/components/aws-cloudformation),
[Region inheritance](/cli/configuration/components/aws-cloudformation#region-inheritance) and
[Using CloudFormation](/components/cloudformation).

### 1.2 The CloudFormation-specific stack sections

| Section | What it does | Notes |
|---|---|---|
| `template` / `path` | Inline template body / template file | Exactly one; mutually exclusive |
| `stack_name` | The CloudFormation stack name | No default; Go templates allowed |
| `parameters` | Template parameters | Map or `ParameterKey` list |
| `capabilities` | Acknowledged capabilities | `CAPABILITY_IAM`, `CAPABILITY_NAMED_IAM`, `CAPABILITY_AUTO_EXPAND` |
| `tags` | Stack tags sent to AWS | Map of tag names to values |
| `stack_policy` | Stack policy | `file` or `body`, never both |
| `role_arn` | CloudFormation service role | See 1.1 |
| `notification_arns` | SNS topics for stack events | |
| `disable_rollback` | Rollback behavior on failure | For its exact scope, check the current docs |
| `termination_protection` | Enables termination protection | Apply only turns it on (2.3) |
| `timeout` | Deadline of the remote operation | Duration; inherits like `region` |

**`template` and `path` are mutually exclusive.** With both set, `atmos validate stacks` fails (the schema's
`not: required [template, path]` rule) and every operation fails with "'template' and 'path' are mutually exclusive".
Atmos never merges the file with the inline map and neither one wins. With neither (on a non-abstract component without
`source`), operations fail with a missing-template error.

**`stack_name` has no default.** Atmos never derives the CloudFormation stack name from the component, the instance
or the Atmos stack, so every non-abstract component must set it. When you migrate an existing stack, set its existing
name. Go templates work: `stack_name: "{{ .vars.stage }}-network"` with `vars.stage: dev` describes as `dev-network`.
A missing `stack_name` passes `atmos validate stacks`, but every CloudFormation operation, including `render` and
`--dry-run`, fails with "aws/cloudformation component is missing a 'stack_name'".

**Parameters.** Two shapes are accepted:

```yaml
parameters:                            # map form
  Environment: dev
  Port: 8080                           # sent as "8080"
  Subnets: [subnet-a1, subnet-b2]      # sent as "subnet-a1,subnet-b2"
```

```yaml
parameters:                            # list form (AWS CLI shape)
  - ParameterKey: Environment
    ParameterValue: dev
  - ParameterKey: AdminPassword
    UsePreviousValue: true             # keep the deployed value on an update
```

All parameter rules are checked locally before any AWS call (`render` already reports them):

- In the map form, scalars become strings and lists are joined with commas. This happens only when Atmos builds the
  API request: `describe component --query .parameters` shows the merged YAML values (the number `8080`).
- A `null` value is an error ("Parameter values cannot be null"; often an output dependency not deployed yet). Write
  `""` for an intentional empty string.
- A nested map value in the map form is an error ("parameter values must be scalars or lists"), so the map form cannot
  express `UsePreviousValue`: use the list form with `UsePreviousValue: true` and no `ParameterValue`.
- A list entry that sets both `UsePreviousValue: true` and `ParameterValue` is an error.
- `UsePreviousValue` cannot be used for a stack's first deployment (2.2).

**Reusing parameter files.** `!include` an AWS CLI parameter array as-is: `parameters: !include
../../params/acme-dev.json`. For a Rain config file, select its `Parameters` section with a YQ expression:
`parameters: !include ../../params/rain-dev.yaml .Parameters` (and `.Tags` for `tags`). Atmos does not detect Rain
config files: including the whole file as `parameters` turns `Parameters` and `Tags` into two parameters with map
values and fails at operation time. `!include.raw` returns a string, which is not a valid parameters shape.

**Merging with `metadata.inherits`.** CloudFormation sections merge like any other Atmos section under the default list
merge strategy: maps deep-merge and the derived value wins; lists are replaced. With a base that sets `capabilities:
[CAPABILITY_IAM, CAPABILITY_AUTO_EXPAND]`, `parameters: {Environment: base, Shared: base}` and `tags: {team: platform,
cost: base}`, and a child that sets `capabilities: [CAPABILITY_NAMED_IAM]`, `parameters: {Environment: dev}` and
`tags: {cost: app}`:

- `.capabilities` is `["CAPABILITY_NAMED_IAM"]` only (replaced, not appended).
- `.parameters` keeps `Shared: base` and has `Environment: dev`.
- `.tags` is `{cost: app, team: platform}`.

**Stack tags.** `tags:` must be a map of tag names to values. The AWS CLI list form `[{Key: team, Value: platform}]` is
rejected rather than dropped (`validate stacks` reports "tags: expected object, but got array", and operations fail
locally too), so a stack is never deployed untagged by accident. Reshape an AWS CLI tags file into a map yourself:

```yaml
tags: !include 'tags.json ".[] as $t ireduce ({}; .[$t.Key] = $t.Value)"'
```

Atmos `metadata.labels` and `metadata.tags` (the `--labels`/`--tags` selectors) never flow into CloudFormation stack
tags, and neither do `vars`: every stack tag must be declared in `tags:`. A component with labels and Atmos tags but no
`tags:` describes `.tags` as `null`.

**Capabilities.** Only `CAPABILITY_IAM`, `CAPABILITY_NAMED_IAM` and `CAPABILITY_AUTO_EXPAND` (the SDK enum) are valid.
Atmos checks each value locally, and an unknown value (a typo, or `CAPABILITY_RESOURCE_POLICY`) fails before any AWS
call with "is not a valid capability", naming the valid set. `atmos validate stacks` does not check the values (the
schema only requires a list of strings), and Atmos never adds a capability on its own: only the configured list is
sent.

**Stack policy.** Give it one of two ways, never both:

```yaml
stack_policy:
  file: stack-policy.json          # relative to the component directory, used verbatim
```

```yaml
stack_policy:
  body:                            # inline; a map is serialized to JSON, a string is used as written
    Statement:
      - Effect: Deny
        Action: "Update:Replace"
        Principal: "*"
        Resource: "LogicalResourceId/{{ .vars.stage }}Database"   # rendered: devDatabase
```

An inline `body` is stack configuration, so Go templates and YAML functions are rendered in it. With both `file` and
`body` set, every CloudFormation command for the component, including `render`, `fmt` and `--dry-run`, fails before
any AWS call with "'stack_policy.file' and 'stack_policy.body' are mutually exclusive". When the policy is installed is
covered in 2.3.

**Timeout.** `timeout` takes an Atmos duration (`30m`, `1h30m`, `2d`, `PT2H`; a bare number means seconds) and
inherits through the same five scopes as `region` (stack root, type level, base components, component,
`overrides.timeout`). The deprecated `timeout_in_minutes: N` is normalized per scope to `timeout: Nm`; it now enforces
a deadline (it used to be ignored) and warns. When both are set at the same scope, `timeout` wins. Migrate with `atmos
doctor --only=cloudformation-timeout --fix`. With stack root `timeout: 2h`, type level `timeout_in_minutes: 45` and an
abstract base `timeout: 20m`:

| Component | Own setting | Resolved `timeout` |
|---|---|---|
| no base, no own value | - | `45m` (type level beats stack root) |
| inherits the base | - | `20m` |
| `timeout: 10m` and `timeout_in_minutes: 99` | both at one scope | `10m` |
| base `20m`, own `5m`, `overrides.timeout: 90` | overrides | `90` (90 seconds) |

What the deadline covers is in 5.3.

See [CloudFormation-specific sections](/stacks/components/aws-cloudformation#cloudformation-specific-sections),
[Parameters](/stacks/components/aws-cloudformation#parameters) and
[Operation timeout](/stacks/components/aws-cloudformation#operation-timeout).

### 1.3 Templates as files or inline, with Go templates and YAML functions

**File templates are sent as written.** A template file referenced by `path:` is used verbatim: Atmos renders neither
Go templates nor YAML functions in it. `BucketName: "{{ .vars.stage }}-logs"` stays literal (also with
`templates.settings.enabled: true`), and `!Ref` stays a short-form tag that CloudFormation understands. Atmos does not
reject a file containing `{{`; it simply sends it. Use an inline `template:` (or `template: !include <file> | eval`)
when a template needs per-stack values.

**The `path` value itself is rendered.** Go templates in the `path:` setting are stack configuration, so one component
can select a different file per stack: `path: "{{ .vars.stage }}.yaml"` reads `dev.yaml` in the dev stack
(`describe component --query .path` shows `dev.yaml`). The selected file's contents are still sent as written.

**Inline templates are stack configuration.** Atmos renders an inline `template:` before sending it:

| Form | Go templates | YAML functions | Short-form intrinsics |
|---|---|---|---|
| Map form (`template:` with YAML keys) | Rendered | Evaluated in values | Rewritten to long form |
| String form (`template: |`) | Rendered | NOT evaluated (stay literal text) | Kept as text |
| File (`path:`) | Not rendered | Not evaluated | Kept as written |

In the map form, CloudFormation short-form intrinsics (`!Ref`, `!Sub`, `!GetAtt`, `!Join`, ...) are accepted by the
stack manifest parser and rewritten to their long form before the template is sent; the dotted `!GetAtt Role.Arn`
becomes the two-element list `{"Fn::GetAtt": ["Role", "Arn"]}`, and `!Ref Marker` becomes `{"Ref": "Marker"}`. Atmos
does not resolve them to values.

```yaml
components:
  aws/cloudformation:
    flag:
      stack_name: "{{ .vars.stage }}-flag"
      template:                                    # map form
        Resources:
          Flag:
            Type: AWS::SSM::Parameter
            Properties:
              Name: "/acme/{{ .vars.stage }}/flag" # Go template: rendered
              Type: String
              Value: !env FLAG_VALUE               # YAML function: evaluated
        Outputs:
          FlagName:
            Value: !Ref Flag                       # rewritten to Ref:
```

In the string form (`template: |`), the same `Value: !env FLAG_VALUE` line stays literal text in the body sent to
CloudFormation; only the Go templates are rendered. A string body is printed by `render` exactly as written after
Go-template rendering, so a JSON string body stays JSON, while a map template prints as YAML.

**Keep the file, still use YAML functions: `!include ... | eval`.**

```yaml
template: !include ../../components/cloudformation/fn/template.yaml | eval
```

- With `| eval`, every Atmos function in the included template is evaluated as if written in the manifest. A nested
  `!include` resolves `./` and `../` relative to the included template file (bare paths relative to `base_path`). A
  non-YAML file loads as a string, which is how a Lambda handler lands in `Code.ZipFile` (the replacement for
  `!Rain::Embed`); a nested YAML file loads as structured data.
- Without `| eval`, the included template is data: CloudFormation short-form intrinsics are still preserved (rewritten
  to long form), but Atmos function tags inside it are dropped and only their argument remains. A nested `!include
  ./src/handler.py` becomes the literal string `./src/handler.py`, and `!env DEPLOY_OWNER` becomes `DEPLOY_OWNER`. The
  stack still loads.
- `| eval` is a deliberate opt-in, never the default, because it lets the included file run any YAML function,
  including `!exec`.

**CloudFormation dynamic references.** `{{resolve:ssm:/acme/param}}` uses the same `{{ }}` delimiters as Go
templates. In an inline template, escape the opening braces once:

```yaml
Value: '{{ "{{" }}resolve:ssm:/acme/param}}'    # Atmos emits {{resolve:ssm:/acme/param}}
```

Unescaped, the inline template fails to render (`function "resolve" not defined`). A backslash is not Go template
syntax and does not escape anything. A file template (`path:`) is not rendered, so its dynamic references need no
escaping.

**`template:` is never a file name.** `template: network.yaml` is parsed as a template body and fails locally before any
AWS call, explaining that "template is an inline body, not a file path" with the hint "Use path: network.yaml". Atmos
does not load the file. `atmos validate stacks` accepts the string; `render` and the other template-reading commands
report it.

**Rain directives fail locally.** Atmos does not preprocess Rain. A `path:` template that still contains Rain
directives (`!Rain::Env`, `!Rain::Embed`, `${Rain::Constant}`, a top-level `Rain:` or `Modules:` section) fails in
every command that reads the template (`render`, `validate`, `plan`/`diff`, `apply`) before any AWS call, with
"template contains Rain directives" and the Atmos-native replacement for each directive. Detection parses the YAML, so
the word in a `Description:` or a comment does not count. `atmos validate stacks` and `--dry-run` never open the
template file, so they do not report it.

| Rain | Atmos-native replacement |
|---|---|
| `!Rain::Env NAME` | A CloudFormation parameter fed by `!env NAME` in `parameters:` (or `!env NAME` inside a template included with `\| eval`) |
| `!Rain::Constant`, `${Rain::NAME}` | A parameter fed from stack `vars:`, or `{{ .vars.name }}` in an inline template |
| `!Rain::Include file.yaml` | `!include file.yaml` inside a template included with `\| eval` (not the stack `import:` list, which merges manifests) |
| `!Rain::Embed file` | `!include file` inside a template included with `\| eval`; a non-YAML file loads as a string |
| `!Rain::S3`, `!Rain::S3Http` | `archive` and `publish` hook steps (1.4); the template reads bucket and key from `parameters:` |
| `!Rain::Module` | No equivalent: expand modules in a build step, or use AWS CDK and point `path` at the output |

The template checks above (inline body shape, a missing top-level `Resources` section, Rain directives) are covered as
render/validate behavior in 2.1.

See [Inline templates and templating](/stacks/components/aws-cloudformation#inline-templates-and-templating),
[Keep the template in a file](/stacks/components/aws-cloudformation#keep-the-template-in-a-file-and-still-use-yaml-functions),
[Included content is data](/functions/yaml/include#included-content-is-data) and
[Rain directives](/migration/rain#rain-directives).

### 1.4 Atmos Auth, lifecycle hooks and asset packaging

**Authentication.** CloudFormation components use the same Atmos Auth as other components: the component's `auth`
section (or the type-level `aws/cloudformation: auth:`), its default identity, or `--identity`/`ATMOS_IDENTITY`.
Delivery targets can declare their own `auth` (4.2). Account selection is in 1.1.

**CloudFormation hook events.** `before.` or `after.` + `aws/cloudformation.` + one of:

| Commands | Event suffix |
|---|---|
| `diff`, `plan` | `aws/cloudformation.diff` |
| `apply`, `deploy` | `aws/cloudformation.apply` |
| `delete` (and its CLI alias `destroy`) | `aws/cloudformation.delete` |
| `drift detect` | `aws/cloudformation.drift-detect` |
| `drift describe` | `aws/cloudformation.drift-describe` |
| `changeset create` | `aws/cloudformation.changeset-create` |
| `changeset execute` | `aws/cloudformation.changeset-execute` |

- The event aliases are only `plan` (-> `diff`) and `deploy` (-> `apply`). `destroy` is a CLI alias of `delete`, but
  `after.aws/cloudformation.destroy` is not a registered event.
- There are no `render`, `validate`, `fmt`, `changeset-list`, `stackset-*`, `logs`, `watch`, `tree` or `get-*`
  events. The command-name hyphen is part of the event: `drift-detect`, never `drift.detect`.
- With edition `2026-12` (any edition on or after 2026-10-19), an unregistered event is an error: `atmos validate
  stacks` fails with "unsupported hook event". Unknown events are not silently skipped.

**Matching is normalized.** Configured events are normalized before matching, so for `atmos aws cloudformation plan
app -s dev` a hook with `events: [before.aws/cloudformation.plan]` and a hook with `events:
[before.aws/cloudformation.diff]` both fire. A hook on `before.aws/cloudformation.deploy` (normalized to `apply`),
`after.aws/cloudformation.apply` or `before.aws/cloudformation.drift-detect` does not fire for `plan`.

**Where hooks come from.** Hooks for a CloudFormation component merge from three places: the stack's top-level
`hooks:`, the stack's type-level `aws/cloudformation: hooks:`, and the component's own `hooks:`. With `notify` at the
top level, `lint` at the type level and `package` on the component, `describe component --query '.hooks | keys'` shows
all three.

**Order of a template-consuming command.** Atmos authenticates, provisions the component `source`, runs the `before`
hooks, and only then reads the file template and stack policy. So a before hook (for example AWS CDK `npm run synth`)
can generate `cdk.out/App.template.json` that the same invocation submits, even when `cdk.out` did not exist before.
With `on_failure: fail`, a failed synthesis stops the operation before an old template is read or submitted; Atmos
never falls back to a previous template.

```yaml
components:
  aws/cloudformation:
    greeting:
      path: cdk.out/App.template.json
      stack_name: acme-greeting-dev
      hooks:
        synth:
          events:
            - before.aws/cloudformation.diff
            - before.aws/cloudformation.apply
            - before.aws/cloudformation.changeset-create
          kind: steps
          on_failure: fail
          with:
            - {name: synth, type: shell, command: npm run synth}
```

**Commands that fire no lifecycle events.** `render` and `validate` fire no CloudFormation lifecycle events, so a
synthesis hook bound to `before.aws/cloudformation.diff` and `.apply` does not run for them. The hook-generated `path:`
template must already exist (run the synthesis, or a real `plan`, first) or the command fails reading the file. A hook
listed for `before.aws/cloudformation.apply` runs only for `apply`/`deploy`, not before every command that reads the
template.

**Changeset events are separate.** A packaging or synthesis hook listed only for `before.aws/cloudformation.apply`
(and `.diff`) does not run around `changeset create` or `changeset execute`, so a named change set could reference an
artifact that was never uploaded. Add `before.aws/cloudformation.changeset-create` to the same hook, and
`before.aws/cloudformation.changeset-execute` too when the change set may be created by a different run and the archive
should be rebuilt on execute. `changeset create` does not fire the apply events, and `changeset execute` does not fire
`changeset-create`.

**Dry run skips hooks.** `--dry-run` returns before any hook runs, while a real `diff`/`plan` runs the before hooks -
so a real preview also builds and uploads the archive of a packaging hook. Skip hooks at run time with
`--skip-hooks` (all) or `--skip-hooks=name1,name2` (selected), or `ATMOS_SKIP_HOOKS`, on the verbs that fire events.

**Asset packaging pattern.** For Lambda code, a `kind: steps` hook on `before.aws/cloudformation.diff` and
`before.aws/cloudformation.apply` runs an `archive` step (`mtime: epoch` makes the zip byte-reproducible) and then a
`publish` step to an existing S3 bucket. The template declares `ArtifactBucket` and `ArtifactKey` parameters and uses
them for `Code.S3Bucket` and `Code.S3Key`:

```yaml
vars:
  release: "2026.12.1"
parameters:
  ArtifactBucket: acme-lambda-builds
  ArtifactKey: "fn/{{ .vars.release }}/handler.zip"    # new key per release
hooks:
  build-fn:
    events: [before.aws/cloudformation.diff, before.aws/cloudformation.apply]
    kind: steps
    on_failure: fail
    with:
      - {type: archive, source: src/, destination: handler.zip, mtime: epoch}
      - type: publish
        source: handler.zip
        destination: "fn/{{ .vars.release }}/handler.zip"
        target: {kind: aws/s3, bucket: acme-lambda-builds, region: us-east-1}
```

Use a new artifact key for each release: CloudFormation updates the Lambda function only when the `S3Key` value
changes, so re-uploading new code under the same key leaves the function untouched. `publish` skips unchanged
uploads and never rewrites template references; Atmos does not rewrite `Code` to the uploaded location. The S3
packaging target of the component (6.2) uploads only the template body, never the Lambda zip. Which identity the
`publish` step uses with a named target is under review: check the current docs.

See [Lifecycle hooks](/stacks/components/aws-cloudformation#lifecycle-hooks),
[Asset packaging hooks](/stacks/components/aws-cloudformation#asset-packaging-hooks),
[Supported lifecycle events](/stacks/hooks#supported-lifecycle-events),
[Event validation and editions](/stacks/hooks#event-validation-and-editions) and the
[CDK synthesis tutorial](/tutorials/deploy-cdk-with-hooks#attach-the-synthesis-hook-and-deploy).

## 2. The deploy lifecycle (25%)

The lifecycle verbs at a glance:

| Verb | Reads local template | Authenticates / calls AWS | Lifecycle event | Asks for confirmation |
|---|---|---|---|---|
| `render` | Yes | No (except source download or remote lookups) | None | No |
| `fmt` | Yes (file only) | No (except source download) | None | No |
| `validate` | Yes | Yes (`ValidateTemplate`) | None | No |
| `diff` / `plan` | Yes | Yes (temporary change set) | `diff` | No |
| `apply` | Yes | Yes | `apply` | On a TTY, unless `--auto-approve` |
| `deploy` | Yes | Yes | `apply` | No (`--auto-approve` defaults to `true`) |
| `delete` / `destroy` | No | Yes | `delete` | On a TTY, unless `--auto-approve` |
| `changeset create` | Yes | Yes | `changeset-create` | No |
| `changeset execute` | No (stored template) | Yes | `changeset-execute` | On a TTY, unless `--auto-approve` |

### 2.1 Render, validate and format templates before deployment

**`render` prints the template, offline.** `atmos aws cloudformation render <c> -s <stack>` writes only the template
body to stdout (notices, warnings and errors go to stderr), so the output can be piped or parsed. It does not wrap the
template in a JSON document. `render` (with `fmt`) is the only operation that skips component authentication, and it
never creates a CloudFormation client: it is the check to run on a laptop with no AWS credentials. It can still need
credentials indirectly, for an uncached `source:` download or for secret and output lookups (YAML functions) in the
stack configuration.

**`validate` is server-side and is not a linter.** `atmos aws cloudformation validate` authenticates and sends the
template to CloudFormation's `ValidateTemplate` API: a syntax check plus capability discovery (for example
`CAPABILITY_IAM`). It runs no `cfn-lint` or `cfn-guard`; declare those through the toolchain and run them from hooks or
workflow steps. `diff`/`plan` also authenticate and call AWS, and `get template` reads the deployed stack from the API,
not the local file.

**Local checks before any AWS call.** Template-reading commands (`render`, `validate`, `diff`, `apply`, ...) check the
component configuration first and fail before authentication. Examples: an inline template with no top-level
`Resources` section fails with "inline template is missing a top-level 'Resources' section" (not as a
`ValidateTemplate` API error), while `atmos validate stacks` still succeeds because the stack schema does not run
CloudFormation template checks. The same applies to a missing `stack_name`, invalid capabilities, parameter shapes,
`template: <file name>` and Rain directives (1.2, 1.3).

**Abstract components render only.** For a component with `metadata.type: abstract`, `render` is the only operation
Atmos allows: it prints the abstract base's template. `validate`, `diff`, `apply` and every other verb (including with
`--dry-run`) fail with "abstract component \"<name>\" cannot be provisioned" when the component is named on the command
line. (In an `--all` run, abstract components are simply not selected.)

**`fmt` formats file templates.** `fmt` is a native YAML round-trip: it re-emits the file with consistent 2-space
indentation and keeps comments, key order and short-form tags (`!Ref`, `!Sub`, `!GetAtt`) as written. It needs no
external binary (no `cfn-format`, no Rain) and does not call CloudFormation. It works only on `path:` templates: for a
single component with an inline `template:` it fails with "fmt only applies to file-based templates ('path:')".

- `fmt <c> -s <stack>` (no flag) rewrites the file in place and prints `<path>: formatted`.
- `fmt <c> -s <stack> --check` never writes. An unformatted template prints `<path>: not formatted` and the command
  exits non-zero ("aws/cloudformation template is not formatted"); a formatted one prints `<path>: already formatted`
  and exits 0. No diff is printed.
- `fmt --all -s <stack> --check` checks every selected template and prints a line for each, then fails once at the
  end with one error listing every unformatted template (it does not stop at the first one). Components that point at
  the same file are checked once per run (identified by the resolved file path), and components with an inline
  `template:` are skipped with a warning instead of failing the run.

**Templates over 51,200 bytes.** CloudFormation accepts at most 51,200 bytes in an inline `TemplateBody`; larger
templates (up to 1 MB) must be passed as a `TemplateURL` in S3. `validate`, like `diff`, `apply` and `changeset
create`, uploads an oversized template through a `kind: aws/s3` provision target (6.2) and sends `TemplateURL`. With no
`aws/s3` target, the command fails, and `validate --dry-run` already reports "Packaging is required ... but no kind:
aws/s3 provision target is declared". `render` prints a large template without any packaging, and `fmt` is not a
packaging operation.

**`--dry-run`: static configuration only.** `--dry-run` (or `ATMOS_DRY_RUN=true`) on any `atmos aws cloudformation`
verb validates static configuration: target names, kinds and auth settings, S3 bucket settings, packaging for an
oversized template, StackSet permission models, account IDs and regions. It does not evaluate Go templates or YAML
functions, authenticate, download sources, run hooks or call AWS; checks that need dynamic values are deferred. The
only output is one stderr line, for example "Dry run: render web in dev: configuration validated; no AWS calls made".
For `render` this means no template is printed at all.

See [atmos aws cloudformation render](/cli/commands/aws/cloudformation/render),
[validate](/cli/commands/aws/cloudformation/validate), [fmt](/cli/commands/aws/cloudformation/fmt),
[Execution controls](/cli/commands/aws/cloudformation#execution-controls) and
[Dry run](/stacks/components/aws-cloudformation#dry-run).

### 2.2 Preview changes with plan, diff and change sets

**`plan` is `diff`.** `atmos aws cloudformation plan` is an alias of `diff`. Both authenticate, create a temporary
change set, print the predicted resource changes on stdout, and always delete the change set afterwards - also an
empty one, and also when rendering the result fails. A cleanup failure is returned as an error, so a preview never
reports success while leaving a change set behind. A plan saves nothing for a later `apply`, and `diff` keeps nothing
for `changeset execute`.

**Previewing a never-deployed component.** CloudFormation registers an empty stack in `REVIEW_IN_PROGRESS` when a
change set targets a stack that does not exist. `diff`/`plan` removes that placeholder after the preview, but only if
this invocation created it and it is still in `REVIEW_IN_PROGRESS`. A stack that already existed (including one left
by an earlier `changeset create`) is never deleted by a preview.

**`UsePreviousValue` and first deployments.** When the change set would be a CREATE (the stack does not exist, or only
a `REVIEW_IN_PROGRESS` placeholder exists), Atmos rejects `UsePreviousValue: true` before calling CreateChangeSet - for
`plan`/`diff`, `apply` and `changeset create` alike - with "UsePreviousValue is set for parameter(s) ..., but the stack
does not exist yet" and the hint to supply a `ParameterValue` for the first deployment and switch to
`UsePreviousValue` on later updates.

**Named change sets** separate review from execution:

```shell
atmos aws cloudformation changeset create network -s acme-prod      # prints the changes and the change set name
atmos aws cloudformation changeset list network -s acme-prod        # name, status, description per change set
atmos aws cloudformation changeset execute network -s acme-prod --changeset-name <name>
atmos aws cloudformation changeset delete network -s acme-prod --changeset-name <name>
```

Atmos generates the change set name; `changeset create` prints it on stdout as `changeset: <name>` together with the
predicted changes (the same summary `diff` renders). The name is what `execute` and `delete` take with
`--changeset-name`.

**What `changeset create` keeps:**

- A successful change set is kept, and so is the `REVIEW_IN_PROGRESS` stack of a never-deployed component, because
  `changeset execute` needs it. Nothing executes it automatically.
- A change set that fails to compute is deleted, together with the placeholder stack this invocation registered.
- When the stack already matches the desired state, CloudFormation leaves a `FAILED` change set ("didn't contain
  changes"); Atmos deletes it, prints "No changes; changeset not kept", and exits 0.

**`changeset execute`:**

- Executes the template stored in the reviewed change set. It does not read or re-render the component's template
  file, and it does not compare the file with the change set: editing `template.yaml` after `changeset create` changes
  nothing; create a new change set to pick up the edit. It does load a configured `stack_policy` and installs it
  (before an update of an existing stack, or after a successful create).
- Streams stack events until the operation finishes and exits non-zero if the stack ends in a failed status, for
  example `UPDATE_ROLLBACK_COMPLETE`, even though the rollback itself completed. It never deletes the stack.
- After a successful named CREATE or UPDATE, enables the component's `termination_protection: true` exactly like
  `apply`. If enabling protection fails, the command fails even though the deployment completed.

**`changeset list`** lists the change sets of one component's stack (its `stack_name`), one line each with name,
status and description, or a single "<stack>: no changesets" line when there are none. Temporary `plan` change sets
never appear, because `diff`/`plan` delete them.

**`changeset delete`:**

- A name that does not exist on the stack fails with "aws/cloudformation changeset not found" and a hint to run
  `changeset list`. Atmos looks the change set up first, because the DeleteChangeSet API would succeed for a missing
  name. A missing name is an error, not a no-op: it never falls back to another change set, and it never prints `deleted` with exit 0.
- Deleting the last unexecuted CREATE change set leaves the stack's `REVIEW_IN_PROGRESS` placeholder in place; it
  still counts against the stack quota. To abandon a never-deployed stack, run `atmos aws cloudformation delete <c> -s
  <stack>` explicitly (it asks for confirmation and waits). Automatic placeholder cleanup applies only to placeholders
  created by the current `plan`/`diff`.

**Confirmation in CI.** `changeset execute` and `changeset delete` prompt on a TTY and need `--auto-approve` without
one. `changeset create` (it changes no stack), `changeset list` (read-only) and `plan`/`diff` never ask and have no
`--auto-approve` flag.

See [diff](/cli/commands/aws/cloudformation/diff), [plan](/cli/commands/aws/cloudformation/plan),
[changeset create](/cli/commands/aws/cloudformation/changeset/create),
[changeset execute](/cli/commands/aws/cloudformation/changeset/execute),
[changeset list](/cli/commands/aws/cloudformation/changeset/list) and
[changeset delete](/cli/commands/aws/cloudformation/changeset/delete).

### 2.3 Apply, deploy and delete CloudFormation stacks

**How `apply` runs (direct deployment).**

1. Creates a change set and prints the proposed changes on stderr.
2. Asks for confirmation, unless `--auto-approve` is set.
3. Installs the configured stack policy before an update.
4. Executes the change set and streams stack events until completion.
5. Applies post-deployment settings (termination protection; a new stack's policy) and shows the stack outputs.

**Stack policy timing.** CreateChangeSet and ExecuteChangeSet take no stack policy, so Atmos calls SetStackPolicy
itself. On an existing stack it installs the policy before executing the change set, so the policy already governs
that update. For a new stack it installs the policy after the create succeeds, because there is no stack to attach it
to before.

**Non-interactive runs.** When stdin is not a terminal, `apply` without `--auto-approve` fails before it creates a
change set or uploads anything: "operation requires confirmation; pass --auto-approve in a non-interactive session".
Nothing is created in AWS. The check looks at stdin itself, so forcing TTY output does not satisfy it, and `CI=true`
does not auto-approve.

**Declining the prompt.** Atmos deletes the preview change set and, if this invocation registered an empty
`REVIEW_IN_PROGRESS` stack for a never-deployed component, removes that placeholder while it is still in that state.
The command returns a user-aborted error saying no changes were made. Existing stacks are preserved, and the change set
is not kept for a later `changeset execute`.

**No changes.** When there is nothing to change, `apply` prints "No changes", deletes the empty change set, and still
runs the follow-up steps: it installs the configured stack policy, enables configured termination protection, shows
the stack outputs, and exits 0. A newly added `termination_protection: true` therefore takes effect on the next apply
even with no template change.

**`ROLLBACK_COMPLETE`.** A stack whose first create failed sits in `ROLLBACK_COMPLETE` and cannot be updated: `apply`,
`diff` and `changeset create` fail with a hint to delete it. Atmos never deletes it automatically, and
`--auto-approve` does not change that. Recovery: `atmos aws cloudformation delete <c> -s <stack>`, then `apply`.

**`deploy` and `destroy` are aliases.**

- `deploy` is `apply` with `--auto-approve` defaulting to `true`. It uses the same change set flow (it does not update
  the stack directly), and `deploy --auto-approve=false` asks after showing the changes, like `apply`. Both fire the
  `apply` events.
- `destroy` is the same command as `delete` (its `--help` is the delete help), so it also prompts on a TTY unless
  `--auto-approve` is passed.

**Termination protection.**

- `apply` and `changeset execute` only ever enable it; setting `termination_protection: false` and re-applying does not
  turn protection off.
- `delete` refuses a protected stack with "termination protection enabled" and a hint to pass
  `--disable-termination-protection`. It treats the stack as protected when the component's `termination_protection`
  is `true` or the live stack still has protection on, so after changing the config to `false` the delete is still
  refused until the flag is passed. `--auto-approve` skips only the prompt; it never bypasses protection.

**`delete` behavior.**

- A stack that does not exist is not an error: `<stack> does not exist; nothing to delete`, exit 0, with or without a
  terminal, and also with `--retain-resources` or `--disable-termination-protection`.
- `--retain-resources=<LogicalId,...>` is valid only for a stack in `DELETE_FAILED`: Atmos checks the live status first
  and refuses the flag for any other status before anything is deleted. When a delete ends in `DELETE_FAILED`, the
  error hint lists the logical IDs CloudFormation could not delete and shows the retry `delete <c> -s <stack>
  --retain-resources=<ids>`. (AWS: `RetainResources` applies only to stacks in `DELETE_FAILED`; retained resources are
  left in place.)
- `delete` acts on the deployed stack by name and never reads the template file (like `output`, `changeset
  execute/list/delete`, `drift`, `get`, `tree`, `logs` and `watch`). A component whose `template.yaml` has been
  removed can still be deleted, as long as its stack configuration (`stack_name` and a `path:` or `template:` entry) is
  still valid. `delete` is not a packaging operation.

**Locked components.** With `metadata.locked: true`, Atmos refuses `apply`, `deploy` and `delete` for the component,
even with `--dry-run` ("component \"<name>\" is locked"). `plan`/`diff`, `validate` and `render` still succeed:
previewing does not deploy.

**Other delivery targets.** `apply --target <name>` can deliver to a publish-only `kind: aws/s3` or `kind: git` target
instead of deploying a stack (4.2); target selection order is `--target`, then `provision.default`, then the implicit
direct target.

See [apply](/cli/commands/aws/cloudformation/apply), [deploy](/cli/commands/aws/cloudformation/deploy),
[delete](/cli/commands/aws/cloudformation/delete) and
[atmos aws cloudformation](/cli/commands/aws/cloudformation).

### 2.4 Select components and run the lifecycle across many stacks, in CI and with retries

**Selection flags.** Component verbs accept `--all`, `--affected` (with Git flags such as `--base origin/main`),
`--tags` and `--labels`. Selection is limited to CloudFormation components.

- `--all` and `--affected` are mutually exclusive.
- A component argument cannot be combined with any selection flag ("component argument cannot be used with --all,
  --affected, --tags, or --labels"), so `--tags` cannot narrow a single named component.
- `--tags` alone (no `--all`) is already a bulk selection: without `-s` it selects matching components in every stack.
- `--tags` matches any listed tag; `--labels` must match every `key=value` pair; combining both requires a component to
  match both (an AND, not a union).
- The selectors read Atmos `metadata.tags` and `metadata.labels` from the stack manifests only - never the
  component's CloudFormation `tags:` map, and never the live stack's tags in AWS.
- `--affected` always adds the dependencies of affected components. `--include-dependents` works only together with
  `--affected`: `--all --include-dependents` (or with only `--tags`/`--labels`) is rejected before anything runs with
  "--include-dependents requires --affected".

**Ordering and failure.** A bulk run processes the selected components in dependency order (`dependencies.components`,
the deprecated `settings.depends_on` is still honored), prerequisites first, for apply, deploy, diff, validate and render;
`delete --all` runs in reverse order, consumers first. With `alpha` depending on `zeta`, `apply --all`
runs `zeta` then `alpha` and `delete --all` runs `alpha` then `zeta` (not alphabetical). The run is sequential and
fail-fast: when one component fails, it stops with "component execution failed: component=<c> stack=<s>" and the rest
are not processed. The `aws cloudformation` verbs have no `--max-concurrency`, `--failure-mode` or `--log-order`.

```yaml
components:
  aws/cloudformation:
    app:
      dependencies:
        components:
          - name: network          # deployed first by apply --all, deleted last by delete --all
```

**Cross-kind dependencies.** `atmos aws cloudformation apply --all/--affected` selects only CloudFormation components.
A `kind: terraform` prerequisite in `dependencies.components` is neither deployed nor ordered by it (the cross-kind
edge is skipped; the command does not fail). Deploy it first with `atmos terraform apply` or a separate workflow step,
or use `atmos stack deploy`, which orders components across kinds.

**`atmos stack` commands with CloudFormation.**

- `atmos stack deploy` runs each CloudFormation component as `atmos aws cloudformation deploy --stack=<s> <c>` in its
  own Atmos process. `deploy` defaults `--auto-approve` to true, so these components deploy without a prompt; `stack
  deploy --auto-approve` adds nothing for them. For concurrency or `keep-going`, use the `atmos stack` commands
  (`--max-concurrency`, `--failure-mode`).
- `atmos stack destroy` runs CloudFormation components through `atmos aws cloudformation destroy` (the delete alias),
  which prompts; `stack destroy --auto-approve` appends `--auto-approve` to it. With `--max-concurrency` above 1 and no
  `--auto-approve`, a plan containing such a prompting component is rejected before anything runs (concurrent workers
  have no stdin); `--dry-run` is exempt.
- `atmos stack plan` runs `atmos aws cloudformation plan`, so it authenticates and creates (then removes) change sets.
  It never applies anything and leaves no approval artifact for a later `stack deploy`. `atmos stack plan --dry-run`
  only lists the selected commands, dependencies and hook declarations, without running any plan.

**CI summaries.** With CI integration on (`--ci`, or the `CI`/`ATMOS_CI` variables, plus `ci.enabled: true`),
CloudFormation writes job summaries for `diff`/`plan`, `apply`/`deploy`, `delete`, `drift detect` and `drift describe`
only. `render`, `validate`, `fmt`, `changeset create` and `changeset execute` write none, and a `--dry-run` run writes
none. CloudFormation also publishes CI output variables, but no PR comments, commit statuses or stored artifacts.

**Retries** for CloudFormation use retry policies, not the component `retry` block; see 5.3.

See [Bulk selection](/cli/commands/aws/cloudformation#bulk-selection),
[CI summaries](/cli/commands/aws/cloudformation#ci-summaries),
[atmos stack deploy](/cli/commands/stack/stack-deploy), [atmos stack plan](/cli/commands/stack/stack-plan),
[atmos stack destroy](/cli/commands/stack/stack-destroy) and
[component dependencies](/stacks/dependencies/components).

## 3. Outputs and data sharing (15%)

### 3.1 Read stack outputs with `atmos aws cloudformation output`

```shell
atmos aws cloudformation output network -s acme-dev                 # KEY/VALUE table
atmos aws cloudformation output network VpcId -s acme-dev           # bare value
VPC_ID=$(atmos aws cloudformation output network VpcId -s acme-dev)
atmos aws cloudformation output network -s acme-dev --format=json
```

`outputs` is an alias of `output`. Formats: `table` (default), `json`, `yaml`, `hcl`, `env`, `dotenv`, `bash`, `csv`,
`tsv`, `github`.

**One key.** The Output key is the optional second positional argument (there is no `--key` flag). With the default
`table` format, the value is printed bare, on one line, on stdout, so command substitution captures exactly the value.
With a key, `--format=json` JSON-encodes the value (a string prints quoted), `--format=yaml` YAML-encodes it, and the
env-style formats print one `KEY=value`-style entry. A key the deployed stack does not have is an error that names the
key and lists the keys the stack does have; keys are case-sensitive (`VPCId` fails when the template declares
`VpcId`).

**Bulk runs.** The key argument cannot be combined with `--all`, `--affected`, `--tags` or `--labels`: with a selection
flag, `output` accepts no positional argument at all and fails during argument validation, before any AWS call. In a
bulk run:

- `--format=json` (and `yaml`) prints ONE document keyed first by Atmos stack, then by component
  (`{"acme-dev": {"network": {"VpcId": "..."}, "dns": {...}}}`), and only after every selected component succeeded:
  if any component fails, nothing is printed for json/yaml. Pick a key from that document to read one key from many
  components.
- `table` prints a `<component> in stack <stack>:` heading above each component's table.
- The env-style formats stream each component's outputs one after another, with no stack/component keys.

**No Outputs.** A deployed stack that declares no `Outputs` prints `Stack <name> has no outputs` (a UI message on
stderr) instead of an empty table and exits 0; `--format=json` and the other structured formats still print an empty
document (`{}` for JSON) on stdout, so pipelines get parseable output.

**Stack state.** `output` refuses a stack that is not deployed, for example `REVIEW_IN_PROGRESS` (the stub left when a
`diff`/`plan` preview ran for a never-applied component), `ROLLBACK_COMPLETE` (a create that failed and rolled back)
and `CREATE_FAILED`. A stack in `UPDATE_ROLLBACK_COMPLETE` (an update failed and the previous version was restored),
`UPDATE_COMPLETE_CLEANUP_IN_PROGRESS` or `UPDATE_COMPLETE` is deployed, and its outputs are read normally. For the full
list of refused statuses, check the current docs.

**Masking.** With masking enabled (the default), `output` prints `<MASKED>` for every Output whose definition in the
DEPLOYED template references a `NoEcho` parameter - directly, through intrinsic functions such as `!Sub`, or indirectly
through a resource or condition that depends on it (an Output key the deployed template does not declare is masked
conservatively). Consequences:

- Presenting outputs needs both `cloudformation:DescribeStacks` and `cloudformation:GetTemplate`. A role with only
  DescribeStacks gets "cannot safely display outputs: reading deployed NoEcho metadata requires
  cloudformation:GetTemplate" before any value prints; Atmos never falls back to printing unmasked values.
- No local template or source download is needed, and editing local parameters or the local template (for example
  removing `NoEcho`) does not unmask a value.
- Masking is not based on key names such as `Password`.
- `--mask=false` disables presentation masking and skips the GetTemplate read.

**`--uppercase`** uppercases Output keys (not values). Because keys are case-sensitive, a stack whose Outputs include
two keys that differ only in case (`VpcId` and `VPCId`) makes `--uppercase` fail with an error naming both, instead of
silently keeping one value. In a bulk json/yaml run, only each component's Output keys are uppercased, not the stack
and component names used as document keys.

See [atmos aws cloudformation output](/cli/commands/aws/cloudformation/output),
[Stack state](/cli/commands/aws/cloudformation/output#stack-state) and
[Masking](/cli/commands/aws/cloudformation/output#masking).

### 3.2 Share outputs with `!aws.cloudformation.output` and templates

**Forms.** Two or three arguments:

```yaml
vars:
  vpc_id: !aws.cloudformation.output network VpcId                    # current stack
  log_bucket: !aws.cloudformation.output logging acme-audit BucketName # another Atmos stack
  vpc_id2: !aws.cloudformation.output network {{ .stack }} VpcId      # current stack, explicit
```

- The middle argument of the three-argument form is the ATMOS stack name (`acme-dev`, or `{{ .stack }}`), not the
  CloudFormation stack name. Atmos describes the producer component in that Atmos stack and reads the CloudFormation
  stack named by the producer's own `stack_name`.
- Go templates in the arguments are rendered before the function runs: in stack `acme-dev`,
  `!aws.cloudformation.output network {{ .stack }} VpcId` becomes `!aws.cloudformation.output network acme-dev VpcId`.
- The key is a direct lookup of a key declared under `Outputs`: no YQ expressions (`.Outputs.VpcId` is looked up
  literally and fails as a missing key). One argument (`network.VpcId`) is a parse error. Order matters:
  `!aws.cloudformation.output network VpcId acme-dev` is read as component `network`, stack `VpcId`, key `acme-dev`.

**Values are strings.** The value is the Output exactly as `DescribeStacks` reports it, which is always a string
(`OutputValue` is a string in the API). A list exported with `!Join [",", ...]` arrives as one string such as
`subnet-a1,subnet-b2`. Atmos does not split, JSON-decode or type-convert it. The same is true for
`atmos.Component(...).outputs.<Key>` with a CloudFormation producer.

**No caching for the function.** Every evaluation of `!aws.cloudformation.output` calls `DescribeStacks` again: one API
call per use, always the value deployed at that moment. `atmos.Component` resolves `.outputs` through the same lookup
but caches the component's sections, including `.outputs`, for the duration of one Atmos command (not across commands):
use it when several values come from the same producer and you want a single API call.

**`atmos.Component` fetches CloudFormation Outputs eagerly.** For an `aws/cloudformation` producer, `atmos.Component`
calls DescribeStacks whenever it resolves the component, even when the template only reads `.vars` or `.settings`. So
`{{ (atmos.Component "network" .stack).vars.cidr }}` against a never-deployed producer, or without credentials, fails
instead of returning the var. Use imports and inheritance for configuration values; keep `atmos.Component` for when you
also need `.outputs`.

**Producer identity.** Output references authenticate as the PRODUCER: both `!aws.cloudformation.output` and
`atmos.Component(...).outputs` use the identity declared by the producer's default direct target (`kind:
aws/cloudformation`, its `auth.identity` or a `default: true` entry in its `auth.identities`). That declared identity
takes precedence over the consumer's `--identity` or `ATMOS_IDENTITY` (the opposite of the rule for direct commands,
4.2). When that target declares no auth, the lookup uses the caller's credentials. A target-authentication failure does
not fall back to the caller's credentials, so a same-named stack in another account never answers. A producer's
`kind: aws/s3` target identity plays no part.

**Producer region.** The lookup reads the producer's deployed stack in the producer's resolved `region`, not the
consumer's: a consumer in us-west-2 can read a producer deployed in us-east-1 with no extra setting (there is no region
argument). When the producer resolves no region, the active identity's region and the SDK chain decide.

**Ordering a bulk run.** An output reference does not create a dependency edge: `apply --all` builds its graph only from
declared dependencies (`dependencies.components`, or the deprecated `settings.depends_on`), and resolves each component's YAML
functions only when that component's node runs, after its dependencies completed (not up front). To deploy the
producer `network` before a consumer that reads `!aws.cloudformation.output network VpcId`, declare `network` in the
consumer's `dependencies.components`.

**Masking does not apply to references.** `!aws.cloudformation.output` returns the real value to the consuming
component even when the producer's Output references a `NoEcho` parameter; presentation masking is applied only by the
`output` command. A command that describes the consumer (for example `atmos describe component`) can therefore show
that sensitive value: keep secrets out of CloudFormation Outputs. The function needs only `DescribeStacks` (not
`GetTemplate`), and it always calls AWS live; it never reads Outputs recorded in an earlier `apply` summary.

**Producer requirements.** The producer must have a resolved `stack_name`, its stack must be deployed, and the key must
exist (an empty value is valid; a missing key is an error listing the available keys). The same not-deployed statuses
as for the `output` command (3.1) cannot supply outputs.

See [!aws.cloudformation.output](/functions/yaml/aws.cloudformation.output),
[atmos.Component with aws/cloudformation](/functions/template/atmos.Component#using-atmoscomponent-with-awscloudformation-components)
and [Output references](/stacks/components/aws-cloudformation#output-references).

### 3.3 Inspect deployed stacks with `list` and `tree`

**`list` lists AWS stacks, annotated.** `atmos aws cloudformation list` lists every stack in one AWS account and region
(`ListStacks`), whatever created it. Each row shows `managed` or `unmanaged`, the status and the stack name:

```text
MANAGED   STATUS            STACK NAME
managed   CREATE_COMPLETE   acme-dev-network
unmanaged UPDATE_COMPLETE   hand-made-stack
```

- `managed` only means the stack's name equals the `stack_name` configured for an `aws/cloudformation` component (in
  the `--stack` Atmos stack, or in any Atmos stack when `--stack` is omitted). Go templates in `stack_name` are
  rendered; YAML functions are not. Atmos does not check tags or provenance: a hand-created stack whose name happens to
  match is `managed`, and a stack Atmos deployed whose component was later removed is `unmanaged`.
- `--stack` only chooses which Atmos stack's components decide the annotation. It never filters which AWS stacks are
  returned. An unknown Atmos stack is an error.
- `list` takes no component argument and supports none of `--all`, `--affected`, `--tags` or `--labels`.
- Without `--status`, every status except `DELETE_COMPLETE` is listed (in-progress and failed stacks included). An
  explicit `--status` REPLACES that default: `--status DELETE_COMPLETE` shows deleted stacks, and `--status
  CREATE_COMPLETE,UPDATE_COMPLETE` shows only those two. Values are matched case-insensitively (`create_complete`
  works) and validated locally first: an unknown value such as `CREATED` fails before authentication and before any
  AWS call, naming it and listing every valid status.
- Access is resolved without a component: with no `--identity`, `list` uses the single `default: true` identity
  declared in the auth configuration or stack manifests (as component verbs do); `--identity` with no value selects
  interactively. The region is `--region`, else the active identity's region, else the SDK chain (no us-east-1
  default). `--region` selects the AWS region queried, not the Atmos stacks. If no identity resolves and the SDK finds
  no credentials, the error suggests passing `--identity`.

**`atmos list components` is different.** `atmos list components` (like `atmos describe component`) shows the
CloudFormation components configured in the stack manifests, with type `aws/cloudformation`, without any AWS call and
without deployment status. A configured component that was never deployed appears there but has no row in `atmos aws
cloudformation list`, which shows only stacks that exist in AWS. `managed`/`unmanaged` is an annotation of `aws
cloudformation list` only.

**`tree` walks nested stacks.** `atmos aws cloudformation tree <c> -s <stack>` walks the deployed stack's resources and
recurses into every `AWS::CloudFormation::Stack` resource, up to 10 levels deep. The root line is the stack name; each
nested stack prints as its logical resource ID in the parent followed by the nested stack's name in parentheses, for
example `SubnetsStack (acme-dev-network-SubnetsStack-1A2B3C4D)`. Stack ARNs are not shown, and a nested stack still in
`CREATE_IN_PROGRESS` (no physical ID yet) is omitted. It is a tree of CloudFormation nested stacks of one deployed
stack, not a dependency tree of Atmos components.

**`tree` selection.** `tree --all -s dev` renders the tree of every CloudFormation component in `dev` in dependency
order; `tree` accepts `--all`, `--affected`, `--tags` and `--labels`, and `--stack` then becomes an optional filter.
Without a component and without selection flags, `tree` fails: it never renders every stack in the account. `tree`
fires no lifecycle events (there is no `aws/cloudformation.tree` event) and has no `--skip-hooks` flag.

See [atmos aws cloudformation list](/cli/commands/aws/cloudformation/list),
[tree](/cli/commands/aws/cloudformation/tree) and [atmos list components](/cli/commands/list/components).

## 4. StackSets and multi-account (15%)

### 4.1 Manage StackSets and their instances with the stackset commands

```shell
atmos aws cloudformation stackset create guardrails -s acme-org     # StackSet (+ instances)
atmos aws cloudformation stackset update guardrails -s acme-org     # template/params to existing instances
atmos aws cloudformation stackset instances guardrails -s acme-org  # account, region, status, stack ID
atmos aws cloudformation stackset delete guardrails -s acme-org     # instances first, then the StackSet
```

**Naming and fields.** A StackSet is named by the component's `stack_name` (not by the Atmos component name).
`stackset create` and `stackset update` send it the component's template, `parameters`, `capabilities` and `tags`, plus
the StackSet target's `permission_model`, `administration_role_arn` and `execution_role_name`. The single-stack
settings `stack_policy`, `termination_protection`, `role_arn`, `notification_arns` and `disable_rollback` are not part
of those requests, so the stackset commands do not apply them to the StackSet or its instances. The administration
role is the target's `administration_role_arn`, never the component's `role_arn`.

**`stackset create`.** Always creates the StackSet; creates stack instances only when the resolved `kind: aws/stackset`
target lists BOTH `accounts` and `regions`. With only one of them, it stops after creating an empty StackSet (not a
validation error). CreateStackInstances creates one instance per listed account in each listed region, so 2 accounts x
1 region = 2 instances. Atmos has no separate command to add instances later (use the AWS CreateStackInstances
API/console), and Atmos does not drive SERVICE_MANAGED auto-deployment to an organization.

**`stackset update`.** Sends the current template, parameters and capabilities to the existing StackSet
(UpdateStackSet) and waits until the update has reached the EXISTING instances. It does not change instance
membership: adding a third account to `accounts` after the StackSet was created creates no instance for it, and an
account removed from the list keeps its instance.

**`stackset delete`.** Removes EVERY stack instance together with its stack and resources (DeleteStackInstances with
RetainStacks=false, one request per region, waiting for each), and only then deletes the StackSet. There is no option
to keep the instance stacks (`--retain-resources` exists only on the top-level `delete`). Deleting a StackSet that does
not exist prints `<name> does not exist; nothing to delete` and exits 0, so a teardown pipeline can re-run safely.
Before deleting, Atmos describes the EXISTING StackSet to learn its permission model (no target is consulted): a
SERVICE_MANAGED StackSet that still has instances is rejected before anything is deleted (remove its instances with
AWS CloudFormation first), while an empty service-managed StackSet can still be deleted by Atmos.

**`stackset instances`.** Read-only (ListStackInstances): one line per instance with account, region, status and stack
ID, or a single line saying there are none.

**Target resolution.** Only `stackset create` and `stackset update` resolve a `kind: aws/stackset` provision target
(they need its accounts, regions, permission model and roles) and accept `--target`. A StackSet target is never
implicit by default:

- Exactly one `kind: aws/stackset` target: used automatically, no `--target` needed.
- Two or more: create/update fail ("Multiple kind: aws/stackset provision targets are declared; selection is
  ambiguous") until `--target <name>` is given. Atmos never picks one alphabetically, and `provision.default` does not
  select a StackSet target.
- None: create/update fail with a hint to add one.
- `--target` naming a non-StackSet target fails ("is not a kind: aws/stackset provision target").

`stackset delete` and `stackset instances` act directly on the StackSet named by `stack_name`: no `--target` flag, no
StackSet target needed. (`backend create` resolves a `kind: aws/s3` target, never a StackSet target.)

**Permission model.** `permission_model` defaults to `SELF_MANAGED`. Any value other than exactly `SELF_MANAGED` or
`SERVICE_MANAGED` (lowercase `self_managed` included) is rejected locally, before any AWS call, with the valid list.
Atmos supports instance targeting only for SELF_MANAGED: a `SERVICE_MANAGED` target that lists both `accounts` and
`regions` makes `stackset create` fail before ANY AWS resource is created (no empty StackSet is left behind); Atmos
does not map accounts to organizational units. A SERVICE_MANAGED target without both fields can still create an empty
StackSet. The check belongs to create's instance step, so `stackset update` with the same target is not rejected by
it.

**Waiting.** `stackset create` (when it creates instances), `stackset update` and `stackset delete` start asynchronous
StackSet operations, and Atmos waits: it polls each operation every 3 seconds until it reaches `SUCCEEDED`, `FAILED` or
`STOPPED`. `FAILED` or `STOPPED` makes the command fail ("stackset operation <id> ended in status ..."); a pipeline
does not need to poll for completion itself.

**No lifecycle events.** There is no `aws/cloudformation.stackset-*` hook event: with edition 2026-12, `validate
stacks` rejects a hook that declares `after.aws/cloudformation.stackset-create` as an unsupported hook event. A hook
bound to `before.aws/cloudformation.apply` does not fire for the stackset verbs, and they do not offer `--skip-hooks`.

**Confirmation.** `stackset create`, `stackset update` and `stackset delete` ask for confirmation in a terminal unless
`--auto-approve` is passed; in a non-interactive run without it they fail with a confirmation-required error BEFORE
authenticating or calling AWS. Their `--auto-approve` defaults to false (only `deploy` defaults it to true).
`stackset instances` is read-only, never asks, and has no `--auto-approve` flag.

See [atmos aws cloudformation stackset](/cli/commands/aws/cloudformation/stackset),
[Target resolution](/cli/commands/aws/cloudformation/stackset#target-resolution),
[stackset create](/cli/commands/aws/cloudformation/stackset/create),
[stackset update](/cli/commands/aws/cloudformation/stackset/update),
[stackset delete](/cli/commands/aws/cloudformation/stackset/delete) and
[stackset instances](/cli/commands/aws/cloudformation/stackset/instances).

### 4.2 Roll out with StackSet delivery targets and target authentication

**Delivery targets.** `provision.targets` declares where Atmos sends a template:

| Kind | Purpose | Accepted by `apply --target` |
|---|---|---|
| `aws/cloudformation` | Deploy a stack (direct); accepts only `kind`, `auth`, `packaging` | Yes (deploys through a change set) |
| `aws/s3` | Upload the template without deploying; also the packaging bucket for large templates | Yes (publish-only, no stack change) |
| `git` | Commit the template to a repository in `git.repositories` for another pipeline | Yes (publish-only, no stack change) |
| `aws/stackset` | Multi-account/multi-region StackSet | No: "apply cannot deliver to a kind: aws/stackset provision target"; use `stackset create/update` |

**Selection for apply/deploy.** `--target <name>` wins for one invocation; otherwise `provision.default`; with neither,
Atmos deploys directly to CloudFormation through the implicit `default` target (`kind: aws/cloudformation`). A single
declared `aws/s3` target does not become the delivery target: it is only the packaging bucket unless selected. Naming a
direct target `default` replaces the implicit target and still deploys the stack. Publish-only targets do not create or
change a stack, so they do not show the stack-change prompt: an S3 target reports the S3 URI and the HTTPS URL; a Git
target reports the delivered file and destination.

**StackSet target fields.**

```yaml
provision:
  targets:
    org-wide:
      kind: aws/stackset
      accounts: ["111111111111", "222222222222"]   # quoted 12-digit strings
      regions: [us-east-1, us-west-2]
      permission_model: SELF_MANAGED               # the default
      administration_role_arn: arn:aws:iam::111111111111:role/AcmeStackSetAdmin
      execution_role_name: AcmeStackSetExecution
```

- `accounts` must be a list of QUOTED 12-digit strings. An unquoted YAML number, a mixed-type list or a malformed
  region name is rejected before creating or updating a StackSet (Atmos refuses to drop values silently and create an
  empty StackSet; no entry is skipped or converted), and a static dry run performs the same check.
- The target has no `region` key. The CloudFormation client, and therefore the StackSet itself (the administration
  side), uses the COMPONENT's resolved `region` (component `region`, then identity region, then SDK chain); `regions`
  only says where instances go. One StackSet is created, not one per region.
- Targets merge like any stack section: when a stack overrides only `provision.targets.org-wide.regions:
  [eu-west-1]`, the merged target keeps `accounts` and `permission_model` (maps deep-merge) while the regions list is
  REPLACED (not appended), so `stackset create` targets 2 accounts x 1 region = 2 instances.

**Target authentication.** A target's `auth` block selects the identity for that destination:

| Operation | Identity used |
|---|---|
| Source download (including for `render` and `fmt`) | The component's resolved identity |
| S3 upload of an oversized template, automatic bucket creation, `backend` commands | The `kind: aws/s3` target's identity |
| Direct stack operations (plan, apply, delete, change sets, output, drift, logs, watch, get) | The selected or default `aws/cloudformation` target's identity |
| Cross-component output reference | The producer's default direct target's declared identity (3.2) |
| `stackset create`, `stackset update` | The selected StackSet target's identity |
| `stackset delete`, `stackset instances` | The component/CLI identity: pass `--identity=<admin>` for another account |

- An explicit `--identity=<name>` or `ATMOS_IDENTITY` overrides the identity a target's `auth` declares, for direct
  stack operations, S3 uploads and StackSet create/update alike; the declared identity is the default only when no
  identity is requested explicitly. Resolution never modifies the target. (Output references are the exception: there
  the producer's declared identity wins, 3.2.)
- If the identity a target selects cannot authenticate (expired session, unknown identity), the command stops with a
  target-auth error. Atmos does NOT retry with the component's own credentials or the SDK chain. Target authentication
  is kept separate from component hooks and secret lookups: hooks do not run as the target identity.
- `--identity=false` (or `ATMOS_IDENTITY=false`) disables Atmos authentication for delivery targets too: the AWS SDK
  default credential chain is used even when a target declares an identity, and Atmos warns once per target that
  declares one (not once per API call). The command does not fail because of the declared identity.

**Static validation of targets (before any AWS call, also in `--dry-run`).**

- A target's `auth` accepts only `identity`, `identities`, `providers`, `integrations`, `console`, `logs`, `keyring`
  and `realm`. A misspelling such as `identitty`, or the component-only `require_identity`, is an error (an ignored key
  would silently run the target as the component's identity).
- With `auth.identities`, something must select one: `auth.identity: <name>`, exactly one entry with `default: true`,
  or `--identity=<name>`. Declaring identities with no default and no `auth.identity` fails (the first one is not used
  silently), and marking TWO identities `default: true` in a target is an error even in a terminal (component-level
  duplicate defaults would prompt instead).
- A `kind: aws/cloudformation` (direct) target accepts only `kind`, `auth` and `packaging`. `region` (or any other
  key) on it is rejected ("A direct-deploy target has no region"): set the stack region with the component's `region`.
  Only `kind: aws/s3` targets take a `region`.

See [Delivery targets](/stacks/components/aws-cloudformation#delivery-targets),
[StackSet targets](/stacks/components/aws-cloudformation#stackset-targets),
[Target authentication](/stacks/components/aws-cloudformation#target-authentication),
[Identity by operation](/stacks/components/aws-cloudformation#identity-by-operation) and
[Stack auth](/stacks/auth).

## 5. Operations (15%)

### 5.1 Detect and describe drift

```shell
atmos aws cloudformation drift detect network -s acme-prod --fail-on-drift   # start a detection, fail on drift
atmos aws cloudformation drift describe network -s acme-prod                 # per-resource results of the last one
```

**`drift detect`** starts `DetectStackDrift`, polls every 3 seconds, and prints the overall status and drifted count
(`<stack>: DRIFTED (N resource(s) drifted)`). Without `--fail-on-drift` it exits 0 even when the stack is DRIFTED; with
it, the command exits non-zero only when the overall status is DRIFTED. `--fail-on-drift` exists only on `drift
detect`, and `--ci` does not make drift fail a job. A detection that itself ends in `DETECTION_FAILED` is always an
error, with or without the flag.

**Wait limit.** With no component `timeout`, `drift detect` gives up after 15 minutes. For a large stack whose
detection takes longer, set `timeout` (for example `timeout: 40m`) on the component or its inherited defaults: a
configured `timeout` supplies the deadline and replaces the 15-minute default. There is no `--timeout` flag, and
`--fail-on-drift` only changes the exit code.

**`drift describe`** only reads the per-resource results of the most recently completed detection
(`DescribeStackResourceDrifts`); it never starts a detection. A nightly job that runs only `drift describe` keeps
reporting whatever detection last ran; on a stack where no detection ever ran it prints `<stack>: no drift results
(run drift detect first)` and exits 0. Run `drift detect` first, then `drift describe`. Output lists only resources
that are not `IN_SYNC`; each `MODIFIED` resource line is followed by one line per property difference:

```text
  MODIFIED   AWS::SSM::Parameter          Flag
    /Value: expected v2, actual v1 (NOT_EQUAL)
```

`expected` comes from the stack template and parameters; `actual` is the live value.

**What drift compares.** `drift detect` and `drift describe` act on the deployed stack by name: Atmos does not load,
render or download the component's local template. Drift is CloudFormation's comparison of the live resources with the
template and parameters stored in the deployed stack, so an unapplied edit of the local `template.yaml` never shows up
as drift; use `plan`/`diff` to preview local changes.

**Nested stacks.** Atmos calls `DetectStackDrift` once, on the component's own stack, and CloudFormation does not
detect drift inside the nested stacks of the stack it checks: detect drift on each nested stack directly. (`logs` and
`tree` walk nested stacks; drift does not, and `--all` selects Atmos components, not nested stacks.)

**Hooks, selection and CI.**

- Both drift verbs fire lifecycle events: `before`/`after.aws/cloudformation.drift-detect` and
  `.drift-describe` (hyphen, not dot: `after.aws/cloudformation.drift.detect` fails `validate stacks` with
  "unsupported hook event"; there is no shared `drift` event). Both accept `--skip-hooks`.
- `after` hooks run with the operation's outcome, and drift becomes a failed outcome only through `--fail-on-drift`.
  A hook with `when: failure` on `after.aws/cloudformation.drift-detect` therefore fires on found drift only when the
  command runs with `--fail-on-drift`; without the flag a DRIFTED result is a success (a `when: success` or `always`
  hook would run).
- Both accept the bulk selection flags with `--stack` as an optional filter: `drift describe --all -s prod` shows the
  stored results of every CloudFormation component in `prod`, and `drift detect --affected --base origin/main
  --fail-on-drift` runs detection over the affected components in dependency order. Only CloudFormation components are
  selected.
- Drift writes CI job summaries; CloudFormation posts no PR comments. `drift detect --dry-run` does not start a
  detection: it only validates static configuration.

See [drift detect](/cli/commands/aws/cloudformation/drift/detect),
[drift describe](/cli/commands/aws/cloudformation/drift/describe) and
[Reacting to success or failure](/stacks/hooks#reacting-to-success-or-failure).

### 5.2 Follow stack events with `logs` and `watch`

| | `logs` | `logs --follow` | `watch` |
|---|---|---|---|
| Purpose | Event history | Tail new events (`tail -f` style) | Wait for the current operation to finish |
| Nested stacks | Walked (up to 10 levels), merged by timestamp | Walked | Own stack only |
| Stops when | One pass done | Keeps streaming; not at a terminal status | The stack reaches a terminal status |
| Exit code | 0, even if events show failures | Does not judge the outcome | Non-zero on a failed status |
| Stream | stdout (data channel) | stdout | stderr (UI channel; spinner on a TTY) |

**`logs`** prints every event of the stack and its nested stacks (`AWS::CloudFormation::Stack` resources, up to 10
levels deep), sorted by timestamp into one chronological log. It writes events to stdout, including FAILED events, so
`atmos aws cloudformation logs app -s acme-prod > events.txt` captures the log. A one-pass `logs` reports history, not
an outcome: it exits 0 even when the events include failures of an earlier update.

**`logs --chart`** groups events by logical resource ID: one line per resource with its status transitions joined by
`->`, for example `NatGateway  CREATE_IN_PROGRESS -> CREATE_COMPLETE`. With nested stacks each row is prefixed
`<stack-name>/<LogicalId>`; a stack ARN replaces the name only when two different stacks share a name (a deleted and
re-created stack). It is not a histogram, and it also exits 0 when a resource row ends in a failed status.
`--follow` and `--chart` are mutually exclusive: `logs --follow --chart` is rejected before anything runs. Both flags
exist only on `logs`.

**`watch`** attaches to the stack's current operation, whether Atmos, the AWS Console or another pipeline started it,
streams events until the stack reaches a terminal status, and exits non-zero if the stack ends in a failed status. If
the last operation has already finished, it returns without waiting for new events. It streams only the component's
own stack (no nested stacks), prints events on stderr (redirecting only stdout of `watch` captures nothing), and with
`--all` or `--affected` processes the selected components in dependency order with `--stack` as an optional filter.
Stopping `watch` (Ctrl+C) only stops waiting: nothing cancels the stack operation in AWS. `watch` does not read the
local template or provision a `source`.

**Choosing.** To make a CI step wait for an update a teammate started in the Console and fail if it fails, use
`watch` (re-running `apply` would start a new operation). To capture a combined history of a stack and its nested
stacks, use `logs`.

**No lifecycle events.** `logs` and `watch` fire no lifecycle events: a hook on `after.aws/cloudformation.logs` or
`.watch` fails `atmos validate stacks` with "unsupported hook event". Neither command accepts `--skip-hooks`.

See [atmos aws cloudformation logs](/cli/commands/aws/cloudformation/logs) and
[watch](/cli/commands/aws/cloudformation/watch).

### 5.3 Deployed templates, stack policies, timeouts and retries

**`get template`** reads the deployed stack through the API (`GetTemplate`), not the local file (`render` reads the
local template).

- Default: the PROCESSED template (after CloudFormation expanded any `Transform`, for example SAM or macros),
  re-serialized by Atmos as pretty-printed YAML, because CloudFormation often stores it as JSON.
- `--original`: the template as submitted (with its `Transform` declaration), printed exactly as CloudFormation
  returned it, byte for byte, with comments, quoting and key order intact - the form to `diff` against the source file:

```shell
atmos aws cloudformation get template network -s acme-prod --original > deployed.yaml
diff components/cloudformation/network/template.yaml deployed.yaml
```

For a template without transforms, both stages hold the same template (only Atmos's re-serialization of the default
output differs). Transforms are processed by CloudFormation, never by `render`.

**`get policy`** prints the stack policy CloudFormation is enforcing on the deployed stack (`GetStackPolicy`), which can
differ from the `stack_policy` configured on the component (`describe component --query .stack_policy` shows the
configuration, not the live stack). With no policy (CloudFormation's default), it prints `<stack>: no stack policy
set` instead of an empty body or `{}`. A missing stack is a stack-not-found error whose hint points at `atmos aws
cloudformation apply`.

**Stack policy on a no-op apply.** When only `stack_policy` changes (no template or parameter change), the change set is
a no-op, but `apply` still calls SetStackPolicy on the no-op path, so `get policy` then shows the new policy. Stack
policies are never part of the change set.

**The `timeout` deadline.** `timeout` must be a positive duration: `0s`, a negative value such as `-5m`, or an
unparsable value such as `soon` is rejected locally before any AWS call, so even `render` and `--dry-run` fail
("timeout: duration must be positive" / "timeout: invalid duration format"). No value disables the deadline; omit
`timeout` to keep the default waits. What a configured `timeout` means:

- One shared deadline covers the remote operation: its API calls, change set preparation and waiting for completion
  (not a fresh budget per API call).
- For an interactive `apply`, time spent reviewing the preview and confirming counts toward the deadline.
- When it expires, Atmos cancels its own requests and stops waiting, but the CloudFormation operation is NOT cancelled
  or rolled back: check the stack's status before retrying. `after` hooks still run with the operation's outcome.
- A caller's earlier deadline still takes precedence over the component `timeout`.
- Without `timeout`, the docs list default wait limits: 5 minutes for change set creation, 60 minutes for stack
  events, 15 minutes for drift detection and 30 minutes for StackSet operations. A configured `timeout` replaces those
  individual limits.

For when the deadline starts and which observation commands it bounds, check the current docs.

**Retry policies.** CloudFormation failures are retried only through retry policies (the policy directory), never
through the component `retry` block, which is the fallback only for subprocess components.

```yaml
# policy.d/retries.yaml (excerpt: one entry under spec.policies)
retry-cfn-throttling:
  on: aws/cloudformation.*.error
  action: retry
  rule: input.error.code.matches('(?i)throttl')
  with:
    max_attempts: 4
    initial_delay: 2s
```

- Events use canonical command names: `aws/cloudformation.apply.error` also covers `deploy` failures, and `plan`
  failures emit `aws/cloudformation.diff.error`; the alias spellings are accepted as selectors and normalized. The
  component wildcard `aws/cloudformation.*.error` selects every CloudFormation error event.
- Atmos retries individual SDK calls, each with its own budget: a failed `DescribeStackEvents` poll is retried on its
  own, and a successful `ExecuteChangeSet` is not re-run. A matching policy never re-runs the whole apply from change
  set creation, and Atmos never rolls back a partial update before a retry (policies do not make remote operations
  transactional).
- Match `input.error.code` or `input.error.message` in rules: `input.output` is empty for SDK calls.
- A retry happens only while the operation context is still live; deadline-exceeded and cancellation errors are never
  retried. When the component `timeout` expires during `apply`, a matching policy does not restart it with a fresh
  deadline, and `max_elapsed_time` does not extend the timeout. The AWS operation keeps running, so check the stack's
  status (for example with `watch` or `get template`) before running `apply` again.

See [get template](/cli/commands/aws/cloudformation/get/template), [get policy](/cli/commands/aws/cloudformation/get/policy),
[Operation timeout](/stacks/components/aws-cloudformation#operation-timeout) and
[Retry policies](/policies/retries).

## 6. Backend and sources (10%)

### 6.1 Create and manage the CloudFormation backend

**What "backend" means here.** The `atmos aws cloudformation backend` verbs manage the S3 template-packaging bucket
that a component declares as a `kind: aws/s3` target under `provision.targets`. They do not manage a Terraform-style
`backend_type`/`backend` section, and the bucket stores no stack state - CloudFormation keeps the state; the bucket only
holds packaged templates.

```yaml
components:
  aws/cloudformation:
    network:
      provision:
        targets:
          packages:
            kind: aws/s3
            bucket: acme-cfn-packages
            prefix: network
            region: us-east-1
```

```shell
atmos aws cloudformation backend create   network -s acme-dev
atmos aws cloudformation backend describe network -s acme-dev
atmos aws cloudformation backend update   network -s acme-dev
atmos aws cloudformation backend list     network -s acme-dev
atmos aws cloudformation backend delete   network -s acme-dev --force
```

**Scoped to one component.** Every verb requires the component argument and `--stack`; there is no stack-wide form
(unlike `atmos terraform backend list`), because `kind: aws/s3` targets are declared per component.

**Which target.** Exactly one `kind: aws/s3` target is used automatically, with no `--target`, even when
`provision.default` names a `kind: aws/cloudformation` direct target (`provision.default` plays no part). With more
than one, `create`, `update`, `delete` and `describe` fail as ambiguous until `--target <name>` is given (no
alphabetical pick). `--target` must name a `kind: aws/s3` target: naming the direct target is an error. With none,
they fail with a hint to add one. `backend list` never needs `--target`: it shows every declared S3 target.

**No `provision.backend` needed.** Unlike `atmos terraform backend create` (which needs `provision.backend.enabled:
true`), `atmos aws cloudformation backend create` works on a component that has only the `kind: aws/s3` target: Atmos
builds a synthetic S3 backend configuration from the target and hands it to the shared S3 provisioner. No
`backend_type` is needed. `provision.backend.enabled: true` only controls whether `apply`/`deploy` create a missing
bucket automatically (6.2); setting it to false does not turn `backend create` into a no-op.

**`backend create` and `backend update`** share one create-or-update path:

- A bucket that does not exist yet is created without any prompt; `backend update` also creates a missing bucket.
- For a bucket that ALREADY exists, Atmos asks for confirmation before re-applying the secure defaults (they overwrite
  the bucket's existing settings). In CI the prompt cannot be shown, so reconciling an existing bucket needs
  `--auto-approve`. (`--force` belongs to `backend delete`.)
- The secure defaults: versioning enabled, default encryption SSE-S3 (AES-256, not SSE-KMS), all four S3 Block Public
  Access settings (block public ACLs, ignore public ACLs, block public policy, restrict public buckets), and tags. No
  lifecycle rule and no Object Lock are configured.
- The existence check and provisioning use the S3 target's identity.

**`backend describe`** is a read-only existence check of the packaging bucket. A missing bucket is a result, not an
error: STATUS `does not exist` in the table, `"exists": false` in json/yaml, exit 0. It never creates the bucket and
needs no `--force`. The row shows the target name, bucket, region and status (`TARGET  BUCKET  REGION  STATUS`); json
and yaml use snake_case keys (`target`, `region`, `exists`). Non-zero exits are for errors such as failed
authentication.

**`backend list`** resolves each `kind: aws/s3` target's identity separately and checks each bucket. A target whose
authentication or existence check fails appears as an error row (STATUS `error: ...`, an `error` field in json/yaml)
while healthy targets still print; after printing all rows the command exits non-zero, naming the failed targets and
their count and hinting to run `backend describe --target <name>`.

**`backend delete`** requires `--force` and is irreversible: it lists every object in the WHOLE bucket, including all
versions and delete markers, deletes them in batches, then deletes the empty bucket. The target's `prefix` does not
scope the deletion, so templates that other components or stacks packaged into the same bucket under other prefixes
are deleted too, and no noncurrent version is kept. Without `--force`, Atmos does not prompt: the delete is refused
without touching the bucket.

**Dry run.** Only `backend create`, `backend update` and `backend delete` honor `--dry-run`: they resolve the
component and its `kind: aws/s3` target from static configuration, print what they would do (for example `would
create bucket acme-cfn-packages in region us-east-1; no AWS calls made`), and neither authenticate nor call AWS. A
missing component or stack, or a component with no resolvable or an ambiguous target, fails the same way as a real run
(a dry run never picks the first of two targets). `backend describe` and `backend list` have no dry-run path and always
check S3.

See [atmos aws cloudformation backend](/cli/commands/aws/cloudformation/backend),
[backend create](/cli/commands/aws/cloudformation/backend/create),
[backend describe](/cli/commands/aws/cloudformation/backend/describe),
[backend update](/cli/commands/aws/cloudformation/backend/update),
[backend delete](/cli/commands/aws/cloudformation/backend/delete) and
[backend list](/cli/commands/aws/cloudformation/backend/list).

### 6.2 Provision templates from sources and deliver them through S3 targets

**`source` formats.** A string or a map:

```yaml
source: git::https://github.com/acme/cfn-templates.git//network?ref=2.1.0
```

```yaml
source:
  uri: git::https://github.com/acme/cfn-templates.git//network
  version: 2.1.0                 # Git ref; for HTTP, S3 or OCI put the version in the URI
  included_paths: ["*.yaml"]
  excluded_paths: ["tests/**"]
  ttl: 1h
```

A string source is normalized to a map with `uri`, so a component that inherits it and sets only `source: {ttl: 0s}`
ends up with BOTH keys: the inherited `uri` plus its own `ttl`. Mixing the forms across inheritance is not an error.

**Just-in-time provisioning.** Commands that load the template provision a configured source when needed, before the
before hooks run - for example `render`, `validate`, `diff`/`plan`, `apply`/`deploy`, `fmt` and `changeset create`. So `render` and
`fmt` can download a source (with the component's identity for private S3 sources) even though they make no
CloudFormation API call. Commands that act on the deployed stack - `delete`, `output`, `drift`, `get`, `logs`,
`watch`, `tree` - never download it, and a `--dry-run` never downloads sources. `source pull` downloads explicitly
(`--force` refreshes), `source describe` and `source list` inspect configuration, and `source delete` removes a
download (it prompts unless `--force`).

**Single-file sources and `path`.** A single-file source (for example `uri:
https://raw.githubusercontent.com/acme/cfn-templates/v2.1.0/dns.yaml`) may omit `path`: after provisioning, Atmos uses
the provisioned file as the template only when the result contains exactly one regular file at its root (provisioner
metadata excluded). It inspects the provisioned result, never the URI's extension. For a directory source, nested or
multiple files, `path` must be set ("Set path explicitly when the provisioned source contains a directory or multiple
files"), and it is relative to the downloaded directory; there is no `template.yaml` convention. A dry run does not
download and therefore does not infer a path.

**Private S3 sources.** Use an S3 source URI (`s3://acme-cfn-templates/network.yaml?region=us-east-2`, or the
`s3::https://s3.<region>.amazonaws.com/bucket/key` form): the download authenticates with the component's resolved
Atmos identity (credentials scoped to the download), not with the packaging target's identity. A plain `https://` URL
is fetched by HTTP retrieval with no S3 authentication. Credential query parameters (`aws_profile`,
`aws_access_key_id`, `aws_access_key_secret`, `aws_access_token`) are rejected: configure credentials through Atmos
Auth.

**Refresh with `ttl`.** The project default lives in `atmos.yaml` at `components."aws/cloudformation".source.ttl`; a
component's `source.ttl` overrides it (`"0s"` = refresh on every invocation). While a cached source is still fresh,
Atmos neither downloads nor authenticates, so a fresh private-S3 source needs no credentials. Without any TTL, a shared
directory is reused until `source pull --force`. A remote-source TTL does not refresh a local shared directory.

**Workdirs need a source.** `provision.workdir.enabled: true` downloads the source into a separate workdir per
instance under `.workdir/aws/cloudformation/` instead of the shared `components/cloudformation/<metadata.component>`
directory. CloudFormation never copies local components into workdirs: on a local component without a `source`, every
CloudFormation command for it fails before any AWS call, including `render` and `--dry-run` ("'provision.workdir.enabled'
is set on a CloudFormation component without a 'source'"). CloudFormation components also do not support `vendor.yaml`
with `atmos vendor pull`; use `source`.

**Delivering through S3 targets: packaging.** A template over CloudFormation's 51,200-byte inline limit is uploaded to
a `kind: aws/s3` target and passed to CloudFormation as an HTTPS template URL built from the bucket region (not as the
`s3://` URI). Only a template over the limit, or an explicitly selected S3 target, is uploaded: declaring an S3 target
does not make every apply upload.

- Object keys follow `<prefix>/<stack>/<component>/template-<digest>.yaml` with a `.metadata.json` sidecar. Leading and
  trailing slashes in `prefix` are removed. Re-uploading an unchanged template reuses the existing object (key and
  digest match), so repeated uploads do not create extra versions of identical templates.
- Packaging uploads only the template body. It does not upload local Lambda archives or rewrite nested-template paths:
  use asset-packaging hooks (1.4).
- A publish-only `apply --target <s3-target>` reports both the S3 URI and the HTTPS URL.

**Choosing the packaging bucket**, in this order:

1. The selected target, when it is `kind: aws/s3`.
2. The only `aws/s3` target, when exactly one is declared.
3. With several `aws/s3` targets, the selected deployment target's `packaging: <name>`.

The implicit direct target cannot carry `packaging` (there is no `provision.packaging` key), and `packaging` belongs on
the deploy or git target, not on the S3 target. So a component with two S3 targets and an oversized template must
declare an explicit direct target; an unresolved or ambiguous packaging target is an error ("packaging is
ambiguous"), never an alphabetical pick:

```yaml
provision:
  default: deploy
  targets:
    deploy: {kind: aws/cloudformation, packaging: packages}
    packages: {kind: aws/s3, bucket: acme-cfn-packages, region: us-east-1}
    archive: {kind: aws/s3, bucket: acme-cfn-archive, region: us-east-1}
```

**Automatic bucket creation.** With `provision.backend.enabled: true`, ONLY `apply` and `deploy` create a missing
packaging bucket, and they never modify an existing one (only `backend create/update` re-apply settings). `validate`,
`diff`/`plan` and `changeset create` may upload an oversized template but never create the bucket: on a fresh account
they stop before uploading with "the packaging bucket does not exist" and a hint to run `atmos aws cloudformation
backend create` or `apply`. Without `provision.backend.enabled`, every packaging command stops the same way. The upload
itself never creates a bucket.

See [Source provisioning](/stacks/components/aws-cloudformation#source-provisioning),
[Caching and refresh](/stacks/components/aws-cloudformation#caching-and-refresh),
[Workdirs](/stacks/components/aws-cloudformation#workdirs),
[S3 targets](/stacks/components/aws-cloudformation#s3-targets),
[Choosing the packaging bucket](/stacks/components/aws-cloudformation#choosing-the-packaging-bucket),
[Automatic bucket provisioning](/stacks/components/aws-cloudformation#automatic-bucket-provisioning) and
[atmos aws cloudformation source](/cli/commands/aws/cloudformation/source).

## Key Concepts Cheat Sheet

### Components and configuration

| Concept | Remember |
|---|---|
| Type key | `aws/cloudformation` in `atmos.yaml` and stacks; SDK in-process, no `aws` CLI; alias `cfn` |
| `base_path` | Default `components/cloudformation`; component dir = base path + `metadata.component` or instance name |
| `path`, `stack_policy.file` | Relative to the component directory; hooks run there |
| Region | Component `region` -> identity region -> SDK chain; never `vars.region` or `env.AWS_REGION` |
| Region scopes | Stack root < type level < bases < component < `overrides`; stack root not copied to Terraform vars |
| Legacy region | `settings.aws_cloudformation.region` normalized per scope; `region` wins at the same scope |
| Account | The identity's account; `role_arn` = CloudFormation service role, optional |
| Type-level section | Shared defaults only; `parameters`, `tags`, `capabilities` rejected |
| `generate` | Not supported anywhere; stack processing fails |
| `template` + `path` | Mutually exclusive; `validate stacks` fails |
| `stack_name` | No default; Go templates OK; missing = every operation fails, `validate stacks` passes |
| Parameters | Map (scalars stringified, lists comma-joined) or list; `null` and nested maps fail |
| `UsePreviousValue` | List form only; not with `ParameterValue`; not on a first deployment |
| Merge | Maps deep-merge, lists (capabilities) replaced |
| Stack tags | Map only; list form rejected; labels/metadata tags never become stack tags |
| Capabilities | IAM, NAMED_IAM, AUTO_EXPAND; checked locally, not by `validate stacks` |
| `stack_policy` | `file` or `body` (rendered), never both |
| `timeout` | Positive duration, bare number = seconds; `timeout_in_minutes` = minutes, deprecated |

### Templates and hooks

| Concept | Remember |
|---|---|
| `path:` file | Sent verbatim: no Go templates, no YAML functions |
| `path:` value | Rendered: `path: "{{ .vars.stage }}.yaml"` works |
| Map form | Go templates + YAML functions; short intrinsics -> long form |
| String form | Go templates only; `!env` stays literal |
| `!include` | Data: functions dropped (argument kept), intrinsics kept |
| `!include ... \| eval` | Functions evaluated; nested `./` relative to the template file; opt-in |
| Dynamic references | `'{{ "{{" }}resolve:...}}'` in inline templates |
| `template: x.yaml` | Inline body, not a file: local error with a `path:` hint |
| Rain directives | Local error in template-reading commands; not in `validate stacks` or `--dry-run` |
| Events | diff, apply, delete, drift-detect, drift-describe, changeset-create, changeset-execute |
| Event aliases | `plan` -> diff, `deploy` -> apply; no `destroy`, `render`, `validate` events |
| Unknown event | Edition 2026-12: `validate stacks` "unsupported hook event" |
| Hook sources | Top-level + type-level + component hooks merge |
| Order | Auth -> source -> before hooks -> read template |
| `render`/`validate` | No lifecycle events: generated templates must already exist |
| Changeset events | Separate from apply; add them to packaging hooks |
| `--dry-run` | Skips hooks; a real plan runs them |
| Lambda assets | archive + publish hooks; new S3 key per release |

### Lifecycle

| Concept | Remember |
|---|---|
| `render` | Template to stdout; no auth, no client; abstract components allowed |
| `validate` | Server-side `ValidateTemplate`; not a linter |
| `fmt` | Native YAML round-trip; `path:` only; `--check` never writes |
| `fmt --all --check` | All checked, one error at end; shared file once; inline skipped |
| 51,200 bytes | Packaging through an `aws/s3` target; `render` never packages |
| `--dry-run` | Static checks only; one stderr line; render prints no template |
| `plan` | Alias of `diff`; temporary change set always deleted |
| Preview placeholder | Removed only if this run created it and it is still REVIEW_IN_PROGRESS |
| `changeset create` | Keeps success + placeholder; deletes failed; no-op "not kept", exit 0 |
| `changeset execute` | Stored template; installs policy; fails on failed status; enables protection |
| `changeset delete` | Missing name = not found error; keeps placeholder |
| Confirmation | apply, delete, changeset execute/delete, stackset create/update/delete |
| No TTY | Fails before any change set or upload without `--auto-approve` |
| Declined apply | Change set and own placeholder deleted; user-aborted error |
| No-op apply | "No changes"; policy, protection, outputs still applied; exit 0 |
| `ROLLBACK_COMPLETE` | Delete, then apply; never automatic |
| `deploy` / `destroy` | apply with auto-approve true / alias of delete |
| Termination protection | Only enabled, never disabled; `--disable-termination-protection` |
| Missing stack on delete | "does not exist; nothing to delete", exit 0 |
| `--retain-resources` | Only for DELETE_FAILED |
| Locked | apply, deploy, delete refused; plan, validate, render allowed |
| Bulk | Dependency order; delete reversed; sequential, fail-fast |
| Selection | `--tags` any, `--labels` all, both = AND; `--include-dependents` needs `--affected` |
| Cross-kind | Terraform prerequisites not deployed; use `atmos stack deploy` |
| `stack deploy` | Runs `aws cloudformation deploy`; `--auto-approve` adds nothing |
| `stack destroy` | Runs `destroy` alias; `--auto-approve` appended |
| CI summaries | diff, apply, delete, drift detect/describe only |

### Outputs, list and tree

| Concept | Remember |
|---|---|
| `output <c> <key>` | Bare value on stdout; key case-sensitive; missing key lists keys |
| Key + bulk | Rejected |
| Bulk json/yaml | One document: stack -> component; printed only if all succeed |
| No Outputs | Message on stderr; json `{}` |
| Masking | Deployed-template NoEcho; needs `GetTemplate`; `--mask=false` |
| `--uppercase` | Case collision = error |
| `!aws.cloudformation.output` | 2 or 3 args; stack = Atmos stack; key = direct lookup |
| Values | Always strings |
| Caching | Function: none; `atmos.Component`: per command |
| `atmos.Component` | Fetches CloudFormation Outputs even for `.vars` |
| Identity | Producer's declared target identity beats `--identity` |
| Region | Producer's region |
| Bulk ordering | Declare `dependencies.components`; references add no edge |
| References | Real values, never masked |
| `list` | One account and region; `--stack` annotates only; default excludes DELETE_COMPLETE |
| `managed` | Name matches a configured `stack_name` |
| `--status` | Replaces the default; case-insensitive; validated locally |
| `tree` | Nested stacks up to 10 levels; names, not ARNs; supports bulk flags |

### StackSets and targets

| Concept | Remember |
|---|---|
| Name | `stack_name` |
| create | Instances only with both `accounts` and `regions` |
| update | Existing instances only; no membership change |
| delete | Instances (RetainStacks=false) then StackSet; missing = exit 0 |
| Target resolution | create/update only; one = automatic; many = `--target`; never `provision.default` |
| `permission_model` | Default SELF_MANAGED; exact values only |
| SERVICE_MANAGED | No instance targeting; empty StackSets allowed |
| Waiting | Polls every 3 seconds; FAILED or STOPPED fails |
| Hooks | No stackset events; no `--skip-hooks` |
| `instances` | Read-only; no `--auto-approve` |
| Ignored fields | stack_policy, termination_protection, role_arn, notification_arns, disable_rollback |
| `accounts` | Quoted 12-digit strings |
| StackSet region | The component's region; target has no `region` |
| Target selection | `--target` > `provision.default` > implicit direct |
| Publish-only | `aws/s3`, `git`; `aws/stackset` rejected by apply |
| `--identity` | Beats target `auth` (except output references) |
| Auth failure | No fallback to component credentials |
| `--identity=false` | SDK chain; one warning per target |
| Target auth keys | Closed list; typos and `require_identity` rejected |
| Direct target keys | `kind`, `auth`, `packaging` only |

### Operations

| Concept | Remember |
|---|---|
| `drift detect` | Exit 0 on drift unless `--fail-on-drift`; DETECTION_FAILED always fails |
| Drift wait | 15 minutes default; component `timeout` replaces it |
| `drift describe` | Last results only; none = message, exit 0 |
| Drift basis | Deployed template; local edits are not drift |
| Nested stacks | Not checked for drift |
| Drift events | `drift-detect`, `drift-describe` (hyphen) |
| `when: failure` | Needs `--fail-on-drift` to fire on drift |
| `logs` | History of stack + nested stacks; stdout; exit 0 |
| `--follow` vs `--chart` | Mutually exclusive |
| `watch` | Attaches to any operation; own stack; stderr; non-zero on failure |
| `logs`/`watch` hooks | No events |
| `get template` | Processed + YAML by default; `--original` byte for byte |
| `get policy` | Enforced policy; none = "no stack policy set" |
| Policy-only change | No-op apply still sets the policy |
| `timeout` values | Positive only; checked locally |
| Expiry | Stops waiting; no cancel, no rollback; after hooks run |
| Retries | Policies only; per SDK call; `input.error.code`/`message` |
| Retry and deadline | Deadline errors never retried |

### Backend and sources

| Concept | Remember |
|---|---|
| Backend | The `kind: aws/s3` packaging bucket; per component |
| Target | One S3 target automatic; many = `--target`; `provision.default` ignored |
| No `provision.backend` | Needed only for automatic creation by apply/deploy |
| create/update | New bucket no prompt; existing = confirm or `--auto-approve` |
| Bucket settings | Versioning, SSE-S3, four public-access blocks, tags |
| describe | Missing bucket = result, exit 0 |
| list | Per-target identity; error rows; non-zero after all rows |
| delete | `--force`; whole bucket, all versions |
| Backend `--dry-run` | create, update, delete only |
| String source | Normalized to `uri`; inherits and merges |
| Downloads | Template-loading verbs incl. render, fmt; not delete, output, dry runs |
| Path inference | One regular file only |
| Private S3 | `s3://` or `s3::https://`; component identity; no credential query params |
| `ttl` | Component overrides project; fresh cache = no auth |
| Workdir | Needs `source` |
| Packaging | Over 51,200 bytes or selected S3 target; HTTPS URL; template body only |
| Packaging bucket | Selected S3 -> only S3 -> `packaging` on the deploy target |
| Auto-create | apply/deploy only, with `provision.backend.enabled` |
