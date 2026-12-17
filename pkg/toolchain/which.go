package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
)

const versionSplit = "@"

// VersionSystem delegates executable selection to the caller's PATH.
const VersionSystem = "system"

// ManagedPathEnv tracks PATH directories Atmos adds to a child process.
const ManagedPathEnv = "_ATMOS_TOOLCHAIN_PATH"

const managerPath = "path"

// ResolvePathRequest recognizes an explicit or configured system version without
// consulting a catalog. A missing executable is still a valid external declaration.
func ResolvePathRequest(cfg *schema.AtmosConfiguration, name, version string) (*SystemSelection, error) {
	defer perf.Track(cfg, "toolchain.ResolvePathRequest")()
	if version == "" {
		manifest, err := LoadToolVersions(GetToolVersionsFilePathForConfig(cfg))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		version, err = pathManifestVersion(cfg, manifest, name)
		if err != nil {
			return nil, err
		}
	}
	if version != VersionSystem {
		return nil, nil
	}
	binary, err := externalCommandName(cfg, name)
	if err != nil {
		return nil, err
	}
	selection := &SystemSelection{Name: name, Request: VersionSystem, Manager: managerPath, Package: binary}
	found, err := lookupExternalCommand(cfg, binary)
	if errors.Is(err, exec.ErrNotFound) {
		selection.Reasons = []string{"executable " + binary + " is missing from PATH"}
		return selection, nil
	}
	if err != nil {
		return nil, err
	}
	selection.Binary = found
	selection.Ready = true
	return selection, nil
}

func externalCommandName(cfg *schema.AtmosConfiguration, name string) (string, error) {
	recipe, err := SystemRecipe(cfg, name)
	if err != nil {
		return "", err
	}
	if recipe != nil {
		return "", fmt.Errorf("%w: %s requires present or an exact package version", ErrInvalidToolSpec, name)
	}
	target, err := ResolvePathIdentity(cfg, name)
	if err != nil {
		return "", err
	}
	target = strings.TrimPrefix(target, "mise:")
	if !systemID.MatchString(target) {
		return "", fmt.Errorf("%w: invalid PATH tool %q", ErrInvalidToolSpec, name)
	}
	binary := path.Base(target)
	return binary, systempackages.ValidateBinaryName(binary)
}

// ResolvePathIdentity follows local aliases for a PATH declaration without probing a catalog or executable.
func ResolvePathIdentity(cfg *schema.AtmosConfiguration, name string) (string, error) {
	defer perf.Track(cfg, "toolchain.ResolvePathIdentity")()
	ref, err := resolveSystemReference(cfg, name)
	return strings.TrimPrefix(ref.target, "aqua:"), err
}

// lookupExternalCommand excludes directories Atmos inserted during command startup,
// including its own proxies. It never edits the process environment.
func lookupExternalCommand(cfg *schema.AtmosConfiguration, binary string) (string, error) {
	marker, _ := os.LookupEnv(ManagedPathEnv)
	skip := filepath.SplitList(marker)
	if cfg != nil && len(cfg.Toolchain.Proxies) > 0 {
		skip = append(skip, ProxyDir(cfg))
	}
	if len(skip) == 0 {
		return exec.LookPath(binary)
	}
	inherited, _ := os.LookupEnv("PATH")
	for _, dir := range filepath.SplitList(inherited) {
		if dir == "" || containsPathDir(skip, dir) {
			continue
		}
		absolute, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		found, err := exec.LookPath(filepath.Join(absolute, binary))
		if err != nil {
			continue
		}
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("%w: %s", exec.ErrDot, found)
		}
		return found, nil
	}
	return "", exec.ErrNotFound
}

// Compare filesystem identities so an alternate spelling cannot lead back to a proxy.
func containsPathDir(dirs []string, target string) bool {
	info, err := os.Stat(target)
	for _, d := range dirs {
		if filepath.Clean(d) == filepath.Clean(target) {
			return true
		}
		if err == nil {
			if other, e := os.Stat(d); e == nil && os.SameFile(info, other) {
				return true
			}
		}
	}
	return false
}

// pathManifestVersion follows only locally configured aliases. Native coordinates
// with the same repository basename can refer to different tools.
func pathManifestVersion(cfg *schema.AtmosConfiguration, manifest *ToolVersions, name string) (string, error) {
	if pin, ok := GetDefaultVersion(manifest, name); ok {
		return pin, nil
	}
	ref, err := resolveSystemReference(cfg, name)
	if err != nil {
		return "", err
	}
	for key, versions := range manifest.Tools {
		if len(versions) == 0 || versions[0] != VersionSystem {
			continue
		}
		other, err := resolveSystemReference(cfg, key)
		if err != nil {
			continue
		}
		if other.target == ref.target && other.system == ref.system {
			return VersionSystem, nil
		}
	}
	return "", nil
}

// PathExecutable returns the externally provided executable or explains its absence.
func (s *SystemSelection) PathExecutable() (string, error) {
	defer perf.Track(nil, "toolchain.SystemSelection.PathExecutable")()
	if !s.Ready {
		return "", fmt.Errorf("%w: executable %s is missing from PATH", ErrToolNotFound, s.Package)
	}
	return s.Binary, nil
}

// WhichExec prints the absolute path to the resolved tool binary for toolName (optionally with @version).
// Returns an error if the tool is not configured or not installed.
func WhichExec(toolName string) error {
	defer perf.Track(nil, "toolchain.WhichExec")()

	binaryPath, err := findBinaryPath(toolName)
	if err != nil {
		return err
	}
	return data.Writeln(binaryPath)
}

func findBinaryPath(toolNameFull string) (string, error) {
	// Extract tool name and version from input
	toolName := toolNameFull
	var version string
	if strings.Contains(toolName, versionSplit) {
		parts := strings.Split(toolNameFull, versionSplit)
		toolName = parts[0]
		version = parts[1]
	}

	if external, err := ResolvePathRequest(GetAtmosConfig(), toolName, version); err != nil || external != nil {
		if err != nil {
			return "", err
		}
		return external.PathExecutable()
	}
	if selection, err := ResolveInstalledSystem(context.Background(), GetAtmosConfig(), toolName, version); err != nil || selection != nil {
		if err != nil {
			return "", err
		}
		if !selection.Ready {
			return "", fmt.Errorf("%w: %s is not installed", ErrToolNotFound, toolName)
		}
		if selection.Binary == "" {
			return "", fmt.Errorf("%w: %s provides no executable; use toolchain packages status", ErrToolNotFound, toolName)
		}
		return selection.Binary, nil
	}

	// Look up the tool using the resolver, so aliases (e.g. "helm") match
	// entries stored under their canonical owner/repo key ("helm/helm") and
	// vice versa. The write side already canonicalizes for dedup — this keeps
	// the read side symmetric.
	config := GetAtmosConfig()
	installer := NewInstallerForConfig(config)
	offline := config != nil && config.Toolchain.EffectiveInstall() == schema.ToolchainInstallNever
	if version == "" {
		toolVersions, err := LoadToolVersions(GetToolVersionsFilePath())
		if err != nil {
			return "", fmt.Errorf("failed to load .tool-versions file: %w", err)
		}
		resolver := installer.GetResolver()
		if offline {
			resolver = installedNameResolver{installer}
		}
		_, defaultVersion, found := LookupToolVersion(toolName, toolVersions, resolver)
		if !found {
			return "", fmt.Errorf("%w: tool '%s' not configured in .tool-versions", ErrToolNotFound, toolName)
		}
		// The first declared version is the default; explicit versions need no manifest.
		version = defaultVersion
	}

	if version == "latest" {
		if path, found, err := installer.InstalledLatest(toolName); found || err != nil {
			return path, err
		}
	}
	// Bind the original selector after choosing the version so backend and registry preferences survive alias lookup.
	var owner, repo string
	var err error
	if offline {
		owner, repo, err = installer.ResolveInstalledIdentity(toolName, version)
	} else {
		installer, owner, repo, err = installer.BindToolSpec(toolName, version)
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve tool '%s': %w", toolName, err)
	}

	binaryPath, err := installer.FindBinaryPath(owner, repo, version)
	if errors.Is(err, ErrToolNotFound) {
		return "", fmt.Errorf("%w: tool '%s' is configured but not installed", err, toolName)
	}
	return binaryPath, err
}

type installedNameResolver struct{ installer *Installer }

func (r installedNameResolver) Resolve(name string) (string, string, error) {
	defer perf.Track(nil, "toolchain.installedNameResolver.Resolve")()

	return r.installer.ResolveInstalledIdentity(name, "")
}
