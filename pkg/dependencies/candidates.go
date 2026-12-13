package dependencies

import (
	"github.com/Masterminds/semver/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/toolchain"
	native "github.com/cloudposse/atmos/pkg/toolchain/installer"
)

// bestCandidate only compares releases accepted by both the dependency and the backend.
// Preserve the original tag for exact installation paths and lock entries.
func bestCandidate(
	candidates []native.ToolCandidate,
	constraint *semver.Constraints,
	list func(native.ToolCandidate) ([]string, error),
	ready func(native.ToolCandidate, string) bool,
) (string, error) {
	var best *semver.Version
	for _, candidate := range candidates {
		versions, err := list(candidate)
		if err != nil {
			return "", err
		}
		for _, version := range versions {
			v := acceptedVersion(candidate, version, constraint)
			if v == nil {
				continue
			}
			if (best == nil || v.GreaterThan(best)) && (ready == nil || ready(candidate, version)) {
				best = v
			}
		}
	}
	if best == nil {
		return "", errUtils.ErrDependencyConstraint
	}
	return best.Original(), nil
}

func acceptedVersion(candidate native.ToolCandidate, version string, constraint *semver.Constraints) *semver.Version {
	v, err := semver.NewVersion(version)
	if err != nil || !constraint.Check(v) || !candidate.AcceptsVersion(version) {
		return nil
	}
	return v
}

func (i *Installer) toolCandidates(tool string, offline bool) ([]native.ToolCandidate, error) {
	if d, ok := i.resolver.(*toolchain.DefaultToolResolver); ok {
		if offline && i.locator != nil && i.locator.GetResolver() == d {
			return i.locator.ToolCandidates(tool, true)
		}
		return d.ToolCandidates(tool, offline)
	}
	owner, repo, err := i.resolver.Resolve(tool)
	if err != nil {
		return nil, err
	}
	return []native.ToolCandidate{{Owner: owner, Repo: repo}}, nil
}

// Installed checks use the same exact binary lookup as execution, including frozen lock policy.
func bestInstalledCandidate(
	candidates []native.ToolCandidate,
	constraint *semver.Constraints,
	list func(owner, repo string) ([]string, error),
	find func(owner, repo, version string, binaryName ...string) (string, error),
) (string, error) {
	return bestCandidate(candidates, constraint, func(c native.ToolCandidate) ([]string, error) {
		// A missing installation directory is a normal cache miss.
		versions, _ := list(c.Owner, c.Repo)
		return versions, nil
	}, func(c native.ToolCandidate, version string) bool {
		_, err := find(c.Owner, c.Repo, version)
		return err == nil
	})
}
