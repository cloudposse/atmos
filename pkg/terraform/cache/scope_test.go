package cache

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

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
