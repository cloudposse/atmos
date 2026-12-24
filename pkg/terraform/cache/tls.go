package cache

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	filecache "github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/filesystem"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/cache/cachepaths"
)

const (
	tlsDirName  = cachepaths.TLSDirName
	tlsCertFile = "proxy.pem"
	tlsKeyFile  = "proxy-key.pem"
	// The certificate a regeneration replaced (certificate only, never its key), kept
	// so `atmos terraform cache trust`/`untrust` can remove its OS trust entry.
	tlsPreviousCertFile = "proxy-previous.pem"
	// Lock file that serializes certificate regeneration across Atmos processes.
	tlsLockFile = "proxy.lock"
	tlsKeyPerm  = 0o600
	tlsCertPerm = 0o644
	tlsDirPerm  = 0o700
	// Certificate lifetime. Apple's platform verifier rejects TLS server certificates
	// valid for more than 398 days ("certificate is not standards compliant"), so stay
	// under that.
	certValidity = 390 * 24 * time.Hour
	// Regenerate the certificate when less than this remains before expiry.
	certRenewBefore = 30 * 24 * time.Hour
	// Combined CA bundle filename (system roots + proxy cert).
	tlsBundleFile = "bundle.pem"
	// Bit length of the random certificate serial number.
	serialBits = 128
	// First octet of the IPv4 loopback address used in the certificate SAN.
	loopbackV4 = 127
	// The only DNS name the proxy certificate is issued for and may sign for.
	loopbackDNSName = "localhost"
	// Prefix lengths of the single-address loopback ranges the certificate may sign for.
	ipv4HostBits = 32
	ipv6HostBits = 128
)

// systemCertFileCandidates are the well-known consolidated CA bundle paths Go reads
// on Linux/BSD. The first that exists is the base for our trust bundle.
var systemCertFileCandidates = []string{
	"/etc/ssl/certs/ca-certificates.crt",                // Debian/Ubuntu/Alpine.
	"/etc/pki/tls/certs/ca-bundle.crt",                  // Fedora/RHEL.
	"/etc/ssl/ca-bundle.pem",                            // OpenSUSE.
	"/etc/pki/tls/cacert.pem",                           // OpenELEC.
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", // CentOS/RHEL 7.
	"/etc/ssl/cert.pem",                                 // Alpine/macOS.
}

// buildTrustBundle writes a CA bundle (system roots + the proxy certificate) next to
// the cert and returns the env vars that make terraform/tofu trust the proxy via
// Go's SSL_CERT_FILE. This is honored on Linux/BSD. On macOS and Windows Go uses the
// platform verifier and ignores SSL_CERT_FILE, so trust there requires installing the
// certificate into the OS trust store (see `atmos terraform cache trust`); the bundle
// is still written (harmless) so the same code path works everywhere.
//
// SSL_CERT_FILE replaces the default system file, so the bundle must include the
// system roots — otherwise the subprocess loses trust for state backends and other
// TLS. When no system bundle is found, trust env is skipped rather than risk dropping
// the system roots.
func buildTrustBundle(certPath string) ([]string, error) {
	defer perf.Track(nil, "tfcache.buildTrustBundle")()

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("%w: reading cache certificate: %w", errUtils.ErrInvalidConfig, err)
	}

	base, ok := readSystemCertBundle()
	if !ok {
		return nil, nil
	}

	bundle := make([]byte, 0, len(base)+len(certPEM)+1)
	bundle = append(bundle, base...)
	bundle = append(bundle, '\n')
	bundle = append(bundle, certPEM...)

	bundlePath := filepath.Join(filepath.Dir(certPath), tlsBundleFile)
	if err := os.WriteFile(bundlePath, bundle, tlsCertPerm); err != nil {
		return nil, fmt.Errorf("%w: writing cache trust bundle: %w", errUtils.ErrInvalidConfig, err)
	}
	return []string{"SSL_CERT_FILE=" + bundlePath}, nil
}

// readSystemCertBundle returns the host's CA bundle PEM: the user's SSL_CERT_FILE if
// set, else the first well-known consolidated bundle that exists.
func readSystemCertBundle() ([]byte, bool) {
	// SSL_CERT_FILE is a standard OpenSSL/Go system env var (not an Atmos config var);
	// read it directly to honor a user-managed bundle.
	if f := os.Getenv("SSL_CERT_FILE"); f != "" { //nolint:forbidigo // standard system env var, not Atmos config.
		if b, err := os.ReadFile(f); err == nil { //nolint:gosec // path is the user's own SSL_CERT_FILE.
			return b, true
		}
	}
	for _, candidate := range systemCertFileCandidates {
		if b, err := os.ReadFile(candidate); err == nil {
			return b, true
		}
	}
	return nil, false
}

// ProxyCertPath returns the on-disk path of the cache proxy certificate for the
// given configuration, whether or not it has been generated yet. Used by the
// `cache trust` command to locate the certificate.
func ProxyCertPath(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "tfcache.ProxyCertPath")()

	root, err := ResolveRoot(atmosConfig)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, tlsDirName, tlsCertFile), nil
}

// proxyCert holds the loaded or generated certificate material for the proxy.
type proxyCert struct {
	// Certificate is the TLS keypair the proxy serves with.
	Certificate tls.Certificate
	// CertPEMPath is the on-disk path of the certificate PEM, for trust wiring.
	CertPEMPath string
	// Generated is true when this run created the certificate (vs. reusing a cached one).
	Generated bool
	// Replaced is true when a certificate was already on disk but could not be reused
	// (near expiry, unreadable, or created without the loopback-only name constraints),
	// so a new one was generated in its place. A copy of the previous certificate in
	// the OS trust store no longer matches and must be trusted again.
	Replaced bool
}

// ensureProxyCert loads the cached self-signed proxy certificate from <root>/tls,
// generating and caching a new one when missing, near expiry, or not limited to the
// loopback proxy. The certificate is a loopback root (SANs 127.0.0.1, ::1, localhost)
// whose name constraints only allow it to sign for those names, so terraform/tofu can
// trust it for the https network mirror. Caching avoids regenerating on every invocation.
//
// Regeneration runs under a cross-process lock on the tls directory, so concurrent
// Atmos processes never interleave their writes and leave a certificate paired with
// another process's key.
func ensureProxyCert(root string) (*proxyCert, error) {
	defer perf.Track(nil, "tfcache.ensureProxyCert")()

	dir := filepath.Join(root, tlsDirName)
	certPath := filepath.Join(dir, tlsCertFile)
	keyPath := filepath.Join(dir, tlsKeyFile)

	// Fast path: a reusable pair needs no lock.
	if cert, ok := loadProxyCert(certPath, keyPath); ok {
		return &proxyCert{Certificate: cert, CertPEMPath: certPath}, nil
	}

	if err := os.MkdirAll(dir, tlsDirPerm); err != nil {
		return nil, fmt.Errorf("%w: creating cache TLS dir: %w", errUtils.ErrInvalidConfig, err)
	}
	return withProxyCertLock(dir, func() (*proxyCert, error) {
		return loadOrRegenerateProxyCert(dir, certPath, keyPath)
	})
}

// newProxyCertLock creates the lock that serializes certificate regeneration. It is a
// seam so tests can simulate a lock that cannot be acquired.
var newProxyCertLock = filecache.NewFileLockAtPath

// withProxyCertLock runs fn while holding the tls directory lock. The lock is
// best-effort: when it cannot be acquired (another process holds it past the lock
// timeout, or the platform has no file locks), fn runs without it rather than
// failing the Terraform run.
func withProxyCertLock(dir string, fn func() (*proxyCert, error)) (*proxyCert, error) {
	var result *proxyCert
	ran := false
	lockErr := newProxyCertLock(filepath.Join(dir, tlsLockFile)).WithLock(func() error {
		ran = true
		var err error
		result, err = fn()
		return err
	})
	if ran {
		return result, lockErr
	}
	log.Debug("Could not lock the Terraform registry cache certificate directory; continuing without the lock", "dir", dir, "error", lockErr)
	return fn()
}

// loadOrRegenerateProxyCert re-checks the cached pair (another process may have
// written a fresh one while this one waited for the lock) and otherwise generates a
// new one, keeping a copy of the certificate it replaces.
func loadOrRegenerateProxyCert(dir, certPath, keyPath string) (*proxyCert, error) {
	if cert, ok := loadProxyCert(certPath, keyPath); ok {
		return &proxyCert{Certificate: cert, CertPEMPath: certPath}, nil
	}

	// A certificate file that exists but was not reusable is being replaced.
	_, statErr := os.Stat(certPath)
	replaced := statErr == nil
	if replaced {
		keepPreviousProxyCert(dir, certPath)
	}

	cert, err := generateAndWriteProxyCert(dir, certPath, keyPath)
	if err != nil {
		return nil, err
	}
	return &proxyCert{Certificate: cert, CertPEMPath: certPath, Generated: true, Replaced: replaced}, nil
}

// loadProxyCert loads a cached keypair, returning ok=false when missing, unreadable,
// mismatched, within certRenewBefore of expiry, or lacking the loopback-only name
// constraints (certificates created by earlier Atmos versions).
func loadProxyCert(certPath, keyPath string) (tls.Certificate, bool) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return tls.Certificate{}, false
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return tls.Certificate{}, false
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, false
	}
	if time.Now().After(leaf.NotAfter.Add(-certRenewBefore)) {
		return tls.Certificate{}, false
	}
	if !hasLoopbackConstraints(leaf) {
		return tls.Certificate{}, false
	}
	cert.Leaf = leaf
	return cert, true
}

// loopbackIPRanges returns the address ranges the proxy certificate may sign for:
// exactly 127.0.0.1 and ::1.
func loopbackIPRanges() []*net.IPNet {
	return []*net.IPNet{
		{IP: net.IPv4(loopbackV4, 0, 0, 1).To4(), Mask: net.CIDRMask(ipv4HostBits, ipv4HostBits)},
		{IP: net.IPv6loopback, Mask: net.CIDRMask(ipv6HostBits, ipv6HostBits)},
	}
}

// hasLoopbackConstraints reports whether cert carries the constraints Atmos sets on
// the proxy certificate: critical name constraints permitting only localhost and the
// loopback addresses, and a path length of zero so it cannot sign other CAs.
func hasLoopbackConstraints(cert *x509.Certificate) bool {
	if !cert.PermittedDNSDomainsCritical || !cert.MaxPathLenZero || cert.MaxPathLen != 0 {
		return false
	}
	if !slices.Equal(cert.PermittedDNSDomains, []string{loopbackDNSName}) {
		return false
	}
	want := loopbackIPRanges()
	if len(cert.PermittedIPRanges) != len(want) {
		return false
	}
	for i, r := range cert.PermittedIPRanges {
		if r.String() != want[i].String() {
			return false
		}
	}
	return true
}

// generateAndWriteProxyCert creates a self-signed loopback certificate and persists it.
// The certificate is its own CA (terraform/tofu trust it as a root), so it carries
// critical name constraints and a zero path length: it can only sign certificates for
// localhost, 127.0.0.1, and ::1, and cannot sign intermediate CAs.
func generateAndWriteProxyCert(dir, certPath, keyPath string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: generating cache TLS key: %w", errUtils.ErrInvalidConfig, err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: generating cache TLS serial: %w", errUtils.ErrInvalidConfig, err)
	}

	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Atmos Terraform Registry Cache", Organization: []string{"Atmos"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		DNSNames:              []string{loopbackDNSName},
		IPAddresses:           []net.IP{net.IPv4(loopbackV4, 0, 0, 1), net.IPv6loopback},
		// Limit what this CA can vouch for to the loopback proxy itself.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{loopbackDNSName},
		PermittedIPRanges:           loopbackIPRanges(),
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: creating cache TLS certificate: %w", errUtils.ErrInvalidConfig, err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: marshaling cache TLS key: %w", errUtils.ErrInvalidConfig, err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := os.MkdirAll(dir, tlsDirPerm); err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: creating cache TLS dir: %w", errUtils.ErrInvalidConfig, err)
	}
	// Each file is replaced atomically (temp file + rename), so a reader never sees a
	// partly written certificate or key.
	fs := filesystem.NewOSFileSystem()
	if err := fs.WriteFileAtomic(keyPath, keyPEM, tlsKeyPerm); err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: writing cache TLS key: %w", errUtils.ErrInvalidConfig, err)
	}
	if err := fs.WriteFileAtomic(certPath, certPEM, tlsCertPerm); err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: writing cache TLS certificate: %w", errUtils.ErrInvalidConfig, err)
	}

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%w: loading cache TLS keypair: %w", errUtils.ErrInvalidConfig, err)
	}
	return cert, nil
}
