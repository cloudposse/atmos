package list

import (
	"strings"

	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/schema"
)

// stackGlobChars are the characters that make a --stack value a glob pattern (path.Match syntax).
const stackGlobChars = "*?["

// validateAffectedOptions rejects option combinations that cannot be honored before any work is done.
// It applies the same --repo-path rule as `atmos describe affected` and checks the --stack pattern.
func validateAffectedOptions(opts *AffectedCommandOptions) error {
	if opts.RepoPath != "" && (opts.Ref != "" || opts.SHA != "" || opts.SSHKeyPath != "" || opts.SSHKeyPassword != "") {
		return e.ErrRepoPathConflict
	}
	return validateStackPattern(opts.Stack)
}

// affectedStackScope splits the --stack value into the exact stack name passed to the affected
// computation and the glob pattern applied to its results. A literal stack name is passed through
// as the exact stack (the fast path). A glob pattern computes all stacks and is matched afterwards.
func affectedStackScope(stack string) (exact, pattern string) {
	if strings.ContainsAny(stack, stackGlobChars) {
		return "", stack
	}
	return stack, ""
}

// filterAffectedByStackPattern keeps the affected components whose stack matches the glob pattern.
// An empty pattern keeps everything.
func filterAffectedByStackPattern(affected []schema.Affected, pattern string) ([]schema.Affected, error) {
	if pattern == "" {
		return affected, nil
	}
	filtered := make([]schema.Affected, 0, len(affected))
	for i := range affected {
		matched, err := matchStackPattern(affected[i].Stack, pattern)
		if err != nil {
			return nil, err
		}
		if matched {
			filtered = append(filtered, affected[i])
		}
	}
	return filtered, nil
}

// pruneAffectedDependentsByStackPattern drops dependents (and their own dependents) whose stack does
// not match the glob pattern, as an exact --stack does by only resolving dependents in that stack.
// An empty pattern keeps everything.
func pruneAffectedDependentsByStackPattern(affected []schema.Affected, pattern string) error {
	if pattern == "" {
		return nil
	}
	for i := range affected {
		pruned, err := pruneDependentsByStackPattern(affected[i].Dependents, pattern)
		if err != nil {
			return err
		}
		affected[i].Dependents = pruned
	}
	return nil
}

// pruneDependentsByStackPattern returns the dependents whose stack matches the glob pattern,
// recursively pruning their nested dependents.
func pruneDependentsByStackPattern(dependents []schema.Dependent, pattern string) ([]schema.Dependent, error) {
	if len(dependents) == 0 {
		return dependents, nil
	}
	kept := make([]schema.Dependent, 0, len(dependents))
	for i := range dependents {
		matched, err := matchStackPattern(dependents[i].Stack, pattern)
		if err != nil {
			return nil, err
		}
		if !matched {
			continue
		}
		d := dependents[i]
		nested, err := pruneDependentsByStackPattern(d.Dependents, pattern)
		if err != nil {
			return nil, err
		}
		d.Dependents = nested
		kept = append(kept, d)
	}
	return kept, nil
}
