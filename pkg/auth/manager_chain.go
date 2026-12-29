package auth

import (
	"context"
	"fmt"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Log keys used by chain and logout operations. Defined here rather than in the shared
// block in manager.go to keep that file untouched by this change.
const (
	// The logKeyExpirationChain key carries expiration values in chain operations.
	logKeyExpirationChain = "expiration"
	logKeyChain           = "chain"
	logKeyIdentityStep    = "identityStep"
	logKeyRealm           = "realm"
	logKeyName            = "name"
)

// processCredentialCache is a process-level in-memory cache for authenticated credentials.
// Unlike keyring/file caches which persist across processes and may contain stale data,
// this cache only holds credentials authenticated during the current process, so they are
// guaranteed to be correct. This avoids redundant AssumeRole API calls when multiple
// components in the same command share the same authentication chain (e.g., during
// `atmos describe affected` which resolves many `!terraform.state` YAML functions).
var processCredentialCache sync.Map // key: "realm:chain#config-fingerprint" string (see chainCacheKey), value: *processCachedCreds

// processCachedCreds holds credentials cached in-memory for the current process.
type processCachedCreds struct {
	credentials types.ICredentials
	// delivered is set once the target identity's post-authentication (for example the profile
	// write) has completed for these credentials. Passive lookups only serve delivered entries,
	// so another manager never sees a session as ready while its publication is still pending.
	delivered bool
	// failedDelivery, when set, marks this entry as the placeholder left by a manager whose
	// post-authentication failed for that original entry. Neither passive nor active lookups
	// serve it. It lets another manager that delivered the same entry restore the session, while
	// a logout, which deletes the key, leaves nothing that a pre-logout publisher can restore.
	failedDelivery *processCachedCreds
}

// resetProcessCredentialCache clears the process-level credential cache.
// This is intended for use in tests to ensure isolation between test cases.
func resetProcessCredentialCache() {
	processCredentialCache.Range(func(key, _ any) bool {
		processCredentialCache.Delete(key)
		return true
	})
}

// authenticateChain performs credential chain authentication with bottom-up validation.
func (m *manager) authenticateChain(ctx context.Context, identityName string) (types.ICredentials, error) {
	if err := m.enforceAuthPolicy(ctx, identityName, m.chain); err != nil {
		return nil, err
	}
	// Fast path: check process-level in-memory cache.
	// Credentials authenticated during this process are guaranteed correct, unlike
	// keyring/file caches which may hold stale data from previous runs.
	//
	// A direct standalone chain (a single identity that owns its credentials, such as
	// aws/credential-process) bypasses this cache: helper credentials may carry no expiration,
	// so isCredentialValid would treat them as valid and skip the helper for the whole process.
	// Multi-step chains still cache their final downstream credentials.
	//
	// The key includes a fingerprint of each step's effective configuration; a chain whose
	// configuration cannot be fingerprinted (empty key) also bypasses the cache.
	cacheKey := m.chainCacheKey()
	skipProcessCache := m.chainSkipsProcessCache(cacheKey)
	m.lastChainEntry = nil
	if !skipProcessCache {
		if cached := m.cachedChainCredentials(cacheKey); cached != nil {
			return cached, nil
		}
	}

	// Validate every identity in the chain before authenticating any step. Authentication starts
	// at the root, so a misconfigured later identity would otherwise be reported only after the
	// earlier steps already ran (for example after an upstream credential_process helper executed).
	if err := m.validateChainIdentities(); err != nil {
		return nil, err
	}

	// Step 1: Bottom-up validation - check cached credentials from target to root.
	validFromIndex := m.findFirstValidCachedCredentials()

	if validFromIndex != -1 {
		log.Debug("Found valid cached credentials", "validFromIndex", validFromIndex, "chainStep", m.getChainStepName(validFromIndex))
	}

	// Step 2: Selective re-authentication from first invalid point down to target.
	// CRITICAL: Always re-authenticate through the full chain, even if the target identity
	// has cached credentials. This ensures assume-role identities perform the actual
	// AssumeRole API call rather than using potentially incorrect cached credentials
	// (e.g., permission set creds incorrectly cached as assume-role creds).
	creds, err := m.authenticateFromIndex(ctx, validFromIndex)
	if err != nil {
		return nil, err
	}

	// Ambient identities return nil credentials by design. Do not cache them:
	// authentication is a no-op, and a later cache hit must not dereference nil.
	if creds != nil && !skipProcessCache {
		entry := &processCachedCreds{credentials: creds}
		processCredentialCache.Store(cacheKey, entry)
		m.lastChainEntry = entry
	}

	return creds, nil
}

// chainSkipsProcessCache reports whether the current chain must bypass the process credential cache.
func (m *manager) chainSkipsProcessCache(cacheKey string) bool {
	return (len(m.chain) == 1 && m.chainRootIsStandalone()) || m.chainRootHasPrivateCache() || cacheKey == ""
}

// processCachedIdentityCredentials passively returns valid credentials this process already
// authenticated for the identity's chain, or nil. It never authenticates and never reads
// persisted storage, so a session stored by another process cannot satisfy it.
// Authentication policy must be enforced before calling this helper.
func (m *manager) processCachedIdentityCredentials(identityName string) types.ICredentials {
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil {
		return nil
	}
	m.chain = chain
	cacheKey := m.chainCacheKey()
	if m.chainSkipsProcessCache(cacheKey) {
		return nil
	}
	// A passive lookup accepts any unexpired session, like the stored-credential path of
	// GetCachedCredentials. The refresh margin of cachedChainCredentials is for callers that can
	// reacquire credentials; a passive caller such as an inherited hook cannot.
	entry, ok := processCredentialCache.Load(cacheKey)
	if !ok {
		return nil
	}
	cached := entry.(*processCachedCreds)
	creds := cached.credentials
	if !cached.delivered || creds == nil || creds.IsExpired() {
		return nil
	}
	return creds
}

// markProcessCacheDelivered records that the chain entry this manager last stored or served
// completed post-authentication. CompareAndSwap replaces only that same entry, so a concurrent
// authentication that stored newer credentials is not marked on their behalf. If another manager
// sharing the entry failed first, it left a failed-delivery placeholder for that entry, which is
// replaced by the delivered session. Once a logout or a newer authentication replaced or removed
// the key, nothing is restored.
func (m *manager) markProcessCacheDelivered() {
	entry := m.lastChainEntry
	key := m.chainCacheKey()
	if entry == nil || key == "" {
		return
	}
	delivered := &processCachedCreds{credentials: entry.credentials, delivered: true}
	if processCredentialCache.CompareAndSwap(key, entry, delivered) {
		return
	}
	current, ok := processCredentialCache.Load(key)
	if !ok {
		return
	}
	if placeholder := current.(*processCachedCreds); placeholder.failedDelivery == entry {
		processCredentialCache.CompareAndSwap(key, placeholder, delivered)
	}
}

// discardUndeliveredChainEntry withdraws the chain entry this manager last stored or served after
// its post-authentication failed. It replaces only that same entry and only while it is
// undelivered, so another manager's successful delivery, or a newer entry, stays in the process
// cache. The replacement is a failed-delivery placeholder that no lookup serves.
func (m *manager) discardUndeliveredChainEntry() {
	entry := m.lastChainEntry
	key := m.chainCacheKey()
	if entry == nil || entry.delivered || key == "" {
		return
	}
	processCredentialCache.CompareAndSwap(key, entry, &processCachedCreds{failedDelivery: entry})
}

// forgetProcessCachedIdentity removes the process cache entry of the identity's own chain. The
// manager's current chain is restored, so logout does not change which chain later calls use.
func (m *manager) forgetProcessCachedIdentity(identityName string) {
	chain, err := m.buildAuthenticationChain(identityName)
	if err != nil {
		return
	}
	previous := m.chain
	m.chain = chain
	if key := m.chainCacheKey(); key != "" {
		processCredentialCache.Delete(key)
	}
	m.chain = previous
}

// cachedChainCredentials returns a valid process cache entry and removes expired ones.
// Authentication policy must be enforced before calling this helper.
func (m *manager) cachedChainCredentials(key string) types.ICredentials {
	entry, ok := processCredentialCache.Load(key)
	if !ok {
		return nil
	}
	cached := entry.(*processCachedCreds)
	if cached.failedDelivery != nil {
		return nil
	}
	creds := cached.credentials
	if valid, _ := m.isCredentialValid("process-cache", creds); valid {
		log.Debug("Using process-cached credentials for chain", logKeyChain, m.chain)
		m.lastChainEntry = cached
		return creds
	}
	// A session inside the refresh margin but not yet expired stays cached: passive consumers such
	// as inherited hooks may still use it until a successful re-authentication replaces it.
	if creds == nil || creds.IsExpired() {
		processCredentialCache.CompareAndDelete(key, cached)
	}
	log.Debug("Process-cached credentials expired or near expiry, re-authenticating", logKeyChain, m.chain)
	return nil
}

// purgeCachedCredentials removes any persisted keyring entry for the given chain step.
// Used for ambient chains, where a persisted entry can only be stale data written by an
// older Atmos version — deleting it makes existing installations self-healing instead of
// requiring `atmos auth logout --keychain --force`. Best-effort: a missing entry is the
// expected case and is logged at debug level.
func (m *manager) purgeCachedCredentials(name string) {
	if m.credentialStore == nil {
		return
	}
	if err := m.credentialStore.Delete(name, m.realm.Value); err != nil {
		log.Debug("No ambient keyring entry to purge", logKeyName, name, logKeyRealm, m.realm.Value)
	} else {
		log.Debug("Purged stale ambient keyring entry", logKeyName, name, logKeyRealm, m.realm.Value)
	}
	// Also purge the legacy (pre-realm) entry so upgrades from older layouts self-heal.
	// A legacy key that another realm's entry can share is never deleted (see #3720).
	if m.realm.Value != "" && credentials.EmptyRealmKeyIsUnambiguous(name) {
		if err := m.credentialStore.Delete(name, ""); err != nil {
			log.Debug("No legacy ambient keyring entry to purge", logKeyName, name)
		} else {
			log.Debug("Purged stale legacy ambient keyring entry", logKeyName, name)
		}
	}
}

// findFirstValidCachedCredentials checks cached credentials from bottom to top of chain.
// Returns the index of the first valid cached credentials, or -1 if none found.
func (m *manager) findFirstValidCachedCredentials() int {
	// Ambient chains must always re-resolve from the environment. Returning -1 forces
	// authentication to start at the provider so a changed ambient principal (e.g. a new
	// `gcloud auth application-default login`) is picked up on the very next login.
	if m.chainRootIsAmbient() || m.chainRootHasPrivateCache() {
		log.Debug("Skipping cached credentials for externally managed chain", logKeyChain, m.chain, logKeyProvider, m.chain[0])
		return -1
	}

	// Check from target identity (bottom) up to the root (top). A standalone root is never a
	// reusable starting point, so the scan stops before it.
	lowestIndex := 0
	if m.chainRootIsStandalone() {
		lowestIndex = 1
		log.Debug("Not scanning cached credentials of standalone chain root", logKeyChain, m.chain, logKeyIdentity, m.chain[0])
	}

	for i := len(m.chain) - 1; i >= lowestIndex; i-- {
		identityName := m.chain[i]
		log.Debug("Checking cached credentials", logKeyChainIndex, i, identityNameKey, identityName)

		// Retrieve credentials with automatic keyring → identity storage fallback. Intermediate
		// steps are refused when they were cached for a different configuration (#3720).
		cachedCreds, err := m.loadChainStepCredentials(context.Background(), m.chain, i)
		if err != nil {
			log.Debug("Failed to retrieve credentials", logKeyChainIndex, i, identityNameKey, identityName, "error", err)
			continue
		}

		// Validate credentials are eligible for chain reuse and are not expired.
		valid, expTime := m.isChainCredentialValid(identityName, cachedCreds)
		if valid {
			if expTime != nil {
				log.Debug("Found valid cached credentials", logKeyChainIndex, i, identityNameKey, identityName, logKeyExpirationChain, *expTime)
			} else {
				// Credentials without expiration (API keys, long-lived tokens, etc.).
				log.Debug("Found valid cached credentials", logKeyChainIndex, i, identityNameKey, identityName, logKeyExpirationChain, "none")
			}

			// Skip cached credentials at the target (last) identity in the chain.
			// The cached output of the last step cannot be used as input to any further step
			// because there are no further steps. fetchCachedCredentials would advance the
			// startIndex past the end of the chain, causing authenticateIdentityChain's loop
			// to never execute — returning stale/incorrect cached credentials without
			// performing the actual AssumeRole (or equivalent) API call.
			// Instead, continue scanning earlier in the chain for a valid cache point
			// whose output CAN feed into the identity chain for re-authentication.
			if i == len(m.chain)-1 {
				log.Debug("Skipping cached target identity credentials to force re-authentication",
					logKeyChainIndex, i, identityNameKey, identityName)
				continue
			}

			return i
		}

		// Credentials exist but are expired or expiring too soon - log and continue to next in chain.
		if expTime != nil {
			timeUntilExpiry := time.Until(*expTime)
			if timeUntilExpiry <= 0 {
				log.Debug("Skipping expired credentials in chain",
					logKeyChainIndex, i,
					identityNameKey, identityName,
					logKeyExpirationChain, *expTime,
					"expired_ago", -timeUntilExpiry)
			} else {
				log.Debug("Skipping credentials expiring too soon in chain (within safety buffer)",
					logKeyChainIndex, i,
					identityNameKey, identityName,
					logKeyExpirationChain, *expTime,
					"time_until_expiry", timeUntilExpiry,
					"required_buffer", minCredentialValidityBuffer)
			}
		} else {
			// Credentials may be unsuitable as chain input even without an expiration.
			log.Debug("Credentials are invalid", logKeyChainIndex, i, identityNameKey, identityName)
		}
	}
	return -1 // No valid cached credentials found
}

// isCredentialValid checks if the cached credentials are valid and not expired.
// Returns whether the credentials are valid and, if AWS expiration is present and valid, the parsed expiration time.
func (m *manager) isCredentialValid(identityName string, cachedCreds types.ICredentials) (bool, *time.Time) {
	// Guard against a nil ICredentials interface. Generic ambient identities
	// (`kind: ambient`) return (nil, nil) from Authenticate by design — they
	// do not manage credentials. Calling GetExpiration on a nil interface
	// would panic, so treat nil as "not valid for cache reuse" and let the
	// caller fall through to re-authentication. The ambient re-auth path is
	// a no-op, so this is cheap.
	if cachedCreds == nil {
		log.Debug("Cached credentials are nil; treating as invalid", logKeyIdentity, identityName)
		return false, nil
	}
	// Check expiration from the credentials object itself, not the keyring.
	// This allows us to validate credentials loaded from any source (keyring, files, etc.).
	if expTime, err := cachedCreds.GetExpiration(); err == nil && expTime != nil {
		if expTime.After(time.Now().Add(minCredentialValidityBuffer)) {
			return true, expTime
		}
		// Expiration exists but is too close or already expired -> treat as invalid for long-running operations.
		timeUntilExpiry := time.Until(*expTime)
		if timeUntilExpiry <= 0 {
			log.Debug("Credentials are expired",
				logKeyIdentity, identityName,
				logKeyExpiration, expTime,
				"expired_ago", -timeUntilExpiry)
		} else {
			log.Debug("Credentials expiring too soon for safe use in long-running operations",
				logKeyIdentity, identityName,
				logKeyExpiration, expTime,
				"time_until_expiry", timeUntilExpiry,
				"required_buffer", minCredentialValidityBuffer,
				"recommendation", "re-authenticate to ensure operation completes successfully")
		}
		return false, expTime
	}
	// Non-expiring credentials (no expiration info) -> assume valid.
	return true, nil
}

// authenticateFromIndex performs authentication starting from the given index in the chain.
func (m *manager) authenticateFromIndex(ctx context.Context, startIndex int) (types.ICredentials, error) {
	// A standalone identity can be the target itself or the root of a longer chain.
	// Preserve direct authentication for a standalone target; longer chains dispatch
	// their root through the same interface when no reusable credentials are available.
	if len(m.chain) == 1 {
		if standalone, ok := m.identities[m.chain[0]].(types.StandaloneIdentity); ok && standalone.IsStandalone() {
			return standalone.AuthenticateStandalone(ctx)
		}
	}

	// Handle regular provider-based authentication chains.
	return m.authenticateProviderChain(ctx, startIndex)
}

// authenticateProviderChain handles chains rooted at a provider or standalone identity.
func (m *manager) authenticateProviderChain(ctx context.Context, startIndex int) (types.ICredentials, error) {
	var currentCreds types.ICredentials
	var err error

	// Determine actual starting point for authentication.
	// When startIndex is -1 (no valid cached credentials), this returns 0 (start from root).
	// When startIndex is >= 0, this returns the same index (valid cached credentials exist).
	actualStartIndex := m.determineStartingIndex(startIndex)

	// Retrieve cached credentials if starting from a cached point.
	// Important: Only fetch cached credentials if we had valid ones (startIndex >= 0).
	// If startIndex was -1 (no valid cached creds), actualStartIndex becomes 0 but we should NOT
	// fetch cached credentials - we should start fresh from root authentication.
	if startIndex >= 0 && actualStartIndex >= 0 {
		currentCreds, actualStartIndex = m.fetchCachedCredentials(actualStartIndex)
	}

	// Step 1: Authenticate the root if no reusable cached credentials are available.
	if actualStartIndex == 0 {
		currentCreds, err = m.authenticateChainRoot(ctx)
		if err != nil {
			return nil, err
		}
		actualStartIndex = 1
	}

	// Step 2: Authenticate through identity chain.
	return m.authenticateIdentityChain(ctx, actualStartIndex, currentCreds)
}

func (m *manager) fetchCachedCredentials(startIndex int) (types.ICredentials, int) {
	// Guard against nil credential store (can happen in unit tests).
	if m.credentialStore == nil {
		log.Debug("No credential store available, starting from chain root")
		return nil, 0
	}

	currentCreds, err := m.getChainCredentials(m.chain, startIndex)
	if err != nil {
		log.Debug("Failed to retrieve cached credentials, starting from chain root", "error", err)
		return nil, 0
	}
	// Storage may have changed since cache discovery, including a session expiring
	// and falling back to long-lived user keys. Revalidate before skipping this step.
	if valid, _ := m.isChainCredentialValid(m.chain[startIndex], currentCreds); !valid {
		log.Debug("Cached credentials no longer reusable, starting from chain root")
		return nil, 0
	}
	// Return cached credentials as OUTPUT of step at startIndex, so authentication
	// continues from the NEXT step (startIndex + 1). The cached credentials become
	// the input to the next identity in the chain.
	// Example: If permission set creds are cached at index 1, return them with startIndex=2
	// so the assume-role identity at index 2 uses the permission set creds as input.
	return currentCreds, startIndex + 1
}

// determineStartingIndex determines where to start authentication based on cached credentials.
func (m *manager) determineStartingIndex(startIndex int) int {
	if startIndex == -1 {
		return 0 // Start from chain root if no valid cached credentials.
	}
	return startIndex
}

// getChainCredentials retrieves cached credentials from the specified starting point.
func (m *manager) getChainCredentials(chain []string, startIndex int) (types.ICredentials, error) {
	identityName := chain[startIndex]
	creds, err := m.loadChainStepCredentials(context.Background(), chain, startIndex)
	if err != nil {
		return nil, err
	}

	log.Debug("Starting authentication from cached credentials", "startIndex", startIndex, logKeyIdentity, identityName)
	return creds, nil
}

// authenticateWithProvider handles provider authentication.
func (m *manager) authenticateWithProvider(ctx context.Context, providerName string) (types.ICredentials, error) {
	provider, exists := m.providers[providerName]
	if !exists {
		wrappedErr := fmt.Errorf("provider %q not registered: %w", providerName, errUtils.ErrInvalidAuthConfig)
		return nil, wrappedErr
	}

	log.Debug("Authenticating with provider", "provider", providerName)
	credentials, err := provider.Authenticate(ctx)
	if err != nil {
		return nil, errUtils.WrapAuthenticationFailed(err, "provider %q", providerName)
	}

	// Cache provider credentials, but skip session tokens and ambient providers.
	// Session tokens are temporary and should not overwrite long-lived credentials.
	// Ambient providers (gcp/adc, azure/cli, the OIDC providers) resolve the active
	// principal from the environment on every call; persisting their token would make the
	// next login replay that principal even after the ambient credentials change.
	switch {
	case types.UsesPrivateCredentialCache(provider):
		m.purgeCachedCredentials(providerName)
	case types.ProviderIsAmbient(provider):
		log.Debug("Skipping keyring cache for ambient provider credentials", logKeyProvider, providerName)
		m.purgeCachedCredentials(providerName)
	case isSessionToken(credentials):
		log.Debug("Skipping keyring cache for session token provider credentials", logKeyProvider, providerName)
	default:
		if err := m.storeChainStepCredentials([]string{providerName}, 0, credentials); err != nil {
			log.Debug("Failed to cache provider credentials", "error", err)
		} else {
			log.Debug("Cached provider credentials", "providerName", providerName)
		}
	}

	// Run provisioning if provider supports it (non-fatal).
	m.provisionIdentities(ctx, providerName, provider, credentials)

	log.Debug("Provider authenticated", "provider", providerName)
	return credentials, nil
}

// provisionIdentities runs identity provisioning if the provider supports it.
// This is a non-fatal operation - failures are logged but don't block authentication.
func (m *manager) provisionIdentities(ctx context.Context, providerName string, provider types.Provider, credentials types.ICredentials) {
	defer perf.Track(nil, "auth.Manager.provisionIdentities")()

	// Set up auth-specific logging and restore on exit.
	defer m.setupAuthLogging()()

	// Check if provider implements the Provisioner interface.
	provisioner, ok := provider.(types.Provisioner)
	if !ok {
		log.Debug("Provider does not support provisioning, skipping", logKeyProvider, providerName)
		return
	}

	// Run provisioning.
	log.Debug("Running identity provisioning", logKeyProvider, providerName)
	result, err := provisioner.ProvisionIdentities(ctx, credentials)
	if err != nil {
		log.Warn("Failed to provision identities, skipping", logKeyProvider, providerName, "error", err)
		return
	}

	// Skip if no identities provisioned.
	if result == nil || len(result.Identities) == 0 {
		log.Debug("No identities provisioned", logKeyProvider, providerName)
		return
	}

	// Guard against nil Counts to prevent panic from incomplete ProvisioningResult implementations.
	accounts := 0
	roles := 0
	if result.Metadata.Counts != nil {
		accounts = result.Metadata.Counts.Accounts
		roles = result.Metadata.Counts.Roles
	}

	log.Debug("Provisioned identities from provider",
		logKeyProvider, providerName,
		"accounts", accounts,
		"roles", roles,
		"identities", len(result.Identities))

	// Write provisioned identities to cache.
	if err := m.writeProvisionedIdentities(result); err != nil {
		log.Warn("Failed to write provisioned identities, skipping", logKeyProvider, providerName, "error", err)
		return
	}

	log.Debug("Successfully provisioned and cached identities", logKeyProvider, providerName, "count", len(result.Identities))
}

// setupAuthLogging configures auth-specific logging (prefix and level).
// Returns a cleanup function that restores the original settings.
func (m *manager) setupAuthLogging() func() {
	// Save current state.
	currentLevel := log.GetLevel()

	// Set auth prefix.
	log.SetPrefix("atmos-auth")

	// Set auth log level from config if specified.
	if m.config != nil && m.config.Logs.Level != "" {
		if authLogLevel, err := log.ParseLogLevel(m.config.Logs.Level); err == nil {
			// Convert Atmos LogLevel string to charm.Level.
			switch authLogLevel {
			case log.LogLevelTrace:
				log.SetLevel(log.TraceLevel)
			case log.LogLevelDebug:
				log.SetLevel(log.DebugLevel)
			case log.LogLevelInfo:
				log.SetLevel(log.InfoLevel)
			case log.LogLevelWarning:
				log.SetLevel(log.WarnLevel)
			case log.LogLevelError:
				log.SetLevel(log.ErrorLevel)
			case log.LogLevelOff:
				log.SetLevel(log.FatalLevel)
			}
		}
	}

	// Return cleanup function.
	return func() {
		log.SetLevel(currentLevel)
		log.SetPrefix("")
	}
}

// writeProvisionedIdentities writes provisioned identities to the cache directory.
func (m *manager) writeProvisionedIdentities(result *types.ProvisioningResult) error {
	defer perf.Track(nil, "auth.Manager.writeProvisionedIdentities")()

	writer, err := types.NewProvisioningWriter()
	if err != nil {
		return fmt.Errorf("failed to create provisioning writer: %w", err)
	}

	filePath, err := writer.Write(result)
	if err != nil {
		return fmt.Errorf("failed to write provisioned identities: %w", err)
	}

	log.Debug("Wrote provisioned identities to cache", "path", filePath)
	return nil
}

// Helper functions for logging.
func (m *manager) getChainStepName(index int) string {
	if index < len(m.chain) {
		return m.chain[index]
	}
	return "unknown"
}

// isSessionToken checks if credentials are temporary session tokens.
// Session tokens are identified by the presence of a SessionToken field.
// These should not be cached in keyring as they overwrite long-lived credentials.
func isSessionToken(creds types.ICredentials) bool {
	if awsCreds, ok := creds.(*types.AWSCredentials); ok {
		return awsCreds.SessionToken != ""
	}
	// Add other credential types as needed.
	return false
}

// authenticateIdentityChain performs sequential authentication through an identity chain.
func (m *manager) authenticateIdentityChain(ctx context.Context, startIndex int, initialCreds types.ICredentials) (types.ICredentials, error) {
	log.Debug("Authenticating identity chain", "chainLength", len(m.chain), "startIndex", startIndex, logKeyChain, m.chain)

	currentCreds := initialCreds

	// Resolved once: every step of an ambient chain is non-cacheable, so this cannot
	// change mid-loop.
	ambientChain := m.chainRootIsAmbient()

	// Step 2: Authenticate through identity chain starting from startIndex.
	for i := startIndex; i < len(m.chain); i++ {
		identityStep := m.chain[i]
		identity, exists := m.identities[identityStep]
		if !exists {
			wrappedErr := fmt.Errorf("%w: identity %q not found in chain step %d", errUtils.ErrInvalidAuthConfig, identityStep, i)
			return nil, wrappedErr
		}

		log.Debug("Authenticating identity step", "step", i, logKeyIdentity, identityStep, "kind", identity.Kind())

		// Each identity receives credentials from the previous step.
		nextCreds, err := identity.Authenticate(ctx, currentCreds)
		if err != nil {
			return nil, errUtils.WrapAuthenticationFailed(err, "identity %q", identityStep)
		}

		currentCreds = nextCreds

		// Cache credentials for this level, but skip session tokens and ambient chains.
		// Session tokens are already persisted to provider-specific storage (e.g., AWS files)
		// and can be loaded via identity.LoadCredentials().
		// Caching session tokens in keyring would overwrite long-lived credentials
		// that are needed for subsequent authentication attempts.
		// Credentials derived from an ambient provider inherit its snapshot of the
		// environment's principal, so persisting them would replay a stale identity for the
		// intermediate steps of a chain just as caching the provider's own token would.
		switch {
		case !types.PersistsCredentialsInKeyring(identity):
			log.Debug("Skipping keyring cache for identity that does not persist credentials", logKeyIdentityStep, identityStep)
			m.purgeCachedCredentials(identityStep)
		case ambientChain:
			log.Debug("Skipping keyring cache for ambient chain", logKeyIdentityStep, identityStep)
			m.purgeCachedCredentials(identityStep)
		case isSessionToken(currentCreds):
			log.Debug("Skipping keyring cache for session tokens", logKeyIdentityStep, identityStep)
		default:
			if err := m.storeChainStepCredentials(m.chain, i, currentCreds); err != nil {
				log.Debug("Failed to cache credentials", logKeyIdentityStep, identityStep, "error", err)
			} else {
				log.Debug("Cached credentials", logKeyIdentityStep, identityStep)
			}
		}

		// The target records its digest after PostAuthenticate (authenticateResolvedIdentity). An
		// intermediate step's own login does not run PostAuthenticate, so record it here, or its
		// persisted credentials would never match a digest and could not be reused.
		if i < len(m.chain)-1 {
			m.recordExternalStepDigest(identityStep, currentCreds)
		}

		log.Debug("Chained identity", "from", m.getChainStepName(i-1), "to", identityStep)
	}

	return currentCreds, nil
}

// buildAuthenticationChain builds the authentication chain from target identity to source provider.
// Returns a slice where [0] is the provider name, [1..n] are identity names in authentication order.
func (m *manager) buildAuthenticationChain(identityName string) ([]string, error) {
	var chain []string
	visited := make(map[string]bool)

	// Recursively build the chain.
	err := m.buildChainRecursive(identityName, &chain, visited)
	if err != nil {
		wrappedErr := fmt.Errorf("failed to build authentication chain for identity %q: %w", identityName, err)
		return nil, wrappedErr
	}

	// Reverse the chain so provider is first, then identities in authentication order.
	for i := 0; i < len(chain)/2; i++ {
		j := len(chain) - 1 - i
		chain[i], chain[j] = chain[j], chain[i]
	}

	return chain, nil
}

// buildChainRecursive recursively builds the authentication chain.
func (m *manager) buildChainRecursive(identityName string, chain *[]string, visited map[string]bool) error {
	// Check for circular dependencies.
	if visited[identityName] {
		return fmt.Errorf("%w: circular dependency detected in identity chain involving %q", errUtils.ErrCircularDependency, identityName)
	}
	visited[identityName] = true

	// Find the identity.
	identity, exists := m.config.Identities[identityName]

	if !exists {
		return fmt.Errorf("%w: identity %q not found", errUtils.ErrInvalidAuthConfig, identityName)
	}

	// Standalone identities don't require via configuration.
	// AWS user, AWS ambient, generic ambient, and emulator-bound identities are all standalone.
	if identity.Via == nil {
		if types.IsStandaloneIdentityKind(identity.Kind) {
			*chain = append(*chain, identityName)
			return nil
		}
		return fmt.Errorf("%w: identity %q has no via configuration", errUtils.ErrInvalidIdentityConfig, identityName)
	}

	// Add current identity to chain.
	*chain = append(*chain, identityName)

	// If this identity points to a provider, add it and stop.
	if identity.Via.Provider != "" {
		*chain = append(*chain, identity.Via.Provider)
		return nil
	}

	// If this identity points to another identity, recurse.
	if identity.Via.Identity != "" {
		return m.buildChainRecursive(identity.Via.Identity, chain, visited)
	}

	return fmt.Errorf("%w: identity %q has invalid via configuration", errUtils.ErrInvalidIdentityConfig, identityName)
}
