package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

const workdirRecovery = "Set aside the entire workdir and any backup, pull into a clean destination and reconcile local edits manually."

// Verified checkout policy checks ownership for generated paths too. A missing receipt can
// indicate an interrupted refresh whose newly installed files are untracked.
func checkCheckoutWorkdir(target *Target, stack string, spec *schema.VendorComponentSource, force bool) (bool, error) {
	if !target.IsWorkdir {
		return false, nil
	}
	owner, err := checkoutWorkdirOwner(target, stack)
	if err != nil || owner == nil {
		return false, err
	}
	return checkCheckoutInventory(target.Dir, owner, spec, force)
}

func checkCheckoutInventory(dir string, owner *workdir.WorkdirMetadata, spec *schema.VendorComponentSource, force bool) (bool, error) {
	inventory, err := os.Lstat(filepath.Join(dir, sourceFilesManifest))
	if err == nil && inventory.Mode().IsRegular() {
		_, err = readSourceInventory(dir)
		if err != nil {
			return false, errors.Join(migrationError(dir), err)
		}
		return false, nil
	}
	if !os.IsNotExist(err) || !sameCheckoutOrigin(owner, spec) {
		return false, migrationError(dir)
	}
	if !force {
		return false, fmt.Errorf("%w: legacy source workdir has no source inventory. Inspect it before running source pull --force. %s", errUtils.ErrSourceProvision, workdirRecovery)
	}
	return true, nil
}

func checkoutWorkdirOwner(target *Target, stack string) (*workdir.WorkdirMetadata, error) {
	if err := checkInterruptedSwap(target.Dir); err != nil {
		return nil, err
	}
	info, err := os.Lstat(target.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, migrationError(target.Dir)
	}
	entries, err := os.ReadDir(target.Dir)
	if err != nil {
		return nil, errors.Join(migrationError(target.Dir), err)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	return readCheckoutOwner(target, stack)
}

// Ownership checks must not create a lock sidecar in an unverified tree.
// The writer publishes metadata by atomic rename under the source lock.
func readCheckoutOwner(target *Target, stack string) (*workdir.WorkdirMetadata, error) {
	if err := checkOwnerPaths(target.Dir); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(workdir.MetadataPath(target.Dir))
	var owner workdir.WorkdirMetadata
	if err != nil || json.Unmarshal(data, &owner) != nil {
		return nil, migrationError(target.Dir)
	}
	if !matchesOwnerKind(target, &owner) || owner.Component == "" || owner.Stack == "" || owner.Component != target.Instance || owner.Stack != stack {
		return nil, migrationError(target.Dir)
	}
	return &owner, nil
}

func sameCheckoutOrigin(owner *workdir.WorkdirMetadata, spec *schema.VendorComponentSource) bool {
	origin := downloader.RedactSource(spec.Uri)
	if origin == "" || sourceSelection(spec) == "" {
		return false
	}
	for _, address := range []string{owner.Source, owner.SourceURI} {
		if address != "" && (downloader.RedactSource(address) != origin || SourceFingerprint(address) == "") {
			return false
		}
	}
	return owner.Source != "" || owner.SourceURI != ""
}

// No downloaded file may assert ownership of either checkout layout.
func rejectCheckoutReceipts(stage string) error {
	for _, name := range []string{sharedReceipt, workdirReceipt, sourceFilesManifest, workdir.WorkdirMetadataFile, workdirReceipt + ".lock", workdir.WorkdirMetadataFile + ".lock"} {
		if err := rejectSourceSymlinkAncestors(stage, name); err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(stage, name)); !os.IsNotExist(err) {
			return fmt.Errorf("%w: reserved source receipt %s", errUtils.ErrSourceCopyFailed, name)
		}
	}
	return nil
}

// Install the entire new tree, leaving even untracked imports in the backup.
// Both renames stay on the destination filesystem under the publication lock.
func (p *sourcePublication) replaceLegacyWorkdir(ctx context.Context) error {
	inventory, err := sourceInventory(p.stage)
	if err != nil {
		return err
	}
	if _, err = prepareSourceReceipts(p.stage, p.target, inventory, nil, map[string]bool{}); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	backup, err := os.MkdirTemp(filepath.Dir(p.target), ".atmos-ansible-backup-")
	if err != nil {
		return errors.Join(migrationError(p.target), err)
	}
	saved := filepath.Join(backup, "checkout")
	// Persist the association before either rename. A crash must not turn
	// a missing checkout into apparent first use.
	marker := migrationMarker(p.target)
	if err = writeMigrationMarker(marker, saved); err != nil {
		_ = os.Remove(backup)
		return errors.Join(migrationError(p.target), err)
	}
	err = p.swapWorkdir(ctx, backup, saved)
	if err != nil {
		if _, statErr := os.Lstat(saved); !os.IsNotExist(statErr) {
			return err
		}
	}
	return errors.Join(err, os.Remove(marker))
}

const (
	migrationMarkerMode     = 0o600
	maxMigrationMarkerBytes = 64 << 10
)

func migrationMarker(dir string) string {
	return filepath.Clean(dir) + ".atmos-source-migration"
}

func writeMigrationMarker(marker, saved string) error {
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, migrationMarkerMode)
	if err != nil {
		return err
	}
	_, err = file.WriteString(saved)
	err = errors.Join(err, file.Sync(), file.Close())
	if err != nil {
		_ = os.Remove(marker)
	}
	return err
}

func checkInterruptedSwap(dir string) error {
	marker := migrationMarker(dir)
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.Join(migrationError(dir), err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxMigrationMarkerBytes {
		return migrationError(dir)
	}
	saved, err := os.ReadFile(marker)
	if err != nil {
		return errors.Join(migrationError(dir), err)
	}
	return fmt.Errorf("%w: interrupted migration, inspect backup %q and reconcile %q before removing %q", migrationError(dir), saved, dir, marker)
}

func (p *sourcePublication) swapWorkdir(ctx context.Context, backup, saved string) error {
	if err := p.rename(p.target, saved); err != nil {
		_ = os.Remove(backup)
		return errors.Join(migrationError(p.target), err)
	}
	err := ctx.Err()
	if err == nil {
		err = p.rename(p.stage, p.target)
	}
	if err != nil {
		if restore := p.rename(saved, p.target); restore != nil {
			return fmt.Errorf("%w: recover the original workdir from %s: %w", migrationError(p.target), saved, errors.Join(err, restore))
		}
		_ = os.Remove(backup)
		return errors.Join(migrationError(p.target), err)
	}
	ui.Warningf("Legacy source workdir replaced. Recover the complete original checkout from %s", saved)
	return nil
}

func checkOwnerPaths(dir string) error {
	if err := rejectSourceSymlinkAncestors(dir, workdirReceipt); err != nil {
		return errors.Join(migrationError(dir), err)
	}
	for _, name := range []string{sharedReceipt, workdir.WorkdirMetadataFile} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return migrationError(dir)
		}
	}
	info, err := os.Lstat(workdir.MetadataPath(dir))
	if err != nil || !info.Mode().IsRegular() {
		return migrationError(dir)
	}
	return nil
}
