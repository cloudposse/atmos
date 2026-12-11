package toolchain

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/hashfile"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	managerAtmos         = "atmos"
	managerNix           = "nix"
	packagePresent       = "present"
	privateSystemDirMode = 0o700
)

type SystemSelection struct {
	VersionPrefix      string `json:"version_prefix,omitempty" yaml:"version_prefix,omitempty"`
	VersionSource      string `json:"version_source,omitempty" yaml:"version_source,omitempty"`
	Alias              string `json:"alias,omitempty" yaml:"alias,omitempty"`
	Registry           string `json:"registry,omitempty" yaml:"registry,omitempty"`
	Backend            string `json:"backend,omitempty" yaml:"backend,omitempty"`
	CandidateInstalled string `json:"candidate_installed_version,omitempty" yaml:"candidate_installed_version,omitempty"`
	CandidateManager   string `json:"candidate_manager,omitempty" yaml:"candidate_manager,omitempty"`
	CandidatePackage   string `json:"candidate_package,omitempty" yaml:"candidate_package,omitempty"`
	binaryOverride     string
	nativeTarget       string
	Name               string   `json:"tool" yaml:"tool"`
	Request            string   `json:"requested" yaml:"requested"`
	Manager            string   `json:"manager" yaml:"manager"`
	Package            string   `json:"package" yaml:"package"`
	Installed          string   `json:"installed_version,omitempty" yaml:"installed_version,omitempty"`
	Pin                string   `json:"selected_version,omitempty" yaml:"selected_version,omitempty"`
	Binary             string   `json:"binary,omitempty" yaml:"binary,omitempty"`
	Ready              bool     `json:"satisfied" yaml:"satisfied"`
	Versions           []string `json:"available_versions,omitempty" yaml:"available_versions,omitempty"`
	Reasons            []string `json:"reasons,omitempty" yaml:"reasons,omitempty"`
}

func preferences(cfg *schema.AtmosConfiguration) ([]string, error) {
	order := []string{"host", managerAtmos}
	if cfg != nil && len(cfg.Toolchain.Prefer) > 0 {
		order = cfg.Toolchain.Prefer
	}
	result := make([]string, 0, len(order))
	for _, m := range order {
		m, err := preferredManager(m)
		if err != nil {
			return nil, err
		}
		if m != "" && !slices.Contains(result, m) {
			result = append(result, m)
		}
	}
	return result, nil
}

func preferredManager(m string) (string, error) {
	switch m {
	case "host":
		host := systempackages.Host()
		if runtime.GOOS == "linux" && host == "" && systempackages.Available("apt") && systempackages.Available("apk") {
			return "", fmt.Errorf("%w: ambiguous host manager: set toolchain.prefer to apt or apk", ErrInvalidToolSpec)
		}
		return host, nil
	case "apt", "apk", "brew", managerNix, managerAtmos:
		return m, nil
	default:
		return "", fmt.Errorf("%w: unknown toolchain.prefer manager %q", ErrInvalidToolSpec, m)
	}
}

func nixProfile(cfg *schema.AtmosConfiguration) string {
	id, _ := filepath.Abs(GetToolVersionsFilePathForConfig(cfg))
	if canonical, err := canonicalToolVersionsPath(id); err == nil {
		id = canonical
	}
	if cfg != nil && cfg.BasePathAbsolute != "" {
		base := filepath.Clean(cfg.BasePathAbsolute)
		if canonical, err := canonicalToolVersionsPath(base); err == nil {
			base = canonical
		}
		id = base + "\x00" + id
	}
	hash := sha256.Sum256([]byte(id))
	return filepath.Join(GetInstallPathForConfig(cfg), "profiles", fmt.Sprintf("%x", hash[:12]))
}

// ResolveSystem chooses a single source for a requirement. Automatic callers
// may use an installed host tool or native fallback; only explicit installation
// is allowed to select a pending host transaction.
func ResolveSystem(ctx context.Context, cfg *schema.AtmosConfiguration, name, version string, explicit bool) (*SystemSelection, error) {
	defer perf.Track(cfg, "toolchain.ResolveSystem")()
	resolver := systemResolver{cfg: cfg, offline: true, probes: map[string]systempackages.Evidence{}}
	s, err := resolver.resolve(ctx, name, version)
	if !errors.Is(err, errSystemUnavailable) {
		return s, err
	}
	// An online Nix probe may discover versions absent from its local flake cache.
	delete(resolver.probes, managerNix)
	resolver.offline, resolver.explicit = false, explicit
	return resolver.resolve(ctx, name, version)
}

// ResolveInstalledSystem selects installed providers without remote native discovery.
func ResolveInstalledSystem(ctx context.Context, cfg *schema.AtmosConfiguration, name, version string) (*SystemSelection, error) {
	defer perf.Track(cfg, "toolchain.ResolveInstalledSystem")()
	resolver := systemResolver{cfg: cfg, offline: true, probes: map[string]systempackages.Evidence{}}
	return resolver.resolve(ctx, name, version)
}

func (resolver *systemResolver) resolve(ctx context.Context, name, version string) (*SystemSelection, error) {
	cfg := resolver.cfg
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	recipe, err := SystemRecipe(cfg, name)
	if recipe == nil || err != nil {
		return nil, err
	}
	return resolver.resolveRecipe(ctx, name, version, recipe)
}

func (resolver *systemResolver) resolveRecipe(ctx context.Context, name, version string, recipe *registry.Tool) (*SystemSelection, error) {
	cfg := resolver.cfg
	version, err := systemRequestVersion(cfg, systemRecipeID(recipe), version)
	if err != nil {
		return nil, err
	}
	order, err := preferences(cfg)
	if err != nil {
		return nil, err
	}
	if recipe.BinaryName != "" {
		if err := systempackages.ValidateBinaryName(recipe.BinaryName); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidToolSpec, err)
		}
	}
	s := &SystemSelection{Name: name, Request: version, binaryOverride: recipe.BinaryName}
	s.Registry = recipe.Registry
	if cfg != nil {
		s.Alias = cfg.Toolchain.Aliases[strings.TrimPrefix(name, "system:")]
	}
	resolver.selection, resolver.recipe = s, recipe
	return resolver.selectProvider(ctx, order)
}

func (resolver *systemResolver) selectProvider(ctx context.Context, order []string) (*SystemSelection, error) {
	s := resolver.selection
	for _, manager := range order {
		pkg, ok := resolver.recipe.Managers[manager]
		if !ok {
			continue
		}
		if err := resolver.consider(ctx, manager, pkg); err != nil {
			return nil, err
		}
		if s.Manager != "" {
			return s, nil
		}
	}
	hint := "run atmos toolchain packages install"
	if resolver.explicit || (s.CandidateManager != "" && s.CandidateInstalled != "" && s.Request != packagePresent) {
		hint = "check available versions with atmos toolchain get " + s.Name + " --all, then adjust the pin or configure a fallback"
	}
	return s, fmt.Errorf("%w: cannot satisfy %s@%s (%s); %s", errSystemUnavailable, s.Name, s.Request, strings.Join(s.Reasons, "; "), hint)
}

func systemRequestVersion(cfg *schema.AtmosConfiguration, id, version string) (string, error) {
	if version != "" {
		return version, nil
	}
	manifest, err := LoadToolVersions(GetToolVersionsFilePathForConfig(cfg))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if manifest == nil {
		return packagePresent, nil
	}
	keys := systemManifestKeys(cfg, manifest, id)
	if len(keys) == 0 {
		return packagePresent, nil
	}
	pins := manifest.Tools[keys[0]]
	for _, key := range keys {
		if len(pins) != 1 || !slices.Equal(pins, manifest.Tools[key]) {
			return "", fmt.Errorf("%w: expected one consistent system pin for %s", ErrInvalidToolSpec, strings.Join(keys, ", "))
		}
	}
	return pins[0], nil
}

type systemResolver struct {
	cfg               *schema.AtmosConfiguration
	selection         *SystemSelection
	recipe            *registry.Tool
	probes            map[string]systempackages.Evidence
	explicit, offline bool
}

func (r *systemResolver) consider(ctx context.Context, manager, pkg string) error {
	s := r.selection
	if manager == managerAtmos {
		if err := selectNativeContext(ctx, r.cfg, s, pkg, r.offline); err != nil {
			return err
		}
		if r.offline && !s.Ready {
			s.Manager, s.Package, s.Pin = "", "", ""
		}
		return nil
	}
	if r.cfg != nil && r.cfg.Toolchain.FrozenLockFile {
		s.Reasons = append(s.Reasons, manager+" cannot verify a frozen artifact")
		return nil
	}
	if !systempackages.Available(manager) {
		s.Reasons = append(s.Reasons, manager+" unavailable")
		return nil
	}
	return r.probeHost(ctx, manager, pkg)
}

func (r *systemResolver) probeHost(ctx context.Context, manager, pkg string) error {
	found, ok := r.probes[manager]
	if !ok {
		var err error
		found, err = r.hostEvidence(ctx, manager, pkg)
		if err != nil {
			ready := systempackages.Matches(manager, found.Installed, r.selection.Request)
			switch {
			case ready && errors.Is(err, systempackages.ErrPackageIndexesMissing):
				// The installed APK database is independent of repository indexes.
			case (ready || r.offline) && errors.Is(err, systempackages.ErrNixCandidateUnavailable):
				r.selection.Reasons = append(r.selection.Reasons, err.Error())
			default:
				return fmt.Errorf("inspect %s:%s: %w", manager, pkg, err)
			}
		}
		r.probes[manager] = found
	}
	r.selection.considerHost(manager, pkg, found, r.explicit)
	return nil
}

func (r *systemResolver) hostEvidence(ctx context.Context, manager, pkg string) (systempackages.Evidence, error) {
	binary := systemRecipeBinary(r.recipe)
	profile := ""
	if manager == managerNix {
		profile = nixProfile(r.cfg)
		if r.offline {
			return systempackages.InspectInstalledNix(ctx, pkg, binary, profile)
		}
	}
	return systempackages.Inspect(ctx, manager, pkg, binary, profile)
}

func systemRecipeBinary(recipe *registry.Tool) string {
	if recipe.BinaryName != "" {
		return recipe.BinaryName
	}
	return recipe.Name
}

func (s *SystemSelection) considerHost(manager, pkg string, found systempackages.Evidence, explicit bool) {
	if systempackages.Matches(manager, found.Installed, s.Request) {
		s.Manager, s.Package, s.Binary, s.Pin, s.Installed, s.Ready, s.Versions = manager, pkg, found.Binary, found.Installed, found.Installed, true, found.Versions
		return
	}
	if s.CandidateManager == "" {
		s.CandidateManager, s.CandidatePackage, s.CandidateInstalled = manager, pkg, found.Installed
		s.Installed, s.Versions = found.Installed, found.Versions
	}
	if explicit && found.Installed == "" {
		if pin := matchingHostCandidate(manager, s.Request, found); pin != "" {
			s.Manager, s.Package, s.Pin, s.Versions = manager, pkg, pin, found.Versions
			return
		}
	}
	s.Reasons = append(s.Reasons, fmt.Sprintf("%s:%s installed %q, available %v", manager, pkg, found.Installed, found.Versions))
}

func matchingHostCandidate(manager, request string, found systempackages.Evidence) string {
	candidates := found.Versions
	if request == packagePresent {
		candidates = []string{found.Candidate}
	}
	for _, v := range candidates {
		if systempackages.Matches(manager, v, request) {
			return v
		}
	}
	return ""
}

func isSystemConstraint(version string) bool {
	return strings.ContainsAny(version, "<>=^* ") || strings.HasPrefix(version, "~")
}

// LoadNativeMetadata resolves presentation metadata on demand for version enumeration.
func (s *SystemSelection) LoadNativeMetadata(cfg *schema.AtmosConfiguration) error {
	defer perf.Track(cfg, "toolchain.SystemSelection.LoadNativeMetadata")()
	if s.Manager != managerAtmos {
		return nil
	}
	target := s.nativeTarget
	if target == "" {
		target = s.Package
	}
	inst, owner, repo, err := NewInstallerForConfig(cfg).BindToolSpec(target, s.Pin)
	if err != nil {
		return err
	}
	tool, err := inst.FindTool(owner, repo, s.Pin)
	if err != nil {
		return err
	}
	s.VersionPrefix, s.VersionSource = tool.VersionPrefix, tool.VersionSource
	if tool.Backend != "" {
		s.Backend = tool.Backend
	}
	if tool.Registry != "" {
		s.Registry = tool.Registry
	}
	return nil
}

func matchingNative(versions []string, request string) string {
	for _, v := range slices.Backward(dedupeAndSort(versions)) {
		if systempackages.Matches(managerAtmos, v, request) {
			return v
		}
	}
	return ""
}

func systemLockPath(cfg *schema.AtmosConfiguration, manager string) (string, error) {
	dir, err := xdg.GetXDGDataDir("locks/system-packages", privateSystemDirMode)
	if err != nil {
		return "", err
	}
	key := manager
	if manager == managerNix {
		key = nixProfile(cfg)
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, fmt.Sprintf("%x.lock", sum[:])), nil
}

// SystemBinaryDir exposes only the selected executable to nested subprocesses.
func SystemBinaryDir(binary string) (string, error) {
	defer perf.Track(nil, "toolchain.SystemBinaryDir")()
	base := filepath.Base(binary)
	dir, err := xdg.GetXDGCacheDir(filepath.Join("system-bin", fmt.Sprintf("%x", sha256.Sum256([]byte(binary)))), privateSystemDirMode)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return windowsBinaryDir(binary, dir)
	}
	link := filepath.Join(dir, base)
	if err := os.Symlink(binary, link); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		target, err := os.Readlink(link)
		if err != nil || target != binary {
			return "", fmt.Errorf("%w: unexpected executable link %s", ErrFileOperation, link)
		}
	}
	return dir, nil
}

// windowsBinaryDir uses a hard link when possible. A content-addressed copy
// also works across volumes and when an upgrade replaces the original file.
func windowsBinaryDir(binary, dir string) (string, error) {
	link := filepath.Join(dir, filepath.Base(binary))
	if err := os.Link(binary, link); err == nil || sameBinaryFile(binary, link) {
		return dir, nil
	}
	return copyWindowsExposure(binary, dir)
}

func sameBinaryFile(a, b string) bool {
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}

func copyWindowsExposure(binary, dir string) (string, error) {
	name := filepath.Base(binary)
	digest, err := hashfile.HashNamedFiles(map[string]string{name: binary}, nil)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, digest)
	if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
		if err := publishWindowsExposure(binary, dst, digest); err != nil {
			return "", err
		}
	}
	return dst, verifyWindowsExposure(filepath.Join(dst, name), digest)
}

func publishWindowsExposure(binary, dst, digest string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".expose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, filepath.Base(binary))
	if err := copyFile(binary, copyPath); err != nil {
		return err
	}
	if err := verifyWindowsExposure(copyPath, digest); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Another process may have already published the same digest.
		if _, statErr := os.Stat(dst); statErr != nil {
			return err
		}
	}
	return nil
}

func verifyWindowsExposure(path, digest string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		got, err := hashfile.HashNamedFiles(map[string]string{filepath.Base(path): path}, nil)
		if err != nil {
			return err
		}
		if got == digest {
			return nil
		}
	}
	return fmt.Errorf("%w: unexpected executable content in %s", ErrFileOperation, path)
}

// EnsureSystemDependency permits automatic provisioning only for native artifacts.
func EnsureSystemDependency(cfg *schema.AtmosConfiguration, s *SystemSelection, allowInstall bool) (string, error) {
	defer perf.Track(cfg, "toolchain.EnsureSystemDependency")()
	if s.Ready {
		return s.Binary, nil
	}
	if !allowInstall || s.Manager != managerAtmos || cfg != nil && cfg.Toolchain.EffectiveInstall() == schema.ToolchainInstallNever {
		return "", fmt.Errorf("%w: run atmos toolchain packages install %s@%s", ErrToolNotFound, s.Name, s.Request)
	}
	target := s.nativeTarget
	if target == "" {
		target = s.Package
	}
	inst, owner, repo, err := NewInstallerForConfig(cfg).BindToolSpec(target, s.Pin)
	if err != nil {
		return "", err
	}
	primary, err := inst.Install(owner, repo, s.Pin)
	if err != nil || s.binaryOverride == "" {
		return primary, err
	}
	return inst.FindBinaryPath(owner, repo, s.Pin, s.binaryOverride)
}
