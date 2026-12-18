package aws

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCredentialPolicyRequiresAbsoluteAWSProfilePaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	files, err := awsCloud.NewAWSFileManager(dir, "")
	require.NoError(t, err)
	target := &types.AWSPermissionSetTarget{AccountID: "111122223333", PermissionSet: "Operator"}
	require.NoError(t, files.WriteCredentials("sso", "operator", &types.AWSCredentials{
		AccessKeyID:         "synthetic-key",
		SecretAccessKey:     "synthetic-secret",
		SessionToken:        "synthetic-session",
		Expiration:          time.Now().Add(time.Hour).Format(time.RFC3339),
		PermissionSetTarget: target,
	}))
	require.NoError(t, files.WriteConfig("sso", "operator", "us-east-1", ""))
	env := map[string]string{
		"AWS_PROFILE":                 "operator",
		"AWS_SHARED_CREDENTIALS_FILE": files.GetCredentialsPath("sso"),
		"AWS_CONFIG_FILE":             files.GetConfigPath("sso"),
	}
	require.Equal(t, target, permissionSetHandoffTarget("operator", nil, env))

	for _, key := range []string{"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		absolute := env[key]
		relative, err := filepath.Rel(dir, absolute)
		require.NoError(t, err)
		env[key] = relative
		assert.Nil(t, permissionSetHandoffTarget("operator", nil, env), "%s can resolve differently in the child", key)
		env[key] = absolute
	}
}

func TestTerraformHandoffAWSProfilePrecedence(t *testing.T) {
	prepared := map[string]string{"AWS_PROFILE": "operator", awsDefaultProfile: "operator"}
	defaults := map[string]string{"AWS_PROFILE": "unused", awsDefaultProfile: "different"}
	handoff := types.CredentialPolicyHandoff{PreparedEnvironment: prepared, EnvironmentDefaults: defaults}
	assert.Equal(t, "operator", permissionSetHandoffEnvironment(handoff)[awsDefaultProfile])

	handoff.DefaultOverridesPrepared = func(key string) bool { return key != "AWS_PROFILE" }
	actual := permissionSetHandoffEnvironment(handoff)
	assert.Equal(t, "operator", actual["AWS_PROFILE"])
	assert.Equal(t, "different", actual[awsDefaultProfile])
	assert.True(t, overridesAWSProfile(actual, actual["AWS_PROFILE"]))

	for _, override := range []string{"operator", ""} {
		defaults[awsDefaultProfile] = override
		actual := permissionSetHandoffEnvironment(handoff)
		assert.Equal(t, override, actual[awsDefaultProfile])
		assert.False(t, overridesAWSProfile(actual, actual["AWS_PROFILE"]))
	}
	assert.Equal(t, "operator", prepared[awsDefaultProfile])

	for _, key := range []string{"AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_SECURITY_TOKEN", "AWS_WEB_IDENTITY_TOKEN_FILE"} {
		t.Run(key, func(t *testing.T) {
			prepared[key] = ""
			defaults[key] = "synthetic-override"
			t.Cleanup(func() {
				delete(prepared, key)
				delete(defaults, key)
			})
			actual := permissionSetHandoffEnvironment(handoff)
			assert.Equal(t, "operator", actual["AWS_PROFILE"])
			assert.Equal(t, "synthetic-override", actual[key])
			assert.True(t, overridesAWSProfile(actual, actual["AWS_PROFILE"]))
			assert.Empty(t, prepared[key])
		})
	}
}

func TestPermissionSetCredentialPolicyEvidence(t *testing.T) {
	identity, err := NewPermissionSetIdentity("operator", &schema.Identity{
		Kind: types.ProviderKindAWSPermissionSet,
		Principal: map[string]any{
			"name": "Operator", "account": map[string]any{"id": "111122223333"},
		},
	})
	require.NoError(t, err)
	source := identity.(*permissionSetIdentity)
	creds := &types.AWSCredentials{
		Expiration:          time.Now().Add(time.Hour).Format(time.RFC3339),
		PermissionSetTarget: &types.AWSPermissionSetTarget{AccountID: "111122223333", PermissionSet: "Operator"},
	}
	handoff := types.CredentialPolicyHandoff{Credentials: creds, RootProviderKind: types.ProviderKindAWSIAMIdentityCenter}
	var input guard.CredentialsInput
	source.AddCredentialPolicyEvidence(&input, handoff)
	assert.Equal(t, &guard.AWSCredentialsInput{AccountID: "111122223333", PermissionSet: "Operator"}, input.AWS)

	input.AWS = nil
	handoff.RootProviderKind = "aws/other"
	source.AddCredentialPolicyEvidence(&input, handoff)
	assert.Nil(t, input.AWS)
}

func TestPermissionSetWindowsCredentialEnvironment(t *testing.T) {
	env := map[string]string{"AWS_PROFILE": "operator", "aws_default_profile": "other"}
	assert.True(t, ambiguousWindowsAWSKeys(env, "windows"))
	assert.False(t, ambiguousWindowsAWSKeys(env, "linux"))
	assert.True(t, canOverrideCredentialSelection(map[string]string{"aws_profile": ""}))
	assert.False(t, canOverrideCredentialSelection(map[string]string{"GREETING": "hello"}))
}
