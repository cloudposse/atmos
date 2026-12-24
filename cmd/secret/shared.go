package secret

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets"
	"github.com/cloudposse/atmos/pkg/store"
	"github.com/cloudposse/atmos/pkg/store/authbridge"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// credentialFreeSkip lists the YAML functions that must NOT be evaluated eagerly during secret
// operations: enumeration, `secret list` without `--verify`, and the base component load of every
// other secret command. Declarations only need their static `secrets.vars` fields (see
// secrets.ExtractDeclarations); resolving a value or a backend selector is a separate, lazy,
// per-declaration step (see newSelectorEvaluator). These functions all perform an authenticated
// backend read, so with auth disabled they fall back to the default AWS credential chain and fail
// (e.g. the S3 backend assumes a role with no base credentials and the SDK ultimately dials the EC2
// IMDS endpoint, which is unreachable on a workstation). A skipped function leaves its raw string
// in place. `!aws.cloudformation.output` is included so a backend selector that cannot be resolved
// (for example because its producer is not deployed) never blocks commands on declarations that do
// not use it. `!secret` is included because retrieving secret values is a separate, explicit step.
func credentialFreeSkip() []string {
	skip := authenticatedSecretSkip()
	// Discovery may resolve local declaration templates, but code execution and
	// cloud identity reads belong to the lazy selector evaluation for the secret
	// actually requested. This also covers functions reached through dependencies.
	for _, tag := range []string{
		u.AtmosYamlFuncAwsCloudFormationOutput,
		u.AtmosYamlFuncExec,
		u.AtmosYamlFuncStarlark,
		u.AtmosYamlFuncAwsAccountID,
		u.AtmosYamlFuncAwsCallerIdentityArn,
		u.AtmosYamlFuncAwsCallerIdentityUserID,
		u.AtmosYamlFuncAwsOrganizationID,
	} {
		skip = append(skip, strings.TrimPrefix(tag, "!"))
	}
	return skip
}

// authenticatedSecretSkip leaves secret values and Terraform/store reads lazy, while allowing
// CloudFormation outputs to resolve secret backend selectors. It is used by the per-declaration
// selector evaluator, whose evaluation scope is narrowed to a single declaration field and its
// local dependencies.
func authenticatedSecretSkip() []string {
	// skipFunc compares against the tag with the leading "!" trimmed, so the skip tokens are bare.
	tags := []string{
		u.AtmosYamlFuncSecret,
		u.AtmosYamlFuncStore,
		u.AtmosYamlFuncStoreGet,
		u.AtmosYamlFuncTerraformOutput,
		u.AtmosYamlFuncTerraformState,
	}
	skip := make([]string, len(tags))
	for i, tag := range tags {
		skip[i] = strings.TrimPrefix(tag, "!")
	}
	return skip
}

// secretDeclarationEvaluation resolves supported declaration fields and provider
// configuration, including local template dependencies, without fetching ignored
// declaration fields or unrelated component outputs during secret discovery.
func secretDeclarationEvaluation() e.DescribeStacksErrorOptions {
	paths := [][]string{{cfg.SecretsSectionName, "providers"}}
	for _, field := range []string{"store", "sops", "description", "reference", "required", "scope"} {
		paths = append(paths, []string{cfg.SecretsSectionName, "vars", "*", field})
	}
	return e.DescribeStacksErrorOptions{EvaluationPaths: paths}
}

// secretScope holds the parsed common flags for a secret subcommand.
type secretScope struct {
	Stack         string
	Component     string
	ComponentType string
	Identity      string
	// SharedOnly excludes instance declarations for componentless validation.
	SharedOnly bool
	// CommandPath is the invoking command, such as ["secret", "shell"], which component
	// admission sees as its command and path.
	CommandPath []string
}

// parseFacets reads the persistent flags as optional facets (filters). Unlike parseScope it never
// errors on a missing --stack/--component, so enumeration commands (e.g. `secret list`) can list
// across all stacks/components when a facet is omitted and narrow when it is given.
func parseFacets(cmd *cobra.Command) (secretScope, error) {
	v := viper.GetViper()
	if err := secretParser.BindFlagsToViper(cmd, v); err != nil {
		return secretScope{}, err
	}
	return secretScope{
		Stack:         v.GetString(cfg.StackStr),
		Component:     v.GetString("component"),
		ComponentType: v.GetString("type"),
		Identity:      v.GetString(cfg.IdentityFlagName),
		CommandPath:   internal.PolicyCommandPath(cmd),
	}, nil
}

// parseScope reads the persistent flags for the current command, interactively prompting for a
// missing --stack/--component on a TTY via Atmos's built-in prompt (auto-disabled in CI and
// non-interactive shells). In a non-interactive context a missing flag falls back to the standard
// "required flag not provided" error, preserving today's pipeline behavior.
func parseScope(cmd *cobra.Command, args []string) (secretScope, error) {
	scope, err := parseScopeStack(cmd, args)
	if err != nil {
		return scope, err
	}
	return requireScopeComponent(scope, cmd, args)
}

// parseScopeStack resolves the common facets and requires only a stack. Commands that can prove
// a component is irrelevant (for example, setting a consistent shared secret) use this narrower
// helper and discover a declaration-bearing component context afterward.
func parseScopeStack(cmd *cobra.Command, args []string) (secretScope, error) {
	v := viper.GetViper()
	if err := secretParser.BindFlagsToViper(cmd, v); err != nil {
		return secretScope{}, err
	}
	scope := secretScope{
		Stack:         v.GetString(cfg.StackStr),
		Component:     v.GetString("component"),
		ComponentType: v.GetString("type"),
		Identity:      v.GetString(cfg.IdentityFlagName),
		CommandPath:   internal.PolicyCommandPath(cmd),
	}

	if scope.Stack == "" {
		chosen, err := flags.PromptForMissingRequired(cfg.StackStr, "Choose a stack", stackCompletion, cmd, args)
		if err == nil {
			err = adoptPromptedStack(cmd, chosen)
		}
		if err != nil {
			return scope, err
		}
		scope.Stack = chosen
	}
	if scope.Stack == "" {
		return scope, errUtils.Build(errUtils.ErrRequiredFlagNotProvided).
			WithExplanation("--stack is required for secret operations").
			WithHint("Specify a stack with --stack or -s").
			Err()
	}
	return scope, nil
}

// adoptPromptedStack records a stack chosen at the interactive prompt on the command's own
// --stack flag, so the component completion that follows (which filters by the selected stack,
// read through viper's flag binding) sees it exactly as if the user had passed --stack.
//
// It deliberately does not write the value into viper's override layer (viper.Set): an override
// outranks every later flag parse for the life of the process, so a second `secret` command run
// in the same process would silently keep the first command's stack. An empty choice (no TTY,
// nothing to choose from) leaves the flag untouched so the required-flag error still fires.
func adoptPromptedStack(cmd *cobra.Command, chosen string) error {
	if chosen == "" {
		return nil
	}
	if err := cmd.Flags().Set(cfg.StackStr, chosen); err != nil {
		return fmt.Errorf("%w: adopting the prompted --%s on %s: %w", errUtils.ErrInvalidFlag, cfg.StackStr, cmd.Name(), err)
	}
	return nil
}

func requireScopeComponent(scope secretScope, cmd *cobra.Command, args []string) (secretScope, error) {
	if scope.Component == "" {
		chosen, err := flags.PromptForMissingRequired("component", "Choose a component", componentCompletionForStack(scope.Stack), cmd, args)
		if err != nil {
			return scope, err
		}
		scope.Component = chosen
	}
	if scope.Component == "" {
		return scope, errUtils.Build(errUtils.ErrRequiredFlagNotProvided).
			WithExplanation("--component is required for secret operations").
			WithHint("Specify a component with --component or -c").
			Err()
	}
	return scope, nil
}

// loadService initializes config + auth and returns a secrets.Service scoped to (stack,
// component). It resolves the component section with credentialFreeSkip()'s functions skipped
// (`!secret`, `!store`, `!store.get`, `!terraform.output`, `!terraform.state`,
// `!aws.cloudformation.output`) so declarations and includes resolve without retrieving secret
// values (a separate, explicit step), without requiring sibling components' terraform state or
// store contents to already exist, and without requiring every backend selector to resolve.
//
// A declaration whose `store:`/`sops:` (or SOPS provider) is a CloudFormation output selector keeps
// its raw selector here; the returned service evaluates it lazily, with the authenticated scope,
// only for the declaration a command actually uses. An unresolvable selector therefore fails just
// that declaration (naming it) instead of every command on the component.
func loadService(scope secretScope) (*secrets.Service, error) {
	defer perf.Track(nil, "secret.loadService")()

	svc, _, err := loadServiceAndConfig(scope)
	return svc, err
}

// loadServiceAndConfig is loadService plus the resolved AtmosConfiguration. Callers that
// need atmosConfig (e.g. `secret exec`/`secret shell`, which merge atmosConfig.Env into the
// child environment) use this variant; loadService wraps it for the common case.
func loadServiceAndConfig(scope secretScope) (*secrets.Service, *schema.AtmosConfiguration, error) {
	defer perf.Track(nil, "secret.loadServiceAndConfig")()

	// Bridge auth credentials into identity-aware secret stores and cloud-KMS SOPS providers
	// (lazy resolution).
	atmosConfig, authManager, err := loadConfigAndAuth(scope)
	if err != nil {
		return nil, nil, err
	}

	section, err := e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
		AtmosConfig:          atmosConfig,
		Component:            scope.Component,
		CommandPath:          scope.CommandPath,
		Stack:                scope.Stack,
		ComponentType:        scope.ComponentType,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		// Keep backend selectors, secret values and unrelated state/store reads deferred.
		Skip:         credentialFreeSkip(),
		AuthManager:  authManager,
		ErrorOptions: secretDeclarationEvaluation(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load component config: %w", err)
	}

	// Selector evaluation describes the component again; pin the type the first describe detected so
	// that a nested "producer component not found" error cannot be mistaken for this component
	// being missing during type auto-detection.
	evalScope := scope
	if evalScope.ComponentType == "" {
		evalScope.ComponentType = sectionComponentType(section)
	}
	if scope.SharedOnly {
		section = sharedSecretSection(section)
	}
	svc := secrets.NewService(atmosConfig, scope.Stack, scope.Component, section,
		secrets.WithSelectorEvaluator(newSelectorEvaluator(atmosConfig, authManager, evalScope)))
	return svc, atmosConfig, nil
}

// loadServiceForList loads a scoped secrets service for `secret list`. It is credential-free by
// default: with verify=false it resolves the component config with auth disabled (no identity
// authentication, no store auth resolver) and builds the service from the declarations alone —
// SOPS status is still answered locally, remote-store status is reported as unknown. With
// verify=true it delegates to loadService, which authenticates and wires the store resolver so
// remote existence checks (Has) can run.
func loadServiceForList(scope secretScope, verify bool) (*secrets.Service, error) {
	defer perf.Track(nil, "secret.loadServiceForList")()

	if verify {
		return loadService(scope)
	}

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{
		ComponentFromArg: scope.Component,
		Stack:            scope.Stack,
	}, true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrFailedToInitConfig, err)
	}

	section, err := e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
		AtmosConfig:          &atmosConfig,
		Component:            scope.Component,
		CommandPath:          scope.CommandPath,
		Stack:                scope.Stack,
		ComponentType:        scope.ComponentType,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		// Auth is disabled here, so any credentialed read function (e.g. !terraform.state) would
		// fall back to the default AWS chain and fail. Skip them all — listing reads declarations only.
		Skip:         credentialFreeSkip(),
		AuthManager:  nil,
		AuthDisabled: true, // listing reads declarations only — no identity, no decryption.
		ErrorOptions: secretDeclarationEvaluation(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load component config: %w", err)
	}

	return secrets.NewService(&atmosConfig, scope.Stack, scope.Component, section), nil
}

// buildAuthManager merges component auth and creates an authenticated manager for the scope.
func buildAuthManager(atmosConfig *schema.AtmosConfiguration, scope secretScope) (auth.AuthManager, error) {
	componentConfig, err := e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
		AtmosConfig:          atmosConfig,
		Component:            scope.Component,
		CommandPath:          scope.CommandPath,
		Stack:                scope.Stack,
		ComponentType:        scope.ComponentType,
		ProcessTemplates:     false,
		ProcessYamlFunctions: false,
		AuthManager:          nil,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load component config for auth: %w", err)
	}

	mergedAuthConfig, err := auth.MergeComponentAuthFromConfig(&atmosConfig.Auth, componentConfig, atmosConfig, cfg.AuthSectionName)
	if err != nil {
		return nil, fmt.Errorf("failed to merge component auth: %w", err)
	}

	authManager, err := secretAuthManager(atmosConfig, mergedAuthConfig, scope.Identity, componentConfig)
	if err != nil {
		return nil, err
	}

	// The secret/store path authenticates without a stack-scoped manager, but
	// emulator identities need the target stack to resolve the running emulator's
	// endpoint when populating the in-process AWS auth context. Thread it through
	// so the store bridge (which re-authenticates per key) can reach the emulator.
	// CreateAndAuthenticateManager returns nil when no identity/auth is configured.
	if authManager != nil {
		if si := authManager.GetStackInfo(); si != nil {
			si.Stack = scope.Stack
		}
	}
	return authManager, nil
}

// injectSecretStoreAuthResolver wires the auth manager into atmosConfig as the store auth-context
// resolver (so secret stores resolve credentials lazily) and as the SecretsAuth context (so cloud-KMS
// SOPS providers authenticate KMS calls as the effective identity instead of requiring ambient
// credentials). It is a no-op when either argument is nil.
func injectSecretStoreAuthResolver(atmosConfig *schema.AtmosConfiguration, authManager auth.AuthManager, scope secretScope) {
	if atmosConfig == nil || authManager == nil {
		return
	}

	resolver := authbridge.NewResolver(authManager, authManager.GetStackInfo())
	defaultIdentity := secretsDefaultIdentity(scope, authManager)
	// Apply the effective identity to identity-less store-backed backends (e.g. aws/ssm) so the
	// `atmos secret` CLI inherits the component's identity - matching the terraform paths
	// (cmd/terraform/utils.go, internal/exec/terraform_execute_helpers.go). Without this an
	// identity-less store falls back to the default AWS chain (EC2 IMDS) and fails off-EC2.
	atmosConfig.Stores.SetAuthContextResolverWithDefaultIdentity(resolver, defaultIdentity)
	atmosConfig.SecretsAuth = &store.SecretsAuthContext{
		Resolver:        resolver,
		DefaultIdentity: defaultIdentity,
	}
}

// secretsDefaultIdentity resolves the effective identity for cloud-KMS SOPS providers: an explicit
// `--identity`/`ATMOS_IDENTITY` (when not a select/disabled sentinel), otherwise the identity the
// auth manager actually authenticated (the last link in its chain). A per-provider
// `secrets.providers.<name>.identity` still takes precedence over this in the provider itself.
func secretsDefaultIdentity(scope secretScope, authManager auth.AuthManager) string {
	switch scope.Identity {
	case "", cfg.IdentityFlagSelectValue, cfg.IdentityFlagDisabledValue:
		// Fall back to the authenticated chain below.
	default:
		return scope.Identity
	}
	if chain := authManager.GetChain(); len(chain) > 0 {
		return chain[len(chain)-1]
	}
	return ""
}

// A store with a pinned account must work without choosing a component-wide
// default. Let the desktop backend request its own identity only if selected.
func secretAuthManager(ac *schema.AtmosConfiguration, config *schema.AuthConfig, requested string, section map[string]any) (auth.AuthManager, error) {
	if requested == "" && usesStoreAccounts(ac, config) && !needsCloudIdentity(ac, section) {
		return auth.NewDefaultManager(config, ac.CliConfigPath)
	}
	return auth.CreateAndAuthenticateManager(requested, config, cfg.IdentityFlagSelectValue)
}

func usesStoreAccounts(ac *schema.AtmosConfiguration, config *schema.AuthConfig) bool {
	if config == nil {
		return false
	}
	for name := range config.Identities {
		if config.Identities[name].Default {
			return false
		}
	}
	pinned := false
	for name, backend := range ac.Stores {
		s := ac.StoresConfig[name]
		explicit, ok := backend.(store.ExplicitIdentityStore)
		if ok && explicit.UsesExplicitIdentity() {
			key, found := auth.ResolveIdentityKey(config, s.Identity)
			pinned = pinned || (found && config.Identities[key].Kind == "onepassword/account")
			continue
		}
		if _, aware := backend.(store.IdentityAwareStore); aware && s.Identity == "" {
			return false
		}
	}
	return pinned
}

// Component providers override same-named top-level definitions, as in sops.New.
func needsCloudIdentity(ac *schema.AtmosConfiguration, section map[string]any) bool {
	providers := secrets.ExtractProviders(section)
	for name, provider := range ac.Secrets.Providers {
		if _, overridden := providers[name].(map[string]any); !overridden && unpinnedCloudProvider(provider.Kind, provider.Identity) {
			return true
		}
	}
	for _, raw := range providers {
		provider, _ := raw.(map[string]any)
		kind, _ := provider["kind"].(string)
		identity, _ := provider["identity"].(string)
		if unpinnedCloudProvider(kind, identity) {
			return true
		}
	}
	return false
}

func unpinnedCloudProvider(kind, identity string) bool {
	return identity == "" && (kind == "sops/aws-kms" || kind == "sops/gcp-kms" || kind == "sops/azure-kv")
}
