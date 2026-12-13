package auth

import (
	"context"
	"maps"
	"path/filepath"
	"runtime"
	"strings"

	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

// WithCredentialEnvironmentDefaults records lower-priority variables a launcher
// will reapply under the prepared environment. It affects policy evidence only.
func WithCredentialEnvironmentDefaults(ctx context.Context, defaults map[string]string) context.Context {
	defer perf.Track(nil, "auth.WithCredentialEnvironmentDefaults")()
	return context.WithValue(ctx, credentialEnvironmentDefaultsKey{}, defaults)
}

// WithUnverifiedCredentialEnvironment omits the AWS target when a later
// launch layer can change the credential selection Atmos prepared.
func WithUnverifiedCredentialEnvironment(ctx context.Context) context.Context {
	defer perf.Track(nil, "auth.WithUnverifiedCredentialEnvironment")()
	return context.WithValue(ctx, unverifiedCredentialEnvironmentKey{}, true)
}

type unverifiedCredentialEnvironmentKey struct{}

type (
	credentialEnvironmentDefaultsKey    struct{}
	credentialDefaultProfileOverrideKey struct{}
)

const awsDefaultProfile = "AWS_DEFAULT_PROFILE"

func (m *manager) checkCredentialHandoff(ctx context.Context, identityName, delivery string, creds types.ICredentials, env map[string]string) error {
	enabled, err := guard.Enabled("credentials")
	if err != nil || !enabled {
		return err
	}
	input := guard.CredentialsInput{Delivery: delivery}
	identity := m.config.Identities[identityName]
	if identityName != "" && !isAmbientIdentity(identity.Kind) && (creds != nil || env != nil) {
		input.Identity = identityName
	}
	if m.stackInfo != nil {
		input.Component = m.stackInfo.ComponentFromArg
		input.Stack = m.stackInfo.Stack
	}
	if env == nil || !credentialEnvironmentUnverified(ctx) {
		input.AWS = m.permissionSetPolicyInput(identityName, &identity, creds, handoffEnvironment(ctx, env))
	}
	return guard.Credentials(ctx, &input)
}

func (m *manager) permissionSetPolicyInput(name string, identity *schema.Identity, creds types.ICredentials, env map[string]string) *guard.AWSCredentialsInput {
	if identity.Kind != types.ProviderKindAWSPermissionSet ||
		m.config.Providers[m.GetProviderForIdentity(name)].Kind != types.ProviderKindAWSIAMIdentityCenter {
		return nil
	}
	target := permissionSetHandoffTarget(name, creds, env)
	if target == nil || !matchesPermissionSetTarget(identity, target) {
		return nil
	}
	return &guard.AWSCredentialsInput{AccountID: target.AccountID, PermissionSet: target.PermissionSet}
}

func credentialEnvironmentUnverified(ctx context.Context) bool {
	return ctx != nil && ctx.Value(unverifiedCredentialEnvironmentKey{}) == true
}

func handoffEnvironment(ctx context.Context, env map[string]string) map[string]string {
	if ctx == nil || env == nil {
		return env
	}
	defaults, _ := ctx.Value(credentialEnvironmentDefaultsKey{}).(map[string]string)
	if len(defaults) == 0 {
		return env
	}
	actual := maps.Clone(defaults)
	maps.Copy(actual, env)
	if profile, exists := ctx.Value(credentialDefaultProfileOverrideKey{}).(string); exists {
		actual[awsDefaultProfile] = profile
	}
	return actual
}

func isAmbientIdentity(kind string) bool {
	return kind == types.IdentityKindAmbient || kind == types.IdentityKindAWSAmbient
}

func permissionSetHandoffTarget(identityName string, creds types.ICredentials, env map[string]string) *types.AWSPermissionSetTarget {
	if env == nil {
		if aws, ok := creds.(*types.AWSCredentials); ok && !aws.IsExpired() {
			return aws.PermissionSetTarget
		}
		return nil
	}
	profile := env["AWS_PROFILE"]
	if profile != identityName || overridesAWSProfile(env, profile) || ambiguousWindowsAWSKeys(env) {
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
func ambiguousWindowsAWSKeys(env map[string]string) bool {
	if runtime.GOOS != "windows" {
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

func matchesPermissionSetTarget(identity *schema.Identity, target *types.AWSPermissionSetTarget) bool {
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

// CheckPreparedCredentialEnvironment rechecks an environment when the caller
// adds overrides after preparation, before delivering it to a child.
func CheckPreparedCredentialEnvironment(ctx context.Context, authManager AuthManager, identity string, environment []string) error {
	defer perf.Track(nil, "auth.CheckPreparedCredentialEnvironment")()
	if m, ok := authManager.(*manager); ok {
		return m.checkCredentialHandoff(ctx, m.canonicalIdentityName(identity), guard.CredentialEnvironmentDelivery, nil, environListToMap(environment))
	}
	return guard.UnmanagedEnvironment(ctx)
}

// WithCredentialLaunch preserves the manager's identity for an executable
// that merges environment variables at its own launch boundary.
func WithCredentialLaunch(ctx context.Context, authManager AuthManager, identity string) context.Context {
	defer perf.Track(nil, "auth.WithCredentialLaunch")()

	if authManager == nil || identity == "" {
		return ctx
	}
	return guard.WithCredentialLaunchCheck(ctx, func(ctx context.Context, env []string) error {
		return CheckPreparedCredentialEnvironment(ctx, authManager, identity, env)
	})
}
