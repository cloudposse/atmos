package exec

import (
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/cloudposse/atmos/pkg/schema"
)

// affectedResolution bundles the raw result of a target-resolution strategy
// (affected stacks plus the HEAD/BASE references and repo URL used to
// compute them) into a single value so resolveAffectedStacks stays under the
// linter's return-count limit.
type affectedResolution struct {
	Affected []schema.Affected
	HeadHead *plumbing.Reference
	BaseHead *plumbing.Reference
	RepoURL  string
}

// resolveAffectedStacks dispatches to the target-resolution strategy selected
// by a's RepoPath/CloneTargetRef fields (explicit repo path, cloned target
// ref, or checked-out target ref, in that priority order) and returns its
// raw result. Split out of executeInner to keep that function's line count
// under the linter's limit.
func (d *describeAffectedExec) resolveAffectedStacks(a *DescribeAffectedCmdArgs, errOptions *DescribeStacksErrorOptions) (affectedResolution, error) {
	switch {
	case a.RepoPath != "":
		return toAffectedResolution(d.executeDescribeAffectedWithTargetRepoPath(
			a.CLIConfig,
			a.RepoPath,
			a.IncludeSpaceliftAdminStacks,
			a.IncludeSettings,
			a.Stack,
			a.ProcessTemplates,
			a.ProcessYamlFunctions,
			a.Skip,
			a.findAffectedFilter(),
			a.AuthManager,
			a.AuthDisabled,
			*errOptions,
		))
	case a.CloneTargetRef:
		return toAffectedResolution(d.executeDescribeAffectedWithTargetRefClone(
			a.CLIConfig,
			a.Ref,
			a.SHA,
			a.SSHKeyPath,
			a.SSHKeyPassword,
			a.IncludeSpaceliftAdminStacks,
			a.IncludeSettings,
			a.Stack,
			a.ProcessTemplates,
			a.ProcessYamlFunctions,
			a.Skip,
			a.findAffectedFilter(),
			a.AuthManager,
			a.AuthDisabled,
			*errOptions,
		))
	default:
		return toAffectedResolution(d.executeDescribeAffectedWithTargetRefCheckout(
			a.CLIConfig,
			a.Ref,
			a.SHA,
			a.TargetBranch,
			a.IncludeSpaceliftAdminStacks,
			a.IncludeSettings,
			a.Stack,
			a.ProcessTemplates,
			a.ProcessYamlFunctions,
			a.Skip,
			a.findAffectedFilter(),
			a.AuthManager,
			a.AuthDisabled,
			*errOptions,
		))
	}
}

// toAffectedResolution adapts a target-resolution strategy's raw 5-value
// return into an affectedResolution, so resolveAffectedStacks's per-case
// return statements stay within the linter's return-count limit.
func toAffectedResolution(affected []schema.Affected, headHead, baseHead *plumbing.Reference, repoURL string, err error) (affectedResolution, error) {
	return affectedResolution{Affected: affected, HeadHead: headHead, BaseHead: baseHead, RepoURL: repoURL}, err
}
