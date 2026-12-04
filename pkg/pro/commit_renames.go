package pro

import (
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/ui"
)

// renameStatusFields is the number of NUL-separated fields per rename in `git diff --name-status -z`:
// the status (for example R100), the old path, and the new path.
const renameStatusFields = 3

// renameSimilarity is the lowest similarity at which git pairs a deletion with an addition. It is far below git's
// default (50%) so that a file that was moved and also heavily edited is still detected; such a weak pairing is only
// acted on when the new path is skipped, and then it fails the command instead of guessing (see
// resolveSkippedRenames).
const renameSimilarity = "1%"

// confidentRenameScore is git's default rename similarity. A pairing at or above it is treated as a rename.
const confidentRenameScore = 50

// stagedRename is the old path of a staged rename and its similarity score (0 to 100).
type stagedRename struct {
	oldPath string
	score   int
}

// confident reports whether git would report the pairing as a rename with its default similarity.
func (r stagedRename) confident() bool { return r.score >= confidentRenameScore }

// detectStagedRenames returns the staged renames, keyed by new path. Additions and deletions are detected with
// --no-renames, so a rename is reported as a deletion of the old path and an addition of the new path. This pairs them
// again, including an explicit `git rm` and `git add` of the same content, which the index records the same way as
// `git mv`, and a moved file that was also edited (see renameSimilarity). Paths are relative to the repository root
// even when diff.relative is set (--no-relative).
func detectStagedRenames() (map[string]stagedRename, error) {
	cmd := exec.Command("git", "diff", "--cached", "--name-status", "--no-relative", "-M"+renameSimilarity, "-z", "--diff-filter=R")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseRenames(string(out)), nil
}

// parseRenames parses `git diff --name-status -z --diff-filter=R` output (`R<score>`, old path, new path) into renames
// keyed by new path. Records with another status or an unparsable score, and an incomplete trailing record, are
// ignored.
func parseRenames(out string) map[string]stagedRename {
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	renames := make(map[string]stagedRename)
	for i := 0; i+renameStatusFields <= len(fields); i += renameStatusFields {
		status, found := strings.CutPrefix(fields[i], "R")
		if !found {
			continue
		}
		score, err := strconv.Atoi(status)
		if err != nil {
			continue
		}
		renames[fields[i+2]] = stagedRename{oldPath: fields[i+1], score: score}
	}
	return renames
}

// countRenamePairs returns how many confident renames have both their new path among additions and their old path
// among deletions, which is how --no-renames reports each of them.
func countRenamePairs(additions, deletions []string, renames map[string]stagedRename) int {
	if len(renames) == 0 {
		return 0
	}
	deleted := make(map[string]bool, len(deletions))
	for _, p := range deletions {
		deleted[p] = true
	}
	count := 0
	for _, p := range additions {
		if r, ok := renames[p]; ok && r.confident() && deleted[r.oldPath] {
			count++
		}
	}
	return count
}

// resolveSkippedRenames makes sure a staged file that is skipped (over 2 MiB, not allowed by the path rules, or not a
// regular file) never leaves a deletion that may belong to it in the commit:
//   - a confident rename (git's default similarity) keeps its old file: the old path is removed from deletions, with a
//     warning;
//   - any other skipped file next to a deletion is ambiguous. A weak pairing may be a heavily edited move, and a
//     deletion git cannot pair at all may be a move whose content was completely rewritten, or an unrelated deletion.
//     They cannot be told apart, so the command fails before submitting anything and lists the paths.
//
// Deletions are committed as usual when no skipped file is left unexplained.
func resolveSkippedRenames(staged []string, committed []dtos.CommitFileAddition, renames map[string]stagedRename, deletions []string) ([]string, error) {
	skipped := classifySkipped(staged, committed, renames)

	remaining := make([]string, 0, len(deletions))
	for _, p := range deletions {
		if !skipped.keep[p] {
			remaining = append(remaining, p)
		}
	}
	unpaired := unpairedDeletions(remaining, renames)
	if len(skipped.weak) > 0 || (len(skipped.unexplained) > 0 && len(unpaired) > 0) {
		return nil, ambiguousSkippedRenameError(skipped.weak, skipped.unexplained, unpaired)
	}
	return remaining, nil
}

// skippedFiles classifies the staged files that are not committed.
type skippedFiles struct {
	// keep holds the old paths of confident renames whose new path is skipped.
	keep map[string]bool
	// weak lists weak pairings as `OLD -> NEW (N% similar)`.
	weak []string
	// unexplained lists skipped files that are not the new path of any detected rename.
	unexplained []string
}

// classifySkipped sorts the staged files that are not committed by how they pair with deletions, and warns for each
// confident rename that is not committed.
func classifySkipped(staged []string, committed []dtos.CommitFileAddition, renames map[string]stagedRename) skippedFiles {
	committedPaths := make(map[string]bool, len(committed))
	for _, a := range committed {
		committedPaths[a.Path] = true
	}
	result := skippedFiles{keep: make(map[string]bool)}
	for _, newPath := range staged {
		if committedPaths[newPath] {
			continue
		}
		r, isRename := renames[newPath]
		switch {
		case isRename && r.confident():
			result.keep[r.oldPath] = true
			ui.Warning(fmt.Sprintf("Not committing the rename of %s to %s: %s is skipped, so %s is kept", r.oldPath, newPath, newPath, r.oldPath))
		case isRename:
			result.weak = append(result.weak, fmt.Sprintf("%s -> %s (%d%% similar)", r.oldPath, newPath, r.score))
		default:
			result.unexplained = append(result.unexplained, newPath)
		}
	}
	return result
}

// unpairedDeletions returns the deletions that are not the old path of a confident rename. A weak pairing does not
// explain a deletion: git may pair a moved and completely rewritten file's old path with an unrelated new file that
// shares some content, while the real new path is skipped.
func unpairedDeletions(deletions []string, renames map[string]stagedRename) []string {
	paired := make(map[string]bool, len(renames))
	for _, r := range renames {
		if r.confident() {
			paired[r.oldPath] = true
		}
	}
	var result []string
	for _, p := range deletions {
		if !paired[p] {
			result = append(result, p)
		}
	}
	return result
}

// ambiguousSkippedRenameError explains that deletions may belong to skipped files, listing the weak pairings, and the
// skipped files and deletions git could not pair.
func ambiguousSkippedRenameError(weak, skipped, unpaired []string) error {
	var parts []string
	if len(weak) > 0 {
		sort.Strings(weak)
		parts = append(parts, "partly similar: "+strings.Join(weak, ", "))
	}
	if len(skipped) > 0 && len(unpaired) > 0 {
		sort.Strings(skipped)
		sort.Strings(unpaired)
		parts = append(parts, "skipped: "+strings.Join(skipped, ", ")+"; deleted: "+strings.Join(unpaired, ", "))
	}
	return errUtils.Build(errUtils.ErrAmbiguousSkippedRename).
		WithCausef("%s", strings.Join(parts, "; ")).
		WithExplanation("A staged file is skipped (over 2 MiB, not allowed by the path rules, or not a regular file) while a staged deletion may belong to it: it may be a file that was moved and edited, and committing the deletion alone would remove the file from the branch. Nothing was submitted.").
		WithHint("If it is a move, unstage both paths (`git restore --staged <old> <new>`) to keep the file at its old path, or move it to a path that can be committed. Do not run the command again with an `--add` pattern that matches the old path but not the new one: it stages the deletion again without the skipped file, so the deletion would be committed alone. (`--all`, or a pattern matching both paths, stages both again and the command fails the same way, unless Git ignores the new path (`.gitignore`, `.git/info/exclude` or `core.excludesFile`), in which case only the deletion is staged.)").
		WithHint("If the deletion is unrelated, unstage only the skipped file (`git restore --staged <new>`) and run the command again without `--all` or an `--add` pattern that matches the skipped file, which would stage it again.").
		Err()
}
