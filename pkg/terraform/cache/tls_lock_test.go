package cache

import (
	"bytes"
	"context"
	"crypto/tls"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	filecache "github.com/cloudposse/atmos/pkg/cache"
)

// unavailableLock is a FileLock that can never be acquired: every call fails with the
// cache lock error without running fn, like a lock held past its timeout.
type unavailableLock struct{}

func (unavailableLock) WithLock(func() error) error { return errUtils.ErrCacheLocked }

func (unavailableLock) WithLockContext(context.Context, func() error) error {
	return errUtils.ErrCacheLocked
}

func (unavailableLock) WithRLock(func() error) error { return errUtils.ErrCacheLocked }

func (unavailableLock) TryWithRLock(func() error) (bool, error) { return false, nil }

func TestEnsureProxyCert_ConcurrentRegenerationLeavesMatchingPair(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cache file locks are a no-op on Windows")
	}

	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	certPath := filepath.Join(dir, tlsCertFile)
	keyPath := filepath.Join(dir, tlsKeyFile)
	require.NoError(t, os.MkdirAll(dir, tlsDirPerm))
	// Start from a certificate every caller must replace, so all of them race to regenerate.
	writeUnconstrainedProxyCert(t, certPath, keyPath)

	const callers = 8
	results := make([]*proxyCert, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = ensureProxyCert(root)
		}()
	}
	close(start)
	wg.Wait()

	certPEM, err := os.ReadFile(certPath)
	require.NoError(t, err)
	keyPEM, err := os.ReadFile(keyPath)
	require.NoError(t, err)
	onDisk, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err, "the certificate and key on disk must belong together")

	generated := 0
	for i := range callers {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i])
		if results[i].Generated {
			generated++
		}
		assert.True(t, bytes.Equal(onDisk.Certificate[0], results[i].Certificate.Certificate[0]),
			"caller %d must serve the certificate that is on disk", i)
	}
	assert.Equal(t, 1, generated, "exactly one caller regenerates; the others reuse its pair")
}

func TestEnsureProxyCert_FallsBackWhenLockUnavailable(t *testing.T) {
	prev := newProxyCertLock
	newProxyCertLock = func(string) filecache.FileLock { return unavailableLock{} }
	t.Cleanup(func() { newProxyCertLock = prev })

	root := t.TempDir()
	got, err := ensureProxyCert(root)
	require.NoError(t, err, "a lock that cannot be acquired must not fail the run")
	require.NotNil(t, got)
	assert.True(t, got.Generated)

	certPEM, err := os.ReadFile(got.CertPEMPath)
	require.NoError(t, err)
	keyPEM, err := os.ReadFile(filepath.Join(filepath.Dir(got.CertPEMPath), tlsKeyFile))
	require.NoError(t, err)
	_, err = tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
}

func TestGenerateAndWriteProxyCert_ReplacesFilesAtomically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), tlsDirName)
	certPath := filepath.Join(dir, tlsCertFile)
	keyPath := filepath.Join(dir, tlsKeyFile)
	_, err := generateAndWriteProxyCert(dir, certPath, keyPath)
	require.NoError(t, err)
	oldCert := statThroughHandle(t, certPath)
	oldKey := statThroughHandle(t, keyPath)

	_, err = generateAndWriteProxyCert(dir, certPath, keyPath)
	require.NoError(t, err)
	newCert, err := os.Stat(certPath)
	require.NoError(t, err)
	newKey, err := os.Stat(keyPath)
	require.NoError(t, err)

	// A rename puts a new file in place; writing in place would keep the same file.
	assert.False(t, os.SameFile(oldCert, newCert), "the certificate must be replaced, not rewritten in place")
	assert.False(t, os.SameFile(oldKey, newKey), "the key must be replaced, not rewritten in place")
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(tlsKeyPerm), newKey.Mode().Perm())
		assert.Equal(t, os.FileMode(tlsCertPerm), newCert.Mode().Perm())
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{tlsCertFile, tlsKeyFile}, names, "no temporary files may be left behind")
}

// statThroughHandle returns the file info of path through an open handle, which
// captures the file's identity now. On Windows os.Stat by path loads the identity
// only when os.SameFile runs, so a replaced file would compare equal to its
// replacement. The handle is closed before returning so it does not block a rename.
func statThroughHandle(t *testing.T, path string) os.FileInfo {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	info, err := f.Stat()
	require.NoError(t, err)
	return info
}
