package auth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	_ "github.com/cloudposse/atmos/pkg/auth/integrations/aws"    // Register aws/ecr and aws/eks integrations.
	_ "github.com/cloudposse/atmos/pkg/auth/integrations/azure"  // Register azure/acr and azure/aks integrations.
	_ "github.com/cloudposse/atmos/pkg/auth/integrations/gcp"    // Register gcp/gke integration.
	_ "github.com/cloudposse/atmos/pkg/auth/integrations/github" // Register github/sts integration.
	"github.com/cloudposse/atmos/pkg/auth/interactive"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	authregistry "github.com/cloudposse/atmos/pkg/auth/registry"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	logKeyIdentity           = "identity"
	logKeyProvider           = "provider"
	logKeyIntegration        = "integration"
	logKeyChainIndex         = "chainIndex"
	identityNameKey          = "identityName"
	buildAuthenticationChain = "buildAuthenticationChain"
	buildChainRecursive      = "buildChainRecursive"
	backtickedFmt            = "`%s`"
	errFormatWithString      = "%w: %s"
	errFormatWrapTwo         = "%w for %q: %w"
	logKeyExpiration         = "expiration"
)

const (
	// The minCredentialValidityBuffer is the minimum duration credentials must be valid.
	// AWS can invalidate credentials before their stated expiration time.
	minCredentialValidityBuffer = types.DefaultMinCredentialValidity
)

// contextKey is a type for context keys to avoid collisions.
type contextKey string

const (
	// SkipProviderLogoutKey is the context key for skipping provider.Logout calls.
	skipProviderLogoutKey contextKey = "skipProviderLogout"
	// Context key for skipping auto-triggered integrations.
	// Used when ExecuteIntegration explicitly runs an integration to avoid duplicate execution.
	skipIntegrationsKey contextKey = "skipIntegrations"
	// A credential process returns its session directly to the calling SDK.
	credentialProcessKey contextKey = "credentialProcess"
)

// ContextForCredentialProcess requests JSON delivery without provisioning integrations.
func ContextForCredentialProcess(ctx context.Context) context.Context {
	defer perf.Track(nil, "auth.ContextForCredentialProcess")()

	return context.WithValue(ContextWithSkipIntegrations(ctx), credentialProcessKey, true)
}

// ContextWithSkipIntegrations returns a context that skips auto-triggered integrations
// during authentication. Use this when calling Authenticate() for token generation
// or other operations that should not re-provision integrations (e.g., rewriting kubeconfig).
func ContextWithSkipIntegrations(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipIntegrationsKey, true)
}

// IntegrationsSkipped reports whether auto-provisioned integrations are disabled for ctx.
// Token-producing exec plugins use this to avoid recursively provisioning their kubeconfig.
func IntegrationsSkipped(ctx context.Context) bool {
	return ctx.Value(skipIntegrationsKey) != nil
}

// isInteractive checks if interactive prompts should be shown.
// It delegates to the shared predicate in pkg/auth/interactive, which requires
// interactive mode to be enabled, stdin AND stderr to be terminals (the prompt
// reads from stdin and is drawn on stderr), and a non-CI environment.
//
// This ensures prompts only appear in truly interactive contexts and gracefully
// degrade to standard errors in pipelines, scripts, CI environments, and helper
// processes whose stderr is captured by a parent (e.g. AWS CLI credential_process).
func isInteractive() bool {
	return interactive.Available()
}

// manager implements the AuthManager interface.
type manager struct {
	operationScope  *identityOperationScope
	config          *schema.AuthConfig
	providers       map[string]types.Provider
	identities      map[string]types.Identity
	credentialStore types.CredentialStore
	validator       types.Validator
	stackInfo       *schema.ConfigAndStacksInfo
	// cliConfigPath is the directory containing the loaded atmos.yaml.
	// Used to discover profiles for the interactive identity fallback
	// (see profile_fallback.go).
	cliConfigPath string
	// chain holds the most recently constructed authentication chain.
	// where index 0 is the provider name, followed by identities in order.
	chain []string
	// realm provides credential isolation between different repositories.
	realm realm.RealmInfo
	// integrationFailures records non-fatal auto_provision integration failures so ambient
	// credential brokers can report them (see IntegrationFailures) without making interactive
	// authentication fail.
	integrationFailures   []error
	integrationFailuresMu sync.Mutex
	// credentialFilesBasePath is inherited by nested Atmos commands during auth exec.
	credentialFilesBasePath string
	allocateCredentialFiles func() (string, error)
	// authenticatedIdentities admits passive export only after current authentication succeeds.
	authenticatedIdentities map[string]bool
}

// resolveIdentityName performs case-insensitive identity name lookup.
// If an exact match exists, it returns the exact match.
// Otherwise, it looks up the lowercase version in the case map.
// Returns the resolved name and whether it was found.
func (m *manager) resolveIdentityName(inputName string) (string, bool) {
	// First try exact match (fast path for already-lowercase names)
	if _, exists := m.identities[inputName]; exists {
		return inputName, true
	}

	// Try case-insensitive lookup using the case map
	if m.config != nil && m.config.IdentityCaseMap != nil {
		lowercaseName := strings.ToLower(inputName)
		if _, exists := m.config.IdentityCaseMap[lowercaseName]; exists {
			// Verify the identity actually exists with the lowercase key
			if _, identityExists := m.identities[lowercaseName]; identityExists {
				return lowercaseName, true
			}
		}
	}

	return "", false
}

// canonicalIdentityName returns the configured key for identityName, resolved
// case-insensitively like Authenticate does, or identityName unchanged when no
// identity matches (so callers report it as not found).
func (m *manager) canonicalIdentityName(identityName string) string {
	if resolved, found := m.resolveIdentityName(identityName); found {
		return resolved
	}
	return identityName
}

// NewAuthManager creates a new AuthManager instance.
// The cliConfigPath parameter is used to compute the credential realm for isolation.
func NewAuthManager(
	config *schema.AuthConfig,
	credentialStore types.CredentialStore,
	validator types.Validator,
	stackInfo *schema.ConfigAndStacksInfo,
	cliConfigPath string,
) (types.AuthManager, error) {
	// Errors are returned, never printed here: the command boundary renders them once.
	if config == nil {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrNilParam, "auth config cannot be nil")
	}
	if credentialStore == nil {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrNilParam, "credential store cannot be nil")
	}
	if validator == nil {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrNilParam, "validator cannot be nil")
	}

	// Compute the credential realm for isolation.
	realmInfo, err := realm.GetRealm(config.Realm, cliConfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to compute auth realm: %w", err)
	}

	// Empty realm is allowed for backward compatibility with existing configs.
	// When realm is empty, credential paths use the legacy layout without a
	// realm subdirectory.

	log.Debug("Auth realm computed", "realm", realmInfo.Value, "source", realmInfo.Source)

	// Use a local binding so invocation state never leaks into global configuration.
	inheritedFileConfig := viper.New()
	if err := inheritedFileConfig.BindEnv(AuthExecCredentialFilesBasePathEnv); err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidAuthConfig, err)
	}

	m := &manager{
		config:                  config,
		providers:               make(map[string]types.Provider),
		identities:              make(map[string]types.Identity),
		credentialStore:         credentialStore,
		validator:               validator,
		stackInfo:               stackInfo,
		cliConfigPath:           cliConfigPath,
		realm:                   realmInfo,
		credentialFilesBasePath: inheritedFileConfig.GetString(AuthExecCredentialFilesBasePathEnv),
	}

	// Initialize providers.
	if err := m.initializeProviders(); err != nil {
		wrappedErr := fmt.Errorf("failed to initialize providers: %w", err)
		return nil, wrappedErr
	}

	// Propagate realm to all providers for credential isolation.
	for _, provider := range m.providers {
		provider.SetRealm(m.realm.Value)
	}

	// Initialize identities.
	if err := m.initializeIdentities(); err != nil {
		wrappedErr := fmt.Errorf("failed to initialize identities: %w", err)
		return nil, wrappedErr
	}

	// Propagate realm to all identities for credential isolation.
	for name, identity := range m.identities {
		identity.SetRealm(m.realm.Value)
		if aware, ok := identity.(types.RootProviderAware); ok {
			aware.SetRootProvider(m.resolveProviderForIdentity(name))
		}
	}

	// Share the manager's config-aware credential store with identities that
	// perform their own keyring I/O (e.g. AWS user identities cache/read STS
	// credentials directly). Without this, those identities would construct a
	// default "system" keyring and ignore auth.keyring.type — which hangs on a
	// broken-but-present system keyring (issue #2544). Identities that do not
	// implement credentialStoreReceiver simply keep their existing behavior.
	for _, identity := range m.identities {
		if receiver, ok := identity.(credentialStoreReceiver); ok {
			receiver.SetCredentialStore(m.credentialStore)
		}
		// Inject the emulator resolver into identities that target an emulator
		// (kind: <target>/emulator), so they can resolve the running emulator's
		// project-scoped connection profile at auth time.
		if receiver, ok := identity.(emulatorResolverReceiver); ok {
			receiver.SetEmulatorResolver(defaultEmulatorResolver)
		}
	}

	m.configureScopedCredentialFiles()
	return m, nil
}

// credentialStoreReceiver is an optional interface implemented by identities
// that perform their own credential-store I/O and want to reuse the auth
// manager's config-aware store instead of constructing a default one.
type credentialStoreReceiver interface {
	SetCredentialStore(store types.CredentialStore)
}

// GetStackInfo returns the associated stack info pointer (may be nil).
func (m *manager) GetStackInfo() *schema.ConfigAndStacksInfo {
	defer perf.Track(nil, "auth.GetStackInfo")()

	return m.stackInfo
}

// GetRealm returns the computed realm information for this auth manager.
func (m *manager) GetRealm() realm.RealmInfo {
	defer perf.Track(nil, "auth.GetRealm")()

	return m.realm
}

// CredentialStoreType returns the type of the backing credential store.
func (m *manager) CredentialStoreType() string {
	defer perf.Track(nil, "auth.CredentialStoreType")()

	return m.credentialStore.Type()
}

// Authenticate performs hierarchical authentication for the specified identity.
func (m *manager) Authenticate(ctx context.Context, identityName string) (*types.WhoamiInfo, error) {
	defer perf.Track(nil, "auth.Manager.Authenticate")()

	// We expect the identity name to be provided by the caller.
	if identityName == "" {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrNilParam, identityNameKey)
	}

	// Resolve identity name case-insensitively
	resolvedName, found := m.resolveIdentityName(identityName)
	if !found {
		// If the identity is defined in another profile that hasn't been
		// loaded, offer to re-exec Atmos with that profile (interactive) or
		// surface a hint naming the profile (non-interactive). Explicit
		// --profile / ATMOS_PROFILE selections are never overridden.
		// See PRD: interactive-profile-suggestion.
		//
		// Carry forward any component/stack values already resolved via an
		// interactive prompt on this process's stackInfo, so the re-exec'd
		// child doesn't re-prompt for values the user just supplied.
		reExecCtx := ReExecContext{}
		if m.stackInfo != nil {
			reExecCtx = ReExecContext{
				Component:         m.stackInfo.ComponentFromArg,
				ComponentPrompted: m.stackInfo.ComponentPrompted,
				Stack:             m.stackInfo.Stack,
				StackPrompted:     m.stackInfo.StackPrompted,
			}
		}
		if fbErr := m.maybeOfferProfileFallback(ctx, identityName, reExecCtx); fbErr != nil {
			return nil, fbErr
		}
		// Return a single rich error carrying the explanation and hint.
		// Callers render it once via CheckErrorPrintAndExit, avoiding the
		// historical back-to-back CheckErrorAndPrint + CheckErrorPrintAndExit
		// pattern that produced two nearly-identical error blocks for the
		// same condition.
		return nil, errUtils.Build(errUtils.ErrIdentityNotFound).
			WithExplanationf("Identity `%s` is not defined in the currently loaded auth config.", identityName).
			WithHint("Run `atmos auth list` to see available identities").
			WithContext(identityNameKey, identityName).
			WithExitCode(1).
			Err()
	}
	// Use the resolved lowercase name for internal lookups
	identityName = resolvedName
	delete(m.authenticatedIdentities, identityName)

	// Build the complete authentication chain.
	// buildAuthenticationChain already names the identity in its error.
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil {
		return nil, err
	}
	// Persist the chain for later retrieval by providers or callers.
	m.chain = chain
	log.Debug("Authentication chain discovered", logKeyIdentity, identityName, "chainLength", len(chain), "chain", chain)

	return m.authenticateIdentityTransaction(ctx, identityName)
}

// authenticateIdentityTransaction admits passive export after all authentication hooks succeed.
func (m *manager) authenticateIdentityTransaction(ctx context.Context, identityName string) (*types.WhoamiInfo, error) {
	var result *types.WhoamiInfo
	err := m.credentialTransaction(ctx, m.chain[0], func(ctx context.Context) error {
		var err error
		result, err = m.authenticateResolvedIdentity(ctx, identityName)
		return err
	})
	if err == nil && m.RequiresFreshAuthentication(identityName) && !m.inMemoryCredentialProcess(ctx) {
		if m.authenticatedIdentities == nil {
			m.authenticatedIdentities = make(map[string]bool)
		}
		m.authenticatedIdentities[identityName] = true
	}
	return result, err
}

// A standalone helper has no owner for fresh AWS files. An enclosing invocation
// already owns its private directory and can use normal file-backed delivery.
func (m *manager) inMemoryCredentialProcess(ctx context.Context) bool {
	return m.credentialFilesBasePath == "" && ctx.Value(credentialProcessKey) == true && m.chainRootRequiresFreshAuthentication()
}

// authenticateResolvedIdentity authenticates the resolved chain, prepares identity files and integrations,
// and removes superseded legacy credentials.
func (m *manager) authenticateResolvedIdentity(ctx context.Context, identityName string) (*types.WhoamiInfo, error) {
	// Perform credential chain authentication (bottom-up).
	finalCreds, err := m.authenticateChain(ctx, identityName)
	if err != nil {
		// Returned, not printed: the command boundary renders it once. Hints and explanations
		// attached by providers stay reachable through the wrapped cause.
		return nil, errUtils.WrapAuthenticationFailed(err, "identity %q", identityName)
	}

	if err := m.checkCredentialHandoff(ctx, identityName, guard.CredentialIdentityDelivery, finalCreds, nil); err != nil {
		return nil, err
	}
	if m.inMemoryCredentialProcess(ctx) {
		// Skip file creation and legacy profile removal only after the policy check.
		return &types.WhoamiInfo{Identity: identityName, Credentials: finalCreds}, nil
	}

	if err := m.ensureCredentialFilesScope(identityName); err != nil {
		return nil, err
	}

	// Call post-authentication hook on the identity (now part of Identity interface).
	if identity, exists := m.identities[identityName]; exists {
		// Get the root provider name from the authentication chain.
		// The chain is [provider, identity1, identity2, ..., targetIdentity].
		// We use the first element (root provider) for file storage to ensure
		// consistent directory structure regardless of identity chaining.
		rootProviderName := m.chain[0]

		// Get or create auth context in stackInfo.
		var authContext *schema.AuthContext
		if m.stackInfo != nil {
			if m.stackInfo.AuthContext == nil {
				m.stackInfo.AuthContext = &schema.AuthContext{}
			}
			authContext = m.stackInfo.AuthContext
		}

		if err := identity.PostAuthenticate(ctx, &types.PostAuthenticateParams{
			AuthContext:  authContext,
			StackInfo:    m.stackInfo,
			ProviderName: rootProviderName,
			IdentityName: identityName,
			Credentials:  finalCreds,
			Manager:      m,
			Realm:        m.identityCredentialRealm(identityName),
		}); err != nil {
			// Keep structured details and hints from the identity error. Emulator
			// identities use those hints to tell the user how to start the selected
			// emulator when it is not running.
			wrappedErr := errUtils.Build(errUtils.ErrAuthenticationFailed).
				WithCause(err).
				WithExplanation("Post-authentication failed.").
				Err()
			return nil, wrappedErr
		}
		m.recordExternalStepDigest(identityName, finalCreds)

		// Trigger linked integrations (non-fatal).
		m.triggerIntegrations(ctx, identityName, finalCreds)
	}

	// Clean up legacy (pre-realm) keyring and file entries to prevent realm mismatch warnings.
	// This runs after successful authentication so legacy credentials remain as a fallback
	// if authentication fails.
	// Invocation-owned files do not replace shared storage, so leave legacy profiles intact.
	if m.operationScope == nil {
		if !m.usesScopedCredentialFiles(identityName) {
			m.deleteLegacyCredentialFiles()
		}
		for _, step := range m.chain {
			m.deleteLegacyKeyringEntry(step)
		}
	}

	m.warnIfJustificationUnused()

	return m.buildWhoamiInfo(identityName, finalCreds), nil
}

// justificationFlagKey is the viper key the --justification flag and
// ATMOS_AUTH_JUSTIFICATION environment variable bind to.
const justificationFlagKey = "justification"

// warnIfJustificationUnused warns when a per-invocation justification was supplied
// (--justification / ATMOS_AUTH_JUSTIFICATION) but no identity in the authenticated chain
// consumes it, so the reason is silently dropped. Identities that consume justification but
// skip recording it in a given run (already-active role, resumed request) warn themselves in
// context, so this only covers the "no consumer at all" case.
func (m *manager) warnIfJustificationUnused() {
	defer perf.Track(nil, "auth.Manager.warnIfJustificationUnused")()

	if strings.TrimSpace(viper.GetString(justificationFlagKey)) == "" {
		return
	}
	if chainConsumesJustification(m.chain, m.identities) {
		return // A consumer exists; it records the justification or warns on its own skip.
	}
	// User-facing advisory (not a log event): the user explicitly supplied a reason that
	// silently had no effect, so it must be visible regardless of log level.
	ui.Warning("--justification (or ATMOS_AUTH_JUSTIFICATION) was supplied but no identity in the authentication chain records a justification; the value was ignored.")
}

// chainConsumesJustification reports whether any identity in the chain consumes a supplied
// justification. Extracted for testability.
func chainConsumesJustification(chain []string, identities map[string]types.Identity) bool {
	for _, step := range chain {
		identity, ok := identities[step]
		if !ok {
			continue // Chain also contains the root provider, which is not in identities.
		}
		if consumer, ok := identity.(types.JustificationConsumer); ok && consumer.ConsumesJustification() {
			return true
		}
	}
	return false
}

// AuthenticateProvider performs authentication directly with a provider.
// This is used for provider-level operations like SSO auto-provisioning where
// you want to authenticate to a provider without specifying a particular identity.
func (m *manager) AuthenticateProvider(ctx context.Context, providerName string) (*types.WhoamiInfo, error) {
	defer perf.Track(nil, "auth.Manager.AuthenticateProvider")()

	log.Debug("Starting provider authentication", logKeyProvider, providerName)

	// Resolve provider name case-insensitively.
	resolvedProviderName := ""
	for name := range m.providers {
		if strings.EqualFold(name, providerName) {
			resolvedProviderName = name
			break
		}
	}

	if resolvedProviderName == "" {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrProviderNotFound, fmt.Sprintf(backtickedFmt, providerName))
	}

	// Use resolved name for authentication.
	providerName = resolvedProviderName
	if err := m.enforceAuthPolicy(ctx, "", []string{providerName}); err != nil {
		return nil, err
	}

	var result *types.WhoamiInfo
	err := m.credentialTransaction(ctx, providerName, func(ctx context.Context) error {
		credentials, err := m.authenticateWithProvider(ctx, providerName)
		if err != nil {
			return err
		}
		if err := m.checkCredentialHandoff(ctx, "", guard.CredentialIdentityDelivery, credentials, nil); err != nil {
			return err
		}
		m.chain = []string{providerName}
		result = m.buildProviderWhoamiInfo(providerName, credentials)
		return nil
	})
	return result, err
}

// buildProviderWhoamiInfo builds WhoamiInfo for a provider (without an identity).
func (m *manager) buildProviderWhoamiInfo(providerName string, creds types.ICredentials) *types.WhoamiInfo {
	info := &types.WhoamiInfo{
		Provider: providerName,
		Identity: "", // No identity for provider-only auth.
	}

	// Add provider-specific fields if available.
	if awsCreds, ok := creds.(*types.AWSCredentials); ok {
		info.Region = awsCreds.Region
		// Parse expiration string to time.Time if present.
		if awsCreds.Expiration != "" {
			if expTime, err := time.Parse(time.RFC3339, awsCreds.Expiration); err == nil {
				info.Expiration = &expTime
			}
		}
	}

	return info
}

// GetChain returns the most recently built authentication chain.
// The chain is in the format: [providerName, identity1, identity2, ..., targetIdentity].
func (m *manager) GetChain() []string {
	return m.chain
}

// GetCachedCredentials retrieves valid cached credentials without triggering authentication.
// This is a passive check that:
//  1. Checks keyring for cached credentials
//  2. Tries loading from identity-managed storage (AWS files, etc.)
//  3. Returns error if credentials are not found, expired, or invalid
//
// This method does NOT trigger any authentication flows or prompts.
func (m *manager) GetCachedCredentials(ctx context.Context, identityName string) (*types.WhoamiInfo, error) {
	defer perf.Track(nil, "auth.Manager.GetCachedCredentials")()

	// Resolve identity name case-insensitively
	resolvedName, found := m.resolveIdentityName(identityName)
	if !found {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrIdentityNotFound, fmt.Sprintf(backtickedFmt, identityName))
	}
	// Use the resolved lowercase name for internal lookups
	identityName = resolvedName

	if err := m.enforceAuthPolicy(ctx, identityName, nil); err != nil {
		return nil, err
	}

	// The current source must be evaluated before any credential can be reused.
	if m.RequiresFreshAuthentication(identityName) {
		return nil, fmt.Errorf("%w: identity %q requires fresh authentication", errUtils.ErrNoCredentialsFound, identityName)
	}
	// Retrieve credentials with automatic fallback from keyring to identity storage.
	creds, err := m.loadCredentialsWithFallback(ctx, identityName)
	if err != nil {
		// Credentials not found or error occurred.
		providerName := "unknown"
		if prov, provErr := m.identities[identityName].GetProviderName(); provErr == nil {
			providerName = prov
		}
		return nil, fmt.Errorf("%w: identity=%s, provider=%s, credential_store=%s: %w",
			errUtils.ErrNoCredentialsFound,
			identityName,
			providerName,
			m.credentialStore.Type(),
			err)
	}

	// Check if credentials are expired.
	if creds.IsExpired() {
		log.Debug("Cached credentials are expired", logKeyIdentity, identityName)
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrExpiredCredentials, fmt.Sprintf(backtickedFmt, identityName))
	}

	if err := m.checkCredentialHandoff(ctx, identityName, guard.CredentialIdentityDelivery, creds, nil); err != nil {
		return nil, err
	}
	return m.buildWhoamiInfo(identityName, creds), nil
}

// Whoami returns information about the specified identity's credentials.
// First checks for cached credentials via GetCachedCredentials, then falls back
// to chain authentication (using cached provider credentials to derive identity credentials).
// This does NOT trigger interactive authentication flows (no SSO prompts, no credential prompts).
func (m *manager) Whoami(ctx context.Context, identityName string) (*types.WhoamiInfo, error) {
	defer perf.Track(nil, "auth.Manager.Whoami")()

	// First, try to get cached credentials (passive check).
	info, err := m.GetCachedCredentials(ctx, identityName)
	if err == nil || guard.IsCredentialPolicyFailure(err) {
		return info, err
	}

	log.Debug("GetCachedCredentials failed, attempting chain authentication", logKeyIdentity, identityName, "error", err)

	// If cached credentials aren't available, try to authenticate through the chain.
	// This handles cases where provider credentials exist (e.g., in AWS files)
	// and can be used to derive the identity credentials without interactive prompts.
	// Use a non-interactive context to prevent credential prompts during whoami.
	nonInteractiveCtx := types.WithAllowPrompts(ctx, false)
	authInfo, authErr := m.Authenticate(nonInteractiveCtx, identityName)
	if authErr == nil {
		log.Debug("Successfully authenticated through chain", logKeyIdentity, identityName)
		return authInfo, nil
	}

	log.Debug("Chain authentication failed", logKeyIdentity, identityName, "error", authErr)

	// Return the chain authentication error since it contains the most actionable context.
	return nil, authErr
}

// Validate validates the entire auth configuration.
func (m *manager) Validate() error {
	defer perf.Track(nil, "auth.Manager.Validate")()

	if err := m.validator.ValidateAuthConfig(m.config); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrInvalidAuthConfig, err)
	}
	return nil
}

// GetDefaultIdentity returns the name of the default identity, if any.
// If forceSelect is true and terminal is interactive, always shows identity selector.
func (m *manager) GetDefaultIdentity(forceSelect bool) (string, error) {
	defer perf.Track(nil, "auth.Manager.GetDefaultIdentity")()

	// If forceSelect is true, user explicitly requested identity selection.
	if forceSelect {
		// Check if we're in interactive mode (have TTY).
		if !isInteractive() {
			// User requested interactive selection but prompts cannot be shown.
			available := m.ListIdentities()
			sort.Strings(available)
			return "", promptUnavailableBuilder(errUtils.ErrIdentitySelectionRequiresTTY).
				WithHint("Set `ATMOS_IDENTITY=<name>` to choose an identity without passing a flag.").
				WithContext("available_identities", strings.Join(available, ",")).
				Err()
		}
		// We have a TTY - show selector.
		return m.promptForIdentity("Select an identity:", m.ListIdentities())
	}

	// Find all default identities.
	var defaultIdentities []string
	for name, identity := range m.config.Identities {
		if identity.Default {
			defaultIdentities = append(defaultIdentities, name)
		}
	}

	// Handle different scenarios based on number of default identities found.
	switch len(defaultIdentities) {
	case 0:
		// No default identities found.
		if !isInteractive() {
			return "", promptUnavailableBuilder(errUtils.ErrNoDefaultIdentity).
				WithHint("Mark an identity as default with `default: true` in atmos.yaml").
				Err()
		}
		// In interactive mode, prompt user to choose from all identities.
		return m.promptForIdentity("No default identity configured. Please choose an identity:", m.ListIdentities())

	case 1:
		// Exactly one default identity found - use it.
		return defaultIdentities[0], nil

	default:
		// Multiple default identities found.
		if !isInteractive() {
			sort.Strings(defaultIdentities)
			return "", promptUnavailableBuilder(errUtils.ErrMultipleDefaultIdentities).
				WithCausef("%s", fmt.Sprintf(backtickedFmt, defaultIdentities)).
				WithExplanationf("Identities marked `default: true`: %s. Without a terminal Atmos cannot ask which one to use, and silently falling back to the AWS SDK default credential chain could target the wrong account.", strings.Join(defaultIdentities, ", ")).
				WithHint("Set `ATMOS_IDENTITY=<name>` to choose one, or remove `default: true` from all but one identity. A component-level default overrides a stack-level default; two defaults at the same level conflict.").
				Err()
		}
		// In interactive mode, prompt user to choose from default identities.
		return m.promptForIdentity("Multiple default identities found. Please choose one:", defaultIdentities)
	}
}

// promptUnavailableBuilder starts an error for a flow that needs an interactive identity
// selector when none can be shown. The selector reads stdin and draws on stderr, so it needs
// both to be terminals; otherwise it would hang invisibly (for example when a parent process
// such as the AWS CLI captures stderr).
func promptUnavailableBuilder(sentinel error) *errUtils.ErrorBuilder {
	return errUtils.Build(sentinel).
		WithExplanation("An interactive identity prompt is needed, but this session cannot show one (it requires stdin and stderr to be terminals outside CI)").
		WithHint("Pass `--identity=<name>` to choose an identity without a prompt").
		WithHint("To authenticate interactively, run `atmos auth login --identity=<name>` in a terminal")
}

// promptForIdentity prompts the user to select an identity from the given list.
func (m *manager) promptForIdentity(message string, identities []string) (string, error) {
	if len(identities) == 0 {
		return "", errUtils.ErrNoIdentitiesAvailable
	}

	// Sort identities alphabetically for consistent ordering.
	sortedIdentities := make([]string, len(identities))
	copy(sortedIdentities, identities)
	sort.Strings(sortedIdentities)

	var selectedIdentity string

	// Create custom keymap that adds ESC to quit keys.
	keyMap := huh.NewDefaultKeyMap()
	keyMap.Quit = key.NewBinding(
		key.WithKeys("ctrl+c", "esc"),
		key.WithHelp("ctrl+c/esc", "quit"),
	)

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(message).
				Description("Press ctrl+c or esc to exit").
				Options(huh.NewOptions(sortedIdentities...)...).
				Value(&selectedIdentity),
		),
	).WithKeyMap(keyMap)

	if err := form.Run(); err != nil {
		// Check if user aborted (Ctrl+C, ESC, etc.).
		if errors.Is(err, huh.ErrUserAborted) {
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrUnsupportedInputType, err)
	}

	// Echo the choice: the huh form clears itself on submit, so without this the
	// user never sees which identity they picked. Goes to stderr (UI channel) so
	// it never corrupts machine-readable stdout (e.g. `atmos auth env`).
	ui.Success(fmt.Sprintf("Selected identity: %s", selectedIdentity))

	return selectedIdentity, nil
}

// ListIdentities returns all available identity names with their original case.
// Uses IdentityCaseMap to preserve the original case from YAML config,
// working around Viper's lowercase conversion of map keys.
func (m *manager) ListIdentities() []string {
	defer perf.Track(nil, "auth.Manager.ListIdentities")()

	var names []string
	for lowercaseName := range m.config.Identities {
		// Use original case from IdentityCaseMap if available, otherwise use lowercase.
		if m.config.IdentityCaseMap != nil {
			if originalName, exists := m.config.IdentityCaseMap[lowercaseName]; exists {
				names = append(names, originalName)
				continue
			}
		}
		// Fallback to lowercase name if case map not available.
		names = append(names, lowercaseName)
	}
	return names
}

// ListProviders returns all available provider names.
func (m *manager) ListProviders() []string {
	defer perf.Track(nil, "auth.Manager.ListProviders")()

	var names []string
	for name := range m.config.Providers {
		names = append(names, name)
	}
	return names
}

// initializeProviders creates provider instances from configuration.
func (m *manager) initializeProviders() error {
	//nolint:gocritic // rangeValCopy: map stores structs; address of map element can't be taken. Passing a copy to the registry is intended.
	for name, providerConfig := range m.config.Providers {
		provider, err := authregistry.NewProvider(name, &providerConfig)
		if err != nil {
			return fmt.Errorf("%w: provider=%s: %w", errUtils.ErrInvalidProviderConfig, name, err)
		}
		m.providers[name] = provider
	}
	return nil
}

// initializeIdentities creates identity instances from configuration.
// Note: realm is propagated to all identities centrally after this method
// returns (in NewAuthManager), using the fully-computed m.realm.Value.
// Identity implementations receive the computed realm as-is. Empty realm means
// legacy path behavior with no realm subdirectory.
func (m *manager) initializeIdentities() error {
	for name, identityConfig := range m.config.Identities {
		// Check for unconfigured identities (empty kind) before invoking the registered constructor.
		// This produces a clear, actionable error instead of the confusing "unsupported identity kind: ".
		if identityConfig.Kind == "" {
			builder := errUtils.Build(errUtils.ErrInvalidIdentityConfig).
				WithContext("identity", name)

			if m.stackInfo != nil && len(m.stackInfo.ProfilesFromArg) > 0 {
				profileNames := strings.Join(m.stackInfo.ProfilesFromArg, ", ")
				builder = builder.
					WithExplanationf("Identity %q is not configured in the `%s` profile.", name, profileNames).
					WithHint("Switch to a profile that includes this identity")
			} else {
				builder = builder.
					WithExplanationf("Identity %q is not configured. Did you forget to specify a profile?", name)
			}

			err := builder.
				WithHint("Run `atmos profile list` to see available profiles").
				WithExitCode(1).Err()
			return err
		}

		identity, err := authregistry.NewIdentity(name, &identityConfig)
		if err != nil {
			return fmt.Errorf("%w: identity=%s: %w", errUtils.ErrInvalidIdentityConfig, name, err)
		}
		m.identities[name] = identity
	}
	return nil
}

// getProviderForIdentity returns the provider name for the given identity.
// Uses the identity's GetProviderName() method to eliminate complex conditionals.
func (m *manager) getProviderForIdentity(identityName string) string {
	// First try to find by identity name.
	if identity, exists := m.identities[identityName]; exists {
		providerName, err := identity.GetProviderName()
		if err != nil {
			log.Debug("Failed to get provider name for identity", logKeyIdentity, identityName, "error", err)
			return ""
		}
		return providerName
	}

	// If not found by name, try to find by alias.
	for name, identity := range m.identities {
		if m.config.Identities[name].Alias == identityName {
			providerName, err := identity.GetProviderName()
			if err != nil {
				log.Debug("Failed to get provider name for identity alias", logKeyIdentity, identityName, "actualName", name, "error", err)
				return ""
			}
			return providerName
		}
	}

	return ""
}

// GetProviderForIdentity returns the provider name for the given identity.
// Recursively resolves through identity chains to find the root provider.
func (m *manager) GetProviderForIdentity(identityName string) string {
	defer perf.Track(nil, "auth.Manager.GetProviderForIdentity")()

	identityName = m.canonicalIdentityName(identityName)
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil || len(chain) == 0 {
		return ""
	}
	// A standalone identity forms a single-element chain whose root is the identity
	// itself; some standalone kinds (aws/user) report a synthetic provider name instead.
	if len(chain) == 1 {
		if identity, exists := m.config.Identities[chain[0]]; exists {
			if name, ok := types.StandaloneProviderName(identity.Kind); ok {
				return name
			}
		}
	}
	return chain[0]
}

// GetFilesDisplayPath returns the display path for credential files for a provider.
// Returns the configured path if set, otherwise a default path.
func (m *manager) GetFilesDisplayPath(providerName string) string {
	defer perf.Track(nil, "auth.Manager.GetFilesDisplayPath")()

	// Get provider instance.
	provider, exists := m.providers[providerName]
	if !exists {
		// Default path if provider not found (XDG base directory).
		return "~/.config/atmos"
	}

	// Delegate to provider to get display path.
	return provider.GetFilesDisplayPath()
}

// GetProviderKindForIdentity returns the provider kind for the given identity. By building the authentication chain and getting the root provider's kind.
func (m *manager) GetProviderKindForIdentity(identityName string) (string, error) {
	defer perf.Track(nil, "auth.Manager.GetProviderKindForIdentity")()

	// Build the complete authentication chain. Errors are returned, not printed: the caller
	// renders them once.
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil {
		return "", fmt.Errorf("failed to get provider kind for identity %q: %w", identityName, err)
	}

	if len(chain) == 0 {
		return "", fmt.Errorf("%w: empty chain", errUtils.ErrInvalidAuthConfig)
	}

	// The first element in the chain is the root provider name.
	providerName := chain[0]

	// Look up the provider configuration and return its kind.
	if provider, exists := m.config.Providers[providerName]; exists {
		return provider.Kind, nil
	}

	if identity, exists := m.config.Identities[providerName]; exists {
		return identity.Kind, nil
	}

	return "", fmt.Errorf("%w: provider %q not found in configuration", errUtils.ErrInvalidAuthConfig, providerName)
}

// ensureIdentityHasManager ensures the identity has the authentication chain context.
// This is needed when using cached credentials where the chain was not built in this session.
// Building the chain and setting manager reference allows identity to resolve the root provider.
func (m *manager) ensureIdentityHasManager(identityName string) error {
	// If we don't have config, we can't build the chain - skip this step.
	// This happens in unit tests where manager is created without full config.
	if m.config == nil {
		return nil
	}

	// If chain is already built for this identity, we're good.
	if len(m.chain) > 0 && m.chain[len(m.chain)-1] == identityName {
		// Chain exists - still need to ensure identity has manager reference.
		// Call PostAuthenticate with minimal params to set manager field.
		return m.setIdentityManager(identityName)
	}

	// If chain exists, check if the requested identity is part of it.
	// If the identity is in the chain, we can reuse it. Otherwise, rebuild.
	if len(m.chain) > 0 {
		// Check if identityName is present in the existing chain.
		identityInChain := false
		for _, chainIdentity := range m.chain {
			if chainIdentity == identityName {
				identityInChain = true
				break
			}
		}

		if identityInChain {
			// Identity is in the existing chain - set manager reference.
			// This happens when loading cached credentials for an intermediate identity
			// (e.g., permission set) while authenticating a target identity (e.g., assume role).
			return m.setIdentityManager(identityName)
		}

		// Identity is NOT in the existing chain - must rebuild for this identity.
		// Clear the stale chain and fall through to rebuild.
		m.chain = nil
	}

	// Build the authentication chain so GetProviderForIdentity() can resolve the root provider.
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil {
		return fmt.Errorf("failed to build authentication chain: %w", err)
	}

	// Store the chain in the manager so GetProviderForIdentity() can use it.
	m.chain = chain

	// Set manager reference on the identity.
	return m.setIdentityManager(identityName)
}

// setIdentityManager sets the manager reference on AWS identities.
// This allows the identity to use manager.GetProviderForIdentity() to resolve the root provider.
// For AWS permission set and assume role identities, we can set the manager field directly.
func (m *manager) setIdentityManager(identityName string) error {
	identity, exists := m.identities[identityName]
	if !exists {
		return nil // Identity not found, skip
	}

	// Get root provider name from the chain.
	if len(m.chain) == 0 {
		return errUtils.ErrAuthenticationChainNotBuilt
	}
	rootProviderName := m.chain[0]

	// Type assert to AWS permission set identity and set manager directly.
	// This is safe because we're only dealing with permission set identities here.
	type awsIdentityWithManager interface {
		SetManagerAndProvider(types.AuthManager, string)
	}

	if awsIdentity, ok := identity.(awsIdentityWithManager); ok {
		awsIdentity.SetManagerAndProvider(m, rootProviderName)
	}

	// If identity doesn't implement SetManagerAndProvider, that's OK - it may not need it.
	return nil
}

// GetIdentities returns the map of identities.
func (m *manager) GetIdentities() map[string]schema.Identity {
	return m.config.Identities
}

// GetProviders returns the map of providers.
func (m *manager) GetProviders() map[string]schema.Provider {
	return m.config.Providers
}

// GetConfig returns the config.
func (m *manager) GetConfig() *schema.ConfigAndStacksInfo {
	return m.stackInfo
}

// ResolvePrincipalSetting traverses the identity chain and returns the first
// non-empty value for the given key in Principal configuration.
// The chain is traversed from the target identity backwards through parent identities.
// This is a provider-agnostic mechanism for inheriting settings through the chain.
func (m *manager) ResolvePrincipalSetting(identityName, key string) (interface{}, bool) {
	defer perf.Track(nil, "auth.Manager.ResolvePrincipalSetting")()

	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil || len(chain) == 0 {
		return nil, false
	}

	// Walk chain backwards: current identity → parents (skip index 0 which is provider).
	for i := len(chain) - 1; i >= 1; i-- {
		identity, exists := m.config.Identities[chain[i]]
		if !exists {
			continue
		}
		val, ok := identity.Principal[key]
		if !ok || val == nil {
			continue
		}
		// Use type assertion to safely handle string values.
		// For strings, skip empty values to allow inheritance from parent.
		// For non-string types (maps, etc.), any non-nil value is valid.
		if s, isString := val.(string); isString {
			if s == "" {
				continue
			}
			return s, true
		}
		return val, true
	}
	return nil, false
}

// ResolveProviderConfig returns the provider configuration at the root of
// the identity's authentication chain.
// This allows identities to access provider-level settings without knowing
// the specific provider name.
func (m *manager) ResolveProviderConfig(identityName string) (*schema.Provider, bool) {
	defer perf.Track(nil, "auth.Manager.ResolveProviderConfig")()

	providerName := m.GetProviderForIdentity(identityName)
	if providerName == "" {
		return nil, false
	}
	if provider, exists := m.config.Providers[providerName]; exists {
		return &provider, true
	}
	return nil, false
}
