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
  to the end of its line (LF only, as in the CEL grammar), so a quote inside it, as in `// don't skip`, does not
  hide the code after it. A backtick-escaped field name such as ``env.`a//b` `` is not a comment; it reads as a
  name only when it is a plain identifier (``answers.`derived` ``), and is blanked otherwise so ``answers.`a-b` ``
  never matches field `a_b`. Bracket map access detection (`answers["derived"]`) ignores matches inside literals
  and comments, so `env['MODE'] == 'answers["b"]'` is not a reference to `b`.
  An absolute reference such as `.status` reads as `status`; blanking the literal in
  `.status == env['status']` no longer hides it. A dot after `)`, `]`, `}` or a word (`env .status`) is a field selection, not a
  root; after the keyword `in` it is still a root.
- `pkg/workflow/auth_preflight.go` (new `StepsNeedAuth`, called from `internal/exec/workflow_utils.go`): the
  workflow auth preflight evaluated each `when:` at startup, when the status is always success, so a failure
  handler with an `identity` never got an auth manager and failed when it ran. This gap predates the change. The
  preflight still evaluates every condition at startup (condition errors stop the run before any work), and now
  returns `AuthNeeded` for an identity on a success-path step, or `AuthNeededAfterFailure` when only steps that
  can run after a failure need one. In the second case an auth manager that can't be created is logged as a
  warning instead of stopping a run that never uses it. Identities on nested children of `parallel` and matrix
  steps now count too, as `AuthNeededByNestedStep`: a manager that can't be created is also a warning there,
  since the child fails inside its group (which may be best-effort). In those two cases the manager only
  prepares the steps' own credentials: component lookups get no manager, as before the change, so a lookup
  never uses an auth context another step authenticated. Every top-level condition is checked, and the strongest need wins. Freshness facts are
  treated as unknown through CEL partial evaluation (`Condition.MayHoldWithUnknownsE` in
  `pkg/condition/partial.go`, `freshness.MayRunBeforeFacts`), so `status == "failure" && checksum.changed` is a
  failure-only condition while `status == "failure" || checksum.changed` can run on the success path. The
  workflow step loop makes the same check before rendering a step's freshness declarations, so a step that
  can't run is skipped before it prepares its identity's environment (the preflight may not have created the
  auth manager for it). An error from this check does not stop the step: it renders first, so a step that
  fails on its environment is still a recorded step failure (with the condition error reported alongside it),
  and otherwise the full evaluation reports the same error with earlier step failures kept. An error that only some fact values reach stays a
  possible error through enclosing `all`/`any`/`not`, so it never becomes a known false that skips a step
  the full evaluation would fail on. Inside one CEL expression, where CEL itself turns `error && unknown` into
  unknown, the expression is evaluated for every combination of the unknown boolean facts to find such an
  error. An expression that references `sources` or `artifacts` (in any branch) can't be probed that way, so
  it is treated as a possible error.
- `pkg/condition/cel_status_test.go`: literal, comment and identifier cases, and the runtime gate after a
  failure. Bare identifiers such as `checksum` are the form freshness checks pass; dotted and bracket
  `answers.derived` are the forms computed-field validation (pkg/project/config) passes.
- `pkg/workflow/auth_preflight_test.go`: failure handlers with an identity (CEL `status`, the `failure`
  predicate, and a quoted word next to `status`), nested child identities, skipped steps, the command-line
  identity, and condition errors at startup.
- `pkg/condition/partial_test.go`: three-valued results for CEL, `all`, `any` and `not` with unknown freshness
  facts, error reporting, and the unset condition.
- `internal/exec/workflow_identity_test.go`: a failure handler with an identity runs after a failed step (fails
  on main), a broken auth configuration does not stop a successful run that only has such a handler, and still
  stops a run whose success-path step needs an identity.
- `website/docs/steps/index.mdx`: the gate exception names CEL expressions with or without the `!cel` tag.

## Validation

- New tests failed before the change (literal cases and the runtime gate) and pass after it. The comment cases,
  added after CodeRabbit's second review, also failed before the comment handling and pass after it, as do the
  LF-only and escaped field name cases from the third review, and the absolute `.status` cases. The preflight failure-handler cases fail without
  the lifecycle status check and pass with it.
- `go build ./...` passed.
- `go test -short` passed for pkg/condition, pkg/config, pkg/datafetcher, pkg/generator/..., pkg/project/config,
  pkg/runner/..., pkg/schema, pkg/stack/create, pkg/stack/imports, pkg/workflow/..., pkg/hooks/...
- `go test -short ./internal/exec/ -run 'Workflow|When|Condition|CustomCommand|Step'` passed.

## Follow-ups

None.
