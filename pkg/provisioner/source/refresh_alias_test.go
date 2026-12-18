package source

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestSourceRefreshCancellationWhileWaitingForPublication(t *testing.T) {
	src, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
	refreshWrite(t, src, "main.tf", "# source")
	canonical, err := resolveExistingSymlinks(target)
	require.NoError(t, err)
	lock := filelock.New(provisioner.LockCoordPath(canonical+".source-refresh") + ".lock")
	require.NoError(t, lock.WithExclusive(t.Context(), func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		err := VendorSource(ctx, nil, &schema.VendorComponentSource{Uri: src}, target, WithRuntimePreservation(nil))
		require.ErrorIs(t, err, errUtils.ErrCacheLocked)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NoDirExists(t, target)
		return nil
	}))
	// Cancellation releases only the waiter's claim; a later publisher can recover.
	require.NoError(t, VendorSource(t.Context(), nil, &schema.VendorComponentSource{Uri: src}, target, WithRuntimePreservation(nil)))
	content, err := os.ReadFile(filepath.Join(target, "main.tf"))
	require.NoError(t, err)
	require.Equal(t, "# source", string(content))
}

func TestSourceRefreshSerializesAncestorAliasOwners(t *testing.T) {
	parent := t.TempDir()
	realParent, aliasParent := filepath.Join(parent, "real"), filepath.Join(parent, "alias")
	require.NoError(t, os.Mkdir(realParent, 0o755))
	if err := os.Symlink(realParent, aliasParent); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	firstSource, secondSource := t.TempDir(), t.TempDir()
	refreshWrite(t, firstSource, "main.tf", "# winning source")
	refreshWrite(t, secondSource, "main.tf", "# losing source")
	firstSpec := &schema.VendorComponentSource{Uri: firstSource}
	secondSpec := &schema.VendorComponentSource{Uri: secondSource}
	firstTarget := &Target{Dir: filepath.Join(realParent, "work"), IsWorkdir: true, EnforceOwner: true, Component: "module", Instance: "first"}
	secondTarget := &Target{Dir: filepath.Join(aliasParent, "work"), IsWorkdir: true, EnforceOwner: true, Component: "module", Instance: "second"}

	staged, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	pauseBeforePublication := func(opts *vendorSourceOptions) {
		metadata := opts.metadata
		opts.metadata = func(stage string) error {
			if err := metadata(stage); err != nil {
				return err
			}
			close(staged)
			<-release
			return nil
		}
	}
	firstResult := make(chan error, 1)
	go func() {
		firstResult <- VendorSource(t.Context(), nil, firstSpec, firstTarget.Dir, WithRuntimePreservation(nil), withProvenance(firstTarget, "dev", firstSpec, nil), pauseBeforePublication)
	}()
	select {
	case <-staged:
	case err := <-firstResult:
		t.Fatalf("first source failed before staging: %v", err)
	}
	// The winner still owns the publication lock. The aliased contender must wait
	// for that same lock (and say so), rather than publish into the same tree.
	waiting := make(chan string, 1)
	restoreWarn, restoreDelay := warnSourceRefreshLockWait, sourceRefreshLockWarnAfter
	t.Cleanup(func() { warnSourceRefreshLockWait, sourceRefreshLockWarnAfter = restoreWarn, restoreDelay })
	sourceRefreshLockWarnAfter = time.Millisecond
	warnSourceRefreshLockWait = func(_ context.Context, target string) { waiting <- target }
	secondResult := make(chan error, 1)
	go func() {
		secondResult <- VendorSource(t.Context(), nil, secondSpec, secondTarget.Dir, WithRuntimePreservation(nil), withProvenance(secondTarget, "dev", secondSpec, nil))
	}()
	select {
	case blocked := <-waiting:
		require.Equal(t, secondTarget.Dir, blocked)
	case err := <-secondResult:
		t.Fatalf("aliased contender did not wait for the publication lock: %v", err)
	}
	unblock()
	require.NoError(t, <-firstResult)
	// Once the winner publishes, the contender sees a target owned by another instance.
	require.ErrorIs(t, <-secondResult, errUtils.ErrWorkdirProvision)
	metadata, err := workdir.ReadMetadata(firstTarget.Dir)
	require.NoError(t, err)
	require.Equal(t, "first", metadata.Component)
	content, err := os.ReadFile(filepath.Join(firstTarget.Dir, "main.tf"))
	require.NoError(t, err)
	require.Equal(t, "# winning source", string(content))
	refreshWrite(t, firstTarget.Dir, "terraform.tfstate", `{"version":4,"lineage":"winner","serial":1}`)
	before := refreshFileDigest(t, filepath.Join(firstTarget.Dir, "terraform.tfstate"))
	require.ErrorIs(t, VendorSource(t.Context(), nil, secondSpec, secondTarget.Dir, WithRuntimePreservation(nil), withProvenance(secondTarget, "dev", secondSpec, nil)), errUtils.ErrWorkdirProvision)
	require.Equal(t, before, refreshFileDigest(t, filepath.Join(firstTarget.Dir, "terraform.tfstate")))
	content, err = os.ReadFile(filepath.Join(firstTarget.Dir, "main.tf"))
	require.NoError(t, err)
	require.Equal(t, "# winning source", string(content))
}

func TestWorkdirReuseWaitsForSourcePublication(t *testing.T) {
	dir, err := resolveExistingSymlinks(t.TempDir())
	require.NoError(t, err)
	stamp := time.Unix(100, 0).UTC()
	require.NoError(t, workdir.WriteMetadata(dir, &workdir.WorkdirMetadata{
		Component: "demo", ComponentType: "terraform", Stack: "dev", LastAccessed: stamp, RefreshPending: true,
	}))
	target := &Target{Dir: dir, IsWorkdir: true, kind: "terraform", policy: terraformRuntime}
	params := &ProvisionParams{Stack: "dev", Component: "demo", ComponentConfig: map[string]any{}}
	spec := &schema.VendorComponentSource{Uri: "./local"}
	lock := filelock.New(provisioner.LockCoordPath(dir+".source-refresh") + ".lock")
	require.NoError(t, lock.WithExclusive(t.Context(), func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		err := reuseProvisionedSource(ctx, params, target, spec, provisioner.OutputWriters{})
		require.ErrorIs(t, err, context.DeadlineExceeded, "reuse did not wait for source publication")
		meta, err := workdir.ReadMetadata(dir)
		require.NoError(t, err)
		require.True(t, meta.RefreshPending)
		require.True(t, stamp.Equal(meta.LastAccessed))
		meta.RefreshPending = false
		return workdir.WriteMetadata(dir, meta)
	}))
	require.NoError(t, reuseProvisionedSource(t.Context(), params, target, spec, provisioner.OutputWriters{}))
	meta, err := workdir.ReadMetadata(dir)
	require.NoError(t, err)
	require.False(t, meta.RefreshPending)
	require.True(t, meta.LastAccessed.After(stamp))
}
