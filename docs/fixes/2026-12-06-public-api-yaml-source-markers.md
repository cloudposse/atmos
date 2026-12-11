# Fix: Public Go API returns internal `!atmos-yaml-source:` markers for YAML function tags

**Date:** 2026-12-06 (contract revised 2026-12-09)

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
Atmos internals.

Public APIs now return an unevaluated function as a typed `yamlsource.Unevaluated{Tag, Arg}` value
(issue #3833). The CLI and the internal pipeline are unchanged.

A plain `"!tag argument"` string, as Atmos returned before explicit tags, is not used: since #3463 an
authored quoted string such as `'!env X'` is a literal, so returning the same string for the literal and
for the unevaluated function would make them impossible to tell apart.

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

- `pkg/function/yamlsource/unevaluated.go` (new): the exported `Unevaluated` type, with `Tag`, `Arg`
  and `Sequence` (the argument was written as a YAML sequence, such as `!terraform.state [vpc, vpc_id]`).
  - `MarshalYAML` returns the tagged node, built by the same code as `RestoreTags`, so a public result
    marshals to exactly the YAML the CLI prints (`!env "AWS_REGION"`, `!ci.labels [a, b]`).
  - `MarshalJSON` returns the string `"!tag argument"`: JSON has no tags. `String` returns the same text.
  - `FindUnevaluated` lists the `Unevaluated` values in a public result with their paths (such as
    `assume_role.role_arn` or `subnets[1]`), in path order, for callers that must reject configuration
    that is not fully evaluated, such as a Terraform backend. It walks string-keyed maps, slices and
    arrays by kind, so named types such as `type Vars map[string]any` give the same result; it stops at a
    map or slice that contains itself, while a value shared by two paths is reported under each; and it
    quotes a key containing a path delimiter (`tags["a.b"]`), so it cannot be confused with a nested key.
    It does not walk structs or pointers, so it misses an `Unevaluated` value held in a struct field,
    including an `any` field of a struct that `UnmarshalYAML` filled. Callers with such results must
    check those fields themselves. It also finds only functions that kept their `Unevaluated` type: a
    function decoded into a typed `string` slot, such as `!env AWS_REGION` in
    `UnmarshalYAML[map[string]string]`, becomes the text `"!env AWS_REGION"` and is not reported. An
    empty result therefore means "fully evaluated" only for maps, slices and arrays whose function
    values can hold `any`.
- `pkg/function/yamlsource/public.go` (new):
  - `Public` returns a value without the transport. A source held where any value can be stored (a map
    value or slice element of type `any`, or the root) becomes an `Unevaluated` value. A source that
    cannot be replaced by a typed value becomes the readable text `"!tag argument"`: a typed `string`
    (such as a field of a provenance record, or a `map[string]string` value), a map key, or a source a
    template interpolated into larger text. `PublicMap` is the `map[string]any` form.
  - It walks map keys and values, slices, arrays, pointers, interfaces and the exported fields of
    structs, keeps container, named and defined pointer types, and never modifies its input. It first
    indexes every pointer, map and slice reachable from the input and propagates "reaches a source"
    along the references, so only containers on a path to a source are copied. Each pointer, map and
    slice is converted once: a value shared by several paths stays shared in the result, a cycle in the
    input becomes the same cycle in the copy, and trees of any depth are converted. Slices are identified
    by address, type and length, so slices of different lengths that share a backing array are copied
    separately. Exported fields promoted through an unexported embedded struct are converted too; an
    unexported embedded pointer is left as is.
  - Sources nested in another source's argument (for example an `!env` value interpolated into an
    unevaluated `!template`) become readable text in the argument. `Expression` keeps nested sources for
    explicit evaluators and is unchanged.
  - A converted map key never replaces another entry: an authored key that already reads
    `"!tag argument"` keeps its value, and among converted keys that collide the one whose original
    spelling sorts first wins. The spelling is built through reflection (see below), not with
    `fmt.Sprint`, so a key's `String` method never runs and never changes the order.
- `pkg/function/yamlsource/public_tags.go` (new): `PublicTags` is the YAML-node counterpart of `Public`.
  It keeps explicit function tags and removes only the transport: a scalar that is exactly one source
  becomes its tagged node, and a source inside other text (including the argument of a tagged node)
  becomes readable text. In a mapping, a key that becomes text follows `Public`'s collision rule, and
  tagged keys with the same tag and argument (kept apart by their positions while merging) keep the first
  in document order, so the document stays valid YAML.
- `pkg/describe`: the four public functions return their result through `publicResult`, which applies
  `PublicMap` and returns error results unchanged. New options for `ProcessComponentInStack` and
  `ProcessComponentFromContext`: `WithSkipYamlFunctions(functions...)` leaves the named functions
  unevaluated while the others are evaluated (it fills the existing internal `Skip` list), and
  `ChildProcessYamlFunctions()` returns the functions whose evaluation starts a child process
  (`!terraform.output` runs terraform, `!exec` runs a shell command). A Terraform provider plugin passes
  them to `WithSkipYamlFunctions` instead of disabling every YAML function. Only functions evaluated after
  the manifests are loaded can be skipped; the ones the manifest loader resolves while reading a file
  (`!include`, `!include.raw`, `!starlark`, `!ci.labels`, `!literal`, `!append`) always run, and the
  option's documentation says so.
- `pkg/spacelift`: `TransformStackConfigToSpaceliftStacks` converts its result with `PublicMap` on its
  single success return. `CreateSpaceliftStacks` now processes manifests with the internal
  `exec.ProcessYAMLConfigFiles`, so the transformation sees the same data as before, and returns the
  converted result of `TransformStackConfigToSpaceliftStacks`.
- `pkg/stack`: `ProcessYAMLConfigFiles` converts its maps with `PublicMap`. Its YAML documents keep the
  tagged nodes the CLI prints. A document that still needs a change (a source inside text, or repeated
  tagged keys) is paired with its own stack config by the name the new `config.StackFileName` (in `pkg/config`, which owns stack naming) derives
  (extracted from `exec.ProcessYAMLConfigFiles`, which now uses it too), never by content, and rendered
  again from the converted config (`pkg/stack/public_yaml.go`), so it agrees with its map entry. A
  document is rendered from its config only when that config's YAML is the document itself. When two
  files share a name (`a.yaml` and `a.yml` with different content), the other file's document is
  converted with `PublicTags` instead, which still removes every transport. Documents that need no change
  are returned byte for byte, and parse or encode failures are wrapped with the new static error
  `errUtils.ErrPublicYAMLConversion`. `ProcessYAMLConfigFile` converts its result.
- `pkg/utils/yaml_utils.go`: `UnmarshalYAML` converts its result with `Public`, through a pointer to the
  target, so the target type decides the form (`any` holds `Unevaluated`, `string` holds text). The
  previous behavior is kept as `yaml.UnmarshalWithSources` in the YAML package (`pkg/yaml`), which all
  internal callers (`internal/exec`, `pkg/config`, `pkg/component/terraform`, `pkg/secrets/scoped`,
  `pkg/terraform/backend`, `pkg/yaml`) and the internal round-trip tests now use. Per review, no new
  function is added to `pkg/utils`: `UnmarshalYAML` and the `pkg/utils` tests call the existing
  `UnmarshalYAMLFromFile` directly.
- After #3843 merged: the `describe --query` path (`EvaluateYqExpressionWithSources`) keeps the function
  sources it restores from tags, so its decode uses the internal decoder (`UnmarshalYAMLFromFile`) instead
  of the public `UnmarshalYAML`, which would turn them into `Unevaluated` values. Its tests caught this.
- `pkg/utils/yq_utils.go`: `EvaluateYqExpression` and `EvaluateYqExpressionWithType` decode their result
  with the public `UnmarshalYAML`. Their input shows transported sources as text, so a function tag in a
  result can only come from an `Unevaluated` input value, which now returns as one instead of in the
  internal transport form.
- `pkg/merge`: the deep copy keeps an `Unevaluated` value as an immutable leaf. Without it, merging
  public results (as `utils_deep_merge_yaml` does) turned the value into a map of its fields.
- `pkg/secrets/scoped/stack.go` called the public `stack.ProcessYAMLConfigFile`; it now calls the internal
  `exec.ProcessYAMLConfigFile`, so it keeps the transport it needs.
- The public functions are marked `PUBLIC API - DO NOT REMOVE`, as in #2996.
- New test helper package `pkg/function/yamlsource/sourcetest`: a minimal project whose manifest uses
  `!terraform.output`, `!env`, `!template`, the argument-less `!repo-root` and an authored quoted
  string, the values a public API must return for them, and assertions that no transport or encoded
  metadata remains (`RequireNoTransport`) and that values which never hold paths do not contain the
  project path (`RequireNoProjectPath`). It writes `base_path` as an encoded YAML string, so any temporary
  directory works.
- `Public` spells only converted map keys for collision ordering, through reflection, so it never calls a
  key's `String` or other methods.
- The `Unevaluated` guarantee applies to editions with explicit YAML tags. A project pinned to an earlier
  edition keeps the legacy `"!tag argument"` string for an unevaluated function, since there it cannot be
  told apart from an authored string; `Public` never converts such strings. The public API docs say so.
- `pkg/function/execbatch`: batch `!exec` evaluation honors a skip entry spelled `!exec` as well as `exec`
  (through `tag.IsSkipped`, as the per-value check does). `WithSkipYamlFunctions(ChildProcessYamlFunctions()...)`
  passes `!exec`, so with `settings.functions.exec.max_concurrency` above 1 the command used to run.
- `pkg/merge`: a non-nil `*Unevaluated` is also a leaf, copied so the result shares nothing with the input;
  before, it was merged field by field into an earlier map.
- `FindUnevaluated` walks maps whose keys are not all strings (YAML `1: a` decodes into `map[any]any`),
  writing a non-string key as `[key]`, and searches a shared value without functions only once.
- `PublicTags`: the items of a tagged sequence are the function's argument, so a whole source among them
  becomes readable text, not a new tagged node. Mapping keys are compared by value, as the YAML decoder
  compares them whatever their tags: a tagged key whose value another key holds is written as its readable
  text. An alias to an anchor inside a dropped entry is replaced by a copy of the value it referred to; a
  value that refers to itself (`&saved [*saved]`) is copied once, keeping its anchor so the copy refers to itself.
- `utils.UnmarshalYAML` fails with `ErrPublicYAMLUnconvertibleFunction` when the transport is still
  reachable after `Public`, which happens only for a field `Public` cannot replace without changing the
  caller's value, such as a promoted field of an unexported embedded pointer that a custom `UnmarshalYAML`
  filled (`yamlsource.HoldsTransport`).
- The `Public` doc states that sharing is kept between references of the same type only.
- `pkg/spacelift`: `TransformStackConfigToSpaceliftStacks` reads `settings.spacelift.labels` with checked
  assertions, as readable text before the labels are deduplicated. A label that holds a function, as the
  pipeline's transport or as an `Unevaluated` value (as public stack output holds a tagged label), becomes
  `!tag argument` (through the new `yamlsource.Readable`), so it deduplicates with an authored
  `'!tag argument'` label. Absent or `null` labels are no labels; any other non-string label, or labels that
  are neither null nor a list, fail with `ErrSpaceliftInvalidLabels` instead of panicking.
- Alias repair gives each repaired copy that refers to itself an anchor name unused in the document
  (`saved-2`), so an alias to a retained anchor with the same name is not redirected, and turns a value
  reached directly while it is being copied into an alias to its copy, so it cannot recurse without end.
  The suffix search for a base name resumes after the last suffix it gave out (still checking every anchor
  in the document), so naming many copies of one anchor is linear rather than quadratic.
- The `[]any` branch of the Spacelift label reading moved into its own helper, to keep the cyclomatic
  complexity within the lint limit.

## Validation

- Regression tests run these entry points on the shared `sourcetest` project and assert its expected
  values (an `Unevaluated` value for `!terraform.output`, `!env` and `!template`, and the authored
  `'!env QUOTED'` as a `string`) plus the absence of `atmos-yaml-source`, encoded source metadata and
  the project path: `ProcessComponentInStack`, `ProcessComponentFromContext` and
  `ExecuteDescribeComponent` (`pkg/describe/public_api_sources_test.go`), `CreateSpaceliftStacks` with
  explicit and discovered manifests (`pkg/spacelift/public_api_sources_test.go`), and
  `ProcessYAMLConfigFiles` (maps, raw configs, and YAML documents that keep their tags and decode back
  with `UnmarshalYAML` into the same values) and `ProcessYAMLConfigFile`
  (`pkg/stack/public_api_sources_test.go`). The expected values leave out `!repo-root`, which can
  resolve while loading, so its value is not asserted.
- `TransformStackConfigToSpaceliftStacks` is tested on a constructed input and asserts only the
  `!env` value plus the absence of transport and the project path. The stack tests also cover error
  results and documents paired with their stacks. `ExecuteDescribeStacks` converts its result with
  `publicResult`, which `TestPublicResultConvertsSourcesAndKeepsErrors` covers directly, but the entry
  point itself is not exercised by these tests.
- `pkg/utils/yaml_unmarshal_public_test.go` tests `UnmarshalYAML` on its own input instead of the shared
  project (map, typed map and struct targets, and a YAML round trip). It asserts `Unevaluated` values
  for `!terraform.output`, `!env` and `!store` and the authored `'!env QUOTED'` as a `string`; the input
  has no `!template`, and it includes a `!repo-root` key without asserting its value.
  `pkg/yaml/unmarshal_test.go` covers `UnmarshalWithSources` keeping the transport.
- `TestProcessComponentInStackSkipsOnlyTheNamedFunctions` evaluates `!env` and `!template` while
  `!terraform.output` is skipped and returned as `Unevaluated`, without running terraform.
- `pkg/function/yamlsource/unevaluated_test.go` covers YAML and JSON marshaling (scalar, empty and
  sequence arguments) and `FindUnevaluated`. `TestPublicMarshalsLikeRestoreTags` checks that the YAML of
  a public result equals the CLI's `RestoreTags` output for the same transported values.
- `pkg/function/yamlsource/public_test.go` covers nested and typed containers, structs with unexported
  fields, pointers, defined pointer types, named string types, arrays, map keys and key collisions,
  unchanged inputs and unchanged neighbors returned without a copy, input isolation, authored strings
  and foreign markers left alone, pointer and map cycles (including a source reachable only through a
  cycle, from either start), branching pointer graphs, shared pointers and slices, a 1000-level tree,
  fields promoted through an unexported embedded struct, sources nested in a `!template` argument, and
  `PublicTags` on tagged scalars and sequences, core tags, embedded transports, transports inside tagged
  arguments, colliding converted keys (checked against `PublicMap`) and repeated tagged keys.
- `TestPublicStackDocumentsAgreeWithMapsOnKeyCollisions` checks over 90 pairs of colliding transported
  keys that the document keeps the same entry as the map.
  `TestPublicStackDocumentsPairEachDocumentWithItsOwnStack` uses two stacks whose YAML is identical once
  tags are restored but whose maps keep different entries, `TestPublicStackDocumentsIgnoreAStackWhoseYAMLDiffers`
  covers two files sharing a name, `TestProcessYAMLConfigFilesPairsDocumentsWithStacksByName` runs two
  stack files end to end, and `TestStackFileName` covers the extracted name helper.
- `TestProcessYAMLConfigFilesConvertsSourcesInterpolatedByImportTemplates` passes a `!env` value through
  an import `context` into a template in the imported file, which puts the transport inside ordinary
  text, and checks that the YAML document and the map both read `!env AWS_REGION-suffix`.
- `TestMergeKeepsUnevaluatedFunctions` checks that an `Unevaluated` value merges exactly like a string
  in the same position, for every list merge option.
- Review round 3 (each new test fails on the previous code and passes now):
  `TestParallelExecDocument` skips with both `exec` and `!exec` at concurrency 1 and 3;
  `TestMergeKeepsUnevaluatedPointers`; `TestFindUnevaluatedInMapsWithMixedKeys`,
  `TestFindUnevaluatedSearchesSharedPlainValuesOnce` (2^30 paths to a plain leaf) and
  `TestFindUnevaluatedDoesNotTreatACutCycleAsClean`; `TestPublicTagsKeepsWholeSourcesInsideTaggedSequencesAsText`,
  `TestPublicTagsRepairsAliasesToDroppedEntries` and `TestPublicTagsAvoidsKeysTheDecoderSeesAsDuplicates`;
  `TestUnmarshalYAMLRejectsFunctionsItCannotConvert` and `TestHoldsTransport`. `TestWriteProjectEncodesTheBasePath`
  now really creates the project under the quoted directory (through `GOTMPDIR`), and
  `TestLeaksPathChecksDecodedScalars` covers a Windows path escaped in a quoted scalar.
- `TestTransformStackConfigToSpaceliftStacksAcceptsUnevaluatedLabels`,
  `TestTransformStackConfigToSpaceliftStacksRejectsInvalidLabels` and `TestExplicitSpaceliftLabels` cover the
  label handling; `TestStackFileName` moved with the helper to `pkg/config`.
- `TestPublicTagsRepairsAliasesToRecursiveDroppedValues` overflowed the stack on the previous alias repair
  and passes now.
- `TestPublicTagsGivesRepairedAnchorsUniqueNames`, the "an ancestor reached directly" case (a stack
  overflow before) and `TestTransformStackConfigToSpaceliftStacksDeduplicatesLabelsAsTheyRead` fail on the
  previous code and pass now.
- `TestPublicTagsNamesManyRepairedCopiesOfOneAnchor` names 10,000 copies of one anchor in 0.01s (2.67s
  with the previous suffix search), and `TestPublicTagsResumesSuffixesWithoutReusingRetainedAnchors`
  checks that a resumed search still skips a retained `saved-3`.
- `go test` passed for `pkg/utils`, `pkg/merge`, `pkg/describe`, `pkg/stack`, `pkg/spacelift`,
  `pkg/function/...`, `pkg/list/...`, `pkg/secrets/...` and `internal/exec`. golangci-lint was not run
  locally; CI is the first lint pass.

## Follow-ups

`cloudposse/terraform-provider-utils` adopts the new contract after this ships: it skips only
`ChildProcessYamlFunctions()` (so `!env`, `!terraform.state`, `!store` and the others are evaluated in
the provider) and fails with an error naming the function when `backend`, `remote_state_backend` or
`workspace` holds an `Unevaluated` value (`FindUnevaluated`).
