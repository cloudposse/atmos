package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/registry/aqua"
)

const (
	miseRegistryType = "mise"
	latestSelector   = "latest"
)

// ToolCandidate is a canonical native recipe that may provide versions of a declaration.
type ToolCandidate struct {
	Owner, Repo string
	cfg         *schema.AtmosConfiguration
	source      *schema.ToolchainRegistry
	spec        string
	accept      func(string) bool
}

// AcceptsVersion reports whether the declaration selects this recipe at the concrete version.
func (c ToolCandidate) AcceptsVersion(version string) bool {
	defer perf.Track(nil, "installer.ToolCandidate.AcceptsVersion")()
	return c.accept == nil || c.accept(version)
}

// ToolCandidates enumerates native identities before a range has been resolved to a release.
func (d *DefaultToolResolver) ToolCandidates(name string, offline bool) ([]ToolCandidate, error) {
	defer perf.Track(nil, "installer.DefaultToolResolver.ToolCandidates")()
	selected, err := d.selectTool(name, "", offline)
	if err != nil {
		return nil, err
	}
	return d.candidatesForSelection(name, selected, offline)
}

func (d *DefaultToolResolver) candidatesForSelection(name string, selected toolSelection, offline bool) ([]ToolCandidate, error) {
	base := ToolCandidate{Owner: selected.owner, Repo: selected.repo, source: selected.source, cfg: d.AtmosConfig, spec: name}
	if selected.source == nil || selected.source.Type != miseRegistryType {
		return []ToolCandidate{base}, nil
	}
	short, err := d.resolveAlias(name)
	if err != nil {
		return nil, err
	}
	backends, err := registry.MiseCandidates(selected.source, short, offline)
	if err != nil {
		return nil, err
	}
	var candidates []ToolCandidate
	for _, backend := range backends {
		candidate := base
		candidate.Owner, candidate.Repo, _ = strings.Cut(backend.ID, "/")
		candidate.accept = backend.AcceptsVersion
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// ToolCandidates enumerates candidates from the installer's configured resolver.
func (i *Installer) ToolCandidates(name string, offline bool) ([]ToolCandidate, error) {
	defer perf.Track(nil, "installer.Installer.ToolCandidates")()
	if resolver, ok := i.resolver.(*DefaultToolResolver); ok {
		candidates, err := resolver.ToolCandidates(name, offline)
		if offline && errors.Is(err, registry.ErrCatalogUnavailableOffline) {
			if installed := i.installedCandidates(name); len(installed) > 0 {
				return installed, nil
			}
		}
		return candidates, err
	}
	if offline {
		return nil, registry.ErrCatalogUnavailableOffline
	}
	owner, repo, err := i.ParseToolSpec(name)
	if err != nil {
		return nil, err
	}
	return []ToolCandidate{{Owner: owner, Repo: repo}}, nil
}

// BoundCandidates enumerates versions in the exact catalog selected by BindToolSpec.
func (i *Installer) BoundCandidates() ([]ToolCandidate, error) {
	defer perf.Track(nil, "installer.Installer.BoundCandidates")()
	if i.selectedCatalog == nil {
		return nil, registry.ErrRegistryNotRegistered
	}
	owner, repo, _ := strings.Cut(i.selectedID, "/")
	d := i.resolver.(*DefaultToolResolver)
	return d.candidatesForSelection(i.selectedSpec, toolSelection{owner: owner, repo: repo, source: i.selectedCatalog}, false)
}

// BindCandidate retains the selected recipe source for version enumeration or installation.
func (i *Installer) BindCandidate(candidate ToolCandidate) (*Installer, error) {
	defer perf.Track(nil, "installer.Installer.BindCandidate")()
	source := candidate.source
	if source == nil {
		if i.selectedBackend == nil {
			return i, nil
		}
		clone := *i
		clone.selectedCatalog, clone.selectedBackend = nil, nil
		clone.selectedSpec, clone.selectedID, clone.selectedRegistry = "", "", ""
		return &clone, nil
	}
	var backend registry.ToolRegistry
	var err error
	if source.Type == "aqua" && source != unscopedAqua {
		backend, err = registry.ConfiguredAqua(source)
	} else {
		backend, err = registry.AquaBackend(candidate.cfg)
	}
	if err != nil {
		return nil, err
	}
	clone := *i
	clone.selectedSpec = candidate.spec
	clone.selectedCatalog = source
	clone.selectedID = candidate.Owner + "/" + candidate.Repo
	clone.selectedRegistry = source.Name
	clone.selectedBackend = backend
	return &clone, nil
}

// MiseManifestKey finds an equivalent declaration in the same catalog, including
// the alias used in a legacy .tool-versions file. Identical backend repositories
// alone cannot distinguish two independently configured catalogs or shorthands.
func (i *Installer) MiseManifestKey(tools map[string][]string) (string, error) {
	defer perf.Track(nil, "installer.Installer.MiseManifestKey")()
	if i.selectedCatalog == nil || i.selectedCatalog.Type != miseRegistryType {
		return "", nil
	}
	d := i.resolver.(*DefaultToolResolver)
	target, err := d.resolveAlias(i.selectedSpec)
	if err != nil {
		return "", err
	}
	names, err := registry.MiseEntryNames(i.selectedCatalog, target)
	if err != nil {
		return "", err
	}
	var matched string
	for _, key := range slices.Sorted(maps.Keys(tools)) {
		if len(tools[key]) == 0 || !i.matchesMiseName(d, key, names, tools[key][0]) {
			continue
		}
		if matched != "" && !slices.Equal(tools[matched], tools[key]) {
			return "", fmt.Errorf("%w: conflicting mise declarations %s and %s", registry.ErrInvalidToolSpec, matched, key)
		}
		matched = key
	}
	return matched, nil
}

func (i *Installer) matchesMiseName(d *DefaultToolResolver, key string, names []string, pin string) bool {
	target, err := d.resolveAlias(key)
	if err != nil {
		return false
	}
	short, err := registry.MiseShorthand(target)
	if err != nil || !slices.Contains(names, short) {
		return false
	}
	selection, err := d.selectTool(key, pin, false)
	return err == nil && selection.source != nil && selection.source.Type == miseRegistryType && selection.source.Name == i.selectedCatalog.Name
}

// bindingDir scopes a declaration to the effective catalog configuration.
// A provider selected by one project, priority order or version cannot satisfy
// an unrelated declaration after the source caches have been cleared.
func (i *Installer) bindingDir(name string) (string, error) {
	resolver, ok := i.resolver.(*DefaultToolResolver)
	if !ok || resolver.AtmosConfig == nil || i.binDir == "" {
		return "", nil
	}
	target, err := resolver.resolveAlias(name)
	if err != nil {
		return "", err
	}
	cfg := resolver.AtmosConfig
	key, err := json.Marshal([]any{cfg.BasePathAbsolute, cfg.Toolchain.Registries, aqua.RegistryBaseURL(), runtime.GOOS, runtime.GOARCH, target})
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(i.binDir), "installed-bindings", fmt.Sprintf("%x", sha256.Sum256(key))), nil
}

// RememberInstalledIdentity retains the concrete configured provider for a managed install or cache hit.
func (i *Installer) RememberInstalledIdentity(version string) error {
	defer perf.Track(nil, "installer.Installer.RememberInstalledIdentity")()
	if i.selectedSpec == "" || i.selectedCatalog == unscopedAqua {
		return nil
	}
	return i.writeInstalledIdentity(i.selectedSpec, version, i.selectedID)
}

func (i *Installer) writeInstalledIdentity(name, version, id string) error {
	dir, err := i.bindingDir(name)
	if err != nil || dir == "" {
		return err
	}
	if err := os.MkdirAll(dir, defaultMkdirPermissions); err != nil {
		return err
	}
	path := filepath.Join(dir, bindingFilename(version))
	record, err := json.Marshal(installedBinding{ID: id, Version: version})
	if err != nil {
		return err
	}
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, record) {
		return nil
	}
	return filesystem.NewOSFileSystem().WriteFileAtomic(path, record, defaultFileWritePermissions)
}

func bindingFilename(version string) string {
	// codeql[go/weak-sensitive-data-hashing] -- hashes the installed tool version for a filesystem-safe cache filename.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(version)))
}

type installedBinding struct {
	ID      string
	Version string
}

func (i *Installer) readInstalledIdentity(name, version string) (owner, repo string, ok bool) {
	dir, err := i.bindingDir(name)
	if err != nil || dir == "" {
		return "", "", false
	}
	if version == "" || version == "present" {
		if installed := i.installedCandidates(name); len(installed) == 1 {
			return installed[0].Owner, installed[0].Repo, true
		}
		return "", "", false
	}
	record, ok := i.loadBinding(filepath.Join(dir, bindingFilename(version)))
	if !ok || record.Version != version {
		return "", "", false
	}
	return strings.Cut(record.ID, "/")
}

func (i *Installer) loadBinding(path string) (installedBinding, bool) {
	var record installedBinding
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil || !registry.ValidAquaPackageID(record.ID) {
		return record, false
	}
	if !filepath.IsLocal(record.Version) || strings.ContainsAny(record.Version, `/\`) || record.Version == "." {
		return record, false
	}
	owner, repo, _ := strings.Cut(record.ID, "/")
	if i.checkPendingLock(owner, repo, record.Version) != nil {
		return record, false
	}
	info, err := os.Stat(i.GetBinaryPath(owner, repo, record.Version, ""))
	return record, err == nil && info.Mode().IsRegular()
}

func (i *Installer) installedCandidates(name string) []ToolCandidate {
	dir, err := i.bindingDir(name)
	if err != nil || dir == "" {
		return nil
	}
	files, _ := os.ReadDir(dir)
	versions := map[string]map[string]bool{}
	for _, file := range files {
		record, ok := i.loadBinding(filepath.Join(dir, file.Name()))
		// Atomic writes leave a temporary file until the version's binding is committed.
		if !ok || file.Name() != bindingFilename(record.Version) {
			continue
		}
		if versions[record.ID] == nil {
			versions[record.ID] = map[string]bool{}
		}
		versions[record.ID][record.Version] = true
	}
	var candidates []ToolCandidate
	for _, id := range slices.Sorted(maps.Keys(versions)) {
		owner, repo, _ := strings.Cut(id, "/")
		candidates = append(candidates, ToolCandidate{Owner: owner, Repo: repo, accept: func(v string) bool { return versions[id][v] }})
	}
	return candidates
}

// PreserveInstalledIdentities upgrades installations created before binding
// records existed while the current project's discovery caches still exist.
func (i *Installer) PreserveInstalledIdentities(tools map[string][]string) error {
	defer perf.Track(nil, "installer.Installer.PreserveInstalledIdentities")()
	resolver, ok := i.resolver.(*DefaultToolResolver)
	if !ok || resolver.AtmosConfig == nil {
		return nil
	}
	for name, versions := range tools {
		for _, version := range versions {
			selected, ok := i.selectLegacyTool(resolver, name, version)
			if !ok {
				continue
			}
			if err := i.preserveInstalledIdentity(name, version, selected); err != nil {
				return err
			}
		}
	}
	return nil
}

func (i *Installer) selectLegacyTool(resolver *DefaultToolResolver, name, version string) (toolSelection, bool) {
	if version != latestSelector {
		if _, _, ok := i.readInstalledIdentity(name, version); ok {
			return toolSelection{}, false
		}
	}
	selected, err := resolver.selectTool(name, version, true)
	return selected, err == nil && selected.source != nil && selected.source != unscopedAqua
}

func (i *Installer) preserveInstalledIdentity(name, version string, selected toolSelection) error {
	actual := InstalledToolVersion{selected.owner, selected.repo, version}
	if version == latestSelector {
		concrete, err := i.legacyLatestVersion(name, selected)
		if err != nil || concrete == "" {
			return err
		}
		actual.Version = concrete
	}
	if err := i.checkPendingLock(actual.Owner, actual.Repo, actual.Version); err != nil {
		if errors.Is(err, ErrToolNotFound) {
			return nil
		}
		return err
	}
	info, err := os.Stat(i.GetBinaryPath(actual.Owner, actual.Repo, actual.Version, ""))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return i.recordCachedBinding(context.Background(), name, version, selected.source, actual)
}

// legacyLatestVersion finds a concrete version only when a selector needs migration.
func (i *Installer) legacyLatestVersion(name string, selected toolSelection) (string, error) {
	if _, ok := i.selectorLatest(name); ok {
		return "", nil
	}
	// ReadLatestFile creates its lock directory. Only visit existing pointers.
	_, err := os.Stat(filepath.Join(i.GetToolDir(selected.owner, selected.repo), latestSelector))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	concrete, err := i.ReadLatestFile(selected.owner, selected.repo)
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(concrete) || strings.ContainsAny(concrete, `/\`) || concrete == "." {
		return "", nil
	}
	return concrete, nil
}

// selectorLatest returns the concrete artifact last installed for this selector.
// Its pointer lives alongside, rather than inside, the exact-version record directory.
func (i *Installer) selectorLatest(name string) (installedBinding, bool) {
	if name == "" {
		return installedBinding{}, false
	}
	dir, err := i.bindingDir(name)
	if err != nil || dir == "" {
		return installedBinding{}, false
	}
	return i.loadBinding(dir + ".latest")
}

func (i *Installer) recordSelectorLatest(ctx context.Context, owner, repo, version string) error {
	if i.selectedCatalog == nil || i.selectedCatalog.Type != miseRegistryType {
		return nil
	}
	return i.storeSelectorLatest(ctx, i.selectedSpec, InstalledToolVersion{owner, repo, version}, false)
}

// ReuseInstalledTool commits the identity of the exact binary found before a batch skips its installation.
func (i *Installer) ReuseInstalledTool(ctx context.Context, owner, repo, version string) (bool, error) {
	defer perf.Track(nil, "installer.Installer.ReuseInstalledTool")()
	_, actual, err := i.installedBinary(ctx, owner, repo, version)
	if errors.Is(err, ErrToolNotFound) || errors.Is(err, os.ErrNotExist) || errors.Is(err, errUtils.ErrLatestFileEmpty) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if i.Frozen() || i.selectedSpec == "" || i.selectedCatalog == unscopedAqua {
		return true, nil
	}
	err = i.recordCachedBinding(ctx, i.selectedSpec, version, i.selectedCatalog, actual)
	return err == nil, err
}

func (i *Installer) recordCachedBinding(ctx context.Context, name, requested string, source *schema.ToolchainRegistry, actual InstalledToolVersion) error {
	if err := i.writeInstalledIdentity(name, actual.Version, actual.Owner+"/"+actual.Repo); err != nil {
		return err
	}
	if requested == latestSelector && source != nil && source.Type == miseRegistryType {
		return i.storeSelectorLatest(ctx, name, actual, true)
	}
	return nil
}

func (i *Installer) storeSelectorLatest(ctx context.Context, name string, actual InstalledToolVersion, preserve bool) error {
	dir, err := i.bindingDir(name)
	if err != nil || dir == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), defaultMkdirPermissions); err != nil {
		return err
	}
	path := dir + ".latest"
	return filelock.New(path+".lock").WithExclusive(ctx, func() error {
		if preserve {
			if _, ok := i.loadBinding(path); ok {
				return nil
			}
		}
		data, err := json.Marshal(installedBinding{ID: actual.Owner + "/" + actual.Repo, Version: actual.Version})
		if err != nil {
			return err
		}
		return filesystem.NewOSFileSystem().WriteFileAtomic(path, data, defaultFileWritePermissions)
	})
}

// InstalledToolVersion identifies the concrete native artifact stored for a selector.
type InstalledToolVersion struct{ Owner, Repo, Version string }

// InstalledLatestVersion returns this selector's last installed version without consulting catalogs.
func (i *Installer) InstalledLatestVersion(name string) *InstalledToolVersion {
	defer perf.Track(nil, "installer.Installer.InstalledLatestVersion")()
	if i.frozenLockFile {
		return nil
	}
	record, ok := i.selectorLatest(name)
	if !ok {
		return nil
	}
	owner, repo, _ := strings.Cut(record.ID, "/")
	return &InstalledToolVersion{Owner: owner, Repo: repo, Version: record.Version}
}

// InstalledLatest resolves a selector-scoped pointer without accessing remote catalogs.
func (i *Installer) InstalledLatest(name string) (string, bool, error) {
	defer perf.Track(nil, "installer.Installer.InstalledLatest")()
	record := i.InstalledLatestVersion(name)
	if record == nil {
		return "", false, nil
	}
	path, err := i.FindBinaryPath(record.Owner, record.Repo, record.Version)
	return path, true, err
}
