# Implementation Plan: Component Output Contract

**Branch**: `goruha/005-component-output-contract` | **Date**: 2026-12-10 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/005-component-output-contract/spec.md`

## Summary

Add one generic YAML function (working name `!stack.output`) that reads a named output of any component type. A component type publishes its outputs through a new `OutputReader` interface. Each of the seven types registers a reader in a registry, in the same way as the component registry and the store registry. A reader asks the real system on each read: Terraform reads its state, Container reads the registry, Packer confirms the artifact in AWS or HCP Packer, Helm, Helmfile and Kubernetes read the cluster, and Ansible runs the command that the user declares. A per-command cache gives one lookup for each source. The function follows `--process-functions` and `--skip` like every other function. Two global stack checks are breaking changes in the one `major` PR: component names are unique across types (FR-016), and a dependency `kind` must be a registered type (FR-009a). Every read uses the identity of the source component, including a new identity kind for HCP service principals. Atmos Pro receives the outputs as a separate versioned part of the execution record.

## Technical Context

**Language/Version**: Go 1.26 (`go.mod`).

**Primary Dependencies**: existing packages only. `pkg/component` (provider registry), `internal/exec` (YAML function dispatch, `yaml_func_utils.go`), `pkg/utils/yaml_utils.go` (tag names), `pkg/schema` (`ComponentDependency`, `Kind`), `pkg/proexec` and `pkg/pro/dtos` (record), `pkg/auth` (identity), existing masking in `pkg/io`. The container registry lookup reuses the client that spec 004 adds for emulated plan. The Packer AWS lookup uses `aws-sdk-go-v2/service/ec2`, moved from indirect to direct in `go.mod`. The HCP Packer lookup is a small HTTP client with no HCP SDK. No Azure or GCP module is added.

**Storage**: None. Atmos keeps no output record (FR-007). The cache lives in memory for one command.

**Testing**: `go test` with `go.uber.org/mock/mockgen` mocks for each reader. Table-driven tests. A Pact contract test for the new record part under `pkg/pro` (build tag `pact`). A fixture under `tests/fixtures/scenarios/` for `describe affected`.

**Target Platform**: Linux, macOS, Windows. The Ansible command runs through the Atmos shell, with no platform binary (FR-007c, FR-013).

**Project Type**: Go CLI (`cmd/`, `internal/exec/`, `pkg/`).

**Performance Goals**: One lookup for each source in one command (SC-010). A fixed 30-second limit for each lookup, with no retry (FR-007b).

**Constraints**: Backward compatible for `!terraform.output`, `!terraform.state`, `!store`, `!exec` (FR-012), except the deliberate break of FR-016. Files under 600 lines. Each PR under 150 files (SC-007).

**Scale/Scope**: Seven component types. Stacks with dozens of readers of one source.

## Constitution Check

*Gate before Phase 0. Re-checked after Phase 1.*

| Principle | Status | How the plan meets it |
|-----------|--------|-----------------------|
| I. Registry-Driven Extensibility | Pass | `OutputReader` implementations register in `pkg/component/output` through a registry, as the store registry does. No `switch` on type in the function. |
| II. Interface and DI | Pass | `OutputReader`, `Lookup` clients and the cache are interfaces, injected. Mocks come from `mockgen`. |
| III. Test-First, 80% | Pass | Each task starts with a failing test. Each reader has a mock-based unit test. |
| IV. Separated I/O and UI | Pass | Errors go through `ui.*`. Data goes through `data.*`. |
| V. Simplicity | Pass with note | One interface, one registry, one cache. No per-type function. Complexity is limited to the live lookups themselves. |
| Errors | Pass | New static sentinels in `errors/errors.go`. The error builder adds hints. |
| Flags | Pass | No new flag. The function follows `--process-functions` and `--skip`. |
| Editions | Pass | FR-016 and FR-009a are strict breaks for every project. There is no journal entry and no gate. The `major` label and one migration note carry them (research R9). |

No unjustified violation. Complexity Tracking is empty.

## Project Structure

### Documentation (this feature)

```text
specs/005-component-output-contract/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── output-function.md
│   ├── output-reader.md
│   └── execution-record-outputs-v1.md
└── tasks.md          # /speckit-tasks, not created here
```

### Source Code (repository root)

```text
pkg/component/output/            # new: contract, registry, cache
├── reader.go                    # OutputReader, OutputSet, Key, errors
├── registry.go                  # Register / Lookup by component type
├── cache.go                     # per-command cache, single-flight, failure memo
├── resolve.go                   # find component type from the stack
└── mock_reader_test.go          # generated by mockgen

pkg/component/{terraform,container,packer,helm,helmfile,kubernetes,ansible}/
└── output.go                    # one reader per type, registered in init()

internal/exec/
├── yaml_func_output.go          # the generic function
└── yaml_func_utils.go           # dispatch entry for the new tag

pkg/utils/yaml_utils.go          # tag name constant (no new functions)
internal/exec/stack_unique_names.go   # FR-016 unique-name check, in stack processing
pkg/proexec/ , pkg/pro/dtos/     # outputs part of the record
pkg/component/packer/            # ArtifactVerifier: AWS (ec2) and HCP Packer lookups
pkg/auth/                        # new identity kind for HCP service principals
pkg/datafetcher/schema/          # schema for the Ansible output command and the HCP identity
tests/fixtures/scenarios/describe-affected-mixed-types/
website/docs/                    # function, flag, per-type keys, migration note
```

**Structure Decision**: One new purpose-built package, `pkg/component/output`, holds the contract. Each type adds one small file next to its provider. The function lives in `internal/exec` next to the other YAML functions. `pkg/utils` gets only a tag constant.

## Design Decisions

1. **Type discovery.** The reader gets `component` and `stack`. `resolve.go` finds the single type that defines that name in that stack. FR-016 makes the name unique, so there is no ambiguity. 
2. **Cache.** The cache key is `(stack, component)`. It uses single-flight, so parallel readers share one lookup. It stores failures. A component run that finishes in the same command calls `Invalidate(stack, component)`. The cache object is created for one command and not stored globally.
3. **Skip.** The function follows `--process-functions` and `--skip` like every other function. It has no flag of its own (FR-008a). When skipped, the call text stays in place.
4. **Identity.** Every reader uses the source component's `auth` identity, built the way `processTagTerraformState` does. Container, Packer, Helm, Helmfile and Kubernetes authenticate with it. The declared Ansible command runs with the environment variables of that identity (FR-007d).
5. **Metadata keys.** Identifying keys fail the read when missing. Metadata keys come back empty (FR-002b). The reader returns a flag for each key. The function fails when a named metadata key is empty.
6. **Record part.** The outputs go into a separate versioned `data` extension key, `outputs`, version 1. The masking pass runs before the upload.
7. **Dependencies.** `ValidateDependencyKinds` runs in stack processing next to the unique-name check, so an unknown `kind` fails when the stack loads (FR-009a). `kind: container` and the other registered types are accepted. Research R5 and R14.
8. **Packer.** The reader finds the artifact ID and the builder in the build manifest, then confirms the artifact through an `ArtifactVerifier` registered by builder type: AWS for `amazon-*` builders and HCP Packer. Any other builder fails with an error that names it (FR-007e, research R13).
9. **HCP identity.** A new identity kind for HCP service principals holds the client ID and secret. The HCP lookup authenticates with it and never reads the process environment (research R15).

## Delivery Slicing

One PR with the `major` label (spec clarification, 2026-12-10). It carries the function, the readers, the cache, the Atmos Pro extension and both breaking checks, with one migration note, one blog post and one roadmap entry. The 150-file limit applies: the branch is at about 98 files before T035 and T061 to T065. If the count passes 149, the HCP identity kind (T065) is the first piece to move into its own PR.

## Complexity Tracking

Empty. No violation needs a justification.
