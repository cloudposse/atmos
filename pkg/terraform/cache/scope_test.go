package cache

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/ui"
)

// captureUI sends the UI output of the test to the returned buffer.
func captureUI(t *testing.T) *bytes.Buffer {
	t.Helper()
	ioCtx, err := iolib.NewContext()
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(ui.Reset)
	var buf bytes.Buffer
	t.Cleanup(iolib.PushUIWriter(&buf))
	return &buf
}

func TestEnsureLayout_OwnerOnlyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	root := t.TempDir()
	// A directory left with wider permissions by an earlier version is narrowed.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "modules"), 0o755))
	require.NoError(t, os.Chmod(filepath.Join(root, "modules"), 0o755))

	require.NoError(t, ensureLayout(root))
	for _, sub := range layoutDirs {
		info, err := os.Stat(filepath.Join(root, sub))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), sub)
	}
}

func TestEnsureLayout_WarnsWhenPermissionsCannotBeNarrowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	chmodLayoutDir = func(string, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { chmodLayoutDir = os.Chmod })
	root := t.TempDir()
	stderr := captureUI(t)

	// Directories that are already owner-only need no warning.
	require.NoError(t, ensureLayout(root))
	assert.Empty(t, stderr.String())

	require.NoError(t, os.Chmod(filepath.Join(root, "modules"), 0o755))
	require.NoError(t, ensureLayout(root), "the run continues")
	// The message is wrapped to the terminal width, so compare it word by word.
	words := strings.Join(strings.Fields(stderr.String()), " ")
	assert.Contains(t, words, "the permissions of modules could not be changed")
	assert.Contains(t, words, "components.terraform.cache.location")
}

func TestEnsureLayout_LeavesSymlinkTargetUnchanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	root, target := t.TempDir(), t.TempDir()
	require.NoError(t, os.Chmod(target, 0o755))
	require.NoError(t, os.Symlink(target, filepath.Join(root, "modules")))
	stderr := captureUI(t)

	require.NoError(t, ensureLayout(root))

	info, err := os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(), "a directory outside the cache must not be changed")
	assert.Contains(t, strings.Join(strings.Fields(stderr.String()), " "), "the permissions of modules")
}

func TestNewUpstreamClient_StrictRedirects(t *testing.T) {
	check := newUpstreamClient().HTTPClient().CheckRedirect
	require.NotNil(t, check)

	from := &http.Request{URL: &url.URL{Scheme: "https", Host: "registry.terraform.io", Path: "/v1/x"}}

	downgrade := &http.Request{URL: &url.URL{Scheme: "http", Host: "registry.terraform.io", Path: "/v1/x"}, Header: http.Header{}}
	require.ErrorIs(t, check(downgrade, []*http.Request{from}), errUtils.ErrRedirectDowngrade)

	crossHost := &http.Request{
		URL:    &url.URL{Scheme: "https", Host: "releases.example.com", Path: "/x.zip"},
		Header: http.Header{"Authorization": {"Bearer t"}, "Cookie": {"c=1"}},
	}
	require.NoError(t, check(crossHost, []*http.Request{from}))
	assert.Empty(t, crossHost.Header.Get("Authorization"))
	assert.Empty(t, crossHost.Header.Get("Cookie"))
}
