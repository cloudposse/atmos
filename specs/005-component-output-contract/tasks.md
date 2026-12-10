# Tasks: Component Output Contract

**Input**: Design documents in `specs/005-component-output-contract/` (plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md).

**Tests**: Required. The constitution makes tests first and 80% coverage mandatory. Each implementation task has a test task before it.

**Format**: `- [ ] T### [P?] [US?] Description with file path`. `[P]` means a different file and no dependency on an open task.

**PR mapping**: One PR with the `major` label carries every phase (clarification 2026-12-10). It stays under 150 changed files (SC-007). The phase names below keep the old slice names for history. If the count passes 149, T065 moves to its own PR first.

## Phase 1: Setup and first test (slice 1)

**Purpose**: Verify the open items of research.md and add the plain `describe affected` test (FR-015). The output contract is not needed here.

- [X] T001 Verify R5 in code: read `pkg/component/graph.go`, `pkg/component/dependencies.go` and `pkg/schema/dependencies.go`. Write the result (which kinds are accepted as dependency targets) into the "To verify" line of R5 in `specs/005-component-output-contract/research.md`.
- [X] T002 [P] Verify R4 and R1: find the existing skip flag for YAML functions on describe commands and how `skip` reaches `processNodesWithContext` in `internal/exec/yaml_func_utils.go`. Record the real flag name and path in R4.
- [X] T003 [P] Count shared component names across types in `tests/fixtures/` and `examples/` (R9). Record the count and the paths in R9.
- [X] T004 Build the mixed-type stacks in memory in `internal/exec/describe_dependents_mixed_types_test.go` (container, terraform, helmfile, packer; legacy and modern dependencies). No fixture tree is needed, so nothing is added under `tests/`.
- [X] T005 Write the test in `internal/exec/describe_dependents_mixed_types_test.go`: `ExecuteDescribeDependents` on the container component lists the terraform, helmfile and packer dependents that declare `kind: container`, and not the legacy or kind-less entries. It found that a link across types needs an explicit `kind`.
- [X] T006 No code change needed: `kind: container` already works for dependents (see R5). The test pins this and research.md records it.

**Checkpoint**: `go test ./internal/exec -run TestDescribeDependents_AcrossComponentTypes` passes.

## Phase 2: Foundational contract package (slice 2)

**Purpose**: The contract, registry, cache and errors. Blocks all user stories.

- [X] T007 [P] Add sentinels `ErrOutputNotFound`, `ErrOutputKeyNotFound`, `ErrOutputMetadataEmpty`, `ErrOutputLookupTimeout`, `ErrOutputAmbiguousComponent` to `errors/errors.go`.
- [X] T008 [P] Write failing tests for the types in `pkg/component/output/reader_test.go`: `OutputSet`, `OutputValue`, `OutputContract` per `data-model.md`.
- [X] T009 Implement `pkg/component/output/reader.go`: the `OutputReader` interface, `ComponentRef`, `OutputSet`, `OutputValue`, `OutputContract` (contracts/output-reader.md). Add `//go:generate` for mockgen.
- [X] T010 [P] Write failing tests in `pkg/component/output/registry_test.go`: register, look up by type, unknown type, duplicate registration.
- [X] T011 Implement `pkg/component/output/registry.go` (`Register`, `ReaderFor`). Follow `pkg/store/registry.go`.
- [X] T012 [P] Write failing tests in `pkg/component/output/cache_test.go`: one lookup for 50 parallel readers (SC-010), same value for all, failure stored and reported without a second call, `Invalidate` forces a new lookup, nothing kept across two cache objects. Use `-race`.
- [X] T013 Implement `pkg/component/output/cache.go`: command-scoped cache with single-flight and a failure memo (FR-008b).
- [X] T014 [P] Write failing tests in `pkg/component/output/resolve_test.go`: find the single type for a name in a stack; two types give `ErrOutputAmbiguousComponent` with both types in the message.
- [X] T015 Implement `pkg/component/output/resolve.go`.
- [X] T016 Generate the mock for `OutputReader` with `go generate ./pkg/component/output/...`.

**Checkpoint**: `go test -race ./pkg/component/output/...` passes.

## Phase 3: User Story 1 - A component reads the output of another type (P1) (slice 2)

**Goal**: A Terraform component reads the image and digest of a container component with `!stack.output`.

**Independent Test**: Container and Terraform components with a mock registry. A plan receives `image` and `digest`.

- [X] T017 [P] [US1] Add the tag constant for `!stack.output` in `pkg/utils/yaml_utils.go` (constant only, no new function).
- [X] T018 [US1] Write failing tests in `internal/exec/yaml_func_output_test.go` for the contract table in `contracts/output-function.md`: value, unknown key (FR-004), no output (FR-005), empty metadata key (FR-002b), timeout 30 s with no retry (FR-007b), identity error without the secret (FR-007d). Use the mock reader.
- [X] T019 [US1] Implement `internal/exec/yaml_func_output.go`: parse `<component> [<stack>] <key>`, resolve the type, call the cache and the reader, return the value.
- [X] T020 [US1] Add the dispatch case in `internal/exec/yaml_func_utils.go` next to `!terraform.state`. Respect the existing skip list.
- [X] T021 [P] [US1] Write failing tests in `pkg/component/container/output_test.go`: identifying keys `image`, `digest` strict; metadata `built_at`, `commit`, `tags` may be empty; registry unreachable fails with the cause. Use a mocked `Lookup`.
- [X] T022 [US1] Implement `pkg/component/container/output.go` and register it in `init()`. Reuse the registry client from spec 004 if R6 confirms it.
- [X] T023 [US1] Source identity for the container reader (FR-007d). Done in `pkg/component/container/output.go`: when the source component declares `auth`, its default identity signs in through `registryauth.Authenticate`; a failed sign-in stops the read; no `auth` section uses the default keychain. The Terraform reader reuses the existing lookup auth.
- [X] T024 [US1] Add the Terraform reader in `pkg/component/terraform/output.go` that delegates to the existing `!terraform.state` code. Test that `!terraform.output` and `!terraform.state` results are unchanged.
- [X] T025 [US1] Add the end-to-end scenario in `tests/fixtures/scenarios/output-container-to-terraform/` and a test in `internal/exec/output_container_terraform_test.go` (quickstart steps 1 to 2). (Done: fixture `tests/fixtures/scenarios/output-container-to-terraform/` and `internal/exec/output_container_terraform_test.go`. It uses a mock reader, because `pkg/component/container` imports `internal/exec`. Both the live read and the no-call describe are covered.)

**Checkpoint**: A Terraform component reads a container image with `!stack.output`.

## Phase 4: User Story 2 - Every type publishes a defined set of outputs (P1) (slices 3 to 5)

**Goal**: The mandatory keys of FR-002 for the six remaining types. Each task pair is one unit of review.

**Independent Test**: For each type, a mocked lookup returns the mandatory keys and the read exposes them.

- [X] T026 [P] [US2] Test then implement the Packer reader in `pkg/component/packer/output_test.go` and `output.go`: identifying `artifact_id`, metadata `built_at`, `commit`, `tags`. Reuse the AMI and HCP Packer lookup from spec 004. (Done in `pkg/component/packer/output.go`, but it reads the build manifest that Packer wrote, not the cloud. OPEN: the `ArtifactVerifier` has no default, so no AMI or HCP Packer check runs. Spec 004 has no lookup on this branch to reuse; an EC2 or HCP client is a new dependency and needs a decision.) (OPEN: the cloud confirmation of FR-007e is not built. The reader uses the manifest only. See T061.)
- [X] T027 [P] [US2] Test then implement the Helm reader in `pkg/component/helm/output_test.go` and `output.go`: `release`, `namespace`, `revision`. (Done in `pkg/component/helm/output.go`. Cluster access uses the ambient kubeconfig, not the source component's identity: OPEN for FR-007d.)
- [X] T028 [P] [US2] Test then implement the Helmfile reader in `pkg/component/helmfile/output_test.go` and `output.go`: `release`, `namespace`, `revision`. (Done in `pkg/component/helmfile/output.go`. Atmos does not parse the helmfile, so the release comes from `output.release`, defaulting to the component name. The revision comes from the Helm lookup. Identity: OPEN as for Helm.)
- [X] T029 [P] [US2] Test then implement the Kubernetes reader in `pkg/component/kubernetes/output_test.go` and `output.go`: `namespace` and the resource names. (Done in `pkg/component/kubernetes/output.go`: keys `namespace` and `resources` (`Kind/name` list), each object confirmed in the cluster. Files are resolved without a folder prefix. Identity: OPEN as for Helm.)
- [X] T030 [US2] Add the Ansible `output.command` key to the Ansible config in `pkg/component/ansible/config.go` and the schemas in `pkg/datafetcher/schema/` (FR-007a). (Done in `pkg/datafetcher/schema/atmos/manifest/1.0.json` (`output.command` on the Ansible manifest). No `config.go` change: the reader reads the section map.)
- [X] T031 [US2] Test then implement the Ansible reader in `pkg/component/ansible/output_test.go` and `output.go`: run the command through the Atmos shell, JSON object on stdout, 30 s limit, non-zero exit and non-object output fail the read (FR-007c). No platform binary in tests: use the test binary as the command. (Done in `pkg/component/ansible/output.go`. The command runs in the Atmos shell in the component directory with the component `env`. The source identity and masking are NOT applied yet. The declaration is the component key `output.command`.)
- [X] T032 [US2] Add a contract test in `pkg/component/output/contract_test.go` that asserts the mandatory keys of every registered type against `data-model.md` (SC-002). Use `require.Positive` on the count of types. (Done in `cmd/output_contract_test.go`.)
- [X] T033 [US2] Test the failed-run rule (FR-006) in `pkg/component/output/failed_run_test.go`: a reader whose source failed on its last run returns what the real system holds now (the earlier output), never a partial set, and a source with no output at all gives `ErrOutputNotFound`. Add a negative test: a successful run is not affected.
- [X] T065 [US2] Add an Atmos identity kind for HCP service principals (client ID and client secret from a secret source, never inline), following the identity and provider registries in `pkg/auth/`: the kind constant in `pkg/auth/types/constants.go`, the identity in `pkg/auth/identities/`, its schema in `pkg/datafetcher/schema/`, docs under `website/docs/`, and masking of the secret. The HCP Packer lookup of T061 authenticates with it (FR-007d, FR-007e). Tests use a fake token endpoint. Decide the kind name in this task and record it in `research.md`. (SCOPE: this is a new authentication feature. Count the files before it joins the one PR; if the PR passes 149 files, this task is the first candidate to move to its own PR.)
- [X] T061 [US2] Build the Packer cloud lookups of FR-007e behind the `ArtifactVerifier` interface in `pkg/component/packer/`, registered by builder type: (a) AWS for `amazon-*` builders, `ec2 DescribeImages` by AMI ID through the AWS SDK, with the source identity (FR-007d); promote `service/ec2` from indirect to direct in `go.mod`; (b) HCP Packer through its HTTP API with a small client, no HCP SDK. Any other builder fails with an error that names the builder. Tests use a fake verifier, plus a table test for each builder error. Cross-platform, no `packer` binary.
- [X] T064 [US2] Pass the source identity to the Packer AWS verifier of T061 (FR-007d). Test that the verifier receives the source identity, not the reader's.
- [X] T062 [US2] Use the source component's identity for the reads of Helm, Helmfile and Kubernetes (FR-007d): build the kubeconfig from the identity the way each component does for its own commands, in `pkg/component/helm/output.go`, `pkg/component/helmfile/output.go` and `pkg/component/kubernetes/output.go`. Tests use a fake authenticator and prove that the reader's identity is not used. Add a negative test: a source with no `auth` section uses the ambient default.
- [X] T063 [US2] Run the declared Ansible command with the environment variables of the source identity (FR-007d) in `pkg/component/ansible/output.go`, and mask the identity's secrets in its output. Test with a fake authenticator.

**Checkpoint**: SC-002 passes for all seven types.

## Phase 5: User Story 3 - Declared dependencies across types (P2) (slice 6)

**Goal**: `dependencies.components` accepts all seven types and `describe affected` lists readers (FR-009, FR-011).

**Independent Test**: Change only the source. `describe affected` lists the reader.

- [X] T034 [US3] Write failing tests in `pkg/component/dependencies_test.go`: every registered type is a valid `kind`; an unsupported kind fails with the list of supported types. (Done in `pkg/component/dependency_kind_test.go` against `ValidateDependencyKinds`.)
- [X] T035 [US3] Run `ValidateDependencyKinds` (`pkg/component/graph.go`) from stack processing, next to `checkUniqueComponentNames` in `internal/exec/stack_processor_process_stacks.go`, on the `dependencies.components` of each component (FR-009a). Add the stack name to the error. Test: a registered kind passes, `container` passes, an unknown kind fails with the supported kinds, and the check does not run for a stack with no dependencies. Check for narrow-build and empty-registry tests, and register the types they need. Add the break to the migration note and the blog post. Update the `Kind` comment in `pkg/schema/dependencies.go`.
- [X] T036 [US3] Add a test that an output reference alone does not make the reader affected (FR-011) in `internal/exec/describe_affected_output_ref_test.go`. (Done, with a control test that the reader is affected by its own change.)
- [X] T037 [US3] Update the stack manifest schema for the new kinds in `pkg/datafetcher/schema/`. (Done: the dependency `kind` description names `container`; the kind is a free string, so no new enum.)

## Phase 6: User Story 4 - Existing functions keep working (P2) (with PR 2)

**Goal**: SC-004 and FR-012.

- [X] T038 [US4] Run the existing tests for `!terraform.output`, `!terraform.state`, `!store`, `!exec` unchanged (`go test ./internal/exec -run 'YamlFunc|Terraform'`) and record the result in the PR body.
- [X] T039 [US4] Add a regression test in `internal/exec/yaml_func_output_compat_test.go`: a stack that mixes `!terraform.state` and `!stack.output` of a Terraform source gives the same value from both.

## Phase 7: Describe-time behavior and cache wiring (slice 2 or 6)

**Purpose**: FR-008a, FR-008b, SC-009.

- [X] T040 Write failing tests in `internal/exec/yaml_func_output_describe_test.go`: describe-style commands return the placeholder `<output:component/stack/key>` and make no external call, and run no Ansible command (SC-009); with the flag they read live; run commands always read live. (Done in `yaml_func_output_test.go`: `TestProcessTagOutput_NoLiveReadsLeavesTheCallText`. The text stays in place, not a `<output:...>` placeholder. Ansible no-run is covered by the same early return.) (Reversed: the tests check `--skip=stack.output` and `--process-functions=false`; there is no placeholder.)
- [X] T041 Add the flag `--resolve-outputs` and `ATMOS_RESOLVE_OUTPUTS` with `flags.NewStandardParser()` on the describe-style commands, using the path found in T002. No direct Viper calls. (Done in `cmd/output_reads.go` with `flags.NewStandardParser()` and `ATMOS_RESOLVE_OUTPUTS`, on `describe` only; `list` has no flag and never reads live.) (Reversed: the flag and `ATMOS_RESOLVE_OUTPUTS` were removed. The function follows `--process-functions` and `--skip`.)
- [X] T042 Create the command-scoped cache object where the resolution context is created (`internal/exec/yaml_func_resolution_context.go`) and call `Invalidate` after a component run in the same command. (Done: the cache already lived in `yaml_func_output.go`; `invalidateComponentFuncCache` in `terraform.go` now drops the entry. Only the Terraform run path calls it. Other types call it when their commands run.)
- [X] T043 Add a test for the cycle edge case: a reader and a source that read each other produce an error that names both components.

## Phase 8: User Story 5 - Atmos Pro receives outputs safely (P3) (slice 7)

**Goal**: FR-010, FR-010a, SC-006.

**Independent Test**: A run with a sensitive output in CI with Atmos Pro. The record has the value masked.

- [X] T044 [P] [US5] Write failing tests in `pkg/pro/dtos/outputs_test.go` for the `outputs` v1 shape in `contracts/execution-record-outputs-v1.md`, including the `error` form. (Done in `pkg/proexec/outputs_test.go`, not `pkg/pro/dtos`: the record data is generic, so the shape lives in proexec. The shape is a `reads` list, see the updated contract.)
- [X] T045 [US5] Implement the outputs part with `proexec.VersionedData(1, "outputs", payload)` in `pkg/proexec/outputs.go`. A failed read puts the error in the record and never stops the upload. (Done in `pkg/proexec/outputs.go` and `pkg/component/output/recorder.go`. The `!stack.output` handler records each lookup once; `buildRecord` adds the extension. The key sits inside `outputs`, not through `VersionedData`, which puts the version at the top level.)
- [X] T046 [US5] Write failing masking tests in `pkg/proexec/outputs_masking_test.go` with real samples: a registry token in an image label, a sensitive Terraform output, a Helm value. Then apply the existing masking pass before upload. (Done in `pkg/proexec/outputs_test.go`: a credential in an image label, a Terraform-sensitive output, a credential nested in a Helm-style value map, and a credential in an error text.)
- [X] T047 [US5] Add the size-limit test: a payload over the limit uses the existing out-of-band path (FR-010a). (Done: `TestBuildRecord_LargeOutputsAreNotTruncated`. The out-of-band switch itself is existing code and is not retested here.)
- [X] T048 [US5] Add a Pact consumer interaction in `pkg/pro/consumer_pact_outputs_test.go` (build tag `pact`) and regenerate `pacts/atmos-AtmosPro.json`. Check that the existing extensions are unchanged. (Done in `pkg/pro/consumer_pact_outputs_test.go`; `pacts/atmos-AtmosPro.json` regenerated, additive.)

## Phase 9: Unique-name rule (same PR, label `major`)

**Purpose**: FR-016, FR-009a, SC-008. Breaking changes, in the one `major` PR.

- [X] T049 Invoke the `editions` skill and record the decision (journal entry or candidate note) in the PR body (FR-014). (Decision, final: no edition entry. The rule is strict for every project, so there is no `KindBehavior` journal entry and no gate. The `major` label and the migration note carry the break.)
- [X] T050 Write failing tests in `pkg/stack/unique_names_test.go`: two types with one name in one stack fail with both components and both types named; a stack with unique names passes; the check runs for every stack. (Done in `internal/exec/stack_unique_names_test.go`, not `pkg/stack`: `pkg/stack` imports `internal/exec`.)
- [X] T051 Implement the check in the stack processing step and add a sentinel and a hint ("rename one of the components") using the error builder. (Done: `checkUniqueComponentNames` in `internal/exec/stack_unique_names.go`, called from `ProcessStackConfig`; sentinel `ErrDuplicateComponentName`; the error builder gives the hint.)
- [X] T052 Fix any fixture or example that fails the new check, using the count from T003. Do not edit files under `tests/test-cases/` or `tests/testdata/`. Ask the user before changing them. (Done. No pin: six test setups that shared a name across types were rewritten with unique names, and the detection tests now expect `ErrDuplicateComponentName`. Nothing under `tests/test-cases/` or `tests/testdata/` was touched.)
- [X] T053 Write the migration note and a blog post (`website/blog/YYYY-MM-DD-unique-component-names.mdx`, `changelog` skill) and update `website/src/data/roadmap.js` with the `roadmap` skill. Do not touch `featured[]`. (Done: `website/blog/2026-12-09-output-contract-unique-component-names.mdx` and a milestone in `container-composition` in `website/src/data/roadmap.js`. `featured[]` untouched. Re-date both on merge day.)

## Phase 10: Documentation and polish (slice 9)

- [X] T054 [P] Document the `!stack.output` function in `website/docs/` with `<dl>` for arguments (YAML functions page), the per-type keys table, the Ansible `output.command` key, and the dependency note of FR-011. Verify slugs before linking. (Done: `website/docs/functions/yaml/output.mdx` and the `--resolve-outputs` entry in `describe-component.mdx`. The flag is not documented on the other `describe` pages yet.)
- [X] T055 [P] Update the `atmos-yaml-functions` skill and the schema docs for the new function and keys.
- [ ] T056 Build the website: `cd website && npm run build`.
- [ ] T057 Run `go build ./... && atmos test` and `atmos lint --changed`. Fix findings.
- [X] T058 Count changed files for each PR against its parent and confirm each is under 150 (SC-007).
- [X] T059 Walk through `quickstart.md` against the fixtures and confirm steps 1 to 4.

- [X] T060 Rename the function from `!output` to `!stack.output` in code, tests, schemas and docs: the tag constant (`pkg/utils/yaml_utils.go`, `pkg/function/tag/`, `pkg/function/tags.go`), `stringFormTags`, the dispatch in `internal/exec/yaml_func_utils.go`, the ratchet test in `pkg/config/schema/ratchet_test.go`, `website/docs/functions/yaml/output.mdx` (rename the page to `stack.output.mdx`), the blog post and the roadmap entry. Add a test that `!output` is no longer a function. No alias: it never shipped. (Done. The tag value is `stack.output`; Go identifiers such as `AtmosYamlFuncOutput` keep their names. `--skip=stack.output` is the skip name. The docs page is `stack.output.mdx`. `TestStackOutputIsTheOnlyName` checks that `!output` is not an alias.)

## Dependencies and order

- Phase 1 has no dependency. It is PR 1.
- Phase 2 blocks Phases 3 to 8.
- Phase 3 (US1) needs Phase 2 and the dependency check of T001.
- Phase 4 (US2) needs Phase 2. Tasks T026 to T029 are independent of each other.
- Phase 5 (US3) needs T001 and T006. It can start after Phase 1.
- Phase 7 needs Phase 3 (the function exists). T042 needs T013.
- Phase 8 (US5) needs Phases 3 and 4.
- Phase 9 and T035 are the breaking checks. They are independent of the readers and ship in the same `major` PR. Run the full `internal/exec`, `cmd` and `tests` suites after them, because they fail any stack that shares a name or uses an unknown kind.
- T065 (HCP identity) blocks T061 (HCP lookup). T061 blocks T064. T062 and T063 are independent of them.
- Phase 10 comes last.

## Parallel examples

- Phase 1: T002 and T003 together.
- Phase 2: T007, T008, T010, T012 and T014 together (different files).
- Phase 4: T026, T027, T028 and T029 are done. The open ones: T065, T062 and T063 together (different packages), then T061, then T064.

## Implementation strategy

1. **MVP**: Phases 1, 2, 3, 6 and 7. This gives a container-to-Terraform chain with `!stack.output`, describe safety and the cache.
2. Add one type at a time (Phase 4). Each is independently shippable.
3. Add declared dependencies (Phase 5) and Atmos Pro delivery (Phase 8).
4. Build the breaking checks (Phase 9, T035) and the open readers, then run the wide suites, the website build and lint, and count the files (T057, T058).

## Notes

- Do not commit the spec files to a PR branch that only changes code unless asked. Docs of this feature stay in `specs/`.
- Signed commits only. A signing failure blocks the commit. Report it and wait for the user.
- One PR, label `major`, with a blog post and a roadmap update. The migration note covers FR-016 and FR-009a. Count the changed files against `main` before opening it: 98 on 2026-12-10, limit 149.

## Status (2026-12-10)

63 of 65 tasks done. Open: T056 (website build needs `npm install`), T057 (lint was denied in this session; build and vet pass).

T058: 51 tracked and about 75 untracked files against `origin/main`, under the 149 limit.

T038: `TestYamlFuncTerraformOutput` and `TestExecuteTerraform_Version` fail on this machine only, because the `tofu` shim cannot source `tofuenv-helpers.sh`. No other test in the `internal/exec`, `pkg/component`, `pkg/stack` and `pkg/describe` suites fails.
