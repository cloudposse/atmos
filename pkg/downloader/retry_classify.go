package downloader

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"

	errUtils "github.com/cloudposse/atmos/errors"
)

// statusInMessage finds the HTTP status in the text errors of getters that do not return a typed
// error: go-getter's HTTP getter ("bad response code: 503") and Mercurial ("HTTP Error 503").
var statusInMessage = regexp.MustCompile(`(?i)(?:bad response code:|http error) (\d{3})`)

// permanentMessages mark text errors that another attempt cannot fix. They are checked before the
// transient patterns, so for example a TLS certificate failure is not retried as a TLS error.
var permanentMessages = []string{
	"certificate",
	"authorization failed",
	"authentication failed",
	"permission denied",
	"access denied",
	"forbidden",
	"unauthorized",
	"not found",
}

// resolverMessages are the operating system's wording for a failed DNS lookup, which Mercurial
// prints as is ("abort: error: [Errno -2] Name or service not known" on Linux). A typed Go DNS
// error is already retried (see transientTransport); these cover the same failure as text.
var resolverMessages = []string{
	"name or service not known",
	"nodename nor servname provided",
}

// transientErrnos are socket failures that a later attempt can clear. They are defined on every
// supported platform (on Windows they map to the matching WSA codes).
var transientErrnos = []syscall.Errno{
	syscall.ECONNRESET,
	syscall.ECONNABORTED,
	syscall.ECONNREFUSED,
	syscall.EPIPE,
	syscall.ETIMEDOUT,
}

// isTransientDownloadError reports whether a failed download of a non-Git source is worth
// another attempt: network errors, timeouts, truncated transfers, and 408, 429 and 5xx responses
// other than 501.
// Other 4xx responses (not found, forbidden, unauthorized), certificate and authentication
// failures, and cancellation of the download are permanent.
func isTransientDownloadError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.As(err, new(*exhaustedRetryError)) || errors.Is(err, errUtils.ErrDownloadRetryCleanup) {
		return false
	}
	if status, ok := downloadStatus(err); ok {
		return transientStatus(status)
	}
	if untrustedCertificate(err) {
		return false
	}
	return transientTransport(err) || transientMessage(err)
}

// transientStatus reports whether an HTTP status is temporary. 501 means the server will never
// support the request, so it is the one 5xx status that is not retried.
func transientStatus(status int) bool {
	switch {
	case status == http.StatusRequestTimeout, status == http.StatusTooManyRequests:
		return true
	case status >= http.StatusInternalServerError:
		return status != http.StatusNotImplemented
	default:
		return false
	}
}

// downloadStatus extracts the HTTP status a getter received: from S3 (AWS SDK) and OCI registry
// errors, which carry it as a typed value, or from the text of HTTP and Mercurial errors.
func downloadStatus(err error) (int, bool) {
	var s3Response *smithyhttp.ResponseError
	if errors.As(err, &s3Response) && s3Response.Response != nil && s3Response.Response.Response != nil {
		return s3Response.Response.StatusCode, true
	}
	var registry *transport.Error
	if errors.As(err, &registry) {
		return registry.StatusCode, true
	}
	var oras *errcode.ErrorResponse
	if errors.As(err, &oras) {
		return oras.StatusCode, true
	}
	if errors.Is(err, errdef.ErrNotFound) {
		return http.StatusNotFound, true
	}
	if match := statusInMessage.FindStringSubmatch(err.Error()); match != nil {
		status, convErr := strconv.Atoi(match[1])
		return status, convErr == nil
	}
	return 0, false
}

// untrustedCertificate reports a TLS certificate the client rejected. The error also looks like a
// network failure, but retrying cannot make the certificate trusted.
func untrustedCertificate(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verification *tls.CertificateVerificationError
	return errors.As(err, &unknownAuthority) || errors.As(err, &hostname) ||
		errors.As(err, &invalid) || errors.As(err, &verification)
}

// transientTransport recognizes typed network failures: timeouts, socket and DNS errors, reset
// connections, and transfers cut short.
func transientTransport(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.As(err, new(*net.OpError)) || errors.As(err, new(*net.DNSError)) {
		return true
	}
	for _, errno := range transientErrnos {
		if errors.Is(err, errno) {
			return true
		}
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrShortWrite) || errors.Is(err, io.EOF)
}

// transientMessage classifies text-only errors (Mercurial reports failures as command output) with
// the same transient patterns the Git getter uses, after ruling out permanent failures.
func transientMessage(err error) bool {
	message := strings.ToLower(err.Error())
	for _, pattern := range permanentMessages {
		if strings.Contains(message, pattern) {
			return false
		}
	}
	for _, pattern := range resolverMessages {
		if strings.Contains(message, pattern) {
			return true
		}
	}
	return matchesRetryableGitError(err)
}
