# Fix: Cached remote import clones no longer keep credentials

**Date:** 2026-12-23

## Summary

Remote stack imports from a Git subdirectory (`git::https://github.com/org/repo.git//stacks/...`) clone the
repository into the Atmos cache (`~/.cache/atmos/stack-imports/`). When Atmos added a GitHub, GitLab or Bitbucket
token to the clone URL, that URL, with the token, was stored in the cache:

- in the clone's `.git/config` as `remote.origin.url`;
- in the `.atmos-source-ready` marker as `source_uri`;
- in the name of the cache directory, which was a hash of the URL with the token.

Now the cache stores only the URL without credentials. The clone is still fetched with the token.

Because the directory name no longer depends on the token, a token that changes on every run (such as the
`GITHUB_TOKEN` of a GitHub Actions job) now reuses a cached clone within the import `ttl`. Before, each new token
created a new cache directory.

## Changes

- `pkg/downloader/url_utils.go`: new `StripURLCredentials`. It removes the userinfo from a URL and keeps a
  `git::` prefix, the `//` subdirectory and the query string. For `ssh://` URLs it keeps the user name and removes
  only a password. Values that are not URLs with userinfo, such as `git@github.com:org/repo`, are returned as is.
- `pkg/downloader/clone_remote.go`: new `StripCloneRemoteCredentials`. It rewrites the `url` and `pushurl` of every
  remote in a clone's `.git/config` without credentials, using the go-git config parser (no `git` process). Other
  settings are kept, and the file is written only when a value changes.
- `pkg/stack/imports/remote_nested.go`: the cache directory name, the in-process dedup key and the ready marker use
  the URL without credentials. After the clone, its remote URLs are rewritten. Each fetch clones into a new temp
  directory, and the git getter sets `origin` from the URL it is given, so a cached clone is never fetched through
  its own remote and does not need the token. After a fetch, the directory that earlier versions created for the
  same URL with the current token is removed.
- `pkg/stack/imports/remote.go`: the freshness marker of single-file downloads stores the URL without credentials.
- `errors/errors.go`: new `ErrGitRemoteCredentials`.

Cache directories that earlier versions created with a different token are not read anymore and are not removed.
Delete `~/.cache/atmos/stack-imports/` (or drop the CI cache key) to remove them.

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
