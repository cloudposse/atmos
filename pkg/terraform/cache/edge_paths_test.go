package cache

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestResolveRoot_UnexpandableLocation(t *testing.T) {
	_, err := resolveRoot(&schema.TerraformCacheConfig{Location: "~nosuchuser/cache"})
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
}

func TestResolveRoot_DefaultRootCannotBeCreated(t *testing.T) {
	// The XDG cache home is a regular file, so the default root cannot be created below it.
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
	t.Setenv("ATMOS_XDG_CACHE_HOME", blocker)

	_, err := resolveRoot(&schema.TerraformCacheConfig{})
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
}

func TestEnsureProxyCert_TLSDirCannotBeCreated(t *testing.T) {
	root := t.TempDir()
	// A file where the tls directory belongs.
	require.NoError(t, os.WriteFile(filepath.Join(root, tlsDirName), []byte("x"), 0o644))

	got, err := ensureProxyCert(root)
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	assert.Nil(t, got)
}

func TestEnsureProxyCert_GenerationFailureIsReturned(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	// A non-empty directory where the key file belongs cannot be replaced by a file.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, tlsKeyFile, "child"), 0o755))

	got, err := ensureProxyCert(root)
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	assert.Nil(t, got)
}

func TestLoadProxyCert_RejectsGarbageCertificateData(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, tlsCertFile)
	keyPath := filepath.Join(dir, tlsKeyFile)
	// A valid pair, then a certificate block whose bytes are not a certificate.
	writeUnconstrainedProxyCert(t, certPath, keyPath)
	bad := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	require.NoError(t, os.WriteFile(certPath, bad, tlsCertPerm))

	_, ok := loadProxyCert(certPath, keyPath)
	assert.False(t, ok)
}

func TestRemoveTrustByThumbprint_NoopWithoutOSTrustStore(t *testing.T) {
	commands := forceTrustPlatform(t, "linux", nil)

	require.NoError(t, removeTrustByThumbprint(filepath.Join(t.TempDir(), "x.pem"), "ABCDEF"))
	assert.Empty(t, *commands, "no OS command runs where trust is handled through SSL_CERT_FILE")
}

func TestRemovePreviousTrust_NoPreviousCopy(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	removed, err := removePreviousTrust(filepath.Join(t.TempDir(), tlsCertFile))
	require.NoError(t, err)
	assert.False(t, removed)
	assert.Empty(t, *commands)
}

func TestRemovePreviousTrust_PreviousEqualToCurrentRunsNoCommand(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)
	current, err := os.ReadFile(certPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(prevPath, current, tlsCertPerm))

	removed, err := removePreviousTrust(certPath)
	require.NoError(t, err)
	assert.False(t, removed)
	assert.Empty(t, *commands)
	_, statErr := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(statErr), "the redundant copy is dropped")
}

func TestRemovePreviousTrust_UntrustedPreviousIsDropped(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, false)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	removed, err := removePreviousTrust(certPath)
	require.NoError(t, err)
	assert.False(t, removed)
	assert.Empty(t, *commands)
	_, statErr := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(statErr))
}

func TestRemovePreviousTrust_TrustedPreviousIsRemoved(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	removed, err := removePreviousTrust(certPath)
	require.NoError(t, err)
	assert.True(t, removed)
	require.Len(t, *commands, 1)
	assert.Equal(t, []string{"remove-trusted-cert", prevPath}, (*commands)[0].args)
	_, statErr := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(statErr))
}

func TestRemovePreviousTrust_RemovalErrorKeepsFile(t *testing.T) {
	forceTrustPlatform(t, "darwin", func(string, ...string) error { return errors.New("keychain denied") })
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	removed, err := removePreviousTrust(certPath)
	require.Error(t, err)
	assert.False(t, removed)
	_, statErr := os.Stat(prevPath)
	assert.NoError(t, statErr, "the copy stays so a later run can retry")
}

func TestKeepPreviousProxyCert_SkipsUnusableCurrentCert(t *testing.T) {
	forceTrustRequired(t, true)

	tests := []struct {
		name  string
		write func(t *testing.T, certPath string)
	}{
		{name: "missing file", write: func(*testing.T, string) {}},
		{name: "not PEM", write: func(t *testing.T, p string) { require.NoError(t, os.WriteFile(p, []byte("nope"), 0o644)) }},
		{name: "wrong block type", write: func(t *testing.T, p string) {
			require.NoError(t, os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")}), 0o644))
		}},
		{name: "unparsable certificate", write: func(t *testing.T, p string) {
			require.NoError(t, os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")}), 0o644))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			certPath := filepath.Join(dir, tlsCertFile)
			tt.write(t, certPath)

			keepPreviousProxyCert(dir, certPath)
			_, err := os.Stat(filepath.Join(dir, tlsPreviousCertFile))
			assert.True(t, os.IsNotExist(err), "nothing is kept for an unusable certificate")
		})
	}
}

func TestKeepPreviousProxyCert_KeepsExistingPreviousCopy(t *testing.T) {
	forceTrustRequired(t, true)
	dir := t.TempDir()
	certPath := filepath.Join(dir, tlsCertFile)
	writeUnconstrainedProxyCert(t, certPath, filepath.Join(dir, tlsKeyFile))
	prevPath := filepath.Join(dir, tlsPreviousCertFile)
	require.NoError(t, os.WriteFile(prevPath, []byte("older"), 0o644))

	keepPreviousProxyCert(dir, certPath)
	got, err := os.ReadFile(prevPath)
	require.NoError(t, err)
	assert.Equal(t, "older", string(got), "the older previous certificate is not overwritten")
}

func TestKeepPreviousProxyCert_WriteFailureIsIgnored(t *testing.T) {
	forceTrustRequired(t, true)
	certDir := t.TempDir()
	certPath := filepath.Join(certDir, tlsCertFile)
	writeUnconstrainedProxyCert(t, certPath, filepath.Join(certDir, tlsKeyFile))
	// The target directory is a file, so the copy cannot be written.
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	keepPreviousProxyCert(blocker, certPath)
	_, err := os.Stat(filepath.Join(blocker, tlsPreviousCertFile))
	assert.Error(t, err)
}

func TestSystemTrustsCert_ClampsCheckTimeIntoValidity(t *testing.T) {
	// Expired and not-yet-valid certificates are still evaluated (and rejected for
	// lack of trust) without panicking or failing on the validity period itself.
	for name, validity := range map[string][2]time.Duration{
		"expired":   {-48 * time.Hour, -24 * time.Hour},
		"not yet":   {24 * time.Hour, 48 * time.Hour},
		"currently": {-time.Hour, time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			_, signer := newProxyCA(t)
			now := time.Now()
			template := &x509.Certificate{
				SerialNumber:          big.NewInt(7),
				Subject:               pkix.Name{CommonName: "clamp"},
				NotBefore:             now.Add(validity[0]),
				NotAfter:              now.Add(validity[1]),
				KeyUsage:              x509.KeyUsageCertSign,
				BasicConstraintsValid: true,
				IsCA:                  true,
			}
			der, err := x509.CreateCertificate(rand.Reader, template, template, signer.Public(), signer)
			require.NoError(t, err)
			cert, err := x509.ParseCertificate(der)
			require.NoError(t, err)
			assert.False(t, systemTrustsCert(cert))
		})
	}
}
