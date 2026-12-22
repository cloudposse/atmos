# Fix: `retry` applies to every remote vendor source, not only Git

**Date:** 2026-12-14

## Summary

A source's `retry` policy (from `vendor.yaml`, `component.yaml`, or a component `source` block) only
reached the Git getter. HTTP and HTTPS, S3, Mercurial and OCI downloads ran once, so a dropped
connection, a timeout, or a `503` from an artifact host failed the vendor pull or the just-in-time
source provisioning even when a policy was configured. The downloader now applies the same policy to
every remote getter except Git (which keeps its own retry) and local file copies, retries only
transient failures, and removes partial output between attempts.

## Context

`pkg/downloader` built a fresh go-getter client per download and passed the retry policy only to
`CustomGitGetter`. The remaining getters (`http`, `https`, `s3`, `hg`, `oci`) had no retry wrapper.
OCI had its own fixed, internal retries for manifest and layer reads, but those ignored the source's
policy. Component source provisioning supplies a default of three attempts when a source has no
`retry:` block, and that default was also Git-only.

Retrying a non-Git getter safely needs two things Git did not: a classifier for errors that carry an
HTTP status in different shapes (go-getter text, AWS SDK response errors, OCI registry errors,
Mercurial output), and cleanup of partially written output. go-getter's HTTP getter reopens an
existing destination file without truncating it, so a retry after a truncated body left stale bytes
behind the new content.

This changes behavior for existing configurations, so it is gated by the
`vendor.retry_all_sources` edition behavior: projects pinned before 2026-12-14 keep Git-only retries.

## Changes

- `pkg/downloader/retry_getter.go`: `retryingGetter` wraps a go-getter `Getter` and runs `Get`,
  `GetFile` and `ClientMode` under `pkg/retry` with the source's policy (same `max_attempts`,
  backoff and `max_elapsed_time` semantics and defaults as Git: no policy, or `max_attempts: 1`, means
  a single attempt). It reports retries through the existing retry observer (or an info log), keeps
  the last download error next to a `max_elapsed_time` budget error, and marks exhausted failures so a
  nested download (HTTP `X-Terraform-Get`) does not retry the same failure again. The backoff clock is
  injectable. `applySourceRetry` wraps every scheme except `git` and `file`, and only when the
  `vendor.retry_all_sources` edition behavior is active. Every attempt gets its own copy of the
  source URL, because the Mercurial getter trims the file name from the URL it is given. Before an
  HTTP retry, the ETag and Last-Modified headers recorded from the failed attempt are cleared, so the
  download returns only the successful response's headers. The retry log names the source through
  `RedactSource`, which drops the query and fragment (signed-URL credentials) as well as the password.
- `pkg/downloader/retry_classify.go`: transient means network errors (`net.OpError`, DNS errors,
  timeouts, reset/refused/aborted connections), truncated transfers, and `408`, `429` and `5xx`
  (except `501`) statuses read from go-getter's `bad response code`, Mercurial's `HTTP Error`, AWS SDK
  response errors and OCI registry errors. Other `4xx` statuses, untrusted certificates, auth
  failures, cancellation, and cleanup failures are permanent. Text-only errors (Mercurial) fall back to
  the Git getter's transient patterns after ruling out permanent wording.
- `pkg/downloader/retry_destination.go`: snapshots the destination before the first attempt and
  restores it between attempts. A destination that did not exist is removed, and an existing empty
  directory (the staging directory vendoring and provisioning create) is emptied again. A destination
  that already holds content, a file or a directory with entries, is never deleted and a download
  into it runs once: a failed attempt can overwrite part of it, and a retry could return that content
  mixed with the new download as a success. Nothing outside the destination is touched. If the
  destination cannot be inspected, the download runs once.
- `pkg/downloader/gogetter_downloader.go`: `NewClient` applies the retry wrapper before the policy
  guard wrapper, so the policy check runs once per download.
- `errors/errors.go`: `ErrDownloadRetryCleanup`.
- `pkg/edition/journal.yaml`: `vendor.retry_all_sources` behavior entry (2026-12-14).
- Docs: `website/docs/vendor/config/sources.mdx`, `website/docs/vendor/component-manifest/source.mdx`,
  `website/docs/cli/configuration/vendor.mdx`, and the terraform, helmfile and packer `source` command
  pages describe the all-sources behavior, the transient-versus-permanent rules (`5xx` other than
  `501`), cleanup, and the edition pin; `max_attempts` is documented as including the first attempt,
  and `max_attempts: 1` as a single source attempt (an OCI pull still retries its own manifest and
  layer reads). The provisioner source pages state that a `retry` block replaces the built-in
  defaults as a whole, and the field lists describe what an unset field does (for example, an unset
  `max_attempts` means no attempt limit in a policy that sets any other field, while an empty
  `retry: {}` makes a single attempt) instead of listing defaults that do not apply.
  After review, the retry text was shortened: the vendor sources page keeps the one description of
  which failures are retried, as a short list per source kind, and the other pages give the
  defaults in a few lines and link to it.
- `pkg/retry/retry.go`: an ordinary backoff delay that would end past `max_elapsed_time` now ends
  the run with the budget error and the last failure, instead of waiting first; the same check
  already applied to a server cooldown. A delay that ends exactly at the budget is still waited
  out, because an attempt may start at that moment. With this PR, HTTP, S3, Mercurial and OCI
  downloads also use the executor, so a long backoff no longer holds a vendor pull past its budget.
- `pkg/downloader/retry_getter.go`: an empty policy (`retry: {}`, checked with the new
  `retry.IsEmpty`) wraps no getter, the same as no policy, so it is plainly a single attempt.
- `pkg/downloader/retry_classify.go`: Mercurial's text for a failed DNS lookup
  (`Name or service not known`, `nodename nor servname provided`) is retried like the typed Go DNS
  error.
- `pkg/oci/pull.go`: the error from reading a multi-platform image's platform manifest is wrapped
  with `%w`, so the registry's HTTP status stays readable and a transient `5xx` there is retried.
- `pkg/vendoring/install/component.go`: a mixin `filename` that resolves outside the private staging
  directory (for example `../context.tf`) is refused before anything is fetched
  (`ErrMixinFilenameOutsideComponent`). Such a file was never copied into the component, and a retry
  must not clean up a directory Atmos does not own. OCI mixins are not checked: an image is pulled
  whole into the staging directory and the filename only identifies the lock entry.
- `pkg/downloader/gogetter_downloader.go`: `WithRetryConfig` documents that a caller passing a retry
  policy must give `Fetch` a destination it owns exclusively, because a retry's cleanup deletes by
  path.
- Docs and the edition entry: authentication and certificate failures fail at once only for
  non-Git downloads; Git keeps its own rules (a rejected credential is retried briefly after Atmos
  brokered a fresh token, and errors that mention SSL or TLS are retried). Later corrected: the
  `404`/`403` rule and the clean-staging claim apply to non-Git downloads, Git retries each command in
  place and matches words in its whole error output (URL included), and the brokered-credential
  window is 30 seconds only for vendoring without any policy (the provisioner always passes its
  own default policy). A rejected Git credential whose output matches a transient pattern is retried
  like any other Git error; an OCI pull with rejected credentials still tries once anonymously;
  `max_attempts` applies per request, so an S3 lookup of the source's kind and the download each get
  their own attempts. `max_elapsed_time` is
  described as a limit on starting attempts and backoff waits: an attempt already running is not
  interrupted and is bounded by the fetch timeout.
- Blog post `website/blog/2026-12-14-vendor-retry-all-sources.mdx` and a vendoring roadmap milestone.

## Validation

- Tests written first and confirmed failing against a pass-through stub, then passing:
  `pkg/downloader/retry_getter_test.go` (mockgen `MockGetter` for S3, OCI, Mercurial and GCS-style
  getters: retry after transient failures, no retry on permanent errors, `max_attempts`,
  `max_elapsed_time`, cancellation during an attempt, during the backoff and before the first attempt,
  directory and file cleanup between attempts, pre-existing content kept, cleanup failure, unreadable
  destination, nested exhausted retries, `ClientMode` retries, invalid policy),
  `pkg/downloader/retry_http_test.go` (`httptest` server through the real downloader: `503`, `429` and
  `502` retried, `404`, `403` and `401` not retried, `max_attempts`, truncated body leaves no stale
  bytes, no policy runs once, edition pin before and on the transition, invalid pin, and which getters
  are wrapped), and `pkg/downloader/retry_classify_test.go` (classifier table).
- The cleanup tests were also run with cleanup disabled to confirm they fail without it.
- Review fixes, each test confirmed failing with its fix undone:
  `TestRetryingGetterLogsRetriesWithoutAnObserver` (no password, query or fragment in the retry log),
  `TestRetryingGetterStartsEveryAttemptFromTheOriginalURL`,
  `TestRetryingGetterDoesNotRetryIntoAPreexistingFile`,
  `TestRetryingGetterDoesNotRetryIntoAPopulatedDirectory`,
  `TestBackoffDoesNotWaitPastTheElapsedBudget` (with `TestBackoffEndingExactlyAtTheBudgetStillRuns`
  for the boundary), `TestProcessImageKeepsTheChildManifestStatus` (a fake registry returns `520`
  for the platform manifest), `TestInstallMixinRefusesAFilenameOutsideTheComponent` (without the
  guard the file was written next to the staging directory),
  `TestInstallMixinFromOCIKeepsItsFilenameUnchecked`, and
  `TestHTTPDownloadReportsOnlyTheSuccessfulResponseHeaders` (a failed `503` with an ETag followed by a
  successful response without one returns no ETag).
- Tests use an injected stepping clock (no sleeping), isolated `HOME`/XDG directories, cleared GitHub
  tokens, and no real cloud services.
- `go build ./...`, `gofumpt -l` (clean), `go vet` on the touched packages.
- `go test` passes for `pkg/downloader/...`, `pkg/edition/...`, `pkg/config`,
  `pkg/provisioner/source/...`, `pkg/vendoring/...`, `errors`, `cmd/vendor/...`, and
  `internal/exec -run 'Vendor|Source|Retry'`. After the `pkg/retry` change, every package that
  imports it also passes (`pkg/git/...`, `pkg/workflow/...`, `pkg/toolchain/...`, `pkg/hooks/...`,
  `pkg/oci/...`, `pkg/policy/...`, `pkg/pro/...` and the others).
- Coverage of the new downloader code is 100% for every function except the destination snapshot
  helpers (93.8% and 86.7%, the uncovered lines being filesystem error branches).
- golangci-lint was not run locally; CI is the first lint pass.

## Follow-ups

- Reconcile the `vendor.retry` documentation with the change that wires the global `vendor.retry`
  default into vendoring, which describes the policy as Git-only, once both have merged.
- Atmos does not register a GCS getter, so `gcs::` sources are not downloadable today; any getter
  registered later is wrapped by the same retry policy automatically.
