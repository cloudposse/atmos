package imports

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	credTestToken     = "import-test-token-value"
	credTestImportURI = "git::https://github.com/acme/infrastructure.git//stacks/a.yaml?ref=main"
	// The detected source URL for credTestImportURI, without credentials.
	credTestCleanSourceURI = "git::https://github.com/acme/infrastructure.git?depth=1&ref=main"
)

// Compile-time guard for the settings fields these tests rely on.
var _ = schema.AtmosSettings{InjectGithubToken: true, AtmosGithubToken: credTestToken}

// isolateGitTokenEnv clears ambient token and git config variables that would change how the git
// detector builds the source URL.
func isolateGitTokenEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ATMOS_PRO_GITHUB_TOKEN", "")
	t.Setenv("GIT_CONFIG_COUNT", "")
}

// newCloneLikeFetchMock returns a mock downloader whose directory Fetch writes a stack file and a
// .git/config whose origin is the fetched URL, as a git clone does. Each fetched URI is recorded.
func newCloneLikeFetchMock(t *testing.T, fetched *[]string) *downloader.MockFileDownloader {
	t.Helper()
	ctrl := gomock.NewController(t)
	md := downloader.NewMockFileDownloader(ctrl)
	md.EXPECT().
		Fetch(gomock.Any(), gomock.Any(), downloader.ClientModeDir, gomock.Any()).
		DoAndReturn(func(src string, dest string, _ downloader.ClientMode, _ time.Duration) error {
			*fetched = append(*fetched, src)
			repo, err := git.PlainInit(dest, false)
			if err != nil {
				return err
			}
			// Like the git getter, the remote is the URL without the "git::" prefix and query.
			origin, _, _ := strings.Cut(strings.TrimPrefix(src, downloader.GitPrefix), "?")
			if _, err := repo.CreateRemote(&gitcfg.RemoteConfig{Name: "origin", URLs: []string{origin}}); err != nil {
				return err
			}
			stacksDir := filepath.Join(dest, "stacks")
			if err := os.MkdirAll(stacksDir, testDirPerm); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(stacksDir, "a.yaml"), []byte("vars:\n  a: true\n"), testFilePerm)
		}).
		AnyTimes()
	return md
}

func newCredentialTestImporter(t *testing.T, baseDir string, settings *schema.AtmosSettings, fetched *[]string) *RemoteImporter {
	t.Helper()
	testCache, err := cache.NewFileCache("test", cache.WithBaseDir(baseDir))
	require.NoError(t, err)
	importer, err := NewRemoteImporter(&schema.AtmosConfiguration{Settings: *settings},
		WithCache(testCache), WithDownloader(newCloneLikeFetchMock(t, fetched)))
	require.NoError(t, err)
	return importer
}

// readSourceCacheFiles returns the contents of every file under the cached source clones in baseDir.
func readSourceCacheFiles(t *testing.T, baseDir string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	err := filepath.WalkDir(baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		contents[path] = string(data)
		return nil
	})
	require.NoError(t, err)
	return contents
}

func TestRemoteImporter_GitSubdir_CachedCloneHasNoCredentials(t *testing.T) {
	isolateGitTokenEnv(t)
	baseDir := t.TempDir()
	var fetched []string
	importer := newCredentialTestImporter(t, baseDir,
		&schema.AtmosSettings{InjectGithubToken: true, AtmosGithubToken: credTestToken}, &fetched)

	matches, err := importer.Resolve(credTestImportURI)
	require.NoError(t, err)
	require.Len(t, matches, 1)

	// The clone itself is still fetched with the token.
	require.Len(t, fetched, 1)
	assert.Contains(t, fetched[0], credTestToken)

	destDir := sourceCacheDir(baseDir, credTestCleanSourceURI)
	require.DirExists(t, destDir)

	meta, err := readSourceMetadata(destDir)
	require.NoError(t, err)
	assert.Equal(t, credTestCleanSourceURI, meta.SourceURI)

	repo, err := git.PlainOpen(destDir)
	require.NoError(t, err)
	origin, err := repo.Remote("origin")
	require.NoError(t, err)
	assert.Equal(t, []string{"https://github.com/acme/infrastructure.git"}, origin.Config().URLs)

	files := readSourceCacheFiles(t, baseDir)
	require.NotEmpty(t, files)
	for path, data := range files {
		assert.NotContains(t, data, credTestToken, "cached file %s must not contain the token", path)
	}
}

func TestRemoteImporter_GitSubdir_CacheDirSameWithAndWithoutToken(t *testing.T) {
	isolateGitTokenEnv(t)

	sourceDirs := func(settings schema.AtmosSettings) []string {
		baseDir := t.TempDir()
		var fetched []string
		importer := newCredentialTestImporter(t, baseDir, &settings, &fetched)
		_, err := importer.Resolve(credTestImportURI)
		require.NoError(t, err)
		dirs, err := filepath.Glob(filepath.Join(baseDir, "*.source"))
		require.NoError(t, err)
		names := make([]string, 0, len(dirs))
		for _, dir := range dirs {
			names = append(names, filepath.Base(dir))
		}
		return names
	}

	withToken := sourceDirs(schema.AtmosSettings{InjectGithubToken: true, AtmosGithubToken: credTestToken})
	withoutToken := sourceDirs(schema.AtmosSettings{})

	require.Len(t, withoutToken, 1)
	assert.Equal(t, filepath.Base(sourceCacheDir("", credTestCleanSourceURI)), withoutToken[0])
	assert.Equal(t, withoutToken, withToken)
}

func TestRemoteImporter_GitSubdir_SessionDedupIgnoresToken(t *testing.T) {
	isolateGitTokenEnv(t)
	var fetched []string
	importer := newCredentialTestImporter(t, t.TempDir(),
		&schema.AtmosSettings{InjectGithubToken: true, AtmosGithubToken: credTestToken}, &fetched)

	_, err := importer.Resolve(credTestImportURI)
	require.NoError(t, err)

	importer.sourceMu.Lock()
	keys := make([]string, 0, len(importer.sessionFetched))
	for key := range importer.sessionFetched {
		keys = append(keys, key)
	}
	importer.sourceMu.Unlock()

	assert.Equal(t, []string{credTestCleanSourceURI}, keys)
}

func TestRemoteImporter_GitSubdir_RemovesCredentialKeyedCacheDir(t *testing.T) {
	isolateGitTokenEnv(t)
	baseDir := t.TempDir()
	var fetched []string
	importer := newCredentialTestImporter(t, baseDir,
		&schema.AtmosSettings{InjectGithubToken: true, AtmosGithubToken: credTestToken}, &fetched)

	// A clone cached by an earlier version, named from the URL with the token.
	tokenURI := "git::https://x-access-token:" + credTestToken + "@github.com/acme/infrastructure.git?depth=1&ref=main"
	oldDir := sourceCacheDir(baseDir, tokenURI)
	require.NoError(t, os.MkdirAll(oldDir, testDirPerm))
	require.NoError(t, writeSourceMetadata(oldDir, "placeholder"))

	_, err := importer.Resolve(credTestImportURI)
	require.NoError(t, err)

	require.Len(t, fetched, 1)
	assert.Equal(t, tokenURI, fetched[0], "the token-keyed directory must belong to the fetched URL")
	assert.NoDirExists(t, oldDir)
	assert.DirExists(t, sourceCacheDir(baseDir, credTestCleanSourceURI))
}

func TestRemoteImporter_GitSubdir_KeepsCacheDirWithoutCredentials(t *testing.T) {
	isolateGitTokenEnv(t)
	baseDir := t.TempDir()
	var fetched []string
	importer := newCredentialTestImporter(t, baseDir, &schema.AtmosSettings{}, &fetched)

	// An unrelated cached clone must not be removed when the source has no credentials.
	otherDir := sourceCacheDir(baseDir, "git::https://github.com/acme/other.git?depth=1&ref=main")
	require.NoError(t, os.MkdirAll(otherDir, testDirPerm))

	_, err := importer.Resolve(credTestImportURI)
	require.NoError(t, err)

	assert.DirExists(t, otherDir)
	assert.DirExists(t, sourceCacheDir(baseDir, credTestCleanSourceURI))
}

func TestWriteSourceMetadata_OmitsCredentials(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, writeSourceMetadata(dir, "git::https://oauth2:"+credTestToken+"@gitlab.com/acme/infra.git?ref=main"))

	data, err := os.ReadFile(filepath.Join(dir, sourceReadyFileName))
	require.NoError(t, err)
	assert.NotContains(t, string(data), credTestToken)

	meta, err := readSourceMetadata(dir)
	require.NoError(t, err)
	assert.Equal(t, "git::https://gitlab.com/acme/infra.git?ref=main", meta.SourceURI)
}

func TestInstallSourceDir_ReplacesExistingClone(t *testing.T) {
	base := t.TempDir()
	destDir := filepath.Join(base, "clone.source")
	require.NoError(t, os.MkdirAll(destDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "old.yaml"), []byte("old"), 0o600))

	tempDir := filepath.Join(base, "clone.source-tmp")
	require.NoError(t, os.MkdirAll(tempDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "new.yaml"), []byte("new"), 0o600))
	require.NoError(t, writeSourceMetadata(tempDir, credTestCleanSourceURI))

	require.NoError(t, installSourceDir(tempDir, destDir))

	assert.FileExists(t, filepath.Join(destDir, "new.yaml"))
	assert.NoFileExists(t, filepath.Join(destDir, "old.yaml"))
	assert.True(t, sourceDirComplete(destDir))
	assert.NoDirExists(t, tempDir)
}

func TestInstallSourceDir_MissingTempDirFails(t *testing.T) {
	base := t.TempDir()
	destDir := filepath.Join(base, "clone.source")

	err := installSourceDir(filepath.Join(base, "missing"), destDir)

	require.Error(t, err)
	assert.False(t, sourceDirComplete(destDir))
}

func TestSourceDirComplete(t *testing.T) {
	dir := t.TempDir()
	assert.False(t, sourceDirComplete(dir), "no ready marker yet")
	require.NoError(t, writeSourceMetadata(dir, credTestCleanSourceURI))
	assert.True(t, sourceDirComplete(dir))
}

func TestRemoteImporter_GitSubdir_InvalidCloneConfigFailsWithoutCaching(t *testing.T) {
	isolateGitTokenEnv(t)
	baseDir := t.TempDir()
	testCache, err := cache.NewFileCache("test", cache.WithBaseDir(baseDir))
	require.NoError(t, err)
	md := downloader.NewMockFileDownloader(gomock.NewController(t))
	md.EXPECT().
		Fetch(gomock.Any(), gomock.Any(), downloader.ClientModeDir, gomock.Any()).
		DoAndReturn(func(_ string, dest string, _ downloader.ClientMode, _ time.Duration) error {
			gitDir := filepath.Join(dest, ".git")
			if err := os.MkdirAll(gitDir, testDirPerm); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(gitDir, "config"), []byte("[remote \"origin\"\n"), testFilePerm)
		})
	importer, err := NewRemoteImporter(&schema.AtmosConfiguration{}, WithCache(testCache), WithDownloader(md))
	require.NoError(t, err)

	_, err = importer.Resolve(credTestImportURI)

	require.ErrorIs(t, err, errUtils.ErrGitRemoteCredentials)
	assert.NoDirExists(t, sourceCacheDir(baseDir, credTestCleanSourceURI), "a clone that could not be cleaned is not cached")
}

func TestInstallSourceDir_DestinationUnderFileFails(t *testing.T) {
	base := t.TempDir()
	tempDir := filepath.Join(base, "fetched")
	require.NoError(t, os.MkdirAll(tempDir, testDirPerm))
	require.NoError(t, writeSourceMetadata(tempDir, credTestCleanSourceURI))
	blocker := filepath.Join(base, "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), testFilePerm))

	err := installSourceDir(tempDir, filepath.Join(blocker, "clone.source"))

	require.Error(t, err)
	assert.DirExists(t, tempDir, "the fetched clone is left for the caller to remove")
}
