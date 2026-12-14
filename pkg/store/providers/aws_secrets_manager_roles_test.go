package providers

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/store"
)

const (
	testASMReadRole  = "arn:aws:iam::123456789012:role/SecretsReader"
	testASMWriteRole = "arn:aws:iam::123456789012:role/SecretsWriter"
)

// roleTestStore builds a Secrets Manager store whose base client is base and whose
// assumed-role clients are routed to assumed, recording the credentials each one gets.
func roleTestStore(t *testing.T, base, assumed *fakeSecretsManager, sts STSClient, readRole, writeRole *string) (*SecretsManagerStore, *[]string) {
	t.Helper()
	delim := "-"
	var accessKeys []string
	s := &SecretsManagerStore{
		client:         base,
		region:         "us-east-1",
		stackDelimiter: &delim,
		awsConfig:      &aws.Config{Region: "us-east-1"},
		readRoleArn:    readRole,
		writeRoleArn:   writeRole,
		newSTSClient:   func(aws.Config) STSClient { return sts },
		newClient: func(cfg aws.Config) SecretsManagerClient {
			creds, err := cfg.Credentials.Retrieve(context.Background())
			require.NoError(t, err)
			accessKeys = append(accessKeys, creds.AccessKeyID)
			return assumed
		},
	}
	s.initOnce.Do(func() {}) // The base client is injected; skip lazy initialization.
	return s, &accessKeys
}

func assumeRoleOutput(accessKey string) *sts.AssumeRoleOutput {
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{
		AccessKeyId:     aws.String(accessKey),
		SecretAccessKey: aws.String("secret"),
		SessionToken:    aws.String("token"),
	}}
}

func roleArnMatcher(arn string) gomock.Matcher {
	return gomock.Cond(func(in *sts.AssumeRoleInput) bool {
		return aws.ToString(in.RoleArn) == arn && aws.ToString(in.RoleSessionName) == secretsManagerRoleSessionName
	})
}

// TestSecretsManagerStore_RolesAreAssumed verifies that `write_role_arn` is assumed for
// writes and deletes and `read_role_arn` for reads, listing and existence checks.
func TestSecretsManagerStore_RolesAreAssumed(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	mockSTS.EXPECT().AssumeRole(gomock.Any(), roleArnMatcher(testASMWriteRole)).Return(assumeRoleOutput("WRITER"), nil).Times(2)
	mockSTS.EXPECT().AssumeRole(gomock.Any(), roleArnMatcher(testASMReadRole)).Return(assumeRoleOutput("READER"), nil).Times(3)

	base := newFakeSecretsManager()
	assumed := newFakeSecretsManager()
	s, accessKeys := roleTestStore(t, base, assumed, mockSTS, aws.String(testASMReadRole), aws.String(testASMWriteRole))

	require.NoError(t, s.Set("prod", "api", "token", "abc"))
	assert.Empty(t, base.data, "the base credentials must not be used for writes")
	require.Len(t, assumed.data, 1)

	got, err := s.Get("prod", "api", "token")
	require.NoError(t, err)
	assert.Equal(t, "abc", got)

	has, err := s.Has("prod", "api", "token")
	require.NoError(t, err)
	assert.True(t, has)

	keys, err := s.Keys("prod", "api")
	require.NoError(t, err)
	assert.Equal(t, []string{"token"}, keys)

	require.NoError(t, s.Delete("prod", "api", "token"))
	assert.Empty(t, assumed.data)

	assert.Equal(t, []string{"WRITER", "READER", "READER", "READER", "WRITER"}, *accessKeys)
}

// TestSecretsManagerStore_NoRolesUseBaseClient is the negative path: without role ARNs no
// role is assumed and the base client serves every operation.
func TestSecretsManagerStore_NoRolesUseBaseClient(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl) // No AssumeRole call is expected.

	base := newFakeSecretsManager()
	assumed := newFakeSecretsManager()
	s, accessKeys := roleTestStore(t, base, assumed, mockSTS, nil, nil)

	require.NoError(t, s.Set("prod", "api", "token", "abc"))
	got, err := s.Get("prod", "api", "token")
	require.NoError(t, err)
	assert.Equal(t, "abc", got)
	assert.Len(t, base.data, 1)
	assert.Empty(t, assumed.data)
	assert.Empty(t, *accessKeys)
}

func TestSecretsManagerStore_AssumeRoleFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(nil, errResolveAuth).Times(4)

	base := newFakeSecretsManager()
	s, _ := roleTestStore(t, base, newFakeSecretsManager(), mockSTS, aws.String(testASMReadRole), aws.String(testASMWriteRole))

	err := s.Set("prod", "api", "token", "abc")
	require.ErrorIs(t, err, store.ErrAssumeRole)
	require.ErrorIs(t, err, errResolveAuth)

	_, err = s.Get("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)

	_, err = s.Keys("prod", "api")
	require.ErrorIs(t, err, store.ErrAssumeRole)

	_, err = s.Has("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)
	assert.Empty(t, base.data)
}

func TestSecretsManagerStore_AssumeRoleWithoutCredentials(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(&sts.AssumeRoleOutput{}, nil)

	s, _ := roleTestStore(t, newFakeSecretsManager(), newFakeSecretsManager(), mockSTS, nil, aws.String(testASMWriteRole))
	s.awsConfig = nil // Falls back to a region-only base configuration.

	err := s.Delete("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)
}

func TestNewSecretsManagerStore_RoleOptions(t *testing.T) {
	built, err := buildSecretsManagerStore("prod/asm", store.StoreConfig{Options: map[string]any{
		"region":         "us-east-1",
		"read_role_arn":  testASMReadRole,
		"write_role_arn": "",
	}})
	require.NoError(t, err)
	s, ok := built.(*SecretsManagerStore)
	require.True(t, ok)
	require.NotNil(t, s.readRoleArn)
	assert.Equal(t, testASMReadRole, *s.readRoleArn)
	assert.Nil(t, s.writeRoleArn, "an empty role ARN means no role")
	assert.NotNil(t, s.newSTSClient)
	assert.NotNil(t, s.newClient)
	assert.NotNil(t, s.newClient(aws.Config{Region: "us-east-1"}))
	assert.NotNil(t, s.newSTSClient(aws.Config{Region: "us-east-1"}))
}

func TestSecretsManagerStore_STSUsesTheStoreEndpoint(t *testing.T) {
	// STS shares the store's configuration, endpoint included, as the SSM store does: local AWS
	// emulators serve STS and Secrets Manager on the same endpoint.
	const endpoint = "http://localhost:4566"

	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(assumeRoleOutput("READER"), nil)

	s, _ := roleTestStore(t, newFakeSecretsManager(), newFakeSecretsManager(), mockSTS, aws.String(testASMReadRole), nil)
	s.awsConfig.BaseEndpoint = aws.String(endpoint)
	var got aws.Config
	s.newSTSClient = func(cfg aws.Config) STSClient {
		got = cfg
		return mockSTS
	}

	_, err := s.readClient(context.Background())
	require.NoError(t, err)
	assert.Equal(t, endpoint, aws.ToString(got.BaseEndpoint))
}

func TestSecretsManagerStore_AssumeRoleAccessDeniedIsPermissionDenied(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	denied := &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized to perform sts:AssumeRole"}
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(nil, denied)

	s, _ := roleTestStore(t, newFakeSecretsManager(), newFakeSecretsManager(), mockSTS, aws.String(testASMReadRole), nil)

	_, err := s.Get("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)
	require.ErrorIs(t, err, store.ErrPermissionDenied)
	require.ErrorIs(t, err, denied)
	assert.NotErrorIs(t, err, errUtils.ErrAuthenticationUnavailable)
}

func TestSecretsManagerStore_AssumeRoleOtherFailureIsNotPermissionDenied(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	throttled := &smithy.GenericAPIError{Code: "Throttling", Message: "rate exceeded"}
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(nil, throttled)

	s, _ := roleTestStore(t, newFakeSecretsManager(), newFakeSecretsManager(), mockSTS, aws.String(testASMReadRole), nil)

	_, err := s.Get("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)
	require.ErrorIs(t, err, throttled)
	assert.NotErrorIs(t, err, store.ErrPermissionDenied)
	assert.NotErrorIs(t, err, errUtils.ErrAuthenticationUnavailable)
}

func TestSecretsManagerStore_AssumeRoleExpiredTokenIsAuthenticationUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockSTS := NewMockSTSClient(ctrl)
	expired := &smithy.GenericAPIError{Code: "ExpiredToken", Message: "token expired"}
	mockSTS.EXPECT().AssumeRole(gomock.Any(), gomock.Any()).Return(nil, expired)

	s, _ := roleTestStore(t, newFakeSecretsManager(), newFakeSecretsManager(), mockSTS, aws.String(testASMReadRole), nil)

	_, err := s.Get("prod", "api", "token")
	require.ErrorIs(t, err, store.ErrAssumeRole)
	require.ErrorIs(t, err, errUtils.ErrAuthenticationUnavailable)
	require.ErrorIs(t, err, expired)
	assert.NotErrorIs(t, err, store.ErrPermissionDenied)
}
