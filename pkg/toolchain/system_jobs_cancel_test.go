package toolchain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

// Observe the moment the contending installer starts selecting on its context.
type lockWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *lockWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestNativeInstallCancelWhileVersionLocked(t *testing.T) {
	inst := NewInstallerWithBinDir(t.TempDir())
	binary := inst.GetBinaryPath("vendor", "widget", "1.0", "")
	versionDir := filepath.Dir(binary)
	require.NoError(t, os.MkdirAll(filepath.Dir(versionDir), 0o700))
	err := filelock.New(versionDir+".lock").WithExclusive(t.Context(), func() error {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		waiter := &lockWaitContext{Context: ctx, waiting: make(chan struct{})}
		done := make(chan error, 1)
		go func() { _, err := inst.InstallContext(waiter, "vendor", "widget", "1.0"); done <- err }()
		select {
		case <-waiter.waiting:
		case <-time.After(5 * time.Second):
			t.Fatal("installer never waited on the held version lock")
		}
		cancel()
		requireCanceledInstall(t, done)
		return nil
	})
	require.NoError(t, err)
	require.NoFileExists(t, binary)
}

func TestNativePackageJobsCancelDownload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	received := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case received <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, Registries: []schema.ToolchainRegistry{
		{Name: "local", Type: "atmos", Tools: map[string]any{"vendor/widget": map[string]any{"type": "http", "url": server.URL + "/widget", "format": "raw"}}},
	}}}
	plan := packagePlan{cfg: cfg, options: PackageOptions{Action: "install", MaxConcurrency: 1}, native: []string{"vendor/widget@1.0"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- plan.runJobs(ctx) }()
	select {
	case <-received:
	case err := <-done:
		t.Fatalf("worker returned before downloading: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("download never started")
	}
	cancel()
	requireCanceledInstall(t, done)
	require.NoFileExists(t, NewInstallerForConfig(cfg).GetBinaryPath("vendor", "widget", "1.0", ""))
}

func requireCanceledInstall(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("canceled install did not return")
	}
}
