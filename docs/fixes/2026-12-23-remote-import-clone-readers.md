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
    fails, the new version is used by this run only.
  - A published version is never changed or moved.
  - A short lock on `<name>.clones/lock` (`pkg/filelock`, which also works on Windows) covers taking a
    version, publishing one and cleanup. It is never held during a clone.
- `pkg/stack/imports/remote_source_leases.go` (new): a run takes a lease on each version it uses, an empty file
  `leases/<version>/<pid>-<random>`, under the lock. After a refresh, versions that are not current and have no
  lease of a running process are removed, together with the leases of exited processes. A version is never
  removed while a run uses it, however long the run takes. A lease holds no open file. Its name carries an ID
  of the host and PID namespace: a lease written in another namespace, such as a container that shares the
  host's cache, cannot be checked against the running processes. Every run refreshes the modification time of
  its leases every minute, and a lease of another namespace counts as held while it was refreshed in the last
  10 minutes, so it stays protected for the whole run too.
- `pkg/stack/imports/process_alive_unix.go`, `process_alive_windows.go` (new): check whether a lease holder is
  still running.
- `pkg/stack/imports/remote_nested.go`, `remote.go`: a run resolves each source once and keeps that version for
  the rest of the run (`sourceDirs` replaces `sessionFetched`). Cross-run reuse with a `ttl` reads the version
  that `current` names and checks its ready marker. The swap is removed.
- The `<name>.source` directory that earlier versions named from a URL with credentials is removed after a
  refresh, best effort, because it can hold the credentials. The one named from the URL without credentials
  holds none and is left in place, so an older Atmos run that still reads it is not disturbed. It can be
  removed by hand.

## Validation

- New tests in `pkg/stack/imports/remote_source_versions_test.go`.
  `TestRemoteImporter_PinnedVersionSurvivesRefreshByAnotherImporter`,
  and `TestRemoteImporter_RefreshRemovesVersionsOfFinishedRuns` failed on the previous code and pass with the
  fix. Other tests cover the pointer, leases taken before a refresh, leases of another namespace, the lock,
  failed and unpublished refreshes, `ttl` reuse and expiry, cleanup, and the legacy directories.
- Tests in `remote_credentials_test.go`, `remote_cache_test.go` and `remote_oci_test.go` use the new layout with
  the same checks.
- `go test -race ./pkg/stack/imports/... ./pkg/downloader/...`, `go build ./...` and `GOOS=windows go vet
  ./pkg/stack/imports/` passed.

## Follow-ups

- None.
