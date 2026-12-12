# Atmos Certified Associate (ACA-001) - Practice Exam 1 - Full Exam Simulation (60 Questions)

## Exam Information

- **Time Limit:** 90 minutes
- **Passing Score:** 700/1000
- **Question Count:** 60
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO)
> require two answers. Correct answers are in **bold** and marked with <-.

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

### Question 11
<!-- objective: 2.1 fixture: q0011 -->

The `eks` component is configured by two catalog manifests. `catalog/eks/defaults.yaml` sets
`kubernetes_version: "1.29"` and `node_count: 2`, and `catalog/eks/upgrade.yaml` sets `kubernetes_version: "1.31"`.
The stack manifest `deploy/staging.yaml` does not set the version itself:

```yaml
import:
  - catalog/eks/upgrade
  - catalog/eks/defaults
vars:
  namespace: acme
  stage: staging
```

What does `atmos describe component eks -s staging` show for `kubernetes_version`?

- a) `"1.31"`, because the first import in the list has the highest priority
- **b) `"1.29"`, because each import is merged on top of the imports listed before it** <-
- c) An error, because two imported manifests set the same variable
- d) `"1.31"`, because Atmos sorts the imports by name before merging them

> **Explanation:** Atmos merges the imports in the order they are listed, so each import overrides the ones before
> it, and `catalog/eks/defaults` comes last here. The first import does not win, imports are not re-sorted by file
> name, and two imports that set the same key are merged rather than rejected.

---

### Question 12
<!-- objective: 1.2 -->

The CLI configuration file is `/repo/config/atmos.yaml`:

```yaml
base_path: ".."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
```

An engineer runs `atmos list stacks --config-path /repo/config` from `/home/dev`. Where does Atmos look for the
stack manifests?

- a) In `/home/dev/stacks`, because relative paths start from the working directory
- b) In `/repo/config/stacks`, because the stacks path ignores the global base path
- **c) In `/repo/stacks`, because `..` is resolved from the folder that holds `atmos.yaml`** <-
- d) In `/stacks`, because `..` is resolved from the parent of the working directory

> **Explanation:** A `base_path` of `.` or `..` is relative to the folder of the configuration file, so `..` means
> `/repo`, and `stacks.base_path` is joined to the global base path. The working directory does not anchor these
> paths, the stacks path is not independent when a global base path is set, and `..` is never taken from the working
> directory's parent.

---

### Question 13
<!-- objective: 3.4 -->

In the `prod` stack, the `rds` component sets `metadata.locked: true`. Which THREE commands does Atmos refuse to
run for `rds` in `prod`? (Select THREE)

- a) `atmos terraform plan rds -s prod`
- **b) `atmos terraform apply rds -s prod`** <-
- **c) `atmos terraform deploy rds -s prod`** <-
- d) `atmos describe component rds -s prod`
- **e) `atmos terraform destroy rds -s prod`** <-
- f) `atmos terraform output rds -s prod`

> **Explanation:** A locked component cannot be modified, so Atmos rejects the subcommands that change
> infrastructure or state, such as apply, deploy and destroy. A plan only previews changes and is still allowed,
> describe component only reads the stack configuration, and output reads existing values without changing them.

---

### Question 14
<!-- objective: 2.6 fixture: q0014 -->

The catalog manifest `catalog/rds.yaml` defines a local:

```yaml
locals:
  engine_version: "16.3"
components:
  terraform:
    rds:
      vars:
        engine_version: "{{ .locals.engine_version }}"
```

The stack manifest `deploy/dev.yaml` imports it and sets
`parameter_group: "pg-{{ .locals.engine_version }}"` in the `vars` of `rds`. What does
`atmos describe component rds -s dev` show?

- **a) `engine_version` is `16.3`, and `parameter_group` is `pg-<no value>`** <-
- b) Both values are empty, because locals are allowed only in the stack file
- c) `engine_version` is `16.3`, and `parameter_group` is `pg-16.3`
- d) The command fails, because `dev.yaml` uses a local that it does not define

> **Explanation:** Locals are file-scoped: the catalog template sees its own local, but the importing stack cannot
> see the locals of the files it imports, so its template renders the missing value as `<no value>`. Locals are not
> merged across imports like `vars`, they can be defined in any manifest, and the missing reference does not stop the
> command. Use `vars` to share a value across files.

---

### Question 15
<!-- objective: 6.1 fixture: q0015 -->

Neither `DB_PORT` nor `RDS_BACKUP_WINDOW` is set in the shell that runs Atmos. The `staging` stack contains:

```yaml
env:
  DB_PORT: "6432"
components:
  terraform:
    rds:
      vars:
        port: !env DB_PORT 5432
        backup_window: !env RDS_BACKUP_WINDOW 03:00-04:00
```

What values do `port` and `backup_window` get?

- a) `port` is `5432`, and `backup_window` is an empty string
- b) `port` is `5432`, and `backup_window` is `03:00-04:00`
- c) `port` is an empty string, and `backup_window` is `03:00-04:00`
- **d) `port` is `6432`, and `backup_window` is `03:00-04:00`** <-

> **Explanation:** The `!env` function looks first in the component's merged `env` section, then in the process
> environment, and uses the default only when the variable is found in neither. `DB_PORT` is defined in the stack's
> `env` section, so it resolves to `6432`, and `RDS_BACKUP_WINDOW` exists nowhere, so it gets its default. An empty
> string is the result only when no default is given.

---

### Question 16
<!-- objective: 4.3 -->

An engineer wants the names of all stacks that deploy the `eks` component. Which command prints them?

- **a) `atmos list stacks --component eks`** <-
- b) `atmos list components --stack eks`
- c) `atmos describe component eks --stack all`
- d) `atmos vendor list --component eks`

> **Explanation:** The list stacks command with the component filter prints only the stacks that contain `eks`.
> Listing components with a stack filter expects a stack name, describe component needs one real stack, and the
> vendor list command shows the sources in the vendor manifest.

---

### Question 17
<!-- objective: 3.6 fixture: q0017 -->

The stack name template is `{{ .vars.stage }}`, and the `staging` stack contains:

```yaml
components:
  terraform:
    eks:
      vars:
        node_count: 3
    vpc/egress:
      metadata:
        component: vpc
      vars:
        cidr_block: 10.20.0.0/16
```

Which Terraform workspaces does Atmos use for the two components?

- a) `staging` for both, because both components are in the same stack
- b) `staging-eks` for `eks`, and `staging-vpc` for `vpc/egress`
- **c) `staging` for `eks`, and `staging-vpc-egress` for `vpc/egress`** <-
- d) `eks` for `eks`, and `vpc-egress` for `vpc/egress`

> **Explanation:** By default the workspace is the stack name. When an Atmos component points to a differently named
> Terraform folder with `metadata.component`, Atmos appends the component name, with `/` replaced by `-`, so that
> several instances of one folder keep separate state. Sharing one workspace would mix their states, the Terraform
> folder name is not what is appended, and the stack name is never dropped.

---

### Question 18
<!-- objective: 1.1 -->

A platform team adopts Atmos for `vpc`, `eks` and `rds` in `dev`, `staging` and `prod`. Which TWO statements
describe how Atmos separates components from stacks? (Select TWO)

- **a) One Terraform root module per component is reused by every stage that deploys it** <-
- b) Each stage gets its own copy of the Terraform code, with its values hardcoded in place
- **c) Stack manifests hold the stage-specific values, such as CIDR blocks and node counts** <-
- d) Stack manifests contain Terraform resource blocks that Atmos renders into `.tf` files
- e) Each component imports the stack manifests that configure it with an `import` block

> **Explanation:** Components are generic root modules written once, and stacks are YAML that supply the values for
> each environment. Copying code per stage is what Atmos avoids, stacks hold configuration rather than resource
> blocks, and the dependency runs the other way: stacks reference components, components never import stacks.

---

### Question 19
<!-- objective: 2.5 fixture: q0019 -->

Two team manifests are imported into the `prod` stack. `teams/network.yaml` imports `catalog/vpc`, and
`teams/data.yaml` contains:

```yaml
import:
  - catalog/rds
overrides:
  vars:
    owner: data-team
```

The stack manifest `deploy/prod.yaml` imports `teams/network` and `teams/data` and sets `owner: platform-team` in its
global `vars`. What `owner` values do the components get?

- a) `data-team` for both, because overrides have the highest merge priority
- b) `platform-team` for both, because the top-level stack is merged last
- **c) `platform-team` for `vpc`, and `data-team` for `rds`** <-
- d) `data-team` for `vpc`, and `platform-team` for `rds`

> **Explanation:** An `overrides` section applies only to the components defined in its own manifest and that
> manifest's imports, and there it wins over regular `vars`. So `rds` gets `data-team`, while `vpc`, which comes from
> the other team's manifest, keeps the global value. Overrides do not leak into other manifests, and the global value
> does not beat an override.

---

### Question 20
<!-- objective: 5.2 -->

A workflow manifest `eks.yaml` contains:

```yaml
workflows:
  deploy-eks:
    stack: dev
    steps:
      - command: terraform plan eks
      - command: terraform apply eks -auto-approve
```

An engineer runs `atmos workflow deploy-eks -f eks --stack staging`. In which stack do the steps run?

- a) `dev` for both steps, because the workflow's own stack wins over flags
- b) `dev` for the plan step, and `staging` for the apply step
- **c) `staging` for both steps, because the command-line flag wins** <-
- d) Neither, because the stack is set in two places and the run fails

> **Explanation:** The stack of a workflow step is resolved from lowest to highest priority: a stack in the step
> command, the workflow-level `stack`, a step-level `stack`, and finally the `--stack` flag. The flag therefore
> applies to every step. The workflow-level value is only a default, and setting the stack in two places is normal.

---

### Question 21
<!-- objective: 3.5 fixture: q0021 -->

The manifest `orgs/acme/_defaults.yaml` contains:

```yaml
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: acme-tfstate
      region: us-east-1
      encrypt: true
```

The `prod` stack imports it and sets `terraform.backend.s3.bucket: acme-prod-tfstate`. Which S3 backend
settings does the `rds` component get in `prod`?

- a) Only `bucket: acme-prod-tfstate`, because the stack replaces the whole map
- **b) `bucket: acme-prod-tfstate`, with `region` and `encrypt` kept from the defaults** <-
- c) `bucket: acme-tfstate`, because backend settings cannot be overridden
- d) Both bucket names, because Atmos turns conflicting values into a list

> **Explanation:** The `backend` section is deep-merged like other sections, so the stack overrides only the bucket and
> keeps the other keys from the imported defaults. A nested map is not replaced as a whole, backend settings can be
> overridden at any level, and the deep merge never turns two scalars into a list.

---

### Question 22
<!-- objective: 4.4 -->

After a refactor, the `vpc` component of the `prod` stack is defined in two top-level manifests,
`deploy/prod.yaml` and `deploy/prod-network.yaml`, with different `cidr_block` values. Which command reports this
misconfiguration without running Terraform?

- a) `atmos terraform validate vpc -s prod`
- b) `atmos list components --stack prod`
- **c) `atmos validate stacks`** <-
- d) `atmos describe affected --stack prod`

> **Explanation:** The validate stacks command checks every manifest and reports a component that is defined
> differently in more than one top-level manifest of the same stack. Terraform validate checks the HCL of the root
> module, the list command only prints component names, and describe affected compares Git revisions.

---

### Question 23
<!-- objective: 1.4 -->

The `atmos.yaml` file is at the root of the Git repository `/repo`. An engineer changes to
`/repo/components/terraform/eks` and runs `atmos terraform plan eks -s dev`, with no configuration flags or `ATMOS_*`
variables. How does Atmos find its configuration?

- **a) It finds `/repo/atmos.yaml` through the Git root or by searching parent folders** <-
- b) It fails, because `atmos.yaml` must be in the current working directory
- c) It reads `~/.atmos/atmos.yaml` first, because the home folder wins over the repository
- d) It uses its built-in defaults, because it never looks outside the current folder

> **Explanation:** When the current folder has no `atmos.yaml`, Atmos checks the Git repository root and searches the
> parent folders, so it can run from any subfolder. A configuration in the current folder is optional, the home
> folder has a lower priority than the repository, and the built-in defaults apply only when no file is found.

---

### Question 24
<!-- objective: 2.3 fixture: q0024 -->

In `dev`, the `eks` component needs the Terraform input variable `node_count` set to `2`, and the Terraform process
needs the environment variable `AWS_PROFILE` set to `acme-dev`. Which configuration does this?

- a)
```yaml
components:
  terraform:
    eks:
      vars:
        node_count: 2
        AWS_PROFILE: acme-dev
```
- b)
```yaml
components:
  terraform:
    eks:
      settings:
        node_count: 2
      env:
        AWS_PROFILE: acme-dev
```
- c)
```yaml
components:
  terraform:
    eks:
      env:
        node_count: 2
      vars:
        AWS_PROFILE: acme-dev
```
- **d)** <-
```yaml
components:
  terraform:
    eks:
      vars:
        node_count: 2
      env:
        AWS_PROFILE: acme-dev
```

> **Explanation:** The `vars` section becomes the Terraform input variables, and the `env` section sets environment
> variables for the Terraform process. A profile placed in `vars` becomes a Terraform variable, values in `settings`
> are not passed to Terraform, and swapping the two sections inverts both results.

---

### Question 25
<!-- objective: 6.4 fixture: q0025 -->

The catalog manifest `catalog/vpc.yaml` contains:

```yaml
vars:
  stage: dev
components:
  terraform:
    vpc:
      vars:
        name: "{{ .vars.namespace }}-{{ .vars.stage }}-vpc"
```

The stack manifest `deploy/prod.yaml` imports it and sets `namespace: acme` and `stage: prod` in its global `vars`.
What is the value of `name` for `vpc` in `prod`?

- a) `acme-dev-vpc`, because the template runs when the catalog file is read
- **b) `acme-prod-vpc`** <-
- c) The literal text `{{ .vars.namespace }}-{{ .vars.stage }}-vpc`
- d) `-dev-vpc`, because `namespace` is not defined in the catalog file

> **Explanation:** Go templates in stack manifests are rendered in the last phase, after the imports are deep-merged,
> so they see the final values of the component. The catalog's own `stage` value has already been overridden by then,
> the template is not left as literal text because templating is enabled, and a value defined in another file is
> available after the merge.

---

### Question 26
<!-- objective: 3.7 -->

The team must build golden machine images for the `eks` worker nodes, with the build settings for each stage kept
in Atmos stacks. Which component type fits this job?

- **a) A Packer component in `components/packer`** <-
- b) A Helmfile component in `components/helmfile`
- c) An Ansible component in `components/ansible`
- d) A Terraform component in `components/terraform`

> **Explanation:** Packer components build machine images from templates, with variables from the stack. Helmfile
> components deploy Helm releases to Kubernetes, Ansible components run playbooks against existing hosts, and
> Terraform components provision cloud resources rather than building images.

---

### Question 27
<!-- objective: 4.5 -->

A CI job runs in `/build`, and the infrastructure repository with its `atmos.yaml` is checked out in `/work/infra`.
Which global flag makes Atmos act exactly as if the job had run `cd /work/infra` first?

- a) `--base-path /work/infra`
- b) `--config-path /work/infra`
- c) `--workflows-dir /work/infra`
- **d) `--chdir /work/infra`** <-

> **Explanation:** The `--chdir` flag (`-C`) changes the process working directory before Atmos loads its
> configuration, like running `cd`. The `--base-path` flag only sets a path prefix and keeps the working directory,
> `--config-path` only says where to read `atmos.yaml`, and `--workflows-dir` belongs to the workflow command.

---

### Question 28
<!-- objective: 5.1 -->

The `vendor.yaml` manifest contains:

```yaml
apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  sources:
    - component: vpc
      source: github.com/acme/terraform-aws-vpc.git?ref={{.Version}}
      version: 2.1.0
      targets:
        - components/terraform/vpc
      tags: [networking]
```

Which TWO statements are true? (Select TWO)

- **a) `atmos vendor pull --tags networking` pulls this source** <-
- b) `atmos terraform plan vpc -s dev` pulls this source before every plan
- **c) Atmos replaces `{{.Version}}` in the source with `2.1.0`** <-
- d) The `targets` folder must be the folder that holds `vendor.yaml`
- e) `atmos vendor pull` needs `--stack` to choose the sources to pull

> **Explanation:** The tags filter pulls only the sources that declare a matching tag, and the `{{.Version}}`
> placeholder is filled from the source's `version`. A vendor manifest is used by `atmos vendor pull`, not by every
> plan, targets can be any relative or absolute path, and without flags the pull command processes every source.

---

### Question 29
<!-- objective: 2.2 fixture: q0029 -->

The catalog manifest `catalog/rds.yaml` contains:

```yaml
vars:
  tags:
    Namespace: acme
    ManagedBy: atmos
components:
  terraform:
    rds:
      vars:
        tags:
          Service: database
```

The stack manifest `deploy/prod.yaml` imports it and sets `tags: {Stage: prod, ManagedBy: platform}` in its global
`vars`. What is the value of `tags` for `rds` in `prod`?

- a) `{Service: database}`, because a component map replaces the global maps
- b) `{Stage: prod, ManagedBy: platform}`, because the stack's own map wins
- c) `{Namespace: acme, ManagedBy: atmos, Service: database, Stage: prod}`
- **d) `{Namespace: acme, ManagedBy: platform, Service: database, Stage: prod}`** <-

> **Explanation:** Maps are deep-merged key by key: the global maps of the catalog and the stack are merged, with the
> stack's `ManagedBy` overriding the catalog's, and the component-level map adds `Service`. No map replaces another as
> a whole, and the imported `ManagedBy: atmos` loses because the importing stack is merged after its import.

---

### Question 30
<!-- objective: 1.5 -->

The team wants every engineer and CI job that runs Atmos components to use Terraform 1.9.8, installed by the Atmos
toolchain. Where do they pin this version?

- a) In `atmos.yaml`, as `version.use: 1.9.8`
- b) In `vendor.yaml`, as a source with `version: 1.9.8`
- c) In each stack manifest, as `vars.terraform_version: 1.9.8`
- **d) In `.tool-versions`, as the line `terraform 1.9.8`** <-

> **Explanation:** The toolchain reads tool versions from the asdf-compatible `.tool-versions` file, and Atmos can
> install the pinned Terraform for component runs or with `atmos toolchain install`. The `version.use` setting pins
> the Atmos CLI itself, vendor sources copy code into the repository, and a stack variable is only an input to the
> Terraform module.

---

### Question 31
<!-- objective: 3.1 -->

In Atmos, what is a Terraform component?

- **a) A Terraform root module in its own folder under the Terraform components base path** <-
- b) A child module that Atmos calls from a generated `module` block for each stack
- c) A section of a stack manifest that holds the Terraform variables for one stage
- d) A `vendor.yaml` entry that downloads the Terraform providers used by a stack

> **Explanation:** A Terraform component is a root module, a folder of `.tf` files under
> `components.terraform.base_path`, that Atmos runs with values from the stacks. Atmos does not wrap it as a child
> module, the stack section only configures the component, and vendor entries copy source code rather than define
> components.

---

### Question 32
<!-- objective: 2.4 fixture: q0032 -->

The `dev` stack contains:

```yaml
vars:
  namespace: acme
  stage: dev
terraform:
  vars:
    region: us-east-2
components:
  terraform:
    eks:
      vars:
        node_count: 2
  helmfile:
    ingress-nginx:
      vars:
        replicas: 2
```

Which variables does the Helmfile component `ingress-nginx` get?

- a) `namespace`, `stage`, `region` and `replicas`
- b) Only `replicas`, because global `vars` apply only to Terraform
- **c) `namespace`, `stage` and `replicas`** <-
- d) `region` and `replicas`, because `terraform.vars` applies to every type

> **Explanation:** Global `vars` apply to every component in the stack, while `terraform.vars` applies only to
> Terraform components, so the Helmfile component gets the global values and its own. The `region` value does not
> reach Helmfile components, and global values are not limited to one component type.

---

### Question 33
<!-- objective: 4.1 -->

An engineer must pass the Terraform flag `-refresh=false` to a plan of `vpc` in `dev`. Which command does this?

- a) `atmos terraform plan vpc -s dev --args=-refresh=false`
- **b) `atmos terraform plan vpc -s dev -- -refresh=false`** <-
- c) `atmos terraform plan -refresh=false -- vpc -s dev`
- d) `atmos terraform plan vpc -s dev --native -refresh=false`

> **Explanation:** Arguments after the double dash `--` are passed unchanged to Terraform, after the Atmos component
> and stack arguments. Atmos has no `--args` or `--native` flag for this, and placing the component and stack after
> the double dash would send them to Terraform instead of Atmos.

---

### Question 34
<!-- objective: 6.2 fixture: q0034 -->

The file `config/rds-sizes.yaml` sits under the base path:

```yaml
dev:
  instance_class: db.t4g.medium
prod:
  instance_class: db.r6g.xlarge
```

Which value of `instance_class` in the `prod` stack sets it to `db.r6g.xlarge`?

- a) `!include.raw config/rds-sizes.yaml .prod.instance_class`
- b) `!include config/rds-sizes.yaml`
- **c) `!include config/rds-sizes.yaml .prod.instance_class`** <-
- d) `!template config/rds-sizes.yaml .prod.instance_class`

> **Explanation:** The `!include` function parses a YAML file and accepts a YQ expression that selects one value from
> it. The raw variant always returns the whole file as text and does not support YQ expressions, `!include` without
> an expression inserts the whole map, and `!template` renders a template value rather than reading a file.

---

### Question 35
<!-- objective: 2.1 fixture: q0035 -->

The stacks base path is `stacks`. The manifest `stacks/deploy/prod/us-east-2.yaml` must import
`stacks/deploy/prod/_defaults.yaml`. Which TWO import entries work? (Select TWO)

- **a) `./_defaults`** <-
- b) `_defaults`
- **c) `deploy/prod/_defaults`** <-
- d) `prod/_defaults`
- e) `stacks/deploy/prod/_defaults`

> **Explanation:** An import that starts with `./` or `../` is relative to the importing file, and any other import
> is relative to the stacks base path, so both forms point to the same file. A bare `_defaults` or `prod/_defaults`
> is looked up from the stacks base path, and adding `stacks/` repeats the base path.

---

### Question 36
<!-- objective: 3.3 -->

The `dev` stack defines an abstract component and a real one:

```yaml
components:
  terraform:
    eks/defaults:
      metadata:
        type: abstract
      vars:
        kubernetes_version: "1.31"
    eks:
      metadata:
        inherits: [eks/defaults]
```

What happens when an engineer runs `atmos terraform plan eks/defaults -s dev`?

- a) Atmos plans `components/terraform/eks/defaults` with the inherited variables
- **b) Atmos stops with an error, because abstract components cannot be planned or applied** <-
- c) Atmos plans `eks` instead, because it is the real component that inherits it
- d) Atmos skips the component without an error, as it does for disabled components

> **Explanation:** An abstract component exists only to be inherited, so Atmos refuses to plan, apply or deploy it.
> It never maps the abstract name to a folder, never substitutes another component, and a silent skip is the
> behavior of `metadata.enabled: false`, not of abstract components.

---

### Question 37
<!-- objective: 4.2 -->

An engineer needs only the `vars` of the `rds` component in every stack, in one output. Which command prints
this?

- a) `atmos describe component rds --sections vars`
- **b) `atmos describe stacks --components rds --sections vars`** <-
- c) `atmos list stacks --component rds --format json`
- d) `atmos describe stacks --component-types rds --sections vars`

> **Explanation:** The describe stacks command covers every stack, `--components` filters it to `rds`, and `--sections`
> keeps only the `vars` section. Describe component needs a single stack and has no sections filter, list stacks
> prints only stack names, and `--component-types` expects a type such as `terraform`, not a component name.

---

### Question 38
<!-- objective: 1.3 fixture: q0038 -->

The `stacks` section of `atmos.yaml` contains:

```yaml
stacks:
  base_path: stacks
  included_paths:
    - "deploy/**/*"
  name_template: "{{ .vars.namespace }}-{{ .vars.stage }}"
```

The file `deploy/_defaults.yaml` sets `namespace: acme`, and `deploy/dev.yaml`, `deploy/staging.yaml` and
`deploy/prod.yaml` import it and set `stage`. Now `atmos list stacks` fails with `map has no entry for key "stage"`
in `deploy/_defaults`. What is the fix?

- a) Replace `name_template` with `name_pattern: "{namespace}-{stage}"`
- b) Add `stage: defaults` to the `vars` of `deploy/_defaults.yaml`
- c) Remove the import of `deploy/_defaults` from the three stack files
- **d) Add a glob that matches `_defaults.yaml` to `stacks.excluded_paths`** <-

> **Explanation:** The included path also matches `_defaults.yaml`, so Atmos treats it as a top-level stack and
> cannot build its name. Excluding the file keeps it importable but stops it from being a stack. A name pattern needs
> the same variables, a fake stage would create an extra stack, and removing the imports drops the shared defaults.

---

### Question 39
<!-- objective: 2.6 fixture: q0039 -->

A stack manifest defines these locals and uses one of them:

```yaml
locals:
  cluster_name: "{{ .locals.prefix }}-{{ .locals.tier }}"
  prefix: "{{ .locals.namespace }}-prod"
  namespace: acme
  tier: platform
components:
  terraform:
    eks:
      vars:
        cluster_name: "{{ .locals.cluster_name }}"
```

What is the value of `cluster_name` for `eks`?

- a) An error, because `cluster_name` uses locals declared after it
- b) `-prod-platform`, because `namespace` is resolved after `prefix`
- **c) `acme-prod-platform`** <-
- d) The literal text `{{ .locals.prefix }}-{{ .locals.tier }}`

> **Explanation:** Atmos builds a dependency graph of the locals and resolves them in dependency order, whatever the
> order in the file. Declaring a local after its use is not an error, no local is resolved before the locals it
> depends on, and the template is rendered rather than kept as text.

---

### Question 40
<!-- objective: 6.1 fixture: q0040 -->

The `eks` component in `dev` sets:

```yaml
availability_zones: !exec echo '["us-east-2a", "us-east-2b"]'
```

What does `atmos describe component eks -s dev` show for `availability_zones`?

- **a) A list with the two zones `us-east-2a` and `us-east-2b`** <-
- b) One string that contains the JSON text of the list
- c) An error, because `!exec` can only return plain strings
- d) An empty value, because `!exec` runs only during Terraform commands

> **Explanation:** When the output of an `!exec` command is JSON, Atmos decodes it into the matching YAML type, so a
> JSON array becomes a list. The result is not kept as a string, complex types are supported when they are
> JSON-encoded, and the function runs during stack processing, including `describe`.

---

### Question 41
<!-- objective: 4.3 fixture: q0041 -->

The `prod` stack contains:

```yaml
components:
  terraform:
    eks/defaults:
      metadata:
        type: abstract
    eks:
      metadata:
        inherits: [eks/defaults]
    rds:
      vars:
        engine: postgres
    vpc:
      metadata:
        enabled: false
```

Which components does `atmos list components -s prod` print?

- **a) `eks`, `rds` and `vpc`** <-
- b) `eks/defaults`, `eks`, `rds` and `vpc`
- c) `eks` and `rds`
- d) `eks/defaults`, `eks` and `rds`

> **Explanation:** The list components command hides abstract components unless asked for them, and it still lists a
> disabled component, which can be filtered with `--enabled`. Listing `eks/defaults` would need `--abstract` or
> `--type all`, and dropping `vpc` would need an explicit enabled filter.

---

### Question 42
<!-- objective: 3.5 fixture: q0042 -->

The `prod` stack sets `terraform.backend_type: s3` with a bucket and a region, and defines `rds/primary` and
`rds/replica`, both with `metadata.component: rds`. Neither sets `workspace_key_prefix`. What is the
`workspace_key_prefix` in the backend of `rds/replica`?

- **a) `rds`, taken from `metadata.component`** <-
- b) `rds-replica`, taken from the Atmos component name
- c) `prod-rds-replica`, taken from the stack and component
- d) `replica`, taken from the last part of the component name

> **Explanation:** For an S3 backend, Atmos sets the key prefix from `metadata.name` if present, otherwise from
> `metadata.component`, and only then from the Atmos component name. Both instances share the `rds` prefix and keep
> separate state through their workspaces, `prod-rds-primary` and `prod-rds-replica`, so the prefix is neither the
> instance name nor a stack-based name.

---

### Question 43
<!-- objective: 1.2 -->

Which TWO set the Atmos base path for a single run, without editing `atmos.yaml`? (Select TWO)

- **a) The `--base-path` global flag** <-
- b) The `--config-path` global flag
- **c) The `ATMOS_BASE_PATH` environment variable** <-
- d) The `ATMOS_CLI_CONFIG_PATH` environment variable
- e) The `ATMOS_STACKS_BASE_PATH` environment variable

> **Explanation:** The base path can be set with the `--base-path` flag or the `ATMOS_BASE_PATH` variable, which take
> precedence over the file. `ATMOS_STACKS_BASE_PATH` sets only the stacks folder, while the `--config-path` flag and
> `ATMOS_CLI_CONFIG_PATH` tell Atmos where to find `atmos.yaml` and leave the base path as the file sets it.

---

### Question 44
<!-- objective: 5.3 fixture: q0044 -->

A custom command in `atmos.yaml` takes a positional argument and a flag:

```yaml
commands:
  - name: kubeconfig
    description: Print the kubeconfig command for a cluster.
    arguments:
      - name: cluster
        description: Name of the EKS cluster
    flags:
      - name: region
        shorthand: r
        description: AWS region of the cluster
        default: us-east-2
    steps:
      - "echo aws eks update-kubeconfig ..."
```

Which text completes the step so that it uses both inputs?

- **a) `--name {{ .Arguments.cluster }} --region {{ .Flags.region }}`** <-
- b) `--name {{ .Args.cluster }} --region {{ .Flags.region }}`
- c) `--name {{ .Arguments.cluster }} --region {{ .Opts.region }}`
- d) `--name {{ .vars.cluster }} --region {{ .env.REGION }}`

> **Explanation:** Custom command steps are Go templates, where arguments are read from `.Arguments` and flags from
> `.Flags`. There is no `.Args` or `.Opts` object for command inputs, and `.vars` and `.env` are not filled from
> the command line.

---

### Question 45
<!-- objective: 2.3 -->

Which section of a component tells Atmos which Terraform folder to use and which components to inherit from, and
is never passed to Terraform as input?

- a) `vars`, the input variables of the component
- b) `settings`, the free-form integration settings
- c) `env`, the environment of the Terraform process
- **d) `metadata`** <-

> **Explanation:** The `metadata` section controls how Atmos treats the component, with keys such as `component`,
> `inherits`, `type` and `enabled`. The `vars` section becomes Terraform inputs, `settings` holds data for
> integrations and templates, and `env` sets environment variables for the process.

---

### Question 46
<!-- objective: 4.4 fixture: q0046 -->

Which TWO problems does `atmos validate stacks` report? (Select TWO)

- **a) An `import` entry that points to a manifest that does not exist** <-
- b) A `metadata.component` value that names a Terraform folder that does not exist
- **c) A `vars` section written as a YAML list instead of a map** <-
- d) A Terraform variable in `variables.tf` that has no description
- e) An S3 state bucket in `backend` that has not been created yet

> **Explanation:** The validate stacks command checks YAML syntax, that every import resolves, and that each section
> has the right type and schema. It does not check that Terraform folders exist, does not read `.tf` files, and does
> not contact the cloud to look for state buckets.

---

### Question 47
<!-- objective: 3.6 fixture: q0047 -->

The `staging` stack sets `namespace: acme` and `stage: staging`, and contains:

```yaml
components:
  terraform:
    eks/blue:
      metadata:
        component: eks
        terraform_workspace_pattern: "{namespace}-{stage}-{component}"
```

Which Terraform workspace does Atmos use for `eks/blue`?

- a) `acme-staging-eks`
- **b) `acme-staging-eks-blue`** <-
- c) `staging-eks-blue`
- d) `acme-staging-blue`

> **Explanation:** The `{component}` token is the Atmos component name, and Atmos replaces its `/` with `-` in the
> workspace name. The `{base-component}` token would give the Terraform folder name `eks`, the default workspace
> without a pattern would be `staging-eks-blue`, and the stack name parts are never dropped.

---

### Question 48
<!-- objective: 4.5 fixture: q0048 -->

An imported catalog sets `addons: [vpc-cni, coredns]` for `eks`, and the `dev` stack sets
`addons: [aws-ebs-csi-driver]` for the same component. `atmos.yaml` does not set a list merge strategy. What does
this command show for `addons`?

```bash
atmos describe component eks -s dev --settings-list-merge-strategy append
```

- a) `[aws-ebs-csi-driver]`
- b) `[aws-ebs-csi-driver, vpc-cni, coredns]`
- c) `[vpc-cni, coredns]`
- **d) `[vpc-cni, coredns, aws-ebs-csi-driver]`** <-

> **Explanation:** The global flag overrides the list merge strategy for this run, and `append` adds the items of the
> higher-priority list after the imported ones. Without the flag, the default `replace` strategy would keep only the
> stack's list. The imported items are not placed last, and they are not dropped.

---

### Question 49
<!-- objective: 1.1 -->

The `rds` component must use `db.t4g.medium` in `dev` and `db.r6g.xlarge` in `prod`, from one Terraform root
module. How is this done in Atmos?

- a) Copy the root module into `rds-dev` and `rds-prod`, each with its class hardcoded
- b) Add one `terraform.tfvars` file per stage inside `components/terraform/rds`
- **c) Keep one `rds` component and set `instance_class` in each stage's stack** <-
- d) Create a Terraform workspace per stage and select it by hand before each plan

> **Explanation:** Atmos keeps the component generic and puts the stage-specific value in the stack manifests, which
> become the variables of each run. Copying the module defeats reuse, tfvars files inside the component mix
> configuration into the code, and Atmos selects the workspace for each stack automatically.

---

### Question 50
<!-- objective: 2.5 fixture: q0050 -->

The catalog manifest `catalog/rds.yaml` sets `deletion_protection: true` in the `vars` of the `rds` component. The
`qa` stack imports it. Which addition to the `qa` stack manifest sets `deletion_protection` to `false` for `rds`,
without editing the catalog and without adding a `components` section?

- a)
```yaml
vars:
  deletion_protection: false
```
- **b)** <-
```yaml
terraform:
  overrides:
    vars:
      deletion_protection: false
```
- c)
```yaml
terraform:
  vars:
    deletion_protection: false
```
- d)
```yaml
terraform:
  settings:
    deletion_protection: false
```

> **Explanation:** Values in `overrides` are merged after the component's own `vars`, so they win over the catalog's
> component-level value. Global `vars` and `terraform.vars` are merged before the component section, so the catalog
> value still wins, and `settings` is a separate section that does not change Terraform variables.

---

### Question 51
<!-- objective: 5.1 -->

A source in `vendor.yaml` should copy only the `.tf` files and `README.md` of an upstream repository into
`components/terraform/vpc`. Which key of the source limits the copied files?

- a) `targets`, listing the files to copy
- **b) `included_paths`, with glob patterns for the wanted files** <-
- c) `tags`, listing the file types to keep
- d) `imports`, listing the files to bring in

> **Explanation:** The `included_paths` key takes glob patterns, and only the matching files are copied, while
> `excluded_paths` removes files. The `targets` key sets the destination folders, `tags` selects sources for
> `atmos vendor pull --tags`, and `imports` loads other vendor manifests.

---

### Question 52
<!-- objective: 6.4 fixture: q0052 -->

The catalog template `catalog/rds.yaml.tmpl` contains:

```yaml
components:
  terraform:
    rds-{{ .db_name }}:
      metadata:
        component: rds
      vars:
        name: "{{ .db_name }}"
        instance_class: "{{ .instance_class }}"
```

Which import in the `prod` stack fills in the placeholders when the file is imported?

- a)
```yaml
import:
  - catalog/rds.yaml.tmpl
vars:
  db_name: orders
  instance_class: db.r6g.large
```
- **b)** <-
```yaml
import:
  - path: catalog/rds.yaml.tmpl
    context:
      db_name: orders
      instance_class: db.r6g.large
```
- c)
```yaml
import:
  - path: catalog/rds.yaml.tmpl
    vars:
      db_name: orders
      instance_class: db.r6g.large
```
- d)
```yaml
import:
  - path: catalog/rds.yaml.tmpl
settings:
  context:
    db_name: orders
    instance_class: db.r6g.large
```

> **Explanation:** Templates in imported files are rendered in the first phase of stack processing, with the static
> `context` map of the import entry as their data. Stack `vars` are not available in that phase, an import entry has
> no `vars` key, and a `settings.context` map is ordinary stack data that the import never reads.

---

### Question 53
<!-- objective: 2.2 fixture: q0053 -->

An imported catalog configures `eks`, and the `prod` stack overrides part of it:

```yaml
# catalog/eks.yaml
node_groups:
  - name: general
    instance_type: m6i.large
addon_versions:
  coredns: v1.11.1
  kube-proxy: v1.31.0
# deploy/prod.yaml
node_groups:
  - name: gpu
addon_versions:
  coredns: v1.11.3
```

Both blocks are in the `vars` of `eks`, and the default list merge strategy is used. What is the result?

- a) Both node groups, `general` and `gpu`, and both addon versions with `coredns: v1.11.3`
- b) Only the `gpu` node group, and only `coredns: v1.11.3` in `addon_versions`
- c) Only the `general` node group, and both addon versions with `coredns: v1.11.1`
- **d) Only the `gpu` node group, and both addon versions with `coredns: v1.11.3`** <-

> **Explanation:** With the default `replace` strategy, the stack's `node_groups` list replaces the imported list as a
> whole, while the `addon_versions` map is deep-merged key by key. The lists are not combined, the map is not
> replaced, and the imported values lose because the stack is merged after its import.

---

### Question 54
<!-- objective: 4.1 -->

An engineer ran `atmos terraform plan vpc -s prod`, which saved a planfile, and the change was reviewed. Which
command applies exactly that saved plan?

- **a) `atmos terraform apply vpc -s prod --from-plan`** <-
- b) `atmos terraform apply vpc -s prod --reuse-plan`
- c) `atmos terraform deploy vpc -s prod --skip-planfile`
- d) `atmos terraform apply vpc -s prod --use-plan`

> **Explanation:** The `--from-plan` flag applies the planfile that `atmos terraform plan` wrote to the component
> folder, and `--planfile` takes an explicit path. There is no `--reuse-plan` or `--use-plan` flag, and
> `--skip-planfile` is a plan option that stops the plan from being saved.

---

### Question 55
<!-- objective: 3.1 -->

With default settings, which THREE things does Atmos do for the `rds` component before Terraform runs in
`atmos terraform plan rds -s staging`? (Select THREE)

- **a) Writes the component's `vars` to a JSON varfile for Terraform** <-
- **b) Generates `backend.tf.json` from the merged `backend` section** <-
- **c) Selects the Terraform workspace for the stack, creating it if needed** <-
- d) Rewrites `variables.tf` so that it declares every variable in `vars`
- e) Commits the generated files to Git so that CI uses the same inputs
- f) Downloads the root module from the registry into a temporary folder

> **Explanation:** Atmos turns the merged `vars` into a varfile, generates the backend configuration file, and selects
> or creates the workspace before running Terraform. It never edits the `.tf` files of the root module, it does not
> commit anything to Git, and it runs the root module from the component folder.

---

### Question 56
<!-- objective: 1.4 fixture: q0056 -->

The project's `atmos.yaml` imports another CLI configuration file:

```yaml
import:
  - "config.d/stacks.yaml"
stacks:
  name_template: "{{ .vars.stage }}"
```

`config.d/stacks.yaml` sets the stacks base path, `included_paths: ["deploy/**/*"]` and
`name_template: "{{ .vars.namespace }}-{{ .vars.stage }}"`. The manifest `deploy/prod.yaml` sets `namespace: acme`
and `stage: prod`. Which stack name does `atmos list stacks` print?

- a) `acme-prod`, because imported files are merged after the main file
- b) An error, because `stacks` is defined in two configuration files
- **c) `prod`, because the main file wins over its imports** <-
- d) `deploy/prod`, because settings from imported files are ignored

> **Explanation:** CLI configuration imports are deep-merged in order, and the settings in the main `atmos.yaml` are
> merged last, so its name template wins while the imported `included_paths` still apply. Imports are not merged
> after the main file, the same section in two files is merged rather than rejected, and imported settings are used.

---

### Question 57
<!-- objective: 5.2 -->

A workflow step does not set `type`:

```yaml
workflows:
  plan-network:
    steps:
      - command: terraform plan vpc -s dev
```

What does this step run?

- a) The `terraform` binary in a shell, as `terraform plan vpc -s dev`
- b) Nothing, because every workflow step must set its `type`
- **c) The Atmos command `atmos terraform plan vpc -s dev`** <-
- d) A plan of `vpc` in every stack, because steps ignore the `-s` flag

> **Explanation:** A workflow step without a type defaults to `type: atmos`, so its command is an Atmos subcommand.
> Running the Terraform binary directly needs `type: shell` and a command Terraform understands, the type is optional,
> and the `-s dev` in the step command selects the stack.

---

### Question 58
<!-- objective: 3.4 -->

The `staging` stack sets `metadata.enabled: false` for `eks`. What happens when an engineer runs
`atmos terraform apply eks -s staging`?

- a) Atmos applies `eks`, because `enabled` is only a Terraform input variable
- b) Atmos stops with an error, because the component is locked
- c) Atmos plans `eks` but skips the apply step
- **d) Atmos skips `eks` without running Terraform, and the command succeeds** <-

> **Explanation:** A component with `metadata.enabled: false` is skipped: Atmos logs at the Info level that it is not
> enabled and returns without running Terraform. The `metadata` section is not passed to Terraform as a variable, locking is a
> separate setting that produces an error, and a disabled component is not planned either.

---

### Question 59
<!-- objective: 2.3 -->

The team keeps Spacelift options such as `autodeploy` for `rds`. Integrations and `describe component` must see
them, but they must not become Terraform input variables. Which section holds them?

- a) `vars`, which Atmos writes to the varfile of the component
- **b) `settings`** <-
- c) `env`, which Atmos exports to the Terraform process
- d) `overrides`, which applies only to the current manifest

> **Explanation:** The `settings` section holds free-form data for integrations, templates and validation, and Atmos
> does not pass it to Terraform. Values in `vars` become Terraform inputs, `env` values become environment variables
> of the process, and `overrides` only changes other sections for the components of one manifest.

---

### Question 60
<!-- objective: 4.5 -->

To troubleshoot an import, an engineer wants detailed Atmos logs for one run of
`atmos describe component vpc -s dev`. Which command does this?

- a) `atmos describe component vpc -s dev --log-level debug`
- b) `atmos describe component vpc -s dev --debug`
- c) `atmos describe component vpc -s dev -- -v`
- **d) `atmos describe component vpc -s dev --logs-level Debug`** <-

> **Explanation:** The global `--logs-level` flag sets the log level for one run, and `ATMOS_LOGS_LEVEL` does the
> same through the environment. Atmos has no `--log-level` or `--debug` flag, and arguments after `--` are passed on
> instead of being read by Atmos.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c | 2 | a,d | 3 | a |
| 4 | b | 5 | d | 6 | a |
| 7 | b | 8 | c | 9 | d |
| 10 | a | 11 | b | 12 | c |
| 13 | b,c,e | 14 | a | 15 | d |
| 16 | a | 17 | c | 18 | a,c |
| 19 | c | 20 | c | 21 | b |
| 22 | c | 23 | a | 24 | d |
| 25 | b | 26 | a | 27 | d |
| 28 | a,c | 29 | d | 30 | d |
| 31 | a | 32 | c | 33 | b |
| 34 | c | 35 | a,c | 36 | b |
| 37 | b | 38 | d | 39 | c |
| 40 | a | 41 | a | 42 | a |
| 43 | a,c | 44 | a | 45 | d |
| 46 | a,c | 47 | b | 48 | d |
| 49 | c | 50 | b | 51 | b |
| 52 | b | 53 | d | 54 | a |
| 55 | a,b,c | 56 | c | 57 | c |
| 58 | d | 59 | b | 60 | d |
