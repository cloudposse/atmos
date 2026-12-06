# Fix: Flaky plugin builds and timing checks in CI tests

**Date:** 2026-12-06

## Summary

Several tests on `main` failed again and again in CI for reasons unrelated to the changes under test.
A failed test made the whole Tests workflow fail, also in the merge queue. This fix removes three
causes. It changes only test code and a new test helper package. Atmos itself does not change.

1. Plugin builds failed when a download from the Go module proxy was interrupted.
2. A streaming test required a strictly earlier timestamp, and on Windows two readings of the clock
   can be equal.
3. A plugin call-timeout test waited for the plugin to start its command, but the 500ms budget could
   end before the command started.

## Context

A scan of the failed Tests runs from 2026-11-29 to 2026-12-06 found these failures on several
unrelated branches and in merge queue runs:

- `TestTerragruntUnitsAreOrdinaryAtmosProInstances` (tests, macOS and Windows) and
  `TestNativeSecretStoreProviderAndEnvironmentIdentity` (`pkg/plugin/bootstrap`, macOS) failed with
  `the Terragrunt plugin must compile` or a build error such as
  `read "https://proxy.golang.org/golang.org/x/sys/@v/v0.49.0.zip": stream error: stream ID 19; INTERNAL_ERROR`.
  `plugins/terragrunt` and `plugins/auth-secrets` are separate Go modules. `plugins/terragrunt` also
  requires Go 1.27.3, so every acceptance job downloads that toolchain and the plugin's dependencies,
  which the root module's cache does not hold. One interrupted download failed the test.
- `TestTerragruntLogsReachTheTerminalWhileAUnitIsStillEvaluating` (Windows) failed with
  `line at 2026-12-03 22:25:15.2534688 ... release at 2026-12-03 22:25:15.2534688 ...`. The log line
  was read before the release time, but both clock readings were equal, and the test used `Before`.
- `TestCancelledInvocationTellsUserPluginLogsMayBeOmitted/call_timeout` (Windows) failed with
  `Condition never satisfied: the plugin must start its long-running command`. The call budget was
  500ms, and the test waited until the plugin recorded the process of its command. On a slow runner
  the budget ended first, the process was never recorded, and the wait failed after 20 seconds.

Two other failures in the same scan need no change here. The `cmd/auth` `--identity=false` leak is
fixed by #3831. The data race in `TestStoreCommand_ReportsWrites` (reported during
`TestTestHookPreservesGenericWith`) was already fixed on `main` by `ed5e1b03bf`.

## Changes

- `pkg/plugin/testkit/gobuild` (new): `Build` runs `go build` in a directory and retries up to three
  times, with a wait of 2s and then 4s, when the output shows an interrupted download from the module
  proxy, the checksum database, or the toolchain download. Compile errors, a missing module version
  (`404 Not Found`), and other failures are not retried. `IsTransientDownloadFailure` makes the
  decision. Options set the environment, the number of attempts, and the first wait.
- `tests/terragrunt_pro_test.go` and `pkg/plugin/bootstrap/secrets_integration_test.go` build the
  Terragrunt and auth-secrets plugins with `gobuild.Build`.
- `tests/terragrunt_streaming_test.go`: the three time comparisons accept equal times ("not after"
  and "not before"). The test still checks that the log line appears while the command is held.
- `pkg/plugin/runtime/native`: the new helper `invokeHanging` starts the hanging call without waiting
  for it. The `call timeout` subtest uses it, and a new `call timeout before the command starts`
  subtest uses a 1ms budget to check that a timeout during start-up still returns
  `ErrPluginTimeout` and shows the omitted-logs notice.

## Validation

- `go test -cover ./pkg/plugin/testkit/gobuild/`: 100% statement coverage. The tests use a fake
  runner to check retries, doubling waits, no retry for compile errors, the attempt limit, a
  cancelled wait, and the classification of failures captured from CI. One test compiles a real
  module.
- `TestCancelledInvocationTellsUserPluginLogsMayBeOmitted`: 10 runs, and 3 runs with `-race`, passed.
  A temporary test that used the old wait with a 1ms budget failed, which confirms the cause.
- `TestNativeSecretStoreProviderAndEnvironmentIdentity`, `TestTerragruntUnitsAreOrdinaryAtmosProInstances`,
  and `TestTerragruntLogsReachTheTerminalWhileAUnitIsStillEvaluating` passed locally on macOS. The
  network and Windows clock conditions cannot be reproduced locally, so the retry and the equal-time
  comparisons are checked by the unit tests and by reading the CI logs.

## Follow-ups

- The CI cache does not hold the plugin modules or the Go 1.27.3 toolchain, so every acceptance job
  still downloads them. Caching them in the setup-go cache warmup would remove most of the network
  use. This fix only makes the tests tolerate interrupted downloads.
