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
- Identity names are case-insensitive (`resolveGlobalIdentityKey` falls back to a lowercased lookup), so before
  clearing inherited defaults `auth.AlignIdentitySpellings` renames the component's identities to the inherited spelling
  when they match case-insensitively. Without it, a base `admin: {default: true}` and a component
  `ADMIN: {default: true}` would resolve to `admin: {default: false}` next to `ADMIN: {default: true}`;
  `normalizeComponentIdentityDefaultMarkers` then collapses both onto the canonical key in map-iteration order, so
  the component's selection could be lost and the global default used instead. With the rename, the deep merge lets
  the component's entry override the inherited one under a single key.
- Several bases can spell one identity differently (`admin` in one base, `ADMIN` in another), and a single layer can
  carry two spellings itself. Before each base is merged, `alignBaseAuthSpellings` renames its identities to the
  spellings already inherited, so a later base overrides an earlier one under a single key exactly as with identical
  spelling. Every layer is first passed through `collapseIdentityVariants`, which folds case variants into one entry
  deterministically: the lexicographically smallest spelling is kept, fields are combined in sorted order, and the
  identity is the default when any variant marks it `default: true`. Each layer therefore carries one spelling per
  identity before inherited defaults are cleared, and normalization never chooses between conflicting markers by map
  order. The component's own variants are collapsed even when no base contributes `auth`.
- The spelling policy lives in `pkg/auth/identity_spellings.go` (`AlignIdentitySpellings`, with the unexported
  `collapseIdentityVariants` reusing `combineCanonicalIdentityEntries`), beside `ClearSupersededAuthDefaults` and
  `MergeComponentAuthConfig`. `internal/exec/stack_processor_custom_auth.go` keeps only the inheritance-ordering
  adapters `clearSupersededInheritedAuthDefaults` and `alignBaseAuthSpellings`.
- `pkg/auth/config_helpers.go`: `normalizeComponentIdentityDefaultMarkers`, used by `MergeComponentAuthConfig` for
  every component type, iterated the component's identities in map order and wrote each entry under its canonical
  global name, so a single layer that selected one identity under two spellings with conflicting markers
  (`admin: {default: false}` and `ADMIN: {default: true}`) kept whichever entry was visited last. This was already the
  case on `main` for built-in component types too, and for container/emulator components without bases or whose
  bases have no `auth`. It now visits spellings in sorted order and combines entries that canonicalize to the same
  identity with `combineCanonicalIdentityEntries`: map entries are merged recursively (`mergeIdentityFields`), so
  nested maps such as `credentials` or `principal` keep the keys set under each spelling, while scalars and lists are
  last-wins in sorted spelling order; the identity is the default when any spelling marks it `default: true`. A
  non-map entry (for example an `!include` string) keeps the first entry. Inputs are never mutated.
- `resolveComponentIdentityMarker` canonicalized only bare `default` markers to the global spelling; any other entry
  kept its own spelling. A partial override of a global identity spelled differently from atmos.yaml (for example
  `ADMIN: {alias: local}` for global `admin`) therefore became a second identity without the global identity's `kind`
  and credentials. This also pre-dates this change, but the spelling collapse made it reachable for marker input: a
  component with `admin: {alias: local, default: false}` and `ADMIN: {default: true}` collapsed to
  `ADMIN: {alias: local, default: true}`, which then split off as a default identity without a `kind`. Every entry
  that resolves to a global identity case-insensitively is now written under the global spelling, so partial
  overrides merge into that identity; identities unknown to atmos.yaml keep their own spelling.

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
  - `TestResolveCustomComponentInheritance_CaseVariantIdentityNames` (repeated 50 times to catch map-order
    dependence): `ADMIN`/`Operator` in the component collapse onto the inherited `admin`/`operator`, the component's
    default and fields win, inherited fields are kept, and the component in the stack keeps its own spelling.
  - `TestCustomComponentCaseVariantDefault_MergeWithGlobalAuth`: runs the resolved auth through
    `auth.MergeComponentAuthConfig` with a global default `operator`; the component's `ADMIN` default must be the one
    that survives. Before the spelling alignment it resolved to `operator` (the component's selection was lost).
  - `TestResolveCustomComponentInheritance_MultipleBasesCaseVariants` (repeated 50 times): the child selects the
    second base's spelling, a later base overrides an earlier one across spellings, and a base with two spellings
    collapses before merging.
  - `TestCustomComponentMultipleBasesCaseVariantDefault_MergeWithGlobalAuth`: two bases mark `admin` and `ADMIN` as
    default and the child selects `ADMIN`; after `auth.MergeComponentAuthConfig` the child's default is the only one,
    every time. With the base alignment call disabled, every multiple-base case fails.
  - `TestCustomComponentOwnCaseVariants_MergeWithGlobalAuth` (repeated 50 times): a component whose own `auth` has
    `admin: {default: false}` and `ADMIN: {default: true}`, with a base that has no `auth` and with no bases at all;
    after `auth.MergeComponentAuthConfig` the component's `admin` default is the only one.
- New `pkg/auth/config_helpers_case_variant_test.go`:
  - `TestMergeComponentAuthConfig_CaseVariantMarkersAreDeterministic` (each case repeated 100 times): conflicting
    markers in either spelling order resolve to the default, all-false markers keep the global default, and a marker
    combined with a full entry keeps the default. Before the change the conflicting cases failed intermittently.
  - `TestNormalizeComponentIdentityDefaultMarkers_CaseVariants`: the combining rule at the normalization step,
    including field merging, non-map entries, distinct identities, and no input mutation.
  - `TestMergeComponentAuthConfig_CaseVariantPartialOverrides` (each case repeated 100 times): a partial override
    and a marker under different spellings, a partial override under a non-global spelling, and one with its own
    default all merge into global `admin` (keeping `kind: aws/user`, applying the alias) without creating a second
    identity; an identity unknown to atmos.yaml keeps its own spelling. The non-global-spelling cases failed before
    the change.
  - `TestCombineCanonicalIdentityEntries_NestedFields`: `credentials` and nested `principal.account` keys from both
    spellings are kept, a map field present in only one spelling (`spec`, with nested `spec.options`) is kept,
    scalars and lists are last-wins, the default keeps the any-true rule, and map/scalar replacement works in both
    directions. Isolation is checked in both directions: the inputs are unchanged by the merge, mutating the inputs
    afterwards (merged and single-source maps, including nested ones) does not reach the result, and mutating the
    result does not reach the inputs. With the nested-map copy removed, the test fails.
  - `TestMergeComponentAuthConfig_CaseVariantNestedCredentials` (100 runs): `ADMIN` sets
    `credentials.access_key_id` and `admin` sets `credentials.secret_access_key`; both reach the merged `admin`
    identity. Both tests failed with the previous shallow field copy.
- `TestCustomComponentCaseVariantPartialOverride_MergeWithGlobalAuth` in `internal/exec` (50 runs per case): the
  review's input (`admin: {alias: local, default: false}`, `ADMIN: {default: true}`) through inheritance (no bases,
  a base without `auth`, a base with `auth`) and `auth.MergeComponentAuthConfig` yields one `admin` identity with its
  `kind`, the alias and the default. With the `resolveComponentIdentityMarker` change reverted, both inheritance
  cases fail.
- New `pkg/auth/identity_spellings_test.go` (moved from `internal/exec` with the implementation):
  - `TestAlignIdentitySpellings`: renaming to the inherited spelling, variants collapsing before renaming, exact
    inherited spellings kept, deterministic inherited spellings, no-op cases returning the input unchanged, and no
    mutation of the input.
  - `TestCollapseIdentityVariants`: smallest spelling kept, fields combined in sorted order, default when any
    variant marks it, no default marker added when none exists, non-map variants, and no-op cases.
- Every function in `pkg/auth/identity_spellings.go`, plus `resolveComponentIdentityMarker`,
  `normalizeComponentIdentityDefaultMarkers`, `combineCanonicalIdentityEntries`, `mergeIdentityFields` and
  `copyIdentityFieldValue`, has 100% statement coverage from the `pkg/auth` tests.
- `go test ./pkg/auth/...` once reported `TestAssumeRootIdentity_PostAuthenticate_StoresManagerAndProvider`
  (`pkg/auth/identities/aws`) as failing during a full run; it passed 5 times in isolation and twice more as a full
  package run. That package does not call any function changed here.
- Before the fix, every case where the child declares its own default failed with both defaults present; the
  "keep the inherited default" cases passed. After the fix all cases pass, including with `-count=3`.
- Both adapters in `internal/exec/stack_processor_custom_auth.go` have 100% statement coverage from the `internal/exec` tests.
- `go test ./internal/exec -run 'Custom|Container|Emulator|Inherit|Auth|StackProcessor|ProcessStack|Describe'` and
  `go test ./pkg/component/... ./pkg/config/... ./pkg/auth/... ./cmd/auth/...` pass.
- `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.

## Follow-ups

None.
