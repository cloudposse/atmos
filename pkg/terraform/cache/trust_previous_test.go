package cache

import (
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forceCertTrusted overrides the OS trust check for previous certificates.
func forceCertTrusted(t *testing.T, trusted bool) {
	t.Helper()
	prev := certTrustedFunc
	certTrustedFunc = func(*x509.Certificate) bool { return trusted }
	t.Cleanup(func() { certTrustedFunc = prev })
}

// writeCurrentAndPreviousCerts writes a current proxy certificate and a kept previous
// certificate into a tls dir and returns their paths and the previous thumbprint.
func writeCurrentAndPreviousCerts(t *testing.T) (certPath, prevPath, prevThumbprint string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), tlsDirName)
	certPath = filepath.Join(dir, tlsCertFile)
	_, err := generateAndWriteProxyCert(dir, certPath, filepath.Join(dir, tlsKeyFile))
	require.NoError(t, err)

	prevPath = filepath.Join(dir, tlsPreviousCertFile)
	writeUnconstrainedProxyCert(t, prevPath, filepath.Join(t.TempDir(), "unused-key.pem"))
	prev, err := readCertFile(prevPath)
	require.NoError(t, err)
	return certPath, prevPath, certThumbprint(prev)
}

func TestEnsureProxyCert_KeepsPreviousCertWhenReplaced(t *testing.T) {
	forceTrustRequired(t, true)
	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	certPath := filepath.Join(dir, tlsCertFile)
	require.NoError(t, os.MkdirAll(dir, tlsDirPerm))
	writeUnconstrainedProxyCert(t, certPath, filepath.Join(dir, tlsKeyFile))
	oldCert, err := readCertFile(certPath)
	require.NoError(t, err)

	got, err := ensureProxyCert(root)
	require.NoError(t, err)
	require.True(t, got.Replaced)

	prevPath := filepath.Join(dir, tlsPreviousCertFile)
	data, err := os.ReadFile(prevPath)
	require.NoError(t, err, "the replaced certificate must be kept")
	assert.NotContains(t, string(data), "PRIVATE KEY", "only the certificate is kept, never its key")
	prev, err := readCertFile(prevPath)
	require.NoError(t, err)
	assert.Equal(t, oldCert.Raw, prev.Raw)
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(prevPath)
		require.NoError(t, statErr)
		assert.Equal(t, os.FileMode(tlsCertPerm), info.Mode().Perm())
	}

	// A second replacement keeps the older copy whose entry has not been removed yet.
	writeUnconstrainedProxyCert(t, certPath, filepath.Join(dir, tlsKeyFile))
	_, err = ensureProxyCert(root)
	require.NoError(t, err)
	again, err := readCertFile(prevPath)
	require.NoError(t, err)
	assert.Equal(t, oldCert.Raw, again.Raw)
}

func TestEnsureProxyCert_NoPreviousCertWhereTrustIsAutomatic(t *testing.T) {
	forceTrustRequired(t, false)
	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	require.NoError(t, os.MkdirAll(dir, tlsDirPerm))
	writeUnconstrainedProxyCert(t, filepath.Join(dir, tlsCertFile), filepath.Join(dir, tlsKeyFile))

	got, err := ensureProxyCert(root)
	require.NoError(t, err)
	require.True(t, got.Replaced)
	_, err = os.Stat(filepath.Join(dir, tlsPreviousCertFile))
	assert.True(t, os.IsNotExist(err), "nothing to clean up where no OS trust entry is made")
}

func TestInstallTrust_RemovesTrustedPreviousCert(t *testing.T) {
	tests := []struct {
		name          string
		goos          string
		githubActions bool
		// The command expected after the install command, with "<prev>" and
		// "<thumbprint>" substituted.
		wantRemove []string
	}{
		{name: "darwin login keychain", goos: "darwin", wantRemove: []string{macosSecurityCommand, "remove-trusted-cert", "<prev>"}},
		{name: "darwin system keychain", goos: "darwin", githubActions: true, wantRemove: []string{"sudo", macosSecurityCommand, "delete-certificate", "-Z", "<thumbprint>", macosSystemKeychainPath}},
		{name: "windows certutil", goos: "windows", githubActions: true, wantRemove: []string{"certutil", "-delstore", "-enterprise", "Root", "<thumbprint>"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands := forceTrustPlatform(t, tt.goos, nil)
			forceGitHubActions(t, tt.githubActions)
			forceCertTrusted(t, true)
			certPath, prevPath, thumbprint := writeCurrentAndPreviousCerts(t)

			require.NoError(t, InstallTrust(certPath))

			require.Len(t, *commands, 2, "install the new certificate, then remove the previous one")
			last := (*commands)[1]
			got := append([]string{last.name}, last.args...)
			replacer := strings.NewReplacer("<prev>", prevPath, "<thumbprint>", thumbprint)
			want := make([]string, 0, len(tt.wantRemove))
			for _, w := range tt.wantRemove {
				want = append(want, replacer.Replace(w))
			}
			assert.Equal(t, want, got)
			assert.NotContains(t, got, certCommonName, "the previous entry must not be matched by the shared subject name")
			_, err := os.Stat(prevPath)
			assert.True(t, os.IsNotExist(err), "the previous certificate copy is deleted once its entry is removed")
		})
	}
}

func TestInstallTrust_WindowsRemovesPreviousCertNatively(t *testing.T) {
	forceTrustPlatform(t, "windows", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	var installed, removed []string
	forceWindowsTrustFuncs(t,
		func(p string) error { installed = append(installed, p); return nil },
		func(p string) error { removed = append(removed, p); return nil },
	)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	require.NoError(t, InstallTrust(certPath))
	assert.Equal(t, []string{certPath}, installed)
	assert.Equal(t, []string{prevPath}, removed, "the native remover matches the exact previous certificate")
}

func TestInstallTrust_PreviousCertNotTrustedIsQuietNoop(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, false)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	require.NoError(t, InstallTrust(certPath))
	require.Len(t, *commands, 1, "only the install command runs")
	assert.Equal(t, "add-trusted-cert", (*commands)[0].args[0])
	_, err := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(err))
}

func TestInstallTrust_PreviousCertRemovalFailureKeepsFile(t *testing.T) {
	forceTrustPlatform(t, "darwin", func(_ string, args ...string) error {
		if args[0] == "remove-trusted-cert" {
			return errors.New("user canceled")
		}
		return nil
	})
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	require.NoError(t, InstallTrust(certPath), "the new certificate is trusted; the previous entry only warns")
	_, err := os.Stat(prevPath)
	assert.NoError(t, err, "the copy is kept so the next trust run can retry")
}

func TestInstallTrust_IgnoresPreviousCopyOfCurrentCert(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)
	current, err := os.ReadFile(certPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(prevPath, current, tlsCertPerm))

	require.NoError(t, InstallTrust(certPath))
	require.Len(t, *commands, 1, "the current certificate's entry must never be removed")
}

func TestRemoveTrust_RemovesPreviousThenCurrent(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", nil)
	forceGitHubActions(t, true)
	forceCertTrusted(t, true)
	certPath, prevPath, thumbprint := writeCurrentAndPreviousCerts(t)

	require.NoError(t, RemoveTrust(certPath))
	require.Len(t, *commands, 2)
	assert.Equal(t, []string{macosSecurityCommand, "delete-certificate", "-Z", thumbprint, macosSystemKeychainPath}, (*commands)[0].args)
	assert.Equal(t, []string{macosSecurityCommand, "delete-certificate", "-c", certCommonName, macosSystemKeychainPath}, (*commands)[1].args)
	_, err := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(err))
}

func TestRemoveTrust_ReportsPreviousCertFailure(t *testing.T) {
	commands := forceTrustPlatform(t, "darwin", func(_ string, args ...string) error {
		if strings.HasSuffix(args[len(args)-1], tlsPreviousCertFile) {
			return errors.New("keychain denied")
		}
		return nil
	})
	forceGitHubActions(t, false)
	forceCertTrusted(t, true)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)

	err := RemoveTrust(certPath)
	require.Error(t, err)
	require.Len(t, *commands, 2, "the current certificate is still removed")
	assert.Equal(t, []string{"remove-trusted-cert", certPath}, (*commands)[1].args)
	_, statErr := os.Stat(prevPath)
	assert.NoError(t, statErr, "the copy is kept so untrust can retry")
}

func TestRemovePreviousTrust_DropsUnreadableCopy(t *testing.T) {
	forceTrustPlatform(t, "darwin", nil)
	certPath, prevPath, _ := writeCurrentAndPreviousCerts(t)
	require.NoError(t, os.WriteFile(prevPath, []byte("not a certificate"), tlsCertPerm))

	removed, err := removePreviousTrust(certPath)
	require.NoError(t, err)
	assert.False(t, removed)
	_, statErr := os.Stat(prevPath)
	assert.True(t, os.IsNotExist(statErr))
}

func TestSystemTrustsCert_UntrustedSelfSignedCert(t *testing.T) {
	ca, _ := newProxyCA(t)
	assert.False(t, systemTrustsCert(ca), "a freshly generated certificate is in no OS trust store")
}
