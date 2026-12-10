# macOS k3s jobs: install Colima, Lima and Docker without Homebrew

**Date:** 2026-12-10

## Symptom

The `[k3s-macos] demo-helmfile` job failed in the step `Start Docker-compatible runtime on macOS`,
before the demo started. The `[k3s] demo-helmfile` aggregate job then failed, because it reports the
result of the matrix.

```text
==> 3 homebrew/core formulae that would build from source
go
lima
docker
Failed to download resource "go--gobootstrap"
Timed out after 420s: brew install colima docker
```

## Cause

The job runs on the `macos-15-intel` runner. Homebrew no longer publishes Intel bottles for `go`,
`lima` and `docker`, so `brew install colima docker` builds them from source. The build needs a Go
bootstrap archive from `go.dev`, which the job could not download, and a source build does not fit
the 420 second budget of the step in any case.

## Fix

- `.github/actions/setup-colima/install-intel-tools.sh` downloads the upstream Intel binaries of
  Colima, Lima and the Docker CLI, and checks each one against a pinned SHA-256 digest.
- `.github/actions/setup-colima/action.yml` calls the script and puts its `bin` directory on `PATH`.
- `.github/workflows/test.yml` drops the Homebrew settings that the job no longer uses.

The same three-file change is on the pull request that first met this failure. The content is
identical on both branches, so the one that merges second merges cleanly.

## Validation

- `bash -n` and `shellcheck` pass on the script.
- The hosted macOS k3s jobs pass with this change on the other pull request. See this pull request's
  checks for the result on this branch.
- Not run on a local Intel Mac.
