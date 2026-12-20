# Fix: A slow benchmark search no longer keeps `quality:not-ready` on finished PRs

**Date:** 2026-12-20

## Summary

The quality reporter now stops its search for earlier benchmark results before its time runs out, and publishes the
report with the results it found. Before, the search used up the PR's whole time limit, nothing was published, and
the PR kept the `quality:not-ready` label from the snapshot taken while CI was still running.

## Context

When CI completes, the reporter compares the PR's benchmarks with up to ten compatible snapshots from `main`. It
reads runs from newest to oldest until it has ten, up to 1,000 runs. A snapshot is compatible only when the Go version,
the runner CPU and the other measurement settings are the same.

After `main` moved to Go 1.26.12, almost no earlier snapshot was compatible with a new PR. The search then took
longer than the three minutes that event and scheduled runs allow for each PR.

The reporter has a fallback that publishes the other gates when the benchmark report fails. It used the same expired
deadline, so its first request failed too. Scheduled runs repeated both steps every time, and spent their shared time
on the same PRs.

The fallback alone is not enough: it records a benchmark processing error, which blocks readiness. A search that
found too few snapshots is not such an error. Missing baselines do not block readiness, as `magefiles/README.md`
already states.

## Changes

- The history search stops 15 seconds before the deadline of the benchmark report. It keeps the snapshots it found,
  and the report says above its tables that the search stopped at its time limit (`magefiles/bench/bench_github.go`,
  `bench_compare.go`). A canceled run and any other failure are still errors.
- A benchmark report started by the quality reporter leaves 45 seconds of the PR's deadline for the fallback
  (`magefiles/qualitygate/quality.go`). Publishing the report counts toward the report's time too. When the benchmark
  report still runs out of time, the other gates are published with a timeout marker. The schedule retries a
  report that has this marker at any age (`quality_select.go`).
- A report that failed, or whose search stopped early, does not replace a report that another reporter published for the
  same benchmark run and attempt in the meantime (`quality_publish.go`). This works only for a report that is visible in
  the last read before the write.
- A PR stops waiting for the release data that all PRs of a run share before its own deadline, so it can still publish
  its other gates (`quality_release.go`). The load goes on for the PRs behind it. Before, a stalled load could use the
  fallback's time and the time of the run.
- A reporter that changed the label and then finds that another reporter changed the report puts back the label of that
  report (`quality_publish.go`). It does so only for a valid report of the PR revision it evaluated.
- Each reserve is at most a quarter of the remaining time (`githubapi.ReserveContext`).
- The gates, the benchmark criteria, and the three-minute and twenty-minute limits are unchanged.

A search that stops early can miss an older compatible snapshot, so the report can compare with fewer than ten, or
with none. Performance results are advisory and do not block readiness.

The reserve makes the time of an automatic benchmark report shorter. A report that spends all of it before the history
search, on the PR's own measurements, now times out, and the PR is not ready until a retry succeeds, unless another
reporter already published a successful report for the same run and attempt. That step is a few requests and one
artifact download. `quality:reportPR` gives a report the whole run budget.

GitHub has no conditional comment update, so two windows remain. Every reporter already had them, and the fallback has
them too now that it can publish after a timeout:

- A report published between the last read and the write is overwritten. When a timeout result overwrites it, the
  timeout marker makes the schedule retry the report. There is no such retry when the overwriting report is a partial
  one, or an earlier successful one that the fallback kept. The performance results are then older or less complete,
  which does not affect readiness. If the overwritten report recorded a benchmark processing error, that error is lost.
  Later refreshes of the PR keep the report that replaced it, so the PR can stay ready until another benchmark run or
  a manual `Benchmark Report` is published.
- A reporter that is interrupted after it changed the label and before it checked the comment again can leave a label
  that does not match the report. The next refresh of the PR corrects it. When nothing else triggers one, a manual
  Quality Gate run does.

## Validation

- New tests fail without the fix: a search that runs out of time keeps the snapshot it found and leaves the caller time,
  a canceled search is still an error, a benchmark report that never answers or cannot be published still lets the
  other gates publish, a stalled load of release data does not keep a PR from publishing, a newer report keeps
  its label, and neither a failed nor a partial report replaces a complete one. The test client now rejects requests
  after their deadline, as the real one does.
- `go test -tags=mage -race` passes for `magefiles/bench`, `magefiles/qualitygate` and `magefiles/internal`. All
  changed lines of code are covered.
- A read-only replay of the benchmark report for #3898 against the GitHub API, with the time a scheduled run gives
  it, finished in 2 minutes. The part of the report that fits in a PR comment lists 88 incompatible snapshots, 87 of
  them because of the Go version. The replay published nothing.

## Follow-ups

None.
