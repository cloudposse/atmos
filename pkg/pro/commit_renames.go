package pro

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/ui"
)

// renameStatusFields is the number of NUL-separated fields per rename in `git diff --name-status -z`:
// the status (for example R100), the old path, and the new path.
const renameStatusFields = 3

// renameSimilarity is the similarity at which a deletion and an addition are paired as a rename. Git's default (50%)
// misses a file that was moved and also heavily edited, which would then look like an unrelated deletion and, if the
// new path is skipped, be committed as a bare deletion. A low threshold pairs those too; pairing an unrelated file by
// mistake only keeps that file (with a warning) when its supposed new path is skipped, so nothing is lost.
const renameSimilarity = "1%"

// detectStagedRenames returns the staged renames as a map from the new path to the old path. Additions and
// deletions are detected with --no-renames, so a rename is reported as a deletion of the old path and an addition of
// the new path. This pairs them again, including an explicit `git rm` and `git add` of the same content, which the
// index records the same way as `git mv`, and a moved file that was also edited (see renameSimilarity). Paths are
// relative to the repository root even when diff.relative is set (--no-relative).
func detectStagedRenames() (map[string]string, error) {
	cmd := exec.Command("git", "diff", "--cached", "--name-status", "--no-relative", "-M"+renameSimilarity, "-z", "--diff-filter=R")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseRenames(string(out)), nil
}

// parseRenames parses `git diff --name-status -z --diff-filter=R` output into a map from the new path to the old path.
// An incomplete trailing record is ignored.
func parseRenames(out string) map[string]string {
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	renames := make(map[string]string)
	for i := 0; i+renameStatusFields <= len(fields); i += renameStatusFields {
		if !strings.HasPrefix(fields[i], "R") {
			continue
		}
		renames[fields[i+2]] = fields[i+1]
	}
	return renames
}

// countRenamePairs returns how many renames have both their new path among additions and their old path among
// deletions, which is how --no-renames reports each of them.
func countRenamePairs(additions, deletions []string, renames map[string]string) int {
	if len(renames) == 0 {
		return 0
	}
	deleted := make(map[string]bool, len(deletions))
	for _, p := range deletions {
		deleted[p] = true
	}
	count := 0
	for _, p := range additions {
		if oldPath, ok := renames[p]; ok && deleted[oldPath] {
			count++
		}
	}
	return count
}

// keepSkippedRenameSources removes from deletions the old path of every rename whose new path was staged but is not
// committed (skipped by the path rules or the size limit). Without this, the commit would delete the file without
// adding its replacement, removing it from the branch. The old file is kept, and a warning says the rename was not
// committed.
func keepSkippedRenameSources(staged []string, committed []dtos.CommitFileAddition, renames map[string]string, deletions []string) []string {
	if len(renames) == 0 {
		return deletions
	}
	committedPaths := make(map[string]bool, len(committed))
	for _, a := range committed {
		committedPaths[a.Path] = true
	}

	keep := make(map[string]bool)
	for _, newPath := range staged {
		oldPath, isRename := renames[newPath]
		if !isRename || committedPaths[newPath] {
			continue
		}
		keep[oldPath] = true
		ui.Warning(fmt.Sprintf("Not committing the rename of %s to %s: %s is skipped, so %s is kept", oldPath, newPath, newPath, oldPath))
	}
	if len(keep) == 0 {
		return deletions
	}

	result := make([]string, 0, len(deletions))
	for _, p := range deletions {
		if !keep[p] {
			result = append(result, p)
		}
	}
	return result
}
