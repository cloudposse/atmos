# Tasks: Component Output Contract

**Input**: Design documents in `specs/005-component-output-contract/` (plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md).

**Tests**: Required. The constitution makes tests first and 80% coverage mandatory. Each implementation task has a test task before it.

**Format**: `- [ ] T### [P?] [US?] Description with file path`. `[P]` means a different file and no dependency on an open task.

**PR mapping**: Each phase names the PR (slice) that delivers it. Each PR stays under 150 changed files (SC-007). PR order follows the spec's Delivery Slicing.

## Phase 1: Setup and first test (PR 1, label `no-release`)

**Purpose**: Verify the open items of research.md and add the plain `describe affected` test (FR-015). The output contract is not needed here.

- [ ] T001 Verify R5 in code: read `pkg/component/graph.go`, `pkg/component/dependencies.go` and `pkg/schema/dependencies.go`. Write the result (which kinds are accepted as dependency targets) into the "To verify" line of R5 in `specs/005-component-output-contract/research.md`.
- [ ] T002 [P] Verify R4 and R1: find the existing skip flag for YAML functions on describe commands and how `skip` reaches `processNodesWithContext` in `internal/exec/yaml_func_utils.go`. Record the real flag name and path in R4.
- [ ] T003 [P] Count shared component names across types in `tests/fixtures/` and `examples/` (R9). Record the count and the paths in R9.
- [ ] T004 Create the fixture `tests/fixtures/scenarios/describe-affected-mixed-types/` with `atmos.yaml`, a stack, and four components (container, terraform, helmfile, packer) linked with `settings.depends_on`. Use the layout of `tests/fixtures/scenarios/dependencies-components-inheritance`. Do not edit anything under `tests/test-cases/`.
- [ ] T005 Write a failing test in `internal/exec/describe_affected_mixed_types_test.go`: change a file of the container component, run `describe affected`, assert that all dependent components of the other types are listed. Assert the first and the last element by value.
- [ ] T006 Make T005 pass. If a kind is not accepted (T001), extend the accepted kinds in `pkg/component/dependencies.go` using the component registry, not a fixed list.

**Checkpoint**: `go test ./internal/exec -run DescribeAffectedMixedTypes` passes.

## Phase 2: Foundational contract package (PR 2, label `no-release`)

**Purpose**: The contract, registry, cache and errors. Blocks all user stories.

- [ ] T007 [P] Add sentinels `ErrOutputNotFound`, `ErrOutputKeyNotFound`, `ErrOutputMetadataEmpty`, `ErrOutputLookupTimeout`, `ErrOutputAmbiguousComponent` to `errors/errors.go`.
- [ ] T008 [P] Write failing tests for the types in `pkg/component/output/reader_test.go`: `OutputSet`, `OutputValue`, `OutputContract` per `data-model.md`.
- [ ] T009 Implement `pkg/component/output/reader.go`: the `OutputReader` interface, `ComponentRef`, `OutputSet`, `OutputValue`, `OutputContract` (contracts/output-reader.md). Add `//go:generate` for mockgen.
- [ ] T010 [P] Write failing tests in `pkg/component/output/registry_test.go`: register, look up by type, unknown type, duplicate registration.
- [ ] T011 Implement `pkg/component/output/registry.go` (`Register`, `ReaderFor`). Follow `pkg/store/registry.go`.
- [ ] T012 [P] Write failing tests in `pkg/component/output/cache_test.go`: one lookup for 50 parallel readers (SC-010), same value for all, failure stored and reported without a second call, `Invalidate` forces a new lookup, nothing kept across two cache objects. Use `-race`.
- [ ] T013 Implement `pkg/component/output/cache.go`: command-scoped cache with single-flight and a failure memo (FR-008b).
- [ ] T014 [P] Write failing tests in `pkg/component/output/resolve_test.go`: find the single type for a name in a stack; two types give `ErrOutputAmbiguousComponent` with both types in the message.
- [ ] T015 Implement `pkg/component/output/resolve.go`.
- [ ] T016 Generate the mock for `OutputReader` with `go generate ./pkg/component/output/...`.

**Checkpoint**: `go test -race ./pkg/component/output/...` passes.

## Phase 3: User Story 1 - A component reads the output of another type (P1) (PR 2 continued, label `minor`)

**Goal**: A Terraform component reads the image and digest of a container component with `!output`.

**Independent Test**: Container and Terraform components with a mock registry. A plan receives `image` and `digest`.

- [ ] T017 [P] [US1] Add the tag constant for `!output` in `pkg/utils/yaml_utils.go` (constant only, no new function).
- [ ] T018 [US1] Write failing tests in `internal/exec/yaml_func_output_test.go` for the contract table in `contracts/output-function.md`: value, unknown key (FR-004), no output (FR-005), empty metadata key (FR-002b), timeout 30 s with no retry (FR-007b), identity error without the secret (FR-007d). Use the mock reader.
- [ ] T019 [US1] Implement `internal/exec/yaml_func_output.go`: parse `<component> [<stack>] <key>`, resolve the type, call the cache and the reader, return the value.
- [ ] T020 [US1] Add the dispatch case in `internal/exec/yaml_func_utils.go` next to `!terraform.state`. Respect the existing skip list.
- [ ] T021 [P] [US1] Write failing tests in `pkg/component/container/output_test.go`: identifying keys `image`, `digest` strict; metadata `built_at`, `commit`, `tags` may be empty; registry unreachable fails with the cause. Use a mocked `Lookup`.
- [ ] T022 [US1] Implement `pkg/component/container/output.go` and register it in `init()`. Reuse the registry client from spec 004 if R6 confirms it.
- [ ] T023 [US1] Build the identity for the source component the way `processTagTerraformStateWithContext` does (FR-007d). Add a test that the reader's identity is never used.
- [ ] T024 [US1] Add the Terraform reader in `pkg/component/terraform/output.go` that delegates to the existing `!terraform.state` code. Test that `!terraform.output` and `!terraform.state` results are unchanged.
- [ ] T025 [US1] Add the end-to-end scenario in `tests/fixtures/scenarios/output-container-to-terraform/` and a test in `internal/exec/output_container_terraform_test.go` (quickstart steps 1 to 2).

**Checkpoint**: A Terraform component reads a container image with `!output`.

## Phase 4: User Story 2 - Every type publishes a defined set of outputs (P1) (PRs 3 to 5, label `minor`)

**Goal**: The mandatory keys of FR-002 for the six remaining types. Each task pair can be its own PR.

**Independent Test**: For each type, a mocked lookup returns the mandatory keys and the read exposes them.

- [ ] T026 [P] [US2] Test then implement the Packer reader in `pkg/component/packer/output_test.go` and `output.go`: identifying `artifact_id`, metadata `built_at`, `commit`, `tags`. Reuse the AMI and HCP Packer lookup from spec 004.
- [ ] T027 [P] [US2] Test then implement the Helm reader in `pkg/component/helm/output_test.go` and `output.go`: `release`, `namespace`, `revision`.
- [ ] T028 [P] [US2] Test then implement the Helmfile reader in `pkg/component/helmfile/output_test.go` and `output.go`: `release`, `namespace`, `revision`.
- [ ] T029 [P] [US2] Test then implement the Kubernetes reader in `pkg/component/kubernetes/output_test.go` and `output.go`: `namespace` and the resource names.
- [ ] T030 [US2] Add the Ansible `output.command` key to the Ansible config in `pkg/component/ansible/config.go` and the schemas in `pkg/datafetcher/schema/` (FR-007a).
- [ ] T031 [US2] Test then implement the Ansible reader in `pkg/component/ansible/output_test.go` and `output.go`: run the command through the Atmos shell, JSON object on stdout, 30 s limit, non-zero exit and non-object output fail the read (FR-007c). No platform binary in tests: use the test binary as the command.
- [ ] T032 [US2] Add a contract test in `pkg/component/output/contract_test.go` that asserts the mandatory keys of every registered type against `data-model.md` (SC-002). Use `require.Positive` on the count of types.
- [ ] T033 [US2] Verify the failed-run rule (FR-006): a mocked failed run leaves the earlier output and creates no partial outputs.

**Checkpoint**: SC-002 passes for all seven types.

## Phase 5: User Story 3 - Declared dependencies across types (P2) (PR 6, label `no-release` or `patch`)

**Goal**: `dependencies.components` accepts all seven types and `describe affected` lists readers (FR-009, FR-011).

**Independent Test**: Change only the source. `describe affected` lists the reader.

- [ ] T034 [US3] Write failing tests in `pkg/component/dependencies_test.go`: every registered type is a valid `kind`; an unsupported kind fails with the list of supported types.
- [ ] T035 [US3] Make the accepted kinds come from the component registry in `pkg/component/dependencies.go` and `pkg/schema/dependencies.go` (update the `Kind` comment).
- [ ] T036 [US3] Add a test that an output reference alone does not make the reader affected (FR-011) in `internal/exec/describe_affected_output_ref_test.go`.
- [ ] T037 [US3] Update the stack manifest schema for the new kinds in `pkg/datafetcher/schema/`.

## Phase 6: User Story 4 - Existing functions keep working (P2) (with PR 2)

**Goal**: SC-004 and FR-012.

- [ ] T038 [US4] Run the existing tests for `!terraform.output`, `!terraform.state`, `!store`, `!exec` unchanged (`go test ./internal/exec -run 'YamlFunc|Terraform'`) and record the result in the PR body.
- [ ] T039 [US4] Add a regression test in `internal/exec/yaml_func_output_compat_test.go`: a stack that mixes `!terraform.state` and `!output` of a Terraform source gives the same value from both.

## Phase 7: Describe-time behavior and cache wiring (PR 2 or PR 6)

**Purpose**: FR-008a, FR-008b, SC-009.

- [ ] T040 Write failing tests in `internal/exec/yaml_func_output_describe_test.go`: describe-style commands return the placeholder `<output:component/stack/key>` and make no external call, and run no Ansible command (SC-009); with the flag they read live; run commands always read live.
- [ ] T041 Add the flag `--resolve-outputs` and `ATMOS_RESOLVE_OUTPUTS` with `flags.NewStandardParser()` on the describe-style commands, using the path found in T002. No direct Viper calls.
- [ ] T042 Create the command-scoped cache object where the resolution context is created (`internal/exec/yaml_func_resolution_context.go`) and call `Invalidate` after a component run in the same command.
- [ ] T043 Add a test for the cycle edge case: a reader and a source that read each other produce an error that names both components.

## Phase 8: User Story 5 - Atmos Pro receives outputs safely (P3) (PR 7, label `minor`)

**Goal**: FR-010, FR-010a, SC-006.

**Independent Test**: A run with a sensitive output in CI with Atmos Pro. The record has the value masked.

- [ ] T044 [P] [US5] Write failing tests in `pkg/pro/dtos/outputs_test.go` for the `outputs` v1 shape in `contracts/execution-record-outputs-v1.md`, including the `error` form.
- [ ] T045 [US5] Implement the outputs part with `proexec.VersionedData(1, "outputs", payload)` in `pkg/proexec/outputs.go`. A failed read puts the error in the record and never stops the upload.
- [ ] T046 [US5] Write failing masking tests in `pkg/proexec/outputs_masking_test.go` with real samples: a registry token in an image label, a sensitive Terraform output, a Helm value. Then apply the existing masking pass before upload.
- [ ] T047 [US5] Add the size-limit test: a payload over the limit uses the existing out-of-band path (FR-010a).
- [ ] T048 [US5] Add a Pact consumer interaction in `pkg/pro/consumer_pact_outputs_test.go` (build tag `pact`) and regenerate `pacts/atmos-AtmosPro.json`. Check that the existing extensions are unchanged.

## Phase 9: Unique-name rule (PR 8, label `major`)

**Purpose**: FR-016, SC-008. Breaking change, its own PR.

- [ ] T049 Invoke the `editions` skill and record the decision (journal entry or candidate note) in the PR body (FR-014).
- [ ] T050 Write failing tests in `pkg/stack/unique_names_test.go`: two types with one name in one stack fail with both components and both types named; a stack with unique names passes; the check runs for every stack.
- [ ] T051 Implement the check in the stack processing step and add a sentinel and a hint ("rename one of the components") using the error builder.
- [ ] T052 Fix any fixture or example that fails the new check, using the count from T003. Do not edit files under `tests/test-cases/` or `tests/testdata/`. Ask the user before changing them.
- [ ] T053 Write the migration note and a blog post (`website/blog/YYYY-MM-DD-unique-component-names.mdx`, `changelog` skill) and update `website/src/data/roadmap.js` with the `roadmap` skill. Do not touch `featured[]`.

## Phase 10: Documentation and polish (PR 9, label `no-release`)

- [ ] T054 [P] Document the `!output` function in `website/docs/` with `<dl>` for arguments (YAML functions page), the per-type keys table, the flag, the Ansible `output.command` key, and the dependency note of FR-011. Verify slugs before linking.
- [ ] T055 [P] Update the `atmos-yaml-functions` skill and the schema docs for the new function and keys.
- [ ] T056 Build the website: `cd website && npm run build`.
- [ ] T057 Run `go build ./... && atmos test` and `atmos lint --changed`. Fix findings.
- [ ] T058 Count changed files for each PR against its parent and confirm each is under 150 (SC-007).
- [ ] T059 Walk through `quickstart.md` against the fixtures and confirm steps 1 to 4.

## Dependencies and order

- Phase 1 has no dependency. It is PR 1.
- Phase 2 blocks Phases 3 to 8.
- Phase 3 (US1) needs Phase 2 and the dependency check of T001.
- Phase 4 (US2) needs Phase 2. Tasks T026 to T029 are independent of each other.
- Phase 5 (US3) needs T001 and T006. It can start after Phase 1.
- Phase 7 needs Phase 3 (the function exists). T042 needs T013.
- Phase 8 (US5) needs Phases 3 and 4.
- Phase 9 is independent of the others and ships last because it is breaking.
- Phase 10 comes last.

## Parallel examples

- Phase 1: T002 and T003 together.
- Phase 2: T007, T008, T010, T012 and T014 together (different files).
- Phase 4: T026, T027, T028 and T029 together, one PR each.

## Implementation strategy

1. **MVP**: Phases 1, 2, 3, 6 and 7. This gives a container-to-Terraform chain with `!output`, describe safety and the cache.
2. Add one type at a time (Phase 4). Each is independently shippable.
3. Add declared dependencies (Phase 5) and Atmos Pro delivery (Phase 8).
4. Ship the unique-name rule (Phase 9) last. It breaks stacks, so it needs the editions review and migration note.

## Notes

- Do not commit the spec files to a PR branch that only changes code unless asked. Docs of this feature stay in `specs/`.
- Signed commits only. A signing failure blocks the commit. Report it and wait for the user.
- Labels are per PR. Foundation PRs use `no-release`. The PR that makes `!output` usable uses `minor` with a blog post and a roadmap update.
