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

	legacy := *approved
	legacy.AccessKeyID = "synthetic-second-profile"
	legacy.PermissionSetTarget = nil
	require.NoError(t, manager.WriteCredentials("sso", "operator.legacy", &legacy))

	path := manager.GetCredentialsPath("sso")
	assert.Equal(t, target, ReadPermissionSetTarget(path, "operator"))
	assert.Nil(t, ReadPermissionSetTarget(path, "operator.legacy"))
	file, err := LoadINIFile(path)
	require.NoError(t, err)
	assert.Equal(t, approved.AccessKeyID, file.Section("operator").Key("aws_access_key_id").String())
	assert.Equal(t, legacy.AccessKeyID, file.Section("operator.legacy").Key("aws_access_key_id").String())
}
