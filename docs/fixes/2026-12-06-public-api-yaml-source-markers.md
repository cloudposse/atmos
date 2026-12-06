# Fix: Public Go API returns internal `!atmos-yaml-source:` markers for YAML function tags

**Date:** 2026-12-06

## Summary

Since v1.234.0 (#3463, edition key `yaml_functions.explicit_tags`), the Atmos YAML loader carries each
explicit YAML function tag through the configuration pipeline as an internal source transport:

```text
!atmos-yaml-source:<per-process random id>:<base64 JSON: tag, absolute file path, line, column>:<argument>:atmos-yaml-source-end:<id>
```

The CLI converts the transport back before printing, but the public Go packages that other programs
import did not. Programs that embed Atmos, such as `cloudposse/terraform-provider-utils`, received the
transport for every YAML function that was not evaluated. The output changed on every run (the id is
random per process), leaked the absolute path of the stack manifest, and forced callers to depend on
Atmos internals. `stack.ProcessYAMLConfigFiles` also returned YAML documents with custom tags
(`!env "AWS_REGION"`), which Terraform's `yamldecode()` rejects.

Public APIs now return an unevaluated function as the plain string `"!tag argument"`, as in v1.227.0
(issue #3833). The CLI and the internal pipeline are unchanged.

## Context

The transport is created in `pkg/utils/yaml_tag_walker.go` and `pkg/utils/yaml_utils.go` (gated by
`ExplicitYAMLTags`) and removed only on CLI output paths (`u.ConvertToYAML` with `RestoreTags`, and
`yamlsource.Display` in the JSON and yq paths). `pkg/describe`, `pkg/spacelift` and `pkg/stack` had no
reference to `yamlsource`, and `yamlsource.Display` does not walk structs, so the typed provenance
records in the `sources` section would have leaked even with `Display`.

`utils.UnmarshalYAML` uses an empty `AtmosConfiguration` (the latest edition), so external callers could
not avoid the transport by pinning an edition. Thirteen internal callers, however, rely on it keeping the
transport when they re-parse rendered configuration.

Affected public entry points:

- `describe.ProcessComponentInStack`, `describe.ProcessComponentFromContext`,
  `describe.ExecuteDescribeComponent`, `describe.ExecuteDescribeStacks`.
- `spacelift.CreateSpaceliftStacks`, `spacelift.TransformStackConfigToSpaceliftStacks`.
- `stack.ProcessYAMLConfigFiles` (maps and YAML documents), `stack.ProcessYAMLConfigFile`.
- `utils.UnmarshalYAML`.

## Changes

- `pkg/function/yamlsource/plain.go` (new):
  - `Plain` returns a value with every transport replaced by its `"!tag argument"` expression. It walks
    map keys and values, slices, arrays, pointers, interfaces and the exported fields of structs, keeps
    container, named and defined pointer types, and never modifies its input. It first indexes every
    pointer, map and slice reachable from the input and propagates "reaches a source" along the
    references, so only containers on a path to a source are copied. Each pointer, map and slice is
    converted once: a value shared by several paths stays shared in the result, a cycle in the input
    becomes the same cycle in the copy, and trees of any depth are converted (there is no depth limit).
    Slices are identified by address, type and length, so slices of different lengths that share a
    backing array are copied separately and their copies no longer share storage. Exported fields
    promoted through an unexported embedded struct are converted too; an unexported embedded pointer is
    left as is. `PlainMap` is the `map[string]any` form.
  - Public output uses a formatter that also converts sources nested in another source's argument (for
    example an `!env` value interpolated into an unevaluated `!template`). `Expression` keeps nested
    sources for explicit evaluators and is unchanged.
  - A converted map key never replaces another entry: an authored key that already reads
    `"!tag argument"` keeps its value, and among converted keys that collide the one whose original
    spelling (formatted with `fmt.Sprint`) sorts first wins. This is deterministic whenever the
    formatted spellings differ, which they always do for string keys; keys that format identically keep
    map iteration order.
  - `PlainTags` is the YAML-node counterpart of `RestoreTags`: it turns each node tagged with an explicit
    function (a scalar or a flow sequence) into a plain string scalar, rewrites transports embedded in
    other scalars (for example a template that interpolated a function value into text) and inside tagged
    arguments (the elements of a sequence argument are converted before it is serialized), keeps core tags
    such as `!!str`, and reports whether anything changed. In a mapping it applies the same key-collision
    rule as `Plain`, so a converted key never duplicates another key and the document stays valid.
- `pkg/describe`: the four public functions return their result through `publicResult`, which applies
  `PlainMap` and returns error results unchanged.
- `pkg/spacelift`: `TransformStackConfigToSpaceliftStacks` converts its result with `PlainMap` on its
  single success return. `CreateSpaceliftStacks` now processes manifests with the internal
  `exec.ProcessYAMLConfigFiles`, so the transformation sees the same data as before, and returns the
  converted result of `TransformStackConfigToSpaceliftStacks`.
- `pkg/stack`: `ProcessYAMLConfigFiles` converts its maps with `PlainMap`. The document at index `i` is
  the YAML of the stack config of `filePaths[i]`, stored under the name the new
  `exec.StackFileName` derives (extracted from `exec.ProcessYAMLConfigFiles`, which now uses it too).
  A document that needs a change is paired with its own stack config by that name, never by content,
  and rendered again from the converted config (new `pkg/stack/public_yaml.go`). A document rendered
  this way agrees exactly with its map entry, including which entry is kept when converted keys collide:
  `Plain` chooses it while the source metadata is still available, and the YAML encoder's key order
  (which compares digit runs as numbers) no longer matters. A document is rendered from its config only
  when that config's YAML is the document itself. When two files share a name (`a.yaml` and `a.yml`
  with different content), the map holds only one of them, so the other file's document cannot match
  that entry; it is converted with `PlainTags` instead, which still removes every transport. Documents that
  need no change are returned byte for byte, and parse or encode failures are wrapped with the new static
  error `errUtils.ErrPublicYAMLConversion`. `ProcessYAMLConfigFile` converts its result.
- `pkg/utils/yaml_utils.go`: `UnmarshalYAML` returns plain strings. The previous behavior is kept as
  `UnmarshalYAMLWithSources`, which all internal callers (`internal/exec`, `pkg/config`,
  `pkg/component/terraform`, `pkg/secrets/scoped`, `pkg/terraform/backend`, `pkg/utils/yq_utils.go`,
  `pkg/yaml`) and two internal round-trip tests now use.
- `pkg/secrets/scoped/stack.go` called the public `stack.ProcessYAMLConfigFile`; it now calls the internal
  `exec.ProcessYAMLConfigFile`, so it keeps the transport it needs.
- The public functions are marked `PUBLIC API - DO NOT REMOVE`, as in #2996.
- New test helper package `pkg/function/yamlsource/sourcetest`: a minimal project whose manifest uses
  `!terraform.output`, `!env`, `!template`, the argument-less `!repo-root` and an authored quoted
  string, plus assertions that no transport or encoded metadata remains.

## Validation

- New regression tests run every public entry point listed above on that project and assert the plain
  strings (`!terraform.output vpc vpc_id`, `!env AWS_REGION`, `!template app-name`, the unchanged
  authored `!env QUOTED`) and the absence of `atmos-yaml-source` and encoded source metadata:
  `pkg/describe/public_api_sources_test.go`, `pkg/spacelift/public_api_sources_test.go` (explicit and
  discovered manifests), `pkg/stack/public_api_sources_test.go` (maps, raw configs, YAML documents that
  decode without custom tags, and error results), and `pkg/utils/yaml_unmarshal_public_test.go` (map,
  typed map, struct and `any` targets, plus `UnmarshalYAMLWithSources` keeping the transport).
- A temporary test confirmed that the internal `exec.ExecuteDescribeComponent`, which the public wrapper
  returned unchanged before this fix, still contains the transport for the same project.
- `pkg/function/yamlsource/plain_test.go` covers nested and typed containers, structs with unexported
  fields, pointers, defined pointer types, named string types, arrays, map keys and key collisions,
  unchanged inputs and unchanged neighbors returned without a copy, input isolation, authored strings
  and foreign markers left alone, pointer and map cycles (including a source reachable only through a
  cycle, from either start), branching pointer graphs, shared pointers and slices, a 1000-level tree,
  fields promoted through an unexported embedded struct, sources nested in a `!template` argument, and
  `PlainTags` on scalars, sequences, argument-less tags, core tags, embedded transports, transports
  inside tagged scalar and sequence arguments, and colliding mapping keys (checked against `PlainMap`),
  including a `RestoreTags` round trip. `TestPlainYAMLDocumentsDropCollidingConvertedKeys` checks that a
  stack document with a tagged key and the same authored key still decodes, and
  `TestPlainStackDocumentsAgreeWithMapsOnKeyCollisions` checks over 90 pairs of colliding transported
  keys that the document keeps the same entry as the map.
  `TestPlainStackDocumentsPairEachDocumentWithItsOwnStack` uses two stacks whose YAML is identical once
  tags are restored but whose maps keep different entries, `TestPlainStackDocumentsIgnoreAStackWhoseYAMLDiffers`
  covers two files sharing a name, `TestProcessYAMLConfigFilesPairsDocumentsWithStacksByName` runs two
  stack files end to end, and `TestStackFileName` covers the extracted name helper.
- `TestProcessYAMLConfigFilesConvertsSourcesInterpolatedByImportTemplates` passes a `!env` value through
  an import `context` into a template in the imported file, which puts the transport inside ordinary
  text, and checks that the YAML document and the map both read `!env AWS_REGION-suffix`.
- Patch coverage of the changed non-test lines: 97.1%. The uncovered lines are YAML encoder errors and a
  parse error on YAML Atmos just produced.
- `go test` passes for `pkg/function/yamlsource`, `pkg/utils`, `pkg/describe`, `pkg/spacelift`,
  `pkg/stack/...`, `pkg/secrets/...`, `pkg/config/...`, `pkg/yaml/...`, `pkg/merge`,
  `pkg/component/helm`, `pkg/terraform/backend`, `internal/exec/...` and `cmd/...`.

## Follow-ups

None.
