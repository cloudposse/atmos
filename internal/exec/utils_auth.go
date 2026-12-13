// utils_auth.go contains exec-layer orchestration for authentication.
//
// These functions live in internal/exec (not pkg/auth) because they depend on
// ExecuteDescribeComponent to fetch component-specific auth config from stack
// manifests before delegating to pkg/auth primitives. Moving them to pkg/auth
// would create a circular import (pkg/auth → internal/exec → pkg/auth).
//
// The actual auth logic (manager creation, identity resolution, credential
// storage) is implemented in pkg/auth. This file only orchestrates the
// component config discovery and merging that must happen in the exec layer.
package exec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	auth "github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

// componentConfigFetcher is a function type for fetching component configuration.
// This allows dependency injection for testing.
type componentConfigFetcher func(params *ExecuteDescribeComponentParams) (map[string]any, error)

// authManagerCreator is a function type for creating and authenticating an AuthManager.
// The trailing ReExecContext is threaded into manager construction so stack-scoped
// identities (e.g. kind: <target>/emulator) receive the target stack before authentication
// and can populate the in-process auth context, and so a later identity-not-found fallback
// can re-inject prompted component/stack values into a profile-fallback re-exec. This allows
// dependency injection for testing.
type authManagerCreator func(identity string, authConfig *schema.AuthConfig, selectValue string, atmosConfig *schema.AtmosConfiguration, reExecCtx auth.ReExecContext) (auth.AuthManager, error)

// defaultComponentConfigFetcher is the default implementation that calls ExecuteDescribeComponent.
var defaultComponentConfigFetcher componentConfigFetcher = ExecuteDescribeComponent

// defaultAuthManagerCreator is the default implementation that calls the ReExecContext-aware
// auth.CreateAndAuthenticateManagerWithReExecContext.
var defaultAuthManagerCreator authManagerCreator = auth.CreateAndAuthenticateManagerWithReExecContext

// resolveIdentityConfigError checks whether err signals a missing/invalid identity that a
// profile might resolve, offering the interactive profile-selection prompt `atmos auth
// login` already has (see auth.MaybeOfferProfileFallbackForIdentity). It always returns a
// non-nil error: either the fallback's own outcome (a successful re-exec never returns;
// otherwise a hint-enriched error or ErrUserAborted) or err wrapped with wrapSentinel when
// no fallback applies.
func resolveIdentityConfigError(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, err error, wrapSentinel error) error {
	if fbErr := offerIdentityProfileFallback(atmosConfig, info, err); fbErr != nil {
		return fbErr
	}
	return fmt.Errorf("%w: %w", wrapSentinel, err)
}

// offerIdentityProfileFallback returns the profile-fallback outcome when err names a
// missing identity that a profile might resolve, or nil when no fallback applies (the
// caller should proceed with its own wrap of err). A user-aborted fallback exits the
// process with ExitCodeSIGINT rather than returning, matching the existing abort-handling
// convention for identity-selection prompts.
func offerIdentityProfileFallback(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, err error) error {
	if !errors.Is(err, errUtils.ErrInvalidIdentityConfig) {
		return nil
	}
	identityName, ok := errUtils.GetContext(err, "identity")
	if !ok || identityName == "" {
		return nil
	}
	reExecCtx := auth.ReExecContext{
		Component:         info.ComponentFromArg,
		ComponentPrompted: info.ComponentPrompted,
		Stack:             info.Stack,
		StackPrompted:     info.StackPrompted,
	}
	fbErr := auth.MaybeOfferProfileFallbackForIdentity(context.Background(), atmosConfig.CliConfigPath, identityName, reExecCtx)
	if fbErr == nil {
		return nil
	}
	if errors.Is(fbErr, errUtils.ErrUserAborted) {
		errUtils.Exit(errUtils.ExitCodeSIGINT)
	}
	return fbErr
}

// createAndAuthenticateAuthManager creates an AuthManager by merging global auth config with
// component-specific auth config, then authenticating using the identity from info.Identity.
// If authentication succeeds and identity was auto-detected, the resolved identity is stored
// back into info.Identity so subsequent operations (hooks, nested calls) can reuse it.
func createAndAuthenticateAuthManager(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
	return createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, defaultComponentConfigFetcher, defaultAuthManagerCreator)
}

// createAndAuthenticateAuthManagerWithDeps is the implementation with injectable dependencies for testing.
func createAndAuthenticateAuthManagerWithDeps(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	configFetcher componentConfigFetcher,
	authCreator authManagerCreator,
) (auth.AuthManager, error) {
	defer perf.Track(atmosConfig, "exec.createAndAuthenticateAuthManager")()

	// Deny before login: policy admission must not depend on valid credentials.
	if err := AdmitComponent(atmosConfig, info, nil); err != nil {
		return nil, err
	}

	// Auth explicitly disabled (--identity=false / ATMOS_IDENTITY=false): no identity is
	// authenticated, so skip resolving the component auth section. Resolving it would reject a
	// component default identity that is absent from the global auth config, failing a run
	// that never uses that identity. AuthDisabled is recorded on info so YAML functions such as
	// !terraform.state, evaluated later in the run, skip the target component's auth too.
	if info.AuthDisabled || cfg.NormalizeIdentityValue(info.Identity) == cfg.IdentityFlagDisabledValue {
		log.Debug("Authentication disabled, skipping component auth config resolution",
			"stack", info.Stack, "component", info.ComponentFromArg)
		info.AuthDisabled = true
		return nil, nil
	}

	// Get merged auth config (global + component-specific if available).
	mergedAuthConfig, err := getMergedAuthConfigWithFetcher(atmosConfig, info, configFetcher)
	if err != nil {
		// Propagate known sentinel errors directly (e.g., ErrInvalidComponent) to preserve
		// their error message format. Only wrap unexpected errors with ErrInvalidAuthConfig.
		if errors.Is(err, errUtils.ErrInvalidComponent) {
			return nil, err
		}
		return nil, resolveIdentityConfigError(atmosConfig, info, err, errUtils.ErrInvalidAuthConfig)
	}

	// Create and authenticate AuthManager from --identity flag if specified.
	// Uses merged auth config that includes both global and component-specific identities/defaults.
	// This enables YAML template functions like !terraform.state to use authenticated credentials.
	// Carry forward prompted component/stack so a later identity-not-found fallback inside
	// Authenticate can re-inject them into a profile-fallback re-exec instead of dropping them.
	authManager, err := authCreator(info.Identity, mergedAuthConfig, cfg.IdentityFlagSelectValue, atmosConfig, auth.ReExecContext{
		Component:         info.ComponentFromArg,
		ComponentPrompted: info.ComponentPrompted,
		Stack:             info.Stack,
		StackPrompted:     info.StackPrompted,
	})
	if err != nil {
		return nil, resolveIdentityConfigError(atmosConfig, info, err, errUtils.ErrFailedToInitializeAuthManager)
	}

	// If AuthManager was created and identity was auto-detected (info.Identity was empty),
	// store the authenticated identity back into info.Identity so that hooks and nested
	// operations can reuse it without re-prompting for credentials.
	storeAutoDetectedIdentity(authManager, info)

	return authManager, nil
}

// getMergedAuthConfig merges global auth config with component-specific auth config.
// If stack and component are specified, it fetches component config and merges its auth section.
// Otherwise, returns a copy of the global auth config.
func getMergedAuthConfig(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*schema.AuthConfig, error) {
	return getMergedAuthConfigWithFetcher(atmosConfig, info, defaultComponentConfigFetcher)
}

// getMergedAuthConfigWithFetcher is the implementation with injectable component config fetcher for testing.
func getMergedAuthConfigWithFetcher(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	configFetcher componentConfigFetcher,
) (*schema.AuthConfig, error) {
	// Start with global auth config.
	mergedAuthConfig := auth.CopyGlobalAuthConfig(&atmosConfig.Auth)

	// If stack or component are missing, use global auth config only.
	if info.Stack == "" || info.ComponentFromArg == "" {
		return mergedAuthConfig, nil
	}

	// Get component configuration from stack.
	// Use nil AuthManager and disable functions to avoid circular dependency.
	componentConfig, err := configFetcher(&ExecuteDescribeComponentParams{
		Component:            info.ComponentFromArg,
		Stack:                info.Stack,
		ComponentType:        info.ComponentType,
		ProcessTemplates:     false,
		ProcessYamlFunctions: false, // Critical: avoid circular dependency with YAML functions that need auth.
		Skip:                 nil,
		AuthManager:          nil, // Critical: no AuthManager yet, we're determining which identity to use.
	})
	if err != nil {
		// If component doesn't exist, exit immediately before attempting authentication.
		// This prevents prompting for identity when the component is invalid.
		if errors.Is(err, errUtils.ErrInvalidComponent) {
			return nil, err
		}
		// For other errors (e.g., permission issues), continue with global auth config.
		log.Debug("Falling back to global auth config after component auth lookup error",
			"error", err, "stack", info.Stack, "component", info.ComponentFromArg)
		return mergedAuthConfig, nil
	}

	// Merge component-specific auth with global auth.
	return auth.MergeComponentAuthFromConfig(&atmosConfig.Auth, componentConfig, atmosConfig, cfg.AuthSectionName)
}

// storeAutoDetectedIdentity stores the authenticated identity from AuthManager back into
// info.Identity when it was auto-detected (empty). This allows hooks and nested operations
// to reuse the identity without re-prompting for credentials.
// The chain is ordered from base to final identity, so we take the last element.
func storeAutoDetectedIdentity(authManager auth.AuthManager, info *schema.ConfigAndStacksInfo) {
	if info.RequestedIdentity == nil {
		requested := info.Identity
		info.RequestedIdentity = &requested
	}
	if authManager == nil || (info.Identity != "" && info.Identity != cfg.IdentityFlagSelectValue) {
		return
	}

	chain := authManager.GetChain()
	if len(chain) > 0 {
		info.Identity = chain[len(chain)-1]
		log.Debug("Stored authenticated identity for hooks", "identity", info.Identity)
	} else {
		log.Debug("Auth chain empty, identity not updated")
	}
}

// mergeGlobalAuthConfig deep-merges global auth config from atmosConfig into component section.
// Returns the merged auth section map. Also updates componentSection["auth"] to prevent
// postProcessTemplatesAndYamlFunctions from overwriting with empty auth.
func mergeGlobalAuthConfig(atmosConfig *schema.AtmosConfiguration, componentSection map[string]any) map[string]any {
	globalAuthSection := buildGlobalAuthSection(atmosConfig)
	componentAuthSection := getComponentAuthSection(componentSection)

	// If both are empty, return empty.
	if len(globalAuthSection) == 0 && len(componentAuthSection) == 0 {
		return map[string]any{}
	}

	// Deep-merge: global auth is base, component auth overrides.
	mergedAuth, err := m.Merge(atmosConfig, []map[string]any{globalAuthSection, componentAuthSection})
	if err != nil {
		return handleMergeError(componentSection, globalAuthSection, componentAuthSection)
	}

	// Update componentSection["auth"] so postProcessTemplatesAndYamlFunctions doesn't overwrite.
	componentSection[cfg.AuthSectionName] = mergedAuth
	return mergedAuth
}

// buildGlobalAuthSection builds the global auth section from atmosConfig.
func buildGlobalAuthSection(atmosConfig *schema.AtmosConfiguration) map[string]any {
	globalAuthSection := map[string]any{}

	if len(atmosConfig.Auth.Providers) > 0 {
		globalAuthSection["providers"] = atmosConfig.Auth.Providers
	}
	if len(atmosConfig.Auth.Identities) > 0 {
		globalAuthSection["identities"] = atmosConfig.Auth.Identities
	}
	if len(atmosConfig.Auth.Integrations) > 0 {
		globalAuthSection["integrations"] = atmosConfig.Auth.Integrations
	}
	if atmosConfig.Auth.Console != nil && atmosConfig.Auth.Console.Isolated != nil {
		globalAuthSection["console"] = atmosConfig.Auth.Console
	}
	if atmosConfig.Auth.Logs.Level != "" || atmosConfig.Auth.Logs.File != "" {
		globalAuthSection["logs"] = map[string]any{
			"level": atmosConfig.Auth.Logs.Level,
			"file":  atmosConfig.Auth.Logs.File,
		}
	}
	if atmosConfig.Auth.Keyring.Type != "" {
		globalAuthSection["keyring"] = atmosConfig.Auth.Keyring
	}
	// Only include realm when explicitly configured (env var or atmos.yaml).
	// Auto-computed realms (from config-path hash or default) are path-dependent
	// and should not appear in component describe output.
	if atmosConfig.Auth.Realm != "" &&
		(atmosConfig.Auth.RealmSource == "env" || atmosConfig.Auth.RealmSource == "config") {
		globalAuthSection["realm"] = atmosConfig.Auth.Realm
	}

	return globalAuthSection
}

// getComponentAuthSection extracts the component's auth section (may be empty).
func getComponentAuthSection(componentSection map[string]any) map[string]any {
	if existingAuth, ok := componentSection[cfg.AuthSectionName].(map[string]any); ok {
		return existingAuth
	}
	return map[string]any{}
}

// handleMergeError handles merge failures by returning fallback auth config.
func handleMergeError(componentSection, globalAuthSection, componentAuthSection map[string]any) map[string]any {
	// If merge fails, return component auth as-is (defensive).
	if len(componentAuthSection) > 0 {
		componentSection[cfg.AuthSectionName] = componentAuthSection
		return componentAuthSection
	}
	// If no component auth, return global auth.
	if len(globalAuthSection) > 0 {
		componentSection[cfg.AuthSectionName] = globalAuthSection
		return globalAuthSection
	}
	return map[string]any{}
}

// resolveDefaultIdentity resolves the default identity. A lookup failure is fatal
// only when the caller explicitly requested the select-default path; for an
// implicit empty identity the requested value is returned so execution can
// continue without identity.
//
// Shared by the helmfile and packer subprocess executors (and any other
// non-terraform command layer) so credential injection stays consistent.
func resolveDefaultIdentity(authManager auth.AuthManager, requested string) (string, error) {
	defaultIdentity, err := authManager.GetDefaultIdentity(false)
	if err == nil {
		return defaultIdentity, nil
	}
	// Conflicting defaults are never ignorable: continuing without an identity would use the SDK default chain.
	if requested == cfg.IdentityFlagSelectValue || errors.Is(err, errUtils.ErrMultipleDefaultIdentities) {
		return "", fmt.Errorf("%w: resolve default identity: %w", errUtils.ErrAuthenticationFailed, err)
	}
	return requested, nil
}

// StepCredentialContext reflects environment layers reapplied by the shell
// and nested Atmos launchers. Host credential files cannot prove a container target.
func StepCredentialContext(ctx context.Context, step *schema.WorkflowStep, stepType string, globalEnv map[string]string, containerStep bool) context.Context {
	defer perf.Track(nil, "exec.StepCredentialContext")()

	if ctx == nil {
		ctx = context.Background()
	}
	switch stepType {
	case "container":
		return auth.WithUnverifiedCredentialEnvironment(ctx)
	case schema.TaskTypeShell:
		return shellCredentialContext(ctx, step, containerStep)
	case schema.TaskTypeScript:
		// ScriptHandler resolves and reapplies the declared env at execution.
		// A credential selector in that layer can replace the prepared profile.
		if containerStep || scriptCanOverrideAWSEnvironment(step.Env) {
			return auth.WithUnverifiedCredentialEnvironment(ctx)
		}
	case schema.TaskTypeAtmos:
		return auth.WithCredentialEnvironmentDefaults(ctx, envpkg.SliceToMap(envpkg.MergeGlobalEnv(os.Environ(), globalEnv)))
	}
	return ctx
}

func shellCredentialContext(ctx context.Context, step *schema.WorkflowStep, containerStep bool) context.Context {
	if containerStep {
		return auth.WithUnverifiedCredentialEnvironment(ctx)
	}
	if step.Tty || step.Interactive {
		return ctx
	}
	return auth.WithCredentialEnvironmentDefaults(ctx, envpkg.EnvironToMap())
}

func scriptCanOverrideAWSEnvironment(environment map[string]string) bool {
	for key := range environment {
		switch strings.ToUpper(key) {
		case "AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE",
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN",
			"AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN",
			"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI":
			return true
		}
	}
	return false
}

// StepDeliversEnvironment reports steps that receive a child environment.
func StepDeliversEnvironment(stepType string) bool {
	defer perf.Track(nil, "exec.StepDeliversEnvironment")()

	switch stepType {
	case schema.TaskTypeShell, schema.TaskTypeAtmos, schema.TaskTypeExec, schema.TaskTypeScript, "container":
		return true
	default:
		return false
	}
}

// prepareComponentAuthEnvironment augments envVars with the auth credentials for the
// resolved identity so a component subprocess (helmfile, packer, etc.) inherits
// file-based credentials (AWS_PROFILE/AWS_SHARED_CREDENTIALS_FILE), regions, and
// emulator/static credentials from Atmos Auth.
//
// It is a no-op when there is no auth manager or when auth is explicitly disabled,
// mirroring the terraform pre-hook's disabled-identity short-circuit. An empty or
// "select" identity falls back to the stack's default identity.
func prepareComponentAuthEnvironment(authManager auth.AuthManager, identity string, envVars []string, globalEnv ...map[string]string) ([]string, error) {
	if authManager == nil {
		return envVars, guard.UnmanagedEnvironment(context.Background())
	}
	if identity == "" || identity == cfg.IdentityFlagSelectValue {
		resolved, err := resolveDefaultIdentity(authManager, identity)
		if err != nil {
			return nil, err
		}
		identity = resolved
	}
	if identity == "" || identity == cfg.IdentityFlagDisabledValue {
		return envVars, guard.UnmanagedEnvironment(context.Background())
	}
	ctx := context.Background()
	if len(globalEnv) > 0 {
		defaults := envpkg.EnvironToMap()
		for k, v := range globalEnv[0] {
			defaults[envpkg.CanonicalEnvKey(k)] = v
		}
		ctx = auth.WithCredentialEnvironmentDefaults(ctx, defaults)
	}
	preparedEnv, err := authManager.PrepareShellEnvironment(ctx, identity, envVars)
	if err != nil {
		return nil, fmt.Errorf("%w: prepare component environment for identity %q: %w", errUtils.ErrAuthenticationFailed, identity, err)
	}
	return preparedEnv, nil
}
