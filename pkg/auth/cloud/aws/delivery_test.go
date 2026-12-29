package aws

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestResolveCredentialDelivery(t *testing.T) {
	for _, tc := range []struct {
		name        string
		credentials map[string]any
		want        CredentialDelivery
	}{
		{"nil", nil, DeliveryProfile},
		{"absent", map[string]any{}, DeliveryProfile},
		{"explicit null", map[string]any{"delivery": nil}, DeliveryProfile},
		{"profile", map[string]any{"delivery": "profile"}, DeliveryProfile},
		{"env", map[string]any{"delivery": "env"}, DeliveryEnv},
		{"trim", map[string]any{"delivery": " env "}, DeliveryEnv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveCredentialDelivery("deploy", tc.credentials)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	for _, value := range []any{"ENV", " ", "unknown", false, 1, map[string]any{}} {
		_, err := ResolveCredentialDelivery("deploy", map[string]any{"delivery": value})
		require.ErrorIs(t, err, errUtils.ErrInvalidCredentialDelivery)
		assert.Equal(t, []string{"Set credentials.delivery to profile or env."}, errUtils.AllHints(err))
	}
}

func TestPrepareDeliveryEnvironment(t *testing.T) {
	input := map[string]string{
		"AWS_PROFILE":                 "parent",
		"AWS_CONFIG_FILE":             "cfg",
		"AWS_SHARED_CREDENTIALS_FILE": "creds",
		"AWS_SDK_LOAD_CONFIG":         "1",
		"AWS_WEB_IDENTITY_TOKEN_FILE": "web",
		"AWS_ROLE_ARN":                "arn",
		"AWS_ROLE_SESSION_NAME":       "old",
		"AWS_ACCESS_KEY_ID":           "old",
		"AWS_SECRET_ACCESS_KEY":       "old",
		"AWS_SESSION_TOKEN":           "old",
		"AWS_SECURITY_TOKEN":          "old",
		"AWS_ENDPOINT_URL":            "http://localhost",
		"AWS_ENDPOINT_URL_STS":        "http://localhost:9000",
		"KUBECONFIG":                  "cluster",
		"OTHER":                       "unchanged",
	}
	before := maps.Clone(input)
	d := DeliveryEnvironment{Mode: DeliveryProfile, Profile: "deploy", CredentialsFile: "new", ConfigFile: "config", Region: "us-east-2"}
	got, err := PrepareDeliveryEnvironment(input, &d)
	require.NoError(t, err)
	assert.Equal(t, PrepareEnvironment(input, d.Profile, d.CredentialsFile, d.ConfigFile, d.Region), got)
	d.Mode = DeliveryEnv
	for _, session := range []*types.AWSCredentials{nil, {}, {AccessKeyID: "incomplete"}} {
		d.Session = session
		_, err = PrepareDeliveryEnvironment(input, &d)
		require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	}
	d.Session = &types.AWSCredentials{AccessKeyID: "synthetic-delivery-key", SecretAccessKey: "synthetic-delivery-secret", SessionToken: "synthetic-delivery-token"}
	got, err = PrepareDeliveryEnvironment(input, &d)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"AWS_ACCESS_KEY_ID": d.Session.AccessKeyID, "AWS_SECRET_ACCESS_KEY": d.Session.SecretAccessKey,
		"AWS_SESSION_TOKEN": d.Session.SessionToken, "AWS_SECURITY_TOKEN": d.Session.SessionToken,
		"AWS_REGION": d.Region, "AWS_DEFAULT_REGION": d.Region, "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_ENDPOINT_URL": "http://localhost", "AWS_ENDPOINT_URL_STS": "http://localhost:9000", "KUBECONFIG": "cluster", "OTHER": "unchanged",
	}, got)
	assert.Equal(t, before, input)
	for _, value := range []string{d.Session.AccessKeyID, d.Session.SecretAccessKey, d.Session.SessionToken} {
		assert.NotContains(t, atmosio.MaskString(value), value)
	}
	got["OTHER"] = "child"
	assert.Equal(t, "unchanged", input["OTHER"])
	input["KUBECONFIG"] = "parent"
	assert.Equal(t, "cluster", got["KUBECONFIG"])
}

func TestSetEnvironmentVariablesDelivery(t *testing.T) {
	stack := &schema.ConfigAndStacksInfo{ComponentEnvSection: map[string]any{"AWS_PROFILE": "parent", "KUBECONFIG": "keep"}}
	auth := &schema.AuthContext{AWS: &schema.AWSAuthContext{Profile: "deploy", EnvDelivery: true}}
	require.ErrorIs(t, SetEnvironmentVariables(auth, stack), errUtils.ErrNoCredentialsFound)
	session := &types.AWSCredentials{AccessKeyID: "test-access", SecretAccessKey: "test-secret", SessionToken: "test-token"}
	require.NoError(t, SetEnvironmentVariables(auth, stack, WithDelivery(DeliveryEnv, session)))
	assert.Equal(t, "keep", stack.ComponentEnvSection["KUBECONFIG"])
	assert.Equal(t, session.AccessKeyID, stack.ComponentEnvSection["AWS_ACCESS_KEY_ID"])
	assert.Equal(t, session.SecretAccessKey, stack.ComponentEnvSection["AWS_SECRET_ACCESS_KEY"])
	assert.Equal(t, session.SessionToken, stack.ComponentEnvSection["AWS_SESSION_TOKEN"])
	for _, key := range []string{"AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		assert.NotContains(t, stack.ComponentEnvSection, key)
	}
}

func TestIsEnvDeliveryManagedKey(t *testing.T) {
	for _, key := range []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN",
		"AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_SDK_LOAD_CONFIG", "AWS_DEFAULT_PROFILE",
		"aws_profile",
	} {
		assert.True(t, IsEnvDeliveryManagedKey(key), key)
	}
	for _, key := range []string{"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT_URL", "KUBECONFIG", ""} {
		assert.False(t, IsEnvDeliveryManagedKey(key), key)
	}
}

// TestPrepareDeliveryEnvironmentRemovesCaseVariants covers Windows, where variable names are
// case-insensitive and an inherited aws_profile selects the same variable as AWS_PROFILE.
func TestPrepareDeliveryEnvironmentRemovesCaseVariants(t *testing.T) {
	input := map[string]string{
		"aws_profile":                 "inherited",
		"Aws_Config_File":             "inherited",
		"aws_shared_credentials_file": "inherited",
		"aws_access_key_id":           "inherited",
		"aws_secret_access_key":       "inherited",
		"aws_session_token":           "inherited",
		"Aws_Security_Token":          "inherited",
		"aws_region":                  "kept",
		"Other":                       "kept",
	}
	session := &types.AWSCredentials{AccessKeyID: "synthetic-key", SecretAccessKey: "synthetic-secret", SessionToken: "synthetic-token"}
	got, err := PrepareDeliveryEnvironment(input, &DeliveryEnvironment{Mode: DeliveryEnv, Profile: "deploy", Session: session})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"AWS_ACCESS_KEY_ID": session.AccessKeyID, "AWS_SECRET_ACCESS_KEY": session.SecretAccessKey,
		"AWS_SESSION_TOKEN": session.SessionToken, "AWS_SECURITY_TOKEN": session.SessionToken,
		"AWS_EC2_METADATA_DISABLED": "true", "aws_region": "kept", "Other": "kept",
	}, got)
}
