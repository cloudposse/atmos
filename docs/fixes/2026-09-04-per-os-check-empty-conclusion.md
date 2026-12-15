# Fix: per-OS acceptance check failed on a shard whose conclusion the API had not written yet

**Date:** 2026-09-04

## Summary

`Acceptance Tests (macos)` (the per-OS aggregate in `test.yml`) failed on PR #3049's run
33907449514 with:

```text
the following 'macos' shard jobs did not succeed:
Acceptance Tests (macos, shard 9/10)
```

The conclusion column is empty. Every macOS shard had succeeded; shard 9 had completed at
19:13:13, seven minutes before the aggregate ran at 19:20:28, yet the jobs API returned it with
`conclusion: null`. The check compared that empty string against `success` and failed the run.

## Fix

The original fix moved the aggregate into Go and polled the jobs API until every shard had a
conclusion. The aggregate now uses the `check-shards` mode of the JavaScript `ci-pipeline`
action. It polls the latest jobs for the current attempt, allowing completed shards with
missing conclusions and temporarily missing jobs to settle. It checks the full set of shard
names and requires every shard to succeed.

## Validation

- `actionlint .github/workflows/test.yml`, pre-commit hooks clean.
- The PR's own `Tests` run exercises all three per-OS aggregates.
