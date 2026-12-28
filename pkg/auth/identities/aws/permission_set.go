package aws

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sso"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	principalName        = "name"
	principalAccount     = "account"
	principalAccountName = "name"
	principalAccountID   = "id"
)

// permissionSetIdentity implements AWS permission set identity.
type permissionSetIdentity struct {
	delivery         identityDelivery
	name             string
	config           *schema.Identity
	manager          types.AuthManager // Auth manager for resolving root provider
	rootProviderName string            // Cached root provider name from PostAuthenticate
	realm            string            // Credential isolation realm set by auth manager.
}

// NewPermissionSetIdentity creates a new AWS permission set identity.
func NewPermissionSetIdentity(name string, config *schema.Identity) (types.Identity, error) {
	if config.Kind != "aws/permission-set" {
		return nil, fmt.Errorf("%w: invalid identity kind for permission set: %s", errUtils.ErrInvalidIdentityKind, config.Kind)
	}

	return &permissionSetIdentity{
		name:   name,
		config: config,
	}, nil
}

// Kind returns the identity kind.
func (i *permissionSetIdentity) Kind() string {
	return "aws/permission-set"
}

// SetRealm sets the credential isolation realm for this identity.
func (i *permissionSetIdentity) SetRealm(realm string) {
	i.realm = realm
}

// Authenticate performs authentication using permission set.
//

func (i *permissionSetIdentity) Authenticate(ctx context.Context, baseCreds types.ICredentials) (types.ICredentials, error) {
	// Note: Caching is now handled at the manager level to prevent duplicates.

	awsBase, ok := baseCreds.(*types.AWSCredentials)
	if !ok {
		return nil, fmt.Errorf("%w: base AWS credentials are required for permission-set", errUtils.ErrInvalidIdentityConfig)
	}

	log.Debug("Permission set authentication started.", "identity", i.name)

	// Get permission set and account info.
	permissionSetName, err := i.getPermissionSetName()
	if err != nil {
		return nil, err
	}
	accountName, accountID, err := i.getAccountDetails()
	if err != nil {
		return nil, err
	}

	// Create SSO client and resolve account ID if needed.
	ssoClient, err := i.newSSOClient(ctx, awsBase)
	if err != nil {
		return nil, err
	}
	accountID, err = i.resolveAccountID(ctx, ssoClient, accountName, accountID, awsBase.AccessKeyID)
	if err != nil {
		return nil, err
	}

	// Get role credentials for the permission set.
	roleCredsResp, err := ssoClient.GetRoleCredentials(ctx, &sso.GetRoleCredentialsInput{
		AccountId:   awssdk.String(accountID),
		RoleName:    awssdk.String(permissionSetName),
		AccessToken: awssdk.String(awsBase.AccessKeyID),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: failed to get role credentials: %w", errUtils.ErrAuthenticationFailed, err)
	}

	// Convert to our credential format. The base credentials carry the Identity
	// Center region, which is only where the SSO portal lives; the role
	// credentials get the identity's own region (principal.region, inherited
	// through the chain) so AWS_REGION for components matches `atmos auth exec`.
	region := i.resolveRegion()
	if region == "" {
		region = awsBase.Region
	}
	creds, err := i.buildCredsFromRole(roleCredsResp, region)
	if err != nil {
		return nil, err
	}

	creds.PermissionSetTarget = &types.AWSPermissionSetTarget{
		AccountID: accountID, PermissionSet: permissionSetName, AccountName: accountName,
	}
	log.Debug("Permission set authentication successful.", "identity", i.name)

	// Note: Caching handled at manager level.
	return creds, nil
}

// Validate validates the identity configuration.
func (i *permissionSetIdentity) Validate() error {
	if _, err := deliveryMode(i.name, i.config); err != nil {
		return err
	}

	if i.config.Principal == nil {
		return errUtils.Build(errUtils.ErrMissingPrincipal).
			WithExplanationf("Identity '%s' requires principal configuration", i.name).
			WithHint("Add 'principal' field with 'name' and 'account' to the identity configuration").
			WithContext("identity", i.name).
			WithExitCode(2).
			Err()
	}

	// Check permission set name in principal or spec (backward compatibility).
	var permissionSetName string
	var ok bool
	if permissionSetName, ok = i.config.Principal["name"].(string); !ok || permissionSetName == "" {
		return errUtils.Build(errUtils.ErrMissingPermissionSet).
			WithExplanationf("Missing permission set name for identity '%s'", i.name).
			WithHint("Add 'name' field to the identity's principal configuration").
			WithHint("Example: principal: { name: 'DevAccess', account: { id: '123456789012' } }").
			WithContext("identity", i.name).
			WithExitCode(2).
			Err()
	}

	// Check account info in principal.
	var accountSpec map[string]interface{}
	if accountSpec, ok = i.config.Principal["account"].(map[string]interface{}); !ok {
		return errUtils.Build(errUtils.ErrMissingAccountSpec).
			WithExplanationf("Missing account specification for identity '%s'", i.name).
			WithHint("Add 'account' field with 'name' or 'id' to the identity's principal configuration").
			WithHint("Example: principal: { name: 'DevAccess', account: { id: '123456789012' } }").
			WithContext("identity", i.name).
			WithExitCode(2).
			Err()
	}

	accountName, okName := accountSpec["name"].(string)
	accountID, okID := accountSpec["id"].(string)
	if !okName && !okID {
		return errUtils.Build(errUtils.ErrMissingAccountSpec).
			WithExplanationf("Account name or ID is required for identity '%s'", i.name).
			WithHint("Add 'name' or 'id' to the account configuration").
			WithHint("Example: account: { id: '123456789012' } or account: { name: 'production' }").
			WithContext("identity", i.name).
			WithExitCode(2).
			Err()
	}
	if accountName == "" && accountID == "" {
		return errUtils.Build(errUtils.ErrMissingAccountSpec).
			WithExplanationf("Account name or ID cannot be empty for identity '%s'", i.name).
			WithHint("Provide a valid account name or ID").
			WithContext("identity", i.name).
			WithExitCode(2).
			Err()
	}
	return nil
}

// Environment returns environment variables for this identity.
func (i *permissionSetIdentity) Environment() (map[string]string, error) {
	if env, err := i.delivery.identityEnvironment(i.name, i.config); err != nil || env != nil {
		return env, err
	}

	env := make(map[string]string)

	// Get root provider name for file storage.
	// If we can't resolve it (e.g., before authentication), skip AWS file vars.
	providerName, err := i.resolveRootProviderName()
	if err == nil {
		// Get AWS file environment variables.
		// Uses realm for credential isolation between different repositories.
		awsFileManager, err := awsCloud.NewAWSFileManager(filesBasePath(i.manager, i.name), i.realm)
		if err != nil {
			return nil, errors.Join(errUtils.ErrAuthAwsFileManagerFailed, err)
		}
		awsEnvVars := awsFileManager.GetEnvironmentVariables(providerName, i.name)

		// Convert to map format.
		for _, envVar := range awsEnvVars {
			env[envVar.Key] = envVar.Value
		}
	}

	// Resolve region through identity chain inheritance.
	// First checks identity principal, then parent identities, then provider.
	if region := i.resolveRegion(); region != "" {
		env["AWS_REGION"] = region
		env["AWS_DEFAULT_REGION"] = region
	}

	// Add environment variables from identity config.
	for _, envVar := range i.config.Env {
		env[envVar.Key] = envVar.Value
	}

	return env, nil
}

// Paths returns credential files/directories used by this identity.
func (i *permissionSetIdentity) Paths() ([]types.Path, error) {
	// Permission set identities don't add additional credential files beyond the provider.
	return []types.Path{}, nil
}

// PrepareEnvironment prepares environment variables for external processes.
// For AWS permission set identities, we use the shared AWS PrepareEnvironment helper
// which configures credential files, profile, region, and disables IMDS fallback.
func (i *permissionSetIdentity) PrepareEnvironment(ctx context.Context, environ map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "aws.permissionSetIdentity.PrepareEnvironment")()

	if env, err := i.delivery.environment(i.name, i.config, environ); err != nil || env != nil {
		return env, err
	}

	// Get root provider name for file storage.
	providerName, err := i.resolveRootProviderName()
	if err != nil {
		return environ, fmt.Errorf("failed to get provider name: %w", err)
	}

	// Uses realm for credential isolation between different repositories.
	awsFileManager, err := awsCloud.NewAWSFileManager(filesBasePath(i.manager, i.name), i.realm)
	if err != nil {
		return environ, fmt.Errorf("failed to create AWS file manager: %w", err)
	}

	credentialsFile := awsFileManager.GetCredentialsPath(providerName)
	configFile := awsFileManager.GetConfigPath(providerName)

	// Resolve region through identity chain inheritance.
	region := i.resolveRegion()

	// Use shared AWS environment preparation helper.
	return awsCloud.PrepareDeliveryEnvironment(environ, &awsCloud.DeliveryEnvironment{
		Mode: awsCloud.DeliveryProfile, Profile: i.name,
		CredentialsFile: credentialsFile, ConfigFile: configFile, Region: region,
	})
}

// GetProviderName extracts the provider name from the identity configuration.
func (i *permissionSetIdentity) GetProviderName() (string, error) {
	if i.config.Via != nil && i.config.Via.Provider != "" {
		return i.config.Via.Provider, nil
	}
	return "", fmt.Errorf("%w: permission set identity %q has no valid via provider configuration", errUtils.ErrInvalidAuthConfig, i.name)
}

// resolveRootProviderName resolves the root provider name for file storage.
// Tries manager first (if available), then falls back to cached value or config.
func (i *permissionSetIdentity) resolveRootProviderName() (string, error) {
	// Try manager first (available after PostAuthenticate).
	if i.manager != nil {
		if providerName := i.manager.GetProviderForIdentity(i.name); providerName != "" {
			return providerName, nil
		}
	}

	// Fall back to cached value or config.
	return i.getRootProviderFromVia()
}

// resolveRegion resolves the AWS region by traversing the identity chain.
// First checks identity chain for region setting, then falls back to provider's region.
// This uses the manager's generic chain resolution methods to support inheritance.
func (i *permissionSetIdentity) resolveRegion() string {
	// If manager is not available, fall back to direct config check.
	if i.manager == nil {
		if region, ok := i.config.Principal["region"].(string); ok && region != "" {
			return region
		}
		return ""
	}

	// First check identity chain for region setting.
	if val, ok := i.manager.ResolvePrincipalSetting(i.name, "region"); ok {
		if region, ok := val.(string); ok && region != "" {
			return region
		}
	}

	// Fall back to provider's region.
	if provider, ok := i.manager.ResolveProviderConfig(i.name); ok {
		return provider.Region
	}

	return ""
}

// getRootProviderFromVia gets the root provider name using available information.
// This is used when manager is not available (e.g., LoadCredentials before PostAuthenticate).
// Only returns the cached value from PostAuthenticate. Does NOT fall back to via.provider
// because via.provider is the immediate parent, not necessarily the root provider in the chain.
func (i *permissionSetIdentity) getRootProviderFromVia() (string, error) {
	// Try cached value set during PostAuthenticate or SetManagerAndProvider.
	if i.rootProviderName != "" {
		return i.rootProviderName, nil
	}

	// Can't determine root provider without authentication chain.
	// The manager.ensureIdentityHasManager() should have set this before calling Environment().
	return "", fmt.Errorf("%w: cannot determine root provider for identity %q before authentication", errUtils.ErrInvalidAuthConfig, i.name)
}

// SetManagerAndProvider sets the manager and root provider name on the identity.
// This is used when loading cached credentials to allow the identity to resolve provider information.
func (i *permissionSetIdentity) SetManagerAndProvider(manager types.AuthManager, rootProviderName string) {
	i.manager = manager
	i.rootProviderName = rootProviderName
}

// AdoptSession installs an approved, process-cached session for credential delivery without
// publishing profile files. Implements the manager's optional sessionAdopter interface.
func (i *permissionSetIdentity) AdoptSession(params *types.PostAuthenticateParams) error {
	if params == nil {
		return errUtils.ErrNilParam
	}
	return i.delivery.adopt(i.config, params)
}

// PostAuthenticate sets up AWS files and populates auth context after authentication.
func (i *permissionSetIdentity) PostAuthenticate(ctx context.Context, params *types.PostAuthenticateParams) error {
	// Guard against nil parameters to avoid panics.
	if params == nil {
		return fmt.Errorf("%w: PostAuthenticate parameters cannot be nil", errUtils.ErrInvalidAuthConfig)
	}
	if params.Credentials == nil {
		return fmt.Errorf("%w: credentials are required", errUtils.ErrInvalidAuthConfig)
	}

	// Store manager reference and root provider name for resolving in file operations.
	i.manager = params.Manager
	i.rootProviderName = params.ProviderName

	return i.delivery.setup(i.config, &awsCloud.SetAuthContextParams{
		AuthContext:  params.AuthContext,
		StackInfo:    params.StackInfo,
		ProviderName: params.ProviderName,
		IdentityName: params.IdentityName,
		Credentials:  params.Credentials,
		BasePath:     filesBasePath(params.Manager, params.IdentityName),
		Manager:      params.Manager,
		Realm:        params.Realm,
	})
}

// getPermissionSetName extracts the permission set name from the identity principal.
func (i *permissionSetIdentity) getPermissionSetName() (string, error) {
	if name, ok := i.config.Principal[principalName].(string); ok && name != "" {
		return name, nil
	}
	return "", fmt.Errorf("%w: permission set name is required in principal", errUtils.ErrInvalidIdentityConfig)
}

// getAccountDetails extracts the account name/ID from the identity principal.
func (i *permissionSetIdentity) getAccountDetails() (string, string, error) {
	accountSpec, ok := i.config.Principal[principalAccount].(map[string]interface{})
	if !ok {
		return "", "", fmt.Errorf("%w: account specification is required in principal", errUtils.ErrInvalidIdentityConfig)
	}
	name, _ := accountSpec[principalAccountName].(string)
	id, _ := accountSpec[principalAccountID].(string)
	if name == "" && id == "" {
		return "", "", fmt.Errorf("%w: account name or account ID is required", errUtils.ErrInvalidIdentityConfig)
	}
	return name, id, nil
}

// resolveAccountID ensures we have an account ID; if only name provided, it looks it up via SSO.
func (i *permissionSetIdentity) resolveAccountID(ctx context.Context, ssoClient *sso.Client, accountName, accountID, accessToken string) (string, error) {
	if accountID != "" || accountName == "" {
		return accountID, nil
	}

	cachePath := i.accountCachePath(ssoClient, accountName)
	if cachedID := loadPermissionSetAccountID(cachePath, accessToken); cachedID != "" {
		return cachedID, nil
	}

	paginator := sso.NewListAccountsPaginator(ssoClient, &sso.ListAccountsInput{AccessToken: awssdk.String(accessToken)})
	for paginator.HasMorePages() {
		accountsResp, err := paginator.NextPage(ctx)
		if err != nil {
			return "", fmt.Errorf("%w: failed to list accounts: %w", errUtils.ErrAwsAuth, err)
		}
		for _, account := range accountsResp.AccountList {
			if awssdk.ToString(account.AccountName) == accountName {
				accountID = awssdk.ToString(account.AccountId)
				savePermissionSetAccountID(cachePath, accessToken, accountID)
				return accountID, nil
			}
		}
	}
	return "", fmt.Errorf("%w: account %q not found", errUtils.ErrAwsAuth, accountName)
}

// newSSOClient creates an AWS SSO client from base credentials.
func (i *permissionSetIdentity) newSSOClient(ctx context.Context, awsBase *types.AWSCredentials) (*sso.Client, error) {
	// Build config options
	configOpts := []func(*config.LoadOptions) error{
		config.WithRegion(awsBase.Region),
		// SSO API operations (ListAccounts, GetRoleCredentials) use access token authentication,
		// not AWS signature authentication. Use anonymous credentials to avoid signing errors.
		config.WithCredentialsProvider(awssdk.AnonymousCredentials{}),
	}

	// Add custom endpoint if configured.
	if resolverOpt := awsCloud.GetBaseEndpointConfigOption(i.config, nil); resolverOpt != nil {
		configOpts = append(configOpts, resolverOpt)
	}

	// Load config with isolated environment to avoid conflicts with external AWS env vars.
	cfg, err := awsCloud.LoadIsolatedAWSConfig(ctx, configOpts...)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to load AWS config: %w", errUtils.ErrInvalidIdentityConfig, err)
	}
	return sso.NewFromConfig(cfg), nil
}

// buildCredsFromRole converts GetRoleCredentialsOutput to AWSCredentials.
func (i *permissionSetIdentity) buildCredsFromRole(resp *sso.GetRoleCredentialsOutput, region string) (*types.AWSCredentials, error) {
	if resp.RoleCredentials == nil {
		return nil, fmt.Errorf("%w: empty role credentials response", errUtils.ErrAuthenticationFailed)
	}
	expiration := ""
	if resp.RoleCredentials.Expiration != 0 {
		// AWS SSO returns expiration as milliseconds since epoch.
		expirationTime := time.Unix(resp.RoleCredentials.Expiration/1000, 0)
		expiration = expirationTime.Format(time.RFC3339)

		// Debug: Log the raw expiration value and converted time.
		log.Debug("SSO credential expiration",
			"identity", i.name,
			"raw_milliseconds", resp.RoleCredentials.Expiration,
			"converted_time", expirationTime,
			"formatted", expiration,
			"time_until_expiry", time.Until(expirationTime))
	}
	return &types.AWSCredentials{
		AccessKeyID:     awssdk.ToString(resp.RoleCredentials.AccessKeyId),
		SecretAccessKey: awssdk.ToString(resp.RoleCredentials.SecretAccessKey),
		SessionToken:    awssdk.ToString(resp.RoleCredentials.SessionToken),
		Region:          region,
		Expiration:      expiration,
	}, nil
}

// CredentialsExist checks if credentials exist for this identity.
func (i *permissionSetIdentity) CredentialsExist() (bool, error) {
	defer perf.Track(nil, "aws.permissionSetIdentity.CredentialsExist")()

	if exists, handled, err := i.delivery.credentialsExist(i.name, i.config); handled {
		return exists, err
	}

	// Get root provider name for file storage.
	// If we can't resolve it (e.g., before authentication), credentials don't exist yet.
	providerName, err := i.resolveRootProviderName()
	if err != nil {
		return false, nil
	}

	// Uses realm for credential isolation between different repositories.
	mgr, err := awsCloud.NewAWSFileManager(filesBasePath(i.manager, i.name), i.realm)
	if err != nil {
		return false, err
	}

	credPath := mgr.GetCredentialsPath(providerName)

	// Load and parse the credentials file to verify the identity section exists.
	cfg, err := awsCloud.LoadINIFile(credPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("load credentials file: %w", err)
	}

	// Check if this identity's section exists in the credentials file.
	sec, err := cfg.GetSection(i.name)
	if err != nil {
		// Section doesn't exist - credentials don't exist for this identity.
		return false, nil
	}

	// Verify the section has actual credential keys (not just an empty section).
	if strings.TrimSpace(sec.Key("aws_access_key_id").String()) == "" {
		return false, nil
	}

	return true, nil
}

// LoadCredentials reads the current session or loads profile credentials from files.
// This is used with noop keyring to enable credential validation in whoami.
func (i *permissionSetIdentity) LoadCredentials(ctx context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "aws.permissionSetIdentity.LoadCredentials")()

	if session, err := i.delivery.cachedSession(i.name, i.config); err != nil {
		return nil, err
	} else if session != nil {
		return session, nil
	}

	// Get environment variables that specify where credentials are stored.
	env, err := i.Environment()
	if err != nil {
		return nil, fmt.Errorf("failed to get environment variables: %w", err)
	}

	// Load credentials from files using AWS SDK.
	creds, err := loadAWSCredentialsFromEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}

	if env["AWS_PROFILE"] == i.name {
		creds.PermissionSetTarget = awsCloud.ReadPermissionSetTargetForSession(
			env["AWS_SHARED_CREDENTIALS_FILE"], env["AWS_CONFIG_FILE"], i.name, creds,
		)
	}
	return creds, nil
}

// Logout removes identity-specific credential storage.
func (i *permissionSetIdentity) Logout(ctx context.Context) error {
	defer perf.Track(nil, "aws.permissionSetIdentity.Logout")()

	// Clear the env-delivery session first so it is gone even if file cleanup fails.
	i.delivery.clear()

	log.Debug("Logout permission-set identity", "identity", i.name, "provider", i.rootProviderName)

	// Use the root provider's spec.files.base_path, where PostAuthenticate wrote the files.
	// Uses realm for credential isolation between different repositories.
	basePath := filesBasePath(i.manager, i.name)

	fileManager, err := awsCloud.NewAWSFileManager(basePath, i.realm)
	if err != nil {
		log.Debug("Failed to create file manager for logout", "identity", i.name, "error", err)
		return fmt.Errorf("failed to create AWS file manager: %w", err)
	}

	// Remove this identity's profile from the provider's config files.
	if err := fileManager.DeleteIdentity(ctx, i.rootProviderName, i.name); err != nil {
		log.Debug("Failed to delete identity files", "identity", i.name, "error", err)
		return fmt.Errorf("failed to delete identity files: %w", err)
	}

	log.Debug("Successfully deleted permission-set identity", "identity", i.name)
	return nil
}
