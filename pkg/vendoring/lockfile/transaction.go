package lockfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// PreparedRecord is a receipt built from staged content before any destination is mutated.
type PreparedRecord struct {
	id       string
	artifact Artifact
}

// Materialize copies content and records its receipt under the same mutation locks.
// Once acquired, the transaction finishes even if the caller cancels during copying.
func (r *PreparedRecord) Materialize(ctx context.Context, config *schema.AtmosConfiguration, copyFiles func() error) error {
	defer perf.Track(config, "lockfile.PreparedRecord.Materialize")()
	return WithMutation(ctx, config, func() error {
		// Reject a receipt changed or corrupted by another process before touching targets.
		previous, err := Load(config)
		if err != nil {
			return err
		}
		snapshot, err := snapshotTargets(config, previous, r)
		if err != nil {
			return err
		}
		err = copyFiles()
		if err == nil {
			err = replaceUnlocked(config, r.id, r.artifact)
		}
		if err != nil {
			if restoreErr := snapshot.restore(); restoreErr != nil {
				// Preserve the only recovery copy when the filesystem also rejects rollback.
				return errors.Join(err, fmt.Errorf("restore vendor target (backup retained at %s): %w", snapshot.dir, restoreErr))
			}
		}
		return errors.Join(err, snapshot.close())
	})
}

// mutationLockPaths returns the project-wide mutation lock path and the committed lockfile lock
// path, both canonicalized so different spellings of one location share a lock.
func mutationLockPaths(config *schema.AtmosConfiguration) (projectLock, lockPath string, err error) {
	base, err := projectBase(config)
	if err != nil {
		return "", "", err
	}
	base, err = canonicalPath(base)
	if err != nil {
		return "", "", err
	}
	lockPath, err = canonicalPath(Path(config))
	if err != nil {
		return "", "", err
	}
	return filepath.Join(base, ".atmos", "vendor-mutation.lock"), lockPath + ".lock", nil
}

// WithSharedMutation runs fn while holding shared locks on the same files WithMutation locks
// exclusively, so a read never observes a receipt and its targets mid-transaction. It never
// creates lock files or directories: when the lock files do not exist yet no writer has run, and
// fn runs without locking. If a writer creates them while fn runs, fn runs again under shared locks.
func WithSharedMutation(ctx context.Context, config *schema.AtmosConfiguration, fn func() error) error {
	defer perf.Track(config, "lockfile.WithSharedMutation")()
	if err := ctx.Err(); err != nil {
		return err
	}
	projectLock, lockPath, err := mutationLockPaths(config)
	if err != nil {
		return err
	}
	if !lockFilesExist(projectLock, lockPath) {
		err := fn()
		// A first writer may have created the lock files while fn ran unlocked; fn is read-only, so
		// inspect again under shared locks to see one consistent transaction state.
		if !lockFilesExist(projectLock, lockPath) {
			return err
		}
	}
	return filelock.New(projectLock).WithShared(ctx, func() error {
		return filelock.New(lockPath).WithShared(ctx, fn)
	})
}

// lockFilesExist reports whether every given lock file already exists.
func lockFilesExist(paths ...string) bool {
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return true
}

// WithMutation serializes project writes and lockfile read-modify-write transactions,
// including when different configurations use the same committed lockfile.
// Callbacks must use unlocked helpers and must not acquire these locks again.
func WithMutation(ctx context.Context, config *schema.AtmosConfiguration, fn func() error) error {
	defer perf.Track(config, "lockfile.WithMutation")()
	if err := ctx.Err(); err != nil {
		return err
	}
	projectLock, lockPath, err := mutationLockPaths(config)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(projectLock), directoryMode); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), directoryMode); err != nil {
		return err
	}
	return filelock.New(projectLock).WithExclusive(ctx, func() error {
		return filelock.New(lockPath).WithExclusive(ctx, fn)
	})
}

// canonicalPath resolves symlinks in the existing prefix, including before a lockfile exists.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return "", err
	}
	resolved, err = canonicalPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(abs)), nil
}
