package auth

import (
	"context"
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/policy"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/schema"
)

func checkAuthExecPolicy(cmd *cobra.Command, input *policy.AuthExecInput) error {
	input.CommandPath = internal.PolicyCommandPath(cmd)
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	return admission.Check(ctx, &policy.Request{Kind: policy.AuthExec, Input: data})
}

func collectAuthExecPolicyInput(config *schema.AuthConfig, whoami *authTypes.WhoamiInfo, envList []string) (policy.AuthExecInput, error) {
	var input policy.AuthExecInput
	enabled, err := admission.HasRules(policy.AuthExec)
	if err != nil || !enabled || whoami == nil {
		return input, err
	}
	input.Identity = whoami.Identity
	identity := config.Identities[whoami.Identity]
	if identity.Kind != authTypes.ProviderKindAWSPermissionSet ||
		config.Providers[whoami.Provider].Kind != authTypes.ProviderKindAWSIAMIdentityCenter {
		return input, nil
	}

	// Use the profile prepared for the child, which is also the source of
	// cached sessions when the keyring is disabled.
	env := envpkg.SliceToMap(envList)
	profile := env["AWS_PROFILE"]
	if profile != whoami.Identity || overridesAWSProfile(env, profile) {
		return input, nil
	}
	target := awsCloud.ReadPermissionSetTarget(env["AWS_SHARED_CREDENTIALS_FILE"], env["AWS_CONFIG_FILE"], profile)
	if target == nil || !matchesPermissionSetTarget(&identity, target) {
		return input, nil
	}
	input.AWS = &policy.AuthExecAWSInput{AccountID: target.AccountID, PermissionSet: target.PermissionSet}
	return input, nil
}

func overridesAWSProfile(env map[string]string, profile string) bool {
	// AWS clients may recognize the legacy static key names or give
	// AWS_DEFAULT_PROFILE precedence over AWS_PROFILE.
	return env["AWS_DEFAULT_PROFILE"] != "" && env["AWS_DEFAULT_PROFILE"] != profile ||
		env["AWS_ACCESS_KEY"] != "" || env["AWS_SECRET_KEY"] != ""
}

func matchesPermissionSetTarget(identity *schema.Identity, target *authTypes.AWSPermissionSetTarget) bool {
	permissionSet, _ := identity.Principal["name"].(string)
	if permissionSet != target.PermissionSet {
		return false
	}
	account, _ := identity.Principal["account"].(map[string]any)
	if id, _ := account["id"].(string); id != "" {
		return id == target.AccountID
	}
	name, _ := account["name"].(string)
	return name != "" && name == target.AccountName
}
