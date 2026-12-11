package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

func selectNative(cfg *schema.AtmosConfiguration, s *SystemSelection, target string, offline bool) error {
	return selectNativeContext(context.Background(), cfg, s, target, offline)
}

func selectNativeContext(ctx context.Context, cfg *schema.AtmosConfiguration, s *SystemSelection, target string, offline bool) error {
	if other, err := SystemRecipe(cfg, target); err != nil {
		return err
	} else if other != nil {
		return fmt.Errorf("%w: circular system fallback: %s -> %s", ErrInvalidToolSpec, s.Name, target)
	}
	if systempackages.PinManager(s.Request) != "" {
		s.Reasons = append(s.Reasons, "native fallback requires a portable release version")
		return nil
	}
	s.nativeTarget = target
	c := nativeCandidate{inst: NewInstallerForConfig(cfg), cfg: cfg, offline: offline}
	version, reason, err := c.chooseVersion(ctx, s.Request, target)
	if err != nil {
		return s.nativeLookupError(target, err)
	}
	if reason != "" {
		s.Reasons = append(s.Reasons, reason)
		return nil
	}
	if !portableReleaseVersion(version) {
		s.Reasons = append(s.Reasons, "native fallback requires a portable release version")
		return nil
	}
	bound, err := c.bind(target, version)
	if err != nil {
		return s.nativeLookupError(target, err)
	}
	return bound.selectVersion(s, version)
}

func (c nativeCandidate) bind(target, version string) (nativeCandidate, error) {
	var err error
	if c.offline {
		c.owner, c.repo, err = c.inst.ResolveInstalledIdentity(target, version)
	} else {
		c.inst, c.owner, c.repo, err = c.inst.BindToolSpec(target, version)
	}
	return c, err
}

func (s *SystemSelection) nativeLookupError(target string, err error) error {
	switch {
	case errors.Is(err, registry.ErrCatalogUnavailableOffline):
		s.Reasons = append(s.Reasons, "no cached native identity for "+target)
	case errors.Is(err, errUtils.ErrToolNotInRegistry), errors.Is(err, registry.ErrToolNotFound):
		s.Reasons = append(s.Reasons, "native fallback unavailable: "+target)
	default:
		return err
	}
	return nil
}

func (c *nativeCandidate) selectVersion(s *SystemSelection, version string) error {
	inst, owner, repo := c.inst, c.owner, c.repo
	if err := inst.CheckFrozenEntry(owner, repo, version); err != nil {
		return err
	}
	s.Manager, s.Package, s.Pin = managerAtmos, owner+"/"+repo, version
	s.Installed, s.Versions = "", nil
	if source, backend := inst.BoundSource(); backend != "" {
		s.Registry, s.Backend = source, backend
	}
	binary, err := inst.FindBinaryPath(owner, repo, version, s.binaryOverride)
	s.Binary = binary
	if err == nil {
		s.Ready = true
		s.Installed = version
	} else if !errors.Is(err, ErrToolNotFound) && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func portableReleaseVersion(v string) bool {
	return systemPin.MatchString(v) && !strings.ContainsAny(v, ":~_") && ValidateVersionSpec(v) == nil
}

type nativeCandidate struct {
	inst        *Installer
	cfg         *schema.AtmosConfiguration
	owner, repo string
	offline     bool
}

func (c *nativeCandidate) chooseVersion(ctx context.Context, request, target string) (string, string, error) {
	if request == packagePresent {
		bound, err := c.bind(target, request)
		if err != nil {
			return "", "", err
		}
		v, err := bound.presenceVersion(target)
		if err != nil {
			return "", "", err
		}
		if v == "" {
			return "", "native fallback requires one locked or declared version", nil
		}
		request = v
	}
	if !isSystemConstraint(request) {
		return request, "", nil
	}
	return c.constrainedVersion(ctx, request, target)
}

func (c *nativeCandidate) presenceVersion(target string) (string, error) {
	versions, err := c.inst.LockedVersions(c.owner, c.repo)
	if err != nil {
		return "", err
	}
	if len(versions) == 1 {
		return versions[0], nil
	}
	manifest, err := LoadToolVersions(GetToolVersionsFilePathForConfig(c.cfg))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if manifest != nil {
		for _, key := range []string{target, c.owner + "/" + c.repo} {
			if pins := manifest.Tools[key]; len(pins) == 1 && systemPin.MatchString(pins[0]) {
				return pins[0], nil
			}
		}
	}
	return "", nil
}

func (c *nativeCandidate) localVersions(frozen bool) ([]string, error) {
	versions, err := c.inst.ListInstalledVersions(c.owner, c.repo)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if !frozen {
		return versions, nil
	}
	locked, err := c.inst.LockedVersions(c.owner, c.repo)
	if err != nil {
		return nil, err
	}
	if !c.offline {
		return locked, nil
	}
	return slices.DeleteFunc(versions, func(v string) bool { return !slices.Contains(locked, v) }), nil
}

func (c *nativeCandidate) constrainedVersion(ctx context.Context, request, target string) (string, string, error) {
	candidates, err := c.inst.ToolCandidates(target, c.offline)
	if err != nil {
		return "", "", err
	}
	frozen := c.inst.Frozen()
	var versions []string
	for _, candidate := range candidates {
		local := *c
		local.owner, local.repo = candidate.Owner, candidate.Repo
		available, err := local.localVersions(frozen)
		if err != nil {
			return "", "", err
		}
		versions = appendEligibleVersions(versions, available, candidate)
	}
	if v := matchingNative(versions, request); v != "" {
		return v, "", nil
	}
	if c.offline || frozen {
		return "", "no local native version satisfies " + request, nil
	}
	return c.remoteRangeVersion(ctx, candidates, request, target)
}

func appendEligibleVersions(versions, available []string, candidate installer.ToolCandidate) []string {
	for _, version := range available {
		if candidate.AcceptsVersion(version) {
			versions = append(versions, version)
		}
	}
	return versions
}

func (c *nativeCandidate) remoteRangeVersion(ctx context.Context, candidates []installer.ToolCandidate, request, target string) (string, string, error) {
	var versions []string
	reason := fmt.Sprintf("no %s version satisfies %q", target, request)
	for _, candidate := range candidates {
		bound, err := c.inst.BindCandidate(candidate)
		if err != nil {
			return "", "", err
		}
		available, err := CandidateVersions(ctx, bound, candidate.Owner, candidate.Repo)
		if errors.Is(err, errUnsupportedVersionSource) {
			reason = err.Error()
			continue
		}
		if err != nil {
			return "", "", err
		}
		versions = appendEligibleVersions(versions, available, candidate)
	}
	if version := matchingNative(versions, request); version != "" {
		return version, "", nil
	}
	return "", reason, nil
}

// CandidateVersions enumerates releases or tags from a source-bound native recipe.
func CandidateVersions(ctx context.Context, bound *Installer, owner, repo string) ([]string, error) {
	defer perf.Track(nil, "toolchain.CandidateVersions")()
	recipe, err := bound.FindTool(owner, repo, "")
	if err != nil {
		return nil, err
	}
	return nativeRecipeVersions(ctx, recipe.RepoOwner, recipe.RepoName, versionSource{recipe.VersionSource, recipe.VersionPrefix}, 0)
}
