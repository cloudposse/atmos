package cache

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newProxyCA generates the proxy certificate in a temp dir and returns it parsed,
// together with its signing key.
func newProxyCA(t *testing.T) (*x509.Certificate, crypto.Signer) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), tlsDirName)
	cert, err := generateAndWriteProxyCert(dir, filepath.Join(dir, tlsCertFile), filepath.Join(dir, tlsKeyFile))
	require.NoError(t, err)
	ca, err := x509.ParseCertificate(cert.Certificate[0])
	require.NoError(t, err)
	signer, ok := cert.PrivateKey.(crypto.Signer)
	require.True(t, ok)
	return ca, signer
}

// issueCert signs a certificate for the given names with the proxy CA key.
func issueCert(t *testing.T, ca *x509.Certificate, caKey crypto.Signer, isCA bool, dnsNames []string, ips []net.IP) (*x509.Certificate, crypto.Signer) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	require.NoError(t, err)
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "issued"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	issued, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return issued, key
}

func verifyAgainstProxyCA(ca, leaf *x509.Certificate, host string, intermediates ...*x509.Certificate) error {
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	inter := x509.NewCertPool()
	for _, c := range intermediates {
		inter.AddCert(c)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: inter,
		DNSName:       host,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err
}

func TestGenerateAndWriteProxyCert_LimitedToLoopback(t *testing.T) {
	ca, _ := newProxyCA(t)

	assert.True(t, ca.PermittedDNSDomainsCritical, "name constraints must be critical")
	assert.Equal(t, []string{"localhost"}, ca.PermittedDNSDomains)
	require.Len(t, ca.PermittedIPRanges, 2)
	assert.Equal(t, "127.0.0.1/32", ca.PermittedIPRanges[0].String())
	assert.Equal(t, "::1/128", ca.PermittedIPRanges[1].String())
	assert.Equal(t, 0, ca.MaxPathLen)
	assert.True(t, ca.MaxPathLenZero, "path length must be limited to zero")
	assert.True(t, hasLoopbackConstraints(ca))
}

func TestProxyCA_OnlyValidatesLoopbackNames(t *testing.T) {
	ca, caKey := newProxyCA(t)

	t.Run("the proxy certificate itself verifies for every loopback name", func(t *testing.T) {
		for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
			assert.NoError(t, verifyAgainstProxyCA(ca, ca, host), host)
		}
	})

	t.Run("certificates it signs for loopback names verify", func(t *testing.T) {
		leaf, _ := issueCert(t, ca, caKey, false, []string{"localhost"},
			[]net.IP{net.IPv4(loopbackV4, 0, 0, 1), net.IPv6loopback})
		for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
			assert.NoError(t, verifyAgainstProxyCA(ca, leaf, host), host)
		}
	})

	t.Run("certificates it signs for other hosts are rejected", func(t *testing.T) {
		cases := []struct {
			name string
			dns  []string
			ips  []net.IP
			host string
		}{
			{name: "public DNS name", dns: []string{"example.com"}, host: "example.com"},
			{name: "registry DNS name", dns: []string{"registry.terraform.io"}, host: "registry.terraform.io"},
			{name: "loopback plus other DNS name", dns: []string{"localhost", "example.com"}, host: "localhost"},
			{name: "non-loopback IPv4", ips: []net.IP{net.IPv4(10, 0, 0, 1)}, host: "10.0.0.1"},
			{name: "other loopback IPv4", ips: []net.IP{net.IPv4(loopbackV4, 0, 0, 2)}, host: "127.0.0.2"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				leaf, _ := issueCert(t, ca, caKey, false, tc.dns, tc.ips)
				err := verifyAgainstProxyCA(ca, leaf, tc.host)
				require.Error(t, err)
				var invalid x509.CertificateInvalidError
				require.ErrorAs(t, err, &invalid)
				assert.Equal(t, x509.CANotAuthorizedForThisName, invalid.Reason)
			})
		}
	})

	t.Run("it cannot sign an intermediate CA", func(t *testing.T) {
		inter, interKey := issueCert(t, ca, caKey, true, []string{"localhost"}, nil)
		leaf, _ := issueCert(t, inter, interKey, false, []string{"localhost"}, nil)
		err := verifyAgainstProxyCA(ca, leaf, "localhost", inter)
		require.Error(t, err)
		var invalid x509.CertificateInvalidError
		require.ErrorAs(t, err, &invalid)
		assert.Equal(t, x509.TooManyIntermediates, invalid.Reason)
	})
}

func TestProxyCA_TLSHandshakeWithLocalhostServerName(t *testing.T) {
	srv, certPath, _ := newProxyTLSServer(t)

	certPEM, err := os.ReadFile(certPath)
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(certPEM))

	for _, serverName := range []string{"localhost", "127.0.0.1"} {
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{
			RootCAs:    pool,
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		})
		require.NoError(t, err, serverName)
		require.NoError(t, conn.Close())
	}
}

func TestHasLoopbackConstraints_RejectsOtherConstraintSets(t *testing.T) {
	valid := func() *x509.Certificate {
		return &x509.Certificate{
			PermittedDNSDomainsCritical: true,
			PermittedDNSDomains:         []string{"localhost"},
			PermittedIPRanges:           loopbackIPRanges(),
			MaxPathLenZero:              true,
		}
	}
	require.True(t, hasLoopbackConstraints(valid()))

	cases := map[string]func(c *x509.Certificate){
		"no constraints":           func(c *x509.Certificate) { *c = x509.Certificate{MaxPathLen: -1} },
		"constraints not critical": func(c *x509.Certificate) { c.PermittedDNSDomainsCritical = false },
		"no path length limit":     func(c *x509.Certificate) { c.MaxPathLenZero = false; c.MaxPathLen = -1 },
		"other DNS domain":         func(c *x509.Certificate) { c.PermittedDNSDomains = []string{"example.com"} },
		"extra DNS domain":         func(c *x509.Certificate) { c.PermittedDNSDomains = append(c.PermittedDNSDomains, "example.com") },
		"missing IP range":         func(c *x509.Certificate) { c.PermittedIPRanges = c.PermittedIPRanges[:1] },
		"wider IP range": func(c *x509.Certificate) {
			c.PermittedIPRanges[0] = &net.IPNet{IP: net.IPv4(loopbackV4, 0, 0, 0).To4(), Mask: net.CIDRMask(8, ipv4HostBits)}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := valid()
			mutate(c)
			assert.False(t, hasLoopbackConstraints(c))
		})
	}
}

func TestEnsureProxyCert_ReplacesCertWithoutConstraints(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	certPath := filepath.Join(dir, tlsCertFile)
	keyPath := filepath.Join(dir, tlsKeyFile)
	require.NoError(t, os.MkdirAll(dir, tlsDirPerm))
	writeUnconstrainedProxyCert(t, certPath, keyPath)
	oldCert, err := os.ReadFile(certPath)
	require.NoError(t, err)
	oldKey, err := os.ReadFile(keyPath)
	require.NoError(t, err)

	got, err := ensureProxyCert(root)
	require.NoError(t, err)
	assert.True(t, got.Generated, "a certificate without the loopback constraints must be regenerated")
	assert.True(t, got.Replaced, "regenerating over an existing certificate must set Replaced")

	newCert, err := os.ReadFile(certPath)
	require.NoError(t, err)
	newKey, err := os.ReadFile(keyPath)
	require.NoError(t, err)
	assert.False(t, bytes.Equal(oldCert, newCert), "certificate file must be rewritten")
	assert.False(t, bytes.Equal(oldKey, newKey), "key file must be rewritten")

	leaf, err := x509.ParseCertificate(got.Certificate.Certificate[0])
	require.NoError(t, err)
	assert.True(t, hasLoopbackConstraints(leaf))

	msg := proxyCertRenewalWarning(got, true)
	assert.Contains(t, msg, certPath)
	assert.Contains(t, msg, "atmos terraform cache trust")
}

func TestEnsureProxyCert_ReplacesMismatchedKeypair(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, tlsDirName)
	require.NoError(t, os.MkdirAll(dir, tlsDirPerm))
	certPath := filepath.Join(dir, tlsCertFile)
	_, err := generateAndWriteProxyCert(dir, certPath, filepath.Join(dir, tlsKeyFile))
	require.NoError(t, err)
	// Overwrite the key with one that does not belong to the certificate.
	otherDir := t.TempDir()
	_, err = generateAndWriteProxyCert(otherDir, filepath.Join(otherDir, tlsCertFile), filepath.Join(otherDir, tlsKeyFile))
	require.NoError(t, err)
	otherKey, err := os.ReadFile(filepath.Join(otherDir, tlsKeyFile))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, tlsKeyFile), otherKey, tlsKeyPerm))

	got, err := ensureProxyCert(root)
	require.NoError(t, err)
	assert.True(t, got.Generated)
	assert.True(t, got.Replaced)
}

func TestEnsureProxyCert_ReusesConstrainedCertWithoutWarning(t *testing.T) {
	root := t.TempDir()

	first, err := ensureProxyCert(root)
	require.NoError(t, err)
	assert.True(t, first.Generated)
	assert.False(t, first.Replaced, "first-ever generation is not a replacement")
	assert.Empty(t, proxyCertRenewalWarning(first, true))
	before, err := os.ReadFile(first.CertPEMPath)
	require.NoError(t, err)

	second, err := ensureProxyCert(root)
	require.NoError(t, err)
	assert.False(t, second.Generated, "a constrained certificate must be reused")
	assert.False(t, second.Replaced)
	assert.Empty(t, proxyCertRenewalWarning(second, true))
	after, err := os.ReadFile(second.CertPEMPath)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a reused certificate must not be rewritten")
}

func TestProxyCertRenewalWarning(t *testing.T) {
	replaced := &proxyCert{CertPEMPath: "/c/proxy.pem", Generated: true, Replaced: true}

	assert.Empty(t, proxyCertRenewalWarning(nil, true))
	assert.Empty(t, proxyCertRenewalWarning(&proxyCert{Generated: true}, true), "first generation needs no warning")
	assert.Empty(t, proxyCertRenewalWarning(replaced, false), "no warning where trust is automatic (Linux/BSD)")

	msg := proxyCertRenewalWarning(replaced, true)
	assert.Contains(t, msg, "/c/proxy.pem")
	assert.Contains(t, msg, "`atmos terraform cache trust`")
}

// writeUnconstrainedProxyCert writes a proxy certificate the way earlier Atmos
// versions generated it: a loopback CA without name constraints or a path length
// limit, valid for the full certificate lifetime.
func writeUnconstrainedProxyCert(t *testing.T, certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	require.NoError(t, err)
	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: certCommonName, Organization: []string{"Atmos"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(loopbackV4, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), tlsCertPerm))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), tlsKeyPerm))
}
