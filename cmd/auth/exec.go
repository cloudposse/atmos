package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/shell"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

// revokeOnExitTimeout bounds command-end revocation across all linked integrations.
const revokeOnExitTimeout = 30 * time.Second

// authExecContext bundles what command-end teardown needs after running the command.
type authExecContext struct {
	envList             []string
	authManager         auth.AuthManager
	identity            string
	revokeOnExitDefault *bool
	credentialDir       string
	ctx                 context.Context
	releaseSignals      func()
}

// execParser handles flags for the exec command.
var execParser *flags.StandardParser

// authExecCmd executes a command with authentication environment variables.
var authExecCmd = &cobra.Command{
	Use:   "exec -- <command> [args...]",
	Short: "Execute a command with authentication environment variables.",
	Long:  "Execute a command with the authenticated identity's environment variables set. Use `--` to separate Atmos flags from the command and its arguments.",
	Example: `  # Run terraform with the authenticated identity
  atmos auth exec -- terraform plan -var-file=env.tfvars

  # Run aws CLI with a specific identity
  atmos auth exec --identity prod -- aws s3 ls`,
	Args:               cobra.MinimumNArgs(0), // We validate after "--" separator.
	FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: false},
	RunE:               executeAuthExecCommand,
}

func init() {
	defer perf.Track(nil, "auth.exec.init")()

	// Create parser with no additional flags.
	// NOTE: --identity is inherited from parent authCmd as a persistent flag.
	execParser = flags.NewStandardParser()

	// Register flags with the command (none for exec, but required for consistency).
	execParser.RegisterFlags(authExecCmd)

	// Bind to Viper for environment variable support.
	if err := execParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Add to parent command.
	authCmd.AddCommand(authExecCmd)
	internal.RegisterCommandMetadata(
		authExecCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/auth/exec"),
	)
}

// executeAuthExecCommand is the main execution function for auth exec command.
func executeAuthExecCommand(cmd *cobra.Command, args []string) (resultErr error) {
	defer perf.Track(nil, "auth.executeAuthExecCommand")()

	handleHelpRequest(cmd, args)

	if err := validateAuthExecArgs(cmd, args); err != nil {
		return err
	}

	// Skip stack validation since auth exec only needs auth configuration, not stack manifests.
	if err := internal.ValidateAtmosConfig(internal.WithStackValidation(false)); err != nil {
		return err
	}

	// Bind parsed flags to Viper for precedence.
	v := viper.GetViper()
	if err := execParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	// Get command args from SeparatedArgs (everything after "--").
	commandArgs := getSeparatedArgsForExec(cmd)

	// Validate command args before attempting authentication.
	if len(commandArgs) == 0 {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrNoCommandSpecified, errUtils.ErrInvalidSubcommand)
	}

	// Prepare the authenticated environment.
	execCtx, err := prepareAuthenticatedEnv(cmd, v)
	if err != nil {
		return err
	}

	// Remove GitLab-derived credential files after the child finishes, preserving
	// its exit status while also reporting any cleanup failure.
	defer func() {
		if cleanupErr := cleanupGitLabAuthExec(execCtx); cleanupErr != nil {
			resultErr = errors.Join(resultErr, cleanupErr)
		}
	}()

	// Revoke ephemeral (github/sts) tokens at command-end so brokered credentials
	// don't outlive the command. Gated on CI and revoke_on_exit (default true);
	// set revoke_on_exit: false to keep credentials for a separate step.
	defer revokeEphemeralAuthExec(execCtx)

	// Execute the command with authentication environment.
	if execCtx.credentialDir != "" {
		return shell.RunCommandContext(execCtx.ctx, commandArgs, execCtx.envList)
	}
	return shell.RunCommand(commandArgs, execCtx.envList)
}

// revokeEphemeralAuthExec performs command-end revocation of ephemeral auth
// integrations (github/sts) for the resolved identity. No-op when not in CI,
// when there is no auth manager, or when no identity was resolved.
func revokeEphemeralAuthExec(execCtx *authExecContext) {
	defer perf.Track(nil, "auth.exec.revokeEphemeralAuthExec")()

	if execCtx == nil || execCtx.authManager == nil || execCtx.identity == "" {
		return
	}
	if !telemetry.IsCI() {
		return
	}
	// Revocation must still reach the broker after the command was interrupted,
	// but must not outlive a bounded window while signal ownership is held.
	revokeCtx, cancel := context.WithTimeout(context.Background(), revokeOnExitTimeout)
	defer cancel()
	if err := execCtx.authManager.RevokeEphemeralIntegrations(revokeCtx, execCtx.identity, execCtx.revokeOnExitDefault); err != nil {
		log.Debug("Command-end ephemeral revoke encountered errors", "identity", execCtx.identity, "error", err)
	}
}

// unauthenticatedExecContext is the exec context when authentication is
// disabled: the OS environment plus the global env from atmos.yaml, with no
// identity, so nothing is authenticated and nothing is revoked afterwards.
func unauthenticatedExecContext(atmosConfig *schema.AtmosConfiguration) *authExecContext {
	log.Debug("Authentication disabled; running the command without Atmos credentials")
	return &authExecContext{envList: envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env)}
}

// prepareAuthenticatedEnv loads config, authenticates, and prepares the shell
// environment. Returns the sanitized env list (os.Environ + global env + auth
// vars, with credential leaks removed) for direct use as the child process's
// Env so order is preserved and no duplicate-key collisions are introduced.
func prepareAuthenticatedEnv(cmd *cobra.Command, v *viper.Viper) (execCtx *authExecContext, resultErr error) {
	defer perf.Track(nil, "auth.exec.prepareAuthenticatedEnv")()

	// Parse global flags and build ConfigAndStacksInfo to honor --base-path, --config, --config-path, --profile.
	configAndStacksInfo := BuildConfigAndStacksInfo(cmd, v)

	// Load atmos configuration (processStacks=false since auth commands don't require stack manifests).
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, false)
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAtmosConfig, err)
	}

	// `--identity=false` / `ATMOS_IDENTITY=false` disables Atmos authentication:
	// run the command with the ambient environment so cloud SDKs use their own
	// default credential resolution.
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if resolveIdentityRequest(cmd, v).disabled() {
		if err := guard.UnmanagedEnvironment(ctx); err != nil {
			return nil, err
		}
		return unauthenticatedExecContext(&atmosConfig), nil
	}

	// Create auth manager.
	authManager, err := CreateAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}

	// Capture the global revoke_on_exit default for command-end teardown.
	revokeOnExitDefault := atmosConfig.Settings.Pro.GitSTS.RevokeOnExit

	// Get identity from flag or use default.
	identityName, err := resolveIdentityNameForExec(cmd, v, authManager)
	if err != nil {
		return nil, maybeOfferProfileFallbackOnAuthConfigError(ctx, authManager, err)
	}

	execCtx = &authExecContext{
		authManager:         authManager,
		identity:            identityName,
		revokeOnExitDefault: revokeOnExitDefault,
		ctx:                 ctx,
	}
	// Capture setup state now: an error return sets the named execCtx to nil.
	defer cleanupFailedGitLabAuthExec(execCtx, &resultErr)

	if err = prepareGitLabAuthExec(execCtx, &atmosConfig); err != nil {
		return nil, errUtils.EnsureAuthenticationFailed(err)
	}
	identityName, authManager, ctx = execCtx.identity, execCtx.authManager, execCtx.ctx

	if err := authenticateForExec(ctx, execCtx); err != nil {
		return nil, err
	}

	// Prepare shell environment with file-based credentials.
	// Start with current OS environment + global env from atmos.yaml and let
	// PrepareShellEnvironment configure auth. The returned env list is already
	// sanitised (IRSA/credential leaks removed) — pass it through verbatim.
	baseEnv := envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env)
	envList, err := authManager.PrepareShellEnvironment(ctx, identityName, baseEnv)
	if err != nil {
		revokeEphemeralAuthExec(execCtx)
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrPrepareShellEnvironment, err)
	}

	execCtx.envList = envList
	if execCtx.credentialDir != "" {
		execCtx.envList = envpkg.UpdateEnvVar(envList, auth.AuthExecCredentialFilesBasePathEnv, execCtx.credentialDir)
	}
	return execCtx, nil
}

// authenticateForExec keeps other providers' passive cache lookup while requiring
// GitLab to authenticate through the current invocation's credential chain.
func authenticateForExec(ctx context.Context, execCtx *authExecContext) error {
	var err error

	// GitLab must authenticate with the current job token, never a previous job's files.
	// Every authentication of a GitLab chain exchanges the current job token.
	if execCtx.credentialDir == "" {
		_, err = execCtx.authManager.GetCachedCredentials(ctx, execCtx.identity)
		if guard.IsCredentialPolicyFailure(err) {
			return err
		}
	}
	if execCtx.credentialDir != "" || err != nil {
		log.Debug("Authenticating identity", "identity", execCtx.identity)
		_, err = execCtx.authManager.Authenticate(ctx, execCtx.identity)
		if err != nil {
			// Check for user cancellation - return clean error without wrapping.
			if errors.Is(err, errUtils.ErrUserAborted) {
				return errUtils.ErrUserAborted
			}
			return errUtils.EnsureAuthenticationFailed(err)
		}
	}

	return nil
}

// resolveIdentityNameForExec resolves the identity name from flags, viper, or prompts for selection.
func resolveIdentityNameForExec(cmd *cobra.Command, v *viper.Viper, authManager auth.AuthManager) (string, error) {
	defer perf.Track(nil, "auth.exec.resolveIdentityNameForExec")()

	// Get identity from flag using the helper that handles NoOptDefVal quirk.
	identityName := GetIdentityFromFlags(cmd)

	// If flag wasn't provided, check Viper for env var fallback.
	if identityName == "" {
		identityName = v.GetString(IdentityFlagName)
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

// validateAuthExecArgs rejects positional args that aren't located strictly
// after `--`. Cobra's ArgsLenAtDash returns -1 when no "--" appears, 0 when
// "--" is the first non-flag token, and >0 when N positional args appeared
// before "--".
//
// Without this guard, getSeparatedArgsForExec() returns args[dashIndex:] and
// silently drops anything before "--": `atmos auth exec aws -- s3 ls` would run
// `s3 ls`. This mirrors validateAuthShellArgs. The correct invocation is
// `atmos auth exec -- aws s3 ls`.
func validateAuthExecArgs(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "auth.exec.validateAuthExecArgs")()

	dashIndex := cmd.ArgsLenAtDash()
	if len(args) > 0 && (dashIndex == -1 || dashIndex > 0) {
		return fmt.Errorf("%w: place the command and all of its arguments after `--`, e.g. `atmos auth exec -- aws s3 ls`",
			errUtils.ErrInvalidArguments)
	}
	return nil
}

// getSeparatedArgsForExec returns args after "--" separator for the exec command.
// Uses Cobra's ArgsLenAtDash() to properly handle the separator.
func getSeparatedArgsForExec(cmd *cobra.Command) []string {
	defer perf.Track(nil, "auth.exec.getSeparatedArgsForExec")()

	// Get args after command parsing.
	args := cmd.Flags().Args()
	dashIndex := cmd.Flags().ArgsLenAtDash()

	if dashIndex >= 0 && dashIndex < len(args) {
		return args[dashIndex:]
	}
	return nil
}
