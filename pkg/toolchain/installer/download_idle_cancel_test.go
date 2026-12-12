package installer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

func TestRegularReleaseDownloadCallerCancellation(t *testing.T) {
	const version = "v1.235.1"
	const chunk = "#!/bin/sh\n"
	filename := EnsureWindowsExeExtension("atmos")
	content := strings.Repeat(chunk, 3)
	var requests atomic.Int32
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		if requests.Add(1) > 1 {
			_, _ = fmt.Fprint(w, content)
			return
		}
		_, _ = fmt.Fprint(w, chunk)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(3 * time.Second):
			t.Error("client did not close the canceled request")
		}
	}))
	defer server.Close()
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_URL", server.URL)
	t.Setenv("ATMOS_GITHUB_CLI", "")
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("ATMOS_PRO_GITHUB_TOKEN", "")
	inst := New(WithBinDir(t.TempDir()), WithCacheDir(t.TempDir()),
		WithConfiguredRegistry(&verifierBootstrapRegistry{tool: &registry.Tool{
			Type: "github_release", RepoOwner: "cloudposse", RepoName: "atmos", Asset: filename,
		}}))
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(context.Canceled)
	callerErr := errors.New("caller stopped the install")
	inst.downloadProgress = func(downloaded, _ int64) {
		if downloaded > 0 {
			cancel(callerErr)
		}
	}
	_, err := inst.installWithVersionLock(ctx, "cloudposse", "atmos", version, nil)
	require.ErrorIs(t, err, callerErr)
	require.NotErrorIs(t, err, errDownloadStalled)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not observe caller cancellation")
	}
	require.EqualValues(t, 1, requests.Load())
	cachePath := filepath.Join(inst.cacheDir, filename)
	assert.NoFileExists(t, cachePath)
	assert.NoFileExists(t, cacheSourceURLPath(cachePath))
	entries, err := os.ReadDir(inst.cacheDir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.Equal(t, filename+".lock", entry.Name())
	}

	inst.downloadProgress = nil
	bin, err := inst.Install("cloudposse", "atmos", version)
	require.NoError(t, err)
	require.EqualValues(t, 2, requests.Load())
	for _, path := range []string{bin, cachePath} {
		installed, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, content, string(installed))
	}
}
