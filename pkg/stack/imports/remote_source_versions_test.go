package imports

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	versionTestImportURI = "git::https://example.com/acme/infrastructure.git//stacks/a.yaml?ref=main"
	versionTestStaleAge  = 2 * time.Hour
)

// currentSourceVersionDir returns the version directory the pointer file of uri names.
func currentSourceVersionDir(t *testing.T, baseDir, uri string) string {
	t.Helper()
	versions := newSourceVersions(baseDir, uri)
	name, ok := versions.currentName()
	require.True(t, ok, "the pointer file of %s must name a version", uri)
	return filepath.Join(versions.dir, name)
}

// sourceVersionNames returns the names of the version directories cached for uri.
func sourceVersionNames(t *testing.T, baseDir, uri string) []string {
	t.Helper()
	entries, err := os.ReadDir(sourceClonesDir(baseDir, uri))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), sourceVersionPrefix) {
			names = append(names, entry.Name())
		}
	}
	return names
}

// revisionContent is the content of stacks/a.yaml in the clone made by the rev-th fetch.
func revisionContent(rev int32) string {
	return fmt.Sprintf("vars:\n  rev: %d\n", rev)
}

// newRevisionFetchMock returns a mock downloader whose directory Fetch writes stacks/a.yaml with the
// number of the fetch, so each refresh of the source has different content. Importers that share rev
// behave like Atmos processes that clone the same source at different times.
func newRevisionFetchMock(t *testing.T, rev *atomic.Int32) *downloader.MockFileDownloader {
	t.Helper()
	md := downloader.NewMockFileDownloader(gomock.NewController(t))
	md.EXPECT().
		Fetch(testSourceURI, gomock.Any(), downloader.ClientModeDir, gomock.Any()).
		DoAndReturn(func(_ string, dest string, _ downloader.ClientMode, _ time.Duration) error {
			n := rev.Add(1)
			stacksDir := filepath.Join(dest, "stacks")
			if err := os.MkdirAll(stacksDir, testDirPerm); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(stacksDir, "a.yaml"), []byte(revisionContent(n)), testFilePerm)
		}).
		AnyTimes()
	return md
}

func newRevisionImporter(t *testing.T, baseDir string, rev *atomic.Int32) *RemoteImporter {
	t.Helper()
	testCache, err := cache.NewFileCache("test", cache.WithBaseDir(baseDir))
	require.NoError(t, err)
	importer, err := NewRemoteImporter(&schema.AtmosConfiguration{}, WithCache(testCache), WithDownloader(newRevisionFetchMock(t, rev)))
	require.NoError(t, err)
	return importer
}

// resolveRemoteMode resolves versionTestImportURI with nested_imports: remote, which returns paths inside
// the cached clone, and returns the single matched path.
func resolveRemoteMode(t *testing.T, importer *RemoteImporter, ttl string) string {
	t.Helper()
	matches, err := importer.resolveNested(versionTestImportURI, schema.StackImportNestedImportsRemote, ttl)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	return matches[0].Path
}

// clearMatchCache drops the resolved matches of importer, so the next resolve looks up the source again
// while the run keeps its pinned versions.
func clearMatchCache(importer *RemoteImporter) {
	importer.memMu.Lock()
	importer.matchCache = make(map[string][]RemoteImportMatch)
	importer.memMu.Unlock()
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// leaseNames returns the names of the lease files on version.
func leaseNames(t *testing.T, baseDir, version string) []string {
	t.Helper()
	entries, err := os.ReadDir(newSourceVersions(baseDir, testSourceURI).leaseDir(version))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// releaseImporterLeases releases the leases of importer, as the end of its run does.
func releaseImporterLeases(importer *RemoteImporter) {
	importer.sourceMu.Lock()
	importer.releaseSourceLeases()
	importer.sourceMu.Unlock()
}

// overrideLeaseHolderAlive replaces the check of lease holders for the test.
func overrideLeaseHolderAlive(t *testing.T, alive func(pid int) bool) {
	t.Helper()
	previous := sourceLeaseHolderAlive
	sourceLeaseHolderAlive = alive
	t.Cleanup(func() { sourceLeaseHolderAlive = previous })
}

// setModTime sets the modification time of path to age in the past.
func setModTime(t *testing.T, path string, age time.Duration) {
	t.Helper()
	past := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(path, past, past))
}

func TestRemoteImporter_PinnedVersionSurvivesRefreshByAnotherImporter(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	first := newRevisionImporter(t, baseDir, &rev)
	second := newRevisionImporter(t, baseDir, &rev)

	firstPath := resolveRemoteMode(t, first, "")
	require.Equal(t, revisionContent(1), readFileString(t, firstPath))

	// Another process refreshes the same source while the first one still reads its files.
	secondPath := resolveRemoteMode(t, second, "")
	assert.Equal(t, revisionContent(2), readFileString(t, secondPath))
	assert.NotEqual(t, firstPath, secondPath)

	assert.Equal(t, revisionContent(1), readFileString(t, firstPath), "the first run's files must keep their content")
	// The first run keeps reading the version it resolved.
	clearMatchCache(first)
	assert.Equal(t, firstPath, resolveRemoteMode(t, first, ""))
	assert.Equal(t, int32(2), rev.Load())
}

func TestRemoteImporter_CurrentPointsToNewestCompleteVersion(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	secondPath := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	current := currentSourceVersionDir(t, baseDir, testSourceURI)
	assert.True(t, strings.HasPrefix(secondPath, current+string(filepath.Separator)), "current must name the newest version")
	_, err := readSourceMetadata(current)
	require.NoError(t, err, "the current version must be complete")

	// A failed refresh leaves the pointer and the published versions alone and removes its own version.
	md := downloader.NewMockFileDownloader(gomock.NewController(t))
	md.EXPECT().
		Fetch(testSourceURI, gomock.Any(), downloader.ClientModeDir, gomock.Any()).
		DoAndReturn(func(_ string, dest string, _ downloader.ClientMode, _ time.Duration) error {
			require.NoError(t, os.WriteFile(filepath.Join(dest, "partial"), []byte("x"), testFilePerm))
			return assert.AnError
		})
	testCache, err := cache.NewFileCache("test", cache.WithBaseDir(baseDir))
	require.NoError(t, err)
	failing, err := NewRemoteImporter(&schema.AtmosConfiguration{}, WithCache(testCache), WithDownloader(md))
	require.NoError(t, err)
	_, err = failing.resolveNested(versionTestImportURI, schema.StackImportNestedImportsRemote, "")
	require.Error(t, err)

	assert.Equal(t, current, currentSourceVersionDir(t, baseDir, testSourceURI))
	assert.Len(t, sourceVersionNames(t, baseDir, testSourceURI), 2, "the failed version must be removed")
}

func TestRemoteImporter_IncompleteCurrentVersionIsNotReused(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	incomplete, lease, err := versions.newVersion()
	require.NoError(t, err)
	releaseSourceLease(lease)
	require.NoError(t, versions.publish(incomplete))

	var rev atomic.Int32
	path := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")

	assert.Equal(t, int32(1), rev.Load(), "a version without a ready marker must not be reused")
	assert.False(t, strings.HasPrefix(path, incomplete+string(filepath.Separator)))
	assert.NotEqual(t, incomplete, currentSourceVersionDir(t, baseDir, testSourceURI))
}

func TestRemoteImporter_TTLReuseReadsCurrentVersion(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32

	first := newRevisionImporter(t, baseDir, &rev)
	firstPath := resolveRemoteMode(t, first, "1h")
	firstVersion := currentSourceVersionDir(t, baseDir, testSourceURI)

	// A later run within the TTL reads the current version and takes a lease on it.
	second := newRevisionImporter(t, baseDir, &rev)
	reusedPath := resolveRemoteMode(t, second, "1h")
	assert.Equal(t, firstPath, reusedPath)
	assert.Equal(t, int32(1), rev.Load())
	assert.Len(t, leaseNames(t, baseDir, filepath.Base(firstVersion)), 2, "each run must hold a lease")

	// After the TTL expires, a run fetches and publishes a new version. The old one is kept while the
	// runs that use it hold their leases, and removed by a later refresh once they are released.
	backdateSourceMetadata(t, firstVersion, versionTestStaleAge)
	expiredPath := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	assert.Equal(t, int32(2), rev.Load())
	assert.Equal(t, revisionContent(2), readFileString(t, expiredPath))
	assert.NotEqual(t, firstVersion, currentSourceVersionDir(t, baseDir, testSourceURI))
	assert.Equal(t, revisionContent(1), readFileString(t, firstPath))

	releaseImporterLeases(first)
	releaseImporterLeases(second)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	assert.NoDirExists(t, firstVersion)
}

func TestSourceVersions_RetireUnused(t *testing.T) {
	deadPID := os.Getpid() + 1
	overrideLeaseHolderAlive(t, func(pid int) bool { return pid != deadPID })

	versions := newSourceVersions(t.TempDir(), testSourceURI)
	makeVersion := func(name string, complete bool) string {
		path := filepath.Join(versions.dir, name)
		require.NoError(t, os.MkdirAll(path, testDirPerm))
		if complete {
			require.NoError(t, writeSourceMetadata(path, testSourceURI))
		}
		// Age does not matter: only leases keep a version.
		setModTime(t, path, versionTestStaleAge)
		return path
	}
	writeLease := func(version string, pid int) string {
		dir := versions.leaseDir(version)
		require.NoError(t, os.MkdirAll(dir, testDirPerm))
		path := filepath.Join(dir, fmt.Sprintf("%s-%d-lease", sourceLeaseNamespace(), pid))
		require.NoError(t, os.WriteFile(path, nil, testFilePerm))
		return path
	}
	current := makeVersion(sourceVersionPrefix+"current", true)
	require.NoError(t, versions.publish(current))
	deadOnCurrent := writeLease(filepath.Base(current), deadPID)
	leased := makeVersion(sourceVersionPrefix+"leased", true)
	liveLease := writeLease(filepath.Base(leased), os.Getpid())
	deadLease := writeLease(filepath.Base(leased), deadPID)
	unfinishedLeased := makeVersion(sourceVersionPrefix+"unfinished-leased", false)
	writeLease(filepath.Base(unfinishedLeased), os.Getpid())
	finished := makeVersion(sourceVersionPrefix+"finished", true)
	finishedLease := writeLease(filepath.Base(finished), deadPID)
	unleased := makeVersion(sourceVersionPrefix+"unleased", true)
	abandoned := makeVersion(sourceVersionPrefix+"abandoned", false)
	unrelated := makeVersion("unrelated", false)
	orphanLeases := filepath.Dir(writeLease(sourceVersionPrefix+"gone", os.Getpid()))
	pointerTemp := filepath.Join(versions.dir, sourcePointerTempPrefix+"old.tmp")
	require.NoError(t, os.WriteFile(pointerTemp, []byte("x"), testFilePerm))

	versions.retireUnused()
	versions.emptyTrash()

	for _, kept := range []string{current, leased, unfinishedLeased, unrelated} {
		assert.DirExists(t, kept)
	}
	for _, removed := range []string{finished, unleased, abandoned, orphanLeases} {
		assert.NoDirExists(t, removed)
	}
	assert.FileExists(t, versions.pointerPath())
	assert.FileExists(t, liveLease)
	assert.NoFileExists(t, deadLease, "the lease of an exited process must be removed")
	assert.NoFileExists(t, deadOnCurrent, "the lease of an exited process on the current version must be removed")
	assert.NoFileExists(t, finishedLease)
	assert.NoFileExists(t, pointerTemp)
	entries, err := os.ReadDir(versions.dir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.False(t, strings.HasPrefix(entry.Name(), sourceTrashPrefix), "the trash must be emptied")
	}
}

func TestRemoteImporter_RefreshRemovesVersionsOfFinishedRuns(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	finished := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, finished, "")
	finishedVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	runningVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	// The version of a run that is still going is kept however old it is.
	setModTime(t, runningVersion, versionTestStaleAge)
	releaseImporterLeases(finished)

	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	assert.NoDirExists(t, finishedVersion, "the version of a finished run must be removed")
	assert.DirExists(t, runningVersion, "the version of a running run must be kept")
	assert.Len(t, sourceVersionNames(t, baseDir, testSourceURI), 2)
}

func TestRemoteImporter_LeaseTakenBeforeRefreshKeepsVersion(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	first := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, first, "1h")
	versions := newSourceVersions(baseDir, testSourceURI)

	// A run takes the current version just before another process publishes a newer one and cleans up.
	readerDir, readerLease, err := versions.acquireCurrent("1h")
	require.NoError(t, err)
	require.NotEmpty(t, readerDir)
	releaseImporterLeases(first)
	backdateSourceMetadata(t, readerDir, versionTestStaleAge)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")

	assert.NotEqual(t, readerDir, currentSourceVersionDir(t, baseDir, testSourceURI))
	assert.DirExists(t, readerDir, "a version leased before the refresh must be kept")

	// Once the run releases its lease, the next refresh removes the version.
	releaseSourceLease(readerLease)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	assert.NoDirExists(t, readerDir)
}

func TestSourceVersions_TakingAVersionWaitsForTheLock(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	versions := newSourceVersions(baseDir, testSourceURI)
	sourceLockTimeout = 50 * time.Millisecond
	t.Cleanup(func() { sourceLockTimeout = time.Minute })

	// While another process holds the lock, for example to remove versions, no version is taken.
	release, err := filelock.New(filepath.Join(versions.dir, sourceLockName)).Exclusive(t.Context())
	require.NoError(t, err)
	_, _, err = versions.acquireCurrent("1h")
	require.ErrorIs(t, err, filelock.ErrAcquire)
	_, err = newRevisionImporter(t, baseDir, &rev).resolveNested(versionTestImportURI, schema.StackImportNestedImportsRemote, "1h")
	require.ErrorIs(t, err, filelock.ErrAcquire)
	release()

	dir, lease, err := versions.acquireCurrent("1h")
	require.NoError(t, err)
	assert.Equal(t, currentSourceVersionDir(t, baseDir, testSourceURI), dir)
	assert.FileExists(t, lease)
}

func TestRemoteImporter_ReleaseSourceLeases(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	importer := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, importer, "")
	version := filepath.Base(currentSourceVersionDir(t, baseDir, testSourceURI))
	require.Len(t, leaseNames(t, baseDir, version), 1)

	releaseImporterLeases(importer)

	assert.Empty(t, leaseNames(t, baseDir, version))
	assert.Empty(t, importer.sourceLeases)
}

func TestParseLeaseName(t *testing.T) {
	tests := []struct {
		name          string
		wantNamespace string
		wantPID       int
		wantOK        bool
	}{
		{name: "ns-123-abc", wantNamespace: "ns", wantPID: 123, wantOK: true},
		{name: "ns-123-a-b", wantNamespace: "ns", wantPID: 123, wantOK: true},
		{name: "ns-123"},
		{name: "-123-abc"},
		{name: "ns-abc-123"},
		{name: "ns-0-abc"},
		{name: "123-abc"},
	}
	for _, tt := range tests {
		namespace, pid, ok := parseLeaseName(tt.name)
		assert.Equal(t, tt.wantOK, ok, tt.name)
		assert.Equal(t, tt.wantNamespace, namespace, tt.name)
		assert.Equal(t, tt.wantPID, pid, tt.name)
	}
}

func TestRemoteImporter_LeaseNamesCarryTheNamespace(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	names := leaseNames(t, baseDir, filepath.Base(currentSourceVersionDir(t, baseDir, testSourceURI)))
	require.Len(t, names, 1)

	namespace, pid, ok := parseLeaseName(names[0])
	require.True(t, ok)
	assert.Equal(t, sourceLeaseNamespace(), namespace)
	assert.Equal(t, os.Getpid(), pid)
}

func TestProcessAlive(t *testing.T) {
	assert.True(t, processAlive(os.Getpid()))

	// A process that has exited and been waited for is not running.
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, "-test.run=^$")
	require.NoError(t, cmd.Run())
	assert.False(t, processAlive(cmd.Process.Pid))
}

func TestRemoteImporter_KeepsLegacySourceDirWithoutCredentials(t *testing.T) {
	baseDir := t.TempDir()
	// An older Atmos run may still read the clone it cached under the URL without credentials.
	legacy := legacySourceDir(baseDir, testSourceURI)
	require.NoError(t, os.MkdirAll(filepath.Join(legacy, "stacks"), testDirPerm))
	require.NoError(t, os.WriteFile(filepath.Join(legacy, "stacks", "a.yaml"), []byte("old"), testFilePerm))

	var rev atomic.Int32
	path := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	assert.Equal(t, "old", readFileString(t, filepath.Join(legacy, "stacks", "a.yaml")))
	assert.Equal(t, revisionContent(1), readFileString(t, path))
}

func TestSourceVersions_LeaseOfAnotherNamespace(t *testing.T) {
	// A process ID from another PID namespace is never checked against this one's processes.
	overrideLeaseHolderAlive(t, func(int) bool { return false })
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	version := sourceVersionPrefix + "1"
	require.NoError(t, os.MkdirAll(versions.leaseDir(version), testDirPerm))
	lease := filepath.Join(versions.leaseDir(version), fmt.Sprintf("other-%d-a", os.Getpid()))
	require.NoError(t, os.WriteFile(lease, nil, testFilePerm))

	assert.True(t, versions.hasLiveLease(version), "a recently refreshed lease of another namespace counts as held")

	// A run that lasts longer than the lifetime keeps refreshing its lease, so it stays held.
	setModTime(t, lease, 48*time.Hour)
	keeper := &leaseKeeper{leases: map[string]struct{}{lease: {}}}
	keeper.refresh()
	assert.True(t, versions.hasLiveLease(version), "a long run's refreshed lease must stay held")
	assert.FileExists(t, lease)

	// Once the run stops refreshing it, the lease expires and is removed.
	keeper.remove(lease)
	keeper.refresh()
	setModTime(t, lease, foreignLeaseLifetime+time.Minute)
	assert.False(t, versions.hasLiveLease(version), "a lease no longer refreshed is not held")
	assert.NoFileExists(t, lease)
}

func TestLeaseKeeper_RefreshesLeasesOfThisProcess(t *testing.T) {
	sourceLeaseRefreshInterval = 10 * time.Millisecond
	t.Cleanup(func() { sourceLeaseRefreshInterval = time.Minute })
	keeper := &leaseKeeper{leases: make(map[string]struct{})}
	lease := filepath.Join(t.TempDir(), "lease")
	require.NoError(t, os.WriteFile(lease, nil, testFilePerm))
	setModTime(t, lease, time.Hour)

	keeper.add(lease)

	assert.Eventually(t, func() bool {
		info, err := os.Stat(lease)
		return err == nil && time.Since(info.ModTime()) < time.Minute
	}, 5*time.Second, 10*time.Millisecond, "the refresh loop must touch the lease")
}

func TestReleaseSourceLease_StopsRefreshing(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	importer := newRevisionImporter(t, baseDir, &rev)
	resolveRemoteMode(t, importer, "")
	version := filepath.Base(currentSourceVersionDir(t, baseDir, testSourceURI))
	names := leaseNames(t, baseDir, version)
	require.Len(t, names, 1)
	lease := filepath.Join(newSourceVersions(baseDir, testSourceURI).leaseDir(version), names[0])
	sourceLeaseKeeper.mu.Lock()
	_, kept := sourceLeaseKeeper.leases[lease]
	sourceLeaseKeeper.mu.Unlock()
	require.True(t, kept, "a new lease must be refreshed")

	releaseImporterLeases(importer)

	sourceLeaseKeeper.mu.Lock()
	_, kept = sourceLeaseKeeper.leases[lease]
	sourceLeaseKeeper.mu.Unlock()
	assert.False(t, kept)
	assert.NoFileExists(t, lease)
}

func TestRemoteImporter_PublishFailureKeepsVersionForRun(t *testing.T) {
	baseDir := t.TempDir()
	versions := newSourceVersions(baseDir, testSourceURI)
	// A directory in place of the pointer file makes every rename onto it fail.
	require.NoError(t, os.MkdirAll(filepath.Join(versions.pointerPath(), "blocker"), testDirPerm))

	var rev atomic.Int32
	importer := newRevisionImporter(t, baseDir, &rev)
	path := resolveRemoteMode(t, importer, "")

	assert.Equal(t, revisionContent(1), readFileString(t, path))
	_, ok := versions.currentName()
	assert.False(t, ok)
	clearMatchCache(importer)
	assert.Equal(t, path, resolveRemoteMode(t, importer, ""), "the run keeps using its unpublished version")
	assert.Equal(t, int32(1), rev.Load())
	entries, err := os.ReadDir(versions.dir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.False(t, strings.HasPrefix(entry.Name(), sourcePointerTempPrefix), "the pointer temp file must be removed")
	}
}

func TestRemoteImporter_RefetchesWhenPinnedVersionIsGone(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	importer := newRevisionImporter(t, baseDir, &rev)
	path := resolveRemoteMode(t, importer, "")
	require.NoError(t, os.RemoveAll(currentSourceVersionDir(t, baseDir, testSourceURI)))

	clearMatchCache(importer)
	refetched := resolveRemoteMode(t, importer, "")

	assert.Equal(t, int32(2), rev.Load())
	assert.NotEqual(t, path, refetched)
	assert.Equal(t, revisionContent(2), readFileString(t, refetched))
}

func TestRemoteImporter_ClonesDirUnderFileFails(t *testing.T) {
	baseDir := t.TempDir()
	require.NoError(t, os.WriteFile(sourceClonesDir(baseDir, testSourceURI), []byte("x"), testFilePerm))

	var rev atomic.Int32
	_, err := newRevisionImporter(t, baseDir, &rev).resolveNested(versionTestImportURI, schema.StackImportNestedImportsRemote, "")

	require.Error(t, err)
	assert.Equal(t, int32(0), rev.Load())
}

func TestSourceVersions_CurrentName(t *testing.T) {
	tests := []struct {
		name    string
		pointer string
		want    string
		wantOK  bool
	}{
		{name: "version", pointer: sourceVersionPrefix + "1-2", want: sourceVersionPrefix + "1-2", wantOK: true},
		{name: "trailing newline", pointer: sourceVersionPrefix + "1-2\n", want: sourceVersionPrefix + "1-2", wantOK: true},
		{name: "empty", pointer: ""},
		{name: "no version prefix", pointer: "other"},
		{name: "parent path", pointer: sourceVersionPrefix + "1/../../outside"},
		{name: "nested path", pointer: sourceVersionPrefix + "1" + string(filepath.Separator) + "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			versions := newSourceVersions(t.TempDir(), testSourceURI)
			require.NoError(t, os.MkdirAll(versions.dir, testDirPerm))
			require.NoError(t, os.WriteFile(versions.pointerPath(), []byte(tt.pointer), testFilePerm))

			got, ok := versions.currentName()

			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}

	_, ok := newSourceVersions(t.TempDir(), testSourceURI).currentName()
	assert.False(t, ok, "a missing pointer names no version")
}

func TestSourceVersions_PublishWithoutClonesDirFails(t *testing.T) {
	versions := newSourceVersions(t.TempDir(), testSourceURI)

	require.Error(t, versions.publish(filepath.Join(versions.dir, sourceVersionPrefix+"1")))
	_, ok := versions.currentName()
	assert.False(t, ok)
}

func TestSourceVersions_LeaseFailureTakesNoVersion(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	versions := newSourceVersions(baseDir, testSourceURI)
	before := sourceVersionNames(t, baseDir, testSourceURI)
	// A file in place of the leases directory makes every lease fail.
	leases := filepath.Join(versions.dir, sourceLeasesDirName)
	require.NoError(t, os.RemoveAll(leases))
	require.NoError(t, os.WriteFile(leases, []byte("x"), testFilePerm))

	dir, _, err := versions.acquireCurrent("1h")
	require.Error(t, err)
	assert.Empty(t, dir)

	_, _, err = versions.newVersion()
	require.Error(t, err)
	assert.Equal(t, before, sourceVersionNames(t, baseDir, testSourceURI), "a version without a lease must be removed")

	_, err = newRevisionImporter(t, baseDir, &rev).resolveNested(versionTestImportURI, schema.StackImportNestedImportsRemote, "")
	require.Error(t, err)
	assert.Equal(t, int32(1), rev.Load(), "no clone is made without a lease")
}
