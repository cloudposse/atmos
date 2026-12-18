package source

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/ui"
)

type sourceJournalEntry struct {
	name               string
	existed, installed bool
}

type sourcePublication struct {
	stage, target, backup  string
	rename                 sourceRename
	journal                []sourceJournalEntry
	created                []string
	migrate                bool
	pendingOwner           *workdir.WorkdirMetadata
	repairGeneratedReceipt bool
	policy                 publicationPolicy
}

func (p *sourcePublication) publish(ctx context.Context, changes []string, incoming map[string]bool) (retErr error) {
	defer p.finish(&retErr)
	if err := p.invalidateReceipt(incoming); err != nil {
		return err
	}
	if err := p.publishDirectories(); err != nil {
		return err
	}
	for _, name := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.install(name, incoming[name]); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (p *sourcePublication) finish(result *error) {
	if *result == nil && p.migrate {
		ui.Warningf("Legacy checkout refreshed. Recover original files from %s", p.backup)
		return
	}
	if *result != nil {
		if p.migrate {
			*result = errors.Join(*result, migrationError(p.target))
		}

		if err := p.rollback(); err != nil {
			// Preserve the last usable backup if restoration itself fails.
			*result = errors.Join(*result, fmt.Errorf("source rollback journal retained at %s: %w", p.backup, err))
			return
		}
	}
	_ = os.RemoveAll(p.backup)
}

// Remove the old executable checkout receipt before changing any files.
// Process loss then leaves an untrusted checkout. The new receipt goes last.
const (
	sharedReceipt  = ".atmos/source.json"
	workdirReceipt = ".atmos/metadata.json"
)

func (p *sourcePublication) invalidateReceipt(incoming map[string]bool) error {
	for _, name := range []string{sharedReceipt, workdirReceipt} {
		if !incoming[name] {
			continue
		}
		if p.policy == terraformRuntime && name == workdirReceipt {
			if err := p.preserveRuntimeOwner(); err != nil {
				return err
			}
			continue
		}
		item, err := p.backupFile(name)
		if err != nil {
			return fmt.Errorf("%w: invalidate source receipt: %w", errUtils.ErrSourceCopyFailed, err)
		}
		if item.existed {
			p.journal = append(p.journal, item)
		}
	}
	return nil
}

// Preserve the owner across process loss. Replacing metadata atomically keeps
// an interrupted tree identifiable without allowing a cache hit on partial files.
// Keep the original bytes in the private journal until publication succeeds.
func (p *sourcePublication) preserveRuntimeOwner() error {
	path := workdir.MetadataPath(p.target)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: unsafe workdir receipt", errUtils.ErrSourceCopyFailed)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var previous workdir.WorkdirMetadata
	if err = p.readRuntimeOwner(data, &previous); err != nil {
		return err
	}
	if previous.ComponentType == "" {
		previous.ComponentType = cfg.TerraformComponentType
	}
	return p.stagePendingOwner(path, &previous)
}

func (p *sourcePublication) readRuntimeOwner(data []byte, previous *workdir.WorkdirMetadata) error {
	if err := json.Unmarshal(data, previous); err != nil {
		if !p.repairGeneratedReceipt {
			return fmt.Errorf("%w: invalid workdir owner: %w", errUtils.ErrWorkdirProvision, err)
		}
		// Only forced generated workdirs may recover from a corrupt receipt.
		// The original bytes still go into the rollback journal below.
		return p.replacementOwner(previous)
	}
	return nil
}

func (p *sourcePublication) stagePendingOwner(path string, previous *workdir.WorkdirMetadata) error {
	saved := workdir.MetadataPath(p.backup)
	if err := os.MkdirAll(filepath.Dir(saved), TargetDirPermissions); err != nil {
		return err
	}
	if err := os.Link(path, saved); err != nil {
		return fmt.Errorf("%w: preserve workdir receipt: %w", errUtils.ErrSourceCopyFailed, err)
	}
	owner := &workdir.WorkdirMetadata{Component: previous.Component, ComponentType: previous.ComponentType, Stack: previous.Stack, CreatedAt: previous.CreatedAt, RefreshPending: true}
	if err := p.writePendingOwner(owner); err != nil {
		return err
	}
	p.pendingOwner = owner
	p.journal = append(p.journal, sourceJournalEntry{name: workdirReceipt, existed: true})
	return nil
}

func (p *sourcePublication) replacementOwner(owner *workdir.WorkdirMetadata) error {
	manifest, err := os.Lstat(filepath.Join(p.target, sourceFilesManifest))
	if err != nil {
		return err
	}
	if !manifest.Mode().IsRegular() {
		return errUtils.ErrWorkdirProvision
	}
	if _, err = readSourceInventory(p.target); err != nil {
		return err
	}
	staged, err := workdir.ReadMetadata(p.stage)
	if err != nil {
		return err
	}
	if staged == nil || staged.Component == "" || staged.Stack == "" || staged.ComponentType != cfg.TerraformComponentType {
		return errUtils.ErrWorkdirProvision
	}
	*owner = *staged
	return nil
}

// The publication lock covers this replacement. Do not create metadata lock
// sidecars in a legacy checkout during a transaction that may roll back.
func (p *sourcePublication) writePendingOwner(owner *workdir.WorkdirMetadata) error {
	data, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	return filesystem.NewOSFileSystem().WriteFileAtomic(workdir.MetadataPath(p.target), data, workdir.FilePermissionsStandard)
}

func (p *sourcePublication) install(name string, incoming bool) error {
	dest := filepath.Join(p.target, name)
	if name == workdirReceipt && p.pendingOwner != nil {
		if err := p.rename(filepath.Join(p.stage, name), dest); err != nil {
			return err
		}
		p.journal = append(p.journal, sourceJournalEntry{name: name, installed: true})
		return nil
	}
	if err := p.ensureDirectory(filepath.Dir(dest)); err != nil {
		return err
	}
	item, err := p.backupFile(name)
	if err != nil {
		return err
	}
	p.journal = append(p.journal, item)
	if incoming {
		if err := p.rename(filepath.Join(p.stage, name), dest); err != nil {
			return err
		}
		p.journal[len(p.journal)-1].installed = true
	}
	return nil
}

// Remove the new proof before touching the content it describes. If removal
// fails, leave both the installed tree and recovery journal intact.
func (p *sourcePublication) invalidateInstalledReceipts() error {
	for i := len(p.journal) - 1; i >= 0; i-- {
		item := &p.journal[i]
		if !item.installed || !isPublicationReceipt(item.name) {
			continue
		}
		if item.name == workdirReceipt && p.pendingOwner != nil {
			if err := p.writePendingOwner(p.pendingOwner); err != nil {
				return err
			}
			item.installed = false
			continue
		}
		if err := os.Remove(filepath.Join(p.target, item.name)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("%w: invalidate installed receipt %s: %w", errUtils.ErrSourceCopyFailed, item.name, err)
		}
		item.installed = false
	}
	return nil
}

func isPublicationReceipt(name string) bool {
	return name == sharedReceipt || name == workdirReceipt || name == sourceFilesManifest
}

func (p *sourcePublication) rollback() error {
	if err := p.invalidateInstalledReceipts(); err != nil {
		return err
	}
	var result error
	for i := len(p.journal) - 1; i >= 0; i-- {
		item := p.journal[i]
		if isPublicationReceipt(item.name) {
			continue
		}
		result = errors.Join(result, p.restore(item))
	}
	if result == nil {
		result = p.restoreReceipts()
	}
	return errors.Join(result, p.removeCreated())
}

func (p *sourcePublication) restoreReceipts() error {
	for i := len(p.journal) - 1; i >= 0; i-- {
		item := p.journal[i]
		if isPublicationReceipt(item.name) && item.existed {
			if err := p.restore(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *sourcePublication) restore(item sourceJournalEntry) error {
	dest := filepath.Join(p.target, item.name)
	if item.installed {
		if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if item.existed {
		if err := os.Rename(filepath.Join(p.backup, item.name), dest); err != nil {
			return fmt.Errorf("restore source %s: %w", item.name, err)
		}
	}
	return nil
}

func (p *sourcePublication) removeCreated() error {
	var result error
	for i := len(p.created) - 1; i >= 0; i-- {
		// Remove only empty directories created by this transaction.
		if err := os.Remove(p.created[i]); err != nil && !os.IsNotExist(err) {
			result = errors.Join(result, errUtils.ErrSourceCopyFailed, err)
		}
	}
	return result
}

func (p *sourcePublication) ensureDirectory(dir string) error {
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%w: destination is not a directory: %s", errUtils.ErrSourceCopyFailed, dir)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%w: inspect destination: %w", errUtils.ErrSourceCopyFailed, err)
	}
	if dir != p.target {
		if err := p.ensureDirectory(filepath.Dir(dir)); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, TargetDirPermissions); err != nil {
		return fmt.Errorf("%w: create destination: %w", errUtils.ErrSourceCopyFailed, err)
	}
	p.created = append(p.created, dir)
	return nil
}

func (p *sourcePublication) backupFile(name string) (sourceJournalEntry, error) {
	dest := filepath.Join(p.target, name)
	item := sourceJournalEntry{name: name}
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return item, nil
	}
	if err != nil {
		return item, err
	}
	if info.IsDir() {
		entries, err := os.ReadDir(dest)
		if err != nil {
			return item, err
		}
		if len(entries) != 0 {
			return item, fmt.Errorf("%w: source file conflicts with nonempty directory %s", errUtils.ErrSourceCopyFailed, name)
		}
	}
	saved := filepath.Join(p.backup, name)
	if err := os.MkdirAll(filepath.Dir(saved), TargetDirPermissions); err != nil {
		return item, err
	}
	if err := p.rename(dest, saved); err != nil {
		return item, err
	}
	item.existed = true
	return item, nil
}

func isTerraformPlan(path string) bool {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer archive.Close()
	for _, file := range archive.File {
		if file.Name == "tfplan" {
			return true
		}
	}
	return false
}
