# Fix: Quoted `status` text no longer bypasses the step success gate

**Date:** 2026-12-22

## Summary

A workflow or custom command step whose `when:` CEL expression compared a value to the text `"status"`
(for example `env['MODE'] == 'status'`) was treated as referencing the lifecycle `status`, so the implicit
success gate was skipped and the step ran after an earlier step failed. Only a real `status` identifier now
opts out of the gate.

## Context

Steps run only while the run status is `success` unless their condition mentions `success`, `failure`,
`always`, or the CEL `status` identifier. `celMentionsIdentifier` (pkg/condition/cel.go) found identifiers by
splitting the expression on non-identifier characters, including quotes, so the content of a string literal
became a token. Reported by CodeRabbit on PR #3885 while reviewing the step documentation.

## Changes

- `pkg/condition/cel.go`: the identifier scan runs on a copy of the expression with string literals and `//`
  comments blanked (single, double and triple quotes, backslash escapes, raw `r"..."` literals). A comment runs
  to the end of its line, so a quote inside it, as in `// don't skip`, does not hide the code after it. Bracket
  map access detection (`answers["derived"]`) still reads the original expression.
- `pkg/condition/cel_status_test.go`: literal, comment and identifier cases, and the runtime gate after a
  failure. Bare identifiers such as `checksum` are the form freshness checks pass; dotted and bracket
  `answers.derived` are the forms computed-field validation (pkg/project/config) passes.
- `website/docs/steps/index.mdx`: the gate exception names CEL expressions with or without the `!cel` tag.

## Validation

- New tests failed before the change (literal cases and the runtime gate) and pass after it. The comment cases,
  added after CodeRabbit's second review, also failed before the comment handling and pass after it.
- `go build ./...` passed.
- `go test -short` passed for pkg/condition, pkg/config, pkg/datafetcher, pkg/generator/..., pkg/project/config,
  pkg/runner/..., pkg/schema, pkg/stack/create, pkg/stack/imports, pkg/workflow/..., pkg/hooks/...
- `go test -short ./internal/exec/ -run 'Workflow|When|Condition|CustomCommand|Step'` passed.

## Follow-ups

None.
