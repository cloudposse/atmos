# Fix: `describe --query` keeps unevaluated YAML functions as tags

**Date:** 2026-12-07

## Summary

With `--query`, the `describe` commands printed an unevaluated YAML function as a quoted string
(`tagged: '!env X'`). Without `--query`, the same value printed as a real tag
(`tagged: !env "X"`). In the query output, an unevaluated function looked the same as an authored
quoted string, which the `yaml_functions.explicit_tags` edition (#3463) treats as a literal.
Now the query output shows the tag, the same as the output without a query. Issue: #3842.

## Context

- The stack processor carries an explicit tag that it does not evaluate as an internal function
  source. YAML output restores the tag (`yamlsource.RestoreTags` in `ConvertToYAML`), and JSON
  output shows the `!tag argument` expression (`yamlsource.Display` in `ConvertToJSON`).
- `utils.EvaluateYqExpression` converted the data with `yamlsource.Display` before it ran yq,
  so each source became the plain string `"!tag argument"`. The result was decoded back to Go
  values, and the tag was lost before the output was serialized.
- `EvaluateYqExpression` also serves YAML functions (`!store`, `!terraform.output`), secrets, list
  filters and Terraform selection. These callers expect the readable expression, so its result does
  not change.

## Changes

- New `utils.EvaluateYqExpressionWithSources` (`pkg/utils/yq_sources.go`):
  - yq reads the data as YAML with the tags restored, which is the same text that the output
    without a query shows.
  - Each explicit tag in the yq result becomes a function source again with the new
    `yamlsource.CaptureTags`, the reverse of `RestoreTags`: a scalar argument as a scalar source, a
    sequence argument (`!ci.labels [a, b]`) as a sequence source. The node's anchor is kept, so an
    alias that a query creates still resolves. A function tag on a mapping cannot come from a
    source and is reported as `ErrUnsupportedYamlTag`.
  - The result is printed like an unqueried section: YAML output shows tags, JSON output shows
    `!tag argument`.
  - A source inside larger text (for example a template that interpolates a tagged value) cannot
    be restored as a tag. It is shown as its expression before yq runs, as before, so the internal
    transport never reaches the output.
- `EvaluateYqExpression` and `EvaluateYqExpressionWithSources` share the result decoding
  (`evaluateYqData`).
- New `yamlsource.DisplayEmbedded`: like `Display`, but a value that is exactly one source is
  kept. `Display` and `DisplayEmbedded` share one walker.
- The `describe` commands use the new function: `component`, `stacks`, `affected`, `dependents`,
  `locals`, `workflows` and `config`.
- A top-level scalar query result (`--query .vars.tagged`) is printed as bare text, as before:
  `rawScalarOutput` shows a source as its `!tag argument` expression.
- Moving the `yaml.Marshal` call into `decodeYqNode` put it inside this diff. CodeQL uses its output as
  the source of nine `go/allocation-size-overflow` alerts that were already open on `main`, so the PR
  check reported them as new and the code-scanning ruleset blocked the merge. The eight flagged
  allocations (`cmd/secret/keygen_scope.go`, `cmd/terraform/migrate/migrate.go`,
  `internal/exec/deferred_contexts.go`, `internal/exec/helmfile_preview.go`,
  `pkg/artifact/produce/identity.go`, `pkg/artifact/service/publish.go`, `pkg/auth/hooks.go`,
  `pkg/git/resolve.go`) now size their capacity hint from one length instead of a sum, the pattern
  already used elsewhere for this rule. The map or slice grows as before; no behavior change.

## Validation

- Unit tests (`pkg/utils/yq_sources_test.go`): YAML and JSON output of a queried map with a scalar
  tag, a sequence tag, an argument-less tag, an authored quoted string and a plain value; scalar
  results; results without sources are the same as `EvaluateYqExpression`'s; embedded sources;
  errors; the bare scalar output.
- `pkg/function/yamlsource/capture_tags_test.go`: a round trip through `CaptureTags` and
  `RestoreTags` gives the same YAML; quoted strings and YAML core tags are not captured; anchors
  and aliases still resolve; a tagged mapping is rejected. A query that anchors and aliases a
  tagged value failed with `unknown anchor 'x' referenced` before the anchor was kept.
- `pkg/function/yamlsource/display_embedded_test.go`: whole sources kept, embedded sources shown
  in maps, slices and typed containers, input not modified.
- `internal/exec/describe_query_function_tags_test.go`: `describe component` (YAML, JSON, functions
  evaluated) and `describe stacks` on a temporary project. The YAML tests fail without the fix
  (`tagged: '!env DESCRIBE_QUERY_TAG'`).
- Manual check with a build of this branch and the v1.235.1 binary on a scratch project: the query
  output now matches the output without a query; JSON, scalar and evaluated output are unchanged.
- Tests for the packages with the resized allocations pass (`cmd/secret`, `cmd/terraform/migrate`,
  `pkg/artifact/...`, `pkg/git`, `pkg/auth`, and the deferred-context and preview tests in `internal/exec`).

## Follow-ups

- Without `--query`, YAML output still shows the internal transport for a source inside larger
  text (for example `prefix-{{ .vars.tagged }}` with functions not evaluated). This exists on
  v1.235.1 and is not changed here: `ConvertToYAML` is also used by internal template passes,
  which must keep the transport.
