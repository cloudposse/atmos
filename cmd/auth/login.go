package auth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/interactive"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
)

// loginParser handles flags for the login command.
var loginParser *flags.StandardParser

// authLoginCmd logs in using a configured identity.
var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate using a configured identity",
	Long:  "Authenticate to cloud providers using an identity defined in `atmos.yaml`.",

	FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: false},
	ValidArgsFunction:  ComponentsArgCompletion,
	RunE:               executeAuthLoginCommand,
}

// init registers the auth login flags and the namespaced --tags Viper key, then attaches the command to the auth parent.
func init() {
	defer perf.Track(nil, "auth.login.init")()

	// Create parser with login-specific flags.
	loginParser = flags.NewStandardParser(
		flags.WithStringFlag("provider", "p", "", "Provider name to authenticate with (for SSO auto-provisioning)"),
		flags.WithStringFlag(tagsFlagName, "", "", "Select an identity by tags (comma-separated, matches any): --tags=production,admin"),
		flags.WithEnvVars(tagsFlagName, envAuthTags),
		flags.WithViperKey(tagsFlagName, authTagsViperKey),
		flags.WithBoolFlag("webflow", "", false, "Force a fresh browser login for an aws/user identity"),
	)

	// Register flags with the command.
	loginParser.RegisterFlags(authLoginCmd)

	// Bind to Viper for environment variable support.
	if err := loginParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Add to parent command.
	authCmd.AddCommand(authLoginCmd)
	internal.RegisterCommandMetadata(
		authLoginCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/auth/login"),
	)
}

// executeAuthLoginCommand authenticates a provider or identity and displays its principal.
func executeAuthLoginCommand(cmd *cobra.Command, args []string) error {
	handleHelpRequest(cmd, args)

	// Bind parsed flags to Viper for precedence (must be done before parsing global flags).
	v := viper.GetViper()
	if err := loginParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	// Parse global flags and build ConfigAndStacksInfo to honor --base-path, --config, --config-path, --profile.
	configAndStacksInfo := BuildConfigAndStacksInfo(cmd, v)

	// Load atmos config.
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, false)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitConfig, err)
	}
	defer perf.Track(&atmosConfig, "auth.executeAuthLoginCommand")()

	// Create auth manager.
	authManager, err := CreateAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}
	authManager = &loginAuthManager{AuthManager: authManager, config: &atmosConfig}

	// Check if --provider flag was provided.
	providerName := v.GetString("provider")
	forceWebflow := v.GetBool("webflow")

	// Perform authentication based on whether provider or identity was specified.
	ctx := cmd.Context()
	if forceWebflow {
		ctx = authTypes.WithForceAWSWebflow(ctx, true)
	}
	var whoami *authTypes.WhoamiInfo

	if providerName != "" {
		if err := validateWebflowProviderMode(forceWebflow, providerName); err != nil {
			return err
		}
		// Provider-level authentication (e.g., for SSO auto-provisioning).
		whoami, err = authManager.AuthenticateProvider(ctx, providerName)
		if err != nil {
			return errUtils.EnsureAuthenticationFailed(err)
		}
	} else {
		// Try identity-level authentication first.
		var needsProviderFallback bool
		whoami, needsProviderFallback, err = authenticateIdentity(ctx, cmd, authManager)

		if needsProviderFallback {
			// No identities available - fall back to provider authentication.
			// This enables seamless first-login with auto_provision_identities.
			providerName, err = getProviderForFallback(authManager)
			if err != nil {
				return maybeOfferProfileFallbackOnAuthConfigError(ctx, authManager, err)
			}
			whoami, err = authManager.AuthenticateProvider(ctx, providerName)
			if err != nil {
				return errUtils.EnsureAuthenticationFailed(err)
			}
		} else if err != nil {
			return maybeOfferProfileFallbackOnAuthConfigError(ctx, authManager, err)
		}
	}

	// Display success message using Atmos theme.
	displayAuthSuccess(whoami)

	return nil
}

// validateWebflowProviderMode rejects --webflow before provider authentication.
// Browser webflow is implemented only by standalone aws/user identities.
func validateWebflowProviderMode(forceWebflow bool, providerName string) error {
	if forceWebflow && providerName != "" {
		return fmt.Errorf("%w: cannot be used with --provider", errUtils.ErrWebflowRequiresAWSUser)
	}
	return nil
}

// requestedLoginIdentity returns the identity `atmos auth login` was asked for,
// in the order: explicit --identity flag (including IdentityFlagSelectValue for a
// bare --identity), --tags match, ATMOS_IDENTITY. It returns "" when none applies,
// so the caller falls back to the default identity.
//
// The explicit flag and the ATMOS_IDENTITY fallback are read separately so that
// --tags beats ATMOS_IDENTITY, which `atmos auth shell` exports into the shell.
func requestedLoginIdentity(cmd *cobra.Command, authManager auth.AuthManager) (string, error) {
	// Use centralized function that handles Cobra's NoOptDefVal quirk correctly.
	identityReq := resolveIdentityRequest(cmd, viper.GetViper())
	if identityReq.flag != "" {
		return identityReq.flag, nil
	}

	// If --tags was provided (and no explicit --identity), select by tag match instead
	// of falling through to ATMOS_IDENTITY or the default-identity resolution.
	if filterTags := parseCommaSeparatedNames(viper.GetString(authTagsViperKey)); len(filterTags) > 0 {
		return selectIdentityByTags(authManager, filterTags)
	}

	return identityReq.env, nil
}

// authenticateIdentity handles identity-level authentication with default and interactive selection.
// Returns (WhoamiInfo, needsProviderFallback, error) where needsProviderFallback indicates whether
// to fall back to provider-level authentication (when no identities are available).
func authenticateIdentity(ctx context.Context, cmd *cobra.Command, authManager auth.AuthManager) (*authTypes.WhoamiInfo, bool, error) {
	defer perf.Track(nil, "auth.authenticateIdentity")()

	// Get identity from flag, --tags, or ATMOS_IDENTITY; otherwise use default.
	identityName, err := requestedLoginIdentity(cmd, authManager)
	if err != nil {
		return nil, false, err
	}
	// `--identity=false` disables authentication, which contradicts logging in.
	if err := checkIdentityNotDisabled("login", identityName); err != nil {
		return nil, false, err
	}

	// Check if user wants to interactively select identity.
	forceSelect := identityName == IdentityFlagSelectValue

	// If no identity specified, get the default identity (which prompts if needed).
	// If --identity flag was used without value, forceSelect will be true.
	if identityName == "" || forceSelect {
		identityName, err = authManager.GetDefaultIdentity(forceSelect)
		if err != nil {
			// Check if we should fall back to provider-based auth.
			// This happens when no identities are available (e.g., first login with auto_provision_identities).
			if errors.Is(err, errUtils.ErrNoIdentitiesAvailable) ||
				errors.Is(err, errUtils.ErrNoDefaultIdentity) {
				if authTypes.ForceAWSWebflow(ctx) {
					return nil, false, fmt.Errorf("%w: no identity was resolved", errUtils.ErrWebflowRequiresAWSUser)
				}
				return nil, true, nil
			}
			return nil, false, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrDefaultIdentity, err)
		}
	}

	if authTypes.ForceAWSWebflow(ctx) {
		identity, ok := authManager.GetIdentities()[identityName]
		if !ok {
			return nil, false, fmt.Errorf("%w: identity %q was not found", errUtils.ErrWebflowRequiresAWSUser, identityName)
		}
		if identity.Kind != authTypes.ProviderKindAWSUser {
			return nil, false, fmt.Errorf("%w: identity %q has kind %q", errUtils.ErrWebflowRequiresAWSUser, identityName, identity.Kind)
		}
	}

	// Perform identity authentication.
	whoami, err := authManager.Authenticate(ctx, identityName)
	if err != nil {
		// User explicitly cancelled (Ctrl+C/ESC) — surface a clean abort
		// without wrapping in ErrAuthenticationFailed.
		if errors.Is(err, errUtils.ErrUserAborted) {
			return nil, false, errUtils.ErrUserAborted
		}
		return nil, false, errUtils.EnsureAuthenticationFailed(err)
	}

	return whoami, false, nil
}

// providerLister is an interface for listing providers (subset of auth.AuthManager).
type providerLister interface {
	ListProviders() []string
}

// isInteractive checks if we're running in an interactive terminal.
// Interactive mode requires stdin AND stderr to be TTYs (prompts read stdin and draw on stderr)
// and must not be in CI. It delegates to the shared predicate used by every auth prompt gate.
func isInteractive() bool {
	return interactive.Available()
}

// isInteractiveFn indirects through isInteractive so tests can force the
// non-interactive branch of getProviderForFallback deterministically — running
// the test from a real TTY would otherwise trip into promptForProvider which
// blocks on stdin. Production callers should never reassign this.
var isInteractiveFn = isInteractive

// getProviderForFallback determines which provider to use when no identities are configured.
// If only one provider exists, it is auto-selected.
// If multiple providers exist and interactive, prompts user.
// If multiple providers exist and non-interactive, returns error with helpful message.
func getProviderForFallback(authManager providerLister) (string, error) {
	defer perf.Track(nil, "auth.getProviderForFallback")()

	providers := authManager.ListProviders()

	if len(providers) == 0 {
		return "", errUtils.ErrNoProvidersAvailable
	}

	// Auto-select if only one provider.
	if len(providers) == 1 {
		return providers[0], nil
	}

	// Multiple providers - need interactive selection or error.
	if !isInteractiveFn() {
		return "", fmt.Errorf("%w: use --provider flag to specify which provider", errUtils.ErrNoDefaultProvider)
	}

	return promptForProvider("No identities configured. Select a provider:", providers)
}

// selectIdentityByTags filters authManager's identities by filterTags (any match) and
// resolves a single identity name: 0 matches is an error listing available tags, 1 match
// is returned directly, and multiple matches trigger an interactive picker (or an error
// in non-interactive contexts).
func selectIdentityByTags(authManager auth.AuthManager, filterTags []string) (string, error) {
	defer perf.Track(nil, "auth.selectIdentityByTags")()

	identities := authManager.GetIdentities()

	matches := make([]string, 0)
	for name := range identities {
		if tags.MatchesTags(identities[name].Tags, filterTags, tags.TagModeAny) {
			matches = append(matches, name)
		}
	}
	sort.Strings(matches)

	switch len(matches) {
	case 0:
		return "", buildNoIdentitiesMatchTagsError(identities, filterTags)
	case 1:
		return matches[0], nil
	default:
		if !isInteractiveFn() {
			return "", errUtils.ErrIdentitySelectionRequiresTTY
		}
		return promptForIdentity(fmt.Sprintf("Multiple identities match tags %v. Select one:", filterTags), matches)
	}
}

// buildNoIdentitiesMatchTagsError returns a helpful error listing tags that do exist,
// so the user can retry with a valid tag.
func buildNoIdentitiesMatchTagsError(identities map[string]schema.Identity, filterTags []string) error {
	availableTags := tags.CollectAvailableTags(identities, func(identity schema.Identity) []string {
		return identity.Tags
	})

	err := errUtils.Build(errUtils.ErrNoIdentitiesMatchTags).
		WithExplanationf("No identities match tags %v", filterTags)
	if len(availableTags) > 0 {
		err = err.WithHintf("Available tags: `%s`", strings.Join(availableTags, "`, `"))
	}
	return err.Err()
}

// promptForIdentity prompts the user to select an identity from the given list.
// Mirrors promptForProvider exactly for UI consistency.
func promptForIdentity(message string, identities []string) (string, error) {
	defer perf.Track(nil, "auth.promptForIdentity")()

	if len(identities) == 0 {
		return "", errUtils.ErrNoIdentitiesAvailable
	}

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
				Options(huh.NewOptions(identities...)...).
				Value(&selectedIdentity),
		),
	).WithKeyMap(keyMap)

	if err := form.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf("%w: %w", errUtils.ErrUnsupportedInputType, err)
	}

	return selectedIdentity, nil
}

// promptForProvider prompts the user to select a provider from the given list.
func promptForProvider(message string, providers []string) (string, error) {
	defer perf.Track(nil, "auth.promptForProvider")()

	if len(providers) == 0 {
		return "", errUtils.ErrNoProvidersAvailable
	}

	// Sort providers alphabetically for consistent ordering.
	sortedProviders := make([]string, len(providers))
	copy(sortedProviders, providers)
	sort.Strings(sortedProviders)

	var selectedProvider string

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
				Options(huh.NewOptions(sortedProviders...)...).
				Value(&selectedProvider),
		),
	).WithKeyMap(keyMap)

	if err := form.Run(); err != nil {
		// Check if user aborted (Ctrl+C, ESC, etc.).
		if errors.Is(err, huh.ErrUserAborted) {
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf("%w: %w", errUtils.ErrUnsupportedInputType, err)
	}

	return selectedProvider, nil
}
