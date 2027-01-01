package backend

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// applyS3BucketDefaults applies the bucket defaults requiring every setting, as on AWS S3. The
// AWS tests call it with their original signature.
func applyS3BucketDefaults(ctx context.Context, client S3ClientAPI, bucket string, alreadyExisted bool) ([]string, error) {
	return applyBucketDefaults(ctx, client, bucket, alreadyExisted, false)
}

// s3APIError builds an error shaped like the one the AWS SDK returns for a failed S3 call:
// an operation error wrapping an HTTP response error that carries the status code and the
// deserialized S3 error code.
func s3APIError(operation, code string, status int) error {
	return &smithy.OperationError{
		ServiceID:     "S3",
		OperationName: operation,
		Err: &awshttp.ResponseError{
			ResponseError: &smithyhttp.ResponseError{
				Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
				Err:      &smithy.GenericAPIError{Code: code, Message: code},
			},
			RequestID: "test-request",
		},
	}
}

// notImplementedErr is the answer of a service, such as Cloudflare R2, that does not implement the API.
func notImplementedErr(operation string) error {
	return s3APIError(operation, s3ErrCodeNotImplemented, http.StatusNotImplemented)
}

func accessDeniedErr(operation string) error {
	return s3APIError(operation, "AccessDenied", http.StatusForbidden)
}

// r2Recorder returns a recorder that rejects every bucket-settings API the way Cloudflare R2 does.
func r2Recorder() *defaultsRecorder {
	return &defaultsRecorder{
		versioningErr:    notImplementedErr("PutBucketVersioning"),
		publicErr:        notImplementedErr("PutPublicAccessBlock"),
		putEncryptionErr: notImplementedErr("PutBucketEncryption"),
		putTaggingErr:    notImplementedErr("PutBucketTagging"),
		tagsErr:          notImplementedErr("GetBucketTagging"),
		// R2 implements GetBucketEncryption, but a bucket without a rule reports none.
		encryptionErr: &smithy.GenericAPIError{Code: s3ErrCodeNoEncryptionConfig},
	}
}

// r2Endpoint is a custom S3 endpoint, as an R2 backend sets with endpoints.s3.
const r2Endpoint = "https://account.r2.cloudflarestorage.com"

// createWithClient runs CreateS3Backend against the given mock client. An empty endpoint leaves
// endpoints.s3 unset, as on AWS S3 and in the CloudFormation backend.
func createWithClient(t *testing.T, client *mockS3Client, bucketExists bool, endpoint string) (*ProvisionResult, error) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")

	client.headBucketFunc = func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
		if bucketExists {
			return &s3.HeadBucketOutput{}, nil
		}
		return nil, s3APIError("HeadBucket", "NotFound", http.StatusNotFound)
	}
	client.createBucketFunc = func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
		return &s3.CreateBucketOutput{}, nil
	}
	SetS3ClientFactory(func(aws.Config, ...func(*s3.Options)) S3ClientAPI { return client })
	t.Cleanup(ResetS3ClientFactory)

	backendConfig := map[string]any{
		"bucket": "example-tfstate",
		"key":    "terraform.tfstate",
		"region": "auto",
	}
	if endpoint != "" {
		backendConfig["endpoints"] = map[string]any{"s3": endpoint}
		backendConfig["use_path_style"] = true
	}
	return CreateS3Backend(context.Background(), nil, backendConfig, nil)
}

// assertSkipWarnings checks that there is exactly one warning per skipped setting and that each
// names the bucket, the setting and the reason.
func assertSkipWarnings(t *testing.T, warnings []string, settings ...string) {
	t.Helper()
	var skips []string
	for _, w := range warnings {
		if strings.Contains(w, "does not support") {
			skips = append(skips, w)
		}
	}
	require.Len(t, skips, len(settings))
	for i, setting := range settings {
		assert.Contains(t, skips[i], "`example-tfstate`")
		assert.Contains(t, skips[i], setting+" not applied")
		assert.Contains(t, skips[i], "S3-compatible service does not support")
	}
}

func TestCreateS3Backend_S3Compatible_NewBucketSkipsUnsupportedSettings(t *testing.T) {
	r := r2Recorder()

	result, err := createWithClient(t, r.client(), false, r2Endpoint)
	require.NoError(t, err)
	require.NotNil(t, result)

	require.Len(t, result.Warnings, 4, "one warning per skipped setting, nothing else on a new bucket")
	assertSkipWarnings(t, result.Warnings, settingVersioning, settingPublicAccess, settingEncryption, settingTags)
	assert.True(t, r.putVersioning)
	assert.True(t, r.putPublicAccess)
	assert.NotNil(t, r.putEncryption)
	assert.NotNil(t, r.putTagging)
	assert.Zero(t, r.getTaggingCalls, "tags of a new bucket are not read")
}

func TestCreateS3Backend_S3Compatible_ExistingBucketSkipsUnsupportedSettings(t *testing.T) {
	r := r2Recorder()

	result, err := createWithClient(t, r.client(), true, r2Endpoint)
	require.NoError(t, err)
	require.NotNil(t, result)

	require.Len(t, result.Warnings, 5, "existing-bucket notice plus one warning per skipped setting")
	assert.Contains(t, result.Warnings[0], "Applying Atmos defaults to existing bucket `example-tfstate` where the service supports them")
	assertSkipWarnings(t, result.Warnings, settingVersioning, settingPublicAccess, settingEncryption, settingTags)
	assert.Equal(t, 1, r.getTaggingCalls)
	assert.Nil(t, r.putTagging, "tags are not written when they cannot be read")
	assert.NotNil(t, r.putEncryption, "a bucket without default encryption still gets the write attempt")
}

func TestCreateS3Backend_NoCustomEndpointFailsOnUnsupportedSetting(t *testing.T) {
	// Without endpoints.s3 the bucket is on AWS S3 (or created by the CloudFormation backend,
	// which sets no endpoint), so a NotImplemented answer still fails the provisioning.
	r := r2Recorder()

	result, err := createWithClient(t, r.client(), false, "")
	require.Error(t, err)
	assert.Nil(t, result)
	assert.ErrorIs(t, err, errUtils.ErrApplyBucketDefaults)
	assert.ErrorIs(t, err, errUtils.ErrEnableVersioning)
	assert.True(t, r.putVersioning)
	assert.False(t, r.putPublicAccess, "a failed versioning step stops the later steps")
}

func TestApplyS3BucketDefaults_UnsupportedSettingFailsWhenNotAllowed(t *testing.T) {
	r := &defaultsRecorder{publicErr: notImplementedErr("PutPublicAccessBlock")}

	warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "example-tfstate", false)
	require.ErrorIs(t, err, errUtils.ErrBlockPublicAccess)
	assert.Nil(t, warnings)
}

func TestApplyS3BucketDefaults_OneUnsupportedSettingStillAttemptsTheOthers(t *testing.T) {
	tests := []struct {
		name    string
		setting string
		set     func(r *defaultsRecorder)
	}{
		{"versioning", settingVersioning, func(r *defaultsRecorder) { r.versioningErr = notImplementedErr("PutBucketVersioning") }},
		{"public access", settingPublicAccess, func(r *defaultsRecorder) { r.publicErr = notImplementedErr("PutPublicAccessBlock") }},
		{"encryption", settingEncryption, func(r *defaultsRecorder) { r.putEncryptionErr = notImplementedErr("PutBucketEncryption") }},
		{"tags", settingTags, func(r *defaultsRecorder) { r.putTaggingErr = notImplementedErr("PutBucketTagging") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &defaultsRecorder{}
			tt.set(r)

			warnings, err := applyBucketDefaults(context.Background(), r.client(), "example-tfstate", false, true)
			require.NoError(t, err)

			assertSkipWarnings(t, warnings, tt.setting)
			assert.True(t, r.putVersioning, "PutBucketVersioning must be called")
			assert.True(t, r.putPublicAccess, "PutPublicAccessBlock must be called")
			assert.NotNil(t, r.putEncryption, "PutBucketEncryption must be called")
			assert.NotNil(t, r.putTagging, "PutBucketTagging must be called")
		})
	}
}

func TestApplyS3BucketDefaults_AccessDeniedStillFails(t *testing.T) {
	tests := []struct {
		name     string
		existed  bool
		sentinel error
		set      func(r *defaultsRecorder)
	}{
		{"versioning", false, errUtils.ErrEnableVersioning, func(r *defaultsRecorder) { r.versioningErr = accessDeniedErr("PutBucketVersioning") }},
		{"public access", false, errUtils.ErrBlockPublicAccess, func(r *defaultsRecorder) { r.publicErr = accessDeniedErr("PutPublicAccessBlock") }},
		{"encryption", false, errUtils.ErrEnableEncryption, func(r *defaultsRecorder) { r.putEncryptionErr = accessDeniedErr("PutBucketEncryption") }},
		{"put tags", false, errUtils.ErrApplyTags, func(r *defaultsRecorder) { r.putTaggingErr = accessDeniedErr("PutBucketTagging") }},
		{"read tags", true, errUtils.ErrReadBucketTags, func(r *defaultsRecorder) { r.tagsErr = accessDeniedErr("GetBucketTagging") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &defaultsRecorder{encryptionErr: &smithy.GenericAPIError{Code: s3ErrCodeNoEncryptionConfig}}
			tt.set(r)

			warnings, err := applyBucketDefaults(context.Background(), r.client(), "example-tfstate", tt.existed, true)
			require.ErrorIs(t, err, tt.sentinel)
			assert.Nil(t, warnings)
			assert.False(t, isS3NotImplemented(err))
		})
	}
}

func TestApplyS3BucketDefaults_UnreadableEncryptionStillFails(t *testing.T) {
	// The service cannot report the existing bucket's default encryption, so Atmos cannot confirm
	// the bucket is protected and must not replace a rule it cannot see.
	r := &defaultsRecorder{encryptionErr: notImplementedErr("GetBucketEncryption")}

	warnings, err := applyBucketDefaults(context.Background(), r.client(), "example-tfstate", true, true)
	require.ErrorIs(t, err, errUtils.ErrReadBucketEncryption)
	assert.Nil(t, warnings)
	assert.Nil(t, r.putEncryption, "an unreadable encryption rule is not overwritten")
	assert.True(t, r.putPublicAccess, "the public access block is still attempted")
	assert.Nil(t, r.putTagging, "tags are not applied after a failed protection step")
}

func TestApplyS3BucketDefaults_RealErrorStopsLaterStepsAsBefore(t *testing.T) {
	r := &defaultsRecorder{versioningErr: accessDeniedErr("PutBucketVersioning")}

	_, err := applyBucketDefaults(context.Background(), r.client(), "example-tfstate", false, true)
	require.ErrorIs(t, err, errUtils.ErrEnableVersioning)
	assert.False(t, r.putPublicAccess, "a real versioning error stops the later steps, as before")
	assert.Nil(t, r.putEncryption)
	assert.Nil(t, r.putTagging)
}

func TestApplyS3BucketDefaults_UnsupportedAndFailingSettingsTogether(t *testing.T) {
	r := &defaultsRecorder{
		versioningErr: notImplementedErr("PutBucketVersioning"),
		putTaggingErr: accessDeniedErr("PutBucketTagging"),
	}

	warnings, err := applyBucketDefaults(context.Background(), r.client(), "example-tfstate", false, true)
	require.ErrorIs(t, err, errUtils.ErrApplyTags)
	assert.NotErrorIs(t, err, errUtils.ErrEnableVersioning, "an unsupported setting is not an error")
	assert.Nil(t, warnings)
	assert.Contains(t, err.Error(), "unsupported by the S3-compatible service: "+settingVersioning,
		"the setting skipped before the failure is still reported")
}

func TestIsS3NotImplemented(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"NotImplemented with 501", notImplementedErr("PutBucketVersioning"), true},
		{"wrapped NotImplemented with 501", fmt.Errorf(errFormat, errUtils.ErrEnableVersioning, notImplementedErr("PutBucketVersioning")), true},
		{"NotImplemented with another status", s3APIError("PutBucketVersioning", s3ErrCodeNotImplemented, http.StatusBadRequest), false},
		{"501 with another code", s3APIError("PutBucketVersioning", "InternalError", http.StatusNotImplemented), false},
		{"NotImplemented without HTTP response", &smithy.GenericAPIError{Code: s3ErrCodeNotImplemented}, false},
		{"AccessDenied", accessDeniedErr("PutBucketVersioning"), false},
		{"plain error", errTestS3Read, false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isS3NotImplemented(tt.err))
		})
	}
}
