# Fix: Container and emulator inheritance keeps a single default identity

**Date:** 2026-12-02

## Summary

A `container` or `emulator` component that inherits a base through `metadata.inherits` and marks its own identity as
`default: true` ended up with two default identities: the base's and its own. Custom-type inheritance now applies the
same "more specific default wins" rule as the built-in component types, so the component's own default supersedes
the inherited one and exactly one default survives.

## Context

Container and emulator components are processed by the custom-type pass-through in
`internal/exec/stack_processor_process_stacks.go`. `resolveCustomComponentInheritance` deep-merges every base named
in `metadata.inherits` beneath the component with a plain `m.Merge`, so `auth.identities` from the base and from the
component were combined as-is:

```yaml
components:
  container:
    db-base:
      metadata:
        type: abstract
      auth:
        identities:
          base-admin:
            default: true
    db:
      metadata:
        inherits: [db-base]
      auth:
        identities:
          child-admin:
            default: true   # resolved auth had base-admin AND child-admin as defaults
```

Both component types merge component-level `auth` into the command's auth config (`SetupComponentAuthForCLI`), and
two defaults at the same level are a conflict: in a terminal Atmos asks which to use, otherwise it fails.

The built-in types avoid this because `mergeComponentConfigurations` runs `auth.ClearSupersededAuthDefaults` over
the global, base, component and overrides layers. In the same situation a Terraform child resolves to
`base-admin: {default: false}` and `child-admin: {default: true}`. `website/docs/stacks/auth.mdx` documents that
"exactly one default survives".

Found while addressing review feedback on #3807.

## Changes

- New `internal/exec/stack_processor_custom_auth.go`: `clearSupersededInheritedAuthDefaults` runs
  `auth.ClearSupersededAuthDefaults` over the merged base `auth` and the component's own `auth` and replaces the
  merged base's `auth` entry with the result. The component and the base components in the stack are not mutated;
  `ClearSupersededAuthDefaults` returns copies of the layers it changes.
- `resolveCustomComponentInheritance` calls it right before the final base/component merge. Because the function
  resolves each base recursively, multi-level chains apply the rule at every level.

Behavior is unchanged when the component declares no default of its own: an inherited default is kept as before.

## Validation

- New `internal/exec/stack_processor_custom_auth_test.go`:
  - `TestResolveCustomComponentInheritance_AuthDefaults`: a child default supersedes the base default; a child
    without its own default (with or without an `auth` block) keeps the inherited default; a child that marks an
    inherited identity as default keeps a single default; multi-level chains resolve to the most specific default.
  - `TestResolveCustomComponentInheritance_AuthDefaultsDoNotMutateInputs`: the base and child components keep their
    own defaults after resolution, and mutating the resolved component does not reach them.
  - `TestCustomComponentAuthDefaults_StackProcessing`: end to end through `FindStacksMap` for a container component
    that inherits only, a container component that overrides the default, and an emulator component that overrides
    the default.
- Before the fix, every case where the child declares its own default failed with both defaults present; the
  "keep the inherited default" cases passed. After the fix all cases pass.
- `clearSupersededInheritedAuthDefaults` has 100% statement coverage from these tests.
- `go test ./internal/exec -run 'Custom|Container|Emulator|Inherit|Auth|StackProcessor|ProcessStack|Describe'` and
  `go test ./pkg/component/container/... ./pkg/component/emulator/... ./pkg/auth/...` pass.
- `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.

## Follow-ups

None.
