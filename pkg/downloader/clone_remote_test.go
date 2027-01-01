package downloader

import (
	"os"
	"path/filepath"
	"runtime"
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

// TestStripCloneRemoteCredentials_Submodules checks the URLs a recursive submodule update records:
// submodule.<name>.url in the top-level config and remote.origin.url of each (nested) submodule
// repository under .git/modules.
func TestStripCloneRemoteCredentials_Submodules(t *testing.T) {
	withToken := func(repo string) string {
		return "https://x-access-token:" + cloneTestToken + "@github.com/acme/" + repo + ".git"
	}
	dir := initRepoWithRemote(t, withToken("infra"))

	topConfig := filepath.Join(dir, ".git", "config")
	data, err := os.ReadFile(topConfig)
	require.NoError(t, err)
	submoduleSection := "[submodule \"child\"]\n\tactive = true\n\turl = " + withToken("child") + "\n"
	require.NoError(t, os.WriteFile(topConfig, append(data, []byte(submoduleSection)...), 0o600))

	childConfig := filepath.Join(dir, ".git", "modules", "child", "config")
	nestedConfig := filepath.Join(dir, ".git", "modules", "child", "modules", "grandchild", "config")
	for path, repo := range map[string]string{childConfig: "child", nestedConfig: "grandchild"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "HEAD"), []byte("ref: refs/heads/main\n"), 0o600))
		content := "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = " + withToken(repo) +
			"\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	require.NoError(t, StripCloneRemoteCredentials(dir))

	for _, path := range []string{topConfig, childConfig, nestedConfig} {
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.NotContains(t, string(got), cloneTestToken, path)
	}
	top, err := os.ReadFile(topConfig)
	require.NoError(t, err)
	assert.Contains(t, string(top), "url = https://github.com/acme/child.git")
	nested, err := os.ReadFile(nestedConfig)
	require.NoError(t, err)
	assert.Contains(t, string(nested), "url = https://github.com/acme/grandchild.git")
	assert.Contains(t, string(nested), "bare = false")
}

// TestStripCloneRemoteCredentials_BranchNamedConfig checks that a submodule whose branch is named "config"
// keeps working: refs/heads/config and logs/refs/heads/config are not git configuration.
func TestStripCloneRemoteCredentials_BranchNamedConfig(t *testing.T) {
	dir := initRepoWithRemote(t, "https://github.com/acme/infra.git")
	child := filepath.Join(dir, ".git", "modules", "libs", "child")
	for _, sub := range []string{filepath.Join("refs", "heads"), filepath.Join("logs", "refs", "heads")} {
		require.NoError(t, os.MkdirAll(filepath.Join(child, sub), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(child, sub, "config"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(child, "HEAD"), []byte("ref: refs/heads/config\n"), 0o600))
	childConfig := filepath.Join(child, "config")
	content := "[remote \"origin\"]\n\turl = https://x-access-token:" + cloneTestToken + "@github.com/acme/child.git\n"
	require.NoError(t, os.WriteFile(childConfig, []byte(content), 0o600))

	require.NoError(t, StripCloneRemoteCredentials(dir))

	got, err := os.ReadFile(childConfig)
	require.NoError(t, err)
	assert.Contains(t, string(got), "url = https://github.com/acme/child.git", "a submodule under a name with / must be cleaned")
	ref, err := os.ReadFile(filepath.Join(child, "refs", "heads", "config"))
	require.NoError(t, err)
	assert.Equal(t, "0123456789abcdef0123456789abcdef01234567\n", string(ref), "a ref named config must be left alone")
}

func TestStripCloneRemoteCredentials_ConfigThatIsNotAFileIsKept(t *testing.T) {
	repoDir := t.TempDir()
	configDir := filepath.Join(repoDir, ".git", "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	require.NoError(t, StripCloneRemoteCredentials(repoDir))
	assert.DirExists(t, configDir)
}

func TestStripConfigFileCredentials_MissingFileIsNoop(t *testing.T) {
	assert.NoError(t, stripConfigFileCredentials(filepath.Join(t.TempDir(), "config")))
}

// skipIfPermissionsNotEnforced skips tests that rely on file permission errors, which
// Windows and the root user do not produce.
func skipIfPermissionsNotEnforced(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions are not enforced for this user or OS")
	}
}

func TestStripCloneRemoteCredentials_ReadOnlyConfigFails(t *testing.T) {
	skipIfPermissionsNotEnforced(t)
	repoDir := initRepoWithRemote(t, "https://x-access-token:"+cloneTestToken+"@github.com/acme/repo.git")
	configPath := filepath.Join(repoDir, ".git", "config")
	require.NoError(t, os.Chmod(configPath, 0o444))
	t.Cleanup(func() { _ = os.Chmod(configPath, 0o644) })

	err := StripCloneRemoteCredentials(repoDir)

	assert.ErrorIs(t, err, errUtils.ErrGitRemoteCredentials)
}

func TestStripCloneRemoteCredentials_UnreadableCloneFails(t *testing.T) {
	skipIfPermissionsNotEnforced(t)
	repoDir := initRepoWithRemote(t, "https://x-access-token:"+cloneTestToken+"@github.com/acme/repo.git")
	require.NoError(t, os.Chmod(repoDir, 0o000))
	t.Cleanup(func() { _ = os.Chmod(repoDir, 0o755) })

	err := StripCloneRemoteCredentials(repoDir)

	assert.ErrorIs(t, err, errUtils.ErrGitRemoteCredentials)
	assert.ErrorIs(t, err, os.ErrPermission)
}

func TestStripCloneRemoteCredentials_UnreadableModulesDirFails(t *testing.T) {
	skipIfPermissionsNotEnforced(t)
	repoDir := initRepoWithRemote(t, "https://github.com/acme/repo.git")
	locked := filepath.Join(repoDir, ".git", "modules", "sub")
	require.NoError(t, os.MkdirAll(locked, 0o755))
	require.NoError(t, os.Chmod(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	err := StripCloneRemoteCredentials(repoDir)

	assert.ErrorIs(t, err, errUtils.ErrGitRemoteCredentials)
}
