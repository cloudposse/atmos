package schema

// AuthConfig defines the authentication configuration structure.
type AuthConfig struct {
	// Realm provides credential isolation between different repositories or customer environments.
	// Different repositories with the same identity names will have isolated credentials.
	// If not set, pkg/config fills it with a realm derived from the CLI config path: the first 8 bytes
	// of its SHA-256 as 16 lowercase hex characters ("default" when there is no config path), and
	// records that in RealmSource.
	// Can also be set via ATMOS_AUTH_REALM environment variable (highest precedence).
	Realm        string                 `yaml:"realm,omitempty" json:"realm,omitempty" mapstructure:"realm"`
	Logs         Logs                   `yaml:"logs,omitempty" json:"logs,omitempty" mapstructure:"logs"`
	Keyring      KeyringConfig          `yaml:"keyring,omitempty" json:"keyring,omitempty" mapstructure:"keyring"`
	Console      *AuthConsoleConfig     `yaml:"console,omitempty" json:"console,omitempty" mapstructure:"console"`
	Providers    map[string]Provider    `yaml:"providers" json:"providers" mapstructure:"providers"`
	Identities   map[string]Identity    `yaml:"identities" json:"identities" mapstructure:"identities"`
	Integrations map[string]Integration `yaml:"integrations,omitempty" json:"integrations,omitempty" mapstructure:"integrations"`
	// IdentityCaseMap maps lowercase identity names to their original case.
	// This is populated during config loading to work around Viper's case-insensitive behavior.
	IdentityCaseMap map[string]string `yaml:"-" json:"-" mapstructure:"-"`
	// RealmSource indicates how the realm was resolved (env/config/config-path/default).
	// This is set during config loading and is not user-configurable.
	RealmSource string `yaml:"-" json:"-" mapstructure:"-"`
	// Edition is the project's edition pin (the top-level `edition` setting), copied here during
	// config loading so the auth manager can select edition-gated behavior. It is not
	// user-configurable under `auth`. Empty means unpinned.
	Edition string `yaml:"-" json:"-" mapstructure:"-"`
}

// KeyringConfig defines keyring backend configuration for credential storage.
type KeyringConfig struct {
	Type string                 `yaml:"type,omitempty" json:"type,omitempty" mapstructure:"type"` // "system", "file", or "memory"
	Spec map[string]interface{} `yaml:"spec,omitempty" json:"spec,omitempty" mapstructure:"spec"` // Type-specific configuration
}

// Provider defines an authentication provider configuration.
type Provider struct {
	Kind     string `yaml:"kind" json:"kind" mapstructure:"kind"`
	StartURL string `yaml:"start_url,omitempty" json:"start_url,omitempty" mapstructure:"start_url"`
	URL      string `yaml:"url,omitempty" json:"url,omitempty" mapstructure:"url"`
	Region   string `yaml:"region,omitempty" json:"region,omitempty" mapstructure:"region"`
	Username string `yaml:"username,omitempty" json:"username,omitempty" mapstructure:"username"`
	// Password for the provider, supplied by the user.
	Password                string                 `yaml:"password,omitempty" json:"password,omitempty" mapstructure:"password"`
	Driver                  string                 `yaml:"driver,omitempty" json:"driver,omitempty" mapstructure:"driver"`
	ProviderType            string                 `yaml:"provider_type,omitempty" json:"provider_type,omitempty" mapstructure:"provider_type" jsonschema_extras:"deprecated=true,x-atmos-replacement=driver"` // Deprecated: use driver.
	DownloadBrowserDriver   bool                   `yaml:"download_browser_driver,omitempty" json:"download_browser_driver,omitempty" mapstructure:"download_browser_driver"`
	BrowserType             string                 `yaml:"browser_type,omitempty" json:"browser_type,omitempty" mapstructure:"browser_type"`                                  // Browser engine type: chromium, firefox, webkit, chrome, msedge, etc.
	BrowserExecutablePath   string                 `yaml:"browser_executable_path,omitempty" json:"browser_executable_path,omitempty" mapstructure:"browser_executable_path"` // Path to custom browser executable.
	AutoProvisionIdentities *bool                  `yaml:"auto_provision_identities,omitempty" json:"auto_provision_identities,omitempty" mapstructure:"auto_provision_identities"`
	Session                 *SessionConfig         `yaml:"session,omitempty" json:"session,omitempty" mapstructure:"session"`
	Console                 *ConsoleConfig         `yaml:"console,omitempty" json:"console,omitempty" mapstructure:"console"`
	Default                 bool                   `yaml:"default,omitempty" json:"default,omitempty" mapstructure:"default"`
	Spec                    map[string]interface{} `yaml:"spec,omitempty" json:"spec,omitempty" mapstructure:"spec"`
	// Tags are user-defined categorical labels for filtering (atmos auth list/logout --tags).
	Tags []string `yaml:"tags,omitempty" json:"tags,omitempty" mapstructure:"tags"`
}

// SessionConfig defines session configuration for providers.
type SessionConfig struct {
	Duration string `yaml:"duration,omitempty" json:"duration,omitempty" mapstructure:"duration"`
}

// ConsoleConfig defines web console access configuration for providers.
type ConsoleConfig struct {
	SessionDuration string `yaml:"session_duration,omitempty" json:"session_duration,omitempty" mapstructure:"session_duration"` // Duration string (e.g., "12h"). Max: 12h for AWS.
}

// AuthConsoleConfig defines global console behavior settings under auth.console.
type AuthConsoleConfig struct {
	Isolated *bool `yaml:"isolated,omitempty" json:"isolated,omitempty" mapstructure:"isolated"` // Enable isolated browser sessions per identity.
}

// Identity defines an authentication identity configuration.
type Identity struct {
	Kind    string `yaml:"kind" json:"kind" mapstructure:"kind"`
	Default bool   `yaml:"default,omitempty" json:"default,omitempty" mapstructure:"default"`
	// Required marks this identity for automatic authentication without prompting.
	// Multiple identities can be required. Required identities that are not default
	// are authenticated as secondary — their profiles are written to the shared
	// credentials file for multi-account Terraform components.
	Required  bool                   `yaml:"required,omitempty" json:"required,omitempty" mapstructure:"required"`
	Provider  string                 `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"` // Provider name for direct provider association (for provisioned identities).
	Via       *IdentityVia           `yaml:"via,omitempty" json:"via,omitempty" mapstructure:"via"`
	Principal map[string]interface{} `yaml:"principal,omitempty" json:"principal,omitempty" mapstructure:"principal"` // Principal information (role name, account, etc.). For AWS permission sets: {name: string, account: {name: string, id: string}}.
	// Credentials includes delivery (profile or env) for supported AWS identities.
	Credentials map[string]interface{} `yaml:"credentials,omitempty" json:"credentials,omitempty" mapstructure:"credentials"`
	Spec        map[string]interface{} `yaml:"spec,omitempty" json:"spec,omitempty" mapstructure:"spec"` // Kind-specific SDK/client configuration.
	Alias       string                 `yaml:"alias,omitempty" json:"alias,omitempty" mapstructure:"alias"`
	Env         []EnvironmentVariable  `yaml:"env,omitempty" json:"env,omitempty" mapstructure:"env"`
	Session     *SessionConfig         `yaml:"session,omitempty" json:"session,omitempty" mapstructure:"session"`
	// Emulator references an emulator component by name (resolved against the stack
	// the command runs in). Used by emulator identity kinds (kind: <target>/emulator)
	// to harvest the running emulator's connection profile (SDK env vars or kubeconfig).
	Emulator string `yaml:"emulator,omitempty" json:"emulator,omitempty" mapstructure:"emulator"`
	// Tags are user-defined categorical labels for filtering (atmos auth list/login --tags).
	Tags []string `yaml:"tags,omitempty" json:"tags,omitempty" mapstructure:"tags"`
}

// IdentityVia defines how an identity connects to a provider or other identity.
type IdentityVia struct {
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"`
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

// Principal defines the principal information for an identity (for provisioned identities).
// This is a helper struct for creating provisioned identities programmatically.
type Principal struct {
	Name    string   `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	Account *Account `yaml:"account,omitempty" json:"account,omitempty" mapstructure:"account"`
}

// Account defines account information for a principal.
type Account struct {
	Name string `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	ID   string `yaml:"id,omitempty" json:"id,omitempty" mapstructure:"id"`
}

// ToMap converts a Principal struct to a map[string]interface{} for use in Identity.Principal.
func (p *Principal) ToMap() map[string]interface{} {
	if p == nil {
		return make(map[string]interface{})
	}

	result := make(map[string]interface{})
	if p.Name != "" {
		result["name"] = p.Name
	}
	if p.Account != nil {
		account := make(map[string]interface{})
		if p.Account.Name != "" {
			account["name"] = p.Account.Name
		}
		if p.Account.ID != "" {
			account["id"] = p.Account.ID
		}
		if len(account) > 0 {
			result["account"] = account
		}
	}
	return result
}

// EnvironmentVariable defines an environment variable with preserved case sensitivity.
type EnvironmentVariable struct {
	Key   string `yaml:"key" json:"key" mapstructure:"key"`
	Value string `yaml:"value" json:"value" mapstructure:"value"`
}

// ComponentAuthConfig defines auth configuration at the component level.
type ComponentAuthConfig struct {
	RequireIdentity *bool                  `yaml:"require_identity,omitempty" json:"require_identity,omitempty" mapstructure:"require_identity"`
	Realm           string                 `yaml:"realm,omitempty" json:"realm,omitempty" mapstructure:"realm"`
	Providers       map[string]Provider    `yaml:"providers,omitempty" json:"providers,omitempty" mapstructure:"providers"`
	Identities      map[string]Identity    `yaml:"identities,omitempty" json:"identities,omitempty" mapstructure:"identities"`
	Integrations    map[string]Integration `yaml:"integrations,omitempty" json:"integrations,omitempty" mapstructure:"integrations"`
}

// Integration defines a client-only credential materialization (e.g., ECR, EKS, GKE).
// Integrations derive credentials from identities for service-specific access.
type Integration struct {
	Kind string           `yaml:"kind" json:"kind" mapstructure:"kind"` // Integration type (e.g., "aws/ecr", "aws/eks").
	Via  *IntegrationVia  `yaml:"via,omitempty" json:"via,omitempty" mapstructure:"via"`
	Spec *IntegrationSpec `yaml:"spec,omitempty" json:"spec,omitempty" mapstructure:"spec"` // Integration-specific configuration.
}

// IntegrationVia defines how an integration connects to an identity or provider.
// Exactly one of Identity or Provider must be set. Provider binding is useful when
// the provider itself yields usable credentials (e.g., atmos/pro session JWT) and a
// passthrough identity would otherwise be redundant.
type IntegrationVia struct {
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"` // Identity providing credentials.
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"` // Provider providing credentials (alternative to identity).
}

// IntegrationSpec defines the spec configuration for integrations.
type IntegrationSpec struct {
	AutoProvision *bool     `yaml:"auto_provision,omitempty" json:"auto_provision,omitempty" mapstructure:"auto_provision"` // Whether to auto-provision on identity login. Defaults to true.
	Registry      *Registry `yaml:"registry,omitempty" json:"registry,omitempty" mapstructure:"registry"`                   // Registry for aws/ecr and azure/acr integrations.
	Cluster       *Cluster  `yaml:"cluster,omitempty" json:"cluster,omitempty" mapstructure:"cluster"`                      // Cluster for aws/eks and azure/aks integrations.

	// GitHub STS integration (github/sts) fields.
	Repos         []string `yaml:"repos,omitempty" json:"repos,omitempty" mapstructure:"repos"`                               // Optional source repos (sent as sts sources[]).
	PolicyName    string   `yaml:"policy_name,omitempty" json:"policy_name,omitempty" mapstructure:"policy_name"`             // Optional trust policy name (default "default").
	GitConfigMode string   `yaml:"git_config_mode,omitempty" json:"git_config_mode,omitempty" mapstructure:"git_config_mode"` // "env" (inline GIT_CONFIG_*) or "file" (include.path). Overrides settings.pro default.
	RevokeOnExit  *bool    `yaml:"revoke_on_exit,omitempty" json:"revoke_on_exit,omitempty" mapstructure:"revoke_on_exit"`    // Auto-revoke minted tokens at command-end. Overrides settings.pro default.
	TokenEnv      string   `yaml:"token_env,omitempty" json:"token_env,omitempty" mapstructure:"token_env"`                   // Env var name to export the raw minted token under: a literal (e.g. "GH_TOKEN") or a Go template over .owner/.host (e.g. "GH_TOKEN_{{ .owner }}"). Empty defaults to "ATMOS_PRO_GITHUB_TOKEN" so the token bridges to gh/REST and Atmos's in-process git detector.
}

// Registry represents a container registry configuration shared by aws/ecr
// and azure/acr integrations. Each integration kind reads only the fields it
// needs: aws/ecr requires AccountID+Region; azure/acr requires Name and
// optionally TenantID.
type Registry struct {
	// AccountID is the AWS account ID (required for aws/ecr).
	AccountID string `yaml:"account_id,omitempty" json:"account_id,omitempty" mapstructure:"account_id"`

	// Region is the AWS region (required for aws/ecr).
	Region string `yaml:"region,omitempty" json:"region,omitempty" mapstructure:"region"`

	// Name is the Azure Container Registry name (required for azure/acr).
	// The login server is Name + ".azurecr.io" in the public cloud, ".azurecr.us" in
	// US Government and ".azurecr.cn" in China, following the cloud_environment of
	// the identity's provider.
	Name string `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`

	// TenantID optionally overrides the Azure AD tenant used for the ACR
	// OAuth2 token exchange (azure/acr); defaults to the identity's tenant.
	TenantID string `yaml:"tenant_id,omitempty" json:"tenant_id,omitempty" mapstructure:"tenant_id"`
}

// Cluster represents a Kubernetes cluster configuration shared by aws/eks,
// azure/aks, and gcp/gke integrations. Each integration kind reads only the
// fields it needs: aws/eks requires Name+Region; azure/aks requires
// Name+ResourceGroup; gcp/gke requires Name+ProjectID+Location.
type Cluster struct {
	// Name is the cluster name (required by aws/eks, azure/aks, and gcp/gke).
	Name string `yaml:"name" json:"name" mapstructure:"name"`

	// Region is the AWS region where the cluster is located (required for aws/eks).
	Region string `yaml:"region,omitempty" json:"region,omitempty" mapstructure:"region"`

	// ResourceGroup is the Azure resource group containing the cluster (required for azure/aks).
	ResourceGroup string `yaml:"resource_group,omitempty" json:"resource_group,omitempty" mapstructure:"resource_group"`

	// SubscriptionID optionally overrides the Azure subscription used to address
	// the cluster (azure/aks); defaults to the identity's subscription.
	SubscriptionID string `yaml:"subscription_id,omitempty" json:"subscription_id,omitempty" mapstructure:"subscription_id"`

	// ProjectID is the GCP project containing the cluster (required for gcp/gke).
	ProjectID string `yaml:"project_id,omitempty" json:"project_id,omitempty" mapstructure:"project_id"`

	// Location is the GCP region or zone containing the cluster (required for gcp/gke).
	Location string `yaml:"location,omitempty" json:"location,omitempty" mapstructure:"location"`

	// Alias is the context name in kubeconfig (optional, defaults to the cluster ARN/resource ID).
	Alias string `yaml:"alias,omitempty" json:"alias,omitempty" mapstructure:"alias"`

	// Kubeconfig contains kubeconfig file settings (optional).
	Kubeconfig *KubeconfigSettings `yaml:"kubeconfig,omitempty" json:"kubeconfig,omitempty" mapstructure:"kubeconfig"`
}

// KubeconfigSettings configures kubeconfig file behavior.
type KubeconfigSettings struct {
	// Path is a custom kubeconfig file path (optional, defaults to XDG path).
	Path string `yaml:"path,omitempty" json:"path,omitempty" mapstructure:"path"`

	// Mode is the file permission mode as an octal string (optional, defaults to "0600").
	// Parsed via strconv.ParseUint(mode, 8, 32) at config-load time.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`

	// Update determines how to handle existing kubeconfig: "merge" (default), "replace", or "error".
	Update string `yaml:"update,omitempty" json:"update,omitempty" mapstructure:"update"`
}
