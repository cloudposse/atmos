package aws

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	atmosCredentials "github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/interactive"
	"github.com/cloudposse/atmos/pkg/auth/types"
	authUtils "github.com/cloudposse/atmos/pkg/auth/utils"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	defaultUserSessionSeconds = 43200  // 12 hours - max for IAM user without MFA, recommended default
	maxSessionSecondsNoMfa    = 43200  // 12 hours - AWS maximum for IAM user without MFA
	maxSessionSecondsWithMfa  = 129600 // 36 hours - AWS maximum for IAM user with MFA
	minSessionSeconds         = 900    // 15 minutes - AWS minimum
	awsUserProviderName       = "aws-user"
	logKeyIdentity            = "identity"
	logKeyErrorCode           = "error_code"
	defaultRegion             = "us-east-1"
)

// userIdentity implements AWS user identity (passthrough).
type userIdentity struct {
	delivery identityDelivery
	name     string
	config   *schema.Identity
	realm    string // Credential isolation realm set by auth manager.
	// credStore is the config-aware credential store injected by the auth
	// manager via SetCredentialStore. When nil (e.g. identity constructed
	// directly in tests), credentialStore() falls back to the default store.
	credStore types.CredentialStore
	// legacyPrompter asks whether an ambiguous legacy keyring entry belongs to this identity.
	// When nil, the production huh prompter is used.
	legacyPrompter legacyKeyringPrompter
}

// NewUserIdentity creates a new AWS user identity.
func NewUserIdentity(name string, config *schema.Identity) (types.Identity, error) {
	if config == nil {
		return nil, fmt.Errorf("%w: identity %q has nil config", errUtils.ErrInvalidAuthConfig, name)
	}
	if config.Kind != "aws/user" {
		return nil, fmt.Errorf("%w: invalid identity kind for user: %s", errUtils.ErrInvalidIdentityKind, config.Kind)
	}

	return &userIdentity{
		name:   name,
		config: config,
	}, nil
}

// Kind returns the identity kind.
func (i *userIdentity) Kind() string {
	return "aws/user"
}

// SetRealm sets the credential isolation realm for this identity.
func (i *userIdentity) SetRealm(realm string) {
	i.realm = realm
}

// SetCredentialStore injects the auth manager's config-aware credential store.
// Implements the manager's optional credentialStoreReceiver interface so that
// keyring I/O performed by this identity honors auth.keyring.type (issue #2544).
func (i *userIdentity) SetCredentialStore(store types.CredentialStore) {
	i.credStore = store
}

// credentialStore returns the injected config-aware store, falling back to the
// default store when none was injected (e.g. identity constructed directly in
// tests).
func (i *userIdentity) credentialStore() types.CredentialStore {
	if i.credStore != nil {
		return i.credStore
	}
	// No config available in this construction path; nil selects the default
	// keyring backend (same behavior as the deprecated no-arg constructor).
	return atmosCredentials.NewCredentialStoreWithConfig(nil)
}

// GetProviderName returns the provider name for this identity.
// AWS user identities always return "aws-user" as they are standalone.
func (i *userIdentity) GetProviderName() (string, error) {
	return awsUserProviderName, nil
}

// sessionStillValid reports whether loaded session credentials can be reused. By default any
// unexpired session qualifies; when the context carries a minimum remaining validity, the session
// must outlast it.
func sessionStillValid(ctx context.Context, creds types.ICredentials) bool {
	return !types.ExpiresWithin(creds, types.MinCredentialValidityOr(ctx, 0))
}

// Authenticate performs authentication by checking for existing valid session credentials
// or generating new session tokens if needed.
func (i *userIdentity) Authenticate(ctx context.Context, _ types.ICredentials) (types.ICredentials, error) {
	defer perf.Track(nil, "aws.userIdentity.Authenticate")()

	// --webflow is an invocation-scoped escape hatch for users that have IAM
	// credentials configured but want to sign in through the browser instead.
	// Do this before reading the session file, YAML, or keyring so none of those
	// long-lived credentials are consulted or modified.
	if types.ForceAWSWebflow(ctx) {
		creds, err := i.authenticateViaBrowserWebflow(ctx)
		if err != nil {
			return nil, err
		}
		return creds, nil
	}

	// First, try to load existing session credentials from AWS files.
	// This prevents unnecessary GetSessionToken API calls when valid credentials already exist.
	existingCreds, err := i.LoadCredentials(ctx)
	if err == nil && existingCreds != nil {
		// Check if the loaded credentials are still valid. By default any unexpired session is
		// reused; a caller that needs a minimum remaining lifetime (for example
		// `atmos aws credential-process --min-validity`) makes shorter-lived sessions refresh.
		if sessionStillValid(ctx, existingCreds) {
			log.Debug("Using existing valid session credentials from AWS files", logKeyIdentity, i.name)
			return existingCreds, nil
		}
		log.Debug("Existing session credentials are expired or expire too soon, generating new ones", logKeyIdentity, i.name)
	} else {
		log.Debug("No existing session credentials found, generating new ones", logKeyIdentity, i.name, "error", err)
	}

	// No valid existing credentials - resolve base credentials and generate new session tokens.
	longLivedCreds, err := i.resolveLongLivedCredentials(ctx)
	if err != nil {
		// Only try browser webflow when credentials are genuinely absent.
		// Skip webflow for:
		//   - ErrInvalidAuthConfig: partial access_key_id/secret_access_key in YAML; surfacing
		//     this immediately avoids silently authenticating as a different principal.
		//   - ErrAwsUserKeyringReadFailed: the user configured credentials but the keyring
		//     is unreadable (locked keychain, permission denial, corrupted entry). Falling
		//     through to webflow would mask the real problem and ignore configured creds.
		if i.shouldFallBackToWebflow(err) {
			log.Debug("Starting browser-based authentication", logKeyIdentity, i.name, "reason", err.Error())
			webflowCreds, webflowErr := i.authenticateViaWebflow(ctx)
			if webflowErr == nil {
				return webflowCreds, nil
			}
			log.Debug("Browser webflow failed", logKeyIdentity, i.name, "error", webflowErr)
			// Keep the hints about an older keyring entry that may hold this identity's keys.
			if errors.Is(err, errUtils.ErrAwsUserLegacyKeyringEntryNotAdopted) {
				return nil, errUtils.JoinPreservingHints(webflowErr, err)
			}
			return nil, webflowErr
		}
		return nil, err
	}

	// Resolve region (from config or default) and ensure it is set.
	region := i.resolveRegion()
	log.Debug("AWS User region extracted.", logKeyIdentity, i.name, "region", region)
	if longLivedCreds.Region == "" {
		longLivedCreds.Region = region
	}

	// Generate a session token (handles MFA when configured).
	return i.generateSessionToken(ctx, longLivedCreds, region)
}

// authenticateViaBrowserWebflow performs a fresh browser OAuth2/PKCE flow.
// It deliberately skips refresh-token reuse, which is required when the caller
// explicitly requests --webflow.
func (i *userIdentity) authenticateViaBrowserWebflow(ctx context.Context) (*types.AWSCredentials, error) {
	if !i.isWebflowEnabled() {
		return nil, errUtils.ErrWebflowDisabled
	}

	log.Debug("Starting forced browser-based authentication", logKeyIdentity, i.name)
	region := i.resolveRegion()
	webflowCreds, err := i.browserWebflow(ctx, region)
	if err != nil {
		return nil, err
	}
	return i.persistWebflowCredentials(webflowCreds, region)
}

// authenticateViaWebflow obtains credentials from the normal webflow path,
// which may reuse a refresh token before opening the browser.
func (i *userIdentity) authenticateViaWebflow(ctx context.Context) (*types.AWSCredentials, error) {
	webflowCreds, err := i.resolveCredentialsViaWebflow(ctx)
	if err != nil {
		return nil, err
	}
	return i.persistWebflowCredentials(webflowCreds, i.resolveRegion())
}

// persistWebflowCredentials stores temporary credentials in the AWS session-file
// cache. It intentionally does not interact with the configured credential store.
func (i *userIdentity) persistWebflowCredentials(creds *types.AWSCredentials, region string) (*types.AWSCredentials, error) {
	if creds.Region == "" {
		creds.Region = region
	}
	if err := i.writeAWSFiles(creds, region); err != nil {
		return nil, fmt.Errorf("%w: failed to write AWS files: %w", errUtils.ErrAwsAuth, err)
	}
	return creds, nil
}

// shouldFallBackToWebflow reports whether a credential-resolution error is
// recoverable via browser-based authentication. Webflow is appropriate only
// when the user has NOT supplied credentials anywhere; it must never bypass
// configured credentials that simply could not be read.
func (i *userIdentity) shouldFallBackToWebflow(err error) bool {
	if !i.isWebflowEnabled() {
		return false
	}
	// Partial / invalid YAML config — surface the real error.
	if errors.Is(err, errUtils.ErrInvalidAuthConfig) {
		return false
	}
	// Keyring read failed — user likely has credentials but we can't read them.
	if errors.Is(err, errUtils.ErrAwsUserKeyringReadFailed) {
		return false
	}
	// The user cancelled a prompt (for example the legacy keyring adoption confirmation); do not
	// start a second, browser-based authentication flow after they backed out.
	if errors.Is(err, errUtils.ErrUserAborted) {
		return false
	}
	return true
}

// resolveLongLivedCredentials returns long-lived credentials with deep merge precedence.
// Precedence order (per field): YAML config > Keyring store.
// This allows users to store credentials in keyring but override specific fields (e.g., MFA ARN) in YAML.
// The context is used to check if interactive prompts are allowed.
func (i *userIdentity) resolveLongLivedCredentials(ctx context.Context) (*types.AWSCredentials, error) {
	// Get YAML config values (may be empty or !env that resolved to empty).
	yamlAccessKeyID, _ := i.config.Credentials["access_key_id"].(string)
	yamlSecretAccessKey, _ := i.config.Credentials["secret_access_key"].(string)
	yamlMfaArn, _ := i.config.Credentials["mfa_arn"].(string)

	// If YAML has complete credentials (access key + secret), use YAML entirely.
	if yamlAccessKeyID != "" && yamlSecretAccessKey != "" {
		log.Debug("Using credentials from YAML config", logKeyIdentity, i.name, "hasAccessKey", true, "hasMFA", yamlMfaArn != "")
		return &types.AWSCredentials{
			AccessKeyID:     yamlAccessKeyID,
			SecretAccessKey: yamlSecretAccessKey,
			MfaArn:          yamlMfaArn,
		}, nil
	}

	// If YAML has partial credentials, that's an error.
	if yamlAccessKeyID != "" || yamlSecretAccessKey != "" {
		return nil, fmt.Errorf("%w: access_key_id and secret_access_key must both be provided or both be empty for identity %q", errUtils.ErrInvalidAuthConfig, i.name)
	}

	// YAML has no credentials, fall back to keyring.
	return i.resolveCredentialsFromKeyring(ctx, yamlMfaArn)
}

// resolveCredentialsFromKeyring resolves credentials from keyring with prompting fallback.
// It validates that keyring contains long-lived credentials (not session tokens).
// When browser webflow is enabled, credential prompts are skipped so the caller
// can fall through to browser-based authentication instead.
func (i *userIdentity) resolveCredentialsFromKeyring(ctx context.Context, yamlMfaArn string) (*types.AWSCredentials, error) {
	credStore := i.credentialStore()
	keystoreCreds, keystoreErr := i.credentialsFrom(credStore)
	allowPrompts := types.AllowPrompts(ctx) && !i.isWebflowEnabled()

	// Keys stored by an older version under an ambiguous keyring key are never read
	// silently; ask the user whether they belong to this identity (see user_legacy_keyring.go).
	if errors.Is(keystoreErr, errUtils.ErrAwsUserNotConfigured) {
		adopted, adoptErr := i.adoptAmbiguousLegacyKeyringEntry(ctx, credStore)
		if adoptErr != nil {
			return nil, adoptErr
		}
		if adopted != nil {
			// Continue through the validation below: the read-back may return newer session
			// credentials that another process stored while the confirmation was open.
			keystoreCreds, keystoreErr = adopted, nil
		}
	}

	if keystoreErr != nil {
		// A real keyring read failure (corrupted entry, deserialization error,
		// permission denial) must propagate as-is so Authenticate skips the
		// webflow fallback — otherwise webflow would silently bypass the
		// credentials the user has already configured.
		if errors.Is(keystoreErr, errUtils.ErrAwsUserKeyringReadFailed) {
			return nil, keystoreErr
		}
		// "Not found" - prompt for new ones if allowed, else return
		// ErrAwsUserNotConfigured so Authenticate may try webflow.
		return i.promptOrError(allowPrompts, yamlMfaArn, "No credentials found",
			fmt.Sprintf("AWS User credentials not found for identity %q", i.name),
			fmt.Sprintf("atmos auth user configure --identity=%s", i.name))
	}

	// Validate keyring has long-lived credentials (not session tokens).
	if keystoreCreds.SessionToken != "" {
		log.Warn("Keyring contains session credentials instead of long-lived credentials",
			logKeyIdentity, i.name, "hint", "Re-configuring will fix this.")
		return i.promptOrError(allowPrompts, yamlMfaArn, "Replacing session credentials",
			fmt.Sprintf("keyring contains session credentials (not long-lived) for identity %q", i.name),
			fmt.Sprintf("atmos auth user configure --identity=%s", i.name))
	}

	return i.mergeCredentialsWithYAML(keystoreCreds, yamlMfaArn), nil
}

// promptOrError prompts for credentials if allowed, otherwise returns an error with guidance.
func (i *userIdentity) promptOrError(allowPrompts bool, yamlMfaArn, logReason, errContext, configureCmd string) (*types.AWSCredentials, error) {
	if PromptCredentialsFunc != nil && allowPrompts {
		log.Debug(logReason+", prompting for new credentials", logKeyIdentity, i.name)
		newCreds, promptErr := PromptCredentialsFunc(i.name, yamlMfaArn)
		if errors.Is(promptErr, errUtils.ErrAuthPromptUnavailable) {
			return nil, i.promptUnavailableError(errUtils.ErrAwsUserNotConfigured, errContext)
		}
		if promptErr != nil {
			return nil, fmt.Errorf("%w: %s and prompting failed: %w", errUtils.ErrAwsUserNotConfigured, errContext, promptErr)
		}
		return newCreds, nil
	}
	return nil, fmt.Errorf("%w: %s. Please configure credentials by running: %s", errUtils.ErrAwsUserNotConfigured, errContext, configureCmd)
}

// mergeCredentialsWithYAML creates credentials from keyring with YAML overrides.
func (i *userIdentity) mergeCredentialsWithYAML(keystoreCreds *types.AWSCredentials, yamlMfaArn string) *types.AWSCredentials {
	result := &types.AWSCredentials{
		AccessKeyID:     keystoreCreds.AccessKeyID,
		SecretAccessKey: keystoreCreds.SecretAccessKey,
		MfaArn:          keystoreCreds.MfaArn,
		SessionDuration: keystoreCreds.SessionDuration,
	}
	if yamlMfaArn != "" {
		log.Debug("Overriding MFA ARN from YAML config", logKeyIdentity, i.name, "yaml_mfa_arn", yamlMfaArn, "keyring_mfa_arn", keystoreCreds.MfaArn)
		result.MfaArn = yamlMfaArn
	}
	log.Debug("Using credentials from keyring", logKeyIdentity, i.name, "mfa_source", map[bool]string{true: "yaml", false: "keyring"}[yamlMfaArn != ""])
	return result
}

// credentialsFromConfig builds AWS credentials from identity config if present.
// Returns (nil, nil) when not configured.
func (i *userIdentity) credentialsFromConfig() (*types.AWSCredentials, error) {
	accessKeyID, hasAccessKey := i.config.Credentials["access_key_id"].(string)
	if !hasAccessKey || accessKeyID == "" {
		return nil, nil
	}

	secretAccessKey, _ := i.config.Credentials["secret_access_key"].(string)
	if secretAccessKey == "" {
		return nil, fmt.Errorf("%w: access_key_id is set but secret_access_key is missing for identity %q", errUtils.ErrInvalidAuthConfig, i.name)
	}

	mfaArn, _ := i.config.Credentials["mfa_arn"].(string)
	log.Debug("Using credentials from atmos.yaml configuration", logKeyIdentity, i.name, "hasAccessKey", accessKeyID != "", "hasMFA", mfaArn != "")

	return &types.AWSCredentials{
		AccessKeyID:     accessKeyID,
		SecretAccessKey: secretAccessKey,
		MfaArn:          mfaArn,
	}, nil
}

// credentialsFromStore retrieves AWS credentials from the keyring store.
// Distinguishes "credentials not configured" (ErrAwsUserNotConfigured) from
// "keyring read failed" (ErrAwsUserKeyringReadFailed) so callers can decide
// whether webflow is an appropriate fallback. A read failure means the user
// likely DID configure credentials but the keyring is unreadable — falling
// through to webflow would mask the real problem.
func (i *userIdentity) credentialsFromStore() (*types.AWSCredentials, error) {
	return i.credentialsFrom(i.credentialStore())
}

// credentialsFrom is credentialsFromStore for an already resolved credential store.
func (i *userIdentity) credentialsFrom(credStore types.CredentialStore) (*types.AWSCredentials, error) {
	// Use realm for credential isolation between different repositories.
	retrieved, err := credStore.Retrieve(i.name, i.realm)
	if err != nil {
		// Only "not found" maps to "not configured" — every other keyring error
		// (locked keychain, permission denial, deserialization failure, etc.) is
		// a real read failure and must not trigger webflow fallback.
		if errors.Is(err, atmosCredentials.ErrCredentialsNotFound) {
			return nil, fmt.Errorf("%w: AWS User credentials not found in keyring for identity %q: %w", errUtils.ErrAwsUserNotConfigured, i.name, err)
		}
		return nil, fmt.Errorf("%w: identity %q: %w", errUtils.ErrAwsUserKeyringReadFailed, i.name, err)
	}

	longLivedCreds, ok := retrieved.(*types.AWSCredentials)
	if !ok {
		// Stored value exists but is the wrong type — keyring is corrupted, not "missing".
		return nil, fmt.Errorf("%w: identity %q: stored credentials are not AWS credentials", errUtils.ErrAwsUserKeyringReadFailed, i.name)
	}
	if longLivedCreds.AccessKeyID == "" || longLivedCreds.SecretAccessKey == "" {
		// Entry exists but is incomplete — also a read failure, not "not configured".
		return nil, fmt.Errorf("%w: identity %q: stored credentials are incomplete (missing access key or secret)", errUtils.ErrAwsUserKeyringReadFailed, i.name)
	}

	log.Debug("Using credentials from keyring", logKeyIdentity, i.name)
	return longLivedCreds, nil
}

// resolveRegion returns the configured region or the default one.
func (i *userIdentity) resolveRegion() string {
	if r, ok := i.config.Credentials["region"].(string); ok && r != "" {
		return r
	}
	return defaultRegion
}

// writeAWSFiles writes credentials to AWS config files using "aws-user" as mock provider.
func (i *userIdentity) writeAWSFiles(creds *types.AWSCredentials, region string) error {
	mode, err := deliveryMode(i.name, i.config)
	if err != nil || mode == awsCloud.DeliveryEnv {
		return err
	}
	// User identity writes files with realm for credential isolation.
	awsFileManager, err := awsCloud.NewAWSFileManager("", i.realm)
	if err != nil {
		return errors.Join(errUtils.ErrAuthAwsFileManagerFailed, err)
	}

	// Write credentials to XDG config directory (e.g., ~/.config/atmos/aws/aws-user/credentials on Linux).
	if err := awsFileManager.WriteCredentials(awsUserProviderName, i.name, creds); err != nil {
		return fmt.Errorf("%w: failed to write AWS credentials: %w", errUtils.ErrAwsAuth, err)
	}

	// Write config to XDG config directory (e.g., ~/.config/atmos/aws/aws-user/config on Linux).
	if err := awsFileManager.WriteConfig(awsUserProviderName, i.name, region, ""); err != nil {
		return fmt.Errorf("%w: failed to write AWS config: %w", errUtils.ErrAwsAuth, err)
	}

	return nil
}

// generateSessionToken generates session tokens for AWS User identities (with or without MFA).
func (i *userIdentity) generateSessionToken(ctx context.Context, longLivedCreds *types.AWSCredentials, region string) (types.ICredentials, error) {
	return i.generateSessionTokenWithRetry(ctx, longLivedCreds, region, false)
}

// generateSessionTokenWithRetry is the internal implementation that supports retrying with new credentials.
func (i *userIdentity) generateSessionTokenWithRetry(ctx context.Context, longLivedCreds *types.AWSCredentials, region string, isRetry bool) (types.ICredentials, error) {
	// Call STS to get session token.
	result, err := i.callGetSessionToken(ctx, longLivedCreds, region)
	if err != nil {
		return i.handleSTSErrorWithRetry(ctx, err, longLivedCreds, region, isRetry)
	}

	// Convert STS result to session credentials and write to AWS files.
	return i.processSTSResult(result, region)
}

// callGetSessionToken makes the STS GetSessionToken API call.
func (i *userIdentity) callGetSessionToken(ctx context.Context, longLivedCreds *types.AWSCredentials, region string) (*sts.GetSessionTokenOutput, error) {
	// Build config options.
	configOpts := []func(*config.LoadOptions) error{
		config.WithRegion(region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			longLivedCreds.AccessKeyID, longLivedCreds.SecretAccessKey, "",
		)),
	}
	if resolverOpt := awsCloud.GetBaseEndpointConfigOption(i.config, nil); resolverOpt != nil {
		configOpts = append(configOpts, resolverOpt)
	}

	cfg, err := awsCloud.LoadIsolatedAWSConfig(ctx, configOpts...)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to load AWS config: %w", errUtils.ErrAwsAuth, err)
	}

	input, err := i.buildGetSessionTokenInput(longLivedCreds)
	if err != nil {
		return nil, err
	}

	return sts.NewFromConfig(cfg).GetSessionToken(ctx, input)
}

// handleSTSErrorWithRetry handles STS errors and optionally retries with new credentials.
func (i *userIdentity) handleSTSErrorWithRetry(ctx context.Context, err error, longLivedCreds *types.AWSCredentials, region string, isRetry bool) (types.ICredentials, error) {
	newCreds, stsErr := i.handleSTSError(ctx, err, longLivedCreds, isRetry)
	if stsErr != nil {
		return nil, stsErr
	}
	if newCreds != nil {
		log.Debug("Retrying STS call with new credentials", logKeyIdentity, i.name)
		if newCreds.Region == "" {
			newCreds.Region = region
		}
		return i.generateSessionTokenWithRetry(ctx, newCreds, region, true)
	}
	return nil, fmt.Errorf("%w: unexpected state in credential retry", errUtils.ErrAuthenticationFailed)
}

// processSTSResult converts STS result to credentials and writes to AWS files.
func (i *userIdentity) processSTSResult(result *sts.GetSessionTokenOutput, region string) (*types.AWSCredentials, error) {
	if result == nil || result.Credentials == nil {
		return nil, fmt.Errorf("%w: STS returned empty credentials", errUtils.ErrAuthenticationFailed)
	}

	expiration := ""
	if result.Credentials.Expiration != nil {
		expiration = result.Credentials.Expiration.Format(time.RFC3339)
	}

	sessionCreds := &types.AWSCredentials{
		AccessKeyID:     aws.ToString(result.Credentials.AccessKeyId),
		SecretAccessKey: aws.ToString(result.Credentials.SecretAccessKey),
		SessionToken:    aws.ToString(result.Credentials.SessionToken),
		Region:          region,
		Expiration:      expiration,
	}

	if err := i.writeAWSFiles(sessionCreds, region); err != nil {
		return nil, fmt.Errorf("%w: failed to write AWS files: %w", errUtils.ErrAwsAuth, err)
	}

	return sessionCreds, nil
}

// handleSTSError processes errors from STS API calls and returns appropriate user-friendly errors.
// It detects specific AWS error codes like InvalidClientTokenId and provides actionable guidance.
// The ctx parameter is used to check if interactive prompts are allowed.
// The longLivedCreds parameter allows MFA token re-prompting when the error is MFA-related.
// The isRetry parameter indicates if this is a retry attempt after credential prompting.
// Returns: (new credentials if prompting succeeded, error if prompting failed/disabled or on retry).
func (i *userIdentity) handleSTSError(ctx context.Context, err error, longLivedCreds *types.AWSCredentials, isRetry bool) (*types.AWSCredentials, error) {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return nil, errUtils.EnsureAuthenticationFailed(err)
	}

	switch apiErr.ErrorCode() {
	case "InvalidClientTokenId":
		return i.handleInvalidClientTokenId(ctx, apiErr, isRetry)
	case "ExpiredTokenException":
		return i.handleExpiredToken(apiErr)
	case "AccessDenied":
		return i.handleAccessDenied(ctx, apiErr, longLivedCreds, isRetry)
	default:
		return nil, errUtils.EnsureAuthenticationFailed(err)
	}
}

// handleInvalidClientTokenId handles the case where AWS access keys have been rotated or revoked.
// It clears stale credentials and optionally prompts for new ones (only on first attempt).
// The ctx parameter is used to check if interactive prompts are allowed.
// The isRetry parameter prevents duplicate prompting when the newly-entered credentials also fail.
func (i *userIdentity) handleInvalidClientTokenId(ctx context.Context, apiErr smithy.APIError, isRetry bool) (*types.AWSCredentials, error) {
	log.Error("AWS credentials are invalid or have been revoked",
		logKeyIdentity, i.name, logKeyErrorCode, apiErr.ErrorCode(), "suggestion", "reconfigure credentials")

	i.clearStaleCredentials()

	// Only prompt for credentials on the first attempt, not on retry, and only if prompts are allowed.
	// If this is a retry, the user already provided credentials that also failed.
	allowPrompts := types.AllowPrompts(ctx)
	if PromptCredentialsFunc != nil && !isRetry && allowPrompts {
		return i.promptForNewCredentials(apiErr.ErrorCode())
	}

	// Build appropriate error message based on whether this is a retry.
	builder := errUtils.Build(errUtils.ErrCredentialsInvalid).
		WithContext("identity", i.name).
		WithContext(logKeyErrorCode, apiErr.ErrorCode())

	if isRetry {
		builder = builder.
			WithExplanation("The newly-entered AWS credentials are also invalid").
			WithHint("Please verify your access key ID and secret access key are correct").
			WithHintf("Run: atmos auth user configure --identity=%s", i.name)
	} else {
		builder = builder.
			WithExplanation("Your AWS access keys have been rotated or revoked on the AWS side").
			WithExplanation("Stale credentials have been automatically cleared from keychain").
			WithHintf("Run: atmos auth user configure --identity=%s", i.name)
	}

	return nil, builder.Err()
}

// clearStaleCredentials removes stale credentials from the keyring.
func (i *userIdentity) clearStaleCredentials() {
	// Use realm for credential isolation between different repositories.
	credStore := i.credentialStore()
	if delErr := credStore.Delete(i.name, i.realm); delErr != nil {
		log.Debug("Failed to clear stale credentials from keyring", logKeyIdentity, i.name, "error", delErr)
	} else {
		log.Debug("Cleared stale credentials from keyring", logKeyIdentity, i.name)
	}
}

// promptForNewCredentials prompts the user for new credentials and returns them.
func (i *userIdentity) promptForNewCredentials(errorCode string) (*types.AWSCredentials, error) {
	yamlMfaArn, _ := i.config.Credentials["mfa_arn"].(string)
	newCreds, promptErr := PromptCredentialsFunc(i.name, yamlMfaArn)
	if promptErr != nil {
		log.Debug("Credential prompting failed", logKeyIdentity, i.name, "error", promptErr)
		return nil, errUtils.Build(errUtils.ErrCredentialsInvalid).
			WithExplanation("Your AWS access keys have been rotated or revoked on the AWS side").
			WithExplanation("Credential prompting was cancelled or failed").
			WithHintf("Run: atmos auth user configure --identity=%s", i.name).
			WithContext("identity", i.name).
			WithContext(logKeyErrorCode, errorCode).
			Err()
	}
	log.Debug("New credentials provided via prompt", logKeyIdentity, i.name)
	return newCreds, nil
}

// handleExpiredToken handles the case where the session token has expired.
func (i *userIdentity) handleExpiredToken(apiErr smithy.APIError) (*types.AWSCredentials, error) {
	log.Error("AWS session token expired", logKeyIdentity, i.name, logKeyErrorCode, apiErr.ErrorCode())
	return nil, errUtils.Build(errUtils.ErrAuthenticationFailed).
		WithExplanation("AWS session token has expired").
		WithHintf("Run: atmos auth login --identity %s", i.name).
		WithContext("identity", i.name).
		WithContext(logKeyErrorCode, apiErr.ErrorCode()).
		Err()
}

// handleAccessDenied handles the case where the user doesn't have permission to call GetSessionToken.
// It also detects MFA-related failures and re-prompts for the MFA token.
// The ctx parameter is used to check if interactive prompts are allowed.
func (i *userIdentity) handleAccessDenied(ctx context.Context, apiErr smithy.APIError, longLivedCreds *types.AWSCredentials, isRetry bool) (*types.AWSCredentials, error) {
	errorMsg := apiErr.ErrorMessage()

	// Check if this is an MFA-related failure (invalid/expired token).
	// AWS returns AccessDenied with specific messages for MFA failures.
	if isMfaRelatedError(errorMsg) {
		// Don't re-prompt for MFA if this is already a retry (prevents infinite loop).
		if isRetry {
			log.Error("MFA token invalid on retry attempt", logKeyIdentity, i.name, logKeyErrorCode, apiErr.ErrorCode())
			return nil, errUtils.Build(errUtils.ErrAuthenticationFailed).
				WithExplanation("The MFA token you entered is invalid or has expired").
				WithHint("MFA tokens are time-based and typically valid for 30 seconds").
				WithHintf("Wait for a new token and run: atmos auth login --identity %s", i.name).
				WithContext("identity", i.name).
				WithContext(logKeyErrorCode, apiErr.ErrorCode()).
				Err()
		}

		// MFA is configured and we have long-lived credentials - just re-prompt for MFA token.
		// Only prompt if prompts are allowed in this context.
		allowPrompts := types.AllowPrompts(ctx)
		if longLivedCreds != nil && longLivedCreds.MfaArn != "" && promptMfaTokenFunc != nil && allowPrompts {
			log.Warn("MFA token was invalid, prompting for new token", logKeyIdentity, i.name)
			// Return the same long-lived credentials - the retry will prompt for a new MFA token.
			return longLivedCreds, nil
		}
	}

	// Generic AccessDenied - likely a permission issue.
	log.Error("Access denied when calling GetSessionToken", logKeyIdentity, i.name, logKeyErrorCode, apiErr.ErrorCode())
	return nil, errUtils.Build(errUtils.ErrAuthenticationFailed).
		WithExplanation("Your IAM user does not have permission to call sts:GetSessionToken").
		WithHint("Ensure your IAM user has the sts:GetSessionToken permission").
		WithContext("identity", i.name).
		WithContext(logKeyErrorCode, apiErr.ErrorCode()).
		Err()
}

// isMfaRelatedError checks if an AccessDenied error message indicates an MFA token issue.
func isMfaRelatedError(errorMsg string) bool {
	mfaPatterns := []string{
		"MultiFactorAuthentication failed",
		"invalid MFA",
		"MFA token",
		"one time pass code",
	}
	lowerMsg := strings.ToLower(errorMsg)
	for _, pattern := range mfaPatterns {
		if strings.Contains(lowerMsg, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

// promptUnavailableError builds the error returned when a credential or MFA prompt is
// needed but cannot be shown. The prompt reads stdin and draws on stderr, so a captured
// stderr (e.g. the AWS CLI running a credential_process helper) would make it invisible
// and hang the process. The cause is a single sentinel so hints survive wrapping.
func (i *userIdentity) promptUnavailableError(sentinel error, what string) error {
	return errUtils.Build(sentinel).
		WithExplanationf("%s, and this session cannot show an interactive prompt (it requires stdin and stderr to be terminals outside CI)", what).
		WithHintf("Run `atmos auth login --identity=%s` in a terminal to authenticate interactively", i.name).
		WithHintf("Run `atmos auth user configure --identity=%s` in a terminal to store credentials", i.name).
		WithContext("identity", i.name).
		Err()
}

// PromptMfaTokenFunc is a helper indirection to allow tests to stub MFA prompting.
// In production, it displays a form to collect the token. The form is drawn on stderr
// and reads stdin, so it fails fast with ErrAuthPromptUnavailable when either is not a
// terminal instead of hanging on an invisible prompt.
var promptMfaTokenFunc = func(longLivedCreds *types.AWSCredentials) (string, error) {
	if !interactive.Available() {
		return "", errUtils.ErrAuthPromptUnavailable
	}
	var mfaToken string
	form := newMfaForm(longLivedCreds, &mfaToken)
	if err := form.Run(); err != nil {
		return "", fmt.Errorf("%w: failed to get MFA token: %w", errUtils.ErrAuthenticationFailed, err)
	}
	return mfaToken, nil
}

// getSessionDuration returns the configured session duration in seconds.
// It validates the duration against AWS limits based on whether MFA is used.
// Checks identity session config first, then keyring credentials.
// Supports multiple duration formats: integers (seconds), Go duration ("1h30m"), and days ("2d").
func (i *userIdentity) getSessionDuration(hasMfa bool, credentialsDuration string) int32 {
	// Default duration.
	duration := int32(defaultUserSessionSeconds)
	var durationSource string

	// Priority 1: Check identity session config (YAML).
	if i.config.Session != nil && i.config.Session.Duration != "" {
		parsedSeconds, err := authUtils.ParseDurationFlexible(i.config.Session.Duration)
		if err != nil {
			log.Warn("Invalid session duration format in YAML config, using default",
				logKeyIdentity, i.name,
				"configured", i.config.Session.Duration,
				"default", fmt.Sprintf("%ds", defaultUserSessionSeconds),
				"error", err)
		} else if parsedSeconds <= 0 || parsedSeconds > math.MaxInt32 {
			log.Warn("Session duration out of valid range in YAML config, using default",
				logKeyIdentity, i.name,
				"configured", parsedSeconds,
				"default", fmt.Sprintf("%ds", defaultUserSessionSeconds))
		} else {
			duration = int32(parsedSeconds)
			durationSource = "YAML config"
		}
	} else if credentialsDuration != "" {
		// Priority 2: Check keyring credentials.
		parsedSeconds, err := authUtils.ParseDurationFlexible(credentialsDuration)
		if err != nil {
			log.Warn("Invalid session duration format in keyring, using default",
				logKeyIdentity, i.name,
				"configured", credentialsDuration,
				"default", fmt.Sprintf("%ds", defaultUserSessionSeconds),
				"error", err)
		} else if parsedSeconds <= 0 || parsedSeconds > math.MaxInt32 {
			log.Warn("Session duration out of valid range in keyring, using default",
				logKeyIdentity, i.name,
				"configured", parsedSeconds,
				"default", fmt.Sprintf("%ds", defaultUserSessionSeconds))
		} else {
			duration = int32(parsedSeconds)
			durationSource = "keyring"
		}
	} else {
		durationSource = "default"
	}

	// Validate and clamp duration to AWS limits.
	maxDuration := int32(maxSessionSecondsNoMfa)
	if hasMfa {
		maxDuration = int32(maxSessionSecondsWithMfa)
	}

	if duration < int32(minSessionSeconds) {
		log.Warn("Session duration below AWS minimum, clamping to minimum",
			logKeyIdentity, i.name,
			"requested", duration,
			"minimum", minSessionSeconds,
			"source", durationSource)
		duration = int32(minSessionSeconds)
	} else if duration > maxDuration {
		mfaStatus := "without MFA"
		if hasMfa {
			mfaStatus = "with MFA"
		}
		log.Warn("Session duration exceeds AWS maximum, clamping to maximum",
			logKeyIdentity, i.name,
			"requested", duration,
			"maximum", maxDuration,
			"mfa", mfaStatus,
			"source", durationSource)
		duration = maxDuration
	}

	return duration
}

func (i *userIdentity) buildGetSessionTokenInput(longLivedCreds *types.AWSCredentials) (*sts.GetSessionTokenInput, error) {
	// Get configured session duration or use default.
	// Pass the session duration from credentials (if stored in keyring).
	durationSeconds := i.getSessionDuration(longLivedCreds.MfaArn != "", longLivedCreds.SessionDuration)

	if longLivedCreds.MfaArn != "" {
		token, err := promptMfaTokenFunc(longLivedCreds)
		if errors.Is(err, errUtils.ErrAuthPromptUnavailable) {
			return nil, i.promptUnavailableError(errUtils.ErrAuthPromptUnavailable,
				fmt.Sprintf("Identity %q requires an MFA token", i.name))
		}
		if err != nil {
			return nil, err
		}
		return &sts.GetSessionTokenInput{
			SerialNumber:    aws.String(longLivedCreds.MfaArn),
			TokenCode:       aws.String(token),
			DurationSeconds: aws.Int32(durationSeconds),
		}, nil
	}
	return &sts.GetSessionTokenInput{
		DurationSeconds: aws.Int32(durationSeconds),
	}, nil
}

func newMfaForm(longLivedCreds *types.AWSCredentials, mfaToken *string) *huh.Form {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Enter MFA Token").
				Description(fmt.Sprintf("MFA Device: %s", longLivedCreds.MfaArn)).
				Value(mfaToken).
				Validate(func(s string) error {
					if s == "" {
						return fmt.Errorf("%w: MFA token is required", errUtils.ErrAwsAuth)
					}
					if len(s) != 6 {
						return fmt.Errorf("%w: MFA token must be 6 digits", errUtils.ErrAwsAuth)
					}
					return nil
				}),
		),
	)
	return form
}

// Validate validates the identity configuration.
func (i *userIdentity) Validate() error {
	if _, err := deliveryMode(i.name, i.config); err != nil {
		return err
	}

	return nil
}

// Environment returns environment variables for this identity.
func (i *userIdentity) Environment() (map[string]string, error) {
	if env, err := i.delivery.identityEnvironment(i.name, i.config); err != nil || env != nil {
		return env, err
	}

	env := make(map[string]string)

	// Get AWS file environment variables using "aws-user" as mock provider.
	// Uses realm for credential isolation between different repositories.
	awsFileManager, err := awsCloud.NewAWSFileManager("", i.realm)
	if err != nil {
		return nil, errors.Join(errUtils.ErrAuthAwsFileManagerFailed, err)
	}
	awsEnvVars := awsFileManager.GetEnvironmentVariables(awsUserProviderName, i.name)

	// Convert to map format.
	for _, envVar := range awsEnvVars {
		env[envVar.Key] = envVar.Value
	}

	// Include region ONLY if explicitly configured (not default fallback).
	// This enables users to reference AWS_REGION via !env in stack configurations.
	if r, ok := i.config.Credentials["region"].(string); ok && r != "" {
		env["AWS_REGION"] = r
		env["AWS_DEFAULT_REGION"] = r
	}

	// Add environment variables from identity config.
	for _, envVar := range i.config.Env {
		env[envVar.Key] = envVar.Value
	}

	return env, nil
}

// Paths returns credential files/directories used by this identity.
func (i *userIdentity) Paths() ([]types.Path, error) {
	// AWS user identities don't add additional credential files beyond the provider.
	return []types.Path{}, nil
}

// PrepareEnvironment prepares environment variables for external processes.
// For AWS user identities, we use the shared AWS PrepareEnvironment helper
// which configures credential files, profile, region, and disables IMDS fallback.
func (i *userIdentity) PrepareEnvironment(ctx context.Context, environ map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "aws.userIdentity.PrepareEnvironment")()

	if env, err := i.delivery.environment(i.name, i.config, environ); err != nil || env != nil {
		return env, err
	}

	// Uses realm for credential isolation between different repositories.
	awsFileManager, err := awsCloud.NewAWSFileManager("", i.realm)
	if err != nil {
		return environ, fmt.Errorf("failed to create AWS file manager: %w", err)
	}

	// AWS user identities always use "aws-user" as their provider name.
	credentialsFile := awsFileManager.GetCredentialsPath(awsUserProviderName)
	configFile := awsFileManager.GetConfigPath(awsUserProviderName)

	// Get region from identity config if available.
	region := i.resolveRegion()

	// Use shared AWS environment preparation helper.
	return awsCloud.PrepareDeliveryEnvironment(environ, &awsCloud.DeliveryEnvironment{
		Mode: awsCloud.DeliveryProfile, Profile: i.name,
		CredentialsFile: credentialsFile, ConfigFile: configFile, Region: region,
	})
}

// IsStandalone reports that aws/user identities authenticate without an upstream
// provider step. Part of the types.StandaloneIdentity interface the chain manager
// dispatches through.
func (i *userIdentity) IsStandalone() bool { return true }

// AuthenticateStandalone authenticates a standalone aws/user identity directly, without
// upstream provider credentials. Part of the types.StandaloneIdentity interface.
func (i *userIdentity) AuthenticateStandalone(ctx context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "aws.userIdentity.AuthenticateStandalone")()

	log.Debug("Authenticating AWS user identity directly", logKeyIdentity, i.name)

	// AWS user identities authenticate directly without provider credentials.
	credentials, err := i.Authenticate(ctx, nil)
	if err != nil {
		return nil, errUtils.WrapAuthenticationFailed(err, "identity %q", i.name)
	}

	log.Debug("AWS user identity authenticated successfully", logKeyIdentity, i.name)
	return credentials, nil
}

// AdoptSession installs an approved, process-cached session for credential delivery without
// publishing profile files. Implements the manager's optional sessionAdopter interface.
func (i *userIdentity) AdoptSession(params *types.PostAuthenticateParams) error {
	if params == nil {
		return errUtils.ErrNilParam
	}
	return i.delivery.adopt(i.config, params)
}

// PostAuthenticate sets up AWS files and populates auth context after authentication.
func (i *userIdentity) PostAuthenticate(ctx context.Context, params *types.PostAuthenticateParams) error {
	// Guard against nil parameters to avoid panics.
	if params == nil {
		return fmt.Errorf("%w: PostAuthenticate parameters cannot be nil", errUtils.ErrInvalidAuthConfig)
	}
	if params.Credentials == nil {
		return fmt.Errorf("%w: credentials are required", errUtils.ErrInvalidAuthConfig)
	}

	// Enforce fixed provider for aws/user identities to avoid path drift.
	// User identities always use "aws-user" provider name regardless of caller input.
	providerName := awsUserProviderName
	identityName := i.name

	return i.delivery.setup(i.config, &awsCloud.SetAuthContextParams{
		AuthContext:  params.AuthContext,
		StackInfo:    params.StackInfo,
		ProviderName: providerName,
		IdentityName: identityName,
		Credentials:  params.Credentials,
		BasePath:     "",
		Manager:      params.Manager,
		Realm:        params.Realm,
	})
}

// CredentialsExist checks if credentials exist for this identity.
func (i *userIdentity) CredentialsExist() (bool, error) {
	defer perf.Track(nil, "aws.userIdentity.CredentialsExist")()

	if exists, handled, err := i.delivery.credentialsExist(i.name, i.config); handled {
		return exists, err
	}

	// Uses realm for credential isolation between different repositories.
	mgr, err := awsCloud.NewAWSFileManager("", i.realm)
	if err != nil {
		return false, err
	}

	credPath := mgr.GetCredentialsPath(awsUserProviderName)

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
func (i *userIdentity) LoadCredentials(ctx context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "aws.userIdentity.LoadCredentials")()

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

	return creds, nil
}

// Logout removes identity-specific credential storage.
func (i *userIdentity) Logout(ctx context.Context) error {
	defer perf.Track(nil, "aws.userIdentity.Logout")()

	// Clear the env-delivery session first so it is gone even if file cleanup fails.
	i.delivery.clear()

	// AWS user identities use "aws-user" as their provider name.
	// Clean up files under XDG config directory (e.g., ~/.config/atmos/{realm}/aws/aws-user/ on Linux).
	// Uses realm for credential isolation between different repositories.
	fileManager, err := awsCloud.NewAWSFileManager("", i.realm)
	if err != nil {
		return errors.Join(errUtils.ErrLogoutFailed, err)
	}

	// Use DeleteIdentity to remove only this identity's sections from shared INI files.
	// This preserves credentials for other identities using the same provider.
	if err := fileManager.DeleteIdentity(ctx, "aws-user", i.name); err != nil {
		log.Debug("Failed to delete AWS files for user identity", "identity", i.name, "error", err)
		return errors.Join(errUtils.ErrLogoutFailed, err)
	}

	log.Debug("Deleted AWS files for user identity", "identity", i.name)
	return nil
}
