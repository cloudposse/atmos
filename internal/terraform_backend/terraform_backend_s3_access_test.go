package terraform_backend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

func TestClassifyS3StateAccessError(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		inaccessible bool
	}{
		{name: "AccessDenied code", err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "Access Denied"}, inaccessible: true},
		{name: "STS AssumeRole AccessDenied", err: fmt.Errorf("assume role: %w", &smithy.GenericAPIError{Code: "AccessDenied"}), inaccessible: true},
		{name: "Forbidden code", err: &smithy.GenericAPIError{Code: "Forbidden"}, inaccessible: true},
		{name: "HTTP 403 without a modeled code", err: responseError(http.StatusForbidden), inaccessible: true},
		{name: "expired token", err: &smithy.GenericAPIError{Code: "ExpiredToken"}, inaccessible: true},
		{name: "invalid access key", err: &smithy.GenericAPIError{Code: "InvalidClientTokenId"}, inaccessible: true},
		{name: "already unavailable credentials", err: fmt.Errorf("resolve: %w", errUtils.ErrAuthenticationUnavailable), inaccessible: true},
		{name: "profile not configured here", err: fmt.Errorf("%w: %w", errUtils.ErrLoadAWSConfig, config.SharedConfigProfileNotExistError{Profile: "prod"}), inaccessible: true},
		{name: "throttling stays fatal", err: &smithy.GenericAPIError{Code: "SlowDown"}},
		{name: "wrong region stays fatal", err: &smithy.GenericAPIError{Code: "PermanentRedirect"}},
		{name: "server error stays fatal", err: responseError(http.StatusInternalServerError)},
		{name: "network error stays fatal", err: errors.New("dial tcp: i/o timeout")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyS3StateAccessError(tt.err)
			assert.Equal(t, tt.inaccessible, errors.Is(got, errUtils.ErrTerraformStateInaccessible))
			// The original cause must stay matchable either way.
			assert.ErrorIs(t, got, tt.err)
		})
	}
}

func TestClassifyS3StateAccessError_NilAndIdempotent(t *testing.T) {
	assert.NoError(t, classifyS3StateAccessError(nil))
	once := classifyS3StateAccessError(&smithy.GenericAPIError{Code: "AccessDenied"})
	assert.Same(t, once, classifyS3StateAccessError(once))
}

type countingS3Client struct {
	err   error
	calls int
}

func (c *countingS3Client) GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	c.calls++
	return nil, c.err
}

// TestReadTerraformBackendS3Internal_AccessDeniedFailsFast pins that a refused read is tagged
// ErrTerraformStateInaccessible and is not retried with backoff: the answer cannot change
// between attempts, and an unfiltered describe can reach one such backend per stack.
func TestReadTerraformBackendS3Internal_AccessDeniedFailsFast(t *testing.T) {
	client := &countingS3Client{err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "Access Denied"}}
	sections := map[string]any{"workspace": "prod"}
	backend := map[string]any{"bucket": "prod-state", "region": "us-east-1", "key": "terraform.tfstate"}

	content, err := ReadTerraformBackendS3Internal(client, &sections, &backend)

	assert.Nil(t, content)
	assert.ErrorIs(t, err, errUtils.ErrGetObjectFromS3)
	assert.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.Equal(t, 1, client.calls, "access failures must not be retried")
}
