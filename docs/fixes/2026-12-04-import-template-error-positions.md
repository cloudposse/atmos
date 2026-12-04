# Fix: Template errors in imports with a `context` report the position in the source file

**Date:** 2026-12-04

## Summary

When a stack manifest imports a template with a `context`, Atmos parses the template as YAML, resolves structured
template references, and re-serializes it before rendering. A template error raised during that render (for example
`map has no entry for key "monitoring_stage"`) reported the line and column of the re-serialized text, not of the
user's file. Re-serialization sorts keys and drops comments, so the position often pointed at an unrelated line: a
failing action on line 2 was reported as `9:28`. Atmos now maps the position back to the source file, or removes it
when the action cannot be located unambiguously. The imports docs now also explain how to give optional context keys a
default value. Found while re-checking [issue #1688](https://github.com/cloudposse/atmos/issues/1688).

## Context

The YAML pre-pass in `processYAMLConfigFileWithContextInternal` (`internal/exec/stack_processor_utils.go`) runs only
when the import has a `context` and the template is valid YAML before rendering. It is needed: it turns plain
`"{{ .field }}"` references into structured values, and because it drops YAML comments, a template inside a `#` comment
is not evaluated (the original #1688 report). Removing the pre-pass would bring that back, so the fix is limited to
error reporting.

`text/template` reports positions only inside the error message (`template: NAME:LINE:COL: ...`, or `NAME:LINE:` for
parse errors), measured against the text it rendered.

The re-check of #1688 also covered the other reports on that issue. The comment case and the `{{ .vars.stage }}`
without-context case already work on `main`. A partial `context` with `{{ .key | default "x" }}` still fails by
default. That has been the case since v1.195.0, when imports started honoring `ignore_missing_template_values`
instead of always ignoring missing keys. It is documented behavior with opt-outs, so only the docs change for it.

## Changes

- New `internal/exec/template_error_position.go` with `remapReserializedTemplateError`. When the rendered text differs
  from the source, it reads the `NAME:LINE[:COL]` position for this template from the error message, finds the template
  action at that position in the rendered text, and searches the source for the same action text. If the action occurs
  exactly once (also trying YAML single-quote unescaping, `''` to `'`), the position is rewritten to the source line
  and column, keeping the offset within the action. Otherwise the position is removed (`template: NAME: ...`), because
  a wrong position is worse than none. The original error stays reachable through `Unwrap`, so `errors.Is` checks and
  the deferral decision are unaffected.
- `internal/exec/stack_processor_utils.go`: the import template render calls it on error, before any other handling.
- `website/docs/stacks/imports.mdx`: new "Default Values for Missing Context Keys" section. It explains why
  `{{ .key | default "x" }}` fails for a missing key, shows `{{ index . "key" | default "x" }}`, points to the per-import
  and global `ignore_missing_template_values` settings, and adds a tip on templates inside YAML comments (use
  `{{/* ... */}}` or delete the line).
- `pkg/datafetcher/schema/atmos/manifest/1.0.json`: the `component_auth` description no longer limits "the most
  specific `default: true` identity wins" to the built-in types. Since #3809, container and emulator inheritance also
  keeps a single, most specific default.

## Validation

- New `internal/exec/import_template_error_position_test.go`:
  - `TestImportTemplateErrorPositionPointsAtSourceFile` loads a stack that imports a template with a partial `context`.
    Before the change the error said `tmpl.yaml.tmpl:9:28`; it now says `tmpl.yaml.tmpl:2:29`, the source position of
    `.monitoring_stage`.
  - `TestImportTemplateErrorPositionUnchangedWithoutReserialization`: a template that is not valid YAML before
    rendering skips the pre-pass, and its correct position (`7:23`) is kept.
- New `internal/exec/template_error_position_test.go`: line and column mapping, line-only (parse error) mapping,
  YAML single-quote escaping, and position removal for an action that appears twice, is missing from the source, is not
  at the reported column, is unterminated, or whose line is out of range; a line-only position on a line with two
  actions; no change for a nil error, text that was not re-serialized, another template's position, and an unparsable
  number; `errors.Is` through the rewritten error. Every function in `template_error_position.go` has 100% statement
  coverage.
- `go test ./internal/exec/` (full package), `./pkg/datafetcher/...` and `./pkg/schema/...` pass. `go build ./...`
  succeeds and `atmos lint --changed` reports 0 issues.
- Manual, with a build of this branch on the #1688 reproduction cases: the partial-context case now reports
  `monitoring.yaml.tmpl:2:29` (was `9:28`), and every other case (comment, `{{ range }}` template, per-import and global
  `ignore_missing_template_values`, `index`, `.vars.stage` without context) behaves as on `main`.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds.

## Follow-ups

None.
