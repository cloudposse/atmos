# Fix: `atmos pro commit` never turns a skipped rename into a deletion, and handles subdirectories, type changes and symlinks

**Date:** 2026-12-04

## Summary

`atmos pro commit` could send a commit that deleted a file without adding its replacement. When the new path of a
staged rename was skipped (over 2 MiB, or not allowed by the path rules, such as a move into `.github/`), the deletion
of the old path was still sent, and the file disappeared from the branch with only a `Skipping ...` warning. The
command now detects staged renames. When a rename's new path is skipped, it keeps the old file and warns that the
rename was not committed. The same change fixes the related problems listed on the issue:
- the command failed when run from a subdirectory;
- type changes (`T`) were silently left out;
- staged symlinks were followed and uploaded as copies of their targets, including targets outside the repository;
- a rename counted as two changes toward the limit of 200.

[Issue #3801](https://github.com/cloudposse/atmos/issues/3801)

## Context

`buildChanges` (`pkg/pro/commit.go`) filtered additions and deletions independently: `collectFileContents` skips
additions over 2 MiB, and `filterPaths` skips paths that fail `validatePath` (absolute, `..`, `.github/`).
Deletions were never paired with their additions. Since #3764 reports staged renames as a deletion plus an addition
(`--no-renames`), an ordinary `git mv` hit this; an explicit `git rm` plus `git add` always could.

The other problems:
- `git diff --name-only` reports paths relative to the repository root, but `collectFileContents` opened them
  relative to the current directory. Running from a subdirectory therefore failed with `failed to stat file`.
- `detectChanges` asked only for `A`, `M` and `D`, so a type change (`T`, for example a symlink replaced by a regular
  file) was never committed.
- `collectFileContents` used `os.Stat`, which follows symlinks. A staged symlink was uploaded as a regular file with
  its target's contents. That replaced the link with a copy, and a link pointing outside the repository uploaded that
  file. The commit API only accepts a path and contents, so it cannot write a symlink at all.
- `validateChangeCount` added additions and deletions, so a rename counted twice.

## Changes

- New `pkg/pro/commit_renames.go`:
  - `detectStagedRenames` runs `git diff --cached --name-status --no-relative -M1% -z --diff-filter=R`, and
    `parseRenames` maps each new path to its old path. This also pairs an explicit delete plus add of the same
    content, which the index records like `git mv`. The 1% similarity threshold, instead of git's default 50%, also
    pairs a file that was moved and heavily edited, which would otherwise look like an unrelated deletion. A mistaken
    pairing only keeps a file (with a warning) when its supposed new path is skipped, so nothing is lost. A file with
    no content left in common with its new version can't be paired; that is effectively a deletion plus a new file.
  - `keepSkippedRenameSources` drops the deletion of the old path for every rename whose new path was staged but not
    committed, and warns `Not committing the rename of OLD to NEW: NEW is skipped, so OLD is kept`. Unrelated skipped
    additions and unrelated deletions are unchanged.
  - `countRenamePairs` counts renames reported as a deletion plus an addition.
- `pkg/pro/commit.go`:
  - `buildChanges` detects renames before validating the change count, and applies `keepSkippedRenameSources` after
    collecting file contents. It reads files from the repository root (`git rev-parse --show-toplevel`, via the new
    `gitRepoRoot`, which trims only the line terminator so a directory name ending in whitespace is kept).
  - `gitDiffCachedNames` passes `--no-relative`, so `diff.relative=true` cannot make paths relative to the current
    directory (which would read the wrong file or miss changes outside it).
  - `validateChangeCount` counts a rename once.
  - `detectChanges` includes type changes (`--diff-filter=AMT`).
  - `collectFileContents` takes the repository root, joins each repository-relative path to it, and uses `os.Lstat`.
    It skips anything that is not a regular file (symlink, directory, submodule) with a warning. The API still receives
    the repository-relative paths.
- `website/docs/cli/commands/pro/pro-commit.mdx`: a "Skipped Files" note lists what is skipped. It says that a skipped
  rename keeps the original file and that the command works from any directory in the repository. It also says a
  rename counts once toward the limit of 200.

## Validation

- `pkg/pro/commit_renames_test.go`:
  - `TestBuildChanges_SkippedRenameKeepsOldFile` covers `git mv` of a file over 2 MiB, `git mv` into `.github/`, an
    explicit delete plus add of a large file, and a move into `.github/` with a space in the path. All four produced a
    deletion-only commit before the change. Now no commit is produced.
  - `TestBuildChanges_SkippedRenameKeepsOtherChanges`: other staged changes, including an unrelated deletion, are
    still committed.
  - `TestBuildChanges_SkippedMoveWithEditsKeepsOldFile`: a move into `.github/` with about a third of the lines kept
    (below git's default rename similarity) keeps the old file. It failed with the default threshold.
  - `TestBuildChanges_CommittableRenameSendsBothSides` and `TestBuildChanges_UnrelatedSkippedAdditionKeepsDeletion`
    are the negative cases.
  - `TestParseRenames` and `TestDetectStagedRenames_GitError`.
- `pkg/pro/commit_subdir_test.go`:
  - `TestBuildChanges_FromSubdirectory` and `TestBuildChanges_FromSubdirectory_SizeLimit` failed with `failed to stat
    file` before the change.
  - `TestBuildChanges_FromSubdirectoryWithDiffRelative`: with `diff.relative=true`, from a subdirectory, both the
    subdirectory file and the root file are read correctly. It failed without `--no-relative`.
  - `TestGitRepoRoot`, including a repository directory whose name ends with a space (skipped on Windows, which
    does not allow such names).
- `pkg/pro/commit_types_test.go`:
  - The rename count, as a unit test and against a real staged rename.
  - `TestBuildChanges_TypeChangeToRegularFile`, which was not committed before the change.
  - `TestBuildChanges_SymlinksAreNotUploaded`, where a symlink to a file outside the repository was uploaded before
    the change.
  - Directories are skipped instead of failing the read.
- I temporarily reverted each of the `T` filter, `Lstat`, the rename threshold and `--no-relative`. The
  corresponding tests (type change, outside symlink, move with edits, `diff.relative`) failed each time, and I then
  restored the changes.
- Existing `TestCollectFileContents` and `TestValidateChangeCount` cases were updated for the new signatures. They now
  pass repository-relative paths, which is what `git diff` produces.
- `go test ./pkg/pro/...` passes. Every function in `commit_renames.go` has 100% statement coverage.
  `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds.

## Follow-ups

None. All the items listed on #3801 are fixed here. A rename still sends two entries (a deletion and an addition) in
the API request, so a commit near the limit of 200 changed files can carry more than 200 entries. The Atmos Pro API
reports its own error if it enforces a lower limit, and no files are lost in that case.
