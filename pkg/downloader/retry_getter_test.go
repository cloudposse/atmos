package downloader

//go:generate go run go.uber.org/mock/mockgen -destination=mock_getter_test.go -package=downloader github.com/hashicorp/go-getter Getter

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-getter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests configure.
var (
	_ = schema.RetryConfig{MaxAttempts: nil, MaxElapsedTime: nil, InitialDelay: nil, BackoffStrategy: schema.BackoffConstant}
	_ = schema.AtmosConfiguration{Edition: ""}
)

// steppingClock advances virtual time on every backoff wait, so retry tests never sleep. When
// block is set, a wait calls it and never fires, which lets a test cancel during the backoff.
type steppingClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
	block func()
}

func newSteppingClock() *steppingClock {
	return &steppingClock{now: time.Unix(0, 0)}
}

func (c *steppingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *steppingClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.waits = append(c.waits, d)
	now, block := c.now, c.block
	c.mu.Unlock()
	fired := make(chan time.Time, 1)
	if block != nil {
		block()
		return fired
	}
	fired <- now
	return fired
}

func (c *steppingClock) waitCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waits)
}

// isolateDownloadEnv keeps tests away from the developer's home, XDG directories and tokens.
func isolateDownloadEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, filepath.Join(home, key))
	}
	for _, key := range []string{"GITHUB_TOKEN", "ATMOS_GITHUB_TOKEN", "ATMOS_PRO_GITHUB_TOKEN", "ATMOS_GITHUB_CLI"} {
		t.Setenv(key, "")
	}
}

// constantRetry returns a policy with a fixed one-second backoff and the given attempt limit.
func constantRetry(attempts int) *schema.RetryConfig {
	delay := time.Second
	return &schema.RetryConfig{MaxAttempts: &attempts, InitialDelay: &delay, BackoffStrategy: schema.BackoffConstant}
}

type retryHarness struct {
	native  *MockGetter
	getter  *retryingGetter
	clock   *steppingClock
	retries []int
	cancel  context.CancelFunc
}

func newRetryHarness(t *testing.T, config *schema.RetryConfig) *retryHarness {
	t.Helper()
	isolateDownloadEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h := &retryHarness{native: NewMockGetter(gomock.NewController(t)), clock: newSteppingClock(), cancel: cancel}
	h.getter = &retryingGetter{
		Getter:  h.native,
		ctx:     ctx,
		config:  config,
		clock:   h.clock,
		onRetry: func(attempt int) { h.retries = append(h.retries, attempt) },
	}
	return h
}

func sourceURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

func TestRetryingGetterRetriesTransientFailures(t *testing.T) {
	for name, failure := range transientDownloadErrors() {
		t.Run(name, func(t *testing.T) {
			h := newRetryHarness(t, constantRetry(5))
			u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/module")
			dst := t.TempDir()
			gomock.InOrder(
				h.native.EXPECT().Get(dst, u).Return(failure),
				h.native.EXPECT().Get(dst, u).Return(failure),
				h.native.EXPECT().Get(dst, u).Return(nil),
			)

			require.NoError(t, h.getter.Get(dst, u))
			assert.Equal(t, []int{2, 3}, h.retries)
			assert.Equal(t, 2, h.clock.waitCount())
		})
	}
}

func TestRetryingGetterDoesNotRetryPermanentFailures(t *testing.T) {
	for name, failure := range permanentDownloadErrors() {
		t.Run(name, func(t *testing.T) {
			h := newRetryHarness(t, constantRetry(5))
			u := sourceURL(t, "oci://ghcr.io/org/module:1.0.0")
			dst := t.TempDir()
			h.native.EXPECT().Get(dst, u).Return(failure).Times(1)

			err := h.getter.Get(dst, u)
			require.ErrorIs(t, err, failure)
			assert.Empty(t, h.retries)
			assert.Zero(t, h.clock.waitCount())
		})
	}
}

func TestRetryingGetterHonorsMaxAttempts(t *testing.T) {
	h := newRetryHarness(t, constantRetry(4))
	u := sourceURL(t, "hg::https://hg.example.com/repo")
	dst := t.TempDir()
	failure := errors.New("hg exited with 255: abort: HTTP Error 503: Service Unavailable")
	h.native.EXPECT().Get(dst, u).Return(failure).Times(4)

	err := h.getter.Get(dst, u)
	require.ErrorIs(t, err, failure)
	assert.Contains(t, err.Error(), "max attempts (4) exceeded")
	assert.Equal(t, []int{2, 3, 4}, h.retries)
	assert.Equal(t, 3, h.clock.waitCount())
}

func TestRetryingGetterHonorsMaxElapsedTime(t *testing.T) {
	delay, elapsed := 2*time.Second, 5*time.Second
	h := newRetryHarness(t, &schema.RetryConfig{
		InitialDelay:    &delay,
		MaxElapsedTime:  &elapsed,
		BackoffStrategy: schema.BackoffConstant,
	})
	u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/module")
	dst := t.TempDir()
	failure := s3StatusError(503)
	// Attempts start at 0s, 2s and 4s; the attempt due at 6s is past the 5s budget.
	h.native.EXPECT().Get(dst, u).Return(failure).Times(3)

	err := h.getter.Get(dst, u)
	var budget retry.MaxElapsedTimeError
	require.ErrorAs(t, err, &budget)
	assert.Equal(t, elapsed, budget.MaxElapsedTime)
	require.ErrorIs(t, err, failure, "the last download error is kept next to the budget error")
}

func TestRetryingGetterStopsOnCancellation(t *testing.T) {
	u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/module")

	t.Run("cancelled during an attempt", func(t *testing.T) {
		h := newRetryHarness(t, constantRetry(5))
		dst := t.TempDir()
		h.native.EXPECT().Get(dst, u).DoAndReturn(func(string, *url.URL) error {
			h.cancel()
			return s3StatusError(503)
		}).Times(1)

		require.Error(t, h.getter.Get(dst, u))
		assert.Empty(t, h.retries)
	})

	t.Run("cancelled during the backoff", func(t *testing.T) {
		h := newRetryHarness(t, constantRetry(5))
		h.clock.block = h.cancel
		dst := t.TempDir()
		h.native.EXPECT().Get(dst, u).Return(s3StatusError(503)).Times(1)

		err := h.getter.Get(dst, u)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, h.retries)
	})

	t.Run("cancelled before the first attempt", func(t *testing.T) {
		h := newRetryHarness(t, constantRetry(5))
		h.cancel()

		require.ErrorIs(t, h.getter.Get(t.TempDir(), u), context.Canceled)
	})
}

func TestRetryingGetterCleansPartialDirectoryBetweenAttempts(t *testing.T) {
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "oci://ghcr.io/org/module:1.0.0")
	root := t.TempDir()
	dst := filepath.Join(root, "dest")
	require.NoError(t, os.MkdirAll(dst, 0o755))
	writeFile(t, filepath.Join(dst, "keep.txt"), "owned by the caller")
	writeFile(t, filepath.Join(root, "sibling.txt"), "outside the destination")

	gomock.InOrder(
		h.native.EXPECT().Get(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
			writeFile(t, filepath.Join(dst, "partial.txt"), "half a layer")
			writeFile(t, filepath.Join(dst, "nested", "layer.bin"), "half a layer")
			return s3StatusError(502)
		}),
		h.native.EXPECT().Get(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
			assert.NoFileExists(t, filepath.Join(dst, "partial.txt"))
			assert.NoDirExists(t, filepath.Join(dst, "nested"))
			assert.FileExists(t, filepath.Join(dst, "keep.txt"))
			writeFile(t, filepath.Join(dst, "main.tf"), "complete")
			return nil
		}),
	)

	require.NoError(t, h.getter.Get(dst, u))
	assert.FileExists(t, filepath.Join(dst, "main.tf"))
	assert.FileExists(t, filepath.Join(dst, "keep.txt"))
	assert.FileExists(t, filepath.Join(root, "sibling.txt"))
}

func TestRetryingGetterRemovesPartialFileBetweenAttempts(t *testing.T) {
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/module.tgz")
	root := t.TempDir()
	dst := filepath.Join(root, "archive")
	writeFile(t, filepath.Join(root, "sibling.txt"), "outside the destination")

	gomock.InOrder(
		h.native.EXPECT().GetFile(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
			writeFile(t, dst, "truncated")
			return s3StatusError(500)
		}),
		h.native.EXPECT().GetFile(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
			assert.NoFileExists(t, dst)
			writeFile(t, dst, "complete")
			return nil
		}),
	)

	require.NoError(t, h.getter.GetFile(dst, u))
	assert.Equal(t, "complete", readFile(t, dst))
	assert.FileExists(t, filepath.Join(root, "sibling.txt"))
}

func TestRetryingGetterKeepsPreexistingFile(t *testing.T) {
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/module.tgz")
	dst := filepath.Join(t.TempDir(), "archive")
	writeFile(t, dst, "original")

	gomock.InOrder(
		h.native.EXPECT().GetFile(dst, u).Return(s3StatusError(503)),
		h.native.EXPECT().GetFile(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
			assert.Equal(t, "original", readFile(t, dst), "a file the download did not create is never deleted")
			return nil
		}),
	)

	require.NoError(t, h.getter.GetFile(dst, u))
}

func TestRetryingGetterRetriesClientMode(t *testing.T) {
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "s3::https://s3.amazonaws.com/bucket/prefix")
	gomock.InOrder(
		h.native.EXPECT().ClientMode(u).Return(getter.ClientModeInvalid, s3StatusError(503)),
		h.native.EXPECT().ClientMode(u).Return(getter.ClientModeDir, nil),
	)

	mode, err := h.getter.ClientMode(u)
	require.NoError(t, err)
	assert.Equal(t, getter.ClientModeDir, mode)
	assert.Equal(t, []int{2}, h.retries)
}

func TestRetryingGetterDoesNotRetryAnExhaustedNestedDownload(t *testing.T) {
	h := newRetryHarness(t, constantRetry(2))
	u := sourceURL(t, "https://registry.example.com/module/")
	dst := t.TempDir()
	h.native.EXPECT().Get(dst, u).Return(s3StatusError(503)).Times(2)
	outer := &retryingGetter{Getter: h.getter, ctx: h.getter.ctx, config: constantRetry(3), clock: h.clock}

	require.Error(t, outer.Get(dst, u))
	assert.Equal(t, 1, h.clock.waitCount(), "only the inner download backs off")
}

func TestRetryingGetterLogsRetriesWithoutAnObserver(t *testing.T) {
	h := newRetryHarness(t, constantRetry(2))
	h.getter.onRetry = nil
	u := sourceURL(t, "https://example.com/module.tgz")
	dst := filepath.Join(t.TempDir(), "archive")
	gomock.InOrder(
		h.native.EXPECT().GetFile(dst, u).Return(s3StatusError(503)),
		h.native.EXPECT().GetFile(dst, u).Return(nil),
	)

	require.NoError(t, h.getter.GetFile(dst, u))
}

func TestRetryingGetterRejectsAnInvalidPolicy(t *testing.T) {
	zero := 0
	elapsed := time.Second
	h := newRetryHarness(t, &schema.RetryConfig{MaxAttempts: &zero, MaxElapsedTime: &elapsed})
	u := sourceURL(t, "https://example.com/module.tgz")

	err := h.getter.GetFile(filepath.Join(t.TempDir(), "archive"), u)
	require.ErrorIs(t, err, retry.ErrMaxAttemptsMustBePositive)
}

func TestRetryingGetterStopsWhenCleanupFails(t *testing.T) {
	skipWithoutPermissionChecks(t)
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "https://example.com/module/")
	dst := t.TempDir()
	locked := filepath.Join(dst, "locked")
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	h.native.EXPECT().Get(dst, u).DoAndReturn(func(dst string, _ *url.URL) error {
		writeFile(t, filepath.Join(locked, "layer.bin"), "partial")
		require.NoError(t, os.Chmod(locked, 0o500))
		return s3StatusError(503)
	}).Times(1)

	err := h.getter.Get(dst, u)
	require.ErrorIs(t, err, errUtils.ErrDownloadRetryCleanup)
	assert.Empty(t, h.retries)
}

func TestRetryingGetterRunsOnceWhenDestinationIsUnreadable(t *testing.T) {
	skipWithoutPermissionChecks(t)
	h := newRetryHarness(t, constantRetry(3))
	u := sourceURL(t, "https://example.com/module/")
	dst := filepath.Join(t.TempDir(), "unreadable")
	require.NoError(t, os.MkdirAll(dst, 0o700))
	require.NoError(t, os.Chmod(dst, 0o000))
	t.Cleanup(func() { _ = os.Chmod(dst, 0o700) })
	failure := s3StatusError(503)
	h.native.EXPECT().Get(dst, u).Return(failure).Times(1)

	require.ErrorIs(t, h.getter.Get(dst, u), failure)
}

func skipWithoutPermissionChecks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}
