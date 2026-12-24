package imports

import (
	"fmt"
	"os"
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
	incomplete, err := versions.newVersionDir()
	require.NoError(t, err)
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

	firstPath := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	firstVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	setModTime(t, firstVersion, versionTestStaleAge)

	// A later run within the TTL reads the current version and marks it as in use.
	reusedPath := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	assert.Equal(t, firstPath, reusedPath)
	assert.Equal(t, int32(1), rev.Load())
	info, err := os.Stat(firstVersion)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), info.ModTime(), time.Minute, "reuse must mark the version as in use")

	// After the TTL expires, a run fetches and publishes a new version, and keeps the recently used one.
	backdateSourceMetadata(t, firstVersion, versionTestStaleAge)
	expiredPath := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "1h")
	assert.Equal(t, int32(2), rev.Load())
	assert.Equal(t, revisionContent(2), readFileString(t, expiredPath))
	assert.NotEqual(t, firstVersion, currentSourceVersionDir(t, baseDir, testSourceURI))
	assert.Equal(t, revisionContent(1), readFileString(t, firstPath))
}

func TestSourceVersions_Cleanup(t *testing.T) {
	versions := newSourceVersions(t.TempDir(), testSourceURI)
	makeEntry := func(name string, complete bool, age time.Duration) string {
		path := filepath.Join(versions.dir, name)
		require.NoError(t, os.MkdirAll(path, testDirPerm))
		if complete {
			require.NoError(t, writeSourceMetadata(path, testSourceURI))
		}
		setModTime(t, path, age)
		return path
	}
	current := makeEntry(sourceVersionPrefix+"current", true, versionTestStaleAge)
	require.NoError(t, versions.publish(current))
	pinned := makeEntry(sourceVersionPrefix+"pinned", true, versionTestStaleAge)
	recent := makeEntry(sourceVersionPrefix+"recent", true, time.Minute)
	recentUnfinished := makeEntry(sourceVersionPrefix+"recent-unfinished", false, time.Minute)
	unrelated := makeEntry("unrelated", false, versionTestStaleAge)
	stale := makeEntry(sourceVersionPrefix+"stale", true, versionTestStaleAge)
	abandoned := makeEntry(sourceVersionPrefix+"abandoned", false, versionTestStaleAge)
	pointerTemp := filepath.Join(versions.dir, sourcePointerTempPrefix+"old.tmp")
	require.NoError(t, os.WriteFile(pointerTemp, []byte("x"), testFilePerm))
	setModTime(t, pointerTemp, versionTestStaleAge)

	versions.cleanup(pinned)

	for _, kept := range []string{current, pinned, recent, recentUnfinished, unrelated} {
		assert.DirExists(t, kept)
	}
	assert.FileExists(t, versions.pointerPath())
	assert.NoDirExists(t, stale)
	assert.NoDirExists(t, abandoned)
	assert.NoFileExists(t, pointerTemp)
}

func TestRemoteImporter_RefreshRemovesStaleVersions(t *testing.T) {
	baseDir := t.TempDir()
	var rev atomic.Int32
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	staleVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")
	recentVersion := currentSourceVersionDir(t, baseDir, testSourceURI)
	setModTime(t, staleVersion, versionTestStaleAge)

	resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	assert.NoDirExists(t, staleVersion, "an unused old version must be removed")
	assert.DirExists(t, recentVersion, "a recently used version must be kept")
	assert.Len(t, sourceVersionNames(t, baseDir, testSourceURI), 2)
}

func TestRemoteImporter_RemovesLegacySourceDir(t *testing.T) {
	baseDir := t.TempDir()
	legacy := legacySourceDir(baseDir, testSourceURI)
	require.NoError(t, os.MkdirAll(filepath.Join(legacy, "stacks"), testDirPerm))
	require.NoError(t, os.WriteFile(filepath.Join(legacy, "stacks", "a.yaml"), []byte("old"), testFilePerm))

	var rev atomic.Int32
	path := resolveRemoteMode(t, newRevisionImporter(t, baseDir, &rev), "")

	assert.NoDirExists(t, legacy)
	assert.Equal(t, revisionContent(1), readFileString(t, path))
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
