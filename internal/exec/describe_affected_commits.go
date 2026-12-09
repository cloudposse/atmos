package exec

import (
	"github.com/go-git/go-git/v5/plumbing"
)

// describeAffectedExtensionVersion is the version of the `describe affected`
// execution-record extension. Version 2 adds head_sha and base_sha to the
// version 1 shape. Each command versions its own extension.
const describeAffectedExtensionVersion = 2

// affectedCommits holds the two commits that a `describe affected` run compared.
type affectedCommits struct {
	// HeadSHA is the pull request head on pull request events, and the checked-out commit otherwise.
	HeadSHA string
	// BaseSHA is the commit that the affected list was computed against. It is empty when no base is known.
	BaseSHA string
}

// affectedCommitsFrom builds the commits for the execution record.
// The pull request head override wins over the checked-out commit, so the record matches what Atmos Pro indexed.
// A missing reference gives an empty value and never an error.
func affectedCommitsFrom(headOverride string, headHead, baseHead *plumbing.Reference) affectedCommits {
	commits := affectedCommits{HeadSHA: headOverride}

	if commits.HeadSHA == "" && headHead != nil {
		commits.HeadSHA = headHead.Hash().String()
	}
	if baseHead != nil {
		commits.BaseSHA = baseHead.Hash().String()
	}

	return commits
}
