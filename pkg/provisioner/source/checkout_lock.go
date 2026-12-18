package source

import (
	"context"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/schema"
)

type checkoutLockKey struct{}

// WithCheckoutLock serializes checkout publication and execution on the
// same checkout. The executor passes the locked context into automatic
// provisioning so it can reuse the lock while preparing that exact target.
func WithCheckoutLock(ctx context.Context, dir string, run func(context.Context) error) error {
	defer perf.Track(nil, "source.WithCheckoutLock")()

	absolute, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	canonical, err := resolveExistingSymlinks(absolute)
	if err != nil {
		return err
	}
	if ctx.Value(checkoutLockKey{}) == canonical {
		return run(ctx)
	}
	lock := filelock.New(provisioner.LockCoordPath(canonical+".ansible-source") + ".lock")
	return lock.WithExclusive(ctx, func() error {
		return run(context.WithValue(ctx, checkoutLockKey{}, canonical))
	})
}

func withTargetLock(ctx context.Context, target *Target, spec *schema.VendorComponentSource, force bool, run func(context.Context) error) error {
	if target.policy != verifiedCheckout {
		return run(ctx)
	}
	return WithCheckoutLock(ctx, target.Dir, func(locked context.Context) error {
		if target.IsWorkdir || sharedSourceIdentifiable(spec.Uri) {
			return run(locked)
		}
		// A literal local directory can disappear after publication. Only a
		// matching receipt permits reuse, never a download or forced refresh.
		if !force && matchesCheckoutPin(target.Dir, spec) && sharedPayloadPresent(target.Dir) {
			return run(locked)
		}
		return errUtils.Build(errUtils.ErrSourceInvalidSpec).
			WithExplanation("Shared checkout sources require recognized, well-formed query parameters").
			WithHint("Check the source selectors or enable provision.workdir.enabled for a fresh isolated workdir").Err()
	})
}

// A receipt or unrelated local file cannot stand in for the downloaded payload.
func sharedPayloadPresent(dir string) bool {
	inventory, err := generationInventory(dir)
	if err != nil || len(inventory.Files) == 0 || !isNonEmptyDir(dir) {
		return false
	}
	for _, name := range inventory.Files {
		if rejectSourceSymlinkAncestors(dir, name) != nil {
			return false
		}
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}
