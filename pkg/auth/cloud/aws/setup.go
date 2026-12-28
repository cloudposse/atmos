package aws

import (
	"errors"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// SetupFiles sets up AWS credentials and config files for the given identity.
// BasePath specifies the base directory for AWS files (from provider's files.base_path).
// Realm provides credential isolation for multi-repository environments.
// If empty, uses the default XDG config path.
func SetupFiles(providerName, identityName string, creds types.ICredentials, basePath, realm string) error {
	awsCreds, ok := creds.(*types.AWSCredentials)
	if !ok {
		return nil // No AWS credentials to setup
	}

	// Create AWS file manager with configured or default path and realm.
	fileManager, err := NewAWSFileManager(basePath, realm)
	if err != nil {
		return errors.Join(errUtils.ErrAuthAwsFileManagerFailed, err)
	}

	// Write credentials file.
	if err := fileManager.WriteCredentials(providerName, identityName, awsCreds); err != nil {
		return fmt.Errorf("%s: failed to write AWS credentials: %w", errUtils.ErrAwsAuth.Error(), err)
	}

	// Write config file with region.
	region := awsCreds.Region
	if region == "" {
		region = "us-east-1" // Default region
	}

	if err := fileManager.WriteConfig(providerName, identityName, region, ""); err != nil {
		return fmt.Errorf("%s: failed to write AWS config: %w", errUtils.ErrAwsAuth.Error(), err)
	}

	return nil
}

// SetAuthContextParams contains parameters for SetAuthContext.
type SetAuthContextParams struct {
	Mode         CredentialDelivery
	AuthContext  *schema.AuthContext
	StackInfo    *schema.ConfigAndStacksInfo
	ProviderName string
	IdentityName string
	Credentials  types.ICredentials
	BasePath     string
	Manager      types.AuthManager
	Realm        string // Realm for credential isolation (optional).
}

// SetAuthContext records identity metadata and the paths available for profile delivery.
func SetAuthContext(params *SetAuthContextParams) error {
	defer perf.Track(nil, "aws.SetAuthContext")()

	if params == nil {
		return fmt.Errorf("%w: SetAuthContext parameters cannot be nil", errUtils.ErrInvalidAuthConfig)
	}

	authContext := params.AuthContext
	if authContext == nil {
		return nil // No auth context to populate.
	}

	awsCreds, ok := params.Credentials.(*types.AWSCredentials)
	if !ok {
		return nil // No AWS credentials to setup.
	}

	var credentialsPath, configPath string
	if params.Mode != DeliveryEnv {
		m, err := NewAWSFileManager(params.BasePath, params.Realm)
		if err != nil {
			return errors.Join(errUtils.ErrAuthAwsFileManagerFailed, err)
		}

		credentialsPath = m.GetCredentialsPath(params.ProviderName)
		configPath = m.GetConfigPath(params.ProviderName)
	}

	// Start with region from credentials.
	region := awsCreds.Region

	// Check for component-level region override from merged auth config.
	// Stack inheritance allows components to override identity configuration.
	if regionOverride := getComponentRegionOverride(params.StackInfo, params.IdentityName); regionOverride != "" {
		region = regionOverride
		log.Debug(
			"Using component-level region override",
			"identity", params.IdentityName,
			"region", region,
		)
	}

	// Populate AWS auth context as the single source of truth.
	authContext.AWS = &schema.AWSAuthContext{
		EnvDelivery:     params.Mode == DeliveryEnv,
		CredentialsFile: credentialsPath,
		ConfigFile:      configPath,
		Profile:         params.IdentityName,
		Region:          region,
		EndpointURL:     endpointURLFromManager(params.Manager, params.IdentityName),
	}

	log.Debug(
		"Set AWS auth context",
		"profile", params.IdentityName,
		"credentials", credentialsPath,
		"config", configPath,
		"region", region,
	)

	return nil
}

func endpointURLFromManager(manager types.AuthManager, identityName string) string {
	if manager == nil {
		return ""
	}

	var identity *schema.Identity
	// Track the key that actually matched (original or lowercase fallback) so the
	// provider fallback below resolves against the same key the identity matched.
	resolvedKey := identityName
	identities := manager.GetIdentities()
	if len(identities) > 0 {
		lower := strings.ToLower(identityName)
		if found, ok := identities[identityName]; ok {
			identity = &found
		} else if found, ok := identities[lower]; ok {
			identity = &found
			resolvedKey = lower
		}
	}

	if url := baseEndpointURL(identity, nil); url != "" {
		return url
	}

	provider, _ := manager.ResolveProviderConfig(resolvedKey)
	return baseEndpointURL(nil, provider)
}

// ComponentRegionOverride returns the region a component's auth section selects for the identity,
// or "" when it selects none. Session adoption uses it to keep the same region as setup.
func ComponentRegionOverride(stackInfo *schema.ConfigAndStacksInfo, identityName string) string {
	return getComponentRegionOverride(stackInfo, identityName)
}

// getComponentRegionOverride extracts region override from component auth config.
func getComponentRegionOverride(stackInfo *schema.ConfigAndStacksInfo, identityName string) string {
	if stackInfo == nil || stackInfo.ComponentAuthSection == nil {
		return ""
	}

	identities, ok := stackInfo.ComponentAuthSection["identities"].(map[string]any)
	if !ok {
		return ""
	}

	identityCfg, ok := identities[identityName].(map[string]any)
	if !ok {
		return ""
	}

	regionOverride, ok := identityCfg["region"].(string)
	if !ok {
		return ""
	}

	return regionOverride
}

// WithDelivery selects the session to hand to a component process.
func WithDelivery(mode CredentialDelivery, session *types.AWSCredentials) func(*DeliveryEnvironment) {
	return func(d *DeliveryEnvironment) {
		d.Mode = mode
		d.Session = session
	}
}

// SetEnvironmentVariables prepares the component environment for spawned processes.
func SetEnvironmentVariables(authContext *schema.AuthContext, stackInfo *schema.ConfigAndStacksInfo, options ...func(*DeliveryEnvironment)) error {
	defer perf.Track(nil, "aws.SetEnvironmentVariables")()

	if authContext == nil || authContext.AWS == nil {
		return nil // No auth context to derive from.
	}

	if stackInfo == nil {
		return nil // No stack info to populate.
	}

	awsAuth := authContext.AWS

	// Convert existing environment section to map for PrepareEnvironment.
	environMap := make(map[string]string)
	for k, v := range stackInfo.ComponentEnvSection {
		if str, ok := v.(string); ok {
			environMap[k] = str
		}
	}

	d := DeliveryEnvironment{Profile: awsAuth.Profile, CredentialsFile: awsAuth.CredentialsFile, ConfigFile: awsAuth.ConfigFile, Region: awsAuth.Region}
	if awsAuth.EnvDelivery {
		d.Mode = DeliveryEnv
	}
	for _, option := range options {
		option(&d)
	}
	environMap, err := PrepareDeliveryEnvironment(environMap, &d)
	if err != nil {
		return err
	}

	// Replace ComponentEnvSection with prepared environment.
	// IMPORTANT: We must completely replace, not merge, to ensure deleted keys stay deleted.
	stackInfo.ComponentEnvSection = make(map[string]any, len(environMap))
	for k, v := range environMap {
		stackInfo.ComponentEnvSection[k] = v
	}

	return nil
}
