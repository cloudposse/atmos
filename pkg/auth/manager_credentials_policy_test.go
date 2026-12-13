package auth

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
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
	global := map[string]string{"AWS_PROFILE": "unused", awsDefaultProfile: "different"}
	ctx := terraformHandoffContext(t.Context(), global, nil)
	actual := handoffEnvironment(ctx, prepared)
	assert.Equal(t, "operator", actual["AWS_PROFILE"])
	assert.Equal(t, "different", actual[awsDefaultProfile])
	assert.True(t, overridesAWSProfile(actual, actual["AWS_PROFILE"]))

	for _, override := range []string{"operator", ""} {
		ctx := terraformHandoffContext(t.Context(), global, map[string]any{awsDefaultProfile: override})
		actual := handoffEnvironment(ctx, prepared)
		assert.Equal(t, override, actual[awsDefaultProfile])
		assert.False(t, overridesAWSProfile(actual, actual["AWS_PROFILE"]))
	}
	assert.Equal(t, "operator", prepared[awsDefaultProfile])
}
