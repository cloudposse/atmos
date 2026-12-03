# Fix: `--flatten` and `--uppercase` fail on colliding output names instead of dropping a value

**Date:** 2026-12-03

## Summary

`atmos terraform output` and `atmos aws cloudformation output` could silently lose a value when `--flatten` or
`--uppercase` mapped two outputs to the same name: `port` and `PORT` both became `PORT`, and `db = { host = ... }` and
`db_host` both became `db_host`. Both values were written into one map, so which one survived depended on Go map
iteration order and could change between runs. Both commands now fail with an error that names both outputs (for
example `"db.host" and "db_host" both become "db_host"`) before the colliding outputs are written, so a partial env
file, `--output-file` or `$GITHUB_OUTPUT` is never produced for a component. A bulk
`atmos aws cloudformation output` run (`--all`, `--affected`, `--tags`, `--labels`) in a format that prints each
component separately still prints the components before the failing one, as it does for any other per-component error.
Bulk `json` and `yaml` runs, which ignored `--flatten` and `--uppercase` before, now apply them to each component's
outputs and fail the same way, printing nothing.
[Issue #3812](https://github.com/cloudposse/atmos/issues/3812)

## Context

`FormatOutputsWithOptions` in `pkg/output/format.go` flattened with `FlattenMap` and then uppercased with
`transformKeys`. Both wrote every key into a fresh map without checking whether it was already present.
`atmos aws cloudformation output --format=json` had its own copy of the same uppercase loop in `formatOutputsJSON`.
A bulk `atmos aws cloudformation output` run with `json` or `yaml` collected each component's raw outputs in
`bulkOutputCollector.record` and never applied `--flatten` or `--uppercase` at all, so both flags were silently
ignored there (found while reviewing this fix).

A test against `main` that formatted `{port: 80, PORT: 443}` with `--uppercase` and
`{db: {host: "nested"}, db_host: "top"}` with `--flatten` 50 times each saw both `PORT=80` and `PORT=443`, and both
`db_host=nested` and `db_host=top`. The output was not only lossy but nondeterministic.

The reporter suggested either an error naming both outputs or a warning with a deterministic winner. This change
uses the error: a successful command that drops a value is easy to miss, especially when the result is appended to
`$GITHUB_OUTPUT` or sourced into a shell, and either output can be renamed to resolve it.

## Changes

- New `pkg/output/transform.go`, which now holds the key transformations (moved out of `pkg/output/format.go`, which
  was at 594 lines):
  - `TransformOutputKeys(outputs, opts)` applies `--flatten` and then `--uppercase` and returns the new
    `ErrOutputKeyCollision` (in `errors/errors.go`) when two outputs map to the same name. The error names both
    outputs by their original path (`db.host`, `hosts[0]`, `DB_HOST`), even when the collision only appears after
    flattening and uppercasing together, and carries an explanation and hints (rename one output, or run without the
    flag).
  - Flattening and uppercasing visit keys in sorted order, so the reported pair is the same on every run.
  - `FlattenMap` keeps its signature (it is also exported from `pkg/terraform/output`) and uses the same flattener.
    On a collision it keeps the first value in sorted key order instead of an arbitrary one.
- `FormatOutputsWithOptions` calls `TransformOutputKeys` and returns the error before formatting, for every format.
- `pkg/component/aws/cloudformation/output.go`: `formatOutputsJSON` uses `TransformOutputKeys` instead of its own
  uppercase loop. `renderOutputsSummary` returns a collision error as-is instead of wrapping it as an invalid flag,
  matching the JSON path.
- `pkg/component/aws/cloudformation/executor_bulk.go`: `bulkOutputCollector.record` applies `TransformOutputKeys` to
  each component's outputs before filing them under stack and component, so bulk `json` and `yaml` honor `--flatten`
  and `--uppercase` (stack and component names are structure and are not transformed). A collision fails the run
  before `flush`, so nothing is printed.
- Docs: `terraform-output.mdx` describes the collision error under `--uppercase` and `--flatten`, and
  `aws/cloudformation/output.mdx` does the same for its `--flatten` and `--uppercase` flags, including that a bulk run
  in a per-component format has already printed the components before the failing one, and that bulk `json` and
  `yaml` apply both flags to each component's outputs and print nothing on a collision.

Outputs whose transformed names are all distinct are formatted exactly as before. The single-output path
(`atmos terraform output <component> <output>`) transforms one name only and cannot collide.

## Validation

- New `pkg/output/transform_test.go`:
  - `TestTransformOutputKeys_Collisions`: uppercase (`port`/`PORT`, mixed-case variants), flatten (nested map key,
    list index, two nested paths), flatten followed by uppercase, and a custom separator. Each case checks
    `ErrOutputKeyCollision`, the exact message naming both outputs, and a nil result, 20 times to confirm the
    reported pair does not depend on map order.
  - `TestTransformOutputKeys_NoCollision`: distinct names with no transform, flatten, and flatten plus uppercase
    (exact result maps), and a custom separator that avoids a default-separator collision.
  - `TestTransformOutputKeys_DoesNotMutateInput`: result-to-input and input-to-result isolation.
  - `TestTransformOutputKeys_ErrorHasHintsAndContext`: the formatted error includes the explanation and both hints.
  - `TestFormatOutputsWithOptions_KeyCollisionFailsForEveryFormat`: every format returns the error and no output.
  - `TestFlattenMap_CollisionKeepsFirstInSortedOrder`: `FlattenMap` keeps a deterministic value, with and without a
    prefix.
- New `pkg/component/aws/cloudformation/output_key_collision_test.go`: `VpcId` and `VPCId` with `--uppercase` fail for
  `json` (its own encoder), `env` and `yaml`, print nothing, and are not reported as an invalid flag. Distinct keys
  still render.
- In the same CloudFormation test file, `TestBulkOutput_StructuredFormatsApplyUppercase` (bulk `json`/`yaml`
  documents contain the uppercased output keys under unchanged stack and component names) and
  `TestBulkOutput_StructuredFormatsFailOnCollision` (a colliding component fails, prints nothing and is not recorded).
  Both fail with the previous `record`, which filed the raw outputs.
- New `cmd/terraform/output_key_collision_test.go`: `atmos terraform output --format=env --output-file` with a
  `--uppercase` or `--flatten` collision returns the error and does not create the file; distinct names still write
  it. The github format leaves an existing `$GITHUB_OUTPUT` file unchanged.
- Existing tests that called the removed internal helpers (`transformKeys`, `flattenValue`, `flattenSlice`) now go
  through `TransformOutputKeys` and `FlattenMap` with the same assertions.
- `go test ./pkg/output/... ./pkg/terraform/... ./pkg/component/aws/cloudformation/... ./cmd/terraform/... ./errors/...`
  passes. Every function in `pkg/output/transform.go` and `formatOutputsJSON` has 100% statement coverage, and the
  new branches in `renderOutputsSummary` and `bulkOutputCollector.record` are covered.
- No CLI acceptance test or golden snapshot uses `--flatten` or `--uppercase`.
- `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds.

## Follow-ups

None.
