package imports

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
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
	assert.Len(t, leaseNames(t, baseDir, filepath.Base(usedVersion)), 2, "the lease of the run and of the replacement")

	// The cache still works, and the version goes away once its run ends.
	releaseImporterLeases(running)
	expireLeases(t, baseDir, filepath.Base(usedVersion))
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

func TestSourceVersions_PublishOfRemovedVersionFails(t *testing.T) {
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	require.NoError(t, os.MkdirAll(versions.dir, testDirPerm))
	removed := filepath.Join(versions.dir, sourceVersionPrefix+"2")

	require.ErrorIs(t, versions.publish(removed), errUtils.ErrInvalidRemoteImport)

	assert.NoFileExists(t, versions.pointerPath(), "the pointer must not name a missing version")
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

// TestRemoteImporter_ReplacedVersionIsKeptForAWhile covers a run on another host that read the pointer file
// just before the version was replaced, and has not taken its lease yet.
func TestRemoteImporter_ReplacedVersionIsKeptForAWhile(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	first := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, first, "")
	replaced := currentSourceVersionDir(t, baseDir, testSourceURI)
	releaseImporterLeases(first)
	require.Empty(t, leaseNames(t, baseDir, filepath.Base(replaced)))

	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	assert.DirExists(t, replaced)

	expireLeases(t, baseDir, filepath.Base(replaced))
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	assert.NoDirExists(t, replaced)
}

func TestRemoteImporter_ClearCacheReportsIncompleteCloneOfEndedRun(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	// A run that is still cloning is no error.
	cloning, lease, err := versions.newVersion()
	require.NoError(t, err)
	t.Cleanup(func() { releaseSourceLease(lease) })
	var rev atomic.Int32
	importer := newRevisionImporter(t, baseDir, &rev)
	require.NoError(t, importer.ClearCache())
	assert.DirExists(t, cloning)
	assert.FileExists(t, lease)

	// A clone without a file lock, but with a recent lease: its run ended, or is on another host.
	ended := filepath.Join(versions.dir, sourceVersionPrefix+"ended")
	require.NoError(t, os.MkdirAll(ended, testDirPerm))
	require.NoError(t, versions.addReplacedLease(filepath.Base(ended)))
	require.ErrorIs(t, importer.ClearCache(), errUtils.ErrClearCache)
	assert.DirExists(t, ended)

	expireLeases(t, baseDir, filepath.Base(ended))
	require.NoError(t, importer.ClearCache())
	assert.NoDirExists(t, ended)
	assert.DirExists(t, cloning)
}

func TestSourceVersions_ReportsWhatCannotBeChecked(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions are not enforced for this user or OS")
	}
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	version, lease, err := versions.newVersion()
	require.NoError(t, err)
	t.Cleanup(func() { releaseSourceLease(lease) })
	require.NoError(t, writeSourceMetadata(version, testSourceURI))
	require.NoError(t, os.Chmod(version, 0o000))
	t.Cleanup(func() { _ = os.Chmod(version, testDirPerm) })

	// An unreadable version is not reported as removed.
	err = versions.publish(version)
	require.ErrorIs(t, err, os.ErrPermission)
	require.NotErrorIs(t, err, errUtils.ErrInvalidRemoteImport)
	dir, _, err := versions.leaseVersion(filepath.Base(version))
	require.ErrorIs(t, err, os.ErrPermission)
	assert.Empty(t, dir)
	require.NoError(t, versions.publishAndCleanup(version), "the run uses the version alone")
	require.ErrorIs(t, versions.clear(), os.ErrPermission)
}
