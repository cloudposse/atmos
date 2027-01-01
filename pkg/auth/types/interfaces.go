package types

//go:generate go run go.uber.org/mock/mockgen@latest -source=$GOFILE -destination=mock_interfaces.go -package=$GOPACKAGE

import (
	"context"
	"time"

	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Credential store type constants.
const (
	CredentialStoreTypeSystemKeyring = "system-keyring"
	CredentialStoreTypeNoop          = "noop"
	CredentialStoreTypeMemory        = "memory"
	CredentialStoreTypeFile          = "file"
)

// PathType indicates what kind of filesystem entity the path represents.
type PathType string

const (
	// PathTypeFile indicates a single file (e.g., ~/.aws/credentials).
	PathTypeFile PathType = "file"
	// PathTypeDirectory indicates a directory (e.g., ~/.azure/).
	PathTypeDirectory PathType = "directory"
)

// IntegrationOverrides carries per-invocation overrides supplied by CLI flags to
// commands that run a named integration (e.g. `atmos azure aks update-kubeconfig`
// and `atmos aws eks update-kubeconfig`, both with --integration). An empty field
// means "no override; use the integration's configured value". Overrides apply
// only to the single ExecuteIntegration call and never mutate stored config.
type IntegrationOverrides struct {
	// KubeconfigPath overrides spec.cluster.kubeconfig.path for cluster
	// integrations (aws/eks, azure/aks, gcp/gke).
	KubeconfigPath string

	// Alias overrides spec.cluster.alias (the kubeconfig context name) for
	// cluster integrations.
	Alias string
}

// IntegrationOption applies an optional override to an ExecuteIntegration call.
type IntegrationOption func(*IntegrationOverrides)

// WithKubeconfigPath overrides the integration's kubeconfig path for this call.
// It is a no-op when path is empty, so callers can forward an unset flag safely.
func WithKubeconfigPath(path string) IntegrationOption {
	return func(o *IntegrationOverrides) {
		if path != "" {
			o.KubeconfigPath = path
		}
	}
}

// WithAlias overrides the integration's kubeconfig context alias for this call.
// It is a no-op when alias is empty, so callers can forward an unset flag safely.
func WithAlias(alias string) IntegrationOption {
	return func(o *IntegrationOverrides) {
		if alias != "" {
			o.Alias = alias
		}
	}
}

// Path represents a credential file or directory used by the provider/identity.
type Path struct {
	// Location is the filesystem path (may contain ~ for home directory).
	Location string `json:"location"`

	// Type indicates if this is a file or directory.
	Type PathType `json:"type"`

	// Required indicates if path must exist for provider to function.
	// If false, missing paths are optional (provider works without them).
	Required bool `json:"required"`

	// Purpose describes what this path is used for (helps with debugging/logging).
	// Examples: "AWS credentials file", "Azure config directory", "GCP service account key"
	Purpose string `json:"purpose"`

	// Metadata holds optional provider-specific information.
	// Consumers can use this for advanced features without breaking interface.
	// Examples:
	//   - "selinux_label": "system_u:object_r:container_file_t:s0" (future SELinux support)
	//   - "read_only": "true" (hint that path should be read-only)
	//   - "mount_target": "/workspace/.aws" (suggested container path)
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Provider defines the interface that all authentication providers must implement.
type Provider interface {
	// Kind returns the provider kind (e.g., "aws/iam-identity-center").
	Kind() string
	// Name returns the provider name as defined in configuration.
	Name() string
	// PreAuthenticate allows the provider to inspect the authentication chain prior to authentication
	// so that it can set up any provider-specific preferences based on downstream identities (e.g.,
	// preferred role ARN for SAML based on the next identity in the chain).
	// Implementations should be side-effect free beyond local provider state.
	// Providers can access the current chain via manager.GetChain().
	PreAuthenticate(manager AuthManager) error
	// Authenticate performs provider-specific authentication and returns credentials.
	Authenticate(ctx context.Context) (ICredentials, error)

	// Validate validates the provider configuration.
	Validate() error

	// Environment returns environment variables that should be set for this provider.
	Environment() (map[string]string, error)

	// Paths returns credential files/directories used by this provider.
	// Returns empty slice if provider doesn't use filesystem credentials (e.g., GitHub tokens).
	// Consumers decide how to use these paths (mount, copy, delete, etc.).
	Paths() ([]Path, error)

	// PrepareEnvironment prepares environment variables for external processes (Terraform, workflows, etc.).
	// Takes current environment and returns modified environment suitable for the provider's SDK/CLI.
	// Implementations should:
	//   - Clear conflicting credential environment variables
	//   - Set provider-specific configuration (credential files, profiles, regions)
	//   - Return a NEW map without mutating the input
	PrepareEnvironment(ctx context.Context, environ map[string]string) (map[string]string, error)

	// Logout removes provider-specific credential storage (files, cache, etc.).
	// Returns error only if cleanup fails for critical resources.
	// Best-effort: continue cleanup even if individual steps fail.
	Logout(ctx context.Context) error

	// GetFilesDisplayPath returns the display path for credential files.
	// Returns the configured path if set, otherwise a default path.
	// For display purposes only (may use ~ for home directory).
	GetFilesDisplayPath() string

	// SetRealm sets the credential isolation realm for this provider.
	// Called by the auth manager after provider construction to propagate the realm
	// to all providers. The realm is used for credential file paths.
	SetRealm(realm string)
}

// Provisioner is an optional interface that providers can implement
// to auto-provision identities from external sources (e.g., AWS SSO permission sets).
// Provisioning is run after successful provider authentication and is non-fatal.
type Provisioner interface {
	// ProvisionIdentities provisions identities from the external source.
	// Returns provisioned identities and metadata, or error if provisioning fails.
	// Implementations should be non-fatal - errors are logged but don't block authentication.
	ProvisionIdentities(ctx context.Context, creds ICredentials) (*ProvisioningResult, error)
}

// PostAuthenticateParams contains parameters for PostAuthenticate method.
type PostAuthenticateParams struct {
	AuthContext  *schema.AuthContext
	StackInfo    *schema.ConfigAndStacksInfo
	ProviderName string
	IdentityName string
	Credentials  ICredentials
	Manager      AuthManager // Auth manager for resolving provider chains.
	Realm        string      // Credential isolation realm for file storage.
}

// Identity defines the interface that all authentication identities must implement.
type Identity interface {
	// Kind returns the identity kind (e.g., "aws/permission-set").
	Kind() string

	// GetProviderName returns the provider name for this identity.
	// AWS user identities return "aws-user", others return their via.provider.
	GetProviderName() (string, error)

	// Authenticate performs authentication using the provided base credentials.
	Authenticate(ctx context.Context, baseCreds ICredentials) (ICredentials, error)

	// Validate validates the identity configuration.
	Validate() error

	// Environment returns environment variables that should be set for this identity.
	Environment() (map[string]string, error)

	// Paths returns credential files/directories used by this identity.
	// Returns empty slice if identity doesn't use filesystem credentials.
	// Paths are in addition to provider paths (identities can add more files).
	Paths() ([]Path, error)

	// PrepareEnvironment prepares environment variables for external processes (Terraform, workflows, etc.).
	// Takes current environment (already modified by provider's PrepareEnvironment) and returns
	// modified environment with identity-specific overrides.
	// Implementations should:
	//   - Add identity-specific environment variables (e.g., role ARN, session name)
	//   - Override provider defaults if needed
	//   - Return a NEW map without mutating the input
	PrepareEnvironment(ctx context.Context, environ map[string]string) (map[string]string, error)

	// PostAuthenticate is called after successful authentication with the final credentials.
	// It receives both authContext (to populate runtime credentials) and stackInfo (to read
	// stack-level auth configuration overrides and write environment variables).
	PostAuthenticate(ctx context.Context, params *PostAuthenticateParams) error

	// Logout removes identity-specific credential storage.
	// Best-effort: continue cleanup even if individual steps fail.
	Logout(ctx context.Context) error

	// CredentialsExist checks if credentials exist for this identity.
	// Used by whoami when noop keyring is active to verify credentials are present.
	// Returns true if credentials exist (in files, keyring, or other storage).
	CredentialsExist() (bool, error)

	// LoadCredentials loads credentials from identity-managed storage (files, etc.).
	// Used with noop keyring to enable credential validation in whoami.
	// Returns nil, nil if identity doesn't support loading credentials from storage.
	LoadCredentials(ctx context.Context) (ICredentials, error)

	// SetRealm sets the credential isolation realm for this identity.
	// Called by the auth manager after identity construction to propagate the realm
	// to all identities in the authentication chain.
	// The realm is used for all credential storage and file operations.
	SetRealm(realm string)
}

// JustificationConsumer is implemented by identities that record a per-invocation
// justification for a privileged action (for example azure/pim-role, which sends it with a
// PIM activation request). The auth manager uses it to warn when `--justification` /
// `ATMOS_AUTH_JUSTIFICATION` is supplied but no identity in the authentication chain consumes
// it, so an explicitly supplied reason never goes silently unrecorded.
type JustificationConsumer interface {
	// ConsumesJustification reports whether this identity records a supplied justification.
	ConsumesJustification() bool
}

// SessionEnvironmentDeliverer is optionally implemented by identities that can hand their session
// to child processes as environment variables instead of stored credential files (for example an AWS
// identity with `credentials.delivery: env`). Such a session exists only in the process that
// authenticated it, so the auth manager neither reads stored credentials for it nor exposes its
// environment as identity metadata. Identities that do not implement it are file or store backed.
type SessionEnvironmentDeliverer interface {
	// DeliversSessionInEnvironment reports whether the identity's configuration selects
	// environment delivery. An invalid configuration reports false and is left to validation.
	DeliversSessionInEnvironment() bool
}

// AuthManager manages the overall authentication process.
type AuthManager interface {
	// GetCachedCredentials retrieves valid cached credentials for the specified identity.
	// This is a passive check that does not trigger any authentication flows.
	// It checks:
	//   1. Keyring for cached credentials
	//   2. Identity-managed storage (AWS files, etc.)
	// Returns error if credentials are not found, expired, or invalid.
	// Use this when you want to use existing credentials without triggering authentication.
	GetCachedCredentials(ctx context.Context, identityName string) (*WhoamiInfo, error)

	// Authenticate performs full authentication for the specified identity.
	// This may trigger interactive authentication flows (SSO device prompts, etc.).
	// Use this when you want to force fresh authentication (e.g., `auth login` command).
	Authenticate(ctx context.Context, identityName string) (*WhoamiInfo, error)

	// AuthenticateIsolated authenticates identityName on a separate manager that shares
	// this manager's effective configuration, credential store, validator, realm, and
	// stack metadata, but owns its own provider/identity instances, chain, and auth
	// context. The caller's chain, stack info, and auth context are never modified.
	// Used by store/secret identity resolution so a store's identity cannot leak into
	// the component's credentials.
	AuthenticateIsolated(ctx context.Context, identityName string) (*schema.AuthContext, error)

	// AuthenticateProvider performs authentication directly with a provider.
	// This is used for provider-level operations like SSO auto-provisioning where
	// you want to authenticate to a provider without specifying a particular identity.
	// If the provider has auto_provision_identities enabled, this will trigger
	// automatic discovery and provisioning of all available identities.
	// Use this when you want to authenticate to a provider (e.g., `auth login --provider sso-prod`).
	AuthenticateProvider(ctx context.Context, providerName string) (*WhoamiInfo, error)

	// Whoami returns information about the specified identity's credentials.
	// First checks for cached credentials, then falls back to chain authentication
	// (using cached provider credentials to derive identity credentials).
	// This does NOT trigger interactive authentication flows (no SSO prompts).
	// Use this for user-facing "whoami" command and as a fallback check.
	Whoami(ctx context.Context, identityName string) (*WhoamiInfo, error)

	// Validate validates the entire auth configuration.
	Validate() error

	// GetDefaultIdentity returns the name of the default identity, if any.
	//
	// Parameters:
	//   - forceSelect: When true and terminal is interactive, always displays the identity
	//     selector even if a default identity is configured. This allows users to override
	//     the default choice interactively.
	//
	// Returns:
	//   - string: The name of the selected or default identity
	//   - error: An error if no identity is available or selection fails
	//
	// Behavior:
	//   - If forceSelect is true: Displays interactive selector (if terminal supports it)
	//   - If forceSelect is false: Returns configured default identity if available
	//   - If no default and not interactive: Returns error indicating no identity available
	GetDefaultIdentity(forceSelect bool) (string, error)

	// ListIdentities returns all available identity names.
	ListIdentities() []string

	// GetProviderForIdentity returns the root provider name for the given identity.
	// Recursively resolves through identity chains to find the root provider.
	GetProviderForIdentity(identityName string) string

	// GetFilesDisplayPath returns the display path for AWS files for a provider.
	// Returns the configured path if set, otherwise default ~/.aws/atmos.
	GetFilesDisplayPath(providerName string) string

	// GetProviderKindForIdentity returns the provider kind for the given identity.
	GetProviderKindForIdentity(identityName string) (string, error)

	// GetChain returns the most recently constructed authentication chain
	// in the format: [providerName, identity1, identity2, ..., targetIdentity].
	GetChain() []string

	// GetStackInfo returns the current stack info pointer associated with this manager.
	GetStackInfo() *schema.ConfigAndStacksInfo

	// GetRealm returns the computed realm information for this auth manager.
	// The realm provides credential isolation between different repositories.
	GetRealm() realm.RealmInfo

	// CredentialStoreType returns the type of the backing credential store
	// (e.g., "system-keyring", "memory", "file", "noop"). Used to verify that
	// the keyring backend selected from configuration is honored and for
	// diagnostics in commands like `whoami`.
	CredentialStoreType() string

	// ListProviders returns all available provider names.
	ListProviders() []string

	// GetIdentities returns all available identity configurations.
	GetIdentities() map[string]schema.Identity

	// GetProviders returns all available provider configurations.
	GetProviders() map[string]schema.Provider

	// Logout removes credentials for the specified identity and its authentication chain.
	// If deleteKeychain is true, also removes credentials from system keychain.
	// Best-effort: continues cleanup even if individual steps fail.
	Logout(ctx context.Context, identityName string, deleteKeychain bool) error

	// LogoutProvider removes all credentials for the specified provider.
	// If deleteKeychain is true, also removes credentials from system keychain.
	// Best-effort: continues cleanup even if individual steps fail.
	LogoutProvider(ctx context.Context, providerName string, deleteKeychain bool) error

	// LogoutAll removes all cached credentials for all identities.
	// If deleteKeychain is true, also removes credentials from system keychain.
	// Best-effort: continues cleanup even if individual steps fail.
	LogoutAll(ctx context.Context, deleteKeychain bool) error

	// GetEnvironmentVariables returns the environment variables for an identity
	// without performing authentication or validation.
	// This is useful for commands like `atmos env` that just need to show what
	// environment variables would be set, without requiring valid credentials.
	GetEnvironmentVariables(identityName string) (map[string]string, error)

	// PrepareShellEnvironment prepares environment variables for subprocess execution.
	// Takes current environment list and returns it with auth credentials configured.
	// This calls identity.PrepareEnvironment() internally to configure file-based credentials,
	// credential paths, regions, and clear conflicting variables.
	// The input currentEnv should include any previous transformations (component env, workflow env, etc.).
	// Returns environment variables as a list of "KEY=VALUE" strings ready for subprocess.
	// Use this for all subprocess invocations: Terraform, Helmfile, Packer, workflows, custom commands, auth shell, etc.
	PrepareShellEnvironment(ctx context.Context, identityName string, currentEnv []string) ([]string, error)

	// EnsureIdentityEnvironment authenticates the identity (preferring cached credentials) and
	// provisions its auto_provision integrations, then returns the composed integration
	// environment. Cached credentials are used whenever available (critical for single-use
	// session tokens such as the atmos/pro provider's). Used by ambient credential brokers
	// (pkg/auth/broker) to provision integrations whose identity no stack claims.
	EnsureIdentityEnvironment(ctx context.Context, identityName string) (map[string]string, error)

	// ExecuteIntegration executes a named integration.
	// This authenticates the integration's linked identity first, then executes the integration.
	// Use this for explicit integration execution via `atmos aws ecr login <integration>`.
	// Optional opts carry per-invocation overrides from CLI flags (e.g. the
	// --kubeconfig/--alias flags of `atmos aws eks|azure aks update-kubeconfig
	// --integration ...`). They apply only to this call and never mutate the
	// integration's stored configuration.
	ExecuteIntegration(ctx context.Context, integrationName string, opts ...IntegrationOption) error

	// ExecuteIdentityIntegrations executes all linked integrations for an identity.
	// This authenticates the identity first, then executes all its linked integrations.
	// Use this for `atmos aws ecr login --identity <identity>`.
	ExecuteIdentityIntegrations(ctx context.Context, identityName string) error

	// GetIntegration returns the integration config by name.
	GetIntegration(integrationName string) (*schema.Integration, error)

	// RevokeEphemeralIntegrations revokes and cleans up ephemeral integrations (github/sts)
	// linked to the identity, honoring revoke_on_exit (spec → globalDefault → true).
	// Intended for command-end teardown in CI. Best-effort; returns joined errors.
	RevokeEphemeralIntegrations(ctx context.Context, identityName string, globalDefault *bool) error

	// ResolvePrincipalSetting traverses the identity chain and returns the first
	// non-empty value for the given key in Principal configuration.
	// The chain is traversed from the target identity backwards through parent identities.
	// This is a provider-agnostic mechanism for inheriting settings through the chain.
	// Returns the value and true if found, nil and false otherwise.
	ResolvePrincipalSetting(identityName, key string) (interface{}, bool)

	// ResolveProviderConfig returns the provider configuration at the root of
	// the identity's authentication chain.
	// This allows identities to access provider-level settings without knowing
	// the specific provider name.
	// Returns the provider config and true if found, nil and false otherwise.
	ResolveProviderConfig(identityName string) (*schema.Provider, bool)

	// MaybeOfferAnyProfileFallback offers to switch profiles when the base
	// configuration has no usable identities or providers. Called by auth
	// commands (login, exec, shell, env, console, whoami) before returning
	// their terminal "no identity/provider" error.
	//
	// Behavior:
	//   - Returns nil when no fallback was triggered — caller surfaces the original error.
	//   - Returns an enriched error (wrapping ErrNoIdentitiesAvailable) when
	//     non-interactive and at least one profile defines auth config.
	//   - On successful interactive re-exec, never returns (process is replaced).
	//
	// The fallback is suppressed when:
	//   - ATMOS_REEXEC_DEPTH > 0 (already inside a re-exec'd child).
	//   - The user has explicitly set --profile or ATMOS_PROFILE.
	//   - No profile defines auth config.
	MaybeOfferAnyProfileFallback(ctx context.Context) error
}

// CredentialStore defines the interface for storing and retrieving credentials.
// All methods that operate on credentials require a realm parameter to ensure
// complete isolation between different repositories or customer environments.
type CredentialStore interface {
	// Store stores credentials for the given alias within the specified realm.
	// The realm provides credential isolation - the same alias in different realms
	// refers to completely separate credentials.
	Store(alias string, creds ICredentials, realm string) error

	// Retrieve retrieves credentials for the given alias within the specified realm.
	// Returns error if no credentials exist for the alias in the given realm.
	Retrieve(alias string, realm string) (ICredentials, error)

	// Delete deletes credentials for the given alias within the specified realm.
	Delete(alias string, realm string) error

	// List returns all stored credential aliases within the specified realm.
	// Returns only aliases that belong to the given realm.
	List(realm string) ([]string, error)

	// IsExpired checks if credentials for the given alias are expired within the specified realm.
	IsExpired(alias string, realm string) (bool, error)

	// Type returns the type of credential store (e.g., "system-keyring", "noop").
	Type() string
}

// Validator defines the interface for validating auth configurations.
type Validator interface {
	// ValidateAuthConfig validates the entire auth configuration.
	ValidateAuthConfig(config *schema.AuthConfig) error

	// ValidateProvider validates a provider configuration.
	ValidateProvider(name string, provider *schema.Provider) error

	// ValidateIdentity validates an identity configuration.
	ValidateIdentity(name string, identity *schema.Identity, providers map[string]*schema.Provider) error

	// ValidateChains validates identity chains for cycles and invalid references.
	ValidateChains(identities map[string]*schema.Identity, providers map[string]*schema.Provider) error
}

type ICredentials interface {
	IsExpired() bool

	GetExpiration() (*time.Time, error)

	BuildWhoamiInfo(info *WhoamiInfo)

	// Validate validates credentials by making an API call to the provider.
	// Returns validation info including principal (ARN/ID) and expiration, or error if invalid.
	// Returns ErrNotImplemented if validation is not supported for this credential type.
	Validate(ctx context.Context) (*ValidationInfo, error)
}

// ValidationInfo contains cloud-agnostic validation results from credential verification.
type ValidationInfo struct {
	// Principal is the authenticated principal identifier.
	// For AWS: ARN (e.g., "arn:aws:iam::123456789012:user/username").
	// For Azure: Object ID or User Principal Name.
	// For GCP: Service account email or user email.
	Principal string

	// Account is the account/organization identifier.
	// For AWS: Account ID (e.g., "123456789012").
	// For Azure: Tenant ID.
	// For GCP: Project ID.
	Account string

	// Expiration is when the credentials expire (if temporary).
	Expiration *time.Time
}

// ConsoleAccessProvider is an optional interface that providers can implement
// to support web console/browser-based login.
type ConsoleAccessProvider interface {
	// GetConsoleURL generates a web console sign-in URL using the provided credentials.
	// Returns the sign-in URL, the duration for which the URL remains valid, and any error encountered.
	GetConsoleURL(ctx context.Context, creds ICredentials, options ConsoleURLOptions) (url string, duration time.Duration, err error)

	// SupportsConsoleAccess returns true if this provider supports web console access.
	SupportsConsoleAccess() bool
}

// ConsoleURLOptions provides configuration for console URL generation.
type ConsoleURLOptions struct {
	// Destination is the specific console page to navigate to (optional).
	// For AWS: "https://console.aws.amazon.com/s3" or similar.
	// For Azure: "https://portal.azure.com/#blade/...".
	// For GCP: "https://console.cloud.google.com/...".
	Destination string

	// SessionDuration is the requested duration for the console session (how long you stay logged in).
	// Providers may have maximum limits (e.g., AWS: 12 hours).
	// Note: AWS signin tokens themselves have a fixed 15-minute expiration (time to click the link).
	SessionDuration time.Duration

	// Issuer is an optional identifier shown in the console URL (used by AWS).
	Issuer string

	// OpenInBrowser if true, automatically opens the URL in the default browser.
	OpenInBrowser bool
}
