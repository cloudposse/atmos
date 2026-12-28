# Fix: A refresh of a cached remote import clone no longer removes files another run is reading

**Date:** 2026-12-23

## Summary

Remote stack imports from a Git subdirectory or an `oci://` artifact share one cached copy of the source. When one
Atmos process refreshed that copy, it removed the directory and moved the new clone into its place, even while
another Atmos process was still reading files from it. Each refresh now writes a new version directory and leaves
the versions other runs use in place.

## Context

The cache kept one directory per source, `<cache>/<name>.source`. Imports with `nested_imports: remote` return
paths inside that directory, and Atmos reads them later in the same run. A refresh by another process (a run with
no `ttl`, or one whose `ttl` expired) ran `RemoveAll` and `Rename` on it, so the first run could fail to read a file
or read a newer revision than the rest of its imports. The file lock taken for the swap only kept two refreshes
apart (and is a no-op on Windows); it did not cover readers.

## Changes

- `pkg/stack/imports/remote_source_versions.go` (new): each source has a directory `<cache>/<name>.clones/` with
  one directory per refresh (`v-<unixnano>-<random>`) and a pointer file `current` that names the newest
  published version.
  - A refresh clones into a new version directory, removes credentials from the clone, writes the ready marker,
    and only then publishes it: the pointer is written to a temp file and renamed over `current`. If the rename
    fails, the new version is used by this run only. A version that was removed before it could be published is
    not published, so `current` never names a missing directory; the run fails and asks to be run again.
  - A published version is never changed or moved.
  - A short lock on `<name>.clones/lock` (`pkg/filelock`, which also works on Windows) covers taking a
    version, publishing one and cleanup. It is never held during a clone.
- `pkg/stack/imports/remote_source_leases.go` (new): a run takes a lease on each version it uses, an empty file
  `leases/<version>/lease-<random>`, under the lock. After a refresh, versions that are not current and have no
  held lease are removed, together with the leases that are not held. A lease counts as held while either is true:
  - The run holds the OS file lock on the lease file. The OS keeps it until the process ends, so a run that was
    suspended for hours still finds its version when it resumes.
  - The run refreshed the modification time of the lease file in the last 10 minutes, which it does every minute.
    This covers a cache shared with a container or another host where file locks are not shared.
- A version that is replaced gets one more lease that nobody refreshes. It keeps the version for 10 minutes, so a run
  on another host that just read `current` has time to take its own lease.
- `pkg/stack/imports/remote_nested.go`, `remote.go`: a run resolves each source once and keeps that version for
  the rest of the run (`sourceDirs` replaces `sessionFetched`). Cross-run reuse with a `ttl` reads the version
  that `current` names and checks its ready marker. The swap is removed.
- `RemoteImporter.ClearCache` removes source versions under each source's lock and keeps the ones other runs still
  use or that were replaced in the last 10 minutes. It returns an error when something could not be removed, or when an
  unfinished clone is left whose run seems to have ended. `FileCache.Clear` has a new option, `WithSkipDirs`, to leave those directories out of its walk.
- `pkg/ci/cache/archive.go`: the CI cache leaves out the lock and lease files of running processes, which mean nothing
  in an archive and cannot be read on Windows while they are locked. Their names are in the new package
  `pkg/stack/imports/cachepaths`.
- `pkg/downloader/url_utils.go`: removing the `sshkey` parameter keeps the order of the other query parameters, so a
  URL with and without `sshkey` uses the same cached clone.
- `pkg/downloader/clone_remote.go`: a clone whose `.git` directory cannot be inspected is reported as an error and is
  not cached. A directory without `.git` is still accepted.
- The `<name>.source` directory that earlier versions named from a URL with credentials is removed after a
  refresh, best effort, because it can hold the credentials. The one named from the URL without credentials
  holds none and is left in place, so an older Atmos run that still reads it is not disturbed. It can be
  removed by hand.

## Validation

- New tests in `pkg/stack/imports/remote_source_versions_test.go`.
  `TestRemoteImporter_PinnedVersionSurvivesRefreshByAnotherImporter`,
  and `TestRemoteImporter_RefreshRemovesVersionsOfFinishedRuns` failed on the previous code and pass with the
  fix. Other tests cover the pointer, leases taken before a refresh, lease refresh and expiry, the lock,
  failed and unpublished refreshes, `ttl` reuse and expiry, cleanup, and the legacy directories.
- Tests in `remote_credentials_test.go`, `remote_cache_test.go` and `remote_oci_test.go` use the new layout with
  the same checks.
- New tests in `pkg/stack/imports/remote_source_leases_test.go`: `TestRemoteImporter_VersionOfSuspendedRunIsKept`
  uses a second process that holds a version past the lease lifetime, and
  `TestRemoteImporter_ClearCacheKeepsVersionsOtherRunsUse` clears the cache while another run uses it. Both failed
  before leases held a file lock and `ClearCache` followed them.
- `go test -race ./pkg/stack/imports/... ./pkg/downloader/...`, `go build ./...` and `GOOS=windows go vet
  ./pkg/stack/imports/` passed.

## Follow-ups

- When a cache is shared between hosts that do not share file locks, a run suspended for more than 10 minutes can
  still lose its version, and a run that starts while another host clears the cache may have to be run again.
