package aws

import (
	"crypto/sha256"
	"fmt"
	"time"

	ini "gopkg.in/ini.v1"

	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	permissionSetAccountIDKey   = "atmos_sso_account_id"
	permissionSetNameKey        = "atmos_sso_permission_set"
	permissionSetAccountNameKey = "atmos_sso_account_name"
	permissionSetExpirationKey  = "atmos_sso_expiration"
	permissionSetSessionHashKey = "atmos_sso_session_hash"
)

func writePermissionSetTarget(section *ini.Section, creds *types.AWSCredentials) {
	target := creds.PermissionSetTarget
	if target == nil {
		section.DeleteKey(permissionSetAccountIDKey)
		section.DeleteKey(permissionSetNameKey)
		section.DeleteKey(permissionSetAccountNameKey)
		section.DeleteKey(permissionSetExpirationKey)
		section.DeleteKey(permissionSetSessionHashKey)
		return
	}
	section.Key(permissionSetAccountIDKey).SetValue(target.AccountID)
	section.Key(permissionSetNameKey).SetValue(target.PermissionSet)
	section.Key(permissionSetAccountNameKey).SetValue(target.AccountName)
	section.Key(permissionSetExpirationKey).SetValue(creds.Expiration)
	section.Key(permissionSetSessionHashKey).SetValue(permissionSetSessionHash(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken))
}

// ReadPermissionSetTarget reads the Identity Center target from the same profile
// that contains the session. Older sessions and profiles with credential
// overrides do not carry sufficient evidence.
func ReadPermissionSetTarget(credentialsPath, configPath, profile string) *types.AWSPermissionSetTarget {
	return ReadPermissionSetTargetForSession(credentialsPath, configPath, profile, nil)
}

// ReadPermissionSetTargetForSession also requires an exact match to the loaded session when supplied.
func ReadPermissionSetTargetForSession(credentialsPath, configPath, profile string, creds *types.AWSCredentials) *types.AWSPermissionSetTarget {
	defer perf.Track(nil, "aws.ReadPermissionSetTarget")()

	if !isDirectAWSProfile(configPath, profile) {
		return nil
	}
	file, err := LoadINIFile(credentialsPath)
	if err != nil {
		return nil
	}
	section, err := file.GetSection(profile)
	if err != nil {
		return nil
	}
	keys := section.KeysHash()
	if !matchesStoredPermissionSetSession(keys) {
		return nil
	}
	if creds != nil && keys[permissionSetSessionHashKey] != permissionSetSessionHash(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken) {
		return nil
	}
	target := types.AWSPermissionSetTarget{
		AccountID:     keys[permissionSetAccountIDKey],
		PermissionSet: keys[permissionSetNameKey],
		AccountName:   keys[permissionSetAccountNameKey],
	}
	if target.AccountID == "" || target.PermissionSet == "" {
		return nil
	}
	return &target
}

// Only Atmos's generated AWS config profile describes a direct session.
// Extra profile settings can redirect SDKs to a different role or provider.
func isDirectAWSProfile(path, profile string) bool {
	file, err := LoadINIFile(path)
	if err != nil {
		return false
	}
	if profile != "default" {
		profile = "profile " + profile
	}
	section, err := file.GetSection(profile)
	if err != nil {
		return false
	}
	for _, key := range section.KeyStrings() {
		if key != "region" && key != "output" {
			return false
		}
	}
	return true
}

func matchesStoredPermissionSetSession(keys map[string]string) bool {
	for key := range keys {
		switch key {
		case "aws_access_key_id", "aws_secret_access_key", "aws_session_token",
			permissionSetAccountIDKey, permissionSetNameKey, permissionSetAccountNameKey,
			permissionSetExpirationKey, permissionSetSessionHashKey:
		default:
			return false
		}
	}
	expiration, err := time.Parse(time.RFC3339, keys[permissionSetExpirationKey])
	if err != nil || !time.Now().Before(expiration) {
		return false
	}
	accessKey, secret, token := keys["aws_access_key_id"], keys["aws_secret_access_key"], keys["aws_session_token"]
	return accessKey != "" && secret != "" && token != "" &&
		keys[permissionSetSessionHashKey] == permissionSetSessionHash(accessKey, secret, token)
}

// Bind the target to the session so a credential-file update by another AWS
// tool invalidates the old target even if it preserves unknown INI keys.
func permissionSetSessionHash(accessKey, secret, token string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(accessKey+"\x00"+secret+"\x00"+token)))
}
