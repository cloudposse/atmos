# Research: Component Operations, Execution Upload and Pro Configuration

Each item has a Decision, a Rationale and the Alternatives considered. **Status** says what the research verified in the code and what it leaves to the owning slice.

## R1. Where the shared entry lives

- **Decision**: Add `ComponentExecEntry` to `pkg/pro/dtos/exec_entry.go`. Move the Terraform entry shape there from `cmd/terraform/utils.go` (`TerraformExecData`, `execNodeResult`). Add `operation`, `state`, `exit_code`, `emulated`, `deleted` and `deletion_type`.
- **Rationale**: `pkg/pro/dtos` already holds every wire type, and the Pact tests read it. `cmd/terraform` is the wrong home for a shape that seven types share.
- **Alternatives**: keep it in `cmd/terraform` and import it elsewhere (creates `cmd` to `pkg` back-edges). A new package (adds a package for one file).
- **Status**: verified. `execNodeResult` and the builder are in `cmd/terraform/utils.go`, and a comment there records an import-cycle constraint (`cmd/terraform` to `internal/exec` to `pkg/ci/plugins/terraform`). The new type must not import `internal/exec`. Slice 2 keeps `pkg/pro/dtos` free of such imports.

## R2. What classification reads

- **Decision**: `Classify(op, Result)` takes a `Result` with `ExitCode`, an optional `Changed *bool` and an optional `Recap`. A mapping reads whichever field its type provides.
- **Rationale**: Helm and Kubernetes diff in process (`pkg/component/helm/diff.go` returns `changed bool`, not an exit code). Ansible reports changes in the play recap. Only Terraform and Helmfile use exit codes for changes.
- **Alternatives**: exit code only (loses Helm, Kubernetes and Ansible). A free-form `map[string]any` (untestable).
- **Status**: verified for Helm. Slice 4 confirms the Kubernetes and Helmfile paths.

## R3. Where each type hooks in

- **Decision**: Terraform keeps its parser closure (`WithExecMetadataParser`). Helm, Kubernetes, Ansible and Container implement `OperationProvider` in their packages. Helmfile and Packer add a declaration in `internal/exec`.
- **Rationale**: Helmfile and Packer run from `internal/exec/helmfile.go` and `packer.go`. They are not component providers. An interface method would not reach them.
- **Alternatives**: convert Helmfile and Packer to providers first (large and unrelated).
- **Status**: verified from the file layout.

## R4. The allowlist for waiting on delivery

- **Decision**: Build the allowlist from the declarations. Every declared `plan`, `apply` and `destroy` command is on it. Add Terraform `deploy` and `describe affected`. One function, `IsSyncCommand`, stays the only reader.
- **Rationale**: The map in `pkg/proexec/classify.go` has four literal entries. A literal list would drift from the declarations. The code already says the allowlist is the single source of truth.
- **Alternatives**: extend the literal map by hand (drifts, and the clarification asks for one place).
- **Status**: verified. The map is at `pkg/proexec/classify.go`. Slice 3 changes it for destroy only. Slice 6 derives it.

## R5. Ansible recap mapping

- **Decision**: Read the `PLAY RECAP` line. `failed` or `unreachable` above 0 gives `failed`. `changed` above 0 gives `out_of_sync`. Otherwise `in_sync`. Exit code 0 with no recap gives `in_sync`.
- **Rationale**: `--check --diff` exits 0 when it finds changes. The recap is the only signal.
- **Alternatives**: a callback plugin (needs an Ansible install on the runner).
- **Status**: proposed. Slice 5 adds fixtures with real recap text.

## R6. Emulated operation clients

- **Decision**: Define a small `ArtifactStore` interface per platform and register implementations in a registry (like `pkg/store`). Version 1 supports Container registries (through `go-containerregistry`), AWS AMIs (EC2 SDK) and HCP Packer. Other Packer builders report the operation as unavailable.
- **Rationale**: The spec requires implemented emulation. The platform set is open, so a registry fits the repository pattern. `go-containerregistry` is a direct dependency in `go.mod` today. The EC2 SDK is indirect, so slice 7 adds it as direct.
- **Alternatives**: shell out to `aws` or `crane` (breaks the "SDKs over binaries" rule and cross-platform tests).
- **Status**: decided in clarification: AWS AMI and HCP Packer for Packer, container registries for Container. Other Packer builders report the operation as unavailable.

## R7. Emulated lookup limits

- **Decision**: One timeout per lookup (30 seconds, a constant in v1) and no retry. A timeout or error gives `failed` with the error text.
- **Rationale**: The spec says an unreachable registry must give `failed`, never `in_sync`. A retry adds hidden latency to a synchronous command.
- **Alternatives**: a configurable timeout (YAGNI for v1).
- **Status**: decided in clarification.

## R8. Knowing that Atmos Pro governs a run

- **Decision**: Reuse `proexec.GateOpen(atmosConfig)`. It is true when Atmos runs in a recognized CI and Atmos Pro is configured (a token, or GitHub OIDC settings plus a workspace ID). The destroy guard calls it. No new file and no new variable.
- **Rationale**: This is how the upload already decides that Atmos Pro governs a run (`pkg/proexec/gate.go`). One condition for both keeps the behavior predictable.
- **Alternatives**: the run id (`ATMOS_PRO_RUN_ID`) (rejected in clarification). A new variable (extra surface).
- **Status**: decided in clarification. The workspace ID variable is `ATMOS_PRO_WORKSPACE_ID` (verified in `pkg/config/const.go`).

## R9. Configuration shape and the mixed-form check

- **Decision**: `settings.pro` is a generic map in the stack schema (`AtmosSectionMapType`). Validation takes that map. For each activity under `pull_request`, `merge_group` and `release`, a string value is new form and a map value is legacy form. `push` is a string only.
- **Rationale**: No typed struct exists for the stack-level `pro` section today, so a typed decode would be new work. A map walk keeps legacy values untouched.
- **Alternatives**: a typed struct with custom unmarshalling (breaks legacy keys that the struct does not know).
- **Status**: verified that the section is a map (`pkg/schema/schema.go`). The place where `atmos validate stacks` will call the new validator is a slice 10 task.

## R10. Apply-source rule

- **Decision**: The apply sources are `pull_request.merged`, `merge_group.*`, `release.published`, `push` and any `pull_request` activity that maps to `apply`. Validation counts distinct sources that map to `apply` in the merged stack. More than one is an error.
- **Rationale**: The model says one apply source for each environment. The preview example maps several `pull_request` activities to `apply`, and they form one source (the pull request head).
- **Alternatives**: count keys (rejects the valid preview stack).
- **Status**: decided in clarification. The sources are `pull_request` (counted once), `merge_group`, `release` and `push`. Slice 10 turns the preview, dev and prod examples from the model into fixtures.

## R11. Pact test layout

- **Decision**: One file for each extension under `pkg/pro/`, with the shared helpers kept in place.
- **Rationale**: `consumer_pact_test.go` has about 1,500 lines. The constitution caps files at 600 lines.
- **Alternatives**: append to the existing file (breaks the file limit).
- **Status**: verified from the test list (`TestPact_UploadExecMetadata_*`).

## R12. Editions

- **Decision**: Treat `policy.destroy: false` as a new key on a new surface. Expect no journal entry. Run the `editions` skill in slice 11 to confirm.
- **Rationale**: No existing configuration defines the key, so no stored value changes meaning.
- **Status**: to verify in slice 11.

## R13. Deprecation mechanism

- **Decision**: Reuse the existing deprecated-flag pattern in `pkg/flags`. Print the notice with `ui.Warning`.
- **Status**: to verify in slice 11. The pattern name is not confirmed yet.

## R14. Backward compatibility on the wire

- **Decision**: All new fields are additive. Consumer contracts use type matchers for new fields. Terraform entries keep every existing field and key name.
- **Rationale**: Pact tests assert what the consumer sends. An older Atmos Pro ignores unknown fields.
- **Status**: verified that the Pact suite already covers the Terraform shape.
