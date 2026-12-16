package cmd

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/samber/lo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	tuiUtils "github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/component/custom"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/customcommand"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/dependencies"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/expect"
	pkgFlags "github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/installer"
	ioLayer "github.com/cloudposse/atmos/pkg/io"
	l "github.com/cloudposse/atmos/pkg/list"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/reexec"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/script/standalone"
	"github.com/cloudposse/atmos/pkg/taskgraph"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	terminalenv "github.com/cloudposse/atmos/pkg/terminal/env"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/upgrade"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/version"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
)

//go:embed markdown/getting_started.md
var gettingStartedMarkdown string

//go:embed markdown/missing_config_default.md
var missingConfigDefaultMarkdown string

//go:embed markdown/missing_config_found.md
var missingConfigFoundMarkdown string

// Define a constant for the dot string that appears multiple times.
const currentDirPath = "."

// equalsSign separates a flag name from its inline value (e.g. `--flag=value`).
const equalsSign = "="

const (
	customCommandKeyCommand  = "command"
	customCommandKeyIdentity = "identity"
	customCommandKeyStep     = "step"
	customCommandEnvStepType = "env"
	annotationDefaultChain   = "atmos.custom.default.chain"
	invalidCommandTitle      = "Invalid Command"
	commandsConfigDocURL     = "https://atmos.tools/cli/configuration/commands"
	// The annotationResolvedArgs annotation carries the JSON-encoded positional arguments, merged with
	// their defaults, from the pre-run hook to the executor.
	annotationResolvedArgs = "resolvedArgs"
)

var (
	errCustomCommandFlagNotRegistered      = errors.New("flag is not registered")
	errCustomCommandInvalidComponentConfig = errors.New("the command defines an invalid legacy component_config value")
)

// FlagStack is the name of the stack flag used across commands.
const FlagStack = "stack"

// ValidateConfig holds configuration options for Atmos validation.
// CheckStack determines whether stack configuration validation should be performed.
type ValidateConfig struct {
	CheckStack bool
	// Other configuration fields
}

type AtmosValidateOption func(*ValidateConfig)

func WithStackValidation(check bool) AtmosValidateOption {
	return func(cfg *ValidateConfig) {
		cfg.CheckStack = check
	}
}

// processCustomCommands registers custom commands defined in the Atmos configuration onto the given parent Cobra command.
//
// It reads the provided command definitions, reuses any existing top-level commands when appropriate, and adds new Cobra
// commands with their descriptions, persistent flags (including an `--identity` override), required-flag enforcement, and
// nested subcommands. The function mutates parentCommand by attaching the created commands and returns an error if any
// configuration cloning, flag setup, or recursive processing fails.
func processCustomCommands(
	atmosConfig schema.AtmosConfiguration,
	commands []schema.Command,
	parentCommand *cobra.Command,
) error {
	return processCustomCommandsWithWorkingDirectory(&atmosConfig, commands, parentCommand, "")
}

// processCustomCommandsWithWorkingDirectory registers custom commands recursively.
// A child command inherits its parent's working_directory unless it explicitly
// defines one of its own.
func processCustomCommandsWithWorkingDirectory(
	atmosConfig *schema.AtmosConfiguration,
	commands []schema.Command,
	parentCommand *cobra.Command,
	parentWorkingDirectory string,
) error {
	var command *cobra.Command

	for _, commandCfg := range commands {
		// Clone the 'commandCfg' struct into a local variable because of the automatic closure in the `Run` function of the Cobra command.
		// Cloning will make a closure over the local variable 'commandConfig' which is different in each iteration.
		// https://www.calhoun.io/gotchas-and-common-mistakes-with-closures-in-go/
		// A step that failed to decode without failing the whole config load (for example an
		// unknown `retry:` key) makes only this command unusable: warn and register a stub.
		if loadErr := commandCfg.Steps.LoadError(); loadErr != nil {
			// Built-in behavior still wins when the custom steps could not be decoded.
			target := findSubcommand(parentCommand, commandCfg.Name)
			if target == nil {
				target = registerInvalidCustomCommand(parentCommand, &commandCfg, customCommandLoadError(commandCfg.Name, loadErr))
			}
			workingDirectory := commandCfg.WorkingDirectory
			if workingDirectory == "" {
				workingDirectory = parentWorkingDirectory
			}
			if err := processCustomCommandsWithWorkingDirectory(atmosConfig, commandCfg.Commands, target, workingDirectory); err != nil {
				return err
			}
			continue
		}
		commandConfig, err := cloneCommand(&commandCfg)
		if err != nil {
			return err
		}
		if commandConfig.WorkingDirectory == "" {
			commandConfig.WorkingDirectory = parentWorkingDirectory
		}

		// Check if the parent already has a subcommand with this name (built-in or previously added).
		// If so, reuse it to allow custom subcommands to merge into built-in namespaces.
		existing := findSubcommand(parentCommand, commandConfig.Name)
		if existing != nil {
			if len(commandConfig.Steps) > 0 {
				// The custom command collides with a built-in and defines steps, which are
				// ignored (built-in behavior wins; see PR #2191). Defer the warning until the
				// conflicting command is actually invoked instead of emitting it here:
				// processCustomCommands runs during root init for nearly every Atmos invocation,
				// so emitting at registration printed the warning even for unrelated commands
				// (e.g. `atmos list stacks`), polluting stderr in scripting and CI.
				// See https://github.com/cloudposse/atmos/issues/2102.
				//
				// TODO(#2102): when `override:`/`invoke:` lands (custom-command-builtin-override PRD),
				// skip this warning for commands that opt into running their steps, since the
				// "custom steps ignored" message would then be wrong.
				warnStepsConflictOnRun(existing, commandConfig.Name)
			}
			command = existing
		} else {
			// Create new custom command with flag validation.
			customCommand, err := createCustomCommand(atmosConfig, commandConfig, parentCommand)
			if err != nil {
				// A flag with an unsupported type or an unusable default makes only this command
				// unusable, so it must not abort startup for every other command, including
				// `--help`. Warn, and register a stub that reports the same error when the user
				// invokes this command by name. Flag-name conflicts with built-in flags stay fatal.
				if errors.Is(err, errUtils.ErrCustomCommandFlagType) || errors.Is(err, errUtils.ErrCustomCommandFlagDefault) ||
					errors.Is(err, errUtils.ErrCustomCommandFlagConflict) {
					stub := registerInvalidCustomCommand(parentCommand, commandConfig, err)
					if err := processCustomCommandsWithWorkingDirectory(atmosConfig, commandConfig.Commands, stub, commandConfig.WorkingDirectory); err != nil {
						return err
					}
					continue
				}
				return err
			}
			parentCommand.AddCommand(customCommand)
			command = customCommand
		}

		err = processCustomCommandsWithWorkingDirectory(atmosConfig, commandConfig.Commands, command, commandConfig.WorkingDirectory)
		if err != nil {
			return err
		}
	}

	return nil
}

// registerInvalidCustomCommand warns that a custom command is invalid and registers a stub in its
// place, so the rest of the commands keep working and the error still reaches the user who runs it.
func registerInvalidCustomCommand(parentCommand *cobra.Command, commandConfig *schema.Command, cause error) *cobra.Command {
	log.Warn("Skipping invalid custom command; running it reports the error", customCommandKeyCommand, commandConfig.Name, "error", cause.Error())
	stub := newInvalidCustomCommandStub(commandConfig, cause)
	parentCommand.AddCommand(stub)
	return stub
}

// customCommandLoadError wraps a step decode problem with the command it belongs to and, for a
// retry problem, the keys a `retry:` block accepts.
func customCommandLoadError(commandName string, loadErr error) error {
	builder := errUtils.Build(loadErr).
		WithExplanationf("Custom command `%s` has a step that cannot be used: %s.", commandName, loadErr).
		WithContext(customCommandKeyCommand, commandName)
	if errors.Is(loadErr, schema.ErrInvalidRetryConfig) {
		builder = builder.WithHintf("Valid retry fields: %s.", strings.Join(schema.RetryFieldNames(), ", "))
	}
	return builder.Err()
}

// newInvalidCustomCommandStub returns a command that stands in for a custom command whose
// configuration is invalid. It takes any flags and arguments and fails with the stored error, so the
// problem is reported when the user runs the command instead of being lost to a startup warning.
func newInvalidCustomCommandStub(commandConfig *schema.Command, cause error) *cobra.Command {
	stub := &cobra.Command{
		Use:                commandConfig.Name,
		Aliases:            commandConfig.Aliases,
		Hidden:             commandConfig.Internal,
		Short:              commandConfig.Description,
		Long:               commandConfig.Description,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		Annotations: map[string]string{
			annotationCustomCommand: annotationValueTrue,
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return cause
		},
	}
	applyCustomCommandMetadata(stub, commandConfig)
	return stub
}

// processCommandAliases registers command aliases from the provided configuration as subcommands of
// parentCommand. When topLevel is true, aliases that would shadow existing top-level commands are
// skipped. Each created alias executes the target command in a separate process using the current
// executable, strips any --chdir / -C flags from the forwarded arguments, and removes ATMOS_CHDIR
// from the child environment to avoid reapplying the parent's working-directory change.
func processCommandAliases(
	atmosConfig schema.AtmosConfiguration,
	aliases schema.CommandAliases,
	parentCommand *cobra.Command,
	topLevel bool,
) error {
	existingTopLevelCommands := make(map[string]*cobra.Command)

	if topLevel {
		existingTopLevelCommands = getTopLevelCommands()
	}

	for k, v := range aliases {
		alias := strings.TrimSpace(k)

		if existing, exist := existingTopLevelCommands[alias]; exist && topLevel {
			if !isCustomCommand(existing) {
				continue
			}
			parentCommand.RemoveCommand(existing)
		}

		if topLevel {
			aliasCmd := strings.TrimSpace(v)
			aliasFor := fmt.Sprintf("alias for `%s`", aliasCmd)

			aliasCommand := &cobra.Command{
				Use:                alias,
				Short:              aliasFor,
				Long:               aliasFor,
				FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
				Annotations: map[string]string{
					"configAlias": aliasCmd, // marks as CLI config alias, stores target command
				},
				Run: func(cmd *cobra.Command, args []string) {
					err := cmd.ParseFlags(args)
					errUtils.CheckErrorPrintAndExit(err, "", "")

					// Use os.Executable() to get the absolute path to the currently running binary.
					// This ensures that the same binary is used even when invoked via relative paths,
					// symlinks, or from different working directories.
					execPath, err := os.Executable()
					errUtils.CheckErrorPrintAndExit(err, "", "")

					// Filter out --chdir and -C flags from args before passing to the aliased command.
					// The chdir has already been processed by the parent atmos invocation, and passing
					// it again would cause the new process to try to chdir to a relative path that's
					// now invalid (since we already changed directories).
					filteredArgs := reexec.StripChdirArgs(args)

					// Filter out ATMOS_CHDIR from environment variables to prevent the child process
					// from re-applying the parent's chdir directive.
					filteredEnv := reexec.FilterChdirEnv(os.Environ())

					// Build command arguments: split aliasCmd into parts and append filteredArgs.
					// Use direct process execution instead of shell to avoid path escaping
					// issues on Windows where backslashes in paths are misinterpreted.
					cmdArgs := strings.Fields(aliasCmd)
					cmdArgs = append(cmdArgs, filteredArgs...)

					execCmd := exec.Command(execPath, cmdArgs...)
					execCmd.Dir = currentDirPath
					execCmd.Env = filteredEnv
					execCmd.Stdin = os.Stdin
					execCmd.Stdout = os.Stdout
					execCmd.Stderr = os.Stderr

					err = execCmd.Run()
					if err != nil {
						var exitErr *exec.ExitError
						if errors.As(err, &exitErr) {
							// Preserve the subprocess exit code.
							err = errUtils.WithExitCode(err, exitErr.ExitCode())
						}
						errUtils.CheckErrorPrintAndExit(err, "", "")
					}
				},
			}

			aliasCommand.DisableFlagParsing = true

			// Add the alias to the parent command
			parentCommand.AddCommand(aliasCommand)
		}
	}

	return nil
}

// emptyCustomCommandError identifies a command that can neither run nor dispatch.
type emptyCustomCommandError struct {
	commandPath string
}

func (e emptyCustomCommandError) Error() string {
	return fmt.Sprintf("The `%s` command has no steps or subcommands configured.", e.commandPath)
}

// preCustomCommand is run before a custom command is executed.
func preCustomCommand(
	cmd *cobra.Command,
	args []string,
	commandConfig *schema.Command,
) {
	var sb strings.Builder
	// Resolve defaults from positional arguments only. Cobra includes tokens
	// after -- in args; those belong exclusively to .TrailingArgs.
	args, _ = pkgFlags.SplitArgsAtDash(cmd, args)

	if shouldRunDefaultSubcommand(args, commandConfig) {
		// Cobra checks this command's required flags before Run dispatches to the default
		// subcommand, so ask for them here. Its positional arguments are not used on that path.
		if err := promptForMissingCustomFlags(cmd, commandConfig); err != nil {
			exitOrRecordDependencyErr(cmd, err, "", "")
		}
		return
	}

	// Ask for missing required arguments and flags that can be chosen from a list, before the
	// checks below and Cobra's own required-flag check reject them.
	args, err := promptForMissingCustomInputs(cmd, commandConfig, args)
	if err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	if len(commandConfig.Arguments) == 0 && len(commandConfig.Steps) == 0 {
		if len(commandConfig.Commands) > 0 {
			showErrorExampleFromMarkdown(cmd, "")
			return
		}
		err := emptyCustomCommandError{commandPath: cmd.CommandPath()}
		exitOrRecordDependencyErr(cmd, err, invalidCommandTitle, commandsConfigDocURL)
		return
	}

	// Check on many arguments required and have no default value
	requiredNoDefaultCount := 0
	for _, arg := range commandConfig.Arguments {
		if arg.Required && arg.Default == "" {
			requiredNoDefaultCount++
		}
	}

	// Check if the number of arguments provided is less than the required number of arguments
	if len(args) < requiredNoDefaultCount {
		sb.WriteString(
			fmt.Sprintf("Command requires at least %d argument(s) (no defaults provided for them):\n",
				requiredNoDefaultCount),
		)

		// List out which arguments are missing
		missingIndex := 1
		for _, arg := range commandConfig.Arguments {
			if arg.Required && arg.Default == "" {
				sb.WriteString(fmt.Sprintf("  %d. %s\n", missingIndex, arg.Name))
				missingIndex++
			}
		}
		if len(args) > 0 {
			sb.WriteString(fmt.Sprintf("\nReceived %d argument(s): %s\n", len(args), strings.Join(args, ", ")))
		}
		errUtils.CheckErrorPrintAndExit(errors.New(sb.String()), "", "")
	}

	// Merge user-supplied arguments with defaults. An optional argument with no default resolves
	// to an empty string.
	finalArgs, err := customcommand.ResolveArguments(commandConfig.Arguments, args)
	if err != nil {
		errUtils.CheckErrorPrintAndExit(err, "", "")
		return
	}
	// Set the resolved arguments as an annotation on the command. They are JSON-encoded so values
	// containing commas (or any other character) survive the trip to executeCustomCommand.
	encodedArgs, err := customcommand.EncodeArguments(finalArgs)
	if err != nil {
		errUtils.CheckErrorPrintAndExit(err, "", "")
		return
	}
	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string)
	}
	cmd.Annotations[annotationResolvedArgs] = encodedArgs

	// no "steps" means a sub command should be specified
	if len(commandConfig.Steps) == 0 {
		if err := cmd.Help(); err != nil {
			log.Trace("Failed to display command help", "error", err, customCommandKeyCommand, cmd.Name())
		}
		errUtils.Exit(0)
	}
}

func shouldRunDefaultSubcommand(args []string, commandConfig *schema.Command) bool {
	return len(args) == 0 &&
		strings.TrimSpace(commandConfig.Default) != "" &&
		len(commandConfig.Commands) > 0
}

func runDefaultSubcommand(cmd *cobra.Command, commandConfig *schema.Command, trailingArgs ...string) bool {
	defaultName := strings.TrimSpace(commandConfig.Default)
	if defaultName == "" {
		return false
	}

	chain := defaultSubcommandChain(cmd)
	if Contains(chain, commandConfig.Name) {
		err := errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanationf("Custom command %q has a recursive default subcommand chain", commandConfig.Name).
			WithHint("Remove the self-reference or cycle from the command's `default` settings").
			WithContext(customCommandKeyCommand, commandConfig.Name).
			WithContext("default", defaultName).
			Err()
		errUtils.CheckErrorPrintAndExit(err, invalidCommandTitle, commandsConfigDocURL)
		return true
	}

	subcommand := findSubcommand(cmd, defaultName)
	if subcommand == nil {
		err := errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanationf("Custom command %q declares default subcommand %q, but no matching subcommand exists", commandConfig.Name, defaultName).
			WithHint("Set `default` to one of the command's configured subcommands").
			WithContext(customCommandKeyCommand, commandConfig.Name).
			WithContext("default", defaultName).
			Err()
		errUtils.CheckErrorPrintAndExit(err, invalidCommandTitle, commandsConfigDocURL)
		return true
	}

	// A dependency of the subcommand on its own parent runs the parent again in this chain. When
	// that run reaches this default dispatch again, the chain loops and would never finish.
	if adapters.InDefaultDispatch(cmd.Context(), subcommand) {
		err := errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanationf("Custom command %q runs its default subcommand %q again through that subcommand's dependencies", commandConfig.Name, defaultName).
			WithHint("Remove the dependency on the parent, or give it `args` so the parent does not dispatch to its default subcommand").
			WithContext(customCommandKeyCommand, commandConfig.Name).
			WithContext("default", defaultName).
			Err()
		exitOrRecordDependencyErr(cmd, err, invalidCommandTitle, commandsConfigDocURL)
		return true
	}

	_ = subcommand.InheritedFlags()
	// Preserve the argument boundary when dispatching without Cobra's normal traversal.
	if len(trailingArgs) > 0 {
		errUtils.CheckErrorPrintAndExit(subcommand.ParseFlags(append([]string{"--"}, trailingArgs...)), "", "")
	}
	restoreChain := restoreDefaultSubcommandChain(subcommand, append(chain, commandConfig.Name))
	defer restoreChain()
	// A dependency dispatch of the subcommand itself may run at the same time; take the same
	// lifecycle lock so the two never overlap on its flags, context, or error sink. The lock is
	// taken on the parent's context, which records the locks this dispatch chain already holds:
	// a dependency of the subcommand on the parent then runs nested instead of deadlocking.
	lockedCtx, unlock := adapters.LockCommandContext(adapters.WithDefaultDispatch(cmd.Context(), subcommand), subcommand)
	defer unlock()
	// The subcommand runs on the parent's context, so a parent dispatched as a dependency keeps
	// its error sink: the subcommand then never prompts and reports failures to the dispatcher
	// instead of exiting. The dependencies-resolved marker is cleared, because the graph
	// expanded only the parent's dependencies; the subcommand still resolves its own.
	restoreContext := shareContext(lockedCtx, subcommand)
	defer restoreContext()

	restoreAdmission, err := internal.BeginNestedCommandAdmission(subcommand, trailingArgs)
	if err != nil {
		exitOrRecordDependencyErr(subcommand, err, "", "")
		return true
	}
	defer restoreAdmission()

	if subcommand.PreRunE != nil {
		errUtils.CheckErrorPrintAndExit(subcommand.PreRunE(subcommand, trailingArgs), "", "")
	} else if subcommand.PreRun != nil {
		subcommand.PreRun(subcommand, trailingArgs)
	}
	// A dependency's PreRun records its failure instead of exiting; stop before Run.
	if adapters.DependencyError(subcommand) != nil {
		return true
	}

	if subcommand.RunE != nil {
		errUtils.CheckErrorPrintAndExit(subcommand.RunE(subcommand, trailingArgs), "", "")
	} else if subcommand.Run != nil {
		subcommand.Run(subcommand, trailingArgs)
	} else if err := subcommand.Help(); err != nil {
		log.Trace("Failed to display default subcommand help", "error", err, customCommandKeyCommand, subcommand.Name())
	}

	return true
}

// shareContext runs to on ctx, the parent's context, with the dependencies-resolved marker
// cleared, and returns a function that restores to's own.
func shareContext(ctx context.Context, to *cobra.Command) func() {
	original := to.Context()
	to.SetContext(adapters.WithOwnDependencies(ctx))
	return func() { to.SetContext(original) }
}

func defaultSubcommandChain(cmd *cobra.Command) []string {
	if cmd.Annotations == nil {
		return nil
	}
	raw := strings.TrimSpace(cmd.Annotations[annotationDefaultChain])
	if raw == "" {
		return nil
	}
	return strings.Split(raw, "\n")
}

func restoreDefaultSubcommandChain(cmd *cobra.Command, chain []string) func() {
	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string)
	}
	previous, hadPrevious := cmd.Annotations[annotationDefaultChain]
	cmd.Annotations[annotationDefaultChain] = strings.Join(chain, "\n")
	return func() {
		if hadPrevious {
			cmd.Annotations[annotationDefaultChain] = previous
		} else {
			delete(cmd.Annotations, annotationDefaultChain)
		}
	}
}

// findSubcommand returns the existing subcommand of parent with the given name, or nil.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, c := range parent.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

// warnStepsConflictOnRun arranges for the "custom steps ignored" collision warning to be
// emitted only when the conflicting built-in command cmd is actually run, rather than at
// registration time. It wraps cmd.PreRunE (preserving any existing PreRunE/PreRun and honoring
// Cobra's precedence of PreRunE over PreRun) so the warning surfaces once, at the point the user
// invokes the colliding command. See https://github.com/cloudposse/atmos/issues/2102.
func warnStepsConflictOnRun(cmd *cobra.Command, customName string) {
	commandPath := cmd.CommandPath()
	prevPreRunE := cmd.PreRunE
	prevPreRun := cmd.PreRun

	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		ui.Warningf(
			"Custom command %q defines steps that conflict with built-in command %q; "+
				"built-in behavior preserved, custom steps ignored",
			customName, commandPath,
		)

		switch {
		case prevPreRunE != nil:
			return prevPreRunE(c, args)
		case prevPreRun != nil:
			prevPreRun(c, args)
		}
		return nil
	}
}

// createCustomCommand creates a new cobra command with flags from commandConfig,
// validating flag names and types for conflicts with parent command flags.
func createCustomCommand(
	atmosConfig *schema.AtmosConfiguration,
	commandConfig *schema.Command,
	parentCommand *cobra.Command,
) (*cobra.Command, error) {
	customCommand := &cobra.Command{
		Use:     customCommandUse(commandConfig),
		Aliases: commandConfig.Aliases,
		Hidden:  commandConfig.Internal,
		Short:   commandConfig.Description,
		Long:    commandConfig.Description,
		Args:    customCommandArgsValidator(commandConfig),
		Annotations: map[string]string{
			annotationCustomCommand: annotationValueTrue,
		},
		PreRun: func(cmd *cobra.Command, args []string) {
			// Runs before Cobra checks required flags, so an env value satisfies `required`.
			fromEnv, err := applyCustomFlagEnvironment(cmd)
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			warnDeprecatedCustomInputs(cmd, fromEnv)
			preCustomCommand(cmd, args, commandConfig)
		},
		Run: func(cmd *cobra.Command, args []string) {
			positionalArgs, trailingArgs := pkgFlags.SplitArgsAtDash(cmd, args)
			if shouldRunDefaultSubcommand(positionalArgs, commandConfig) && runDefaultSubcommand(cmd, commandConfig, trailingArgs...) {
				return
			}
			executeCustomCommand(*atmosConfig, cmd, args, parentCommand, commandConfig)
		},
	}
	customCommand.PersistentFlags().Bool("", false, doubleDashHint)
	setCustomCommandArgumentsAnnotation(customCommand, commandConfig)
	applyCustomCommandMetadata(customCommand, commandConfig)

	// Add --identity flag to all custom commands to allow runtime override. Uses the shared
	// flags.WithIdentityFlag() builder (rather than a hand-rolled PersistentFlags().String())
	// so custom commands get the same NoOptDefVal-driven interactive-selector behavior
	// (bare --identity) as every other Atmos command.
	registerCustomCommandIdentity(customCommand, parentCommand)
	AddIdentityCompletion(customCommand)

	if err := validateCustomCommandFlags(commandConfig, parentCommand); err != nil {
		return nil, err
	}

	if err := registerCustomCommandFlags(commandConfig, customCommand, parentCommand); err != nil {
		return nil, err
	}

	// Set ValidArgsFunction for first semantic-typed positional argument.
	setSemanticArgCompletion(customCommand, commandConfig)

	// Register completion for semantic-typed flags.
	registerSemanticFlagCompletions(customCommand, commandConfig)

	return customCommand, nil
}

func customCommandArgsValidator(commandConfig *schema.Command) cobra.PositionalArgs {
	if len(commandConfig.Arguments) == 0 {
		return pkgFlags.SeparatorAwareValidator(cobra.NoArgs)
	}

	requiredNoDefaultCount := 0
	for _, arg := range commandConfig.Arguments {
		if arg.Required && arg.Default == "" {
			requiredNoDefaultCount++
		}
	}

	exact := cobra.RangeArgs(requiredNoDefaultCount, len(commandConfig.Arguments))
	atMost := cobra.MaximumNArgs(len(commandConfig.Arguments))
	return pkgFlags.SeparatorAwareValidator(func(cmd *cobra.Command, args []string) error {
		// Without arguments a command with a default subcommand dispatches to it and does not
		// use its own positional arguments, so none are required on that path.
		if shouldRunDefaultSubcommand(args, commandConfig) {
			return nil
		}
		// Missing required arguments that can all be chosen interactively are left to the prompt
		// in PreRun; otherwise the count check reports them now.
		if len(args) < requiredNoDefaultCount && customArgumentsCanBePrompted(cmd, commandConfig, len(args)) {
			return atMost(cmd, args)
		}
		return exact(cmd, args)
	})
}

// validateCustomCommandFlags checks for duplicate flags and type conflicts
// between the custom command's flags and parent/inherited flags.
func validateCustomCommandFlags(commandConfig *schema.Command, parentCommand *cobra.Command) error {
	seen := make(map[string]bool)
	for i := range commandConfig.Flags {
		if err := validateFlag(commandConfig.Name, &commandConfig.Flags[i], seen, parentCommand); err != nil {
			return err
		}
	}
	return nil
}

// validateFlag checks a single flag for duplicates and type conflicts with parent flags.
func validateFlag(cmdName string, flag *schema.CommandFlag, seen map[string]bool, parentCommand *cobra.Command) error {
	// Reject unsupported flag types (and unusable defaults) before anything is registered.
	if err := customcommand.ValidateFlag(cmdName, flag); err != nil {
		return err
	}

	// Detect duplicates within the same command config early.
	if seen[flag.Name] {
		return errUtils.Build(errUtils.ErrDuplicateFlagRegistration).
			WithExplanation(fmt.Sprintf("Custom command '%s' defines duplicate flag '--%s'", cmdName, flag.Name)).
			WithHint("Remove or rename the duplicate flag in your atmos.yaml").
			WithContext(customCommandKeyCommand, cmdName).
			WithContext("flag", flag.Name).
			Err()
	}
	seen[flag.Name] = true

	// Check if this flag already exists on parent or globally.
	// Only check PersistentFlags() and InheritedFlags() - NOT Flags().
	// Local flags (Flags()) on the parent are NOT inherited by subcommands,
	// so they shouldn't block subcommands from defining the same flag.
	existingFlag := parentCommand.PersistentFlags().Lookup(flag.Name)
	if existingFlag == nil {
		existingFlag = parentCommand.InheritedFlags().Lookup(flag.Name)
	}

	if existingFlag != nil {
		// A custom --docs or --example of any type keeps its original ownership, even
		// though global discovery flags with these names now exist. registerCustomCommandFlags
		// registers it on the custom command so discovery can't intercept that command.
		isDiscoveryFlag := flag.Name == "docs" || flag.Name == "example"
		if isDiscoveryFlag && existingFlag == parentCommand.Root().PersistentFlags().Lookup(flag.Name) {
			return validateFlagShorthand(cmdName, flag, seen, parentCommand)
		}
		return validateFlagTypeConflict(cmdName, flag, existingFlag)
	}

	// Flag doesn't exist yet - validate shorthand for new flags only.
	return validateFlagShorthand(cmdName, flag, seen, parentCommand)
}

// validateFlagTypeConflict checks that a custom flag's type matches an existing flag's type.
func validateFlagTypeConflict(cmdName string, flag *schema.CommandFlag, existingFlag *pflag.Flag) error {
	customFlagType := flag.Type
	if customFlagType == "" || customFlagType == "string" {
		customFlagType = "string"
	}

	existingFlagType := existingFlag.Value.Type()
	if existingFlagType != customFlagType {
		return errUtils.Build(errUtils.ErrReservedFlagName).
			WithExplanation(fmt.Sprintf("Custom command '%s' in atmos.yaml declares flag '--%s' with type '%s', but it already exists with type '%s'",
				cmdName, flag.Name, customFlagType, existingFlagType)).
			WithHint("Check the 'commands' section in atmos.yaml").
			WithHint("Either use the existing flag type, or rename your flag to avoid conflicts").
			WithContext(customCommandKeyCommand, cmdName).
			WithContext("flag", flag.Name).
			WithContext("declared_type", customFlagType).
			WithContext("existing_type", existingFlagType).
			WithContext("config_path", fmt.Sprintf("commands.%s.flags", cmdName)).
			Err()
	}
	return nil
}

// validateFlagShorthand checks for shorthand conflicts with parent/inherited flags.
func validateFlagShorthand(cmdName string, flag *schema.CommandFlag, seen map[string]bool, parentCommand *cobra.Command) error {
	if flag.Shorthand == "" {
		return nil
	}

	if len([]rune(flag.Shorthand)) != 1 {
		return errUtils.Build(errUtils.ErrDuplicateFlagRegistration).
			WithExplanation(fmt.Sprintf("Custom command '%s' defines invalid shorthand '-%s' for flag '--%s'", cmdName, flag.Shorthand, flag.Name)).
			WithHint("Use exactly one character for shorthand flags").
			WithContext(customCommandKeyCommand, cmdName).
			WithContext("flag", flag.Name).
			WithContext("shorthand", flag.Shorthand).
			Err()
	}

	if seen[flag.Shorthand] {
		return errUtils.Build(errUtils.ErrDuplicateFlagRegistration).
			WithExplanation(fmt.Sprintf("Custom command '%s' defines duplicate flag shorthand '-%s'", cmdName, flag.Shorthand)).
			WithHint("Remove or change the duplicate shorthand in your atmos.yaml").
			WithContext(customCommandKeyCommand, cmdName).
			WithContext("shorthand", flag.Shorthand).
			Err()
	}
	seen[flag.Shorthand] = true

	// Check if shorthand conflicts with existing persistent/inherited flags.
	// Only check PersistentFlags() and InheritedFlags() - NOT Flags().
	// Local flags (Flags()) on the parent are NOT inherited by subcommands.
	existingByShorthand := parentCommand.PersistentFlags().ShorthandLookup(flag.Shorthand)
	if existingByShorthand == nil {
		existingByShorthand = parentCommand.InheritedFlags().ShorthandLookup(flag.Shorthand)
	}
	if existingByShorthand != nil {
		return errUtils.Build(errUtils.ErrReservedFlagName).
			WithExplanation(fmt.Sprintf("Custom command '%s' in atmos.yaml defines flag shorthand '-%s' which conflicts with existing flag '--%s'",
				cmdName, flag.Shorthand, existingByShorthand.Name)).
			WithHint("Check the 'commands' section in atmos.yaml").
			WithHint("Change the shorthand to avoid conflicts").
			WithContext(customCommandKeyCommand, cmdName).
			WithContext("shorthand", flag.Shorthand).
			WithContext("existing_flag", existingByShorthand.Name).
			WithContext("config_path", fmt.Sprintf("commands.%s.flags", cmdName)).
			Err()
	}
	return nil
}

// registerCustomCommandFlags adds validated flags to the custom command,
// skipping inherited flags except explicitly owned discovery flags.
func registerCustomCommandFlags(commandConfig *schema.Command, customCommand *cobra.Command, parentCommand *cobra.Command) error {
	for i := range commandConfig.Flags {
		flag := &commandConfig.Flags[i]
		// Skip flags that already exist as persistent/inherited (not local).
		existingFlag := parentCommand.PersistentFlags().Lookup(flag.Name)
		if existingFlag == nil {
			existingFlag = parentCommand.InheritedFlags().Lookup(flag.Name)
		}
		// An explicit discovery flag belongs to the custom command. Reusing the
		// global flag here would let early discovery intercept the command.
		if existingFlag != nil && flag.Name != "docs" && flag.Name != "example" {
			continue
		}

		registerFlag(customCommand, flag)
		if err := applyCustomFlagMetadata(customCommand, flag); err != nil {
			return err
		}

		if flag.Required {
			if err := customCommand.MarkPersistentFlagRequired(flag.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// registerFlag adds a single flag to the command with the appropriate type and defaults.
func registerFlag(cmd *cobra.Command, flag *schema.CommandFlag) {
	// Get flag description, preferring Description over Usage for backward compatibility.
	flagUsage := flag.Description
	if flagUsage == "" {
		flagUsage = flag.Usage
	}

	switch customcommand.EffectiveFlagType(flag) {
	case customcommand.FlagTypeBool:
		registerBoolFlag(cmd, flag, flagUsage)
	case customcommand.FlagTypeInt:
		registerIntFlag(cmd, flag, flagUsage)
	default:
		registerStringFlag(cmd, flag, flagUsage)
	}
}

// registerIntFlag adds an integer persistent flag to the command. The default was already
// checked by customcommand.ValidateFlag, so an unparsable default cannot reach this point.
func registerIntFlag(cmd *cobra.Command, flag *schema.CommandFlag, usage string) {
	defaultVal, _ := customcommand.IntFlagDefault(flag)
	// pflag's own integer flags read 010 as octal and 0x10 as hex. This value reads base-10 only,
	// like integer flags of standalone scripts.
	value := standalone.NewDecimalInt(defaultVal)
	if flag.Shorthand != "" {
		cmd.PersistentFlags().VarP(value, flag.Name, flag.Shorthand, usage)
	} else {
		cmd.PersistentFlags().Var(value, flag.Name, usage)
	}
}

// registerBoolFlag adds a boolean persistent flag to the command.
func registerBoolFlag(cmd *cobra.Command, flag *schema.CommandFlag, usage string) {
	defaultVal := false
	if flag.Default != nil {
		if boolVal, ok := flag.Default.(bool); ok {
			defaultVal = boolVal
		}
	}
	if flag.Shorthand != "" {
		cmd.PersistentFlags().BoolP(flag.Name, flag.Shorthand, defaultVal, usage)
	} else {
		cmd.PersistentFlags().Bool(flag.Name, defaultVal, usage)
	}
}

// registerStringFlag adds a string persistent flag to the command.
func registerStringFlag(cmd *cobra.Command, flag *schema.CommandFlag, usage string) {
	defaultVal := ""
	if flag.Default != nil {
		if strVal, ok := flag.Default.(string); ok {
			defaultVal = strVal
		}
	}
	if flag.Shorthand != "" {
		cmd.PersistentFlags().StringP(flag.Name, flag.Shorthand, defaultVal, usage)
	} else {
		cmd.PersistentFlags().String(flag.Name, defaultVal, usage)
	}
	markQuotedDefault(cmd, flag.Name)
}

// getTopLevelCommands returns the top-level commands.
func getTopLevelCommands() map[string]*cobra.Command {
	existingTopLevelCommands := make(map[string]*cobra.Command)

	for _, c := range RootCmd.Commands() {
		existingTopLevelCommands[c.Name()] = c
	}

	return existingTopLevelCommands
}

// exitOrRecordDependencyErr handles any executeCustomCommand failure at the point it would
// otherwise unconditionally hard-exit the process -- argument processing, dependency resolution,
// working-directory resolution, validation, and step execution alike. When cmd is running as
// someone else's already-resolved dependency (adapters.DependenciesAlreadyResolved), exiting here
// would kill the whole process from inside a single dependency's own execution, before control
// ever returns to taskgraph.Run -- making its fail-mode handling
// (wait_all/fail_fast/best_effort) unreachable regardless of what was declared, no matter which
// stage of this function the failure came from. Recording into the dependency's error sink
// instead lets that error surface normally through taskgraph.Run's aggregate result. Preserves
// today's exact exit behavior (including title/suggestion) for a command's own top-level
// (non-dependency) invocation. Every call site must still `return` (or otherwise stop) right
// after calling this: a real top-level exit never returns either, so the code after it was
// already unreachable in that branch.
func exitOrRecordDependencyErr(cmd *cobra.Command, err error, title, suggestion string) {
	if inDependencyRun(cmd) {
		adapters.RecordDependencyError(cmd, err)
		return
	}
	errUtils.CheckErrorPrintAndExit(err, title, suggestion)
}

// inDependencyRun reports whether cmd runs inside another command's dependency dispatch, either
// dispatched by the graph or as a dispatched parent's default subcommand.
func inDependencyRun(cmd *cobra.Command) bool {
	return adapters.InDependencyRun(cmd) || adapters.DependenciesAlreadyResolved(cmd)
}

// executeCustomCommand executes a custom command.
func executeCustomCommand(
	atmosConfig schema.AtmosConfiguration,
	cmd *cobra.Command,
	args []string,
	parentCommand *cobra.Command,
	commandConfig *schema.Command,
) {
	var err error

	// Extract arguments after "--" separator using safe shell quoting.
	separated := ExtractSeparatedArgs(cmd, args, os.Args)
	args = separated.BeforeSeparator
	trailingArgs, err := separated.GetAfterSeparatorAsQuotedString()
	if err != nil {
		exitOrRecordDependencyErr(cmd, fmt.Errorf("%w: failed to quote trailing arguments: %w",
			errUtils.ErrFailedToProcessArgs, err), "", "")
		return
	}

	if commandConfig.Verbose {
		atmosConfig.Logs.Level = u.LogLevelTrace
	}

	finalArgs, hasResolvedArgs, err := customcommand.DecodeArguments(cmd.Annotations[annotationResolvedArgs])
	if err == nil && !hasResolvedArgs {
		// If for some reason no annotation was set, resolve the arguments here.
		finalArgs, err = customcommand.ResolveArguments(commandConfig.Arguments, args)
	}
	if err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Extract raw (pre-prompt) arguments/flags once, before the `when:` pre-check loop below --
	// these values are already fully known from already-parsed cmd flags and finalArgs, so the
	// pre-check loop's `when:` evaluation (and the real per-step loop later) can both see
	// `arguments`/`flags`/`component` CEL facts consistently. Semantic/constrained-value prompting
	// (which mutates these same maps in place) intentionally still runs after the pre-check loop --
	// see the comment at that call site.
	argumentsData := map[string]string{}
	for ix, arg := range commandConfig.Arguments {
		if ix < len(finalArgs) {
			argumentsData[arg.Name] = finalArgs[ix]
		} else {
			argumentsData[arg.Name] = ""
		}
	}

	flagsData := map[string]any{}
	for i := range commandConfig.Flags {
		fl := &commandConfig.Flags[i]
		flag := cmd.Flag(fl.Name)
		if flag == nil {
			exitOrRecordDependencyErr(cmd, fmt.Errorf("%w: %q", errCustomCommandFlagNotRegistered, fl.Name), "", "")
			return
		}
		switch customcommand.EffectiveFlagType(fl) {
		case customcommand.FlagTypeString:
			flagsData[fl.Name] = flag.Value.String()
		case customcommand.FlagTypeBool:
			boolFlag, err := strconv.ParseBool(flag.Value.String())
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			flagsData[fl.Name] = boolFlag
		case customcommand.FlagTypeInt:
			intFlag, err := customcommand.ParseIntFlagValue(fl.Name, flag.Value.String())
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			flagsData[fl.Name] = intFlag
		}
	}

	commandConditionEnv := envpkg.EnvironToMap()
	if commandConditionEnv == nil {
		commandConditionEnv = make(map[string]string)
	}
	for key, value := range envpkg.CommandEnvToMap(commandConfig.Env) {
		commandConditionEnv[key] = value
	}
	hasRunnableStep := false
	for i := range commandConfig.Steps {
		step := &commandConfig.Steps[i]
		if err := schema.ValidateStepCondition(step.When); err != nil {
			exitOrRecordDependencyErr(cmd, err, "", "")
			return
		}
		// A step whose effective `when:` references a freshness fact (checksum.changed,
		// timestamp.changed, preconditions.success, or the structured sources/artifacts records)
		// can't be decided here: this cheap pre-check has no freshness.Checker yet, so those
		// facts are all zero-value, and evaluating against them would always read as "unchanged"
		// -- even on a step's very first-ever run. Treat it as possibly-runnable instead and defer
		// to the real per-step loop below, which does compute and pass real freshness facts.
		declared := freshness.StepDeclarations{Inputs: step.Inputs, Artifacts: step.Artifacts, Preconditions: step.Preconditions}
		effective := freshness.EffectiveWhen(step.When, declared)
		if freshness.MentionsAnyFreshnessFact(effective) {
			hasRunnableStep = true
			break
		}
		runs, err := step.When.EvaluateWithImplicitSuccessE(customCommandConditionContext(customCommandConditionParams{
			commandConfig: commandConfig,
			step:          step,
			index:         i,
			env:           commandConditionEnv,
			status:        schema.ConditionPredicateSuccess,
			argumentsData: argumentsData,
			flagsData:     flagsData,
		}))
		if err != nil {
			exitOrRecordDependencyErr(cmd, err, "", "")
			return
		}
		if runs {
			hasRunnableStep = true
			break
		}
	}
	if !hasRunnableStep {
		log.Debug("Skipping custom command, no steps matched `when` conditions", customCommandKeyCommand, commandConfig.Name)
		return
	}

	// Resolve the command's toolchain environment: the command's own dependencies are
	// installed and override the project's .tool-versions entries for the same tool;
	// other .tool-versions tools join PATH only if they are already installed.
	toolchainEnv, err := dependencies.ForCommand(&atmosConfig, commandConfig)
	if err != nil {
		err = errUtils.Build(errUtils.ErrDependencyResolution).
			WithCause(err).
			WithExplanationf("Failed to resolve or install dependencies for command '%s'", commandConfig.Name).
			WithHint("Check the command's dependencies section for valid tool specifications").
			WithHint("See https://atmos.tools/cli/commands/toolchain/ for toolchain configuration").
			Err()
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Steps run in this process, so expose the toolchain PATH to them.
	if toolchainPATH := toolchainEnv.PATH(); toolchainPATH != "" {
		log.Debug("Adding command toolchain tools to PATH", customCommandKeyCommand, commandConfig.Name)
		if err := os.Setenv("PATH", toolchainPATH); err != nil {
			err = errUtils.Build(errUtils.ErrDependencyResolution).
				WithCause(err).
				WithExplanationf("Failed to update PATH for command '%s'", commandConfig.Name).
				WithHint("Run `atmos toolchain install` to install tools from .tool-versions").
				WithHint("See https://atmos.tools/cli/commands/toolchain/ for toolchain configuration").
				Err()
			exitOrRecordDependencyErr(cmd, err, "", "")
			return
		}
	}

	// Create auth manager if identity is specified for this custom command and
	// at least one step will run.
	// Check for --identity flag first (it overrides the config).
	identityFlag, _ := cmd.Flags().GetString(customCommandKeyIdentity)
	commandIdentity := strings.TrimSpace(identityFlag)
	if commandIdentity == "" {
		// Fall back to identity from command config
		commandIdentity = strings.TrimSpace(commandConfig.Identity)
	}

	authManager, commandIdentity, err := prepareCustomCommandAuth(&atmosConfig, commandIdentity, commandConfig.Name, hasRunnableStep)
	if err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Determine working directory for command execution.
	workDir, err := resolveWorkingDirectory(commandConfig.WorkingDirectory, atmosConfig.BasePath, currentDirPath)
	if err != nil {
		exitOrRecordDependencyErr(cmd, err, "Invalid working_directory", "https://atmos.tools/cli/configuration/commands/working-directory")
		return
	}
	if commandConfig.WorkingDirectory != "" {
		log.Debug("Using working directory for custom command", customCommandKeyCommand, commandConfig.Name, "working_directory", workDir)
	}

	// Validate exec steps before executing anything: an exec step replaces
	// the Atmos process, so it must be the final step and must not set
	// supervisor-only fields (tty, interactive, retry, timeout, output).
	if err := schema.ValidateExecTasks(commandConfig.Steps); err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "https://atmos.tools/cli/configuration/commands/steps#interactive-and-tty-steps")
		return
	}

	// Validate parallel/matrix control steps (needs: cycle/unknown-reference checks) using the
	// exact same validator workflows use, now that custom commands can execute them too.
	workflowSteps := make([]schema.WorkflowStep, len(commandConfig.Steps))
	for wi := range commandConfig.Steps {
		workflowSteps[wi] = commandConfig.Steps[wi].ToWorkflowStep()
	}
	// Custom commands run every step in the foreground: reject workflow-only fields first.
	if err := workflowPkg.ValidateCustomCommandSteps(commandConfig.Name, workflowSteps); err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "https://atmos.tools/cli/configuration/commands/steps")
		return
	}
	if err := schema.ValidateWorkflowSteps(workflowSteps); err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "https://atmos.tools/cli/configuration/commands/steps")
		return
	}

	// Resolve the step template delimiters once: templates.settings.delimiters applies to step
	// templates for projects on the templates.step_delimiters edition behavior, "{{ }}" otherwise.
	stepDelims, err := delimiters.ForSteps(&atmosConfig)
	if err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Reject embedded interpreters (Starlark) under a step-level container before any step runs.
	// Custom commands have no command-level container, so the ambient container is nil.
	if err := workflowPkg.ValidateEmbeddedInterpreterSteps(fmt.Sprintf("Custom command `%s`", commandConfig.Name), nil, workflowSteps, workflowPkg.WithEmbeddedDelimiters(stepDelims)); err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Resolve and run dependencies.commands/dependencies.workflows before any of this
	// command's own steps, concurrently by default via pkg/taskgraph's DAG scheduler. Skipped
	// when this command is itself being invoked as someone else's dependency (see
	// adapters.DependenciesAlreadyResolved) -- the caller's taskgraph run already satisfied these.
	direct := taskgraph.RefsFromDependencies(commandConfig.Dependencies.OrEmpty())
	if len(direct) > 0 && !adapters.DependenciesAlreadyResolved(cmd) {
		depOpts := adapters.CustomCommandDependencyOptions(&atmosConfig, cmd.Root(), isCustomCommand)
		// Use cmd.Context() so cancellation (e.g. Ctrl-C on the top-level Cobra invocation)
		// propagates into the dependency graph; context.Background() would let it run to
		// completion after the user has already cancelled. cmd.Context() is nil only when this
		// command is invoked directly in tests without going through Cobra's Execute().
		depCtx := cmd.Context()
		if depCtx == nil {
			depCtx = context.Background()
		}
		if err := taskgraph.Run(depCtx, direct, depOpts...); err != nil {
			errUtils.CheckErrorPrintAndExit(err, "", "")
			return
		}
	}

	// Initialize step executor once before loop - reused across steps to preserve outputs.
	executor := stepPkg.NewStepExecutor()
	stepVars := executor.Variables()
	// Artifact steps record into one CI report that is written after the command ends, even on failure.
	flushArtifactReport := stepVars.UseArtifactReport(&atmosConfig)
	defer flushArtifactReport()
	// os.Exit skips deferred calls, so from here on every exit path writes the artifact report first.
	// The closure shadows the package function of the same name for the rest of this command.
	exitOrRecordDependencyErr := func(cmd *cobra.Command, err error, title, suggestion string) {
		flushArtifactReport()
		exitOrRecordDependencyErr(cmd, err, title, suggestion)
	}
	stepVars.SetTemplateDelimiters(stepDelims)
	stepVars.SetTemplateRenderer(func(name, input string, data any) (string, error) {
		return e.ProcessStepTmpl(&atmosConfig, name, input, data, stepDelims)
	})
	stepVars.SetTemplatePasses(3)
	stepVars.ProtectTemplateRoots("Arguments", "Flags", "flags", "TrailingArgs")
	configureCustomCommandScannerContext(stepVars, &atmosConfig, toolchainEnv.PATH(), authManager)
	stepVars.SetFlag("identity", commandIdentity)

	// Freshness checker for steps' `inputs:` (sources/generates/check), shared across all
	// steps in this command run. See internal/exec/workflow_utils.go's identical wiring.
	freshnessChecker := freshness.NewChecker()
	freshnessStateDir := freshness.StateDir(atmosConfig.BasePath)
	freshnessScope := "command:" + commandConfig.Name

	// Prompt for missing semantic-typed values if interactive mode is enabled. This enables
	// interactive selection for custom commands with component/stack arguments. Runs here
	// (after the `when:` pre-check loop, not before it) so a command with no runnable step
	// never triggers an interactive prompt; argumentsData/flagsData were already extracted
	// above the pre-check loop and are mutated in place here.
	promptForSemanticValues(cmd, commandConfig, argumentsData, flagsData, nil)

	// Validate (and, if missing+required+interactive, prompt for) values:-constrained
	// flags/arguments -- independent of the semantic component/stack prompting above.
	if err := pkgFlags.ValidateConstrainedFields(cmd, commandConfig, argumentsData, flagsData); err != nil {
		exitOrRecordDependencyErr(cmd, err, "", "")
		return
	}

	// Copy final flag values after interactive prompting and validation, before env rendering.
	for name, value := range flagsData {
		stepVars.SetFlag(name, fmt.Sprint(value))
	}
	// The resolved identity also includes inherited identity selection.
	stepVars.SetFlag("identity", commandIdentity)

	// The invocation roots every step's templates see, built fresh per use so a step's component data
	// never leaks into another step or into a freshness render.
	invocationTemplateData := func() map[string]any {
		return map[string]any{
			"Arguments":    argumentsData,
			"Cwd":          workDir,
			"cwd":          workDir,
			"Flags":        flagsData,
			"flags":        flagsData,
			"TrailingArgs": trailingArgs,
		}
	}

	// Execute custom command's steps
	var commandErr error
	commandErrorsReported := true
	conditionStatus := schema.ConditionPredicateSuccess
	exportedStepEnv := map[string]string{}
	templateOnlyStepEnv := map[string]bool{}
	syncStepProcessEnv := func(key, value string) {
		if templateOnlyStepEnv[key] {
			stepVars.SetProcessEnv(key, value)
			return
		}
		stepVars.SetEnv(key, value)
	}
	for i, step := range commandConfig.Steps {
		// Resolved ahead of the when: check (non-fatally -- an invalid working_directory on a
		// step `when:` would otherwise skip is still caught later, at the authoritative
		// resolution below) so the freshness checker can resolve inputs.sources/generates
		// relative to the step's own working directory, not process CWD.
		freshnessWorkDir := workDir
		if strings.TrimSpace(step.WorkingDirectory) != "" {
			if resolved, werr := resolveWorkingDirectory(step.WorkingDirectory, workDir, workDir); werr == nil {
				freshnessWorkDir = resolved
			}
		}

		// Prepare template data. Built ahead of the when: check so templated inputs.sources and
		// artifacts.paths render with the same Arguments/Flags/env data the step's command uses.
		data := invocationTemplateData()

		conditionCtx := customCommandConditionContext(customCommandConditionParams{
			commandConfig: commandConfig,
			step:          &step,
			index:         i,
			env:           commandConditionEnv,
			status:        conditionStatus,
			argumentsData: argumentsData,
			flagsData:     flagsData,
		})
		declared := freshness.StepDeclarations{Inputs: step.Inputs, Artifacts: step.Artifacts, Preconditions: step.Preconditions}
		// The declarations as written; the success record renders them with the environment the step runs with.
		writtenDeclared := declared
		effectiveWhen := freshness.EffectiveWhen(step.When, declared)
		// A step that `when:` skips regardless of freshness facts never renders its environment or patterns.
		renderTiming := freshness.PlanRender(effectiveWhen, declared)
		renderDeclared := func() error {
			stepVars.SetTemplateData(data)
			rendered, renderErr := workflowPkg.RenderCommandStepFreshness(stepVars, &workflowPkg.CommandFreshnessParams{
				Command:      commandConfig,
				Step:         &step,
				StepName:     stepFreshnessName(step.Name, i),
				StepEnv:      workflowPkg.CustomCommandStepEnv(&atmosConfig, &step),
				AtmosConfig:  &atmosConfig,
				Declared:     declared,
				ComponentEnv: commandConfig.Component != nil && commandConfig.Component.Type != "",
				IdentityEnv:  commandIdentity != "" && authManager != nil,
			})
			if renderErr != nil {
				return renderErr
			}
			declared = rendered
			return nil
		}
		// Template data with the custom component resolved, built only when a freshness lookup needs it.
		var preparedData map[string]any
		if renderTiming == freshness.RenderBeforeWhen {
			if renderErr := renderDeclared(); renderErr != nil {
				exitOrRecordDependencyErr(cmd, renderErr, "", "")
				return
			}
			id := freshness.StepIdentity{BaseDir: freshnessWorkDir, StateDir: freshnessStateDir, Scope: freshnessScope, StepName: stepFreshnessName(step.Name, i)}
			// A step that declares `artifacts.images` checks the registry with the environment the step runs with,
			// for the image references rendered with the invocation roots the step's own fields see (the copy in
			// declared). The component data loads before the lookup, and the step then reuses it (preparedData).
			prepared, envErr := workflowPkg.PrepareCommandImageFreshness(&workflowPkg.CommandImageFreshnessParams{
				AtmosConfig: &atmosConfig, Command: commandConfig, Step: &step, StepName: stepFreshnessName(step.Name, i),
				StepVars: stepVars, AuthManager: authManager, Identity: commandIdentity, When: effectiveWhen,
				TemplateData: invocationTemplateData, Artifacts: declared.Artifacts,
				LoadComponent: customComponentLoader(commandConfig, argumentsData, flagsData, authManager),
			})
			if envErr != nil {
				exitOrRecordDependencyErr(cmd, envErr, "", "")
				return
			}
			declared.Artifacts, id.Env, preparedData = prepared.Artifacts, prepared.Env, prepared.TemplateData
			facts, factsErr := freshnessChecker.Compute(effectiveWhen, declared, id)
			if factsErr != nil {
				exitOrRecordDependencyErr(cmd, factsErr, "", "")
				return
			}
			conditionCtx.ChecksumChanged = facts.ChecksumChanged
			conditionCtx.TimestampChanged = facts.TimestampChanged
			conditionCtx.PreconditionsSuccess = facts.PreconditionsSuccess
			conditionCtx.Sources = facts.Sources
			conditionCtx.Artifacts = facts.Artifacts
		}
		runs, err := effectiveWhen.EvaluateWithImplicitSuccessE(conditionCtx)
		if err != nil {
			exitOrRecordDependencyErr(cmd, err, "", "")
			return
		}
		if !runs {
			log.Debug("Skipping custom command step, `when` condition did not match", customCommandKeyCommand, commandConfig.Name, customCommandKeyStep, i)
			if step.When.IsZero() {
				workflowPkg.ReportSkippedImages(stepFreshnessName(step.Name, i), declared.Artifacts)
			}
			continue
		}
		if renderTiming == freshness.RenderAfterWhen {
			// The step runs regardless of freshness facts; its rendered inputs still record the
			// sources checksum once it succeeds.
			if renderErr := renderDeclared(); renderErr != nil {
				exitOrRecordDependencyErr(cmd, renderErr, "", "")
				return
			}
		}

		// If the custom command defines 'component' section with a custom component type,
		// register the type, resolve component config, and expose it in {{ .Component.* }} Go template variables.
		switch {
		case preparedData != nil:
			// The freshness lookup already resolved the component for this step.
			data = preparedData
		case commandConfig.Component != nil && commandConfig.Component.Type != "":
			processCustomComponentType(&atmosConfig, commandConfig, argumentsData, flagsData, data, authManager)
		case commandConfig.ComponentConfig.Component != "" && commandConfig.ComponentConfig.Stack != "":
			// Legacy: If the custom command defines 'component_config' section with 'component' and 'stack' attributes,
			// process the component stack config and expose it in {{ .ComponentConfig.xxx.yyy.zzz }} Go template variables.
			// Process Go templates in the command's 'component_config.component'.
			component, err := e.ProcessStepTmpl(&atmosConfig, fmt.Sprintf("component-config-component-%d", i), commandConfig.ComponentConfig.Component, data, stepDelims)
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			if component == "" || component == "<no value>" {
				exitOrRecordDependencyErr(cmd, fmt.Errorf("%w: component_config.component: %s in %q",
					errCustomCommandInvalidComponentConfig, commandConfig.ComponentConfig.Component, cfg.CliConfigFileName+u.DefaultStackConfigFileExtension), "", "")
				return
			}

			// Process Go templates in the command's 'component_config.stack'.
			stack, err := e.ProcessStepTmpl(&atmosConfig, fmt.Sprintf("component-config-stack-%d", i), commandConfig.ComponentConfig.Stack, data, stepDelims)
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			if stack == "" || stack == "<no value>" {
				exitOrRecordDependencyErr(cmd, fmt.Errorf("%w: component_config.stack: %s in %q",
					errCustomCommandInvalidComponentConfig, commandConfig.ComponentConfig.Stack, cfg.CliConfigFileName+u.DefaultStackConfigFileExtension), "", "")
				return
			}

			// Get the config for the component in the stack.
			componentConfig, err := e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
				Component:            component,
				Stack:                stack,
				ProcessTemplates:     true,
				ProcessYamlFunctions: true,
				Skip:                 nil,
				AuthManager:          authManager,
			})
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
			data["ComponentConfig"] = componentConfig
		}

		// Prepare ENV vars
		// ENV var values support Go templates and have access to {{ .ComponentConfig.xxx.yyy.zzz }} Go template variables
		// Start with current environment + global env from atmos.yaml + the running binary
		// (see workflow.CustomCommandBaseEnv, which the freshness environment also starts from).
		env := workflowPkg.CustomCommandBaseEnv(&atmosConfig)
		if commandIdentity != "" && authManager != nil {
			// Carry forward only explicitly exported values. The current
			// environment has precedence, and auth sanitizes the merged input.
			merged := append(envpkg.ConvertMapToSlice(exportedStepEnv), env...)
			env = envpkg.ConvertMapToSlice(envpkg.SliceToMap(merged))
		}
		stepVars.SetTemplateData(data)
		for _, envVar := range env {
			parts := strings.SplitN(envVar, "=", 2)
			if len(parts) == 2 {
				syncStepProcessEnv(parts[0], parts[1])
			}
		}

		// Export the custom component's resolved `env` section into the step subprocess
		// environment, mirroring the built-in terraform/helmfile/packer providers. Without this,
		// a custom component's `env` section (including resolved `!secret` values) would only be
		// available as `{{ .Component.env.* }}` template data and never reach the step subprocess.
		// This runs before the command-level `env:` loop below so command-defined vars take
		// precedence on key collisions.
		if commandConfig.Component != nil && commandConfig.Component.Type != "" {
			if componentConfig, ok := data["Component"].(map[string]any); ok {
				env = appendComponentEnvVars(env, componentConfig)
			}
		}

		for _, v := range commandConfig.Env {
			key := strings.TrimSpace(v.Key)
			value := v.Value
			valCommand := v.ValueCommand

			if value != "" && valCommand != "" {
				err = fmt.Errorf("either 'value' or 'valueCommand' can be specified for the ENV var, but not both.\n"+
					"Custom command '%s %s' defines 'value=%s' and 'valueCommand=%s' for the ENV var '%s'",
					parentCommand.Name(), commandConfig.Name, value, valCommand, key)
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}

			// If the command to get the value for the ENV var is provided, execute it
			if valCommand != "" {
				// The helper inherits the process environment and runs before identity preparation.
				if err := guard.UnmanagedEnvironment(cmd.Context()); err != nil {
					exitOrRecordDependencyErr(cmd, err, "", "")
					return
				}
				valCommandName := fmt.Sprintf("env-var-%s-valcommand", key)
				res, err := u.ExecuteShellAndReturnOutput(valCommand, valCommandName, workDir, env, false)
				if err != nil {
					exitOrRecordDependencyErr(cmd, err, "", "")
					return
				}
				value = strings.TrimRight(res, "\r\n")
			} else if !slices.Contains(v.LiteralFields, "value") {
				// Process Go templates in the values of the command's ENV vars. A value written
				// with !literal is kept exactly as written.
				value, err = stepVars.Resolve(value)
				if err != nil {
					exitOrRecordDependencyErr(cmd, err, "", "")
					return
				}
			}

			// Add or update the environment variable in the env slice
			env = envpkg.UpdateEnvVar(env, key, value)
			syncStepProcessEnv(key, value)
		}

		// A command-level env can override PATH (e.g. rebuilding it from the
		// caller's environment); re-ensure the running binary's directory so a
		// bare `atmos` in steps still resolves to the SAME binary even when
		// atmos isn't installed on the system PATH (fresh CI runners).
		if execPath, execErr := os.Executable(); execErr == nil {
			env = envpkg.EnsureBinaryInPath(env, execPath)
			// The templates read the PATH entries the process receives, in the same order.
			workflowPkg.SyncTemplatePath(stepVars, env)
		}

		if len(commandConfig.Env) > 0 && commandConfig.Verbose {
			var envVarsList []string
			for _, v := range commandConfig.Env {
				envVarsList = append(envVarsList, fmt.Sprintf("%s=%s", strings.TrimSpace(v.Key), "***"))
			}
			log.Debug("Using custom ENV vars", "env", envVarsList)
		}

		// Determine step type - default to shell if not specified.
		stepType := strings.TrimSpace(step.Type)
		if stepType == "" {
			stepType = "shell"
		}

		workflowStep := step.ToWorkflowStep()
		envCtx := e.StepCredentialContext(cmd.Context(), &workflowStep, stepType, atmosConfig.Env, workflowPkg.StepContainerOverride(&workflowStep))

		// Prepare shell environment with authentication credentials if identity is specified.
		if commandIdentity != "" && authManager != nil {
			env, err = authManager.PrepareShellEnvironment(envCtx, commandIdentity, env)
			if err != nil {
				exitOrRecordDependencyErr(cmd, fmt.Errorf("failed to prepare shell environment for identity %q in custom command %q step %d: %w",
					commandIdentity, commandConfig.Name, i, err), "", "")
				return
			}
			log.Debug("Prepared environment with identity for custom command step", customCommandKeyIdentity, commandIdentity, customCommandKeyCommand, commandConfig.Name, customCommandKeyStep, i)
		} else if e.StepDeliversEnvironment(stepType) {
			if err := guard.UnmanagedEnvironment(envCtx); err != nil {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}
		}
		for _, envVar := range env {
			parts := strings.SplitN(envVar, "=", 2)
			if len(parts) == 2 {
				syncStepProcessEnv(parts[0], parts[1])
			}
		}

		stepEnv := workflowPkg.CustomCommandStepEnv(&atmosConfig, &step)
		var resolvedStepEnv map[string]string
		if len(stepEnv) > 0 {
			// Env values written with !literal are kept exactly as written.
			var resolveErr error
			resolvedStepEnv, resolveErr = stepVars.ResolveStepEnvMap(&schema.WorkflowStep{LiteralFields: step.LiteralFields}, stepEnv)
			if resolveErr != nil {
				exitOrRecordDependencyErr(cmd, resolveErr, "", "")
				return
			}
			for key, value := range resolvedStepEnv {
				env = envpkg.UpdateEnvVar(env, key, value)
			}
			if commandIdentity != "" && authManager != nil {
				if err := auth.CheckPreparedCredentialEnvironment(envCtx, authManager, commandIdentity, env); err != nil {
					exitOrRecordDependencyErr(cmd, err, "", "")
					return
				}
			}
		}

		// If this step will be enclosed in a CI log group, mark the subprocess
		// environment so a nested `atmos` invocation skips unsupported nested
		// grouping.
		if stepType != schema.TaskTypeExec && ci.ShouldPropagateLogGroupSentinel(&atmosConfig, ci.DimensionStep) {
			sentinel := ci.LogGroupSentinelEnv()
			env = append(env, sentinel)
			if key, value, ok := strings.Cut(sentinel, "="); ok {
				syncStepProcessEnv(key, value)
			}
		}

		// The step's fields render with the environment the step runs with, step env included, as
		// its freshness patterns do. The step env is applied to a copy so it does not leak into the
		// templates of later steps.
		renderVars := workflowPkg.CommandStepRenderVars(stepVars, resolvedStepEnv)

		// Process Go templates in the command's steps.
		// Steps support Go templates and have access to {{ .ComponentConfig.xxx.yyy.zzz }} Go template variables.
		// A command written with !literal is used exactly as written and never rendered.
		renderStep := &schema.WorkflowStep{Name: step.Name, Command: step.Command, LiteralFields: step.LiteralFields}
		commandToRun, err := renderVars.ResolveStepField(renderStep, "command", step.Command)
		if err != nil {
			exitOrRecordDependencyErr(cmd, renderVars.TemplateFieldError(renderStep, "command", err), "", "")
			return
		}

		// Validate `output:` whenever it is set, and fail the command when it is an unknown mode
		// instead of running with the default. A templated value (for example `{{ .Flags.mode }}`)
		// is rendered first so the mode takes effect; only a value holding the configured opening
		// delimiter is rendered.
		if strings.TrimSpace(step.Output) != "" {
			outputStep := step.ToWorkflowStep()
			if outputErr := stepPkg.ApplyStepOutputMode(&outputStep, renderVars); outputErr != nil {
				exitOrRecordDependencyErr(cmd, outputErr, "", "")
				return
			}
			step.Output = outputStep.Output
		}

		stepWorkDir := workDir
		if strings.TrimSpace(step.WorkingDirectory) != "" {
			stepWorkDir, err = resolveWorkingDirectory(step.WorkingDirectory, workDir, workDir)
			if err != nil {
				exitOrRecordDependencyErr(cmd, err, "Invalid working_directory", "https://atmos.tools/cli/configuration/commands/working-directory")
				return
			}
		}

		// Execute the step based on type.
		//
		// shell/exec/atmos use the legacy, cross-platform, child-reaping paths
		// below; only genuinely-extended step types (container, input, confirm,
		// …) route through the registered step handlers via the default case.
		// Routing shell/atmos through the handlers regressed Windows (handlers
		// hardcode `sh -c` → exit 126) and leaked orphaned `atmos` child
		// processes on Linux (no process-group cleanup), so they stay on the
		// legacy paths.
		//
		// The dispatch is wrapped in a collapsible CI log group (no-op outside
		// CI / when disabled), labeled with the step name or command. Exec steps
		// run bare because a successful Unix exec never returns to close a group.
		var commandResult *stepPkg.StepResult
		// commandExpect holds the compiled `expect:` of a shell step. Each attempt checks it after
		// the command exits 0; a mismatch is retried only when the step sets `retry:`.
		var commandExpect *expect.Matcher
		if stepType == "shell" {
			shellStep := step.ToWorkflowStep()
			var expectErr error
			if commandExpect, expectErr = stepPkg.CompileCommandExpect(&shellStep); expectErr != nil {
				exitOrRecordDependencyErr(cmd, expectErr, "", "")
				return
			}
		}
		runCommandStep := func(run func(stdout, stderr io.Writer) error) error {
			var options []stepPkg.CommandResultOption
			if step.Name == "" && step.Retry != nil && len(step.Retry.Conditions) > 0 {
				options = append(options, stepPkg.WithUnnamedCommandOutput())
			}
			var runErr error
			commandResult, runErr = stepPkg.ExecuteExpectedCommandResult(step.Name, commandExpect, run, options...)
			return stepPkg.WithStepOutput(runErr, commandResult)
		}
		// Use cmd.Context() so cancellation (e.g. Ctrl-C on the top-level Cobra invocation)
		// propagates into step execution and container runtime operations;
		// context.Background() would let them run to completion after the user has already
		// cancelled. cmd.Context() is nil only when this command is invoked directly in tests
		// without going through Cobra's Execute().
		executionCtx := cmd.Context()
		if executionCtx == nil {
			executionCtx = context.Background()
		}
		// runExtendedStep converts step to a schema.WorkflowStep and routes it through the
		// registered pkg/runner/step handlers (used for genuinely-extended step types like
		// input/confirm/choose, and for "script" steps with no active container override).
		runExtendedStep := func(stepCtx context.Context, workflowStep schema.WorkflowStep) error {
			// Carry env onto the step so handlers that read step.Env (e.g. the
			// container handler's in-container env) see it. The step's own
			// declared `env:` had its map keys lowercased by Viper, so restore
			// the original case from the shared env case map, then merge it over
			// the resolved command/process env (step vars win on collisions).
			stepOwnEnv := workflowStep.Env
			if atmosConfig.CaseMaps != nil {
				stepOwnEnv = atmosConfig.CaseMaps.ApplyCase("env", stepOwnEnv)
			}
			if commandIdentity != "" && authManager != nil {
				// The prepared process environment is complete. Updating the
				// previous map would retain keys removed during auth preparation.
				stepVars.Env = envpkg.SliceToMap(env)
			}
			mergedStepEnv := envpkg.SliceToMap(env)
			workflowStep.ScriptEnv = map[string]string{}
			for key, value := range stepOwnEnv {
				workflowStep.ScriptEnv[key] = value
				mergedStepEnv[key] = value
			}
			// Only the step's own declared env is template-rendered by the handlers; the ambient
			// process environment passes through to child processes verbatim.
			stepPkg.ApplyAmbientEnv(&workflowStep, envpkg.SliceToMap(env), stepOwnEnv)
			workflowStep.ScriptProcessOverrides = map[string]string{}
			for _, entry := range commandConfig.Env {
				key := strings.TrimSpace(entry.Key)
				workflowStep.ScriptProcessOverrides[key] = mergedStepEnv[key]
			}
			workflowStep.WorkingDirectory = stepWorkDir

			if stack, ok := flagsData["stack"].(string); ok && stack != "" {
				executor.SetFlag("stack", stack)
			}

			// Execute the extended step.
			launchCtx := auth.WithCredentialLaunch(stepCtx, authManager, commandIdentity)
			_, execErr := executor.Execute(launchCtx, &workflowStep)
			if execErr == nil && stepType == customCommandEnvStepType {
				exported := workflowStep.Export == nil || *workflowStep.Export
				for key := range workflowStep.Vars {
					templateOnlyStepEnv[key] = !exported
					if exported {
						exportedStepEnv[key] = stepVars.Env[key]
					}
				}
			}
			return execErr
		}
		// runContainerOverrideStep routes a step-level `container:` override through the same
		// pkg/workflow session/merge logic internal/exec/workflow_utils.go uses for
		// workflow-file container steps, shared by both the "shell" and "script" cases below
		// (which differ only in the workflowStep and the command shown in output/logs).
		runContainerOverrideStep := func(stepCtx context.Context, workflowStep *schema.WorkflowStep, displayCommand string) error {
			// The step's timeout, applied around the whole retry loop below, cancels the
			// container command through stepCtx.
			return runCommandStep(func(stdout, stderr io.Writer) error {
				return workflowPkg.RunStepContainerOverride(stepCtx, &workflowPkg.ContainerStepParams{
					Workflow:      commandConfig.Name,
					WorkflowPath:  atmosConfig.CliConfigPath,
					BasePath:      atmosConfig.BasePath,
					WorkflowDef:   &schema.WorkflowDefinition{},
					Step:          workflowStep,
					HostWorkDir:   stepWorkDir,
					Command:       displayCommand,
					StepEnv:       env,
					RuntimeEnv:    env,
					StdoutCapture: stdout,
					StderrCapture: stderr,
				})
			})
		}
		// runStep runs one attempt of the step under stepCtx. For step types whose `timeout:` is a
		// deadline (see stepPkg.StepTimeoutBoundsRetries), stepCtx carries one deadline that covers
		// every attempt and backoff wait, so a later attempt can never outlive the timeout.
		runStep := func(stepCtx context.Context) error {
			switch stepType {
			case "shell":
				// Execute shell command (backward compatible).
				// Steps with tty/interactive attach the user's terminal so commands
				// like `aws ssm start-session` get a real TTY and own Ctrl-C.
				commandName := fmt.Sprintf("%s-step-%d", commandConfig.Name, i)
				// A step-level `container:` override (mapping config, or the
				// bare `false` opt-out) routes the step through the same
				// pkg/workflow session/merge logic internal/exec/workflow_utils.go
				// uses for workflow-file steps, instead of always running on
				// the host. Custom commands have no ambient command-level
				// container block (unlike schema.WorkflowDefinition.Container
				// for workflow files), so the merge base is always nil and
				// the step's own `container:` block is the whole config.
				workflowStep := step.ToWorkflowStep()
				if workflowPkg.StepContainerOverride(&workflowStep) {
					return runContainerOverrideStep(stepCtx, &workflowStep, commandToRun)
				}
				// The step's timeout cancels the shell command through stepCtx.
				return runCommandStep(func(stdoutCapture, stderrCapture io.Writer) error {
					return process.RunShellStep(stepCtx, &process.ShellSessionSpec{
						Command:     commandToRun,
						Name:        commandName,
						Dir:         stepWorkDir,
						Env:         env,
						TTY:         step.Tty,
						Interactive: step.Interactive,
					}, func() error {
						writer := customCommandOutputWriter(&step, commandName)
						_, _, runErr := writer.ExecuteWithIO(func(stdout, stderr io.Writer) error {
							// Streaming maskers hold back a possible secret prefix between writes so a
							// secret split across two pipe reads is still masked; flush once the step ends.
							masked := ioLayer.NewMaskedStreams(os.Stdin, stdout, stderr)
							shellErr := e.ExecuteShellWithWriters(&e.ExecuteShellSpec{
								Context: stepCtx,
								Command: commandToRun,
								Name:    commandName,
								Dir:     stepWorkDir,
								EnvVars: writer.ChildEnvironment(env),
								Stdout:  io.MultiWriter(masked.Stdout, stdoutCapture),
								Stderr:  io.MultiWriter(masked.Stderr, stderrCapture),
							})
							return masked.Finish(shellErr)
						})
						return runErr
					})
				})
			case schema.TaskTypeScript:
				// A step-level `container:` override routes the step through the same
				// pkg/workflow session/merge logic internal/exec/workflow_utils.go uses for
				// workflow-file script steps, mirroring the "shell" case above.
				// workflowPkg.RunStepContainerOverride's containerStepCommand already
				// special-cases Type == script to invoke Interpreter/Script directly instead
				// of wrapping the display command in `sh -lc`.
				workflowStep := step.ToWorkflowStep()
				if workflowPkg.StepContainerOverride(&workflowStep) {
					// A script that runs a source file becomes an inline body for the container.
					if sourceErr := stepPkg.MaterializeScriptSource(&workflowStep, stepWorkDir, executor.Variables().Resolve); sourceErr != nil {
						return sourceErr
					}
					// Render a templated interpreter first so the container checks see the effective one.
					if renderErr := workflowPkg.RenderScriptInterpreter(&workflowStep, executor.Variables().Resolve, workflowPkg.WithEmbeddedDelimiters(stepDelims)); renderErr != nil {
						return renderErr
					}
					return runContainerOverrideStep(stepCtx, &workflowStep, process.FormatScriptDisplay(workflowStep.Interpreter, workflowStep.Script))
				}
				return runExtendedStep(stepCtx, workflowStep)
			case schema.TaskTypeExec:
				// Replace the Atmos process with the command (shell exec semantics). A successful
				// replacement skips the deferred flush, so write the artifact report first.
				stepVars.FlushArtifactReport()
				return process.ReplaceShellSession(&process.ExecSpec{
					Command: commandToRun,
					Name:    fmt.Sprintf("%s-step-%d", commandConfig.Name, i),
					Dir:     stepWorkDir,
					Env:     env,
				})
			case "atmos":
				// Execute atmos command.
				args, argsErr := customCommandAtmosArgs(commandToRun, &step, renderVars)
				if argsErr != nil {
					return argsErr
				}
				execPath, execErr := os.Executable()
				if execErr != nil {
					return execErr
				}
				// The step's timeout cancels the atmos subprocess through stepCtx.
				return runCommandStep(func(stdoutCapture, stderrCapture io.Writer) error {
					writer := customCommandOutputWriter(&step, commandConfig.Name)
					_, _, runErr := writer.ExecuteWithIO(func(stdout, stderr io.Writer) error {
						return e.ExecuteShellCommand(
							atmosConfig, execPath, args, stepWorkDir, env, false, "",
							e.WithProcessContext(stepCtx), e.WithStdoutCapture(stdoutCapture), e.WithStderrCapture(stderrCapture),
							e.WithProcessStreams(process.Streams{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr}),
						)
					})
					return writer.MarkNestedAtmosFailure(runErr)
				})
			case schema.TaskTypeParallel, schema.TaskTypeMatrix:
				// Route through the same control-step engine workflows use, so `needs:`,
				// concurrency, and fail-mode semantics are identical in custom commands.
				workflowStep := step.ToWorkflowStep()
				workflowStep.WorkingDirectory = stepWorkDir
				var stack string
				if s, ok := flagsData["stack"].(string); ok {
					stack = s
				}
				return e.ExecuteCustomCommandControlStep(executionCtx, &e.CustomCommandControlContext{
					AtmosConfig:      atmosConfig,
					CommandName:      commandConfig.Name,
					CommandEnv:       envpkg.CommandEnvToMap(commandConfig.Env),
					CommandLineStack: stack,
					CommandIdentity:  commandIdentity,
					BaseEnv:          env,
					AuthManager:      authManager,
					Executor:         executor,
					WorkingDirectory: stepWorkDir,
				}, &workflowStep)
			default:
				// Check if this is an extended step type (input, confirm, choose, etc.).
				if stepPkg.IsExtendedStepType(stepType) {
					return runExtendedStep(stepCtx, step.ToWorkflowStep())
				}
				return stepPkg.UnsupportedStepTypeError(fmt.Sprintf("custom command `%s`", commandConfig.Name), step.Name, stepType)
			}
		}
		// runStepBounded applies the step's `retry:` policy. The `timeout:` of shell, script, atmos, and
		// tflint steps bounds the whole logical step: one deadline wraps the retry loop, so backoff waits
		// and later attempts end with the timeout instead of each attempt getting a fresh one.
		// stepRecord is set before runStepBounded runs when the step records its freshness state.
		var stepRecord *workflowPkg.StepRecord
		runStepBounded := func() error {
			restoreArtifactScope := stepVars.BeginArtifactStep()
			defer restoreArtifactScope()
			runRetrying := func(ctx context.Context) error {
				if step.Retry == nil {
					return runStep(ctx)
				}
				return stepPkg.RetryWithConditions(ctx, step.Retry, func() error { return runStep(ctx) })
			}
			// The deadline the freshness record started, if any, also bounds the artifact lock wait.
			stepParentCtx := stepRecord.Context(executionCtx)
			if !stepPkg.StepTimeoutBoundsRetries(stepType) {
				return runRetrying(stepParentCtx)
			}
			deadlineStep := step.ToWorkflowStep()
			return stepPkg.RunWithStepDeadline(stepParentCtx, &deadlineStep, stepVars, runRetrying)
		}
		// A step that declares inputs or artifacts records its freshness state once it succeeds. The
		// record renders the declarations with the environment the step runs with and holds the
		// artifact paths until it is saved, so it hashes the output of this run only.
		var recordErr error
		if step.Inputs != nil || step.Artifacts != nil {
			deadlineStep := step.ToWorkflowStep()
			stepRecord, recordErr = workflowPkg.BeginStepRecord(executionCtx, &workflowPkg.StepRecordParams{
				Checker: freshnessChecker, Vars: renderVars, Declared: writtenDeclared,
				ID:   freshness.StepIdentity{BaseDir: stepWorkDir, StateDir: freshnessStateDir, Scope: freshnessScope, StepName: stepFreshnessName(step.Name, i)},
				Step: &deadlineStep, StepType: stepType, TimeoutVars: stepVars,
			})
			if recordErr == nil {
				env = stepRecord.WithEnv(env)
			}
		}
		if recordErr != nil {
			// A record that cannot start, such as an artifact lock wait that reaches the step's
			// timeout, fails the step without running it, so `continue:` still applies below.
			err = recordErr
		} else {
			err = stepRecord.Wrap(stepPkg.RunGroupedForType(&atmosConfig, step.Name, commandToRun, stepType, func() error {
				if runErr := runStepBounded(); runErr != nil {
					return runErr
				}
				return stepPkg.StoreCommandResult(stepVars, step.Name, step.Outputs, commandResult)
			}))
			// Recording failure is logged, not fatal: it must not fail an otherwise-successful step. An
			// artifacts-only step still records an (empty) sources hash, or it reruns forever -- see the
			// RecordSuccess doc comment.
			if recErr := stepRecord.Finish(err == nil); recErr != nil {
				log.Debug("Failed to record freshness state for custom command step", customCommandKeyCommand, commandConfig.Name, customCommandKeyStep, i, "error", recErr)
			}
		}
		if err != nil {
			var silentExit errUtils.ExitCodeError
			if errors.As(err, &silentExit) && silentExit.Silent {
				exitOrRecordDependencyErr(cmd, err, "", "")
				return
			}

			// A `continue:` condition that matches this step's own failure forgives it:
			// subsequent steps still run and the overall command status is unaffected,
			// mirroring GitHub Actions' continue-on-error. Malformed `continue:` CEL is a
			// hard failure, never silently forgiven.
			forgiven, continueErr := step.Continue.EvaluateContinueE(
				customCommandConditionContext(customCommandConditionParams{
					commandConfig: commandConfig,
					step:          &step,
					index:         i,
					env:           commandConditionEnv,
					status:        schema.ConditionPredicateFailure,
					argumentsData: argumentsData,
					flagsData:     flagsData,
				}),
			)
			if continueErr != nil {
				exitOrRecordDependencyErr(cmd, fmt.Errorf("%w: %w", errUtils.ErrInvalidContinueCondition, continueErr), "", "")
				return
			}
			if forgiven {
				log.Warn("Custom command step failed but 'continue' matched; continuing", customCommandKeyCommand, commandConfig.Name, customCommandKeyStep, i, "error", err)
				continue
			}

			var reported *stepPkg.TestFailureError
			commandErrorsReported = commandErrorsReported && errors.As(err, &reported)
			if commandErr == nil {
				commandErr = err
			} else {
				commandErr = errors.Join(commandErr, err)
			}
			conditionStatus = schema.ConditionPredicateFailure
		}
	}
	if commandErr != nil && commandErrorsReported && !inDependencyRun(cmd) {
		commandErr = errUtils.ExitCodeError{Code: 1, Silent: true}
	}
	exitOrRecordDependencyErr(cmd, commandErr, "", "")
}

// customComponentLoader returns the loader a custom command step's image freshness check uses to
// resolve the command's custom component, or nil when the command declares none.
func customComponentLoader(commandConfig *schema.Command, argumentsData map[string]string, flagsData map[string]any, authManager auth.AuthManager) func() (map[string]any, []string, error) {
	if commandConfig.Component == nil || commandConfig.Component.Type == "" {
		return nil
	}
	return func() (map[string]any, []string, error) {
		componentConfig, err := resolveCustomComponentConfig(commandConfig, argumentsData, flagsData, authManager, custom.EnsureRegistered, e.ExecuteDescribeComponent)
		if err != nil {
			return nil, nil, err
		}
		return componentConfig, appendComponentEnvVars(nil, componentConfig), nil
	}
}

// stepFreshnessName returns name, or a positional fallback ("step-%d") when the step has no
// name -- matching the same fallback customCommandConditionContext uses -- so the freshness
// state key is stable even for unnamed steps.
func stepFreshnessName(name string, index int) string {
	if name != "" {
		return name
	}
	return fmt.Sprintf("step-%d", index)
}

func configureCustomCommandScannerContext(vars *stepPkg.Variables, atmosConfig *schema.AtmosConfiguration, toolchainPATH string, authManager auth.AuthManager) {
	if vars == nil {
		return
	}
	vars.SetAtmosConfig(atmosConfig)
	vars.SetToolchainPATH(toolchainPATH)
	vars.SetScriptComponentInfoResolver(e.ScriptComponentInfoResolver(atmosConfig, authManager))
	vars.SetComponentInfoResolver(func(_ context.Context, component, stack, componentType string) (*schema.ConfigAndStacksInfo, error) {
		info := schema.ConfigAndStacksInfo{
			ComponentFromArg: component,
			ComponentType:    componentType,
			StackFromArg:     stack,
			Stack:            stack,
		}
		stackConfig, err := cfg.InitCliConfig(info, true)
		if err != nil {
			return nil, err
		}
		var authForStack auth.AuthManager
		if stackConfig.CliConfigPath == atmosConfig.CliConfigPath {
			authForStack = authManager
		}
		resolved, err := e.ProcessStacks(&stackConfig, info, true, true, false, nil, authForStack)
		if err != nil {
			return nil, err
		}
		return &resolved, nil
	})
}

// customCommandConditionParams bundles customCommandConditionContext's inputs so the function
// signature stays under the argument-limit lint threshold (revive: max 5 params).
type customCommandConditionParams struct {
	commandConfig *schema.Command
	step          *schema.Task
	index         int
	env           map[string]string
	status        string
	argumentsData map[string]string
	flagsData     map[string]any
}

// customCommandConditionContext builds the CEL when:/continue: fact set for one custom command
// step, resolving Component from p's flags/arguments the same way hooks already resolve it.
func customCommandConditionContext(p customCommandConditionParams) schema.ConditionContext {
	stepName := ""
	stack := ""
	stepEnv := p.env
	if p.step != nil {
		stepName = p.step.Name
		stack = p.step.Stack
		if len(p.step.Env) > 0 {
			stepEnv = make(map[string]string, len(p.env))
			for key, value := range p.env {
				stepEnv[key] = value
			}
			for key, value := range p.step.Env {
				stepEnv[key] = value
			}
		}
	}
	if stepName == "" {
		stepName = fmt.Sprintf("step-%d", p.index)
	}
	return schema.ConditionContext{
		CI:        telemetry.IsCI(),
		Status:    p.status,
		Stack:     stack,
		Component: findTypedValue(p.commandConfig, p.argumentsData, p.flagsData, semanticTypeComponent),
		Workflow:  p.commandConfig.Name,
		Step:      stepName,
		Env:       stepEnv,
		Flags:     p.flagsData,
		Arguments: p.argumentsData,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

// newCustomCommandAuthManagerFn constructs the AuthManager used to authenticate a custom
// command's --identity. Overridable in tests.
var newCustomCommandAuthManagerFn = auth.NewAuthManager

// prepareCustomCommandAuth authenticates commandIdentity for a custom command, resolving the
// interactive-selection sentinel to a concrete identity name first. It returns that resolved
// identity alongside the AuthManager so callers use it (not the original sentinel) for any
// identity-dependent operation that runs after authentication, e.g. PrepareShellEnvironment or
// ExecuteCustomCommandControlStep.
func prepareCustomCommandAuth(atmosConfig *schema.AtmosConfiguration, commandIdentity, commandName string, hasRunnableStep bool) (auth.AuthManager, string, error) {
	if commandIdentity == "" || !hasRunnableStep {
		return nil, commandIdentity, nil
	}
	// A disabled identity must not reach control-step children: a non-empty
	// identity with a nil AuthManager fails step environment preparation.
	if cfg.NormalizeIdentityValue(commandIdentity) == cfg.IdentityFlagDisabledValue {
		return nil, "", nil
	}

	authStackInfo := &schema.ConfigAndStacksInfo{
		AuthContext: &schema.AuthContext{},
	}
	credStore := credentials.NewCredentialStoreWithConfig(&atmosConfig.Auth)
	validator := validation.NewValidator()
	authManager, err := newCustomCommandAuthManagerFn(&atmosConfig.Auth, credStore, validator, authStackInfo, atmosConfig.CliConfigPath)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", errUtils.ErrFailedToInitializeAuthManager, err)
	}

	// Resolve the interactive-selection sentinel (produced when --identity is passed without a
	// value) to a concrete identity before checking the credential cache or authenticating.
	commandIdentity, err = auth.ResolveSelectedIdentity(authManager, commandIdentity, cfg.IdentityFlagSelectValue)
	if err != nil {
		if errors.Is(err, errUtils.ErrUserAborted) {
			return nil, "", errUtils.ErrUserAborted
		}
		return nil, "", fmt.Errorf("%w for custom command %q: %w", errUtils.ErrDefaultIdentity, commandName, err)
	}

	if err := authenticateCustomCommandIdentity(authManager, commandIdentity, commandName); err != nil {
		return nil, "", err
	}
	return authManager, commandIdentity, nil
}

func authenticateCustomCommandIdentity(authManager auth.AuthManager, commandIdentity, commandName string) error {
	ctx := context.Background()
	_, err := authManager.GetCachedCredentials(ctx, commandIdentity)
	if err == nil {
		log.Debug("Authenticated with cached identity for custom command", customCommandKeyIdentity, commandIdentity, customCommandKeyCommand, commandName)
		return nil
	}

	if guard.IsCredentialPolicyFailure(err) {
		return err
	}
	log.Debug("No valid cached credentials found, authenticating", customCommandKeyIdentity, commandIdentity, "error", err)
	if _, err = authManager.Authenticate(ctx, commandIdentity); err == nil {
		log.Debug("Authenticated with identity for custom command", customCommandKeyIdentity, commandIdentity, customCommandKeyCommand, commandName)
		return nil
	}
	if errors.Is(err, errUtils.ErrUserAborted) {
		return errUtils.ErrUserAborted
	}
	// Scope with the identity first so it is never lost (the manager's own scope is deduplicated).
	err = errUtils.WrapAuthenticationFailed(err, "identity %q", commandIdentity)
	return errUtils.WrapAuthenticationFailed(err, "custom command %q", commandName)
}

// cloneCommand clones a custom command config into a new struct.
func cloneCommand(orig *schema.Command) (*schema.Command, error) {
	origJSON, err := json.Marshal(orig)
	if err != nil {
		return nil, err
	}

	clone := schema.Command{}
	if err = json.Unmarshal(origJSON, &clone); err != nil {
		return nil, err
	}
	// The JSON round trip drops fields that have no JSON key; restore the script provenance and
	// the !literal markers.
	clone.CopyLoaderFields(orig)

	return &clone, nil
}

// findTypedValue finds the value of an argument or flag whose EffectiveProvides matches
// the given role ("component" or "stack").
// Returns empty string if no matching argument/flag is found.
func findTypedValue(cmd *schema.Command, argumentsData map[string]string, flagsData map[string]any, semanticType string) string {
	// Check arguments first.
	for _, arg := range cmd.Arguments {
		if arg.EffectiveProvides() == semanticType {
			if val, ok := argumentsData[arg.Name]; ok {
				return val
			}
		}
	}

	// Check flags.
	for _, flag := range cmd.Flags {
		if flag.EffectiveProvides() == semanticType {
			if val, ok := flagsData[flag.Name]; ok {
				if strVal, ok := val.(string); ok {
					return strVal
				}
			}
		}
	}

	return ""
}

// validateAtmosConfig checks the Atmos configuration and returns an error instead of exiting.
// This makes the function testable by allowing errors to be handled by the caller.
func validateAtmosConfig(opts ...AtmosValidateOption) error {
	vCfg := &ValidateConfig{
		CheckStack: true, // Default value true to check the stack
	}

	// Apply options
	for _, opt := range opts {
		opt(vCfg)
	}

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return err
	}

	if vCfg.CheckStack && !atmosConfig.AllowsEmptyStackInventory() {
		atmosConfigExists, err := u.IsDirectory(atmosConfig.StacksBaseAbsolutePath)
		if !atmosConfigExists || err != nil {
			// Return an error with context instead of printing and exiting
			return errUtils.Build(errUtils.ErrStacksDirectoryDoesNotExist).
				WithCause(errUtils.ErrNoStackManifestsFound).
				WithExplanationf("Stacks directory not found:  \n%s", atmosConfig.StacksBaseAbsolutePath).
				WithContext("base_path", atmosConfig.BasePath).
				WithContext("stacks_base_path", atmosConfig.Stacks.BasePath).
				Err()
		}
	}

	return nil
}

// checkAtmosConfig checks Atmos config and exits on error.
// This is the legacy wrapper that preserves existing behavior for backward compatibility.
func checkAtmosConfig(opts ...AtmosValidateOption) {
	err := validateAtmosConfig(opts...)
	if err != nil {
		// Try to load config for error display (may fail, that's OK)
		atmosConfig, _ := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
		printMessageForMissingAtmosConfig(atmosConfig)
		errUtils.Exit(1)
	}
}

// checkAtmosConfigE checks Atmos config and returns an error instead of exiting.
// This is the testable version that should be used in commands' RunE functions.
// The returned error has exit code 1 attached for proper process termination.
func checkAtmosConfigE(opts ...AtmosValidateOption) error {
	err := validateAtmosConfig(opts...)
	if err == nil {
		return nil
	}

	// Try to load config for error display (may fail, that's OK).
	atmosConfig, _ := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)

	// Build the error using the error builder pattern.
	builder := errUtils.Build(errUtils.ErrMissingAtmosConfig).
		WithExitCode(1)

	// Build explanation with problem details.
	var explanation strings.Builder
	stacksDir := filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath)

	// Add git repo warning to explanation if applicable.
	if gitErr := verifyInsideGitRepoE(); gitErr != nil {
		explanation.WriteString(gitErr.Error())
		explanation.WriteString("\n\n")
	}

	if _, statErr := os.Stat(atmosConfig.CliConfigPath); os.IsNotExist(statErr) {
		explanation.WriteString("The `atmos.yaml` CLI config file was not found.\n\n")
	}

	if _, statErr := os.Stat(stacksDir); os.IsNotExist(statErr) {
		fmt.Fprintf(&explanation, "The default Atmos stacks directory `%s` does not exist in the current path.\n\n", stacksDir)
	} else if atmosConfig.CliConfigPath != "" {
		if _, statErr := os.Stat(atmosConfig.CliConfigPath); !os.IsNotExist(statErr) {
			fmt.Fprintf(&explanation, "The `atmos.yaml` config file specifies stacks directory as `%s`, but it does not exist.\n\n", stacksDir)
		}
	}

	if explanation.Len() > 0 {
		builder = builder.WithExplanation(strings.TrimSpace(explanation.String()))
	}

	// Add actionable hints - what the user should DO.
	builder = builder.
		WithHint("Initialize your git repository if you haven't already: git init").
		WithHint("Create atmos.yaml configuration file in your repository root").
		WithHint("Set up your stacks directory structure").
		WithHint("See documentation: https://atmos.tools/cli/configuration")

	return builder.Err()
}

// printMessageForMissingAtmosConfig prints Atmos logo and instructions on how to configure and start using Atmos.
func printMessageForMissingAtmosConfig(atmosConfig schema.AtmosConfiguration) {
	_ = data.Writeln("")
	err := tuiUtils.PrintStyledText("ATMOS")
	errUtils.CheckErrorPrintAndExit(err, "", "")

	// Check if we're in a git repo. Warn if not.
	verifyInsideGitRepo()

	stacksDir := filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath)

	var configSection string
	if atmosConfig.Default {
		// If Atmos did not find an `atmos.yaml` config file and is using the default config.
		configSection = fmt.Sprintf(missingConfigDefaultMarkdown, stacksDir)
	} else {
		// If Atmos found an `atmos.yaml` config file, but it defines invalid paths to Atmos stacks and components.
		configSection = fmt.Sprintf(missingConfigFoundMarkdown, stacksDir)
	}

	// Render as a single markdown document (not one call per section): the
	// renderer pads every call with its own leading/trailing blank line, so
	// multiple calls in sequence compound into extra blank lines between
	// sections. gettingStartedMarkdown is concatenated as plain text, not
	// interpolated as a format string, since it may itself contain literal
	// '%' characters.
	ui.MarkdownMessage("\n" + configSection + "\n" + gettingStartedMarkdown)
}

// CheckForAtmosUpdateAndPrintMessage checks if a version update is needed and prints a message if a newer version is found.
// It loads the cache, decides if it's time to check for updates, compares the current version to the latest available release,
// and if newer, prints the update message. It also updates the cache's timestamp after printing.
func CheckForAtmosUpdateAndPrintMessage(atmosConfig schema.AtmosConfiguration) {
	// If version checking is disabled in the configuration, do nothing
	if !atmosConfig.Version.Check.Enabled {
		return
	}

	// Load the cache
	cacheCfg, err := cfg.LoadCache()
	if err != nil {
		log.Warn("Could not load cache", "error", err)
		return
	}

	// Determine if it's time to check for updates based on frequency and last_checked
	if !cfg.ShouldCheckForUpdates(cacheCfg.LastChecked, atmosConfig.Version.Check.Frequency) {
		// Not due for another check yet, so return without printing anything
		return
	}

	// Get the latest Atmos release from GitHub
	latestReleaseTag, err := u.GetLatestGitHubRepoRelease("cloudposse", "atmos")
	if err != nil {
		log.Warn("Failed to retrieve latest Atmos release info", "error", err)
		return
	}

	if latestReleaseTag == "" {
		log.Warn("No release information available")
		return
	}

	// Print the update message only when the latest release is semantically newer, so a newer
	// build or prerelease is never told to "update" to an older release.
	if latestVersion, newer := upgrade.NewerRelease(version.Version, latestReleaseTag); newer {
		root := atmosConfig.Toolchain.InstallPath
		if root != "" && !filepath.IsAbs(root) {
			root = filepath.Join(atmosConfig.BasePathAbsolute, root)
		}
		installation := installer.Detect(context.Background(), installer.WithNativeRoots(root))
		upgrade.PrintNotice(version.Version, latestVersion, installation.UpgradeHint(latestVersion))
	}

	// Update the cache to mark the current timestamp
	cacheCfg.LastChecked = time.Now().Unix()
	if saveErr := cfg.SaveCache(cacheCfg); saveErr != nil {
		log.Warn("Unable to save cache", "error", saveErr)
	}
}

// Check Atmos is version command.
func isVersionCommand() bool {
	return isVersionCommandWithArgs(os.Args)
}

// isVersionCommandWithArgs checks if the given args represent a version command.
// This is a testable version of isVersionCommand that accepts args as a parameter.
// It only recognizes root-level version requests. Once a real command token is
// reached, any later --version belongs to that command.
func isVersionCommandWithArgs(args []string) bool {
	if len(args) < 2 {
		return false
	}

	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "version" || arg == "--version" {
			return true
		}
		if arg == "--" {
			return false
		}
		skip, consumesValue := isSkippableRootFlag(arg)
		if !skip {
			// A real command token (or an unrecognized flag) ends the scan.
			return false
		}
		// "--no-color false" carries an explicit boolean value in the next arg.
		if !consumesValue && boolFlagHasSeparateValue(arg, args, i) {
			i++
			continue
		}
		if consumesValue {
			i++ // The flag's value is the next arg.
		}
	}
	return false
}

// isSkippableRootFlag reports whether arg is a root-level flag that should be
// skipped while scanning for a version request. The consumesValue result is
// true when the flag takes a separate value argument (i.e. a value flag without
// an inline `=value`).
func isSkippableRootFlag(arg string) (skip, consumesValue bool) {
	if isRootBoolFlag(arg) {
		return true, false
	}
	if isRootValueFlag(arg) {
		return true, !strings.Contains(arg, equalsSign)
	}
	if strings.HasPrefix(arg, "-C") && arg != "-C" {
		return true, false
	}
	return false, false
}

// boolFlagHasSeparateValue reports whether arg is a bare root boolean flag followed
// by an explicit "true"/"false" literal in args[i+1] (for example "--logs-color false").
// Any other following argument is a command or another flag, not the flag's value.
func boolFlagHasSeparateValue(arg string, args []string, i int) bool {
	return isRootBoolFlag(arg) && !strings.Contains(arg, equalsSign) &&
		i+1 < len(args) && terminalenv.IsBoolLiteral(args[i+1])
}

// isRootBoolFlag recognizes root boolean flags, including aliases and inline values,
// so command discovery can distinguish flag values from command names.
func isRootBoolFlag(arg string) bool {
	flagName := strings.SplitN(arg, equalsSign, 2)[0]
	switch flagName {
	case "--ai",
		"--docs",
		"--force-color",
		"--force-tty",
		"--heatmap",
		"--help",
		"-h",
		"--interactive",
		"--mask",
		"--no-color",
		"--logs-color",
		"--profiler-enabled",
		"--verbose",
		"-v":
		return true
	default:
		return false
	}
}

func isRootValueFlag(arg string) bool {
	flagName := strings.SplitN(arg, equalsSign, 2)[0]
	switch flagName {
	case "--base-path",
		"--chdir",
		"-C",
		"--config",
		"--config-path",
		"--heatmap-mode",
		"--identity",
		"--logs-file",
		"--links",
		"--logs-level",
		"--pager",
		"--profile",
		"--profile-file",
		"--profile-type",
		"--profiler-host",
		"--profiler-port",
		"--redirect-stderr",
		"--settings-list-merge-strategy",
		"--skill",
		"--use-version":
		return true
	default:
		return false
	}
}

// isHelpRequestedInArgs reports whether this invocation is a help request.
// Help screens must always render — even when atmos.yaml is missing or
// invalid — so config-load failures are tolerated when this returns true.
// Uses the same argument matching as the root help function.
func isHelpRequestedInArgs() bool {
	return Contains(os.Args, "help") || Contains(os.Args, "--help") || Contains(os.Args, "-h")
}

// isVersionManagementCommand checks if the current command is a version management command.
// These commands should not trigger re-exec to avoid infinite loops.
func isVersionManagementCommand(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}

	// Check the command hierarchy.
	cmdName := cmd.Name()

	// Direct version subcommands that manage local installations (install, uninstall).
	// Note: "list" is excluded because it can reasonably work with --use-version
	// to list releases using a different Atmos version.
	if cmd.Parent() != nil && cmd.Parent().Name() == "version" {
		return cmdName == "install" || cmdName == "uninstall"
	}

	// The version command itself (shows current version).
	if cmdName == "version" && cmd.Parent() != nil && cmd.Parent().Name() == "atmos" {
		return true
	}

	return false
}

// handleHelpRequest shows help content and exits only if the first argument is "help" or "--help" or "-h".
func handleHelpRequest(cmd *cobra.Command, args []string) {
	if (len(args) > 0 && args[0] == "help") || Contains(args, "--help") || Contains(args, "-h") {
		cmd.Help()
		errUtils.Exit(0)
	}
}

// showUsageAndExit we display the Markdown usage or fallback to our custom usage.
// Markdown usage is not compatible with all outputs. We should therefore have fallback option.
func showUsageAndExit(cmd *cobra.Command, args []string) {
	if len(args) == 0 {
		showErrorExampleFromMarkdown(cmd, "")
	}
	if len(args) > 0 {
		showErrorExampleFromMarkdown(cmd, args[0])
	}
	errUtils.Exit(1)
}

// showArgCountErrorAndExit renders a wrong-number/format-of-arguments error
// using Cobra's own Args validator message (e.g. "accepts 1 arg(s), received
// 2"), instead of the "Unknown command" message showErrorExampleFromMarkdown
// always produces. Only called for leaf commands with no subcommands, where a
// validation failure can only mean the arguments themselves are wrong --
// never an unrecognized subcommand name. Some validators (e.g. cobra.NoArgs)
// already embed the command path in their own message, so it's only
// prepended here when the message doesn't already mention it.
func showArgCountErrorAndExit(cmd *cobra.Command, argErr error) {
	msg := argErr.Error()
	if !strings.Contains(msg, cmd.CommandPath()) {
		msg = fmt.Sprintf("`%s` %s", cmd.CommandPath(), msg)
	}
	showUsageExample(cmd, msg+"\n")
}

func showFlagUsageAndExit(cmd *cobra.Command, err error) error {
	unknownCommand := fmt.Sprintf("%v for command `%s`\n\n", err.Error(), cmd.CommandPath())
	args := strings.Split(err.Error(), ": ")
	if len(args) == 2 {
		if strings.Contains(args[0], "flag needs an argument") {
			unknownCommand = fmt.Sprintf("`%s` %s for command `%s`\n\n", args[1], args[0], cmd.CommandPath())
		} else {
			unknownCommand = fmt.Sprintf("%s `%s` for command `%s`\n\n", args[0], args[1], cmd.CommandPath())
		}
	}
	showUsageExample(cmd, unknownCommand)
	return errUtils.WithExitCode(err, 1)
}

// GetConfigAndStacksInfo processes the CLI config and stacks.
// Exported for use by command packages (e.g., terraform package).
func GetConfigAndStacksInfo(commandName string, cmd *cobra.Command, args []string) (schema.ConfigAndStacksInfo, error) {
	return getConfigAndStacksInfo(commandName, cmd, args)
}

// getConfigAndStacksInfo processes the CLI config and stacks.
// Returns error instead of calling os.Exit for better testability.
func getConfigAndStacksInfo(commandName string, cmd *cobra.Command, args []string) (schema.ConfigAndStacksInfo, error) {
	// Check Atmos configuration.
	if err := validateAtmosConfig(); err != nil {
		return schema.ConfigAndStacksInfo{}, err
	}

	var argsAfterDoubleDash []string
	finalArgs := args

	doubleDashIndex := lo.IndexOf(args, "--")
	if doubleDashIndex > 0 {
		finalArgs = lo.Slice(args, 0, doubleDashIndex)
		argsAfterDoubleDash = lo.Slice(args, doubleDashIndex+1, len(args))
	} else if len(args) > 0 {
		// Callers prepend the operation name; Cobra's separator index applies
		// only to the remaining RunE arguments, after it consumed the literal --.
		positional, separated := pkgFlags.SplitArgsAtDash(cmd, args[1:])
		finalArgs = append([]string{args[0]}, positional...)
		argsAfterDoubleDash = separated
	}

	info, err := e.ProcessCommandLineArgs(commandName, cmd, finalArgs, argsAfterDoubleDash)
	if err != nil {
		return schema.ConfigAndStacksInfo{}, err
	}

	// Resolve path-based component arguments to component names.
	if info.NeedsPathResolution && info.ComponentFromArg != "" {
		if err := resolveComponentPath(&info, commandName); err != nil {
			return schema.ConfigAndStacksInfo{}, err
		}
	}

	return info, nil
}

// resolveComponentPath resolves a path-based component argument to a component name.
// It validates the component exists in the specified stack and handles ambiguous paths.
func resolveComponentPath(info *schema.ConfigAndStacksInfo, commandName string) error {
	// Initialize config with processStacks=true to enable stack-based validation.
	// This is needed to detect ambiguous paths (multiple components referencing the same folder).
	atmosConfig, err := cfg.InitCliConfig(*info, true)
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrPathResolutionFailed, err)
	}

	// Resolve component from path WITH stack validation.
	// This will:
	// 1. Extract the component name from the path (e.g., "vpc" from "components/terraform/vpc")
	// 2. Look up which Atmos components reference this terraform folder in the stack
	// 3. If multiple components reference the same folder, return an ambiguous path error.
	resolvedComponent, err := e.ResolveComponentFromPath(
		&atmosConfig,
		info.ComponentFromArg,
		info.Stack,
		commandName, // Component type is the command name (terraform, helmfile, packer).
	)
	if err != nil {
		return handlePathResolutionError(err)
	}

	log.Debug(
		"Resolved component from path",
		"original_path", info.ComponentFromArg,
		"resolved_component", resolvedComponent,
		"stack", info.Stack,
	)

	info.ComponentFromArg = resolvedComponent
	info.NeedsPathResolution = false // Mark as resolved.
	return nil
}

// handlePathResolutionError wraps path resolution errors with appropriate hints.
func handlePathResolutionError(err error) error {
	// These errors already have detailed hints from the resolver, return directly.
	// Using fmt.Errorf to wrap would lose the cockroachdb/errors hints.
	if errors.Is(err, errUtils.ErrAmbiguousComponentPath) ||
		errors.Is(err, errUtils.ErrComponentNotInStack) ||
		errors.Is(err, errUtils.ErrStackNotFound) ||
		errors.Is(err, errUtils.ErrUserAborted) {
		return err
	}
	// Generic path resolution error - add hint.
	// Use WithCause to preserve the underlying error for errors.Is introspection.
	return errUtils.Build(errUtils.ErrPathResolutionFailed).
		WithCause(err).
		WithHint("Make sure the path is within your component directories").
		Err()
}

// enableHeatmapIfRequested checks os.Args for --heatmap and --heatmap-mode flags.
// This is needed for commands with DisableFlagParsing=true (terraform, helmfile, packer)
// where Cobra doesn't parse the flags, so PersistentPreRun can't detect them.
// We only enable tracking if --heatmap is present; --heatmap-mode is only relevant when --heatmap is set.
func enableHeatmapIfRequested() {
	for _, arg := range os.Args {
		if arg == "--heatmap" {
			perf.EnableTracking(true)
			return
		}
	}
}

// isGitRepository checks if the current directory is within a git repository.
func isGitRepository() bool {
	_, err := git.PlainOpenWithOptions(currentDirPath, &git.PlainOpenOptions{
		DetectDotGit: true,
	})
	if err != nil {
		if !errors.Is(err, git.ErrRepositoryNotExists) {
			log.Debug("Git check failed", "error", err)
		}
		return false
	}

	return true
}

// verifyInsideGitRepo checks if we're in a git repo.
func verifyInsideGitRepo() bool {
	// Check if we're in a git repo
	if !isGitRepository() {
		log.Warn("You're not inside a git repository. Atmos feels lonely outside - bring it home!")
		return false
	}
	return true
}

// verifyInsideGitRepoE returns an error if not inside a git repository.
// This is the testable version that returns an error instead of just logging.
func verifyInsideGitRepoE() error {
	if !isGitRepository() {
		return fmt.Errorf("%w: Atmos feels lonely outside, bring it home", errUtils.ErrNotInGitRepository)
	}
	return nil
}

func showErrorExampleFromMarkdown(cmd *cobra.Command, arg string) {
	commandPath := cmd.CommandPath()
	suggestions := []string{}
	details := fmt.Sprintf("You invoked `%s` incorrectly.\n", commandPath)
	if len(arg) > 0 {
		details = fmt.Sprintf("Unknown command `%s` for `%s`\n", arg, commandPath)
	} else if len(cmd.Commands()) != 0 && arg == "" {
		details = fmt.Sprintf("`%s` requires a subcommand.\n", commandPath)
	}
	if len(arg) > 0 {
		suggestions = cmd.SuggestionsFor(arg)
	}
	if len(suggestions) > 0 {
		details = details + "Did you mean this?\n"
		for _, suggestion := range suggestions {
			details += "* " + suggestion + "\n"
		}
	} else {
		if len(cmd.Commands()) > 0 {
			details += "\nValid subcommands are:\n"
		}
		// Retrieve valid subcommands dynamically
		for _, subCmd := range cmd.Commands() {
			details = details + "* " + subCmd.Name() + "\n"
		}
	}
	showUsageExample(cmd, details)
}

func showUsageExample(cmd *cobra.Command, details string) {
	contentName := strings.ReplaceAll(strings.ReplaceAll(cmd.CommandPath(), " ", "_"), "-", "_")
	suggestion := fmt.Sprintf("Run `%s --help` for usage.\n\nDocumentation: %s", cmd.CommandPath(), internal.ResolveCommandMetadata(cmd).DocumentationURL)
	details = appendUsageSection(details, cmd)
	if exampleContent, ok := examples[contentName]; ok {
		details += "\n## Usage Examples:\n" + exampleContent.Content
	}
	errUtils.CheckErrorPrintAndExit(errors.New(details), "Incorrect Usage", suggestion)
}

// appendUsageSection appends a generated "Usage" Markdown section (a fenced
// shell block containing the command's usage lines) to the details string.
// When the command yields no usage lines, details is returned unchanged.
func appendUsageSection(details string, cmd *cobra.Command) string {
	usage := commandUsageLines(cmd)
	if usage == "" {
		return details
	}

	return details + "\n## Usage\n\n```shell\n" + usage + "\n```\n"
}

// commandUsageLines generates the usage line(s) for a cobra command: the
// UseLine when the command is runnable, plus a "<path> [sub-command] [flags]"
// line when it has available subcommands. Returns an empty string for a nil
// command.
func commandUsageLines(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}

	lines := []string{}
	if cmd.Runnable() {
		lines = append(lines, cmd.UseLine())
	}
	if cmd.HasAvailableSubCommands() {
		lines = append(lines, fmt.Sprintf("%s [sub-command] [flags]", cmd.CommandPath()))
	}

	return strings.Join(lines, "\n")
}

// StackFlagCompletion provides shell completion for the --stack flag.
// If a component was provided as the first positional argument, it filters stacks
// to only those containing that component.
func StackFlagCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	// If a component was provided as the first argument, filter stacks by that component.
	if len(args) > 0 && args[0] != "" {
		component := args[0]

		// Check if argument is a path that needs resolution
		// Paths are: ".", or contain path separators
		if component == "." || strings.Contains(component, string(filepath.Separator)) {
			// Attempt to resolve path to component name for stack filtering
			// Use silent error handling - if resolution fails, just list all stacks (graceful degradation)
			configAndStacksInfo := schema.ConfigAndStacksInfo{}
			atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
			if err == nil {
				// Determine component type from command
				// Walk up command chain to find root command (terraform, helmfile, packer)
				componentType := determineComponentTypeFromCommand(cmd)

				// Try to resolve the path (without stack context for completion)
				resolvedComponent, err := e.ResolveComponentFromPath(
					&atmosConfig,
					component,
					"", // No stack context yet - we're completing the stack flag
					componentType,
				)
				if err != nil {
					// If resolution fails, fall through to list all stacks (graceful degradation)
					log.Trace(
						"Could not resolve path for stack completion, listing all stacks",
						"path", component,
						"error", err,
					)
					output, err := listStacks(cmd)
					if err != nil {
						return nil, cobra.ShellCompDirectiveNoFileComp
					}
					return output, cobra.ShellCompDirectiveNoFileComp
				}
				component = resolvedComponent
				log.Trace(
					"Resolved path for stack completion",
					"original", args[0],
					"resolved", component,
				)
			}
		}

		output, err := listStacksForComponent(component)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return output, cobra.ShellCompDirectiveNoFileComp
	}

	// Otherwise, list all stacks.
	output, err := listStacks(cmd)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return output, cobra.ShellCompDirectiveNoFileComp
}

// determineComponentTypeFromCommand walks up the command chain to find the component type.
func determineComponentTypeFromCommand(cmd *cobra.Command) string {
	// Walk up to find the root component command (terraform, helmfile, packer).
	current := cmd
	for current != nil {
		switch current.Name() {
		case "terraform":
			return "terraform"
		case "helmfile":
			return "helmfile"
		case "packer":
			return "packer"
		}
		current = current.Parent()
	}
	// Default to terraform if we can't determine
	return "terraform"
}

// listStacksForComponent returns stacks that contain the specified component.
// It initializes the CLI configuration, describes all stacks, and filters them
// to include only those defining the given component.
func listStacksForComponent(component string) ([]string, error) {
	configAndStacksInfo := schema.ConfigAndStacksInfo{}

	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	stacksMap, err := e.ExecuteDescribeStacks(&atmosConfig, "", nil, nil, nil, false, false, false, false, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	output, err := l.FilterAndListStacks(stacksMap, component)
	return output, err
}

// listStacks is a wrapper that calls the list package's listAllStacks function.
func listStacks(cmd *cobra.Command) ([]string, error) {
	configAndStacksInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
	if err != nil {
		return nil, fmt.Errorf("error initializing CLI config: %v", err)
	}

	stacksMap, err := e.ExecuteDescribeStacks(&atmosConfig, "", nil, nil, nil, false, false, false, false, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error describing stacks: %v", err)
	}

	output, err := l.FilterAndListStacks(stacksMap, "")
	return output, err
}

// listComponents is a wrapper that lists all components.
func listComponents(cmd *cobra.Command) ([]string, error) {
	flags := cmd.Flags()
	stackFlag, err := flags.GetString("stack")
	if err != nil {
		stackFlag = ""
	}

	configAndStacksInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
	if err != nil {
		return nil, fmt.Errorf("error initializing CLI config: %v", err)
	}

	stacksMap, err := e.ExecuteDescribeStacks(&atmosConfig, "", nil, nil, nil, false, false, false, false, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error describing stacks: %v", err)
	}

	output, err := l.FilterAndListComponents(stackFlag, stacksMap)
	return output, err
}

func AddStackCompletion(cmd *cobra.Command) {
	if cmd.Flag(FlagStack) == nil {
		cmd.PersistentFlags().StringP(FlagStack, "s", "", stackHint)
	}
	_ = cmd.RegisterFlagCompletionFunc(FlagStack, StackFlagCompletion)
}

// identityFlagCompletion provides shell completion for identity flags by fetching
// available identities from the Atmos configuration.
func identityFlagCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var identities []string
	if atmosConfig.Auth.Identities != nil {
		for name := range atmosConfig.Auth.Identities {
			identities = append(identities, name)
		}
	}

	sort.Strings(identities)

	return identities, cobra.ShellCompDirectiveNoFileComp
}

// AddIdentityCompletion registers shell completion for the identity flag if present on the command.
func AddIdentityCompletion(cmd *cobra.Command) {
	if cmd.Flag(customCommandKeyIdentity) != nil {
		if err := cmd.RegisterFlagCompletionFunc(customCommandKeyIdentity, identityFlagCompletion); err != nil {
			log.Trace("Failed to register identity flag completion", "error", err)
		}
	}
}

// identityArgCompletion provides shell completion for identity positional arguments.
// It returns a list of available identities from the Atmos configuration.
func identityArgCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	// Only complete the first positional argument.
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var identities []string
	if atmosConfig.Auth.Identities != nil {
		for name := range atmosConfig.Auth.Identities {
			identities = append(identities, name)
		}
	}

	sort.Strings(identities)

	return identities, cobra.ShellCompDirectiveNoFileComp
}

func ComponentsArgCompletion(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		// Check if user is typing a path
		// Enable directory completion for paths
		// Check for both platform-specific separator and forward slash (works on all platforms)
		if toComplete == "." || strings.Contains(toComplete, string(filepath.Separator)) || strings.Contains(toComplete, "/") {
			log.Trace("Enabling directory completion for path input", "toComplete", toComplete)
			return nil, cobra.ShellCompDirectiveFilterDirs
		}

		// Otherwise, suggest component names from stack configurations
		output, err := listComponents(cmd)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return output, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) > 0 {
		flagName := args[len(args)-1]
		if strings.HasPrefix(flagName, "--") {
			flagName = strings.ReplaceAll(flagName, "--", "")
		}
		if strings.HasPrefix(toComplete, "--") {
			flagName = strings.ReplaceAll(toComplete, "--", "")
		}
		flagName = strings.ReplaceAll(flagName, "=", "")
		if option, ok := cmd.GetFlagCompletionFunc(flagName); ok {
			return option(cmd, args, toComplete)
		}
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// Contains checks if a slice of strings contains an exact match for the target string.
func Contains(slice []string, target string) bool {
	for _, item := range slice {
		if item == target {
			return true
		}
	}
	return false
}

// processCustomComponentType registers a custom component type and resolves its configuration.
//
//nolint:revive // argument-limit: parameters are necessary for component processing
func processCustomComponentType(
	_ *schema.AtmosConfiguration,
	commandConfig *schema.Command,
	argumentsData map[string]string,
	flagsData map[string]any,
	data map[string]any,
	authManager auth.AuthManager,
) {
	componentConfig, err := resolveCustomComponentConfig(
		commandConfig,
		argumentsData,
		flagsData,
		authManager,
		custom.EnsureRegistered,
		e.ExecuteDescribeComponent,
	)
	errUtils.CheckErrorPrintAndExit(err, "", "")
	data["Component"] = componentConfig
}

// appendComponentEnvVars exports a custom component's resolved `env` section (from the
// describe-component result) into the step subprocess environment, mirroring how the built-in
// terraform/helmfile/packer/ansible providers export `ComponentEnvSection`. Without this, a custom
// component's `env` section (including resolved `!secret` values) would only be available as
// `{{ .Component.env.* }}` template data and never reach the step subprocess. Null and "null"
// values are skipped (same convention as pkg/env.ConvertEnvVars). Existing entries are overwritten,
// so callers can layer the command-level `env:` on top for higher precedence. Keys are applied in
// sorted order for deterministic output.
func appendComponentEnvVars(env []string, componentConfig map[string]any) []string {
	defer perf.Track(nil, "cmd.appendComponentEnvVars")()

	envSection, ok := componentConfig[cfg.EnvSectionName].(map[string]any)
	if !ok {
		return env
	}

	keys := make([]string, 0, len(envSection))
	for k := range envSection {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		v := envSection[k]
		if v == nil || v == "null" {
			continue
		}
		env = envpkg.UpdateEnvVar(env, k, fmt.Sprint(v))
	}

	return env
}

// resolveCustomComponentConfig finds the component/stack, registers the custom type,
// and resolves the component config. It returns an error instead of exiting so it is
// testable; the caller is responsible for handling the error (see processCustomComponentType).
// The ensureRegisteredFn and describeFn dependencies are injected to enable unit testing.
//
//nolint:revive // argument-limit: parameters are necessary for component processing
func resolveCustomComponentConfig(
	commandConfig *schema.Command,
	argumentsData map[string]string,
	flagsData map[string]any,
	authManager auth.AuthManager,
	ensureRegisteredFn func(typeName, basePath string) error,
	describeFn func(*e.ExecuteDescribeComponentParams) (map[string]any, error),
) (map[string]any, error) {
	defer perf.Track(nil, "cmd.resolveCustomComponentConfig")()

	// Find component name from argument/flag with provides: component.
	componentName := findTypedValue(commandConfig, argumentsData, flagsData, semanticTypeComponent)
	if componentName == "" {
		return nil, errUtils.ErrComponentArgumentNotFound
	}

	// Find stack name from argument/flag with provides: stack.
	stackName := findTypedValue(commandConfig, argumentsData, flagsData, semanticTypeStack)
	if stackName == "" {
		return nil, errUtils.ErrStackArgumentNotFound
	}

	// Register the custom component type if not already registered.
	basePath := commandConfig.Component.BasePath
	if basePath == "" {
		basePath = fmt.Sprintf("components/%s", commandConfig.Component.Type)
	}
	if err := ensureRegisteredFn(commandConfig.Component.Type, basePath); err != nil {
		return nil, err
	}

	// Get the config for the component in the stack.
	return describeFn(&e.ExecuteDescribeComponentParams{
		ResolveSecrets:       true,
		Component:            componentName,
		Stack:                stackName,
		ComponentType:        commandConfig.Component.Type,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          authManager,
	})
}
