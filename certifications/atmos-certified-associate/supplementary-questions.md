# Atmos Certified Associate (ACA-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as merge subtleties, precedence between sections and scopes, the defaults of the `2026-12`
edition, list merge strategies, and the timing of templates and YAML functions.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.3 fixture: q0241 -->

The `stacks` section of the project's `atmos.yaml` sets both naming keys:

```yaml
stacks:
  base_path: stacks
  included_paths:
    - "deploy/**/*"
  name_pattern: "{tenant}-{environment}-{stage}"
  name_template: "{{ .vars.stage }}-{{ .vars.environment }}"
```

The manifest `deploy/hub/prod.yaml` sets `tenant: hub`, `environment: use1` and `stage: prod` in its global `vars`, and
it has no `name` key. Which argument selects this stack in `atmos terraform plan queue`?

- a) `-s hub-use1-prod`, because `name_pattern` is checked first
- **b) `-s prod-use1`** <-
- c) Either `-s hub-use1-prod` or `-s prod-use1`, as both names work
- d) None, because Atmos rejects a configuration that sets both keys

> **Explanation:** When both keys are set, `name_template` takes precedence over `name_pattern`, so the stack is named
> `prod-use1`. The pattern is not checked first, a stack has only one name, so `hub-use1-prod` does not resolve, and
> setting both keys is not an error. Only an explicit `name` key in the manifest would win over the template.

---

### Question 2
<!-- objective: 2.2 fixture: q0242 -->

`atmos.yaml` sets `settings.list_merge_strategy: merge`. The catalog `catalog/queue.yaml` and the stack manifest
`deploy/prod.yaml`, which imports it, both set this variable in the `vars` of the `queue` component:

```yaml
# catalog/queue.yaml
consumers:
  - name: billing
    batch_size: 10
  - name: tracking
    batch_size: 10
# deploy/prod.yaml
consumers:
  - batch_size: 50
```

What is the value of `consumers` for `queue` in `prod`?

- **a) `[{name: billing, batch_size: 50}, {name: tracking, batch_size: 10}]`** <-
- b) `[{batch_size: 50}]`, as the stack's list replaces the imported list
- c) `[{name: billing, batch_size: 50}]`, as items past the stack's list are dropped
- d) The two imported items followed by `{batch_size: 50}` as a third item

> **Explanation:** The `merge` strategy deep-merges list items by position: the first item of the stack's list is
> merged into the first imported item, so `billing` gets `batch_size: 50`, and the imported items beyond the length of
> the stack's list stay as they are. Replacing the whole list is the default `replace` strategy, adding a third item is
> the `append` strategy, and the remaining imported item is kept rather than dropped.

---

### Question 3
<!-- objective: 3.3 fixture: q0243 -->

The project pins edition `2026-12` and does not change `stacks.inherit`. The stack name template is
`{{ .vars.stage }}`, and the `prod` stack (`stage: prod`) contains:

```yaml
components:
  terraform:
    api/defaults:
      metadata:
        type: abstract
        component: api-v2
        locked: true
    api-blue:
      metadata:
        inherits: [api/defaults]
      vars:
        color: blue
```

Which THREE statements about `api-blue` are true? (Select THREE)

- **a) Atmos runs Terraform for it in `components/terraform/api-v2`** <-
- b) It is abstract, because it inherits `metadata.type` from its base
- **c) `atmos terraform apply api-blue -s prod` is refused, as it is locked** <-
- d) Atmos looks for its root module in `components/terraform/api-blue`
- **e) Its Terraform workspace is `prod-api-blue`** <-
- f) Its Terraform workspace is `prod`, like a component without `metadata.component`

> **Explanation:** Metadata inheritance is on by default, so `api-blue` inherits `metadata.component` and
> `metadata.locked` from its base: Terraform runs in `components/terraform/api-v2`, and Atmos refuses to apply the
> locked component. `metadata.type` and `metadata.inherits` are never inherited, so `api-blue` is a real component, not
> an abstract one. Because its Terraform folder differs from its name, its workspace is the stack name followed by the
> component name, `prod-api-blue`, rather than `prod`, and Atmos does not look for an `api-blue` folder.

---

### Question 4
<!-- objective: 6.4 fixture: q0244 -->

The environment variable `FREIGHT_REGION` is not set. The `dev` stack manifest contains:

```yaml
vars:
  stage: dev
  region: !env FREIGHT_REGION us-east-2
components:
  terraform:
    api:
      vars:
        name: "api-{{ .vars.region }}"
    queue:
      vars:
        label: "{{ .vars.region | upper }}"
```

What happens when an engineer describes `api` and then `queue` in the `dev` stack?

- **a) `api` gets `name: api-us-east-2`, and describing `queue` fails with an error** <-
- b) `api` gets `name: api-us-east-2`, and `queue` gets `label: US-EAST-2`
- c) Both fail, because templates run before YAML functions and see no value
- d) `api` gets `name: api-!env FREIGHT_REGION us-east-2`, as a literal string

> **Explanation:** Templates render before YAML functions run, and Atmos carries the function through rendering, so a
> template that only places `.vars.region` inside a string gets the value afterward: `api-us-east-2`. A template
> function such as `upper` needs the value before the YAML function has run, so describing `queue` fails with an error
> instead of printing `US-EAST-2`. The plain placement does not fail, and the function tag is never pasted into the
> string as text.

---

### Question 5
<!-- objective: 2.5 fixture: q0245 -->

The `prod` stack manifest contains:

```yaml
vars:
  stage: prod
overrides:
  vars:
    log_level: warn
terraform:
  overrides:
    vars:
      log_level: error
components:
  terraform:
    db:
      vars: {log_level: debug}
  helmfile:
    api:
      vars: {log_level: info}
```

Which `log_level` do the Terraform component `db` and the Helmfile component `api` get?

- a) `warn` for both, because global overrides apply to every component type
- **b) `error` for `db` and `warn` for `api`** <-
- c) `debug` for `db` and `info` for `api`, because component values win
- d) `error` for `db` and `info` for `api`, as global overrides skip Helmfile

> **Explanation:** Overrides beat the component's own `vars`, and `terraform.overrides` is merged with the global
> `overrides` with the more specific level winning, so `db` gets `error`. The Helmfile component sees only the global
> `overrides`, so `api` gets `warn`. Global overrides do apply to Helmfile components, the `terraform` level does not
> reach them, and component values never win over overrides.

---

### Question 6
<!-- objective: 4.2 fixture: q0246 -->

The project pins edition `2026-12` and does not set `describe.component.filter`. The `prod` stack defines `db/replica`
with `metadata.component: db`, and the output of `atmos describe component db/replica -s prod` has no `workspace` key.
Which TWO commands print the Terraform workspace of `db/replica`? (Select TWO)

- **a) `atmos describe component db/replica -s prod --query .workspace`** <-
- b) `atmos describe component db/replica -s prod --provenance=false`
- **c) `ATMOS_DESCRIBE_COMPONENT_FILTER=full atmos describe component db/replica -s prod`** <-
- d) `atmos describe component db/replica -s prod --format json`
- e) `atmos describe component db/replica -s prod --process-templates=false`

> **Explanation:** Since the `2026-07-17` edition, `describe component` prints only the sections a stack manifest can
> define, but a `--query` always runs against the full data, and the `ATMOS_DESCRIBE_COMPONENT_FILTER=full`
> environment variable (like `describe.component.filter: full` in `atmos.yaml`) restores every computed field.
> Turning off provenance, choosing JSON output or skipping template processing does not change which sections are
> printed.

---

### Question 7
<!-- objective: 3.6 fixture: q0247 -->

The shared manifest `deploy/_defaults.yaml` contains only stack-wide metadata:

```yaml
metadata:
  terraform_workspace_pattern: "{tenant}-{stage}-{component}"
```

The `cargo-prod` stack (`tenant: cargo`, `stage: prod`) imports it and defines this component:

```yaml
components:
  terraform:
    db:
      metadata:
        terraform_workspace: legacy-db
```

Which Terraform workspace does Atmos select for `db`?

- a) `legacy-db`, because the component's own metadata always wins over stack-wide metadata
- b) `cargo-prod`, because stack-wide metadata cannot set workspace keys
- **c) `cargo-prod-db`** <-
- d) An error, because a component cannot have both a pattern and a fixed workspace

> **Explanation:** Stack-wide `metadata` is merged into each component's own `metadata` as a default, so `db` ends up
> with both `terraform_workspace_pattern` and `terraform_workspace`. The pattern has a higher priority than the fixed
> name, so the workspace is `cargo-prod-db`. The component's own value wins only for the same key,
> `terraform_workspace_pattern` is allowed at stack-wide scope, and having both keys is not an error.

---

### Question 8
<!-- objective: 2.6 fixture: q0248 -->

The shared manifest `deploy/_defaults.yaml` sets `namespace: cargo` in its global `vars`. The stack manifest
`deploy/prod.yaml` contains:

```yaml
import:
  - deploy/_defaults
vars:
  stage: prod
locals:
  prefix: "{{ .vars.namespace }}-{{ .vars.stage }}"
components:
  terraform:
    queue:
      vars:
        name: "{{ .locals.prefix }}-orders"
```

What does `atmos describe component queue -s prod` do?

- a) It shows `name: cargo-prod-orders`, because locals see the merged `vars` of the stack
- b) It shows `name: -prod-orders`, as the missing value renders empty
- **c) It fails, because the local cannot read `namespace` from the imported manifest** <-
- d) It shows the template text unchanged, because locals are resolved before imports

> **Explanation:** Locals are resolved per file and can read only the `vars`, `settings` and `env` written in the same
> file, so `.vars.namespace` from the imported `_defaults` is missing, and Atmos stops with a
> `map has no entry for key "namespace"` error. Locals do not see the merged stack `vars`, the missing key is not
> rendered as an empty string, and the template is not left as text. Writing `{{ .vars.namespace }}` directly in the
> component `vars` works, because component templates render after the merge.

---

### Question 9
<!-- objective: 5.1 fixture: q0249 -->

The `vendor.yaml` manifest lists three local sources, each with its own `version`:

```yaml
spec:
  sources:
    - component: api
      source: "./upstream/api"
      targets: ["components/terraform/api"]
      tags: [backend, http]
    - component: queue
      source: "./upstream/queue"
      targets: ["components/terraform/queue"]
      tags: [backend, messaging]
    - component: db
      source: "./upstream/db"
      targets: ["components/terraform/db"]
      tags: [storage]
```

An engineer runs `atmos vendor pull --component db --tags backend`. What happens?

- a) Atmos pulls `db`, because `--component` takes precedence over `--tags`
- b) Atmos pulls `api`, `queue` and `db`, because the two filters are combined with OR
- c) Atmos pulls `api` and `queue`, because `--tags` is applied and `--component` is ignored
- **d) Atmos pulls nothing and fails, because `db` does not declare the `backend` tag** <-

> **Explanation:** `--component` and `--tags` compose: the component is pulled only if its source in `vendor.yaml` also
> declares one of the requested tags. The `db` source is tagged only `storage`, so nothing matches and the command
> fails with an error. Neither flag takes precedence over the other or is ignored, and together they narrow the
> selection rather than widen it.

---

### Question 10
<!-- objective: 6.1 fixture: q0250 -->

Neither `FREIGHT_API_REGION` nor `FREIGHT_API_ZONE` is set in the shell. The project pins edition `2026-12`, and the
`qa` stack contains:

```yaml
components:
  terraform:
    api:
      vars:
        region: "!env FREIGHT_API_REGION us-west-2"
        zone: !env FREIGHT_API_ZONE us-west-2a
```

What values do `region` and `zone` get?

- a) `region` is `us-west-2`, and `zone` is `us-west-2a`
- b) `region` is `us-west-2`, and `zone` is the literal text `!env FREIGHT_API_ZONE us-west-2a`
- **c) `region` is the literal text `!env FREIGHT_API_REGION us-west-2`, and `zone` is `us-west-2a`** <-
- d) Both are empty strings, because neither environment variable is set

> **Explanation:** Since the `2026-10-20` edition, Atmos runs only explicit YAML function tags, so a quoted string that
> starts with `!env` stays plain text. The unquoted `!env` tag reads the variable and falls back to its default,
> `us-west-2a`. The quoted form is not evaluated, the unquoted tag is never kept as text, and the defaults prevent
> empty values.

---

### Question 11
<!-- objective: 4.4 fixture: q0251 -->

The `prod` stack imports `deploy/_defaults.yaml`. Each option below is the full content of that file. Which one makes
`atmos validate stacks` fail?

- a) `metadata: {terraform_workspace_pattern: "{stage}"}`
- **b) `metadata: {terraform_workspace: cargo-shared-state}`** <-
- c) `metadata: {locked: true}`
- d) `metadata: {enabled: false}`

> **Explanation:** Only some `metadata` keys may be set at stack-wide scope: `labels`, `tags`, `custom`, `enabled`,
> `locked`, `terraform_workspace_pattern` and `terraform_workspace_template`. A fixed `terraform_workspace` is a
> component-identity key, because one literal name for every component would collide, so validation fails with a
> "not allowed at global (stack-wide) scope" error. The workspace pattern, `locked` and `enabled` are valid stack-wide
> defaults.

---

### Question 12
<!-- objective: 1.4 fixture: q0252 -->

The project root holds `atmos.yaml` and the folders `.atmos.d/` and `config.d/`. Only these files set the Terraform
command:

```yaml
# atmos.yaml (does not set components.terraform.command)
import:
  - config.d/ci.yaml
# .atmos.d/tools.yaml
components:
  terraform:
    command: terraform
# config.d/ci.yaml
components:
  terraform:
    command: tofu
```

Which command does Atmos run for Terraform components?

- a) `terraform`, because `.atmos.d` fragments are merged after the explicit imports
- b) An error, because the same key is set in two configuration fragments
- c) `terraform`, because `.atmos.d` is read only when `atmos.yaml` has no imports
- **d) `tofu`, from the explicitly imported `config.d/ci.yaml`** <-

> **Explanation:** Atmos merges the auto-discovered `.atmos.d` fragments first, then the files listed in `import`, and
> then `atmos.yaml` itself, so the explicit import overrides the fragment and Atmos runs `tofu`. Fragments are not
> merged last, they are read whether or not `atmos.yaml` has imports, and a key set in several files is merged rather
> than rejected.

---

### Question 13
<!-- objective: 3.5 fixture: q0253 -->

The `prod` stack manifest contains:

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: cargo-prod-tfstate
      region: us-east-1
    gcs:
      bucket: cargo-analytics-tfstate
components:
  terraform:
    db:
      backend_type: gcs
      vars:
        engine: postgres
```

Which backend configuration does `db` get?

- a) S3 with bucket `cargo-prod-tfstate`, since `backend_type` is only read at the `terraform` level
- b) GCS with bucket `cargo-prod-tfstate` and region `us-east-1`, copied from the S3 section
- c) An error, because a stack can hold only one backend section
- **d) GCS with bucket `cargo-analytics-tfstate` and a generated `prefix` of `db`** <-

> **Explanation:** A component can set its own `backend_type`, and Atmos then uses the matching section of the merged
> `backend` map, here `gcs`, so `db` stores its state in `cargo-analytics-tfstate`. Atmos also generates the GCS
> `prefix` from the component name, as it generates `workspace_key_prefix` for S3. `backend_type` is read at the
> component level too, values from the S3 section are not copied over, and several backend sections can sit side by
> side.

---

### Question 14
<!-- objective: 2.4 fixture: q0254 -->

Besides its `vars`, the `dev` stack manifest contains:

```yaml
settings:
  owner: platform
env:
  LOG_FORMAT: text
terraform:
  settings:
    owner: data
  env:
    LOG_FORMAT: json
components:
  terraform:
    db:
      env: {LOG_FORMAT: logfmt}
  helmfile:
    api:
      vars: {replicas: 2}
```

Which `settings.owner` and `env.LOG_FORMAT` values do the Terraform component `db` and the Helmfile component `api` get?

- a) `db`: owner `data`, `LOG_FORMAT=json`; `api`: owner `data`, `LOG_FORMAT=json`
- **b) `db`: owner `data`, `LOG_FORMAT=logfmt`; `api`: owner `platform`, `LOG_FORMAT=text`** <-
- c) `db`: owner `platform`, `LOG_FORMAT=logfmt`; `api`: owner `platform`, `LOG_FORMAT=text`
- d) `db`: owner `data`, `LOG_FORMAT=json`; `api`: owner `platform`, `LOG_FORMAT=text`

> **Explanation:** For `settings` and `env`, as for `vars`, the component-type level overrides the global level and the
> component's own section overrides both, so `db` gets owner `data` and `LOG_FORMAT=logfmt`. The `terraform` section
> applies only to Terraform components, so the Helmfile component `api` keeps the global `platform` and `text`. The
> `terraform` section does not reach `api`, global `settings` do not beat `terraform.settings`, and the type-level
> `env` does not beat the component's own `env`.

---

### Question 15
<!-- objective: 4.5 fixture: q0255 -->

The project's `atmos.yaml` pins `edition: "2026-12"` and also sets `templates.settings.enabled: true` explicitly. The
`prod` stack (`stage: prod`) sets `name: "{{ .vars.stage }}-orders"` in the `vars` of `queue`. Stack templates became
enabled by default in the `2026-10-26` edition. What does this command show for `name`?

```bash
atmos describe component queue -s prod --edition=2026-09
```

- **a) `prod-orders`, because explicit settings in `atmos.yaml` win over edition defaults** <-
- b) `{{ .vars.stage }}-orders`, as `--edition` replaces settings in `atmos.yaml`
- c) An error, because `--edition` cannot predate the edition in `atmos.yaml`
- d) `{{ .vars.stage }}-orders`, because a flag beats any value in a file

> **Explanation:** The `--edition` global flag changes only defaults: it takes precedence over `ATMOS_EDITION` and the
> `edition` key, but a value set explicitly in `atmos.yaml` still wins. Templates are enabled explicitly, so they
> render and `name` is `prod-orders`; without that line, the `2026-09` edition would leave the template text as it is.
> The flag does not replace explicit settings, and any edition date can be passed for a single run.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | b      | 2 | a      | 3 | a,c,e  |
| 4 | a      | 5 | b      | 6 | a,c    |
| 7 | c      | 8 | c      | 9 | d      |
| 10 | c     | 11 | b     | 12 | d     |
| 13 | d     | 14 | b     | 15 | a     |
