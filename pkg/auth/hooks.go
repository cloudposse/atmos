package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	cfg "github.com/cloudposse/atmos/pkg/config"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/utils"
)

type (
	Provider        = types.Provider
	Identity        = types.Identity
	AuthManager     = types.AuthManager
	CredentialStore = types.CredentialStore
	Validator       = types.Validator
)

const identityKey = "identity"

// TerraformPreHook runs before Terraform commands to set up authentication.
func TerraformPreHook(atmosConfig *schema.AtmosConfiguration, stackInfo *schema.ConfigAndStacksInfo) error {
	if stackInfo == nil {
		return fmt.Errorf("%w: stack info is nil", errUtils.ErrInvalidAuthConfig)
	}
	if atmosConfig == nil {
		return fmt.Errorf("%w: atmos configuration is nil", errUtils.ErrInvalidAuthConfig)
	}

	atmosLevel, authLevel := getConfigLogLevels(atmosConfig)
	log.SetLevel(authLevel)
	defer log.SetLevel(atmosLevel)
	log.SetPrefix("atmos-auth")
	defer log.SetPrefix("")

	// Check if authentication has been explicitly disabled BEFORE doing any auth setup.
	if isAuthenticationDisabled(stackInfo.Identity) {
		log.Debug("Authentication explicitly disabled, skipping identity authentication")
		return guard.UnmanagedEnvironment(context.Background())
	}

	authConfig, err := componentAuthConfigFromStack(atmosConfig, stackInfo)
	if err != nil {
		return err
	}

	// Skip if no auth config (check the merged config, not the original).
	if len(authConfig.Providers) == 0 && len(authConfig.Identities) == 0 {
		return guard.UnmanagedEnvironment(context.Background())
	}

	authManager, err := newAuthManager(&authConfig, stackInfo, atmosConfig.CliConfigPath)
	if err != nil {
		// Returned, not printed: the caller renders the error once.
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAuthManager, err)
	}

	// Determine target identity and authenticate.
	ctx := context.Background()
	targetIdentityName, err := resolveTargetIdentityName(ctx, stackInfo, authManager)
	if err != nil {
		return err
	}

	if err := authenticateAndWriteEnv(ctx, authManager, targetIdentityName, atmosConfig, stackInfo); err != nil {
		return err
	}
	return nil
}

// componentAuthConfigFromStack decodes the component auth section and restores the runtime
// metadata that its map form cannot carry.
func componentAuthConfigFromStack(atmosConfig *schema.AtmosConfiguration, stackInfo *schema.ConfigAndStacksInfo) (schema.AuthConfig, error) {
	authConfig, err := decodeAuthConfigFromStack(stackInfo)
	if err != nil {
		return schema.AuthConfig{}, err
	}
	RestoreComponentAuthMetadata(&authConfig, atmosConfig)
	return authConfig, nil
}

func decodeAuthConfigFromStack(stackInfo *schema.ConfigAndStacksInfo) (schema.AuthConfig, error) {
	var authConfig schema.AuthConfig
	if err := mapstructure.Decode(stackInfo.ComponentAuthSection, &authConfig); err != nil {
		return schema.AuthConfig{}, errUtils.Build(errUtils.ErrInvalidAuthConfig).
			WithCause(err).
			WithHint("Failed to decode the component auth config. Check the auth section in atmos.yaml and in the component's stack configuration.").
			Err()
	}
	return authConfig, nil
}

func resolveTargetIdentityName(ctx context.Context, stackInfo *schema.ConfigAndStacksInfo, authManager types.AuthManager) (string, error) {
	// CLI --identity flag takes precedence.
	if stackInfo.Identity != "" {
		return stackInfo.Identity, nil
	}

	// Default identity from config is primary when available.
	name, err := authManager.GetDefaultIdentity(false)
	if err == nil && name != "" {
		return name, nil
	}
	if err != nil && !isNoAuthConfigError(err) {
		return "", err
	}

	// "No auth config in base" terminal state — offer a profile-switch
	// fallback before surfacing the fatal error. This mirrors the behavior
	// of the auth commands (login, exec, shell, env, console, whoami).
	// On successful interactive re-exec this call never returns. On an
	// enriched non-interactive error, surface it. On nil, fall through to
	// the original error path.
	if fbErr := authManager.MaybeOfferAnyProfileFallback(ctx); fbErr != nil {
		return "", fbErr
	}

	// No default identity found — error out.
	// The "required" field is about auto-authentication, not primary selection.
	return "", errUtils.Build(errUtils.ErrNoDefaultIdentity).
		WithHint("Use the identity flag or specify an identity as default.").
		Err()
}

// isNoAuthConfigError reports whether err indicates a terminal state where
// the loaded configuration has no usable identities or providers — a state
// that switching to a different profile may recover from. Mirrors the
// dispatcher in cmd/auth_profile_fallback.go; duplicated here to avoid a
// package cycle (cmd imports pkg/auth, not vice versa).
func isNoAuthConfigError(err error) bool {
	return errors.Is(err, errUtils.ErrNoProvidersAvailable) ||
		errors.Is(err, errUtils.ErrNoIdentitiesAvailable) ||
		errors.Is(err, errUtils.ErrNoDefaultIdentity)
}

// isAuthenticationDisabled checks if authentication has been explicitly disabled.
func isAuthenticationDisabled(identityName string) bool {
	return identityName == cfg.IdentityFlagDisabledValue
}

func authenticateAndWriteEnv(ctx context.Context, authManager types.AuthManager, identityName string, atmosConfig *schema.AtmosConfiguration, stackInfo *schema.ConfigAndStacksInfo) error {
	// Reject environment delivery combined with required identities before any authentication.
	if err := checkRequiredIdentityDelivery(authManager, identityName); err != nil {
		return err
	}

	log.Debug("Authenticating with identity", "identity", identityName)
	whoami, err := authManager.Authenticate(ctx, identityName)
	if err != nil {
		return fmt.Errorf("failed to authenticate with identity %q: %w", identityName, err)
	}
	log.Debug("Authentication successful", "identity", whoami.Identity, "expiration", whoami.Expiration)

	// Authenticate additional required identities so their profiles exist in the shared credentials file.
	// This is needed for Terraform components that use multiple AWS provider aliases.
	if err := authenticateAdditionalIdentities(ctx, authManager, identityName); err != nil {
		return err
	}

	// Build base env: os.Environ() + existing stack env vars from ComponentEnvSection.
	// Including os.Environ() ensures PrepareShellEnvironment can delete problematic vars
	// (e.g., IRSA credentials injected by EKS pod identity webhook) from the full
	// process environment, producing a sanitized base for subprocess execution.
	baseEnvList := mergeOsEnvironWithSection(os.Environ(), stackInfo.ComponentEnvSection)

	// Prepare shell environment with auth credentials.
	// This configures file-based credentials (AWS_SHARED_CREDENTIALS_FILE, AWS_PROFILE, etc.)
	// and removes problematic credential vars (IRSA, direct credentials).
	handoffCtx := terraformHandoffContext(ctx, atmosConfig.Env, stackInfo.ComponentEnvSection)
	envList, err := authManager.PrepareShellEnvironment(handoffCtx, identityName, baseEnvList)
	if err != nil {
		return fmt.Errorf("failed to prepare environment variables: %w", err)
	}

	// Store sanitized environment as the base for subprocess execution.
	// ExecuteShellCommand will use this instead of re-reading os.Environ(),
	// which would reintroduce the problematic vars that were just removed.
	stackInfo.SanitizedEnv = envList

	// Extract auth-specific vars back to ComponentEnvSection for logging/display
	// and downstream processing (e.g., terraform.go adds ATMOS-specific vars).
	if stackInfo.ComponentEnvSection == nil {
		stackInfo.ComponentEnvSection = make(map[string]any)
	}
	// Preserve explicit AWS ambient overrides when component env is appended later.
	identityEnvKeys := make(map[string]bool)
	if identity := authManager.GetIdentities()[identityName]; identity.Kind == "aws/ambient" {
		for _, envVar := range identity.Env {
			identityEnvKeys[envVar.Key] = true
		}
	}
	for _, envVar := range envList {
		if idx := strings.IndexByte(envVar, '='); idx >= 0 {
			key := envVar[:idx]
			value := envVar[idx+1:]
			// Only write auth-managed and explicitly configured vars, not the full os env.
			if isAuthManagedVar(key) || identityEnvKeys[key] {
				stackInfo.ComponentEnvSection[key] = value
			}
		}
	}

	if err := utils.PrintAsYAMLToFileDescriptor(atmosConfig, diagnosticEnvironment(stackInfo.ComponentEnvSection)); err != nil {
		return fmt.Errorf("failed to print component env section: %w", err)
	}
	return nil
}

// diagnosticEnvironment excludes session keys even when debug logs bypass terminal masking.
func diagnosticEnvironment(section map[string]any) map[string]any {
	diagnostic := maps.Clone(section)
	for _, key := range []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"AWS_SECURITY_TOKEN",
	} {
		delete(diagnostic, key)
	}
	return diagnostic
}

// terraformHandoffContext describes layers the launcher reapplies after
// preparation. The identity determines which keys affect credential evidence.
func terraformHandoffContext(ctx context.Context, global map[string]string, component map[string]any) context.Context {
	defaults := make(map[string]string)
	maps.Copy(defaults, global)
	maps.Copy(defaults, envpkg.SliceToMap(componentEnvSectionToList(component)))
	// The final component layer copies prepared auth-managed values back over
	// configuration. All other keys can still be replaced by configuration.
	overridesPrepared := func(key string) bool { return !isAuthManagedVar(key) }
	return context.WithValue(WithCredentialEnvironmentDefaults(ctx, defaults), credentialEnvironmentReappliedKey{}, overridesPrepared)
}

// mergeOsEnvironWithSection merges os.Environ() with ComponentEnvSection into a single env list.
// ComponentEnvSection values override os.Environ() values for the same key.
func mergeOsEnvironWithSection(osEnviron []string, envSection map[string]any) []string {
	// Start with os.Environ() as base.
	// Size from a single len(): a summed allocation size could overflow (CodeQL go/allocation-size-overflow).
	// The slice grows for section variables.
	result := make([]string, 0, len(osEnviron))
	result = append(result, osEnviron...)

	// Append ComponentEnvSection entries (override os.Environ() via last-occurrence-wins).
	for k, v := range envSection {
		if v != nil {
			result = append(result, fmt.Sprintf("%s=%v", k, v))
		}
	}

	return result
}

// isAuthManagedVar returns true if the env var key is managed by the auth system.
// These are the vars that PrepareEnvironment sets for Atmos-managed credentials.
func isAuthManagedVar(key string) bool {
	switch key {
	case "AWS_SHARED_CREDENTIALS_FILE",
		"AWS_CONFIG_FILE",
		"AWS_PROFILE",
		"AWS_SDK_LOAD_CONFIG",
		"AWS_REGION",
		"AWS_DEFAULT_REGION",
		"AWS_EC2_METADATA_DISABLED",
		// Emulator-managed vars: emulator identities (kind: <target>/emulator) inject
		// a live endpoint + static dummy credentials instead of a profile/creds file.
		// These must reach the component subprocess so Terraform (and SDK clients) talk
		// to the local emulator rather than the real cloud API.
		"AWS_ENDPOINT_URL",
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"AWS_SECURITY_TOKEN",
		// GCP emulator host vars (per-service; see pkg/emulator/target/gcp.go).
		"STORAGE_EMULATOR_HOST",
		"PUBSUB_EMULATOR_HOST",
		"FIRESTORE_EMULATOR_HOST",
		"BIGTABLE_EMULATOR_HOST",
		"DATASTORE_EMULATOR_HOST",
		// Azure (Azurite) emulator vars.
		"AZURE_STORAGE_ACCOUNT",
		"AZURE_STORAGE_KEY",
		"AZURE_STORAGE_CONNECTION_STRING",
		// Azure auth-managed vars.
		"AZURE_CONFIG_DIR",
		"AZURE_SUBSCRIPTION_ID",
		"ARM_SUBSCRIPTION_ID",
		"ARM_TENANT_ID",
		"ARM_CLIENT_ID",
		"ARM_CLIENT_SECRET",
		"ARM_USE_OIDC",
		"ARM_OIDC_TOKEN",
		// GCP auth-managed vars.
		"GOOGLE_APPLICATION_CREDENTIALS",
		"CLOUDSDK_CONFIG",
		"GOOGLE_CLOUD_PROJECT",
		"GCLOUD_PROJECT",
		"CLOUDSDK_CORE_PROJECT":
		return true
	default:
		return false
	}
}

// authenticateAdditionalIdentities authenticates non-primary identities marked as required.
// Ordinary authentication failures remain non-fatal; a credential policy rejection is fatal.
// This ensures all required profiles exist in the shared credentials file for Terraform
// components that use multiple AWS provider aliases (e.g., hub-spoke networking).
//
// TODO: Azure credentials are keyed by provider name, not identity. If two identities
// share the same Azure provider name, the second will overwrite the first. AWS merges
// profiles into INI sections and GCP isolates by directory, so they handle this correctly.
// Consider adopting a per-identity storage strategy for Azure if multi-identity Azure
// support becomes a requirement.
func authenticateAdditionalIdentities(ctx context.Context, authManager types.AuthManager,
	primaryIdentity string,
) error {
	for name, identity := range authManager.GetIdentities() {
		if !identity.Required || strings.EqualFold(name, primaryIdentity) {
			continue
		}
		log.Debug("Authenticating additional required identity", identityKey, name)
		if _, err := authManager.Authenticate(ctx, name); err != nil {
			if guard.IsCredentialPolicyFailure(err) {
				return err
			}
			log.Warn("Failed to authenticate additional identity (non-fatal)",
				identityKey, name, "error", err)
		}
	}
	return nil
}

// componentEnvSectionToList converts ComponentEnvSection map to environment variable list.
func componentEnvSectionToList(envSection map[string]any) []string {
	var envList []string
	for k, v := range envSection {
		if v != nil {
			envList = append(envList, fmt.Sprintf("%s=%v", k, v))
		}
	}
	return envList
}

func newAuthManager(authConfig *schema.AuthConfig, stackInfo *schema.ConfigAndStacksInfo, cliConfigPath string) (types.AuthManager, error) {
	// Create auth manager components.
	credStore := credentials.NewCredentialStoreWithConfig(authConfig)
	validator := validation.NewValidator()

	// Create auth manager with merged configuration and stack info (so identities can mutate it).
	authManager, err := NewAuthManager(
		authConfig,
		credStore,
		validator,
		stackInfo,
		cliConfigPath,
	)
	if err != nil {
		return nil, fmt.Errorf("%v: failed to create auth manager: %w", errUtils.ErrAuthManager, err)
	}
	return authManager, nil
}

func getConfigLogLevels(atmosConfig *schema.AtmosConfiguration) (log.Level, log.Level) {
	if atmosConfig == nil {
		return log.InfoLevel, log.InfoLevel
	}
	// Get the current atmos log level that was already set by setupLogger in root.go.
	// This respects ATMOS_LOGS_LEVEL env var and --logs-level flag with case-insensitive parsing.
	atmosLevel := log.GetLevel()

	// Determine auth log level (fallback to atmos level).
	authLevel := atmosLevel
	if atmosConfig.Auth.Logs.Level != "" {
		// Parse the auth log level using Atmos' ParseLogLevel for case-insensitive parsing.
		// This ensures "Warning", "warning", "WARN", "warn" all work correctly.
		if atmosLogLevel, err := log.ParseLogLevel(atmosConfig.Auth.Logs.Level); err == nil {
			// Convert Atmos LogLevel string to log.Level.
			switch atmosLogLevel {
			case log.LogLevelTrace:
				authLevel = log.TraceLevel
			case log.LogLevelDebug:
				authLevel = log.DebugLevel
			case log.LogLevelInfo:
				authLevel = log.InfoLevel
			case log.LogLevelWarning:
				authLevel = log.WarnLevel
			case log.LogLevelError:
				authLevel = log.ErrorLevel
			case log.LogLevelOff:
				authLevel = log.FatalLevel
			}
		}
	}
	return atmosLevel, authLevel
}
