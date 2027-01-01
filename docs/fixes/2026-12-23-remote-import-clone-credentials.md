# Fix: Cached remote import clones no longer keep credentials

**Date:** 2026-12-23

## Summary

Remote stack imports from a Git subdirectory now keep only the URL without credentials in the Atmos cache. The clone
is still fetched with the token. Because the cache directory name no longer depends on the token, a token that
changes on every run (such as the `GITHUB_TOKEN` of a GitHub Actions job) now reuses a cached clone within the
import `ttl`. Before, each new token created a new cache directory.

## Context

Remote stack imports from a Git subdirectory (`git::https://github.com/org/repo.git//stacks/...`) clone the
repository into the Atmos cache (`~/.cache/atmos/stack-imports/`). When Atmos added a GitHub, GitLab or Bitbucket
token to the clone URL, that URL, with the token, was stored in the cache:

- in the clone's `.git/config` as `remote.origin.url` (and in submodule URLs);
- in the `.atmos-source-ready` marker as `source_uri`;
- in the name of the cache directory, which was a hash of the URL with the token.

## Changes

- `pkg/downloader/url_utils.go`: new `StripURLCredentials`. It removes the userinfo and the go-getter `sshkey`
  query parameter from a URL and keeps a `git::` prefix, the `//` subdirectory and the rest of the query string.
  For `ssh://`, `git+ssh://` and `ssh+git://` URLs it keeps the user name and removes only a password. Values that
  are not URLs, such as `git@github.com:org/repo`, are returned as is.
- `pkg/downloader/clone_remote.go`: new `StripCloneRemoteCredentials`. It rewrites the `url` and `pushurl` of every
  remote in a clone's `.git/config` without credentials, using the go-git config parser (no `git` process). Other
  settings are kept, and the file is written only when a value changes. Submodule URLs are rewritten too
  (`submodule.<name>.url` and the remotes of the repositories under `.git/modules/`). Only each submodule
  repository's own `config` file is read, not a branch or reflog named `config`.
- `pkg/stack/imports/remote_nested.go`: the cache directory name, the in-process dedup key and the ready marker use
  the URL without credentials. After the clone, its remote URLs are rewritten. Each fetch clones into a new temp
  directory, and the git getter sets `origin` from the URL it is given, so a cached clone is never fetched through
  its own remote and does not need the token. After a fetch, the directory that earlier versions created for the
  same URL with the current token is removed, best effort. How a fetched clone is published and kept for the runs
  that read it is described in [2026-12-23-remote-import-clone-readers.md](2026-12-23-remote-import-clone-readers.md).
- `pkg/stack/imports/remote.go`: the freshness marker of single-file downloads stores the URL without credentials.
- `errors/errors.go`: new `ErrGitRemoteCredentials`.

Cache directories that earlier versions created are not read anymore. Only the one for the current token is removed,
best effort, after a fetch (not on a `ttl` cache hit). To remove all of them, first stop every Atmos run that uses the
cache, because running commands still read files from it. Then delete `atmos/stack-imports/` under the cache root the
earlier runs used (`$ATMOS_XDG_CACHE_HOME`, `$XDG_CACHE_HOME`, or `~/.cache`), or drop the CI cache key.

`git.repositories` clones (`atmos git clone`) are not changed: Atmos does not add tokens to their URL, and `atmos git
pull` fetches through their `origin`.

## Validation

- New tests in `pkg/stack/imports/remote_credentials_test.go` failed on `main` and pass with the fix:
  `TestRemoteImporter_GitSubdir_CachedCloneHasNoCredentials`,
  `TestRemoteImporter_GitSubdir_CacheDirSameWithAndWithoutToken`,
  `TestRemoteImporter_GitSubdir_SessionDedupIgnoresToken`,
  `TestRemoteImporter_GitSubdir_RemovesCredentialKeyedCacheDir`, `TestWriteSourceMetadata_OmitsCredentials`.
  `TestRemoteImporter_GitSubdir_KeepsCacheDirWithoutCredentials` checks that other cache directories are kept.
- `TestStripURLCredentials`, `TestSplitForcedGetter` and `TestStripCloneRemoteCredentials_*` in `pkg/downloader`.
- `go test ./pkg/stack/imports/... ./pkg/downloader/... ./errors/...` passed. `go build ./...` and `go vet` passed.

## Follow-ups

- Runs reading a cached clone while another Atmos process refreshes it: handled by
  [2026-12-23-remote-import-clone-readers.md](2026-12-23-remote-import-clone-readers.md).
