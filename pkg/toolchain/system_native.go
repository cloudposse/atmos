package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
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
	candidate, err := s.bindNative(cfg, target, offline)
	if candidate == nil || err != nil {
		return err
	}
	version, reason, err := candidate.chooseVersion(ctx, s.Request, target)
	if err != nil {
		return err
	}
	if reason != "" {
		s.Reasons = append(s.Reasons, reason)
		return nil
	}
	if !portableReleaseVersion(version) {
		s.Reasons = append(s.Reasons, "native fallback requires a portable release version")
		return nil
	}
	return candidate.selectVersion(s, version)
}

func (s *SystemSelection) bindNative(cfg *schema.AtmosConfiguration, target string, offline bool) (*nativeCandidate, error) {
	inst := NewInstallerForConfig(cfg)
	s.nativeTarget = target
	var owner, repo string
	var err error
	if offline {
		owner, repo, err = inst.ResolveInstalledIdentity(target, s.Request)
	} else {
		inst, owner, repo, err = inst.BindToolSpec(target, s.Request)
	}
	if errors.Is(err, registry.ErrCatalogUnavailableOffline) {
		s.Reasons = append(s.Reasons, "no cached native identity for "+target)
		return nil, nil
	}
	if errors.Is(err, errUtils.ErrToolNotInRegistry) || errors.Is(err, registry.ErrToolNotFound) {
		s.Reasons = append(s.Reasons, "native fallback unavailable: "+target)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nativeCandidate{inst: inst, cfg: cfg, owner: owner, repo: repo, offline: offline}, nil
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
	binary, err := inst.FindBinaryPath(owner, repo, version)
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
		v, err := c.presenceVersion(target)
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
	frozen := c.cfg != nil && c.cfg.Toolchain.FrozenLockFile
	versions, err := c.localVersions(frozen)
	if err != nil {
		return "", "", err
	}
	if v := matchingNative(versions, request); v != "" {
		return v, "", nil
	}
	if c.offline || frozen {
		return "", "no local native version satisfies " + request, nil
	}
	recipe, err := c.inst.FindTool(c.owner, c.repo, "")
	if err != nil {
		return "", "", err
	}
	versions, err = nativeRecipeVersions(ctx, c.owner, c.repo, versionSource{recipe.VersionSource, recipe.VersionPrefix}, 0)
	if errors.Is(err, errUnsupportedVersionSource) {
		return "", err.Error(), nil
	}
	if err != nil {
		return "", "", err
	}
	if v := matchingNative(versions, request); v != "" {
		return v, "", nil
	}
	return "", fmt.Sprintf("no %s version satisfies %q", target, request), nil
}
