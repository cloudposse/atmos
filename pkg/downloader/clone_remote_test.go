package downloader

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

const cloneTestToken = "clone-test-token-value"

// initRepoWithRemote creates a git repository in a temp dir with an origin remote at remoteURL and
// the core settings `git init` writes, the way a clone from that URL records it.
func initRepoWithRemote(t *testing.T, remoteURL string) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&gitcfg.RemoteConfig{Name: "origin", URLs: []string{remoteURL}})
	require.NoError(t, err)
	cfg, err := repo.Config()
	require.NoError(t, err)
	cfg.Core.RepositoryFormatVersion = "0"
	cfg.Raw.Section("core").SetOption("filemode", "true")
	require.NoError(t, repo.SetConfig(cfg))
	return dir
}

func remoteURLs(t *testing.T, dir, name string) []string {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	remote, err := repo.Remote(name)
	require.NoError(t, err)
	return remote.Config().URLs
}

func TestStripCloneRemoteCredentials_RemovesTokenFromOrigin(t *testing.T) {
	dir := initRepoWithRemote(t, "https://x-access-token:"+cloneTestToken+"@github.com/acme/infra.git")

	require.NoError(t, StripCloneRemoteCredentials(dir))

	assert.Equal(t, []string{"https://github.com/acme/infra.git"}, remoteURLs(t, dir, "origin"))
	data, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), cloneTestToken)
	// The rest of the config (core settings, fetch refspec) is kept.
	assert.Contains(t, string(data), "repositoryformatversion = 0")
	assert.Contains(t, string(data), "filemode = true")
	assert.Contains(t, string(data), "+refs/heads/*:refs/remotes/origin/*")
}

func TestStripCloneRemoteCredentials_AllRemotesAndPushURL(t *testing.T) {
	dir := initRepoWithRemote(t, "https://github.com/acme/infra.git")
	configPath := filepath.Join(dir, ".git", "config")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	extra := "[remote \"mirror\"]\n\turl = https://oauth2:" + cloneTestToken + "@gitlab.com/acme/infra.git\n" +
		"\tpushurl = https://user:" + cloneTestToken + "@gitlab.com/acme/infra.git\n"
	require.NoError(t, os.WriteFile(configPath, append(data, []byte(extra)...), 0o644))

	require.NoError(t, StripCloneRemoteCredentials(dir))

	updated, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.NotContains(t, string(updated), cloneTestToken)
	assert.Equal(t, []string{"https://github.com/acme/infra.git"}, remoteURLs(t, dir, "origin"))
	assert.Contains(t, string(updated), "url = https://gitlab.com/acme/infra.git")
	assert.Contains(t, string(updated), "pushurl = https://gitlab.com/acme/infra.git")
}

func TestStripCloneRemoteCredentials_UnchangedConfigIsNotRewritten(t *testing.T) {
	dir := initRepoWithRemote(t, "https://github.com/acme/infra.git")
	configPath := filepath.Join(dir, ".git", "config")
	// A comment is dropped by a rewrite, so keeping it shows the file was not written.
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	withComment := append([]byte("# keep me\n"), data...)
	require.NoError(t, os.WriteFile(configPath, withComment, 0o644))

	require.NoError(t, StripCloneRemoteCredentials(dir))

	after, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Equal(t, string(withComment), string(after))
}

func TestStripCloneRemoteCredentials_NotAGitClone(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("vars: {}\n"), 0o644))

	require.NoError(t, StripCloneRemoteCredentials(dir))
}

func TestStripCloneRemoteCredentials_InvalidConfig(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"\n\turl = x\n"), 0o644))

	err := StripCloneRemoteCredentials(dir)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrGitRemoteCredentials)
}
