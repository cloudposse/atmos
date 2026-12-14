package aws

import (
	"maps"
	"path/filepath"
	"runtime"
	"strings"

	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

const awsDefaultProfile = "AWS_DEFAULT_PROFILE"

// AddCredentialPolicyEvidence supplies only verified Identity Center targets.
func (i *permissionSetIdentity) AddCredentialPolicyEvidence(input *guard.CredentialsInput, handoff types.CredentialPolicyHandoff) {
	defer perf.Track(nil, "aws.permissionSetIdentity.AddCredentialPolicyEvidence")()

	if handoff.RootProviderKind != types.ProviderKindAWSIAMIdentityCenter {
		return
	}
	if handoff.PreparedEnvironment != nil && canOverrideCredentialSelection(handoff.LateEnvironment) {
		return
	}
	target := permissionSetHandoffTarget(i.name, handoff.Credentials, permissionSetHandoffEnvironment(handoff))
	if target != nil && i.matchesPermissionSetTarget(target) {
		input.AWS = &guard.AWSCredentialsInput{AccountID: target.AccountID, PermissionSet: target.PermissionSet}
	}
}

func permissionSetHandoffEnvironment(handoff types.CredentialPolicyHandoff) map[string]string {
	prepared, defaults := handoff.PreparedEnvironment, handoff.EnvironmentDefaults
	if prepared == nil || len(defaults) == 0 {
		return prepared
	}
	actual := maps.Clone(defaults)
	maps.Copy(actual, prepared)
	// The launcher writes managed values (including AWS_PROFILE) into its
	// final layer. AWS_DEFAULT_PROFILE is unmanaged and that layer can replace it.
	if profile, exists := defaults[awsDefaultProfile]; exists && handoff.ReappliesEnvironmentDefaults {
		actual[awsDefaultProfile] = profile
	}
	return actual
}

func canOverrideCredentialSelection(environment map[string]string) bool {
	for key := range environment {
		switch strings.ToUpper(key) {
		case "AWS_PROFILE", awsDefaultProfile, "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE",
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN",
			"AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN",
			"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI":
			return true
		}
	}
	return false
}

func permissionSetHandoffTarget(identityName string, creds types.ICredentials, env map[string]string) *types.AWSPermissionSetTarget {
	if env == nil {
		if aws, ok := creds.(*types.AWSCredentials); ok && aws != nil && !aws.IsExpired() {
			return aws.PermissionSetTarget
		}
		return nil
	}
	profile := env["AWS_PROFILE"]
	if profile != identityName || overridesAWSProfile(env, profile) || ambiguousWindowsAWSKeys(env, runtime.GOOS) {
		return nil
	}
	credentialsPath, configPath := env["AWS_SHARED_CREDENTIALS_FILE"], env["AWS_CONFIG_FILE"]
	// The child can start in another directory. Relative paths cannot
	// identify the same files from Atmos's working directory.
	if !filepath.IsAbs(credentialsPath) || !filepath.IsAbs(configPath) {
		return nil
	}
	return awsCloud.ReadPermissionSetTarget(credentialsPath, configPath, profile)
}

func overridesAWSProfile(env map[string]string, profile string) bool {
	// AWS clients may recognize the legacy static key names or give
	// AWS_DEFAULT_PROFILE precedence over AWS_PROFILE.
	if defaultProfile := env[awsDefaultProfile]; defaultProfile != "" && defaultProfile != profile {
		return true
	}
	for _, key := range []string{
		"AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_WEB_IDENTITY_TOKEN_FILE",
		"AWS_ROLE_ARN", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
	} {
		if env[key] != "" {
			return true
		}
	}
	return false
}

// Windows environment keys are case-insensitive at process launch. If an
// AWS key has another spelling, the upper-case map cannot prove precedence.
func ambiguousWindowsAWSKeys(env map[string]string, goos string) bool {
	if goos != "windows" {
		return false
	}
	for key := range env {
		upper := strings.ToUpper(key)
		if key != upper && strings.HasPrefix(upper, "AWS_") {
			return true
		}
	}
	return false
}

func (i *permissionSetIdentity) matchesPermissionSetTarget(target *types.AWSPermissionSetTarget) bool {
	permissionSet, err := i.getPermissionSetName()
	if err != nil || permissionSet != target.PermissionSet {
		return false
	}
	name, id, err := i.getAccountDetails()
	if err != nil {
		return false
	}
	if id != "" {
		return id == target.AccountID
	}
	return name == target.AccountName
}
