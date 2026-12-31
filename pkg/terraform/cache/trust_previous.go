package cache

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // SHA-1 is the certificate thumbprint the OS trust tools look certificates up by.
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filesystem"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// certTrustedFunc reports whether the OS trust store trusts cert. It is a seam so
// tests can decide which previous certificates count as installed.
var certTrustedFunc = systemTrustsCert

// previousCertPath returns the path of the kept previous certificate, next to the
// current certificate at certPath.
func previousCertPath(certPath string) string {
	return filepath.Join(filepath.Dir(certPath), tlsPreviousCertFile)
}

// keepPreviousProxyCert copies the certificate (never the key) that is about to be
// replaced to proxy-previous.pem, so `atmos terraform cache trust` and `untrust` can
// still remove its OS trust entry after the new certificate is in place. It only does
// so where the certificate is trusted through the OS trust store (macOS, Windows).
//
// An existing proxy-previous.pem is kept rather than overwritten: it holds the older
// certificate whose entry has not been removed yet, which is the one most likely still
// installed (a certificate that was never trusted leaves nothing to remove). Failures
// are logged and ignored; they never block generating the new certificate.
func keepPreviousProxyCert(dir, certPath string) {
	if required, _ := trustInstructionsFn(); !required {
		return
	}
	prevPath := filepath.Join(dir, tlsPreviousCertFile)
	if _, err := os.Stat(prevPath); err == nil {
		return
	}
	data, err := os.ReadFile(certPath)
	if err != nil {
		return
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return
	}
	certOnly := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})
	if err := filesystem.NewOSFileSystem().WriteFileAtomic(prevPath, certOnly, tlsCertPerm); err != nil {
		log.Debug("Could not keep the previous Terraform registry cache certificate", "path", prevPath, "error", err)
	}
}

// readCertFile parses the first certificate in a PEM (or DER) file.
func readCertFile(path string) (*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(data); block != nil {
		data = block.Bytes
	}
	cert, err := x509.ParseCertificate(data)
	if err != nil {
		return nil, fmt.Errorf("%w: parsing certificate %s: %w", errUtils.ErrInvalidConfig, path, err)
	}
	return cert, nil
}

// removePreviousTrust removes the OS trust entry of the kept previous certificate
// (proxy-previous.pem next to certPath) and then deletes that file. It is a quiet
// no-op when no previous certificate is kept, or when the OS does not trust it (it
// was never installed or was already removed). The file is kept when removing the
// entry fails, so a later run can retry. It reports whether an entry was removed.
func removePreviousTrust(certPath string) (bool, error) {
	prevPath := previousCertPath(certPath)
	prev, err := readCertFile(prevPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		// Nothing usable to remove: drop the unreadable copy. This is not an error for
		// the caller, whose own certificate is already in place.
		log.Debug("Dropping unreadable previous proxy certificate", "path", prevPath, "error", err)
		_ = os.Remove(prevPath)
		return false, nil
	}

	// Never remove the current certificate's entry through the previous copy.
	if current, curErr := readCertFile(certPath); curErr == nil && bytes.Equal(current.Raw, prev.Raw) {
		_ = os.Remove(prevPath)
		return false, nil
	}

	if !certTrustedFunc(prev) {
		_ = os.Remove(prevPath)
		return false, nil
	}
	if err := removeTrustByThumbprint(prevPath, certThumbprint(prev)); err != nil {
		return false, err
	}
	_ = os.Remove(prevPath)
	return true, nil
}

// removeTrustByThumbprint removes the trust entry of the certificate at certPath,
// matching it by SHA-1 thumbprint where the OS tool supports it, so the entry of the
// current certificate (same subject name) is left in place.
func removeTrustByThumbprint(certPath, thumbprint string) error {
	switch trustRuntimeGOOS {
	case goosDarwin:
		return removeMacOSTrustMatching(certPath, "-Z", thumbprint)
	case goosWindows:
		return removeWindowsTrustStoreMatching(certPath, thumbprint)
	default:
		return nil
	}
}

// certThumbprint returns the upper-case hex SHA-1 hash of the certificate, the form
// the macOS keychain tool's `delete-certificate -Z` and `certutil -delstore` accept.
func certThumbprint(cert *x509.Certificate) string {
	sum := sha1.Sum(cert.Raw) //nolint:gosec // Thumbprint lookup, not a signature.
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// systemTrustsCert reports whether the platform verifier trusts cert for localhost.
// The check runs at a time inside the certificate's validity period so a certificate
// that has since expired is still found when its entry is installed.
func systemTrustsCert(cert *x509.Certificate) bool {
	at := time.Now()
	if at.After(cert.NotAfter) {
		at = cert.NotAfter.Add(-time.Minute)
	}
	if at.Before(cert.NotBefore) {
		at = cert.NotBefore.Add(time.Minute)
	}
	_, err := cert.Verify(x509.VerifyOptions{DNSName: loopbackDNSName, CurrentTime: at})
	return err == nil
}
