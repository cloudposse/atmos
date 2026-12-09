# Feature Specification: Component Operations, Execution Upload and Pro Configuration

**Feature Branch**: `goruha/multicomponents` (spec directory `004-component-operations-upload`)

**Created**: 2026-12-09

**Status**: Draft

**Input**: User description: "Atmos CLI side of the component superclass model (docs/modeling/component-superclass.md slides 1, 8, 9). Add execution upload extensions for every component type that reconciles. Add an operations definition per component type, with a built-in exit-code mapping that users can configure. Add the Atmos Pro configuration: operations, event map and policy. Ship as stacked PRs, upload first."

**Source model**: [docs/modeling/component-superclass.md](../../docs/modeling/component-superclass.md). Slide 1 (operations), slide 8 (configuration) and slide 9 (execution upload) are in scope. Slides 2–7 (change sets, commit order, triggers) describe Atmos Pro behavior. They are out of scope.

## Overview

Atmos Pro moves every component through one state machine. The operations `plan`, `apply` and `destroy` move a component between `InSync`, `OutOfSync` and `Failed`.

Today the Atmos CLI understands that machine only for Terraform. Every other component type sends an envelope with no result. `terraform destroy` sends no component. So Atmos Pro cannot tell what a Helmfile, Ansible, Packer or container run did.

This feature makes the CLI describe, classify and send every component-type operation in the same way. It also gives users one configuration surface. That surface says what each operation runs and when it runs.

The feature has three capabilities. They ship in this order:

1. **Execution upload**: every command that runs an operation sends one record. The record has one entry per component. Each entry has the operation, the raw exit code and a state that the CLI classified.
2. **Operations definition**: each component type declares its `plan`, `apply` and `destroy`, and a built-in exit-code mapping. Users can configure the mapping for custom component types.
3. **Pro configuration**: `operations`, the event map and `policy` in `atmos.yaml` and in stack manifests, with validation.

## Clarifications

### Session 2026-12-09

- Q: Who classifies results, the CLI or Atmos Pro? → A: The CLI. It uses a built-in mapping per component type, as it does for Terraform. It sends both the classified state and the raw exit code. Built-in types need no mapping in `atmos.yaml`.
- Q: Can users configure the mapping? → A: Yes, for custom component types (see FR-014 and the illustrative configuration).
- Q: Which component types does the feature cover? → A: All of them: Terraform, Helm, Helmfile, Kubernetes, Packer, Ansible and Container.
- Q: Does the feature implement emulated operations or only declare them? → A: It implements them. The emulated operations are Packer and Container `plan`, and Packer, Container and Ansible `destroy`. They have their own slices after the operation declarations. `policy.destroy` limits emulated `destroy`.
- Q: Does a custom type's `operations` declaration define what to run or how to read it? → A: It names which existing command of the type is `plan`, `apply` or `destroy`. It also gives the exit-code mapping. It never defines a new command.
- Q: What does a multi-component run send for components that it skipped after an earlier failure? → A: Nothing. Entries exist only for components that ran. The feature adds no fourth state.
- Q: How does the feature number extension versions? → A: Per command, as today. The new shared entry fields are additive to the Terraform extension, which stays at v1. The new component extensions start at v1. Only `describe affected` moves to v2.
- Q: Does the CLI block a destroy when `policy.destroy` is `false`? → A: It never blocks a native destroy. It validates `policy.destroy` and sends it to Atmos Pro. It blocks only an emulated destroy that runs while the Atmos Pro gate is open. The gate is open when Atmos runs in a recognized CI and Atmos Pro is configured, the same condition that turns on the upload.
- Q: Which commands wait for delivery of their record? → A: Every `plan`, `apply` and `destroy` operation of every component type waits. `describe affected` and Terraform `deploy` also wait. All other commands do not wait.
- Q: Where does a test prove a classified state from end to end? → A: CLI tests do it. They run fake component commands on every platform and read the records that a recording stub of the Atmos Pro endpoint receives. The Pact contracts protect the wire shape. No test talks to a real Atmos Pro. No test needs the real helm, ansible, packer or docker tools.
- Q: Can old and new event-map forms mix in one stack? → A: Yes. The value type decides for each activity. A string is a new operation name. An object is the legacy `workflows` form. The rule against two apply sources applies only to new-form values. The CLI leaves legacy values unchanged and validates them as today.
- Q: Where does the user declare the Ansible teardown playbook? → A: In the `operations.destroy` override of the Ansible component, or in its type definition. The declaration names the playbook. Without it, `destroy` is unavailable and sends no state.
- Q: Which Packer platforms do the emulated operations support? → A: AWS AMI and HCP Packer. A builder outside this list reports the operation as unavailable and sends no state.
- Q: What counts as an apply source? → A: The sources are `pull_request` (any activity, counted once), `merge_group`, `release` and `push`. Two different sources that map to `apply` are an error. Several activities of one source are not.
- Q: How does the CLI know that Atmos Pro governs a run? → A: The same way as the upload does today. Atmos runs in a recognized CI and Atmos Pro is configured with credentials and a workspace ID (`ATMOS_PRO_WORKSPACE_ID` or `settings.pro.workspace_id`). The CLI does not look at the run id for this.
- Q: What does an emulated lookup report when the platform cannot answer? → A: Any lookup error or timeout gives `failed` with the error text. Each lookup has one fixed limit of 30 seconds. There is no retry and no setting.
- Q: What is the delivery order? → A: Upload first, then operations, then configuration. Independent tasks ship as separate stacked PRs. Each PR changes fewer than 150 files.
- Q: What about compatibility? → A: Existing Atmos Pro versions and existing `settings.pro` configuration keep working unchanged.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Every component run sends a classified result (Priority: P1)

A platform engineer runs Atmos in CI with Atmos Pro configured. They run `atmos helmfile diff`, `atmos terraform destroy` or an Ansible playbook check against an instance. Atmos Pro receives one record per component. The record has the operation, the raw exit code and a state of `in_sync`, `out_of_sync` or `failed`. So the component status in Atmos Pro is correct. Atmos Pro does not need to know anything about Helmfile or Ansible.

**Why this priority**: Atmos Pro cannot move a non-Terraform component out of `Unknown` until this ships. It also cannot see a destroy. Everything else builds on this story. It needs no new user configuration.

**Independent Test**: Run each supported command against a fixture component and a recording Atmos Pro stub. Assert that the stub receives the expected operation, exit code and state for each component.

**Acceptance Scenarios**:

1. **Given** a Helmfile component with pending changes, **When** the user runs its plan operation in CI, **Then** the record has `operation: plan`, the raw exit code and `state: out_of_sync`.
2. **Given** a Terraform component, **When** the user runs `atmos terraform destroy` and it succeeds, **Then** the record has the component, stack, exit code and resource counts. The CLI waits for delivery, as it does for apply.
3. **Given** a multi-component run (`--affected`, `--all`, `--components`, `--query`), **When** it ends, **Then** one record has one entry per component. Each entry has its own operation, exit code and state. Failed components have entries too.
4. **Given** an instance that `describe affected` marks `deleted: true`, **When** its destroy runs, **Then** the entry has `deleted` and `deletion_type`.
5. **Given** no CI or no Atmos Pro credentials, **When** any command runs, **Then** the CLI sends nothing and behavior does not change.

---

### User Story 2 - Change sets have a commit and a base (Priority: P1)

An Atmos Pro operator needs each `describe affected` upload to identify its change set. The CLI sends the head and the base that it compared. So Atmos Pro can key a set by commit and base.

**Why this priority**: Atmos Pro cannot key a set without the base (task C1 in the model). This story is small and does not depend on the other stories.

**Independent Test**: Run `describe affected` for a pull request, a push, a forced push and a merge queue event with a stubbed Atmos Pro. Assert `head_sha` and `base_sha`.

**Acceptance Scenarios**:

1. **Given** a pull request event, **When** `describe affected` uploads, **Then** `head_sha` is the pull request head and `base_sha` is the base that it compared.
2. **Given** an event that is not a pull request event, **When** `describe affected` uploads, **Then** `head_sha` is the checked-out commit.
3. **Given** an Atmos Pro that understands only the previous extension version, **When** the CLI uploads, **Then** Atmos Pro still accepts the upload. The older fields do not change.

---

### User Story 3 - Contracts protect every new extension (Priority: P1)

A maintainer changes the shape of an extension. Consumer-side Pact contracts for every new and changed extension fail in CI. So an incompatible CLI does not ship.

**Why this priority**: Atmos Pro reads these records. A silent change of shape breaks status tracking in production. The repository already has the contract tooling (specs 001 and 002).

**Independent Test**: Rename a field in one extension. The contract test must fail. Restore the field. The contract test must pass.

**Acceptance Scenarios**:

1. **Given** the new extensions, **When** the contract tests run, **Then** each extension has a consumer contract. Each contract has a success case, a changes case and a failure case. The new extensions are destroy, helm, helmfile, kubernetes, ansible, packer, container and describe affected v2.
2. **Given** an existing contract, **When** the CLI adds an optional field, **Then** the existing contract still passes.

---

### User Story 4 - Each component type declares its operations (Priority: P2)

A contributor adds or maintains a component type. They state in one place what its `plan`, `apply` and `destroy` run. They also state which operations are emulated and how its exit codes map to states. Terraform, Helm, Helmfile, Kubernetes, Ansible, Packer and Container all declare their operations. A type that does not reconcile declares nothing. The CLI skips it.

**Why this priority**: This story removes the special cases for each command. It is the base for the configuration. It changes no user-visible behavior, so it follows the upload.

**Independent Test**: For each type, a table-driven test gives exit codes and parsed results to the mapping of the type. It asserts the state. A second test asserts that a type with no declaration produces no classified entry.

**Acceptance Scenarios**:

1. **Given** Terraform, **When** `plan` exits with 0, 2 or 1, **Then** the state is `in_sync`, `out_of_sync` or `failed`.
2. **Given** Packer or Container, whose plan and destroy are emulated, **When** the operation runs, **Then** the entry has `emulated`. Its state comes from the emulation result.
3. **Given** a command that is not an operation (for example container `up` or `down`), **When** it runs, **Then** the CLI sends no classified state.

---

### User Story 5 - Users map exit codes for custom component types (Priority: P2)

A user defines a custom component type. In `atmos.yaml`, they name which of its existing commands is `plan`, `apply` or `destroy`. They also give the exit-code mapping. Their runs send classified states in the same way as built-in types.

**Why this priority**: Without this story, custom types stay invisible to Atmos Pro. It depends on User Story 4.

**Independent Test**: Configure a custom type with a mapping and run it. Assert that the state follows the mapping. Configure an invalid mapping and assert a clear validation error.

**Acceptance Scenarios**:

1. **Given** a custom type with `exit_codes: {0: in_sync, 2: out_of_sync, default: failed}`, **When** its plan exits with 2, **Then** the entry state is `out_of_sync`.
2. **Given** an unknown state name in the mapping, **When** Atmos loads the configuration, **Then** it fails. The error names the key and the allowed values.
3. **Given** a built-in type and no user mapping, **When** an operation runs, **Then** the built-in mapping applies.

---

### User Story 6 - Operations, event map and policy in configuration (Priority: P2)

A platform engineer states once, for each component type, which workflow runs each operation. For each stack, they state which GitHub event runs which operation. They also set `policy`: plan freshness, whether destroys run and whether drift detection is on. `atmos validate` finds mistakes before Atmos Pro sees them.

**Why this priority**: This story replaces the wiring of events to workflow files in each stack. It is the largest surface. Its meaning depends on stories 1–5.

**Independent Test**: Validate fixture stacks. Valid stacks pass. A stack with two apply sources, an unknown operation name or an unknown event key fails with a precise message.

**Acceptance Scenarios**:

1. **Given** `components.terraform.pro.operations` and a stack event map with `pull_request.opened: plan` and `pull_request.merged: apply`, **When** the user validates, **Then** validation passes.
2. **Given** a stack that maps both `pull_request.merged` and `release.published` to `apply`, **When** the user validates, **Then** validation fails and names both keys.
3. **Given** a component that overrides one operation in its stack config, **When** the operation resolves, **Then** the component override wins over the type definition.
4. **Given** a stack that omits `policy`, **When** the configuration loads, **Then** `destroy` is `false`, `plan_ttl` has no limit and drift detection is off.
5. **Given** an existing `settings.pro` `workflows:` block, **When** the configuration loads, **Then** it keeps working and gives no error.

---

### User Story 7 - Old upload flags are deprecated (Priority: P3)

Users of `--upload` (on `describe affected` and `list instances`) and `--upload-status` (on plan and deploy) see a deprecation notice. The notice points to the automatic execution record. The flags keep working.

**Why this priority**: This story is cleanup. It makes sense only when the record carries everything that the old paths carried.

**Independent Test**: Run each flag. Assert the warning text and an unchanged exit behavior.

**Acceptance Scenarios**:

1. **Given** `--upload`, **When** the command runs, **Then** it works as before and prints one deprecation warning to the UI channel.
2. **Given** a documented flag, **When** the user reads the docs, **Then** the docs state the deprecation and the replacement.

---

### Edge Cases

- Some components fail in a multi-component run. The record has an entry for each failed component. The other entries stay. The CLI still delivers the record.
- A record is too large for inline delivery. The existing out-of-band delivery applies. The CLI never splits the entries of one record.
- A signal interrupts a command. The entry has `failed` and the exit code that the process produced.
- A component type has no declared operations, or a command is not an operation. The CLI sends the envelope and no classified state.
- An emulated lookup cannot reach the registry or the platform API (credentials, network or rate limit). The entry has `failed` and the error. It never has `in_sync`.
- An emulated `plan` finds an artifact that exists but has different content. The state is `out_of_sync`.
- An exit code is outside the mapping and the mapping has no `default`. The state is `failed`. The CLI keeps the raw exit code.
- A user passes their own exit-code flags to Terraform `plan`. The entry keeps the raw exit code and uses the existing Terraform classification.
- Outputs or logs have sensitive values. The CLI masks them before upload, as today.
- `describe affected` cannot find a base for an event. The extension has an empty base and the existing fallback applies. The command does not abort.
- Two apply sources are in different stack layers. Validation runs on the merged stack.
- An older Atmos Pro rejects unknown fields. New fields are additive and optional on the wire.

## Requirements *(mandatory)*

### Functional Requirements

**Execution upload**

- **FR-001**: Terraform, Helm, Helmfile, Kubernetes, Packer, Ansible and Container have commands that run an operation. These are plan, apply, deploy, destroy and the equivalent command of each type. For each such command, the CLI MUST send one execution record. The record MUST have a versioned `data` extension.
- **FR-002**: The extension MUST have one entry for each component, also for a single component. Each entry MUST have these fields:
  - `component`: the full logical component name, including any slashes.
  - `stack`.
  - `operation`: `plan`, `apply` or `destroy`.
  - `exit_code`: the raw exit code.
  - `state`: the state that the CLI classified (`in_sync`, `out_of_sync` or `failed`).
  - `deleted` and `deletion_type`, when `describe affected` marks the instance `deleted: true`.
- **FR-003**: Each entry MUST also have the type-specific details that exist today for Terraform: change counts, errors, warnings, and masked outputs and logs. For other types, the entry MUST have the equivalent details when the tool provides them.
- **FR-004**: `terraform destroy` MUST use the Terraform extension. The CLI MUST wait for delivery of its record, as it does for apply.
- **FR-004a**: After a successful `destroy`, the state MUST be `out_of_sync` when the source still declares the component. It MUST be `in_sync` when `describe affected` marks the instance `deleted: true`. After a successful `apply`, the state is `in_sync`. After any error, the state is `failed`.
- **FR-005**: The classification MUST come from the built-in mapping of the component type, or from the user mapping in FR-014. The record MUST have both the state and the raw exit code.
- **FR-006**: A multi-component run MUST send one record. Its entries MUST cover every component that ran, including failed components. A component that the run skipped after an earlier failure has no entry and no state.
- **FR-007**: The `deleted` and `deletion_type` fields MUST reach Atmos Pro in the execution record. The older upload is not enough.
- **FR-008**: `describe affected` MUST send `head_sha` and `base_sha` in its extension, with a new extension version. On pull request events, `head_sha` is the pull request head. On other events, it is the checked-out commit.
- **FR-009**: New fields MUST be additive. Each command keeps its own extension `version`. The Terraform extension stays at version 1 and gets the shared entry fields (`operation`, `state`, `deleted`, `deletion_type`). The new component extensions start at version 1. Only `describe affected` moves to version 2, with `head_sha` and `base_sha`. A consumer that understands only the previous version MUST keep working.
- **FR-010**: The upload MUST stay gated as today. It runs only in a recognized CI with Atmos Pro credentials. It needs no flag. These commands MUST wait for delivery of their record, up to the existing sync timeout:
  - every `plan`, `apply` and `destroy` operation of every component type,
  - Terraform `deploy`,
  - `describe affected`.

  All other commands MUST NOT wait. One allowlist in one place MUST decide which commands wait.
- **FR-011**: Consumer Pact contracts MUST exist for every new or changed extension. Each contract MUST cover a no-changes, a changes and a failure interaction.
- **FR-011a**: A test MUST be able to prove classification and upload without real tools and without a real Atmos Pro. Tests run each type with fake commands. They assert the records that a recording stub of the Atmos Pro endpoint receives. They run on every supported platform.
- **FR-012**: `--upload` and `--upload-status` MUST keep working. Each MUST print a deprecation notice to the UI channel. The notice MUST name the replacement.

**Operations definition**

- **FR-013**: Each component type MUST be able to declare its `plan`, `apply` and `destroy`. A declaration has the native command, a flag that says if the operation is emulated, and the exit-code-to-state mapping. A declaration is optional. A type with no declaration sends no classified state. The existing component registry MUST register the declarations.
- **FR-014**: For custom component types, users MUST be able to declare in configuration which existing command of the type is `plan`, `apply` or `destroy`. They MUST also be able to give an exit-code mapping for each: exit code to state, with a `default`. A declaration never defines a new command. If it names a command that the type does not have, validation MUST fail. Built-in types MUST NOT need configuration.
- **FR-015**: The feature MUST implement emulated operations. The entry MUST have `emulated` so that Atmos Pro can tell them from native operations.
  - Packer `plan` answers the question "does an artifact for the current source exist?". It uses the name from the template `inspect` plus a content hash, or the HCP Packer fingerprint. The state is `in_sync` if the artifact exists and `out_of_sync` if it does not.
  - Container `plan` answers the same question for the image of the current commit. It uses the registry tag or the provenance attestation. The states are the same as for Packer.
  - An emulated lookup that errors or exceeds 30 seconds gives `failed` with the error text. It never gives `in_sync`. The limit is fixed. There is no retry and no setting.
  - Packer `plan` and `destroy` support two platforms: AWS AMI and HCP Packer. A builder outside these two reports the operation as unavailable and sends no state.
  - Packer `destroy` removes the artifact through the platform API. It deregisters an AMI or revokes an HCP Packer version. Container `destroy` removes the tag through the registry API. A local `rmi` is not a destroy.
  - Ansible `destroy` runs a teardown playbook (`state: absent`). The user writes this playbook. The user names it in the `operations.destroy` override of the component, or in the type definition. Atmos never derives it. Without a declared playbook, the operation is unavailable and sends no state.
- **FR-015a**: While the Atmos Pro gate is open, the CLI MUST NOT run an emulated `destroy` unless `policy.destroy` is `true`. It MUST NOT run it on a component with `metadata.locked: true`. The gate is open when Atmos runs in a recognized CI and Atmos Pro is configured, the same condition as for the upload. `policy` never blocks a destroy that runs while the gate is closed (for example a user on a local terminal), native or emulated. `policy` never blocks a native destroy. In all cases, the CLI validates `policy.destroy` and sends it to Atmos Pro.
- **FR-016**: A command that does not reconcile MUST send no classified state. Examples are container `up`, `down`, `start` and `stop`.

**Configuration**

- **FR-017**: `atmos.yaml` MUST accept `components.<type>.pro.operations.<plan|apply|destroy>` with a `workflow` and custom `inputs`. Inputs support Atmos templates. Atmos resolves them for each component instance.
- **FR-018**: A component MUST be able to override one operation in its stack config. The component override wins. If there is no override, the type definition applies.
- **FR-019**: Stacks MUST accept an event map under `settings.pro`. The keys are `pull_request`, `merge_group`, `release` and `push`. The values are the operation names `plan`, `apply`, `destroy` or `none`. Activity keys use the same spelling as GitHub. `push` has no sub-keys. `closed` means closed without a merge. A close with a merge matches only `merged`.
- **FR-020**: Stacks MUST accept `settings.pro.policy` with these keys:
  - `plan_ttl` (default: no limit),
  - `destroy` (`true` or `false`, default `false`),
  - `drift_detection` (default: off).
- **FR-021**: Validation MUST reject each of these cases and MUST name the keys that cause it:
  - a stack that maps two apply sources, for example `pull_request.merged` and `release.published`, or `push` and `pull_request.merged`. The sources are `pull_request` (any activity, counted once), `merge_group`, `release` and `push`. Several `pull_request` activities that map to `apply` are one source and are valid,
  - an unknown operation name,
  - an unknown event key,
  - an invalid `plan_ttl`.
- **FR-022**: The existing `settings.pro` `workflows:` configuration MUST keep working with no change in behavior. Old and new forms MAY appear in one stack. The value type decides for each activity: a string is an operation name and an object is the legacy form. The apply-source validation in FR-021 looks only at new-form values. Legacy values keep their existing validation.
- **FR-023**: The JSON schemas, the generated schema docs and the website documentation MUST describe every new key.
- **FR-024**: The team MUST review each default that changes behavior (notably `policy.destroy: false`) for editions. The PR MUST record the result.

### Key Entities

- **Operation**: `plan`, `apply` or `destroy` for one component type. It has a native command, an `emulated` flag and an exit-code mapping.
- **Component state**: `in_sync`, `out_of_sync` or `failed`. It is the classified result of one operation.
- **Execution entry**: the result of one component in a record. It has the component, stack, operation, raw exit code, state, `deleted` flag and type-specific details.
- **Extension**: the versioned `data` structure of the record of one command. Several commands can share one entry shape.
- **Exit-code mapping**: exit code to state, with a `default`. It is built in for each type and users can configure it for custom types.
- **Event map**: for each stack, GitHub event and activity to operation name.
- **Policy**: for each stack, `plan_ttl`, `destroy` and `drift_detection`.

### Illustrative configuration (shape only, not final)

```yaml
# atmos.yaml
components:
  terraform:
    pro:
      operations:
        plan:    { workflow: atmos-terraform-plan.yaml }
        apply:   { workflow: atmos-terraform-apply.yaml, inputs: { github_environment: "{{ .vars.stage }}" } }
        destroy: { workflow: atmos-terraform-destroy.yaml }
  mytool:                      # a custom component type
    pro:
      operations:
        plan:
          command: check          # an existing command of the custom type
          exit_codes: { 0: in_sync, 3: out_of_sync, default: failed }
        apply:
          command: apply
          exit_codes: { 0: in_sync, default: failed }
```

```yaml
# stacks/.../prod.yaml
settings:
  pro:
    enabled: true
    pull_request: { opened: plan, synchronize: plan, reopened: plan }
    release:      { published: apply }
    policy:       { plan_ttl: 30m, drift_detection: true }
```

## Delivery Slicing *(stacked PRs)*

Each slice is an independent PR in one stack. Each PR changes fewer than 150 files and has its own tests and docs. The order follows the dependencies. Upload comes first.

| # | Slice | Depends on | Covers |
|---|-------|------------|--------|
| 1 | `describe affected` v2: `head_sha`, `base_sha`, plus Pact | none | FR-008, FR-009, FR-011 |
| 2 | Shared entry shape, state classification and `deleted` in every record (additive, Terraform stays v1) | none | FR-002, FR-005, FR-007 |
| 3 | `terraform destroy` extension, delivery wait, Pact | 2 | FR-004, FR-004a, FR-010, FR-011 |
| 4 | Helm, Helmfile and Kubernetes extensions, Pact | 2 | FR-001, FR-003, FR-011 |
| 5 | Ansible, Packer and Container extensions (native operations), Pact | 2 | FR-001, FR-016 |
| 6 | Operation declarations in the component registry, built-in mappings for all types | 2 | FR-013 |
| 7 | Emulated `plan` for Packer and Container (read-only lookups) | 5, 6 | FR-015 |
| 8 | Emulated `destroy` for Packer, Container and Ansible, limited by `policy.destroy` | 5, 6 | FR-015, FR-015a |
| 9 | Custom-type mapping in configuration | 6 | FR-014 |
| 10 | `operations`, event map, `policy`, schema and validation | 6 | FR-017–FR-022 |
| 11 | Documentation, JSON schemas, editions review, deprecation of `--upload` and `--upload-status` | 1–10 | FR-012, FR-023, FR-024 |

Slices 1, 2 and 6 can start in parallel. Slices 3–5 can run in parallel after slice 2 lands.

Slice 8 needs the `policy.destroy` key from slice 10. Until slice 10 lands, slice 8 reads the resolved policy. It treats `policy.destroy` as `false` for emulated destroys while the Atmos Pro gate is open.

## Assumptions

- Atmos Pro reads the `state` that the CLI classified and the raw exit code. For built-in types, it does not need the exit-code mapping from `atmos.yaml`.
- The existing envelope of the execution record, the gate and the out-of-band delivery of large payloads stay as they are.
- This feature does not include Atmos Pro change sets, commit order, triggers and the Atmos Pro migration of `workflows:` (tasks P1–P16).
- This feature does not include release and push uploads (tasks C6 and C7). They get their own spec.
- Approval stays a GitHub environment concern. The feature adds no `approval` key.
- Container runtime commands need their own model. They stay outside the operation set.
- `ansible-playbook --check` does not use the exit code to signal changes. So the built-in mapping of Ansible reads the play recap.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For all 7 component types, a run of each declared operation produces a classified state in the record that the recording stub receives. Before this feature, 6 of the 7 types sent none.
- **SC-002**: A multi-component run that runs N components sends exactly N entries. No component that ran is missing, also when some fail. Components that the run skipped have no entry.
- **SC-003**: Atmos Pro sees a destroy in 100% of the runs where upload is on. The delivery guarantee is the same as for apply.
- **SC-004**: A field rename in any new extension makes the contract tests fail in CI. A new optional field does not.
- **SC-005**: Existing repositories keep passing their current configuration validation. For unchanged commands, their uploads stay byte-identical, apart from additive fields.
- **SC-006**: A user can define the exit-code mapping of a custom component type in fewer than 10 lines of configuration and see correct states.
- **SC-007**: Validation rejects a stack with two apply sources. The error names both keys.
- **SC-008**: Every PR in the stack changes fewer than 150 files and passes CI on its own.
