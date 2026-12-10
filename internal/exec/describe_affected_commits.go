package exec

import (
	"errors"

	"github.com/go-git/go-git/v5/plumbing"

	errUtils "github.com/cloudposse/atmos/errors"
	g "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/proexec"
	"github.com/cloudposse/atmos/pkg/schema"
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

// affectedCommitsOnResolveError builds the commits for the execution record when the affected stacks
// could not be resolved. Only a comparison base that is still unavailable after the fetch fallback
// (errUtils.ErrGitRefNotFound) is described: the head is known, the base is not, so the record carries
// the head with an empty base_sha. Any other error gives empty commits. The caller still returns the error.
func affectedCommitsOnResolveError(headOverride string, resolveErr error, localHead func() (*plumbing.Reference, error)) affectedCommits {
	if !errors.Is(resolveErr, errUtils.ErrGitRefNotFound) {
		return affectedCommits{}
	}

	var headHead *plumbing.Reference
	if headOverride == "" {
		// A failure to read the local HEAD leaves the head empty, as for any other missing reference.
		headHead, _ = localHead()
	}

	return affectedCommitsFrom(headOverride, headHead, nil)
}

// localRepoHead returns the HEAD reference of the repository in the working directory.
func localRepoHead() (*plumbing.Reference, error) {
	repo, err := g.GetLocalRepo()
	if err != nil {
		return nil, err
	}

	return repo.Head()
}

// describeAffectedData builds the structured data of the `describe affected`
// execution record (extension version 2): the commits that the run compared,
// and the affected stacks.
func describeAffectedData(commits affectedCommits, affected []schema.Affected) map[string]any {
	data := proexec.VersionedData(describeAffectedExtensionVersion, "stacks", affected)
	data["head_sha"] = commits.HeadSHA
	data["base_sha"] = commits.BaseSHA

	return data
}
