# Implementation Plan: Component Operations, Execution Upload and Pro Configuration

**Branch**: `goruha/multicomponents` | **Date**: 2026-12-09 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/004-component-operations-upload/spec.md`

**Source model**: [docs/modeling/component-superclass.md](../../docs/modeling/component-superclass.md), slides 1, 8 and 9.

## Summary

The Atmos CLI classifies only Terraform results today. The plan adds one shared entry shape for every component type. It adds an operations declaration to the component registry. It adds the `operations`, event map and `policy` configuration with validation.

The approach has four parts:

1. Move the Terraform entry (`TerraformExecData`, in `cmd/terraform/utils.go`) to a shared package. Add `operation`, `state`, `exit_code`, `deleted` and `deletion_type`. Terraform stays at extension version 1.
2. Add an optional `OperationProvider` interface next to `ComponentProvider`. It declares the operations of a type and classifies a result. Helm, Kubernetes, Ansible, Container and Terraform implement it in their packages. Helmfile and Packer have no provider (they run from `internal/exec`). They register a small declaration there.
3. Add a `pkg/pro/config` package. It holds the types, defaults and validation of `operations`, the event map and `policy`.
4. Ship in 11 stacked PRs, upload first. Each PR changes fewer than 150 files.

## Technical Context

**Language/Version**: Go 1.26 (`go.mod`; CI pins it with `go-version-file`)

**Primary Dependencies**: existing: `pkg/proexec`, `pkg/pro`, `pkg/pro/dtos`, `pkg/component` registry, Pact consumer tests (`pkg/pro/consumer_pact_test.go`), `go-containerregistry` (already in `go.mod`). New for slices 7 and 8: the AWS EC2 SDK as a direct dependency (it is indirect today) and an HCP Packer client (see research R6).

**Storage**: none. The feature reads configuration and sends HTTP records.

**Testing**: table-driven unit tests, a recording stub of the Atmos Pro endpoint (`httptest`), Pact consumer contracts, golden schema tests. Generated mocks with `mockgen`. No real helm, ansible, packer or docker in tests.

**Target Platform**: Linux, macOS and Windows.

**Project Type**: CLI (single Go module).

**Performance Goals**: no new cost for commands that send no record. A record adds no wait beyond the existing sync timeout (`pro.exec.sync_timeout`). An emulated lookup has its own timeout (research R7).

**Constraints**: fewer than 150 changed files per PR. Files stay under 600 lines. Functions stay within `cyclop` 15 and `funlen` 60 lines. Each extension is additive on the wire.

**Scale/Scope**: 7 component types, 3 operations, 11 slices, about 25 new or changed packages and files.

## Constitution Check

*Gate: passes before Phase 0. Re-checked after Phase 1.*

| Principle | Status | Note |
|-----------|--------|------|
| I. Registry-driven extensibility | Pass | `OperationProvider` registers through the existing component registry. No ad-hoc extension point. |
| II. Interface-driven design, DI, generated mocks | Pass | The Atmos Pro client, the registry client, the HCP client and the AMI client sit behind interfaces. Mocks come from `mockgen`. |
| III. Test-first, 80% coverage | Pass | Each slice starts with failing tests. The recording stub and Pact give end-to-end proof. |
| IV. Separated I/O and UI | Pass | The deprecation notice goes through `ui.Warning`. No `fmt.Print*`. |
| V. Simplicity | Justified | One new interface and one new config package. See Complexity Tracking. |
| Cross-platform | Pass | Fake commands use the test binary (`_ATMOS_TEST_*` env gate), not `sh` or `false`. |
| Flags | Pass | The feature adds no new flag. It deprecates two flags and keeps them working. |
| Documentation | Pass | Slice 11 adds docs and a website build. |

Re-check after design: no new violation. The new `pkg/pro/config` package keeps `pkg/utils` clean.

## Project Structure

### Documentation (this feature)

```text
specs/004-component-operations-upload/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── extensions.md       # wire shape of every extension
│   ├── pact-interactions.md
│   └── config-schema.md    # operations, event map, policy
├── checklists/requirements.md
└── tasks.md                # created by /speckit-tasks
```

### Source Code (repository root)

```text
pkg/pro/dtos/
├── exec.go                     # envelope (unchanged)
└── exec_entry.go               # NEW: shared ComponentExecEntry, State, Operation
pkg/proexec/
├── classify.go                 # CHANGED: allowlist from OperationProvider + deploy + describe affected
├── entry.go                    # NEW: build an entry from a Result and a mapping
└── gate.go                     # REUSED: GateOpen() decides the destroy guard
pkg/component/
├── operations.go               # NEW: OperationProvider, OperationSpec, Result, ExitCodeMapping
├── registry.go                 # CHANGED: lookup of operation declarations
├── terraform/operations.go     # NEW: declaration + mapping (0/2/1)
├── helm/operations.go          # NEW
├── kubernetes/operations.go    # NEW
├── ansible/operations.go       # NEW (recap parsing in ansible/recap.go)
├── container/operations.go     # NEW
└── custom/operations.go        # NEW: mapping from configuration
internal/exec/
├── helmfile_operations.go      # NEW: declaration, because helmfile has no provider
├── packer_operations.go        # NEW: declaration
└── emulated/                   # NEW (slices 7, 8): packer, container, ansible
pkg/pro/config/                 # NEW: operations, events, policy: types, defaults, validation
pkg/schema/pro.go               # CHANGED: Operations, Events, Policy fields
pkg/datafetcher/schema/atmos/config/1.0.json        # CHANGED
pkg/datafetcher/schema/stacks/stack-config/1.0.json # CHANGED
cmd/terraform/utils.go          # CHANGED: use the shared entry
pkg/pro/consumer_pact_test.go   # CHANGED: new interactions (or split per extension)
website/docs/                   # CHANGED: pro configuration, deprecations
```

**Structure Decision**: one Go module. New shared types live in `pkg/pro/dtos` (wire) and `pkg/component` (declarations). Validation lives in its own package, `pkg/pro/config`. Helmfile and Packer keep their code in `internal/exec` and add one small declaration file each, because they are not component providers.

## Delivery Plan

| # | PR | Files (est.) | Depends on |
|---|----|--------------|------------|
| 1 | `describe affected` v2 (`head_sha`, `base_sha`) + Pact | 8–12 | none |
| 2 | Shared entry, `State`, classification helper, `deleted` fields | 12–20 | none |
| 3 | `terraform destroy` extension, wait for delivery, Pact | 8–12 | 2 |
| 4 | Helm, Helmfile and Kubernetes extensions + Pact | 20–30 | 2 |
| 5 | Ansible, Packer and Container extensions (native) + Pact | 20–30 | 2 |
| 6 | `OperationProvider` and declarations for all types | 25–40 | 2 |
| 7 | Emulated `plan` (Packer, Container) | 15–25 | 5, 6 |
| 8 | Emulated `destroy` (Packer, Container, Ansible) | 20–30 | 5, 6 |
| 9 | Custom-type mapping in configuration | 10–15 | 6 |
| 10 | `operations`, event map, `policy`, schema, validation | 30–50 | 6 |
| 11 | Docs, schemas, editions review, deprecation of upload flags | 30–60 | 1–10 |

Every estimate is below 150. Slice 11 is the largest risk. If docs and snapshots pass 120 files, split it into 11a (docs) and 11b (deprecation).

## Complexity Tracking

| Item | Why needed | Simpler option rejected because |
|------|------------|---------------------------------|
| New interface `OperationProvider` | Seven types need one place for operations and mapping. | A `switch` on type in `proexec` repeats the special cases that the feature removes. |
| Separate optional interface (not a method on `ComponentProvider`) | Helmfile, Packer and custom types have no provider that fits. Adding a method breaks every provider. | One large interface forces empty stubs in all providers and mocks. |
| New package `pkg/pro/config` | Validation and defaults for three new config sections. | `pkg/utils` is closed to new code, and `pkg/schema` holds types only. |
| Emulated operation clients (registry, HCP Packer, AMI) | The spec requires implemented emulated operations. | Declare-only was rejected in clarification. |
