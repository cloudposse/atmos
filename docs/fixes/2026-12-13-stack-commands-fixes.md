# Fix: Stack, describe, list and validate command fixes

**Date:** 2026-12-13

## Summary

A set of fixes for the stack-facing commands (`list components`, `describe component`, `describe locals`,
`describe dependents`, `describe ... --query`, `validate stacks`, `validate component`, `validate editorconfig`,
`validate config`). Each one made a command ignore a documented flag, report the wrong error, print output in
the wrong place or format, or accept configuration that every other command rejects.

## Context

- `list components --abstract` never showed abstract components: `--type` defaults to `real`, and that
  default always added a `component_type == real` filter. `--query` was documented for `list components` but
  the flag was never registered.
- `describe component --format json --provenance` printed provenance-annotated YAML.
- `describe locals <component>` failed with "stack has no locals" when only the component defined locals.
- `validate stacks` passed manifests that `describe` and the dependency graph commands then rejected: a
  `dependencies.components` entry whose `name` and `component` differ, and a `!store`/`!store.get` naming a
  store that is not defined in `atmos.yaml`.
- `describe dependents` had no way to pick between a terraform and a helmfile component of the same name; it
  silently used the terraform one.
- A describe `--query` returning several results (for example `.[].component`) printed them one after
  another, which YAML reads back as one folded string (`network queue`).
- A string given where a list or an `!include` file reference is expected (for example `kubernetes.paths`)
  only reported "file references must use the !include YAML tag", hiding the expected type.
- `describe component` (default `describe.component.filter: schema`) hid the native Helm `name`, `release`, `version`,
  `repository`, `namespace`, `create_namespace`, `kube_version` and `api_versions` sections.
- `validate component` retried under helmfile and packer after any error, so a real failure (for example a
  policy denial) was reported as "component not found"; `settings.validation` entries ran in map order, so the
  first reported failure changed between runs.
- `validate editorconfig --dry-run` wrote the file list with `log.Info`, which the default log level hides.
- `validate config` exited 0 when a required (`skip_if_missing: false`) `atmos.yaml` import could not load,
  because config load errors are tolerated for the config validation commands.
- The `validate schema` docs said `schemas.config` can disable the built-in config validation; there is no
  such switch.

## Changes

- `list components --abstract` (`cmd/list/components.go`): `--abstract` now widens the default `--type real`
  to `all`, as documented ("equivalent to `--type all`"); an explicit `--type abstract` still narrows to
  abstract components. An empty `ATMOS_COMPONENT_TYPE` counts as unset.
- `list components --query` (`cmd/list/components.go`, `pkg/list/filter/yq_select.go`): registers `--query`/`-q`
  (`ATMOS_LIST_QUERY`) and applies it as a per-component `select(...)` filter. The list form
  `[.[] | select(...)]` is normalized to the per-row form. A query that extracts values instead of selecting
  components fails with `ErrListQueryNotFilter` and hints: a row is kept for `true` or an object, dropped for
  `false` or null, and any other result (a string, number or list) is that error. An object-valued extraction
  such as `.vars` therefore keeps the row. The check runs on each row's result, so it is skipped when no rows
  are left. A syntax error wraps `ErrYqEvaluation`. Docs examples now use real row fields.
- `describe component --provenance --format json` (`internal/exec/describe_component_provenance_format.go`):
  rejected with `ErrProvenanceFormatUnsupported` (exit code 2) before any work; docs no longer describe a
  JSON provenance format.
- `describe locals <component>` (`internal/exec/describe_locals.go`): a stack without stack-level locals no
  longer fails when the component defines its own; "stack has no locals" is reported only when neither has any.
- `validate stacks` dependency entries (`internal/exec/validate_stacks_references.go`): every non-abstract
  component's `dependencies.components` is parsed the same way the dependency graph parses it, and parse
  failures (such as differing `name` and `component`) are reported. The `name`/`component` comparison is
  deferred when either value is still a template or a YAML function (for example `!env`).
- `validate stacks` store references (`internal/exec/validate_stacks_references.go`): `!store`/`!store.get`
  naming a store missing from `stores` in `atmos.yaml` is reported (also when a `| default` is given, since
  describe fails on an undefined store regardless). Templated store names are skipped.
- `describe dependents --type` (`cmd/describe_dependents.go`, `internal/exec/describe_dependents*.go`): new
  `--type` flag selects the component type. Without it, a name defined under more than one type in the
  stack fails with `ErrAmbiguousComponentType` and a `--type` hint instead of resolving to terraform. Only the
  CLI command rejects ambiguity; `describe affected`, the TUI and the AI tool keep their previous resolution.
- Describe `--query` with several results (`internal/yq/evaluate.go`, `internal/yq/results.go`,
  `pkg/yaml/yq_sources.go`): the describe commands' `--query` returns several results as a list. The
  `Decoding.ResultsAsList` option scopes this to describe output; YAML functions that run queries
  (`!include`, `!store ... | query`, and the list commands' per-row projection) keep their established
  behavior, which is covered by an existing release-compatibility test.
- Schema error for a string where a list or file reference is expected
  (`internal/exec/stack_processor_utils.go`, `internal/exec/stack_processor_schema_include_errors.go`): the
  type mismatch and the `!include` guidance are reported as one finding, for example
  `expected array, but got string; file references must use the !include YAML tag`.
- `describe component` native Helm fields (`internal/exec/describe_component.go`, `pkg/config/const.go`): the
  schema filter keeps `name` (the release name), `release`, `version`, `repository`, `namespace`, `create_namespace`, `kube_version` and
  `api_versions`.
- `validate component` type lookup (`internal/exec/validate_component.go`): only "component not found for this
  type" (`ErrInvalidComponent`) moves on to the next type, and so does a stack identity error
  (`ErrStarlarkStackIdentity`), which can come from a manifest defining the component under another type; it is
  returned only when no type finds the component. Any other error is returned at once.
- `validate component` order (`internal/exec/validate_component.go`): `settings.validation` entries run in name
  order.
- `validate editorconfig --dry-run` (`cmd/validate_editorconfig.go`): the file list is written to stdout with
  `data.Writeln`.
- `validate config` required imports (`cmd/root.go`): the config validation commands still run on a config
  decode error, but a required import that fails to load (`ErrRequiredImportFailed`) now fails them with exit 1.
- `validate schema` docs (`website/docs/cli/commands/validate/validate-schema.mdx`): `schemas.config`
  overrides the built-in entry's schema or matches; it cannot disable it.

- Help screengrab casts regenerated for `atmos list components` and `atmos describe dependents`; blog post and
  roadmap entry added for the two new flags.

## Validation

- `go build ./...`.
- New tests: `TestYQSelectFilter_*`, `TestNormalizeSelectQuery`, `TestBuildComponentFilters_AbstractFlag`,
  `TestParseComponentsOptions_AbstractAndQuery`, `TestRenderComponents_Query`,
  `TestComponentsQueryFlagRegistered`, `TestCheckDescribeComponentProvenanceFormat`,
  `TestExecuteDescribeComponentCmd_ProvenanceJSONRejected`, `TestFilterComputedFields_KeepsNativeHelmReleaseFields`,
  `TestExecuteForComponent_ComponentLocalsWithoutStackLocals`, `TestValidateStacks_DependencyEntries`,
  `TestValidateStacks_StoreReferences`, `TestStoreNameFromFunction`, `TestResolveProvidedComponentSection`,
  `TestExecuteDescribeDependents_ComponentType`, `TestDescribeDependentsExec_PassesComponentType`,
  `TestEvaluateResultsAsList*`, `TestEvaluateWithoutResultsAsListKeepsPrintedResults`,
  `TestEvaluateYqExpressionWithSourcesMultipleResults`, `TestRenderManifestSchemaErrorItems_IncludeAndTypeMismatch`,
  `TestIsManifestSchemaIncludePattern`, `TestValidateStacks_StringWhereListExpected`,
  `TestValidateComponent_ValidationsRunInNameOrder`, `TestValidateComponent_DisabledValidationSkipped`,
  `TestProcessValidateComponentStacks`, `TestPrintEditorConfigDryRun*`,
  `TestHandleConfigInitError_ConfigValidationRequiredImport`, `TestConfigValidationToleratesInitError`, plus a
  `--type` case in `TestSetFlagInDescribeDependents`.
- `go test` for `./cmd/list/`, `./cmd/`, `./internal/exec/`, `./internal/yq/`, `./pkg/yaml/`, `./pkg/utils/`,
  `./pkg/list/filter/`, `./pkg/config/`.
- `go test ./tests -run 'TestCLICommands/...'` for the validate, list components, describe component,
  describe dependents, describe locals, editorconfig and CloudFormation schema cases; no golden snapshot
  changed.
- Manual runs of a locally built binary: `list components --abstract`/`--query` in
  `tests/fixtures/scenarios/complete`, `describe component demo -s dev` in `examples/helm`, `validate stacks`
  with `kubernetes.paths` given as a string in a copy of `examples/kubernetes`, and `validate config` with a
  missing required import.
- `gofumpt -l` and `go vet` on the changed packages. golangci-lint was not run (not permitted in this
  environment).

## Follow-ups

None.
