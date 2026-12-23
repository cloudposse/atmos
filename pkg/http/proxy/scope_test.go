package proxy

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestFileStore_OwnerOnlyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	store := NewFileStore(t.TempDir())
	key := "modules/_source/abc.tar.gz"

	_, err := store.Commit(t.Context(), CommitRequest{Key: key, Data: bytes.NewReader([]byte("tar")), Kind: KindArtifact})
	require.NoError(t, err)

	objPath := filepath.Join(store.Root(), filepath.FromSlash(key))
	for _, dir := range []string{filepath.Join(store.Root(), "modules"), filepath.Dir(objPath)} {
		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), dir)
	}
	for _, file := range []string{objPath, objPath + metadataSuffix} {
		info, err := os.Stat(file)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), file)
	}
}

func TestServer_RejectedRouteIsForbidden(t *testing.T) {
	routeErr := func(err error) Mirror {
		return mirrorFunc{
			handles: func(*http.Request) bool { return true },
			route:   func(*http.Request) (Route, error) { return Route{}, err },
		}
	}
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"rejected request", fmt.Errorf("%w: %w", errUtils.ErrRegistryCacheRequestRejected, errUtils.ErrModuleSourceNotIssued), http.StatusForbidden},
		{"other routing error", errUtils.ErrHTTPRequestFailed, http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := startProxy(t, []Mirror{routeErr(tt.err)}, Options{})
			resp, err := http.Get(srv.BaseURL() + "modules/_source/x.tar.gz")
			require.NoError(t, err)
			_, _ = io.Copy(io.Discard, resp.Body)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, tt.want, resp.StatusCode)
		})
	}
}

func TestServer_RouteCredentialHostAppliedToFetches(t *testing.T) {
	gotAuth := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)

	// The upstream is plain http on another host than the route's registry host, so
	// inbound credentials must not reach it.
	mirror := mirrorFunc{
		handles: func(*http.Request) bool { return true },
		route: func(*http.Request) (Route, error) {
			return Route{
				Key:            "objects/x",
				Kind:           KindArtifact,
				Upstream:       UpstreamRequest{URL: upstream.URL + "/x"},
				CredentialHost: "registry.example.com",
			}, nil
		},
	}
	srv := startProxy(t, []Mirror{mirror}, Options{})

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.BaseURL()+"obj/x", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer inbound-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, <-gotAuth)
}
