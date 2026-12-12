package autherrors

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
)

func responseError(status int) error {
	return &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
		Err:      errors.New("response error"),
	}
}

// forbiddenWithCode is an HTTP 403 response whose body carries a modeled error code, the shape
// the SDK produces for S3 errors such as AccessDenied or RequestTimeTooSkewed.
func forbiddenWithCode(code string) error {
	return &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: http.StatusForbidden}},
		Err:      &smithy.GenericAPIError{Code: code, Message: code},
	}
}

func TestIsAccessFailure(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "AccessDenied code", err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "Access Denied"}, want: true},
		{name: "STS AssumeRole AccessDenied", err: fmt.Errorf("assume role: %w", &smithy.GenericAPIError{Code: "AccessDenied"}), want: true},
		{name: "AccessDeniedException code", err: &smithy.GenericAPIError{Code: "AccessDeniedException"}, want: true},
		{name: "Forbidden code", err: &smithy.GenericAPIError{Code: "Forbidden"}, want: true},
		{name: "HTTP 403 without a modeled code", err: responseError(http.StatusForbidden), want: true},
		{name: "HTTP 403 with AccessDenied code", err: forbiddenWithCode("AccessDenied"), want: true},
		{name: "HTTP 403 with an empty code", err: forbiddenWithCode(""), want: true},
		{name: "expired token", err: &smithy.GenericAPIError{Code: "ExpiredToken"}, want: true},
		{name: "invalid access key", err: &smithy.GenericAPIError{Code: "InvalidClientTokenId"}, want: true},
		{name: "already unavailable credentials", err: fmt.Errorf("resolve: %w", errUtils.ErrAuthenticationUnavailable), want: true},
		{name: "profile not configured here", err: fmt.Errorf("%w: %w", errUtils.ErrLoadAWSConfig, config.SharedConfigProfileNotExistError{Profile: "prod"}), want: true},
		{name: "nil", err: nil},
		{name: "throttling", err: &smithy.GenericAPIError{Code: "SlowDown"}},
		{name: "HTTP 403 with RequestTimeTooSkewed code", err: forbiddenWithCode("RequestTimeTooSkewed")},
		{name: "wrong region", err: &smithy.GenericAPIError{Code: "PermanentRedirect"}},
		{name: "server error", err: responseError(http.StatusInternalServerError)},
		{name: "network error", err: errors.New("dial tcp: i/o timeout")},
		{name: "empty credential chain", err: errors.New("failed to refresh cached credentials, no EC2 IMDS role found")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsAccessFailure(tt.err))
		})
	}
}
