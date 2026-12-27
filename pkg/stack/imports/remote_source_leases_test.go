package imports

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// newImporterForTest creates an importer that releases its leases when the test ends. A lease holds an open
// file, which Windows does not let the removal of the test's temp directory delete.
func newImporterForTest(t *testing.T, atmosConfig *schema.AtmosConfiguration, opts ...RemoteImporterOption) (*RemoteImporter, error) {
	t.Helper()
	importer, err := NewRemoteImporter(atmosConfig, opts...)
	if err == nil {
		t.Cleanup(func() { releaseImporterLeases(importer) })
	}
	return importer, err
}

// expireLeases makes every lease on version look as if its run last refreshed it before the lease
// lifetime, as when the whole run was suspended.
func expireLeases(t *testing.T, baseDir, version string) {
	t.Helper()
	names := leaseNames(t, baseDir, version)
	require.NotEmpty(t, names, "the version must have a lease to expire")
	for _, name := range names {
		setModTime(t, filepath.Join(newSourceVersions(baseDir, testSourceURI).leaseDir(version), name), sourceLeaseLifetime+time.Hour)
	}
}

// startRunHoldingCurrentVersion starts another process that uses the current version until stop is called,
// and returns the directory of that version.
func startRunHoldingCurrentVersion(t *testing.T, baseDir string) (dir string, stop func()) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe)
	cmd.Dir = baseDir
	cmd.Env = append(os.Environ(), testEnvHoldLease+"=1")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())

	var waited atomic.Bool
	stop = func() {
		if waited.CompareAndSwap(false, true) {
			_ = stdin.Close()
			assert.NoError(t, cmd.Wait())
		}
	}
	t.Cleanup(stop)

	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	return strings.TrimSpace(line), stop
}

func TestRemoteImporter_VersionOfSuspendedRunIsKept(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	first := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, first, "1h")
	heldDir, stop := startRunHoldingCurrentVersion(t, baseDir)
	releaseImporterLeases(first)
	version := filepath.Base(heldDir)

	// The run was suspended for longer than the lease lifetime while other runs refreshed the source.
	expireLeases(t, baseDir, version)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	assert.Equal(t, revisionContent(1), readFileString(t, filepath.Join(heldDir, "stacks", "a.yaml")),
		"a run that can resume must keep the version it resolved")

	// Once that process is gone, the expired lease no longer protects the version.
	stop()
	expireLeases(t, baseDir, version)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	assert.NoDirExists(t, heldDir)
}

func TestRemoteImporter_ClearCacheKeepsVersionsOtherRunsUse(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	running := newRevisionImporter(t, baseDir, &rev)
	usedPath := resolveRemoteMode(t, running, "")
	usedVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	clearing := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, clearing, "")
	ownVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	versions := newSourceVersions(baseDir, testSourceURI)
	plainFile := filepath.Join(baseDir, "download.yaml")
	require.NoError(t, os.WriteFile(plainFile, []byte("x"), testFilePerm))

	require.NoError(t, clearing.ClearCache())

	assert.NoFileExists(t, plainFile)
	assert.NoDirExists(t, ownVersion, "the version of the clearing run is no longer used")
	assert.NoFileExists(t, versions.pointerPath(), "no cleared version may be reused across runs")
	assert.FileExists(t, filepath.Join(versions.dir, sourceLockName))
	assert.Equal(t, revisionContent(1), readFileString(t, usedPath))
	assert.FileExists(t, filepath.Join(usedVersion, sourceReadyFileName))
	assert.Len(t, leaseNames(t, baseDir, filepath.Base(usedVersion)), 1)

	// The cache still works, and the version goes away once its run ends.
	releaseImporterLeases(running)
	resolveRemoteMode(t, clearing, "")
	assert.Equal(t, int32(3), rev.Load())
	assert.NoDirExists(t, usedVersion)
}

func TestSourceVersions_RemovedVersionIsNotPublished(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	// A run completes a version, but stops before it publishes it.
	paused, lease, err := versions.newVersion()
	require.NoError(t, err)
	t.Cleanup(func() { releaseSourceLease(lease) })
	require.NoError(t, writeSourceMetadata(paused, testSourceURI))
	// Another run publishes a newer version and ends, and the unpublished one is removed.
	var rev atomic.Int32
	other := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, other, "1h")
	releaseImporterLeases(other)
	replacement := currentSourceVersionDir(t, baseDir, testSourceURI)
	require.NoError(t, os.RemoveAll(paused))

	err = versions.publishAndCleanup(paused)

	require.ErrorIs(t, err, errUtils.ErrInvalidRemoteImport)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Equal(t, replacement, currentSourceVersionDir(t, baseDir, testSourceURI))
	assert.DirExists(t, replacement, "the version another run published must stay available")
}

func TestClearSourceVersions(t *testing.T) {
	require.NoError(t, clearSourceVersions(filepath.Join(t.TempDir(), "missing")))

	// Every source is cleared even when one of them cannot be.
	baseDir := t.TempDir()
	blocked := newSourceVersions(baseDir, "git::https://example.com/acme/a.git")
	require.NoError(t, os.MkdirAll(filepath.Join(blocked.pointerPath(), "blocker"), testDirPerm))
	other := newSourceVersions(baseDir, testSourceURI)
	version := filepath.Join(other.dir, sourceVersionPrefix+"1")
	require.NoError(t, os.MkdirAll(version, testDirPerm))
	require.NoError(t, writeSourceMetadata(version, testSourceURI))
	require.NoError(t, other.publish(version))

	require.Error(t, clearSourceVersions(baseDir))

	assert.NoDirExists(t, version)
	assert.NoFileExists(t, other.pointerPath())
}

// The next tests put the cache in the state that another process leaves when it does not share the file locks
// of this one and acts between two steps of this process.

func TestSourceVersions_PublishOfRemovedVersionRestoresPointer(t *testing.T) {
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	makeComplete := func(name string) {
		require.NoError(t, os.MkdirAll(filepath.Join(versions.dir, name), testDirPerm))
		require.NoError(t, writeSourceMetadata(filepath.Join(versions.dir, name), testSourceURI))
	}
	removed := filepath.Join(versions.dir, sourceVersionPrefix+"3")
	require.NoError(t, os.MkdirAll(versions.dir, testDirPerm))

	// Without another version, no version is current.
	require.ErrorIs(t, versions.publish(removed), errUtils.ErrInvalidRemoteImport)
	assert.NoFileExists(t, versions.pointerPath())

	// The newest complete version becomes current; an incomplete one never does.
	makeComplete(sourceVersionPrefix + "1")
	makeComplete(sourceVersionPrefix + "2")
	require.NoError(t, os.MkdirAll(filepath.Join(versions.dir, sourceVersionPrefix+"4"), testDirPerm))
	require.ErrorIs(t, versions.publish(removed), errUtils.ErrInvalidRemoteImport)
	name, ok := versions.currentName()
	require.True(t, ok)
	assert.Equal(t, sourceVersionPrefix+"2", name)
}

func TestSourceVersions_LeaseOnRemovedVersionIsNotUsed(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	name := sourceVersionPrefix + "1"

	dir, lease, err := versions.leaseVersion(name)

	require.NoError(t, err)
	assert.Empty(t, dir, "a version that was removed must not be returned")
	assert.Empty(t, lease)
	assert.Empty(t, leaseNames(t, baseDir, name))
}

func TestSourceVersions_RetireKeepsVersionLeasedMeanwhile(t *testing.T) {
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	name := sourceVersionPrefix + "1"
	version := filepath.Join(versions.dir, name)
	require.NoError(t, os.MkdirAll(version, testDirPerm))
	require.NoError(t, os.MkdirAll(versions.leaseDir(name), testDirPerm))
	lease := filepath.Join(versions.leaseDir(name), sourceLeasePrefix+"other")
	require.NoError(t, os.WriteFile(lease, nil, testFilePerm))

	versions.retireVersion(name)
	assert.DirExists(t, version)
	assert.FileExists(t, lease)

	require.NoError(t, os.Remove(lease))
	versions.retireVersion(name)
	assert.NoDirExists(t, version)
	assert.NoDirExists(t, versions.leaseDir(name))
}

func TestRemoteImporter_ClearCacheRemovesIncompleteCloneOfEndedRun(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	// A run that ended during its clone: the lease is recent, but no process holds its file lock.
	ended := filepath.Join(versions.dir, sourceVersionPrefix+"ended")
	require.NoError(t, os.MkdirAll(ended, testDirPerm))
	endedLeases := versions.leaseDir(filepath.Base(ended))
	require.NoError(t, os.MkdirAll(endedLeases, testDirPerm))
	require.NoError(t, os.WriteFile(filepath.Join(endedLeases, sourceLeasePrefix+"1"), nil, testFilePerm))
	// A run that is still cloning.
	cloning, lease, err := versions.newVersion()
	require.NoError(t, err)
	t.Cleanup(func() { releaseSourceLease(lease) })

	var rev atomic.Int32
	require.NoError(t, newRevisionImporter(t, baseDir, &rev).ClearCache())

	assert.NoDirExists(t, ended)
	assert.NoDirExists(t, endedLeases)
	assert.DirExists(t, cloning)
	assert.FileExists(t, lease)
}
