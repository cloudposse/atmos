package auth

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	awsAuth "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	azureAuth "github.com/cloudposse/atmos/pkg/auth/cloud/azure"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/browser"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	durationpkg "github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	// ConsoleLabelWidth is the width for label styling in console output.
	ConsoleLabelWidth = 18
	// ConsoleOutputFormat is the format string for label-value pairs.
	ConsoleOutputFormat = "%s %s\n"
)

// consoleParser handles flags for the console command.
var consoleParser *flags.StandardParser

//go:embed markdown/atmos_auth_console_usage.md
var authConsoleUsageMarkdown string

// authConsoleCmd opens the cloud provider web console using authenticated credentials.
var authConsoleCmd = &cobra.Command{
	Use:   "console",
	Short: "Open cloud provider web console in browser",
	Long: `Open the cloud provider web console in your default browser using authenticated credentials.

This command generates a temporary console sign-in URL using your authenticated identity's
credentials and opens it in your default browser. Supports AWS, Azure, GCP, and other providers
that implement console access.`,
	Example:            authConsoleUsageMarkdown,
	RunE:               executeAuthConsoleCommand,
	FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: false},
}

func init() {
	defer perf.Track(nil, "auth.console.init")()

	// Create parser with console-specific flags.
	consoleParser = flags.NewStandardParser(
		flags.WithStringFlag("destination", "", "", "Console page to navigate to. Supports full URLs or shorthand aliases like 's3', 'ec2', 'lambda', etc."),
		flags.WithStringFlag("duration", "", "1h", "Console session duration (provider may have max limits)"),
		flags.WithStringFlag("issuer", "", "atmos", "Issuer identifier for the console session (AWS only)"),
		flags.WithBoolFlag("print-only", "", false, "Print the console URL to stdout without opening browser"),
		flags.WithBoolFlag("no-open", "", false, "Generate URL but don't open browser automatically"),
		flags.WithBoolFlag("isolated", "", false, "Open console in an isolated browser session (requires Chrome/Chromium). Enables multiple simultaneous console sessions."),
	)

	// Register flags with the command.
	consoleParser.RegisterFlags(authConsoleCmd)

	// Bind to Viper for environment variable support.
	if err := consoleParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Register autocomplete for destination flag (AWS service aliases).
	if err := authConsoleCmd.RegisterFlagCompletionFunc("destination", destinationFlagCompletion); err != nil {
		log.Trace("Failed to register destination flag completion", "error", err)
	}

	// Register autocomplete for identity flag.
	AddIdentityCompletion(authConsoleCmd)

	// Add to parent command.
	authCmd.AddCommand(authConsoleCmd)
	internal.RegisterCommandMetadata(
		authConsoleCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/auth/console"),
	)
}

func executeAuthConsoleCommand(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "auth.executeAuthConsoleCommand")()

	handleHelpRequest(cmd, args)

	// Bind parsed flags to Viper for precedence.
	v := viper.GetViper()
	if err := consoleParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	// Get flag values.
	destination := v.GetString("destination")
	durationStr := v.GetString("duration")
	issuer := v.GetString("issuer")
	printOnly := v.GetBool("print-only")
	skipOpen := v.GetBool("no-open")

	// Parse duration.
	duration, err := durationpkg.ParseDuration(durationStr)
	if err != nil {
		return fmt.Errorf("%w: invalid duration: %w", errUtils.ErrAuthConsole, err)
	}

	// Initialize auth manager.
	authManager, atmosConfig, err := initializeAuthManager(cmd, v)
	if err != nil {
		return err
	}

	ctx := context.Background()

	// Get identity name.
	identityName, err := resolveIdentityName(cmd, v, authManager)
	if err != nil {
		return maybeOfferProfileFallbackOnAuthConfigError(ctx, authManager, err)
	}

	// Try to use cached credentials first (passive check, no prompts).
	// Only authenticate if cached credentials are not available or expired.
	whoami, err := authManager.GetCachedCredentials(ctx, identityName)
	if guard.IsCredentialPolicyFailure(err) {
		return err
	}
	if err != nil {
		log.Debug("No valid cached credentials found, authenticating", "identity", identityName, "error", err)
		// No valid cached credentials - perform full authentication.
		whoami, err = authManager.Authenticate(ctx, identityName)
		if err != nil {
			// Check for user cancellation - return clean error without wrapping.
			if errors.Is(err, errUtils.ErrUserAborted) {
				return errUtils.ErrUserAborted
			}
			return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAuthConsole, err)
		}
	}

	// Retrieve credentials.
	creds, err := retrieveCredentials(whoami, &atmosConfig.Auth)
	if err != nil {
		return err
	}

	// Check if provider supports console access and get the console URL generator.
	consoleProvider, err := getConsoleProvider(authManager, whoami.Identity)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAuthConsole, err)
	}

	// Resolve session duration (flag takes precedence over provider config).
	sessionDuration, err := resolveConsoleDuration(cmd, authManager, whoami.Provider, duration)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAuthConsole, err)
	}

	// Generate console URL.
	options := types.ConsoleURLOptions{
		Destination:     destination,
		SessionDuration: sessionDuration,
		Issuer:          issuer,
		OpenInBrowser:   !skipOpen && !printOnly,
	}

	consoleURL, consoleDuration, err := consoleProvider.GetConsoleURL(ctx, creds, options)
	if err != nil {
		return fmt.Errorf("%w: failed to generate console URL for identity %q: %w", errUtils.ErrAuthConsole, identityName, err)
	}

	if printOnly {
		// Print to stdout for piping. Propagate write errors (e.g. broken pipe)
		// so the caller can surface a non-zero exit code.
		return data.Writeln(consoleURL)
	}

	// Print formatted output.
	printConsoleInfo(whoami, consoleDuration, false, "")

	// Only build browser opener when we will actually open the browser.
	var opener browser.Opener
	if !skipOpen && !telemetry.IsCI() {
		// Resolve isolated session mode: flag > config > default (false).
		isolated := resolveConsoleIsolated(cmd, v, atmosConfig)

		// Build browser opener.
		var opts []browser.Option
		if isolated {
			sessionDir, sessionErr := consoleSessionDir(atmosConfig.Auth.Realm, identityName)
			if sessionErr != nil {
				return fmt.Errorf("%w: failed to create isolated session directory: %w", errUtils.ErrAuthConsole, sessionErr)
			}
			opts = append(opts, browser.WithIsolatedSession(sessionDir))
		}
		opener = browser.New(opts...)
	}

	handleBrowserOpen(consoleURL, skipOpen, opener)

	return nil
}

// handleBrowserOpen handles opening the console URL in the browser or displaying it.
func handleBrowserOpen(consoleURL string, skipOpen bool, opener browser.Opener) {
	defer perf.Track(nil, "auth.handleBrowserOpen")()

	if !skipOpen && !telemetry.IsCI() && opener != nil {
		ui.Writeln("")
		if err := opener.Open(consoleURL); err != nil {
			// Show URL on error so user can manually open it.
			printConsoleURL(consoleURL)
			ui.Warningf("Failed to open browser: %v", err)
			ui.Writeln("Use the link above to open the console manually.")
		} else {
			ui.Success("Opened console in browser")
		}
	} else {
		// User explicitly skipped opening or running in CI, so show the URL.
		ui.Writeln("")
		printConsoleURL(consoleURL)
	}
}

// printConsoleInfo prints formatted console information using lipgloss.
func printConsoleInfo(whoami *types.WhoamiInfo, duration time.Duration, showURL bool, consoleURL string) {
	defer perf.Track(nil, "auth.printConsoleInfo")()

	// Define styles.
	headerStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).Bold(true)
	labelStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).Width(ConsoleLabelWidth)
	valueStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextPrimary))

	// Print header.
	ui.Writef("\n%s\n\n", headerStyle.Render("Console URL Generated"))

	// Print fields.
	ui.Writef(ConsoleOutputFormat, labelStyle.Render("Provider:"), valueStyle.Render(whoami.Provider))
	ui.Writef(ConsoleOutputFormat, labelStyle.Render("Identity:"), valueStyle.Render(whoami.Identity))

	if whoami.Account != "" {
		ui.Writef(ConsoleOutputFormat, labelStyle.Render("Account:"), valueStyle.Render(whoami.Account))
	}

	if duration > 0 {
		// Calculate expiration time.
		expiresAt := time.Now().Add(duration)
		ui.Writef(ConsoleOutputFormat, labelStyle.Render("Session Duration:"), valueStyle.Render(duration.String()))
		ui.Writef(ConsoleOutputFormat, labelStyle.Render("Session Expires:"), valueStyle.Render(expiresAt.Format("2006-01-02 15:04:05 MST")))
	}

	// Only print URL if requested (for error cases or --no-open).
	if showURL && consoleURL != "" {
		printConsoleURL(consoleURL)
	}
}

// consoleLinkLabel introduces the console URL and is the clickable text when
// the URL is delivered as a terminal hyperlink.
const consoleLinkLabel = "Open console"

// printConsoleURL hands the console sign-in URL to the user. Federation URLs
// run to well over a thousand characters, so the URL is delivered in the form
// `settings.terminal.links` selects: a short clickable link, a clipboard copy,
// or the raw URL.
func printConsoleURL(consoleURL string) {
	defer perf.Track(nil, "auth.printConsoleURL")()

	ui.Writeln("")
	ui.WriteLinkPrompt(ui.LinkPrompt{URL: consoleURL, Label: consoleLinkLabel})
}

// getConsoleProvider returns a ConsoleAccessProvider for the given identity.
func getConsoleProvider(authManager types.AuthManager, identityName string) (types.ConsoleAccessProvider, error) {
	defer perf.Track(nil, "auth.getConsoleProvider")()

	// Get provider kind for the identity.
	providerKind, err := authManager.GetProviderKindForIdentity(identityName)
	if err != nil {
		return nil, fmt.Errorf("failed to get provider kind: %w", err)
	}

	// Check if provider supports console access based on kind.
	switch providerKind {
	case types.ProviderKindAWSIAMIdentityCenter, types.ProviderKindAWSSAML, types.ProviderKindAWSUser,
		types.IdentityKindAWSCredentialProcess:
		// Return AWS console URL generator with default HTTP client. The generator requires a
		// session token, so credential_process helpers must return temporary credentials.
		generator := awsAuth.NewConsoleURLGenerator(nil)
		return generator, nil
	case types.ProviderKindAzureOIDC, types.ProviderKindAzureCLI, types.ProviderKindAzureDeviceCode, types.ProviderKindAzureInteractive:
		// Return Azure console URL generator.
		generator := azureAuth.NewConsoleURLGenerator()
		return generator, nil
	case types.ProviderKindGCPOIDC:
		return nil, fmt.Errorf("%w: GCP console access not yet implemented (coming soon)", errUtils.ErrProviderNotSupported)
	default:
		return nil, fmt.Errorf("%w: provider %q does not support web console access", errUtils.ErrProviderNotSupported, providerKind)
	}
}

// initializeAuthManager loads config and creates the auth manager.
// Returns the auth manager and the full atmos config (needed for realm and console settings).
func initializeAuthManager(cmd *cobra.Command, v *viper.Viper) (types.AuthManager, *schema.AtmosConfiguration, error) {
	defer perf.Track(nil, "auth.initializeAuthManager")()

	// Parse global flags and build ConfigAndStacksInfo to honor --base-path, --config, --config-path, --profile.
	configAndStacksInfo := BuildConfigAndStacksInfo(cmd, v)

	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, false)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: failed to load atmos config: %w", errUtils.ErrAuthConsole, err)
	}

	authManager, err := CreateAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: failed to create auth manager: %w", errUtils.ErrAuthConsole, err)
	}

	return authManager, &atmosConfig, nil
}

// resolveIdentityName gets identity from flag or uses default.
func resolveIdentityName(cmd *cobra.Command, v *viper.Viper, authManager types.AuthManager) (string, error) {
	defer perf.Track(nil, "auth.resolveIdentityName")()

	// Get identity from flag or use default.
	identityName := GetIdentityFromFlags(cmd)

	// If flag wasn't provided, check Viper for env var fallback.
	if identityName == "" {
		identityName = v.GetString(IdentityFlagName)
	}

	// `--identity=false` disables authentication, which leaves no console to open.
	if err := checkIdentityNotDisabled("console", identityName); err != nil {
		return "", err
	}

	// Check if user wants to interactively select identity.
	forceSelect := identityName == IdentityFlagSelectValue

	if identityName != "" && !forceSelect {
		return identityName, nil
	}

	identityName, err := authManager.GetDefaultIdentity(forceSelect)
	if err != nil {
		// Multi-%w keeps both sentinels in the chain so
		// maybeOfferProfileFallbackOnAuthConfigError can still detect
		// ErrNoDefaultIdentity / ErrNoIdentitiesAvailable / ErrNoProvidersAvailable.
		return "", fmt.Errorf("%w: failed to get default identity: %w", errUtils.ErrAuthConsole, err)
	}

	if identityName == "" {
		// Surface ErrNoDefaultIdentity in the chain so the profile-fallback
		// dispatcher recognises this state and can offer a `--profile <name>`
		// suggestion when applicable.
		return "", fmt.Errorf("%w: no default identity configured: %w", errUtils.ErrAuthConsole, errUtils.ErrNoDefaultIdentity)
	}

	return identityName, nil
}

// retrieveCredentials retrieves credentials from whoami info.
// The authConfig is threaded through so the keyring backend honors
// auth.keyring.type (issue #2544) when retrieving by reference.
func retrieveCredentials(whoami *types.WhoamiInfo, authConfig *schema.AuthConfig) (types.ICredentials, error) {
	defer perf.Track(nil, "auth.retrieveCredentials")()

	switch {
	case whoami.Credentials != nil:
		return whoami.Credentials, nil
	case whoami.CredentialsRef != "":
		credStore := credentials.NewCredentialStoreWithConfig(authConfig)
		// Use realm from whoami info for credential retrieval.
		creds, err := credStore.Retrieve(whoami.CredentialsRef, whoami.Realm)
		if err != nil {
			return nil, fmt.Errorf("%w: failed to retrieve credentials from store: %w", errUtils.ErrAuthConsole, err)
		}
		return creds, nil
	default:
		return nil, fmt.Errorf("%w: no credentials available", errUtils.ErrAuthConsole)
	}
}

// resolveConsoleDuration resolves console session duration from flag or provider config.
// Flag takes precedence over provider configuration.
func resolveConsoleDuration(cmd *cobra.Command, authManager types.AuthManager, providerName string, flagDuration time.Duration) (time.Duration, error) {
	defer perf.Track(nil, "auth.resolveConsoleDuration")()

	// Check if flag was explicitly set by user.
	if cmd.Flags().Changed("duration") {
		return flagDuration, nil
	}

	// Get provider configuration.
	providers := authManager.GetProviders()
	provider, exists := providers[providerName]
	if !exists {
		// No provider config found, use default from flag.
		return flagDuration, nil
	}

	// Check if provider has console configuration.
	if provider.Console == nil || provider.Console.SessionDuration == "" {
		// No console config, use default from flag.
		return flagDuration, nil
	}

	// Parse provider's session duration.
	duration, err := durationpkg.ParseDuration(provider.Console.SessionDuration)
	if err != nil {
		return 0, fmt.Errorf("invalid session_duration in provider %q console config: %w", providerName, err)
	}

	return duration, nil
}

// consoleSessionDir returns an XDG data directory for an isolated browser session.
// The directory is deterministic based on realm+identity, so the same identity
// reuses its browser profile across invocations.
func consoleSessionDir(realm, identityName string) (string, error) {
	defer perf.Track(nil, "auth.consoleSessionDir")()

	h := sha256.Sum256([]byte(realm + "/" + identityName))
	dirName := hex.EncodeToString(h[:8])
	return xdg.GetXDGDataDir(filepath.Join("console", "sessions", dirName), xdg.DefaultCacheDirPerm)
}

// resolveConsoleIsolated resolves whether to use isolated browser sessions.
// Flag takes precedence over auth.console.isolated config.
func resolveConsoleIsolated(cmd *cobra.Command, v *viper.Viper, atmosConfig *schema.AtmosConfiguration) bool {
	defer perf.Track(nil, "auth.resolveConsoleIsolated")()

	// Flag explicitly set by user takes precedence.
	if cmd.Flags().Changed("isolated") {
		return v.GetBool("isolated")
	}

	// Check auth.console config.
	if atmosConfig.Auth.Console != nil && atmosConfig.Auth.Console.Isolated != nil {
		return *atmosConfig.Auth.Console.Isolated
	}

	// Default: no isolation (backward-compatible).
	return false
}

// destinationFlagCompletion provides shell completion for the --destination flag.
// Returns AWS service aliases for autocomplete suggestions.
func destinationFlagCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	// Get all available AWS service aliases.
	aliases := awsAuth.GetAvailableAliases()
	return aliases, cobra.ShellCompDirectiveNoFileComp
}
