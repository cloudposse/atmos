package source

import (
	"context"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
)

type playbookLockKey struct{}

// WithPlaybookSourceLock serializes Ansible publication and execution on the
// same checkout. The executor passes the locked context into automatic
// provisioning so it can reuse the lock while preparing that exact target.
func WithPlaybookSourceLock(ctx context.Context, dir string, run func(context.Context) error) error {
	defer perf.Track(nil, "source.WithPlaybookSourceLock")()

	absolute, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	canonical, err := resolveExistingSymlinks(absolute)
	if err != nil {
		return err
	}
	if ctx.Value(playbookLockKey{}) == canonical {
		return run(ctx)
	}
	lock := filelock.New(provisioner.LockCoordPath(canonical+".ansible-source") + ".lock")
	return lock.WithExclusive(ctx, func() error {
		return run(context.WithValue(ctx, playbookLockKey{}, canonical))
	})
}

func withTargetLock(ctx context.Context, kind string, target *Target, uri string, run func(context.Context) error) error {
	if kind != cfg.AnsibleComponentType {
		return run(ctx)
	}
	// A receipt with no verifiable identity could never authorize reuse.
	// Reject it before either automatic provisioning or an explicit forced pull.
	if !target.IsWorkdir && SourceFingerprint(uri) == "" {
		return errUtils.Build(errUtils.ErrSourceInvalidSpec).
			WithExplanation("Shared Ansible sources require recognized, well-formed query parameters").
			WithHint("Check the source selectors or enable provision.workdir.enabled for a fresh isolated workdir").Err()
	}
	return WithPlaybookSourceLock(ctx, target.Dir, run)
}
