package auth

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/shell"
)

const (
	shellFlagName = "shell"
)

// shellParser handles flags for the shell command.
var shellParser *flags.StandardParser

//go:embed markdown/atmos_auth_shell_usage.md
var authShellUsageMarkdown string

// authShellCmd launches an interactive shell with authentication environment variables.
var authShellCmd = &cobra.Command{
	Use:   "shell [-- [shell args...]]",
	Short: "Launch an interactive shell with authentication environment variables.",
	Long: `The 'atmos auth shell' command authenticates with the specified identity and launches an interactive shell with the authentication environment variables configured.

In this shell, you can execute commands that require cloud credentials without needing to manually configure authentication. The shell's environment is configured for your authenticated identity. For file-backed AWS identities, AWS_SHARED_CREDENTIALS_FILE, AWS_CONFIG_FILE and AWS_PROFILE point at Atmos-managed credential files; the access keys stay in those files and are not exported as environment variables. The aws/ambient identity is the exception: it keeps its inherited credential environment (such as AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY) and sets no Atmos-managed credential files or AWS_PROFILE.

Use "--" to separate Atmos flags from shell arguments that should be passed through.`,
	Example:            authShellUsageMarkdown,
	FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: false},
	ValidArgsFunction:  cobra.NoFileCompletions,
	RunE:               executeAuthShellCommand,
}

func init() {
	defer perf.Track(nil, "auth.shell.init")()

	// Create parser with shell-specific flags.
	// NOTE: --identity is inherited from parent authCmd as a persistent flag.
	shellParser = flags.NewStandardParser(
		flags.WithStringFlag(shellFlagName, "", "", "Specify the shell to use (defaults to $SHELL, then bash, then sh)"),
		flags.WithEnvVars(shellFlagName, "ATMOS_SHELL", "SHELL"),
	)

	// Register flags with the command.
	shellParser.RegisterFlags(authShellCmd)

	// Bind to Viper for environment variable support.
	if err := shellParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Add to parent command.
	authCmd.AddCommand(authShellCmd)
	internal.RegisterCommandMetadata(
		authShellCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/auth/shell"),
	)
}

// executeAuthShellCommand is the main execution function for auth shell command.
func executeAuthShellCommand(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "auth.executeAuthShellCommand")()

	handleHelpRequest(cmd, args)

	if err := validateAuthShellArgs(cmd, args); err != nil {
		return err
	}

	if err := internal.ValidateAtmosConfig(); err != nil {
		return err
	}

	// Bind parsed flags to Viper for precedence.
	v := viper.GetViper()
	if err := shellParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	// Parse global flags and build ConfigAndStacksInfo to honor --base-path, --config, --config-path, --profile.
	configAndStacksInfo := BuildConfigAndStacksInfo(cmd, v)

	// Load atmos configuration (processStacks=false since auth commands don't require stack manifests).
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, false)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAtmosConfig, err)
	}
	atmosConfigPtr := &atmosConfig

	// Create auth manager.
	authManager, err := CreateAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}

	// Get identity from flag or use default.
	identityName, err := resolveIdentityNameForShell(cmd, v, authManager)
	if err != nil {
		return maybeOfferProfileFallbackOnAuthConfigError(context.Background(), authManager, err)
	}

	return runAuthenticatedShell(cmd, v, authManager, identityName, atmosConfigPtr)
}

// runAuthenticatedShell owns temporary credentials until the shell has exited.
func runAuthenticatedShell(cmd *cobra.Command, v *viper.Viper, authManager auth.AuthManager,
	identityName string, atmosConfig *schema.AtmosConfiguration,
) (resultErr error) {
	scope := &authExecContext{ctx: cmd.Context(), authManager: authManager, identity: identityName}
	setupComplete := false
	childHandledShutdown := false
	defer func() { finishAuthShell(scope, &resultErr, setupComplete, childHandledShutdown) }()
	if err := prepareAuthCredentialScope(scope, atmosConfig, "atmos-auth-shell-"); err != nil {
		return errUtils.EnsureAuthenticationFailed(err)
	}
	envList, providerName, err := prepareShellEnvironment(scope.ctx, scope.authManager, scope.identity, atmosConfig)
	if err != nil {
		return err
	}
	var options []shell.SessionOption
	if scope.credentialDir != "" {
		envList = envpkg.UpdateEnvVar(envList, auth.AuthExecCredentialFilesBasePathEnv, scope.credentialDir)
		options = append(options, shell.WithSessionContext(scope.ctx))
	} else {
		options = append(options, shell.WithSessionGlobals(atmosConfig.Env))
	}
	setupComplete = true
	childHandledShutdown, resultErr = exec.ExecAuthShellCommand(atmosConfig, scope.identity, providerName, envList,
		v.GetString(shellFlagName), getSeparatedArgs(cmd), options...)
	return resultErr
}

func finishAuthShell(scope *authExecContext, resultErr *error, setupComplete, childHandledShutdown bool) {
	if !setupComplete {
		cleanupFailedAuthCredentialScope(scope, resultErr)
		return
	}
	cleanupFinishedAuthExec(scope, resultErr, childHandledShutdown)
}

// resolveIdentityNameForShell resolves the identity name from flags, viper, or prompts for selection.
func resolveIdentityNameForShell(cmd *cobra.Command, v *viper.Viper, authManager auth.AuthManager) (string, error) {
	defer perf.Track(nil, "auth.shell.resolveIdentityNameForShell")()

	// Get identity from flag using the helper that handles NoOptDefVal quirk.
	identityName := GetIdentityFromFlags(cmd)

	// If flag wasn't provided, check Viper for env var fallback.
	if identityName == "" {
		identityName = v.GetString(IdentityFlagName)
	}

	// `--identity=false` disables authentication; an unauthenticated shell is
	// just the user's own shell, so reject it instead of looking up "false".
	if err := checkIdentityNotDisabled("shell", identityName); err != nil {
		return "", err
	}

	// Check if user wants to interactively select identity.
	forceSelect := identityName == IdentityFlagSelectValue

	if identityName == "" || forceSelect {
		defaultIdentity, err := authManager.GetDefaultIdentity(forceSelect)
		if err != nil {
			return "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrNoDefaultIdentity, err)
		}
		identityName = defaultIdentity
	}

	return identityName, nil
}

// prepareShellEnvironment authenticates and prepares the shell environment.
// Returns the sanitized environment list (os.Environ + global env + auth vars,
// with credential leaks removed) for use by ExecAuthShellCommand directly.
func prepareShellEnvironment(ctx context.Context, authManager auth.AuthManager, identityName string, atmosConfig *schema.AtmosConfiguration) ([]string, string, error) {
	defer perf.Track(nil, "auth.shell.prepareShellEnvironment")()

	// Try to use cached credentials first (passive check, no prompts).
	// Only authenticate if cached credentials are not available or expired.
	_, err := authManager.GetCachedCredentials(ctx, identityName)
	if guard.IsCredentialPolicyFailure(err) {
		return nil, "", err
	}
	if err != nil {
		log.Debug("No valid cached credentials found, authenticating", "identity", identityName, "error", err)
		// No valid cached credentials - perform full authentication.
		_, err = authManager.Authenticate(ctx, identityName)
		if err != nil {
			// Check for user cancellation - return clean error without wrapping.
			if errors.Is(err, errUtils.ErrUserAborted) {
				return nil, "", errUtils.ErrUserAborted
			}
			return nil, "", errUtils.EnsureAuthenticationFailed(err)
		}
	}

	// Prepare shell environment with file-based credentials.
	// Start with current OS environment + global env from atmos.yaml (consistent with exec.go).
	// PrepareShellEnvironment sanitizes the env (removes IRSA/credential vars) and adds auth vars.
	baseEnv := envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env)
	envList, err := authManager.PrepareShellEnvironment(ctx, identityName, baseEnv)
	if err != nil {
		return nil, "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrPrepareShellEnvironment, err)
	}

	// Get provider name from the identity to display in shell messages.
	providerName := authManager.GetProviderForIdentity(identityName)

	return envList, providerName, nil
}

// validateAuthShellArgs rejects mistyped positional args that aren't located
// strictly after `--`. Cobra's ArgsLenAtDash returns -1 when no "--" appears,
// 0 when "--" is the first non-flag token, and >0 when N positional args
// appeared before "--".
//
// Without this guard, getSeparatedArgs() returns args[dashIndex:] and silently
// drops anything before "--". E.g. `atmos auth shell bash` loses "bash"
// entirely, and `atmos auth shell bash -- -lc env` loses "bash" while only
// forwarding `-lc env`. Both are user mistakes; surface them up front. The
// correct invocations are:
//
//   - choose a shell:  `atmos auth shell --shell bash`
//   - pass shell args: `atmos auth shell -- -lc env`
func validateAuthShellArgs(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "auth.shell.validateAuthShellArgs")()

	dashIndex := cmd.ArgsLenAtDash()
	if len(args) > 0 && (dashIndex == -1 || dashIndex > 0) {
		return fmt.Errorf("%w: use `--shell` to choose a shell binary, and place shell args only after `--`",
			errUtils.ErrInvalidArguments)
	}
	return nil
}

// getSeparatedArgs returns args after "--" separator.
// Uses Cobra's ArgsLenAtDash() to properly handle the separator.
func getSeparatedArgs(cmd *cobra.Command) []string {
	defer perf.Track(nil, "auth.shell.getSeparatedArgs")()

	// Get args after command parsing.
	args := cmd.Flags().Args()
	dashIndex := cmd.Flags().ArgsLenAtDash()

	if dashIndex >= 0 && dashIndex < len(args) {
		return args[dashIndex:]
	}
	return nil
}
