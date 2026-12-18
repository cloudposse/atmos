# Fix: `atmos pro commit` never turns a skipped move into a bare deletion, and commits what is staged

**Date:** 2026-12-04

## Summary

`atmos pro commit` could send a commit that deleted a file without adding its replacement. When the new path of a
staged rename was skipped (over 2 MiB, or not allowed by the path rules, such as a move into `.github/`), the deletion
of the old path was still sent. The file disappeared from the branch with only a `Skipping ...` warning.

The command now pairs staged renames:
- **Confident rename:** when its new path is skipped, the old file is kept and a warning says the rename was not
  committed.
- **Anything else:** a skipped file next to a deletion that Git does not confidently pair with it (only partly similar,
  or not similar at all) may be a moved and edited file or an unrelated deletion. The command fails before submitting
  anything and lists the paths, with a hint for each case.

File contents and types now come from the Git index instead of the working tree. This fixes the related problems
listed on the issue, and others found in review:
- the command failed when run from a subdirectory, or with `diff.relative=true`;
- type changes (`T`) were silently left out;
- staged symlinks were followed and uploaded as copies of their targets, including targets outside the repository;
- unstaged edits were uploaded;
- a rename counted as two changes toward the limit of 200.

[Issue #3801](https://github.com/cloudposse/atmos/issues/3801)

## Context

`buildChanges` (`pkg/pro/commit.go`) filtered additions and deletions independently. `collectFileContents` skipped
additions over 2 MiB, and `filterPaths` skipped paths that fail `validatePath` (absolute, `..`, `.github/`). Deletions
were never paired with their additions. Since #3764 reports staged renames as a deletion plus an addition
(`--no-renames`), an ordinary `git mv` hit this. An explicit `git rm` plus `git add` always could.

Git pairs a deletion with an addition only when their similarity reaches 50% by default. A file that was moved and
heavily edited therefore looks like an unrelated deletion plus addition. The same index state can also come from a
genuinely unrelated deletion and a new file that shares some content with it, so the two cases cannot be told apart.

The other problems came from reading the working tree instead of what was staged:
- **Paths.** `git diff --name-only` reports paths relative to the repository root, but `collectFileContents` opened
  them relative to the current directory. Running from a subdirectory failed with `failed to stat file`. With
  `diff.relative=true`, git reports subdirectory-relative paths, so the wrong file could be read.
- **Symlinks.** `os.Stat` follows symlinks, including a symlinked parent directory, so a staged path could upload a
  file from outside the repository. The commit API only accepts a path and contents, so it cannot write a symlink at
  all.
- **Unstaged edits.** The working tree can differ from the index, so unstaged edits, or a type change made after
  staging, were uploaded. Git LFS files would have been uploaded as their large contents instead of their pointers.
- **Type changes.** `detectChanges` asked only for `A`, `M` and `D`, so a type change was never committed.
- **Count.** `validateChangeCount` added additions and deletions, so a rename counted twice.

## Changes

- New `pkg/pro/commit_renames.go`:
  - `detectStagedRenames` runs `git diff --cached --name-status --no-relative -M1% -z --diff-filter=R`.
    `parseRenames` maps each new path to its old path and similarity score. This includes an explicit delete plus add
    of the same content, which the index records like `git mv`.
  - `resolveSkippedRenames` handles each rename whose new path was staged but is not committed:
    - **Confident (50% or more, git's default):** drops the deletion of the old path and warns
      `Not committing the rename of OLD to NEW: NEW is skipped, so OLD is kept`.
    - **Weak (1% to 49%):** returns the new `ErrAmbiguousSkippedRename` (`errors/errors_configuration.go`) listing
      `OLD -> NEW (N% similar)`, with an explanation and hints, and nothing is submitted.
    - **No pairing:** if any staged file is skipped without a confident rename and there is a deletion that no rename
      explains, the same error lists `skipped: NEW; deleted: OLD`. A move whose content was completely rewritten
      cannot be paired by Git and would otherwise commit a bare deletion. Deletions are committed as usual when no
      skipped file is left unexplained.
    - Only confident renames explain a deletion. A weak pairing whose new path is committed can join the old path of a
      completely rewritten move to an unrelated new file, so it does not count.
    - For a move, the hint says to unstage both paths (unstaging only the new path would leave the deletion staged)
      and not to run the command again with an `--add` pattern that matches the old path but not the new one, which
      stages the deletion again without the skipped file and would commit it alone. `--all`, or a pattern that matches
      both paths, stages both again and the command fails the same way, unless Git ignores the new path
      (`.gitignore`, `.git/info/exclude` or `core.excludesFile`), in which case only the deletion is staged.
      For an unrelated deletion, it says to unstage only the skipped file
      and retry without `--all` or an `--add` pattern that matches the skipped file, which would stage it again.
  - `countRenamePairs` counts confident renames, so each counts once toward the limit.
- New `pkg/pro/commit_staged.go`: `collectStagedContents` reads the index.
  - `git ls-files --stage -z --full-name` with literal, root-anchored pathspecs gives each entry's mode and blob.
  - `git cat-file --batch` reads the blobs in one call, skipping blobs over 2 MiB while streaming.
  - Only regular and executable files (modes `100644`, `100755`) are sent. Symlinks (`120000`) and submodules
    (`160000`) are skipped with a warning.
  - Nothing in the working tree is opened.
- `pkg/pro/commit.go`:
  - `buildChanges` detects renames before validating the change count, uses `collectStagedContents`, and applies
    `resolveSkippedRenames`.
  - `gitDiffCachedNames` passes `--no-relative`.
  - `detectChanges` includes type changes (`--diff-filter=AMT`).
  - `validateChangeCount` subtracts confident rename pairs.
  - The working-tree reader `collectFileContents` is removed.
- `website/docs/cli/commands/pro/pro-commit.mdx`: a "What Gets Committed" note. It covers the staged version from any
  directory, which files are skipped, how skipped renames and ambiguous deletions are handled, and the rename count.

## Validation

- `pkg/pro/commit_renames_test.go`:
  - `TestBuildChanges_SkippedRenameKeepsOldFile` covers four cases, which all produced a deletion-only commit before
    the change. Now no commit is produced:
    - `git mv` of a file over 2 MiB;
    - `git mv` into `.github/`;
    - an explicit delete plus add of a large file;
    - a move into `.github/` with a space in the path.
  - `TestBuildChanges_WeakPairingWithSkippedFileFails`: a move into `.github/` with heavy edits, and an unrelated
    deletion plus a skipped file sharing some content. Both fail with `ErrAmbiguousSkippedRename` naming the paths, and
    submit nothing. With git's default threshold, the first case committed a bare deletion.
  - `TestBuildChanges_WeakPairingWithCommittedFileSendsBothSides`.
  - `TestBuildChanges_UnpairedDeletionWithSkippedFileFails`:
    - a move into `.github/` whose content was completely rewritten (git reports no rename) now fails instead of
      committing a bare deletion;
    - an unrelated deletion next to a skipped file fails, and is committed after the skipped file alone is unstaged;
    - a skipped file with no deletion is still skipped with a warning.
  - `TestBuildChanges_SkippedRenameKeepsOtherChanges` (an unrelated deletion is still committed next to a confident
    skipped rename) and `TestBuildChanges_CommittableRenameSendsBothSides`.
  - `TestParseRenames` (scores, spaces, other statuses, unparsable scores, truncated output) and
    `TestDetectStagedRenames_GitError`.
- `pkg/pro/commit_staged_test.go`:
  - `TestBuildChanges_UploadsStagedNotWorkingTreeContent`.
  - `TestBuildChanges_SymlinkedParentDirectoryIsNotFollowed`: a parent directory replaced by a symlink to an outside
    directory still uploads the staged blob.
  - `TestBuildChanges_StagedTypeChangeWinsOverWorkingTree`: a staged symlink is skipped even when an unstaged regular
    file replaced it.
  - A missing blob and a git failure outside a repository return `ErrFailedToDetectChanges`.
  - `TestParseStagedEntries` (conflict stages, tabs and spaces in paths, malformed records) and `TestParseBatch`
    (large blobs skipped, missing objects, other types, bad sizes, truncated output).
- `pkg/pro/commit_subdir_test.go`:
  - Running from a subdirectory, including with `diff.relative=true` and with an oversized rename. These failed before
    the change.
- `pkg/pro/commit_types_test.go`:
  - The rename count: confident, weak, and unpaired renames, plus a real staged rename.
  - `TestBuildChanges_TypeChangeToRegularFile`, which was not committed before.
  - `TestBuildChanges_SymlinksAreNotUploaded`, where a symlink to a file outside the repository was uploaded before.
  - `TestCollectStagedContents_SkipsSubmodules`.
- I temporarily reverted each of the `T` filter, symlink handling, the rename threshold and `--no-relative`. The
  corresponding tests failed each time, and I then restored the changes.
- Existing `TestCollectFileContents` and `TestValidateChangeCount` cases were moved to the index-based reader and the
  new signatures.
- `go test ./pkg/pro/...` passes. Every function in `commit_renames.go` and `commit_staged.go` is fully covered except
  `readBlobs`' pipe and process-start failures, which need git itself to be missing. `go build ./...` succeeds and
  `atmos lint --changed` reports 0 issues.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds.

## Follow-ups

None. All the items listed on #3801 are fixed here.

A rename still sends two entries (a deletion and an addition) in the API request. A commit near the limit of 200
changed files can therefore carry more than 200 entries. The Atmos Pro API reports its own error if it enforces a
lower limit, and no files are lost.

A file rewritten so completely that it shares no content with its old version can't be paired by Git. If its new
path is committable, it is committed as a deletion plus a new file. If its new path is skipped, the command fails
instead, because the index cannot tell it from an unrelated deletion. An unrelated deletion next to a skipped file
therefore needs one extra step: unstage the skipped file and retry without `--all` or an `--add` pattern that matches
it. This was a deliberate choice: never losing a file is
preferred over committing a deletion that might belong to a move.
