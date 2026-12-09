# Fix: Plugin call timeouts reported as "context canceled"

**Date:** 2026-12-09

## Summary

A plugin call that ran past its timeout could fail with `plugin API operation failed: context canceled`
instead of the plugin timeout error and its hint. It depended on timing: it happened when the plugin's gRPC
server reached the deadline before the host's own deadline timer fired. The native plugin runtime now
recognizes that case as a timeout. This also fixes the intermittent `TestRPCFailuresAndDeadlineAreSafe`
failure seen in CI (an acceptance shard on PR #3844).

## Context

- Atmos propagates each plugin call's deadline to the plugin over gRPC.
- grpc-go's server starts a timer for that deadline and, when it fires, closes the stream with
  `RST_STREAM(CANCEL)`. The client maps that frame to `codes.Canceled`.
- The plugin runs in a separate process. Under load the host's own timer can fire late, so the server's
  reset reaches the host first, while the host's call context has not yet reported `DeadlineExceeded`.
- `deadlineExceeded` in `pkg/plugin/runtime/native/lifecycle.go` already treated a `DeadlineExceeded`
  status as a timeout for that reason, but not the `Canceled` status from the stream reset. The error then
  fell through to the component adapter's generic `codes.Canceled` mapping.
- The test fixture's 50ms timeout made the race visible in CI: `TestRPCFailuresAndDeadlineAreSafe`
  expected `ErrPluginTimeout` and received `ErrPluginAPI` joined with `context.Canceled`.

## Changes

- `pkg/plugin/runtime/native/lifecycle.go`: `deadlineExceeded` also counts a `Canceled` status as a timeout
  when the call had a deadline, the deadline has passed, and the caller has not cancelled the call. A
  cancellation before the deadline, a caller cancellation, and calls without a deadline are unchanged.
  The context's `Err()` is read once, so the host's timer firing between two reads cannot turn a
  timeout into a cancellation (CodeRabbit review).
- `pkg/plugin/runtime/native/deadline_race_test.go` (new): table test of the classification, including the
  negative cases and the timer firing during classification. The call context is a mockgen-generated
  `context.Context` mock (`mock_context_test.go`).

## Validation

- `TestDeadlineExceededRecognizesTheServerDeadlineReset` failed before the change (only the
  stream-reset case) and passes after it. Its "host deadline fires during classification" case fails
  against the earlier double `Err()` read and passes with the single read.
- `go test ./pkg/plugin/...` passed, including `TestRPCFailuresAndDeadlineAreSafe`; after the review
  fix, `go test -race ./pkg/plugin/runtime/native/` passed.
- The original race could not be reproduced locally (240 stressed runs passed before the fix), so the
  regression test reproduces the exact state instead: a passed deadline, a nil context error and the
  stream-reset status.
- `golangci-lint` was not run locally; CI is the first lint pass.

## Follow-ups

None.
