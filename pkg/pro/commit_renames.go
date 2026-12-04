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

// resolveSkippedRenames handles renames whose new path was staged but is not committed (skipped by the path rules or
// the size limit), so that a rename never turns into a bare deletion of the old path:
//   - a confident rename keeps its old file: the old path is removed from deletions, with a warning;
//   - a weak pairing (a moved file that was heavily edited, or an unrelated deletion that shares some content with
//     the skipped file) is ambiguous, so the command fails before submitting anything and names both paths.
//
// Deletions without any pairing are unrelated to the skipped files and stay in the commit.
func resolveSkippedRenames(staged []string, committed []dtos.CommitFileAddition, renames map[string]stagedRename, deletions []string) ([]string, error) {
	if len(renames) == 0 {
		return deletions, nil
	}
	committedPaths := make(map[string]bool, len(committed))
	for _, a := range committed {
		committedPaths[a.Path] = true
	}

	keep := make(map[string]bool)
	var ambiguous []string
	for _, newPath := range staged {
		r, isRename := renames[newPath]
		if !isRename || committedPaths[newPath] {
			continue
		}
		if !r.confident() {
			ambiguous = append(ambiguous, fmt.Sprintf("%s -> %s (%d%% similar)", r.oldPath, newPath, r.score))
			continue
		}
		keep[r.oldPath] = true
		ui.Warning(fmt.Sprintf("Not committing the rename of %s to %s: %s is skipped, so %s is kept", r.oldPath, newPath, newPath, r.oldPath))
	}
	if len(ambiguous) > 0 {
		return nil, ambiguousSkippedRenameError(ambiguous)
	}

	result := make([]string, 0, len(deletions))
	for _, p := range deletions {
		if !keep[p] {
			result = append(result, p)
		}
	}
	return result, nil
}

// ambiguousSkippedRenameError explains that deletions may belong to skipped renames, listing each pair.
func ambiguousSkippedRenameError(pairs []string) error {
	sort.Strings(pairs)
	return errUtils.Build(errUtils.ErrAmbiguousSkippedRename).
		WithCausef("%s", strings.Join(pairs, ", ")).
		WithExplanation("Each listed deletion shares some content with a staged file that is skipped (over 2 MiB, or not allowed by the path rules). It may be a file that was moved and edited, so committing the deletion alone could remove the file from the branch. Nothing was submitted.").
		WithHint("If it is a move, keep the file at its old path or move it to a path that can be committed.").
		WithHint("If the deletion is unrelated, unstage the skipped file (`git restore --staged <path>`) and run the command again.").
		Err()
}
