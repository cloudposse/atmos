# Quickstart: Verify the Feature

## Slice 1 (describe affected v2)

1. Run the unit tests: `go test ./pkg/pro/... ./internal/exec/... -run DescribeAffected`.
2. Run the Pact test for `describe affected` v2: `go test ./pkg/pro -run TestPact_UploadExecMetadata_DescribeAffected`.
3. Expect `head_sha` and `base_sha` in the recorded body.

## Slices 2–5 (classified entries)

1. Start the recording stub in a test: `proexectest.NewStub(t)` (added in slice 2).
2. Run each type with its fake command and assert the recorded entry: operation, exit code, state.
3. Run `go test ./pkg/proexec/... ./pkg/component/... -run Operations`.

## Slices 7–8 (emulated)

1. Run `go test ./internal/exec/emulated/...`. The tests use fake stores, not real registries.
2. Check that a dispatched destroy (`ATMOS_PRO_RUN_ID` set) with `policy.destroy: false` does not run.

## Slice 10 (configuration)

1. Run `atmos validate stacks` on `tests/fixtures/scenarios/pro-operations` (added in slice 10).
2. Expect a pass for the dev, prod and preview examples and a failure for the two-apply-source example.

## Whole feature

1. `go build ./... && atmos test`.
2. `atmos lint --changed`.
3. `cd website && npm run build`.
