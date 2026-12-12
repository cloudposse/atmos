# Atmos Certified Associate (ACA-001) - Practice Exam 1 - Full Exam Simulation (60 Questions)

## Exam Information

- **Time Limit:** 90 minutes
- **Passing Score:** 700/1000
- **Question Count:** 60
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO)
> require two answers. Correct answers are in **bold** and marked with <-.

<!-- DRAFT: questions 1-10 written and verified on 2026-12-11; 50 to go. -->

---

### Question 1
<!-- objective: 2.2 fixture: q0001 -->

The manifest `catalog/vpc/defaults.yaml` sets `nat_gateway_enabled: true` in the `vars` of the `vpc` component.
The stack manifest `deploy/dev.yaml` imports it and sets the same variable for the same component:

```yaml
import:
  - catalog/vpc/defaults
vars:
  stage: dev
components:
  terraform:
    vpc:
      vars:
        nat_gateway_enabled: false
```

What value does `atmos describe component vpc -s dev` show for `nat_gateway_enabled`?

- a) `true`, because values from imported manifests take precedence
- b) An error, because the variable is defined in two manifests
- **c) `false`, because the stack's own value is merged after the import** <-
- d) `true`, because the first definition of a variable wins

> **Explanation:** Atmos deep-merges the imported manifests first, in order, and then the importing manifest, so the
> value set in the stack itself wins. Imports do not take precedence over the importing file, a key defined in two
> manifests is merged rather than rejected, and a later definition overrides an earlier one.

---

### Question 2
<!-- objective: 4.2 -->

Which TWO commands print the final, deep-merged configuration of the `vpc` component? (Select TWO)

- **a) `atmos describe component vpc -s dev`** <-
- b) `atmos validate component vpc -s dev --schema-type jsonschema`
- c) `atmos vendor pull --component vpc`
- **d) `atmos describe stacks --components vpc`** <-
- e) `atmos list workflows`

> **Explanation:** The describe component command prints one component's merged configuration in one stack, and the
> describe stacks command prints the merged configuration of every stack, filtered here to one component. Validating
> a component checks its configuration against a schema without printing it, vendoring downloads component sources,
> and listing workflows reads workflow files.

---

### Question 3
<!-- objective: 3.3 fixture: q0003 -->

A stack defines two abstract components and a real component that inherits from both:

```yaml
components:
  terraform:
    ec2/base:
      metadata:
        type: abstract
      vars:
        instance_type: t3.small
    ec2/large:
      metadata:
        type: abstract
      vars:
        instance_type: m5.large
    ec2:
      metadata:
        component: ec2
        inherits: [ec2/base, ec2/large]
```

What is the value of `instance_type` for `ec2`?

- **a) `m5.large`** <-
- b) `t3.small`
- c) An error, because two inherited components set `instance_type`
- d) No value, because abstract components are not merged into real ones

> **Explanation:** Atmos merges the components in `metadata.inherits` in order, so a later entry overrides an earlier
> one, and `ec2/large` comes after `ec2/base`. The first entry does not win, two inherited components setting the
> same key is normal and not an error, and abstract components exist precisely to be inherited.

---

### Question 4
<!-- objective: 2.2 fixture: q0004 -->

An imported catalog manifest sets `allowed_cidrs: [10.0.0.0/16, 10.1.0.0/16]` for the `vpc` component. The stack
manifest that imports it sets `allowed_cidrs: [10.2.0.0/16]` for the same component. The project does not change the
list merge strategy. What does `atmos describe component vpc -s dev` show for `allowed_cidrs`?

- a) `[10.0.0.0/16, 10.1.0.0/16, 10.2.0.0/16]`
- **b) `[10.2.0.0/16]`** <-
- c) `[10.0.0.0/16, 10.1.0.0/16]`
- d) `[10.2.0.0/16, 10.0.0.0/16, 10.1.0.0/16]`

> **Explanation:** Maps are deep-merged, but with the default list merge strategy (`replace`) a list from a later
> manifest replaces the earlier list as a whole. Appending the new entry or prepending it would need the `append`
> strategy or a merge function, and the imported list does not survive because the stack's own value is merged last.

---

### Question 5
<!-- objective: 1.3 fixture: q0005 -->

A project sets `stacks.name_template: "{{ .vars.tenant }}-{{ .vars.stage }}"` in `atmos.yaml`. The manifest
`stacks/deploy/plat/dev.yaml` sets `tenant: plat`, `stage: dev` and `region: us-east-2` in its global `vars`. Which
argument selects this stack in `atmos terraform plan vpc`?

- a) `-s dev`
- b) `-s plat/dev`
- c) `-s deploy/plat/dev`
- **d) `-s plat-dev`** <-

> **Explanation:** The stack name comes from the name template, which renders the `tenant` and `stage` variables with a
> hyphen between them. The stage alone is only part of the name, and the folder path of the manifest is not the stack
> name when a name template is configured.

---

### Question 6
<!-- objective: 3.2 fixture: q0006 -->

The components base path in `atmos.yaml` is `components/terraform`. A stack defines `vpc-primary` and `vpc-backup`,
and both set `metadata.component: vpc`. Which Terraform root module folder does Atmos run for
`atmos terraform plan vpc-primary -s dev`?

- **a) `components/terraform/vpc`** <-
- b) `components/terraform/vpc-primary`
- c) `components/terraform/vpc-primary/vpc`
- d) `components/vpc`

> **Explanation:** The `metadata.component` key names the Terraform folder under the components base path, so both
> stack components run the same root module with different variables. The stack component name is only the
> instance name and is never added to the folder path, and the folder is resolved under the configured base path
> `components/terraform`, not directly under `components`.

---

### Question 7
<!-- objective: 2.4 fixture: q0007 -->

A stack manifest contains this configuration:

```yaml
vars:
  stage: dev
  region: us-east-1
terraform:
  vars:
    region: us-east-2
components:
  terraform:
    vpc:
      vars:
        cidr_block: 10.0.0.0/16
```

What is the value of `region` for the `vpc` component?

- a) `us-east-1`, the value in the global `vars` section
- **b) `us-east-2`, the value in the `terraform.vars` section** <-
- c) Both values, combined into a list by the deep merge
- d) No value, because `vpc` does not set `region` itself

> **Explanation:** Atmos merges the global section first, then the section of the component type, then the
> component's own section, so the `terraform.vars` value overrides the global one. The deep merge never combines two
> scalar values into a list, and a component inherits variables from the global and component-type sections without
> setting them itself.

---

### Question 8
<!-- objective: 4.1 -->

A team runs `atmos terraform apply vpc -s dev` and is asked to approve the plan. Which command plans and applies the
same component in one step without asking for approval?

- a) `atmos terraform plan vpc -s dev --apply`
- b) `atmos terraform apply vpc -s dev --skip-plan`
- **c) `atmos terraform deploy vpc -s dev`** <-
- d) `atmos terraform init vpc -s dev --deploy`

> **Explanation:** The deploy subcommand combines plan and apply and adds `-auto-approve` to `terraform apply`. The plan
> subcommand has no flag that applies the plan, apply has no option that skips planning, and init only prepares the
> working directory.

---

### Question 9
<!-- objective: 6.3 -->

A component needs an output of another component, whose state is in an S3 backend. The team wants the fastest
lookup, without initializing Terraform or downloading providers. Which YAML function should it use?

- a) `!terraform.output`, which runs `terraform output` in the other component
- b) `!include`, which loads the state file of the other component as YAML
- c) `!exec`, which runs a shell command such as `terraform output -json`
- **d) `!terraform.state`** <-

> **Explanation:** The `!terraform.state` function reads outputs directly from the configured backend without
> initializing Terraform, which makes it the fastest option. The `!terraform.output` function has to initialize and run
> Terraform, `!include` reads local or remote files rather than backend state, and running Terraform through `!exec`
> needs an initialized working directory as well.

---

### Question 10
<!-- objective: 5.3 fixture: q0010 -->

A team wants every engineer to run `atmos hello`, which prints a greeting. Where is this custom command defined?

- **a) In `atmos.yaml`, as an entry under `commands`** <-
- b) In a stack manifest, under `settings.commands`
- c) In a workflow manifest, under `workflows`
- d) In `vendor.yaml`, under `spec.commands`

> **Explanation:** Custom commands are entries in the `commands` section of the Atmos CLI configuration. The `settings`
> section of a stack is data passed to integrations, a workflow manifest defines workflows that run with `atmos
> workflow`, and the vendor manifest lists sources to download.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c      | 2 | a,d    | 3 | a      |
| 4 | b      | 5 | d      | 6 | a      |
| 7 | b      | 8 | c      | 9 | d      |
| 10 | a     |   |        |   |        |
