package terraform

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func TestReadbackRequiresStableSourceAndOwnership(t *testing.T) {
	ctx := t.Context()
	data := []byte("reviewed")
	target := Target{Key: "state", Name: "demo", Fingerprint: digest(data), Selection: adoption.Selection{ID: "ws-a"}}
	p := Plan{Project: "demo", Targets: []Target{target}}
	ev := &adoption.Evidence{}
	r := Run{Base: t.TempDir(), Fetch: func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return ev, nil }}
	r.Store.Read = func(context.Context, string) ([]byte, error) { return data, nil }
	require.ErrorIs(t, p.readback(ctx, &r, &target, []byte("other")), ErrVerify)
	require.ErrorIs(t, p.readback(ctx, &r, &target, data), ErrChanged)
	require.ErrorIs(t, p.finishTransfer(ctx, &r, nil), ErrChanged)
	require.Equal(t, "ws-a", r.Current)
	require.ErrorIs(t, p.install(ctx, &r, map[string][]byte{"state": data}), ErrChanged)
	ev.Digest = target.Fingerprint
	p.Destination.Final = true
	require.ErrorIs(t, p.readback(ctx, &r, &target, data), ErrExclusive)
	require.ErrorIs(t, p.installTargets(ctx, &r, nil), ErrExclusive)
	p.Destination.Final = false
	p.Project = "../../../../escape"
	require.ErrorIs(t, p.verifyExisting(ctx, &r, &target, data), ErrCollision)
	require.ErrorIs(t, p.commit(ctx, &r, &target, data), ErrCollision)
	p.Files = map[string]string{"../outside": "bad"}
	require.ErrorIs(t, p.finishTransfer(ctx, &r, nil), ErrCollision)
}

func TestMigrationLockAndInvalidStorage(t *testing.T) {
	base := t.TempDir()
	p := Plan{Digest: "approved", Targets: []Target{{Key: "state"}}}
	r := Run{Base: base, Approve: p.Digest}
	require.NoError(t, os.MkdirAll(filepath.Join(base, ".atmos", "migrations"), 0o700))
	lock := filelock.New(filepath.Join(base, ".atmos", "migrations", "adoption.lock"))
	release, ok, err := lock.TryExclusive()
	require.NoError(t, err)
	require.True(t, ok)
	defer release()
	require.ErrorIs(t, p.Execute(t.Context(), &r), ErrLocked)
	_, err = readBounded(iotest.ErrReader(os.ErrPermission))
	require.ErrorIs(t, err, ErrStorage)
	require.Error(t, createFile(base, ".atmos/migrations/adoption.lock/nested", nil))
}

func TestRetryRejectsAmbiguousSibling(t *testing.T) {
	p := Plan{Targets: []Target{{Directory: "api", Stack: "stage"}}}
	unit := adoption.Selection{ID: "ws-b", Kind: workspaceUnit, Revision: "sv-b"}
	m := Mapping{Unit: "ws-b", Directory: "worker", Stack: "stage"}
	s := Selection{Retry: []string{"ws-a"}, Inputs: []Mapping{m}}
	require.ErrorIs(t, p.reviewSiblings(nil, &s), ErrInputs)
	require.ErrorIs(t, p.reviewSiblings([]adoption.Selection{unit, unit}, &s), ErrInputs)
	s.Inputs[0].Directory = "api"
	require.ErrorIs(t, p.reviewSiblings([]adoption.Selection{unit}, &s), ErrInputs)
	m.Component = "wrong-kind"
	require.ErrorIs(t, p.reviewSibling([]adoption.Selection{unit}, &m), ErrInputs)
}

func TestCorroborationInterrupted(t *testing.T) {
	ctx := t.Context()
	raw := []byte(`{"lineage":"fixture","serial":1}`)
	ev := &adoption.Evidence{Snapshot: raw, Digest: digest(raw), State: &adoption.StateVersion{Serial: 1}}
	q := &adoption.Request{}
	pull := func(context.Context, *adoption.Request) ([]byte, error) { return raw, nil }
	fetch := func(_ context.Context, req *adoption.Request) (*adoption.Evidence, error) {
		if req.IncludeSnapshot {
			return ev, nil
		}
		return nil, context.Canceled
	}
	_, err := corroborate(ctx, fetch, pull, q, ev)
	require.ErrorIs(t, err, context.Canceled)
	_, err = corroborate(ctx, fetch, pull, q, &adoption.Evidence{})
	require.ErrorIs(t, err, ErrChanged)
	_, err = corroborate(ctx, func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return nil, context.Canceled }, pull, q, ev)
	require.ErrorIs(t, err, context.Canceled)
	for _, bad := range []string{"[", "[]"} {
		require.False(t, sameStateJSON(raw, []byte(bad), 1))
	}
	var out snapshotOutput
	n, err := out.Write(make([]byte, protocol.MaxSize+1))
	require.ErrorIs(t, err, ErrTooLarge)
	require.Zero(t, n)
}

func TestSourceConnectionDiscoveryFailures(t *testing.T) {
	dir := t.TempDir()
	require.False(t, hasHCPCloudBlock(filepath.Join(dir, "absent")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte("locals {}"), 0o600))
	require.False(t, hasHCPCloudBlock(dir))
}

func TestCheckpointRejectsRecursiveHistoryAndUnsafePaths(t *testing.T) {
	base := t.TempDir()
	require.False(t, hasOnlyGuidedReviewFiles(base))
	s := &Session{Phase: "replacing", Previous: &Session{Previous: &Session{}}}
	require.False(t, s.validReplacement())
	s.Previous = s
	require.Error(t, s.Save(base))
	require.Error(t, s.ArchiveEvaluation(base))
	require.NoError(t, os.MkdirAll(filepath.Join(base, sessionPath), 0o700))
	_, err := LoadSession(base)
	require.ErrorIs(t, err, ErrCollision)
	require.False(t, hasOnlyGuidedReviewFiles(base))
}

func TestOriginalCopyRejectsUnsafeChanges(t *testing.T) {
	base := t.TempDir()
	src, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte("terraform {}"), 0o600))
	staged, err := stageOriginal(src, false)
	require.NoError(t, err)
	require.ErrorIs(t, staged.checkCopy(filepath.Join(base, "missing"), true), ErrCollision)
	require.False(t, separateRoot(base, &Original{Path: src, Directory: "../escape"}))
	require.False(t, separateRoot(filepath.Join(base, "absent"), &Original{Path: src, Directory: "app"}))
	p := Plan{staged: map[string]*stagedRoot{"app": staged}}
	require.NoError(t, p.publishOriginals(base))
	dest := filepath.Join(base, "components", "terraform", "app")
	require.NoError(t, os.MkdirAll(filepath.Join(dest, ".terraform"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dest, ".terraform", "runtime"), nil, 0o600))
	require.NoError(t, staged.checkCopy(dest, true))
	require.NoError(t, os.WriteFile(filepath.Join(dest, "extra.tf"), nil, 0o600))
	require.ErrorIs(t, p.publishOriginals(base), ErrCollision)
	require.ErrorIs(t, staged.check(base, "../../../escape", true), ErrCollision)
	p.staged = map[string]*stagedRoot{"../../../escape": staged}
	require.ErrorIs(t, p.publishOriginals(base), ErrCollision)
}

func TestConfigurationAndArchiveBoundaries(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, createFile(base, "components/terraform/app/main.tf", []byte("terraform {}")))
	unit := adoption.Selection{ID: "ws-a"}
	p := Plan{Targets: []Target{{Selection: unit, Directory: "app"}, {Selection: unit, Method: archiveMethod}}}
	p.setDefaultMethods()
	require.Equal(t, archiveMethod, p.Targets[1].Method)
	require.NoError(t, p.loadConfigurations(base))
	require.NotEmpty(t, p.Targets[0].ConfigurationDigest)
	require.Empty(t, p.Targets[1].ConfigurationDigest)
	_, err := p.findTarget(&Mapping{Unit: unit.ID})
	require.ErrorIs(t, err, ErrInputs)
	require.False(t, safeConfiguration("main.tf", []byte("module {}")))
	_, err = readPrivate(filepath.Join(base, "absent"), nil, 1)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestUnsafeMigrationPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privilege is not required on Windows")
	}
	base := t.TempDir()
	other := t.TempDir()
	require.NoError(t, os.Symlink(other, filepath.Join(base, ".atmos")))
	s := &Session{}
	require.ErrorIs(t, s.Save(base), ErrCollision)
	_, err := LoadSession(base)
	require.ErrorIs(t, err, ErrCollision)
	require.False(t, hasOnlyGuidedReviewFiles(base))
	p := Plan{Digest: "approved", Targets: []Target{{Key: "state"}}}
	require.ErrorIs(t, p.Execute(t.Context(), &Run{Base: base, Approve: p.Digest}), ErrCollision)
	require.NoDirExists(t, filepath.Join(other, "migrations"))
	require.NoError(t, createFile(base, "components/terraform/app/main.tf", []byte("terraform {}")))
	require.NoError(t, os.Symlink(other, filepath.Join(base, "components", "terraform", "app", "child")))
	_, _, err = configuration(base, "app")
	require.ErrorIs(t, err, errConfiguration)
}
