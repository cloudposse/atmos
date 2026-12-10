# Feature Specification: Component Output Contract

**Feature Branch**: `goruha/005-component-output-contract`

**Created**: 2026-12-09

**Status**: Draft

**Input**: User description: "A cross-type output contract for components. Today only Terraform has a typed way to read another component's result. Define the contract so that a container build can pass its image reference to a Terraform component, and every other component type can publish and read outputs the same way."

## Overview

A stack often chains components of different types. A container component builds an image. A Terraform component deploys it. The Terraform component needs the image reference and digest as an input.

Today Terraform is the only type with a typed way to read another component's result. Users read it with `!terraform.output` and `!terraform.state`. The other types have no equivalent. Users work around this with `!store` and `!exec`. These workarounds are not a contract. They have no defined keys, no defined behavior when the source has not run, and no link to dependencies or to `describe affected`.

This feature defines the contract only. It states what each component type publishes, how another component reads it, where it lives, how it affects ordering and `describe affected`, and what Atmos Pro receives. It does not design the implementation.

This feature is separate from `specs/004-component-operations-upload`. It does not change that feature. It comes after slices 1 to 5 of that feature and does not block them.

## Clarifications

### Session 2026-12-09

- Q: Where does the output contract live in the delivery plan? → A: It is a separate feature, after slices 1 to 5 of `004-component-operations-upload`. It does not block them.
- Q: Which component types get outputs in the first version? → A: All seven: terraform, helm, helmfile, kubernetes, ansible, packer and container.
- Q: Where does the output live? → A: In state that the tool or the component type keeps and that Atmos reads, in the way `!terraform.state` reads Terraform state. It is not a store backend, a workdir file or the Atmos Pro record.
- Q: Where do types with no native state keep readable state? → A: Atmos asks the real system on every read where one exists: the registry for a container image, the cloud or HCP Packer for a Packer artifact, the cluster for Helm, Helmfile and Kubernetes. For Ansible, the user declares one command or file, and its result is the output. Atmos keeps no output record of its own.
- Q: How does a component read another component's output? → A: One generic YAML function for every type, named `!stack.output <component> [<stack>] <key>`. `!terraform.output` and `!terraform.state` stay unchanged and keep working. There are no per-type functions.
- Q: Does the function have its own flag to turn live reads on in `describe`? → A: No. The function follows `--process-functions` and `--skip` like every other function. `describe` reads live by default, and `--skip=stack.output` or `--process-functions=false` leaves the call text. This replaces FR-008a and the earlier describe answer. No `--resolve-outputs` flag and no `ATMOS_RESOLVE_OUTPUTS` variable. (Session 2026-12-09, third clarification.)
- Q: How does an HCP Packer read authenticate? → A: Through a new Atmos identity kind for HCP service principals, with its own `auth` configuration. The source Packer component names that identity, and the read uses it (FR-007d). The client secret is masked like every secret. A missing or invalid HCP identity fails the read with an error that names the component and the identity. (Session 2026-12-10, second clarification.)
- Q: How is the work split into pull requests, and which label? → A: One pull request with the `major` label. It carries the function, the readers, the Atmos Pro extension and both breaking checks (FR-016 and FR-009a), with one migration note and one blog post. The 150-file limit still applies and is counted before the PR opens (SC-007). (Session 2026-12-10.)
- Q: Where does the dependency-kind check run? → A: In stack processing, next to the unique-name check (FR-016). A `dependencies.components` entry whose `kind` is not a registered component type fails when the stack is loaded, in every command. It does not run only when the graph is built. (Session 2026-12-10.)
- Q: Does a read use the source component's identity for every type in the first version? → A: Yes. Every type that Atmos can authenticate for its own commands (container, Packer, Helm, Helmfile, Kubernetes) uses the source component's `auth` identity for the read. The declared Ansible command runs with the environment variables of that identity. Nothing is narrowed from FR-007d. (Session 2026-12-10.)
- Q: Which Packer builders get a cloud lookup in the first version? → A: AWS (the `amazon-*` builders, by AMI ID, through the AWS SDK) and HCP Packer (through its HTTP API). Any other builder fails the read with an error that names the builder and says no lookup exists yet. No Azure or GCP module is added. (Session 2026-12-10.)
- Q: Where do Packer outputs come from in the first version? → A: From the real cloud. Atmos looks the artifact up in the cloud of its builder or in HCP Packer, and the local build manifest only names the artifact ID and the builder. A Packer read with no reachable artifact fails. The local manifest alone is not a source. (Session 2026-12-10.)
- Q: Does the unique-name rule (FR-016) follow the edition pin? → A: No. It is strict. Every project gets the error on upgrade, whatever its edition pin, and there is no gated old path. The PR carries the `major` label and a mandatory migration note. This replaces the edition-pin gate. (Session 2026-12-10.)
- Q: What is the name of the function, and does the output contract add a CLI command? → A: The function is `!stack.output`, in the namespace of `atmos stack`, the group that already runs component lifecycles for every type. `!output` never shipped, so it has no alias. The contract adds no new command: `atmos stack` stays as it is, and a user reads an output with the function only. (Session 2026-12-09, second clarification.)
- Q: How does a reader name the type of the source when two types share a name? → A: It does not. A component name MUST be unique across all component types in one stack. The function needs no type argument.
- Q: Does reading an output create the dependency? → A: No. Reading creates no ordering and no dependency. The user orders runs with workflows, and may declare `dependencies.components` for `describe affected`. Atmos does not check that a read has a matching dependency. (The first answer was the recommended option A. The user then chose D.)
- Q: Which keys must each type publish? → A: Mandatory keys identify the result. Container: `image`, `digest`. Packer: `artifact_id`. Helm and Helmfile: `release`, `namespace`, `revision`. Kubernetes: `namespace` and the resource names. Ansible: none, because the user declares the source. Container and Packer also have mandatory build metadata: `built_at`, `commit` and `tags`. Every other key is optional, so adding keys later is not a breaking change.
- Q: What does Atmos Pro receive, and what is masked? → A: Atmos Pro receives all outputs of a component after a run, with sensitive values masked by the existing masking pass.
- Q: How far does the unique-name rule reach? → A: It is global. Every stack is checked, and a name that two component types share is an error on upgrade. The change needs an editions entry and a migration note.
- Q: What happens when a mandatory metadata key is missing from the real system? → A: Identifying keys are strict: `image`, `digest` and `artifact_id` always exist, or the read fails. Metadata keys (`built_at`, `commit`, `tags`) may be missing and come back empty. A read of an empty metadata key by name fails with a hint.
- Q: What is the declared source of an Ansible component? → A: A command that the user declares for the component. Atmos runs it on each read, and its JSON output is the result.
- Q: Which identity does a read use? → A: The identity configured for the source component (its `auth` settings), as `!terraform.state` does. The reader's identity is not used. (The answer was typed as "Ф" on a Russian keyboard layout and read as option A.)
- Q: Does a read run during `describe` and other commands that only show configuration? → A: No, not by default. Describe-style commands show a placeholder for the value. A flag turns the live read on. A run that needs the value (plan, apply, build) always reads live. (The answer was typed as "И" on a Russian keyboard layout and read as option B.) **Superseded** by the answer below.
- Q: How often does a read call the real system within one command? → A: One lookup per source component for each Atmos command, shared by every reader in that command. The entry is dropped when the source itself runs in the same command. Nothing is kept between commands.
- Q: What does the first test cover? → A: A plain `describe affected` test with components of different types that depend on each other through `settings.depends_on`. The output contract comes later.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A component reads the output of another component type (Priority: P1)

A platform engineer builds an image with a container component. A Terraform component needs the image reference and digest. The engineer writes one reference in the Terraform component config. The same kind of reference works for any other component type.

**Why this priority**: This is the reason for the feature. Without it, chains across types need workarounds that Atmos cannot check.

**Independent Test**: Configure a container component and a Terraform component that reads its image reference. Run the container build, then the Terraform plan. The plan receives the value.

**Acceptance Scenarios**:

1. **Given** a container component that built an image, **When** a Terraform component reads the image reference output, **Then** it receives the reference and the digest of the last successful build.
2. **Given** a component type that publishes outputs, **When** another component reads a key that the type does not publish, **Then** the command fails and names the key and the published keys.
3. **Given** a source component that has not run, **When** another component reads its output, **Then** the command fails with a message that names the source component and says that it has no output yet.

---

### User Story 2 - Every component type publishes a defined set of outputs (Priority: P1)

A user of any component type can look up which outputs it publishes. The keys are the same on every run, so other components can rely on them.

**Why this priority**: A contract needs defined keys per type. A reader cannot rely on keys that change.

**Independent Test**: For each type in scope, run a fake build or deploy. Assert that the published outputs have the mandatory keys.

**Acceptance Scenarios**:

1. **Given** a successful run of a component type in scope, **When** its outputs are read, **Then** every mandatory key of the type is present.
2. **Given** a failed run, **When** its outputs are read, **Then** the contract says which outputs remain (see FR-006).

---

### User Story 3 - Declared dependencies work across component types (Priority: P2)

A user orders runs with workflows. A user who wants `describe affected` to list a reader when its source changes declares a dependency on the source. This must work between any two component types.

**Why this priority**: A contract that ignores ordering leads to stale reads. A contract that ignores `describe affected` leads to missed deployments.

**Independent Test**: Change the source component only. Run `describe affected`. The reader is listed.

**Acceptance Scenarios**:

1. **Given** a reader that declares a dependency on its source, **When** the source changes, **Then** `describe affected` lists the reader.
2. **Given** a dependency on a component of a type other than Terraform, **When** the user declares it, **Then** Atmos accepts it or reports a clear error that names the supported types.

---

### User Story 4 - Existing ways to read results keep working (Priority: P2)

A user who uses `!terraform.output`, `!terraform.state`, `!store` or `!exec` sees no change.

**Why this priority**: Backward compatibility. Many stacks use these today.

**Independent Test**: Run the existing tests for these functions. They pass without change.

**Acceptance Scenarios**:

1. **Given** a stack that uses the existing functions, **When** this feature ships, **Then** the results are the same.

---

### User Story 5 - Atmos Pro receives the output safely (Priority: P3)

A user of Atmos Pro wants to see what a run produced. Sensitive values never leave the machine in clear text.

**Why this priority**: Visibility helps, but the contract works without it.

**Independent Test**: Run a component that publishes a sensitive output in a CI with Atmos Pro. Inspect the record. The sensitive value is masked.

**Acceptance Scenarios**:

1. **Given** a run that publishes outputs, **When** the record goes to Atmos Pro, **Then** it follows the rule in FR-010.

---

### Edge Cases

- A source component runs in a different stack. The reader names the stack.
- A source component failed on its last run, but an older run succeeded. The read shows the real system, so it returns what exists now. See FR-006 and FR-007b.
- Two components publish an output with the same key. Keys are scoped by component and stack.
- Two components of different types have the same name in one stack, for example a Terraform `app` and a container `app`. This is not allowed (FR-016). The error names both components and both types.
- A reader and its source form a cycle. Atmos reports the cycle and names both components.
- A type publishes a value that is sensitive. The value is masked in logs and records.
- The reader runs before the source has produced its output. The read gives what the real system holds at that time, or fails (FR-005). Atmos does not reorder runs. The user orders them with a workflow.
- A user describes a stack that has output references. The function reads live, as every other function does. `--skip=stack.output` or `--process-functions=false` leaves the call text (FR-008a).

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The first version MUST define outputs for all seven component types: terraform, helm, helmfile, kubernetes, ansible, packer and container.
- **FR-002**: Each type MUST publish a fixed set of mandatory keys. The key names MUST be the same on every successful read. FR-002b says which keys may come back empty. The mandatory keys are:
  - Terraform: the root module outputs, as `!terraform.output` returns them today.
  - Container: `image`, `digest`, `built_at`, `commit`, `tags`.
  - Packer: `artifact_id`, `built_at`, `commit`, `tags`.
  - Helm and Helmfile: `release`, `namespace`, `revision`.
  - Kubernetes: `namespace`, and the resource names.
  - Ansible: none. The user declares the source (FR-007).
- **FR-002a**: A type MAY publish optional keys beyond the mandatory ones. Adding an optional key MUST NOT be a breaking change. Removing or renaming a mandatory key MUST be a breaking change that follows the deprecation rules of the project.
- **FR-002b**: Mandatory keys are of two kinds. Identifying keys are `image`, `digest`, `artifact_id`, `release`, `namespace`, `revision` and the Kubernetes resource names. A read MUST fail when one of them is missing from the real system. Metadata keys are `built_at`, `commit` and `tags`. They MAY be missing, and the read of the component then returns them empty. A read of a metadata key by name that is empty MUST fail with a message that says the real system does not carry it and names the likely cause, for example a missing image label.
- **FR-003**: A component MUST be able to read an output of another component with one generic YAML function that is the same for every type, named `!stack.output <component> [<stack>] <key>`. The reference MUST name the component, the stack and the key. The stack MAY be omitted when it is the same stack. The function MUST NOT need the type of the source in its arguments. Atmos finds the type from the stack. The final name of the function is a plan decision. There MUST NOT be one function for each type.
- **FR-004**: A read of an unknown key MUST fail. The message MUST name the key, the component and the published keys.
- **FR-005**: A read of a component that has no output MUST fail. The message MUST name the component and the stack.
- **FR-006**: A read MUST return what the real system holds at the time of the read. A failed run that changed nothing leaves the earlier output. A failed run MUST NOT create partial outputs.
- **FR-007**: A read MUST come from state that Atmos reads from the real system, in the way `!terraform.state` reads Terraform state. Terraform reads its state. Container reads the registry. Packer reads the cloud of the builder or HCP Packer, using the build manifest only to find the artifact. Helm, Helmfile and Kubernetes read the cluster. Ansible runs one command that the user declares for the component (FR-007a). The read MUST NOT need a store backend, a workdir file or Atmos Pro. Atmos MUST NOT keep an output record of its own.
- **FR-007a**: An Ansible component MUST declare its output source as one command in its configuration. Atmos runs the command on each read. The command MUST write a JSON object to standard output, and each top-level key is an output. An Ansible component with no declared command MUST publish no outputs. A read of it MUST fail with the message of FR-005 and a hint that names the declaration.
- **FR-007b**: A read MUST give the result of the real system at the time of the read. When the system cannot answer (unreachable, no permission, or no answer in 30 seconds), the read MUST fail with the error text. It MUST NOT return an older value. The limit of 30 seconds is fixed, with no retry and no setting, as for the emulated lookups in spec 004.
- **FR-007c**: The declared command runs with the same working directory, environment, identity and masking as other commands of the component. A non-zero exit code, output that is not a JSON object, or a run longer than the time limit MUST fail the read with the error text. The time limit is the fixed limit of FR-007b. The command MUST run on all platforms that Atmos supports, so it uses the Atmos shell and not a platform-specific binary.
- **FR-007d**: A read MUST use the identity that is configured for the source component, in the way `!terraform.state` does. The identity of the reader MUST NOT be used. A source with no identity configured uses the same default as its own commands. A failure to authenticate MUST fail the read with an error that names the source component and the identity, and never the secret. This applies to every type in the first version: container, Packer, Helm, Helmfile and Kubernetes authenticate with the source identity, and the declared Ansible command runs with the environment variables of that identity.
- **FR-007e**: A Packer read MUST find the artifact ID and the builder in the build manifest of the last run and MUST confirm the artifact in the real system: the cloud API of the builder, or HCP Packer. In the first version the lookups are AWS (`amazon-*` builders) and HCP Packer only. An artifact that the system does not hold, a builder that Atmos has no lookup for, and a missing manifest MUST each fail the read with an error that names the component, the artifact ID and the builder. The metadata keys (`built_at`, `commit`, `tags`) come from the artifact as the cloud or HCP Packer reports it, and may be empty (FR-002b). The HCP Packer lookup MUST authenticate with the HCP service principal identity kind of the source component, and MUST NOT read the credentials from the process environment.
- **FR-008**: A read MUST give the value that the real system holds at the time of the read. A source that runs earlier in the same workflow has already changed the system, so the reader sees the new value.
- **FR-008a**: `!stack.output` MUST follow the existing function controls of every command, including `describe` and `list`: it reads live unless `--skip=stack.output` or `--process-functions=false` is set. It MUST NOT add a flag or an environment variable of its own. When it is skipped, the call text stays in place and nothing is read and no declared command runs. The declared Ansible command of FR-007a runs on each live read in any command that processes functions.
- **FR-008b**: Within one Atmos command, a read MUST make one lookup for each source component and reuse the result for every reader in that command. All readers in the command MUST see the same value. When the source component runs in the same command, Atmos MUST drop its cached result when the run finishes, so a later reader sees the new value. Atmos MUST NOT keep a result between commands. A failed lookup MUST be remembered for the command, so the same failure is reported to every reader without more calls.
- **FR-009**: Reading an output MUST NOT create a dependency and MUST NOT change the order of runs. The user orders runs with workflows. A user MAY declare `dependencies.components` on the source. All seven component types MUST be valid dependency targets, including container. A dependency on a type that does not support it is an error that names the supported types.
- **FR-009a**: A `dependencies.components` entry MUST name a registered component type as its `kind`, and `container` MUST be accepted. A kind that no registered type matches MUST fail when the stack is loaded, in every command, with an error that names the dependency, the stack and the supported kinds. This turns a kind that is silently skipped today into an error, so it is part of the breaking change of FR-016 and goes in the same migration note.
- **FR-010**: After a run, the execution record to Atmos Pro MUST carry all outputs of the component, not only the mandatory keys. The upload MUST mask sensitive values before it leaves the machine. Masking MUST use the existing masking pass. The value of a Terraform output that Terraform marks sensitive MUST stay masked. An output that cannot be read MUST NOT stop the upload. The record then carries the read error in place of the output.
- **FR-010a**: The output MUST be a separate, versioned part of the record, so adding it does not change any existing extension of spec 004 (FR-012 of that spec: additive only). The size limit of the record applies. An output that exceeds it follows the existing out-of-band delivery.
- **FR-011**: `describe affected` MUST list a reader when a dependency that the user declared changes. An output reference alone MUST NOT make the reader affected, because the reference is not a dependency (FR-009). The documentation MUST tell users to declare the dependency when they want the reader to be affected.
- **FR-012**: `!terraform.output`, `!terraform.state`, `!store` and `!exec` MUST keep their current behavior. This does not apply to the unique-name rule (FR-016), which is a deliberate break.
- **FR-013**: The contract MUST work on Linux, macOS and Windows without a platform-specific binary.
- **FR-014**: The team MUST review each new default for editions. The PR MUST record the result.
- **FR-015**: A plain `describe affected` test MUST cover components of different types that depend on each other. It comes first and does not need the output contract.
- **FR-016**: A component name MUST be unique across all component types in one stack. This rule is global. Every stack is checked, whether or not it uses the output function, and whatever the edition pin of the project. A name that two types share MUST be an error that names both components and both types. The error MUST say how to fix it, by renaming one of the components. The change is a break for stacks that share a name today. It MUST have an editions review, a migration note and a release label that matches a breaking change.

### Key Entities

- **Component output**: A named value that a component publishes after a successful run. It has a key, a value, a type of value and a sensitive flag.
- **Output set**: All outputs of one component in one stack. It has the time and the commit of the run that produced it.
- **Output reference**: A way to name an output from another component. It carries the component, the stack and the key.
- **Output contract of a type**: The list of keys that a type publishes, with the mandatory keys marked.

### Delivery Slicing *(stacked PRs)*

This feature is one separate slice. It comes after slices 1 to 5 of `004-component-operations-upload`. It does not block them. Each PR stays under 150 changed files.

1. A plain `describe affected` fixture and test with components of different types and `settings.depends_on`.
2. The contract for the container type and the generic read, as the first end-to-end path.
3. The contracts for the other six types. Each type may be its own PR.
4. Atmos Pro delivery of outputs.
5. The global unique-name rule (FR-016) and the dependency-kind check (FR-009a), with one migration note. They are breaking changes and ship in the same PR as the rest, under the `major` label.
6. Documentation and schemas.

## Assumptions

- Container is the stated need, so it is the first end-to-end path in the delivery plan, even though all seven types are in scope.
- `built_at`, `commit` and `tags` come from the real system, for example image labels or provenance. An image or artifact that Atmos did not build may not carry them. They are optional in practice, as FR-002b says.
- A declared Ansible command is user code that runs on every live read. It is the user's own configuration, like a custom command. A command that skips the function (`--skip=stack.output` or `--process-functions=false`) does not run it (FR-008a).
- Concurrent readers in one command share a single lookup per source. The plan must make that safe when components run in parallel.
- Uploading all outputs means a wide set of values leaves the machine, for example image labels. The existing masking pass is the only protection. A pattern that masking does not know could leak. The plan must test this with real label and tag samples.
- A read can call a registry, a cloud API or a cluster. It needs the credentials of the source component's configured identity, as for `!terraform.state`. A reader that cannot reach the source's system through that identity fails.
- The read reference is generic, not one function for each type. This is a default until clarification decides.
- Existing stacks may already reuse a name across types. FR-016 breaks them on purpose. The team must find how common this is before release, and must write the migration note. The release label is `major`, because FR-016 and FR-009a are breaking changes. The migration note covers both.
- Dependencies stay explicit. Reading an output does not create one by itself.
- A failed run keeps the last successful outputs. The run record shows the failure.
- `kind: container` as a dependency target is not confirmed in the current code. This feature confirms it or adds it.
- Atmos Pro delivery of outputs is optional and comes last.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A user can chain a container build into a Terraform component with one reference and no workaround function.
- **SC-002**: For every type in scope, a test shows that the mandatory keys are present after a successful run.
- **SC-003**: A read of an unknown key or of a component with no output fails in all cases, with a message that names the key or the component.
- **SC-004**: Every existing test for `!terraform.output`, `!terraform.state`, `!store` and `!exec` passes without change.
- **SC-005**: When a source component changes, `describe affected` lists its readers in 100% of the test cases.
- **SC-006**: No sensitive value appears in clear text in an Atmos Pro record in any test case, including the outputs of container, Packer and Helm.
- **SC-007**: Each PR in the stack changes fewer than 150 files.
- **SC-008**: A stack with a name that two component types share fails validation in 100% of the test cases. The error names both components and both types, and the migration note explains the fix.
- **SC-009**: A command run with `--skip=stack.output` or `--process-functions=false` on a stack with output references makes no call to a registry, a cloud API or a cluster, and runs no declared command, in 100% of the test cases.
- **SC-010**: A command with 50 readers of one source makes one lookup for that source, and every reader sees the same value, in 100% of the test cases.
