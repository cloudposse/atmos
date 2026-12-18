//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -destination=mock_release_registry_test.go -package=installer_test github.com/cloudposse/atmos/pkg/toolchain/registry ToolRegistry

package installer_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

const (
	idleTestVersion = "v1.235.1"
	idleTestChunk   = "#!/bin/sh\n"
)

func releaseIdleTestInstaller(t *testing.T, handler http.HandlerFunc, filename, yamlTimeout, envTimeout string) (*installer.Installer, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_URL", server.URL)
	t.Setenv("ATMOS_GITHUB_CLI", "")
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("ATMOS_PRO_GITHUB_TOKEN", "")

	root := t.TempDir()
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_TOOLCHAIN_DOWNLOAD_IDLE_TIMEOUT", envTimeout)
	t.Chdir(root)
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"),
		[]byte("base_path: .\ntoolchain:\n  use_lock_file: false\n  download_idle_timeout: "+yamlTimeout+"\n"), 0o600))
	cfg, err := config.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	cacheDir := t.TempDir()
	mockRegistry := NewMockToolRegistry(gomock.NewController(t))
	mockRegistry.EXPECT().GetToolWithVersion("cloudposse", "atmos", idleTestVersion).DoAndReturn(
		func(owner, name, _ string) (*registry.Tool, error) {
			return &registry.Tool{Type: "github_release", RepoOwner: owner, RepoName: name, Asset: filename}, nil
		},
	).AnyTimes()
	inst := installer.New(installer.WithAtmosConfig(&cfg), installer.WithBinDir(t.TempDir()),
		installer.WithCacheDir(cacheDir), installer.WithConfiguredRegistry(mockRegistry))
	return inst, cacheDir
}

func TestRegularReleaseDownloadContinuousProgress(t *testing.T) {
	filename := installer.EnsureWindowsExeExtension("atmos")
	const chunks = 8
	const interval = 50 * time.Millisecond
	content := strings.Repeat(idleTestChunk, chunks)
	var requests atomic.Int32
	inst, cacheDir := releaseIdleTestInstaller(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/cloudposse/atmos/releases/download/"+idleTestVersion+"/"+filename, r.URL.Path)
		requests.Add(1)
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		for n := range chunks {
			if n > 0 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(interval):
				}
			}
			if _, err := fmt.Fprint(w, idleTestChunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}, filename, "2s", "200ms")

	started := time.Now()
	path, err := inst.Install("cloudposse", "atmos", idleTestVersion)
	require.NoError(t, err)
	elapsed := time.Since(started)
	t.Logf("stream completed in %s with a 200ms idle timeout", elapsed)
	require.Greater(t, elapsed, 200*time.Millisecond)
	require.EqualValues(t, 1, requests.Load())
	assertExactReleaseBytes(t, path, filepath.Join(cacheDir, filename), content)
}

func TestRegularReleaseDownloadStallsAndRetries(t *testing.T) {
	for _, tt := range []struct {
		name        string
		sendHeaders bool
		sendPartial bool
		yamlTimeout string
		envTimeout  string
		wantTimeout time.Duration
	}{
		{name: "before headers", yamlTimeout: "2s", envTimeout: "200ms", wantTimeout: 200 * time.Millisecond},
		{name: "before first byte", sendHeaders: true, yamlTimeout: "250ms", wantTimeout: 250 * time.Millisecond},
		{name: "after partial body", sendHeaders: true, sendPartial: true, yamlTimeout: "2s", envTimeout: "200ms", wantTimeout: 200 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filename := installer.EnsureWindowsExeExtension("atmos")
			content := strings.Repeat(idleTestChunk, 3)
			var requests atomic.Int32
			// The watchdog starts before the request, not when the server flushes
			// headers. Capture the first connection attempt even if the handler
			// is scheduled late, and keep the retry from replacing its timestamp.
			var idleStart atomic.Pointer[time.Time]
			trace := &httptrace.ClientTrace{GetConn: func(string) {
				now := time.Now()
				idleStart.CompareAndSwap(nil, &now)
			}}
			canceled := make(chan time.Time, 1)
			var cachePath string
			inst, cacheDir := releaseIdleTestInstaller(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(content)))
				if requests.Add(1) > 1 {
					assert.NoFileExists(t, cachePath)
					assert.NoFileExists(t, cachePath+".url")
					_, _ = fmt.Fprint(w, content)
					return
				}
				if tt.sendHeaders {
					w.WriteHeader(http.StatusOK)
					if tt.sendPartial {
						// Only body bytes renew the watchdog. Timestamp before
						// writing so a slow return from Flush cannot shorten the window.
						now := time.Now()
						idleStart.Store(&now)
						_, _ = fmt.Fprint(w, idleTestChunk)
					}
					w.(http.Flusher).Flush()
				}
				select {
				case <-r.Context().Done():
					canceled <- time.Now()
				case <-time.After(3 * time.Second):
					t.Error("client did not close the stalled request")
				}
			}, filename, tt.yamlTimeout, tt.envTimeout)
			cachePath = filepath.Join(cacheDir, filename)

			ctx := httptrace.WithClientTrace(t.Context(), trace)
			bin, err := inst.InstallContext(ctx, "cloudposse", "atmos", idleTestVersion)
			require.NoError(t, err)
			select {
			case stopped := <-canceled:
				started := idleStart.Load()
				require.NotNil(t, started)
				elapsed := stopped.Sub(*started)
				t.Logf("selected idle timeout %s, observed request cancellation after %s", tt.wantTimeout, elapsed)
				require.GreaterOrEqual(t, elapsed, tt.wantTimeout-30*time.Millisecond)
				require.Less(t, elapsed, tt.wantTimeout+700*time.Millisecond)
			default:
				t.Fatal("server did not observe request cancellation before retry")
			}
			require.EqualValues(t, 2, requests.Load())
			assertExactReleaseBytes(t, bin, cachePath, content)
		})
	}
}

func assertExactReleaseBytes(t *testing.T, binaryPath, cachePath, content string) {
	t.Helper()
	for _, path := range []string{binaryPath, cachePath} {
		installed, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, content, string(installed))
	}
}
