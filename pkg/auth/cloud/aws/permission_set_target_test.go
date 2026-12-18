package aws

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth/types"
)

func TestPermissionSetTargetUsesLiteralProfileName(t *testing.T) {
	manager, err := NewAWSFileManager(t.TempDir(), "")
	require.NoError(t, err)
	target := &types.AWSPermissionSetTarget{AccountID: "111122223333", PermissionSet: "Operator"}
	approved := &types.AWSCredentials{
		AccessKeyID:         "synthetic-first-profile",
		SecretAccessKey:     "synthetic-secret",
		SessionToken:        "synthetic-session",
		Expiration:          time.Now().Add(time.Hour).Format(time.RFC3339),
		PermissionSetTarget: target,
	}
	require.NoError(t, manager.WriteCredentials("sso", "operator", approved))
	require.NoError(t, manager.WriteConfig("sso", "operator", "us-east-1", ""))

	legacy := *approved
	legacy.AccessKeyID = "synthetic-second-profile"
	legacy.PermissionSetTarget = nil
	require.NoError(t, manager.WriteCredentials("sso", "operator.legacy", &legacy))
	require.NoError(t, manager.WriteConfig("sso", "operator.legacy", "us-east-1", ""))

	path := manager.GetCredentialsPath("sso")
	config := manager.GetConfigPath("sso")
	assert.Equal(t, target, ReadPermissionSetTarget(path, config, "operator"))
	assert.Nil(t, ReadPermissionSetTarget(path, config, "operator.legacy"))
	file, err := LoadINIFile(path)
	require.NoError(t, err)
	assert.Equal(t, approved.AccessKeyID, file.Section("operator").Key("aws_access_key_id").String())
	assert.Equal(t, legacy.AccessKeyID, file.Section("operator.legacy").Key("aws_access_key_id").String())

	t.Run("replacement credentials invalidate previous metadata", func(t *testing.T) {
		file.Section("operator").Key("aws_access_key_id").SetValue(legacy.AccessKeyID)
		require.NoError(t, file.SaveTo(path))
		assert.Nil(t, ReadPermissionSetTarget(path, config, "operator"))
	})

	t.Run("config can redirect the profile to another role", func(t *testing.T) {
		require.NoError(t, manager.WriteCredentials("sso", "operator", approved))
		configFile, err := LoadINIFile(config)
		require.NoError(t, err)
		configFile.Section("profile operator").Key("role_arn").SetValue("arn:aws:iam::999988887777:role/other")
		require.NoError(t, configFile.SaveTo(config))
		assert.Nil(t, ReadPermissionSetTarget(path, config, "operator"))
	})
}
