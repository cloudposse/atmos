# Fix: `cmd/auth` tests leaked `--identity=false` into later tests

**Date:** 2026-12-06

## Summary

Some runs of the `cmd/auth` tests failed in CI with errors such as
`authentication is disabled, but this command requires an identity` and
`the identity "false" disables Atmos authentication`. Eight tests failed together, for example
`TestExecuteAuthEnvCommand_WithMockAuth` and `TestExecuteAuthLoginCommand_WithMockAuth`. The cause
was the test helper `resetAuthCmdFlags`. It did not restore the persistent `--identity` flag when a
test set that flag in the first `ParseFlags` call on a subcommand. The helper now also restores
inherited flags. This change affects only test code. Atmos itself does not change.

## Context

`--identity` is a persistent flag of the `auth` command. All `auth` subcommands share the same
flag object. Cobra copies inherited flags into a subcommand's `Flags()` only when that subcommand
first parses its flags.

`resetAuthCmdFlags` took its snapshot from `cmd.Flags()` before the test called `ParseFlags`. On the
first parse of a subcommand, the snapshot therefore did not contain `--identity`, and the cleanup did
not restore it.

`TestExecuteAuthExecCommand_IdentityFalseRunsWithoutAuth` has two subtests in a Go map:
`--identity=false` and `ATMOS_IDENTITY=false`. Map iteration order is random. When the
`--identity=false` subtest ran first, it was the first parse of `atmos auth exec`, and the flag kept
the value `false` after the test. Every later test on an `auth` subcommand that did not set
`--identity` itself then read the identity `false`. Because the map order is random, a fixed
`-shuffle` seed did not reproduce the failure reliably. With the two affected tests only, about 1 run
in 15 failed.

The failure first appeared in the race shard of PR #3772. That PR does not change `cmd/auth`. The
helper problem came from the `--identity=false` tests that #3746 added.

## Changes

- `cmd/auth/helpers_test.go`: `resetAuthCmdFlags` takes its snapshot from `cmd.InheritedFlags()` and
  `cmd.Flags()`, and keys the snapshot by flag pointer. `InheritedFlags()` merges the parent's
  persistent flags before the first parse, so the cleanup restores `--identity` and other inherited
  flags to the values they had before the test. A new helper, `visitLocalAndInheritedFlags`, visits
  each flag once. Slice flags, such as the root command's `--config`, are restored with
  `pflag.SliceValue.Replace` from a copy of their values. `Set` parses CSV and appends, so restoring
  the printed value `[]` with `Set` would leave the list as `["[]"]`.
- `cmd/auth/helpers_reset_flags_test.go`: new regression tests that use a fresh parent command with
  a persistent `--identity` flag and two subcommands:
  - The first parse sets the inherited flag. After the test, the parent flag, the parsing command,
    and a sibling command do not have the value.
  - A later parse changes a local flag and an inherited flag. The cleanup restores both to their
    values from before the test, not to their defaults.
  - A test that does not parse flags leaves the flags unset.
  - An inherited string-slice flag stays empty when it is not parsed, loses the parsed values after
    the test, keeps a value set before the test, and a sibling command then sees only its own value.

## Validation

- Before the fix, the new test `TestResetAuthCmdFlags_RestoresInheritedFlagOnFirstParse` failed. The
  parent flag, the parsing command, and the sibling command all had the value `false`. After the fix,
  it passes.
- Reproduction with the two affected tests, using the same test order each time
  (`-test.shuffle=7 -test.run 'TestExecuteAuthExecCommand_IdentityFalseRunsWithoutAuth|TestExecuteAuthEnvCommand_WithMockAuth$'`):
  2 failures in 30 runs before the fix and 0 failures in 60 runs after it.
- `go test -race -count=1 -parallel=4 -shuffle=on ./cmd/auth/...` passed in three runs.
- The CI seed alone (`-shuffle=1796567926213551642`) passed before the fix on macOS and in a Linux
  container. This agrees with the map-order cause.

## Follow-ups

None.
