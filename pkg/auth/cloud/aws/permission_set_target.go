package aws

import (
	"time"

	ini "gopkg.in/ini.v1"

	"github.com/cloudposse/atmos/pkg/auth/types"
)

const (
	permissionSetAccountIDKey   = "atmos_sso_account_id"
	permissionSetNameKey        = "atmos_sso_permission_set"
	permissionSetAccountNameKey = "atmos_sso_account_name"
	permissionSetExpirationKey  = "atmos_sso_expiration"
)

func writePermissionSetTarget(section *ini.Section, creds *types.AWSCredentials) {
	target := creds.PermissionSetTarget
	if target == nil {
		section.DeleteKey(permissionSetAccountIDKey)
		section.DeleteKey(permissionSetNameKey)
		section.DeleteKey(permissionSetAccountNameKey)
		section.DeleteKey(permissionSetExpirationKey)
		return
	}
	section.Key(permissionSetAccountIDKey).SetValue(target.AccountID)
	section.Key(permissionSetNameKey).SetValue(target.PermissionSet)
	section.Key(permissionSetAccountNameKey).SetValue(target.AccountName)
	section.Key(permissionSetExpirationKey).SetValue(creds.Expiration)
}

// ReadPermissionSetTarget reads the Identity Center target from the same profile
// that contains the session. Older sessions do not carry this evidence.
func ReadPermissionSetTarget(path, profile string) *types.AWSPermissionSetTarget {
	file, err := LoadINIFile(path)
	if err != nil {
		return nil
	}
	section, err := file.GetSection(profile)
	if err != nil {
		return nil
	}
	expiration, err := time.Parse(time.RFC3339, iniValue(section, permissionSetExpirationKey))
	if err != nil || !time.Now().Before(expiration) ||
		iniValue(section, "aws_access_key_id") == "" ||
		iniValue(section, "aws_secret_access_key") == "" ||
		iniValue(section, "aws_session_token") == "" {
		return nil
	}
	target := types.AWSPermissionSetTarget{
		AccountID:     iniValue(section, permissionSetAccountIDKey),
		PermissionSet: iniValue(section, permissionSetNameKey),
		AccountName:   iniValue(section, permissionSetAccountNameKey),
	}
	if target.AccountID == "" || target.PermissionSet == "" {
		return nil
	}
	return &target
}

func iniValue(section *ini.Section, name string) string {
	key, err := section.GetKey(name)
	if err != nil {
		return ""
	}
	return key.String()
}
