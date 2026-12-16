package source

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Only an explicit forced pull may adopt a legacy shared checkout. Its
// directory receipt identifies the source, not the authors of individual files.
func (p *sourcePublication) previousFiles(forced *Target, next sourceFiles) (sourceFiles, error) {
	if forced == nil {
		return readSourceInventory(p.target)
	}
	// On Windows, ReadDir on a regular file can look like an empty checkout.
	info, err := os.Stat(p.target)
	if os.IsNotExist(err) {
		return sourceFiles{}, nil
	}
	if err != nil {
		return sourceFiles{}, fmt.Errorf("%w: inspect Ansible destination: %w", errUtils.ErrSourceCopyFailed, err)
	}
	if !info.IsDir() {
		return sourceFiles{}, fmt.Errorf("%w: Ansible destination is not a directory: %s", errUtils.ErrSourceCopyFailed, p.target)
	}
	entries, err := os.ReadDir(p.target)
	if err == nil && len(entries) == 0 {
		return sourceFiles{}, nil
	}
	if err != nil {
		return sourceFiles{}, fmt.Errorf("%w: inspect Ansible checkout: %w", errUtils.ErrSourceCopyFailed, err)
	}
	if err := p.checkPlaybookOrigin(forced); err != nil {
		return sourceFiles{}, err
	}
	return p.adoptLegacyFiles(next)
}

func (p *sourcePublication) adoptLegacyFiles(next sourceFiles) (sourceFiles, error) {
	if info, err := os.Lstat(filepath.Join(p.target, sourceFilesManifest)); !os.IsNotExist(err) {
		if err != nil || !info.Mode().IsRegular() {
			return sourceFiles{}, migrationError(p.target)
		}
		return readSourceInventory(p.target)
	}
	if err := p.checkLegacyFiles(next); err != nil {
		return sourceFiles{}, err
	}
	// Only incoming paths participate. Retain the entire private rename
	// journal on success, including the old marker and any edited playbooks.
	p.migrate = true
	return next, nil
}

func migrationError(dir string) error {
	return fmt.Errorf("%w: cannot safely migrate Ansible checkout %s; move it aside, pull into a clean directory and reconcile local edits manually", errUtils.ErrSourceCopyFailed, dir)
}

func readPlaybookOrigin(dir string) (Provenance, error) {
	var marker Provenance
	if err := rejectSourceSymlinkAncestors(dir, ".atmos/source.json"); err != nil {
		return marker, err
	}
	info, err := os.Lstat(provenancePath(dir))
	if err != nil || !info.Mode().IsRegular() {
		return marker, migrationError(dir)
	}
	data, err := os.ReadFile(provenancePath(dir))
	if err != nil || json.Unmarshal(data, &marker) != nil || marker.Source == "" || marker.ProvisionedAt.IsZero() {
		return marker, migrationError(dir)
	}
	return marker, nil
}

func (p *sourcePublication) checkPlaybookOrigin(target *Target) error {
	old, err := readPlaybookOrigin(p.target)
	if err != nil {
		return err
	}
	next, err := readPlaybookOrigin(p.stage)
	if err != nil {
		return err
	}
	// Version and revision selectors can legitimately change on force.
	if old.Component != target.Component || old.Source != next.Source || next.Component != target.Component {
		return migrationError(p.target)
	}
	return nil
}

func (p *sourcePublication) checkLegacyFiles(next sourceFiles) error {
	for _, name := range next.Files {
		if err := checkSourceDestination(p.target, name, true); err != nil {
			return err
		}
		info, err := os.Lstat(filepath.Join(p.target, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return migrationError(p.target)
		}
	}
	return nil
}

// ValidateSourcePlaybook prevents a local-only file left by migration from
// standing in for a playbook removed from the selected revision.
func ValidateSourcePlaybook(target *Target, dir, playbook string) error {
	defer perf.Track(nil, "source.ValidateSourcePlaybook")()
	if playbook == "" {
		return nil
	}
	root, err := filepath.Abs(target.Dir)
	if err != nil {
		return fmt.Errorf("%w: resolve checkout: %w", errUtils.ErrSourceProvision, err)
	}
	path := playbook
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	name, err := filepath.Rel(root, path)
	if err != nil {
		return fmt.Errorf("%w: locate playbook: %w", errUtils.ErrSourceProvision, err)
	}
	inventory, err := readSourceInventory(root)
	if err != nil {
		return err
	}
	if !slices.Contains(inventory.Files, filepath.ToSlash(name)) {
		return fmt.Errorf("%w: playbook %s is absent from the selected source inventory; inspect the pinned source before running", errUtils.ErrSourceProvision, playbook)
	}
	return nil
}
