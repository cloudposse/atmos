---

description: "Task list for component operations, execution upload and Pro configuration"
---

# Tasks: Component Operations, Execution Upload and Pro Configuration

**Input**: Design documents from `/specs/004-component-operations-upload/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: Included. The constitution requires test-first work, and the spec requires Pact contracts and a recording stub. Write each test task first and watch it fail.

**Organization**: Tasks are grouped by user story. Each task carries a **PR tag** (`PR1` to `PR11`) that matches the delivery plan in `plan.md`. A PR stack is a set of independent PRs. Each PR must change fewer than 150 files and pass CI on its own.

## Format: `[ID] [P?] [Story] Description (PR tag)`

- **[P]**: Can run in parallel (different files, no open dependency).
- **[Story]**: User story from `spec.md` (US1 to US7).
- Paths marked *(locate)* name a file that research did not confirm. Find the real file first, then edit it.

## Path Conventions

Single Go module at the repository root: `cmd/`, `internal/exec/`, `pkg/`, `website/`, `tests/`.

---

## Phase 1: Setup (shared test infrastructure)

**Purpose**: The helpers that every later test uses. They add no behavior.

- [X] T001 Record the baseline: run `go build ./... && go test ./pkg/proexec/... ./pkg/pro/... ./pkg/component/...` and note any failure that exists before this work (PR2)
- [ ] T002 [P] Add a cross-platform fake-command helper that uses the test binary and an env gate, in `pkg/proexec/proexectest/fakecmd.go`, with a test in `pkg/proexec/proexectest/fakecmd_test.go` (PR2) *(Moved to PR3, the first PR that runs a fake command.)*
- [ ] T003 [P] Add a recording stub of the Atmos Pro exec endpoint (`httptest`) in `pkg/proexec/proexectest/stub.go`, with a test in `pkg/proexec/proexectest/stub_test.go` (PR2) *(Moved to PR3, the first PR that asserts a recorded request.)*

---

## Phase 2: Foundational (blocks US1, US3, US4, US5, US6)

**Purpose**: The shared entry, the state type and the classification helper.

**Exception**: US2 (PR1) does not depend on this phase and can start now.

- [X] T004 [P] Write failing JSON tests for `ComponentExecEntry`, `State` and `Operation` in `pkg/pro/dtos/exec_entry_test.go` (PR2)
- [X] T005 Create `ComponentExecEntry`, `State` and `Operation` in `pkg/pro/dtos/exec_entry.go`. Fields follow `data-model.md`. The package must not import `internal/exec` (PR2)
- [X] T006 [P] Write failing table tests for entry building in `pkg/proexec/entry_test.go`. Cover exit code to state, unknown code with and without `default`, error to `failed`, and the destroy rule in FR-004a (PR2)
- [X] T007 Implement entry building in `pkg/proexec/entry.go` (PR2)
- [X] T008 [P] Write failing tests for `ExitCodeMapping` and `Result` in `pkg/component/operations_test.go` (PR2)
- [X] T009 Add `Result`, `ExitCodeMapping` and `OperationSpec` types in `pkg/component/operations.go` (PR2) *(Result and ExitCodeMapping only. `OperationSpec` moves to PR6, where the first caller needs it.)*
- [X] T010 Move the Terraform entry shape (`TerraformExecData`, `execNodeResult`) from `cmd/terraform/utils.go` to the shared entry. Keep every existing field and key name. Terraform stays at extension version 1 (PR2)
- [X] T011 Add `operation`, `exit_code` and `state` to Terraform entries in `cmd/terraform/utils.go`. Keep `cmd/terraform/utils_exec_metadata_test.go` passing (PR2)
- [X] T012 Carry `deleted` and `deletion_type` from `describe affected` into the entry (FR-007) in `internal/exec/describe_affected.go` and `cmd/terraform/utils.go`, with a test in `cmd/terraform/utils_exec_metadata_test.go` (PR2) *(Test only: `deleted` and `deletion_type` already reach the record through the `stacks` list. Terraform destroy wiring is T023 in PR3.)*

**Checkpoint (PR2)**: Terraform entries have `operation`, `state` and `deleted`. All existing Terraform tests pass. Open stacked PR 2 (`pull-request` skill, under 150 files).

---

## Phase 3: User Story 2 - Change sets have a commit and a base (Priority: P1)

**Goal**: `describe affected` sends `head_sha` and `base_sha` in extension version 2.

**Independent Test**: Run `describe affected` for a pull request, a push, a forced push and a merge queue event against the stub. Assert both fields.

- [X] T013 [P] [US2] Write failing tests for `head_sha` and `base_sha` on pull request, push, forced push and merge queue events in `internal/exec/describe_affected_upload_test.go` (PR1)
- [X] T014 [US2] Find where the `describe affected` extension is built and where the base is resolved (`pkg/ci/providers/github/base.go`) *(locate)*, and list the files in the PR description (PR1)
- [X] T015 [US2] Add `head_sha` and `base_sha` to the extension and move it to `version: 2` in `internal/exec/describe_affected.go` (PR1)
- [X] T016 [US2] Set `head_sha` to the pull request head on pull request events and to the checked-out commit otherwise (PR1)
- [X] T017 [US2] Handle an unknown base: send an empty `base_sha`, keep the existing fallback and never abort. Add a test (PR1)
- [ ] T018 [US2] Add a test that a version 1 reader still decodes the version 2 body in `pkg/pro/dtos/exec_test.go` (PR1)

**Checkpoint (PR1)**: US2 passes. Pact for this extension is in T041. Open stacked PR 1.

---

## Phase 4: User Story 1 - Every component run sends a classified result (Priority: P1)

**Goal**: Each command that runs an operation sends one record with one entry per component.

**Independent Test**: Run each type with its fake command against the stub. Assert operation, exit code and state for each component.

### Terraform destroy (PR3)

- [ ] T019 [P] [US1] Write a failing test that `terraform destroy` sends a Terraform entry with resource counts, in `cmd/terraform/utils_exec_metadata_test.go` (PR3)
- [ ] T020 [P] [US1] Write a failing test that `atmos terraform destroy` is on the delivery-wait allowlist in `pkg/proexec/classify_test.go` (PR3)
- [ ] T021 [US1] Extend `parseTerraformOutputMirror` and `buildTerraformExecData` to cover `destroy` in `cmd/terraform/utils.go` (PR3)
- [ ] T022 [US1] Add `atmos terraform destroy` to the allowlist in `pkg/proexec/classify.go` (PR3)
- [ ] T023 [US1] Apply the FR-004a state rule: `out_of_sync` after a destroy, `in_sync` for an instance that `describe affected` marks `deleted: true`. Add tests in `pkg/proexec/entry_test.go` (PR3)

### Helm, Helmfile, Kubernetes (PR4)

- [ ] T024 [P] [US1] Write failing tests for Helm entries (`changed` flag to state, error to `failed`) in `pkg/component/helm/exec_entry_test.go` (PR4)
- [ ] T025 [P] [US1] Write failing tests for Kubernetes entries in `pkg/component/kubernetes/exec_entry_test.go` (PR4)
- [ ] T026 [P] [US1] Write failing tests for Helmfile entries (detailed exit code to state) in `internal/exec/helmfile_exec_entry_test.go` (PR4)
- [ ] T027 [P] [US1] Implement the Helm entry and hook it into the Helm executor in `pkg/component/helm/exec_entry.go` (PR4)
- [ ] T028 [P] [US1] Implement the Kubernetes entry and hook in `pkg/component/kubernetes/exec_entry.go` (PR4)
- [ ] T029 [US1] Implement the Helmfile entry and hook in `internal/exec/helmfile.go`. Confirm how Helmfile reports changes *(locate)* (PR4)

### Ansible, Packer, Container (PR5)

- [ ] T030 [P] [US1] Write failing tests for the Ansible play recap parser with real recap text fixtures in `pkg/component/ansible/recap_test.go` (PR5)
- [ ] T031 [P] [US1] Write failing tests for Ansible, Packer and Container entries in `pkg/component/ansible/exec_entry_test.go`, `internal/exec/packer_exec_entry_test.go` and `pkg/component/container/exec_entry_test.go` (PR5)
- [ ] T032 [US1] Implement the recap parser in `pkg/component/ansible/recap.go`. `failed` or `unreachable` above 0 gives `failed`. `changed` above 0 gives `out_of_sync`. Otherwise `in_sync` (PR5)
- [ ] T033 [P] [US1] Implement the Ansible entry in `pkg/component/ansible/exec_entry.go` (PR5)
- [ ] T034 [P] [US1] Implement the Packer entry (native `build` as `apply`) in `internal/exec/packer.go` (PR5)
- [ ] T035 [P] [US1] Implement the Container entry (`build` plus `push` as `apply`) in `pkg/component/container/exec_entry.go` (PR5)
- [ ] T036 [US1] Add a test that commands outside the operation set (container `up`, `down`, `start`, `stop`) send no `state` (FR-016) in `pkg/component/container/exec_entry_test.go` (PR5)

### Multi-component runs (spread over PR4 and PR5)

- [ ] T037 [US1] Find how multi-component runs (`--affected`, `--all`, `--components`, `--query`) run for non-Terraform types *(locate)* and write the finding in the PR description (PR4)
- [ ] T038 [US1] Add a failing test for one record with N entries, a failed component and skipped components (FR-006, SC-002) in `cmd/terraform/utils_exec_metadata_test.go` and the matching non-Terraform test file (PR4)
- [ ] T039 [US1] Generalize the aggregate record builder (`terraformNodeHooks.recordExecResult` in `cmd/terraform/utils.go`) so other types can use it (PR4)
- [ ] T040 [US1] Wire the aggregate record for Helm, Helmfile, Kubernetes, Ansible, Packer and Container multi-component runs (PR5)

**Checkpoint**: PR3, PR4 and PR5 pass. Every operation of every type sends a classified entry to the stub. Open stacked PRs 3, 4 and 5.

---

## Phase 5: User Story 3 - Contracts protect every new extension (Priority: P1)

**Goal**: Each new or changed extension has a consumer Pact contract.

**Independent Test**: Rename one field in one extension. The contract test fails. Restore it. The test passes.

- [X] T041 [P] [US3] Add Pact interactions for `describe affected` v2 (`base_sha` present and empty) in `pkg/pro/consumer_pact_exec_describe_affected_test.go` (PR1)
- [ ] T042 [P] [US3] Add Pact interactions for `terraform destroy` (no changes, changes, failure) in `pkg/pro/consumer_pact_exec_destroy_test.go` (PR3)
- [ ] T043 [P] [US3] Add Pact interactions for Helm in `pkg/pro/consumer_pact_exec_helm_test.go` (PR4)
- [ ] T044 [P] [US3] Add Pact interactions for Helmfile in `pkg/pro/consumer_pact_exec_helmfile_test.go` (PR4)
- [ ] T045 [P] [US3] Add Pact interactions for Kubernetes in `pkg/pro/consumer_pact_exec_kubernetes_test.go` (PR4)
- [ ] T046 [P] [US3] Add Pact interactions for Ansible (recap changed 0, above 0, failed above 0) in `pkg/pro/consumer_pact_exec_ansible_test.go` (PR5)
- [ ] T047 [P] [US3] Add Pact interactions for Packer in `pkg/pro/consumer_pact_exec_packer_test.go` (PR5)
- [ ] T048 [P] [US3] Add Pact interactions for Container in `pkg/pro/consumer_pact_exec_container_test.go` (PR5)
- [ ] T049 [US3] Add a test that adding an optional field does not break an existing contract, and that renaming a field does, in `pkg/pro/consumer_pact_compat_test.go` (PR5)
- [ ] T050 [US3] Keep each new Pact file under 600 lines. Do not append to `pkg/pro/consumer_pact_test.go` (PR1 to PR5)

**Checkpoint**: Every extension has a contract. SC-004 passes.

---

## Phase 6: User Story 4 - Each component type declares its operations (Priority: P2)

**Goal**: One place for operations and mappings per type. Emulated operations are implemented.

**Independent Test**: A table test for each type feeds results to its mapping and asserts the state. A type with no declaration sends no entry.

### Declarations (PR6)

- [ ] T051 [P] [US4] Write failing tests for the `OperationProvider` registry lookup in `pkg/component/registry_test.go` (PR6)
- [ ] T052 [US4] Add the optional `OperationProvider` interface (`Operations()`, `Classify()`) in `pkg/component/operations.go` with a `//go:generate` `mockgen` directive, and register lookup in `pkg/component/registry.go` (PR6)
- [ ] T053 [P] [US4] Declare Terraform operations and its 0, 2, 1 mapping in `pkg/component/terraform/operations.go` with a test (PR6)
- [ ] T054 [P] [US4] Declare Helm operations in `pkg/component/helm/operations.go` with a test (PR6)
- [ ] T055 [P] [US4] Declare Kubernetes operations in `pkg/component/kubernetes/operations.go` with a test (PR6)
- [ ] T056 [P] [US4] Declare Ansible operations in `pkg/component/ansible/operations.go` with a test (PR6)
- [ ] T057 [P] [US4] Declare Container operations in `pkg/component/container/operations.go` with a test (PR6)
- [ ] T058 [P] [US4] Declare Helmfile operations in `internal/exec/helmfile_operations.go` with a test (PR6)
- [ ] T059 [P] [US4] Declare Packer operations in `internal/exec/packer_operations.go` with a test (PR6)
- [ ] T060 [US4] Derive the delivery-wait allowlist from the declarations plus Terraform `deploy` and `describe affected`. Keep `IsSyncCommand` as the only reader. Update `pkg/proexec/classify.go` and its test (PR6)
- [ ] T061 [US4] Replace the per-type entry hooks from PR3 to PR5 with calls to the declarations where they overlap (PR6)

### Emulated plan (PR7)

- [ ] T062 [P] [US4] Write failing tests for the `ArtifactStore` interface and registry, with fake stores, in `internal/exec/emulated/store_test.go` (PR7)
- [ ] T063 [US4] Add the `ArtifactStore` interface and registry in `internal/exec/emulated/store.go`, with a `mockgen` directive (PR7)
- [ ] T064 [P] [US4] Write failing tests for Container `plan` (image exists is `in_sync`, missing is `out_of_sync`, lookup error is `failed`) in `internal/exec/emulated/container_plan_test.go` (PR7)
- [ ] T065 [P] [US4] Implement the registry store with `go-containerregistry` in `internal/exec/emulated/container_store.go` (PR7)
- [ ] T066 [P] [US4] Write failing tests for Packer `plan` (template name plus content hash, and the HCP Packer fingerprint) in `internal/exec/emulated/packer_plan_test.go` (PR7)
- [ ] T067 [US4] Implement the Packer stores for AWS AMI (EC2 SDK as a direct dependency) and HCP Packer in `internal/exec/emulated/packer_store_ami.go` and `internal/exec/emulated/packer_store_hcp.go`. Run `go mod tidy` (PR7)
- [ ] T068 [US4] Apply a fixed 30-second timeout for each lookup, no retry, and report `failed` with the error text. Add a test (PR7)
- [ ] T069 [US4] Mark emulated entries with `emulated: true` and report an unsupported builder as unavailable with no state. Add tests (PR7)

### Emulated destroy (PR8)

- [ ] T070 [P] [US4] Write failing tests that the destroy guard follows `proexec.GateOpen` (open in CI with Atmos Pro configured, closed on a local terminal) in `pkg/proexec/gate_test.go` (PR8)
- [ ] T071 [US4] Reuse `proexec.GateOpen` in the guard. Add no new detection code (PR8)
- [ ] T072 [P] [US4] Write failing tests for the destroy guard: blocked while the gate is open and `policy.destroy` is `false`, blocked on `metadata.locked: true`, never blocked while the gate is closed or for a native destroy, in `internal/exec/emulated/destroy_guard_test.go` (PR8)
- [ ] T073 [US4] Add a minimal policy reader (`policy.destroy`, default `false`) in `pkg/pro/config/policy.go` (PR8)
- [ ] T074 [US4] Implement the destroy guard in `internal/exec/emulated/destroy_guard.go` (PR8)
- [ ] T075 [P] [US4] Implement Container `destroy` (tag removal through the registry API, not a local `rmi`) in `internal/exec/emulated/container_destroy.go` with a test (PR8)
- [ ] T076 [P] [US4] Implement Packer `destroy` (AMI deregistration, HCP version revoke) in `internal/exec/emulated/packer_destroy.go` with a test (PR8)
- [ ] T077 [P] [US4] Implement Ansible `destroy` (run the declared teardown playbook, unavailable without one) in `pkg/component/ansible/destroy.go` with a test (PR8)
- [ ] T078 [US4] State in the PR 8 description that the guard uses the same gate as the upload, and list the cases it blocks (research R8) (PR8)

**Checkpoint**: Every type declares its operations. Emulated operations run. Open stacked PRs 6, 7 and 8.

---

## Phase 7: User Story 5 - Users map exit codes for custom component types (Priority: P2)

**Goal**: A custom type names its commands and maps exit codes in `atmos.yaml`.

**Independent Test**: Configure a custom type, run it and assert the state. Configure an invalid mapping and assert the error.

- [ ] T079 [P] [US5] Write failing tests for the custom mapping (`2` to `out_of_sync`, unknown state name, unknown command name) in `pkg/component/custom/operations_test.go` (PR9)
- [ ] T080 [P] [US5] Write failing validation tests in `pkg/pro/config/operations_test.go` (PR9)
- [ ] T081 [US5] Add the custom `operations` types to `pkg/schema/pro.go` (PR9)
- [ ] T082 [US5] Implement operation validation in `pkg/pro/config/operations.go`. Errors name the key and the allowed values (PR9)
- [ ] T083 [US5] Implement the custom declaration and mapping in `pkg/component/custom/operations.go` (PR9)
- [ ] T084 [US5] Add the custom `operations` keys to `pkg/datafetcher/schema/atmos/config/1.0.json` (PR9)

**Checkpoint (PR9)**: US5 passes. Open stacked PR 9.

---

## Phase 8: User Story 6 - Operations, event map and policy in configuration (Priority: P2)

**Goal**: `operations`, the event map and `policy` validate and resolve.

**Independent Test**: Validate fixture stacks. Valid ones pass. Two apply sources, an unknown operation and an unknown event key fail with precise messages.

- [ ] T085 [P] [US6] Write failing tests for event map validation, using the dev, prod and preview examples from the model as fixtures, in `pkg/pro/config/events_test.go` (PR10)
- [ ] T086 [P] [US6] Write failing tests for the apply-source rule (research R10), including the preview stack with several `pull_request` activities, in `pkg/pro/config/apply_source_test.go` (PR10)
- [ ] T087 [P] [US6] Write failing tests for mixed old and new forms in one stack (value type decides) in `pkg/pro/config/mixed_form_test.go` (PR10)
- [ ] T088 [P] [US6] Write failing tests for `policy` defaults and an invalid `plan_ttl` in `pkg/pro/config/policy_test.go` (PR10)
- [ ] T089 [P] [US6] Write failing tests for override resolution (component override, then type definition) in `pkg/pro/config/resolve_test.go` (PR10)
- [ ] T090 [US6] Implement the event map types and validation in `pkg/pro/config/events.go` (PR10)
- [ ] T091 [US6] Implement the apply-source rule on the merged stack in `pkg/pro/config/apply_source.go` (PR10)
- [ ] T092 [US6] Extend `pkg/pro/config/policy.go` with `plan_ttl` and `drift_detection` and their defaults (PR10)
- [ ] T093 [US6] Implement override resolution in `pkg/pro/config/resolve.go` (PR10)
- [ ] T094 [US6] Find where `atmos validate stacks` should call the new validator *(locate)* and wire it in (PR10)
- [ ] T095 [US6] Add the event map and `policy` keys to `pkg/datafetcher/schema/stacks/stack-config/1.0.json` and `pkg/datafetcher/schema/atmos/config/1.0.json`, with a golden drift test (PR10)
- [ ] T096 [US6] Add fixtures under `tests/fixtures/scenarios/pro-operations/` for dev, prod, preview and the two-apply-source failure. Do not edit `tests/test-cases/` or `tests/testdata/` (PR10)
- [ ] T097 [US6] Replace the PR8 policy stub with the full reader and keep the PR8 tests passing (PR10)

**Checkpoint (PR10)**: US6 passes. Open stacked PR 10.

---

## Phase 9: User Story 7 - Old upload flags are deprecated (Priority: P3)

**Goal**: `--upload` and `--upload-status` still work and print a deprecation notice.

**Independent Test**: Run each flag. Assert one warning and unchanged exit behavior.

- [ ] T098 [P] [US7] Write failing tests for the deprecation notice on `--upload` (`describe affected`, `list instances`) and `--upload-status` (plan, deploy) in `cmd/describe_affected_test.go` and the matching command test files (PR11)
- [ ] T099 [US7] Find the existing deprecated-flag pattern in `pkg/flags` *(locate)* (research R13) and use it (PR11)
- [ ] T100 [US7] Mark the flags deprecated through `ui.Warning`. Name the replacement in the notice (PR11)

---

## Phase 10: Polish and cross-cutting (PR11)

- [ ] T101 [P] Document `components.<type>.pro.operations`, the event map and `policy` in `website/docs/pro/pro.mdx` and the matching configuration pages. Use `<dl>` for keys (PR11)
- [ ] T102 [P] Document the deprecation of `--upload` and `--upload-status` in the command docs under `website/docs/cli/commands/` (PR11)
- [ ] T103 Run the `editions` skill for `policy.destroy: false` and record the outcome in the PR (FR-024, research R12) (PR11)
- [ ] T104 Build the website with `cd website && npm run build`. Fix broken links (PR11)
- [ ] T105 Follow the `pull-request` skill for each PR: label, and for `minor` PRs a blog post in `website/blog/` and a roadmap update in `website/src/data/roadmap.js` (PR11)
- [ ] T106 If PR11 passes 120 changed files, split it into 11a (docs) and 11b (deprecation) (PR11)
- [ ] T107 Run `atmos lint --changed` and fix findings in every PR
- [ ] T108 Check patch coverage at or above 80% in every PR (`atmos test --coverage`)
- [ ] T109 Check file size (under 600 lines) and complexity (`cyclop` 15, `funlen` 60) in every new file
- [ ] T110 Run the checks in `quickstart.md` from top to bottom
- [ ] T111 Check each success criterion SC-001 to SC-008 against the tests, and list the evidence in the PR 11 description

---

## Dependencies and Execution Order

### Phase dependencies

- **Phase 1** has none. **Phase 2** needs Phase 1.
- **US2 (Phase 3, PR1)** needs nothing. It can start on day one.
- **US1 (Phase 4)** and **US3 (Phase 5)** need Phase 2.
- **US4 (Phase 6)** needs Phase 2. PR7 and PR8 also need PR5 and PR6.
- **US5 (Phase 7)** needs PR6.
- **US6 (Phase 8)** needs PR6. T097 needs PR8.
- **US7 and Polish** need PR1 to PR10.

### PR stack order

`PR1` and `PR2` first. Then `PR3`, `PR4`, `PR5` and `PR6`. Then `PR7`, `PR8`, `PR9` and `PR10`. Then `PR11`.

```text
PR1 ─────────────────────────────────────────┐
PR2 ──┬── PR3                                │
      ├── PR4                                │
      ├── PR5 ──┬── PR7 ──┐                  │
      └── PR6 ──┤         ├── (PR8 ← PR10)   ├── PR11
                ├── PR8 ──┘                  │
                ├── PR9                      │
                └── PR10 ────────────────────┘
```

### Parallel opportunities

- T002 and T003. T004, T006 and T008.
- All Pact tasks T041 to T048.
- T053 to T059 (one declaration for each type).
- T085 to T089 (independent test files).
- PR3, PR4 and PR5 can run in parallel after PR2.

---

## Implementation Strategy

### MVP first

1. Phase 1 and Phase 2 (PR2).
2. US2 (PR1) in parallel.
3. US1 for Terraform destroy (PR3). Stop and check against the stub.
4. Then the remaining types (PR4, PR5) and the contracts (US3).

The MVP is PR1, PR2 and PR3. With these, Atmos Pro keys sets by commit and base and sees a Terraform destroy.

### Incremental delivery

1. Upload (PR1 to PR5), with Pact in each PR.
2. Operations (PR6 to PR8).
3. Configuration (PR9, PR10).
4. Docs and deprecation (PR11).

## Notes

- Each PR must pass CI on its own and stay under 150 files. Check with `git diff --stat origin/main...HEAD` before opening it.
- Never use `--no-verify`. Never edit golden snapshots by hand.
- Do not create GitHub issues for work that has not merged.
