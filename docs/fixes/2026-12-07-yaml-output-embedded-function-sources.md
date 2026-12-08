# Fix: YAML output shows embedded YAML functions as `!tag argument`

**Date:** 2026-12-07

## Summary

When YAML functions were not evaluated, YAML output showed the internal source transport for a
function inside larger text. For example, `embedded: 'prefix-{{ .vars.tagged }}'` with
`tagged: !env X` printed as
`prefix-!atmos-yaml-source:<random id>:<base64 with the absolute manifest path>:X:atmos-yaml-source-end:<id>`.
The transport changes on every run and contains the absolute path of the stack manifest. Now YAML
output shows `prefix-!env X`, the same text that JSON output already showed.

## Context

- The stack processor carries an unevaluated explicit tag as a source transport string. YAML
  output restores a value that is exactly one source as a tag (`yamlsource.RestoreTags` in
  `ConvertToYAML`). A source inside larger text, or inside the argument of a restored tag, cannot
  be a tag, so `RestoreTags` leaves it unchanged.
- JSON output uses `yamlsource.Display`, which shows every source as its expression.
- `ConvertToYAML` also serves internal passes (template rendering of sections and manifests,
  stack documents, backend configuration). They parse its result again and must keep the
  transport so the functions can still be evaluated. So `ConvertToYAML` must not change.

## Changes

- New `yamlsource.ShowEmbedded(node)`: after `RestoreTags`, it rewrites each source left in a
  scalar's text as its `!tag argument` expression, including sources nested in an argument. When
  it rewrites a value, it removes folded style, which the long transport text caused.
- New `utils.ConvertToDisplayYAML`: `ConvertToYAML` for output, which also runs `ShowEmbedded`.
  `ConvertToYAML` is unchanged.
- Output paths use `ConvertToDisplayYAML`:
  - `PrintAsYAML`, `PrintAsYAMLSimple`, `GetHighlightedYAML`, `PrintAsYAMLToFileDescriptor`,
    `WriteToFileAsYAML`, `WriteToFileAsYAMLWithConfig` (describe output to the terminal, the
    pager and `--file`; Helmfile, Ansible and Terraform varfiles that Atmos writes as YAML).
  - The provenance renderer (`pkg/provenance`), which produces the default terminal output of
    `describe component`.
  - The YAML formats of `list` and `list dependencies`, and the merged values that the `atmos stack`
    commands read for display.

## Validation

- `pkg/function/yamlsource/show_embedded_test.go`: embedded sources, sources nested in a tag
  argument, lists, folded style removed only when a value changes, whole tags and quoted strings
  unchanged.
- `pkg/utils/yaml_display_test.go`: `ConvertToDisplayYAML` output; `ConvertToYAML` still keeps the
  embedded transport and the tag for internal passes; highlighted, simple, file and log output.
- `internal/exec/describe_embedded_sources_test.go`: `describe component` with and without
  provenance writes `embedded: prefix-!env DESCRIBE_EMBEDDED_TAG` and no transport; the test fails
  without `ShowEmbedded`. With functions evaluated, the output is `embedded: prefix-evaluated`, so
  the pipeline still evaluates the embedded function.
- Manual check with a build of this branch and the v1.235.1 binary on a scratch project:
  provenance, plain YAML and `--file` output now show `prefix-!env TAGCHECK_VAR`; evaluated output
  is unchanged.

## Follow-ups

None.
