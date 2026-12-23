package downloader

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"testing"

	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/stretchr/testify/assert"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"

	errUtils "github.com/cloudposse/atmos/errors"
)

// s3StatusError builds the transport response error the AWS SDK carries for an S3 status code. The
// SDK's own response error embeds this one and exposes it through errors.As.
func s3StatusError(status int) error {
	return fmt.Errorf("operation error S3: GetObject: %w", &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
		Err:      fmt.Errorf("api error %d", status),
	})
}

// transientDownloadErrors are failures a later attempt can clear, one or more per remote getter.
func transientDownloadErrors() map[string]error {
	return map[string]error{
		"http 503":                 errors.New("bad response code: 503"),
		"http 429":                 errors.New("bad response code: 429"),
		"http 408":                 errors.New("bad response code: 408"),
		"http truncated body":      fmt.Errorf("copy: %w", io.ErrUnexpectedEOF),
		"http short write":         io.ErrShortWrite,
		"http closed connection":   &url.Error{Op: "Get", URL: "https://example.com/m.tgz", Err: io.EOF},
		"http request timeout":     &url.Error{Op: "Get", URL: "https://example.com/m.tgz", Err: os.ErrDeadlineExceeded},
		"s3 500":                   s3StatusError(http.StatusInternalServerError),
		"s3 throttled":             s3StatusError(http.StatusTooManyRequests),
		"oci registry 502":         &transport.Error{StatusCode: http.StatusBadGateway},
		"oci oras 504":             &errcode.ErrorResponse{StatusCode: http.StatusGatewayTimeout},
		"oci connection reset":     &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
		"oci dns failure":          &net.DNSError{Err: "no such host", Name: "registry.example.com"},
		"connection refused errno": fmt.Errorf("dial: %w", syscall.ECONNREFUSED),
		"hg service unavailable":   errors.New("hg exited with 255: abort: HTTP Error 503: Service Unavailable"),
		"hg connection reset":      errors.New("hg exited with 255: abort: error: Connection reset by peer"),
		"hg dns lookup (linux)":    errors.New("hg exited with 255: abort: error: [Errno -2] Name or service not known"),
		"hg dns lookup (macos)":    errors.New("hg exited with 255: abort: error: [Errno 8] nodename nor servname provided, or not known"),
	}
}

// permanentDownloadErrors are failures another attempt cannot fix.
func permanentDownloadErrors() map[string]error {
	return map[string]error{
		"http 404":                 errors.New("bad response code: 404"),
		"http 403":                 errors.New("bad response code: 403"),
		"http 401":                 errors.New("bad response code: 401"),
		"http 501":                 errors.New("bad response code: 501"),
		"s3 forbidden":             s3StatusError(http.StatusForbidden),
		"s3 not found":             s3StatusError(http.StatusNotFound),
		"s3 wrong region":          s3StatusError(http.StatusMovedPermanently),
		"oci unauthorized":         &transport.Error{StatusCode: http.StatusUnauthorized},
		"oci manifest not found":   fmt.Errorf("resolve: %w", errdef.ErrNotFound),
		"oci file mode":            errUtils.ErrOCIGetFileUnsupported,
		"hg not found":             errors.New("hg exited with 255: abort: HTTP Error 404: Not Found"),
		"hg auth failed":           errors.New("hg exited with 255: abort: authorization failed"),
		"untrusted certificate":    &url.Error{Op: "Get", URL: "https://example.com/m.tgz", Err: x509.UnknownAuthorityError{}},
		"certificate in hg output": errors.New("hg exited with 255: abort: error: [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed"),
		"cancelled":                fmt.Errorf("download: %w", context.Canceled),
		"cleanup failure":          fmt.Errorf("%w: busy", errUtils.ErrDownloadRetryCleanup),
		"unrecognized failure":     errors.New("checksums did not match"),
		"exhausted nested retries": &exhaustedRetryError{err: errors.New("bad response code: 503")},
	}
}

func TestIsTransientDownloadError(t *testing.T) {
	for name, err := range transientDownloadErrors() {
		t.Run("transient "+name, func(t *testing.T) {
			assert.True(t, isTransientDownloadError(t.Context(), err))
		})
	}
	for name, err := range permanentDownloadErrors() {
		t.Run("permanent "+name, func(t *testing.T) {
			assert.False(t, isTransientDownloadError(t.Context(), err))
		})
	}
	t.Run("nil", func(t *testing.T) {
		assert.False(t, isTransientDownloadError(t.Context(), nil))
	})
	t.Run("transient failure after the download was cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		assert.False(t, isTransientDownloadError(ctx, errors.New("bad response code: 503")))
	})
}
