# Fix: Manifest schema accepts stack-level and component-type-level `auth`, and models Ansible

**Date:** 2026-12-02

## Summary

`atmos validate stacks` rejected stack manifests that set `auth` in a component-type section
(`terraform`, `helmfile`, `packer`, `kubernetes`) with `<section>: additionalProperties 'auth' not allowed`,
even though `atmos describe stacks` and `atmos terraform plan` accept and apply them. The embedded manifest
schema now models `auth` at the manifest root and in every component-type section the stack processor reads it
from, and on every component manifest. It also models the Ansible component type (the `ansible` section and
`components.ansible`), which was not modeled at all, so Ansible content was accepted without validation.
[Issue #3802](https://github.com/cloudposse/atmos/issues/3802)

## Context

`internal/exec/stack_processor_process_stacks.go` reads `auth` from the top level of a stack manifest and from
each component-type section (`terraform`, `helmfile`, `packer`, `ansible`, `kubernetes`, `helm`,
`aws/cloudformation`), merges it into every component of that type, and `auth.ClearSupersededAuthDefaults`
keeps only the most specific `default: true` identity. `website/docs/stacks/auth.mdx` documents that precedence.

The embedded manifest schema (`pkg/datafetcher/schema/atmos/manifest/1.0.json`) lagged behind:

- The `terraform`, `helmfile`, `packer` and `kubernetes` section definitions use
  `additionalProperties: false` and had no `auth` property, so validation rejected the block outright.
- The manifest root allows additional properties, so top-level `auth` was accepted but never validated
  (tracked as `topLevel:auth` in `knownSchemaGaps` in `pkg/datafetcher/schema_section_coverage_test.go`).
- There was no `ansible` section definition and no `components.ansible` definition (`topLevel:ansible` in
  `knownSchemaGaps`). Because the root and the `components` object allow additional properties, everything
  under `ansible:` and `components.ansible` was accepted without validation, including malformed `auth`.
- The `container` and `emulator` component manifests allow additional properties and did not model `auth`,
  although both component types merge component-level `auth` into the command's auth config
  (`SetupComponentAuthForCLI`). A malformed block was accepted silently.

The use case from the issue is a single `atmos terraform deploy --all` run across stacks in different AWS
accounts, where each stack file names its own account identity as the stack default.

## Changes

- `pkg/datafetcher/schema/atmos/manifest/1.0.json`:
  - Added `auth` (`$ref: #/definitions/component_auth`) to the manifest root and to the `terraform`, `helmfile`,
    `packer` and `kubernetes` section definitions, matching how `helm` and `aws_cloudformation` already model it.
  - Added an `ansible` section definition with exactly the keys the stack processor reads from it (`vars`, `env`,
    `settings`, `command`, `auth`, `dependencies`), referenced from the root.
  - Added `ansible_components` and `ansible_component_manifest`, referenced from `components.ansible`. Ansible
    components go through the same component processor options as Packer components, so the manifest mirrors
    `packer_component_manifest`.
  - Added `auth` to the `container_component_manifest` and `emulator_component_manifest` definitions.
  - Updated the `component_auth` and `components` descriptions.
- `pkg/datafetcher/schema_section_coverage_test.go`: removed the `topLevel:auth` and `topLevel:ansible` entries
  from `knownSchemaGaps` (the map is now empty) and added `ansible_component_manifest` to
  `componentManifestDefs`. `TestSchemaCoversAllSections` now requires both sections to stay modeled.
- `website/docs/stacks/auth.mdx`: added a "Stack-Level and Component-Type-Level Configuration" section with the
  issue's example, and a "Default Identity Precedence" heading that states all three levels. The section states
  the actual scope of stack-level `auth`: it is merged into the seven built-in component types only. `container`
  and `emulator` components go through the custom-type pass-through, which merges global vars, settings and env
  but not `auth`, so stack-level `auth` is not merged into them. A base component named in `metadata.inherits`
  still contributes its `auth` block beneath the component's own block (custom-type inheritance deep-merges the
  base). The `component_auth` schema description says the same.
- `agent-skills/skills/atmos-schemas/`: corrected the outdated `component_auth` snippet and added `ansible` and
  stack-level `auth` to the schema overview.

The website copy of the schema is generated from the embedded schema at build time, so it picks up the change
without an edit. The legacy `pkg/datafetcher/schema/stacks/stack-config/1.0.json` and the test fixture
`tests/fixtures/schemas/atmos/atmos-manifest/1.0/atmos-manifest.json` are separate, already-diverged copies that
`atmos validate stacks` does not use by default; they were left unchanged.

Malformed `auth` in these places is now reported precisely instead of being rejected wholesale or accepted
silently. For example, a non-boolean `default` reports
`terraform.auth.identities.prod-admin.default: expected boolean, but got string`.

## Validation

- New `pkg/datafetcher/schema_stack_auth_validation_test.go`, using the same validator and draft as
  `atmos validate stacks` (`santhosh-tekuri/jsonschema`, Draft 2020-12):
  - `TestManifestSchema_SectionDefinitionsModelAuth`: the root, all seven component-type sections and all nine
    component manifests reference `component_auth`; `ansible` and `components.ansible` are wired in.
  - `TestManifestSchema_StackAndSectionLevelAuth`: accepts top-level and per-section auth, combined
    stack + section + component auth, `!include` and `!unset`, and providers/realm. Rejects non-object auth, a
    non-boolean `required`, and an unknown section key.
  - `TestManifestSchema_AnsibleSectionAndComponents`: accepts an `ansible` section with every supported key, the
    `examples/demo-ansible` catalog component, and a component with metadata, auth and secrets. Rejects unknown
    keys in the section and in a component, a non-boolean `default`, and a non-object component.
  - `TestManifestSchema_ContainerAndEmulatorComponentAuth`: accepts valid and `!include` auth on container and
    emulator components, and rejects a non-boolean `require_identity` and non-object auth.
  - Against the schema from `main`, every new acceptance and rejection case above fails; with this change they
    pass.
- New `internal/exec/validate_stacks_auth_schema_test.go` (`TestValidateStacks_StackAndSectionLevelAuth`): runs
  `ValidateStacks` against the embedded schema on temporary manifests, including the issue reproduction, section
  auth for every type, and Ansible components.
- New `internal/exec/stack_processor_section_auth_default_test.go`
  (`TestSectionDefaultIdentitySupersedesStackDefault`): the same manifest passes `ValidateStacks`, a section
  default supersedes the stack default (Terraform, Helmfile, Ansible), a component default supersedes the section
  default, and a type without a section default keeps the stack default (Packer).
  `TestStackAuthDoesNotReachContainerComponents` pins the documented scope: a Terraform component inherits the
  stack default, a container component without `auth` gets no `auth` section, a container component keeps
  its own `auth`, and a container component that inherits a base through `metadata.inherits` gets the base's
  `auth` but still not the stack default.
- `go test ./pkg/datafetcher/...` passes, including `TestSchemaCoversAllSections` with an empty
  `knownSchemaGaps`.
- `go test ./pkg/doctor/... ./cmd/stack/... ./pkg/auth/...` and the `internal/exec` validate, stack-processor,
  auth and schema tests (`-run 'Validate|StackProcessor|ProcessStack|Auth|Schema'`) pass.
- `go test ./tests -run 'TestCLICommands/.*[Vv]alidate.*'`: all matching CLI acceptance cases pass.
- `atmos validate stacks` passes for every Ansible project in the repository (`examples/demo-ansible`,
  `demo/landing/fixtures/hero`, `demo/landing/fixtures/how-it-works`), and the `ansible:` blocks in the website
  docs use only modeled keys.
- Manual: with the issue's manifest, `atmos validate stacks` on `main` fails with
  `terraform: additionalProperties 'auth' not allowed`; a build of this branch reports
  `All stacks validated successfully`.
- `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds. Docusaurus reports broken-anchor
  warnings, all on other pages (mostly `/ai/skills/...`); none involve `stacks/auth` or the `atmos-schemas`
  skill reference.

## Follow-ups

- Pre-existing on `main`, found while verifying the review feedback: custom-type inheritance
  (`resolveCustomComponentInheritance`, used by `container` and `emulator` components) deep-merges a base's
  `auth` with `m.Merge` and does not run `auth.ClearSupersededAuthDefaults`. A child that declares its own
  `default: true` identity keeps the base's default as well (two defaults), while a Terraform child in the same
  situation clears the base default. Fixed separately in
  [#3809](https://github.com/cloudposse/atmos/pull/3809), which applies `auth.ClearSupersededAuthDefaults` to
  custom-type inheritance so the documented "exactly one default survives" rule holds for these components too.
