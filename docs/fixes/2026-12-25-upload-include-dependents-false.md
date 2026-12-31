# Fix: `describe affected --upload` honors `--include-dependents=false`

**Date:** 2026-12-25

## Summary

`atmos describe affected --upload --include-dependents=false` uploads only the affected components. Before, Atmos
ignored the flag and always uploaded their dependents too.

## Context

`--upload` turned dependents on after the flags were read, so an explicit `false` was overwritten without a warning.
A component that depends on another one only for ordering was therefore always uploaded with it, and users had to prune
the upload with their own scripts (issue #3957).

## Changes

- `internal/exec/describe_affected.go`: `--upload` includes dependents unless `--include-dependents=false` is passed.
  The default is unchanged. `--upload` still always includes settings, because Atmos Pro reads `settings.pro`.
- `website/docs/cli/commands/describe/describe-affected.mdx`: the default with `--upload` and how to turn dependents off.

There is no edition journal entry, because the default does not change.

## Validation

- `TestSetFlagValueInCliArgs` covers `--upload` alone and with `--include-dependents=false`, `--include-dependents=true`
  and `--include-settings=false`. The `false` case failed before the fix.
- Ran the built CLI and release 1.236.0 against a local stand-in for the Atmos Pro API, with a component that depends on
  the changed one. With `--include-dependents=false`, 1.236.0 uploads the dependent and the fixed build does not. Both
  upload it without the flag and with `--include-dependents=true`.
- `go test ./cmd/list ./cmd/terraform` and the affected, upload and dependents tests in `./cmd` and `./internal/exec`:
  passed.
- `atmos lint --changed`: no issues.
- `cd website && npm run build`: passed.

## Follow-ups

None.
