package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	comp "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

var describeComponentErrorModeParser *flags.StandardParser

// useMocksFlagName is the name of the describe component --use-mocks flag.
const useMocksFlagName = "use-mocks"

// describeComponentArgs requires exactly one component argument, except that it lets a mode passed
// to --use-mocks with a space (`--use-mocks always`) through to RunE, which reports it with a hint
// via checkDescribeComponentSeparatedMocksMode instead of the generic "accepts 1 arg(s)" usage error.
func describeComponentArgs(cmd *cobra.Command, args []string) error {
	// RunE reports the --use-mocks error (with its hint) itself, so only the arity check is skipped.
	if hasUseMocksArgumentError(cmd, args) {
		return nil
	}
	return cobra.ExactArgs(1)(cmd, args)
}

// hasUseMocksArgumentError reports whether checkDescribeComponentSeparatedMocksMode would fail.
func hasUseMocksArgumentError(cmd *cobra.Command, args []string) bool {
	return checkDescribeComponentSeparatedMocksMode(cmd, args) != nil
}

// checkDescribeComponentSeparatedMocksMode returns the --use-mocks separated-mode error when the
// arguments after the component include a mocks mode word, and nil otherwise. A --use-mocks value
// that fails to parse is returned too; RunE would report the same error from flag parsing.
func checkDescribeComponentSeparatedMocksMode(cmd *cobra.Command, args []string) error {
	if len(args) < 2 {
		return nil
	}
	rawUseMocks, err := cmd.Flags().GetString(useMocksFlagName)
	if err != nil {
		return err
	}
	enabled, mode, err := cfg.ParseUseMocksFlag(rawUseMocks)
	if err != nil {
		return err
	}
	return cfg.CheckUseMocksSeparatedMode(enabled, mode, args[1:])
}

// describeComponentCmd describes configuration for components.
var describeComponentCmd = &cobra.Command{
	Use:                "component",
	Short:              "Show configuration details for an Atmos component in a stack",
	Long:               `Display the configuration details for a specific Atmos component within a designated Atmos stack, including its dependencies, settings, and overrides.`,
	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
	Args:               describeComponentArgs,
	RunE: getRunnableDescribeComponentCmd(getRunnableDescribeComponentCmdProps{
		checkAtmosConfigE:        checkAtmosConfigE,
		initCliConfig:            cfg.InitCliConfig,
		isExplicitComponentPath:  comp.IsExplicitComponentPath,
		resolveComponentFromPath: e.ResolveComponentFromPathWithoutTypeCheck,
		executeDescribeComponent: e.ExecuteDescribeComponent,
		newDescribeComponentExec: e.NewDescribeComponentExec(),
	}),
	ValidArgsFunction: ComponentsArgCompletion,
}

type getRunnableDescribeComponentCmdProps struct {
	checkAtmosConfigE        func(opts ...AtmosValidateOption) error
	initCliConfig            func(info schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error)
	isExplicitComponentPath  func(component string) bool
	resolveComponentFromPath func(atmosConfig *schema.AtmosConfiguration, component string, stack string) (string, error)
	executeDescribeComponent func(params *e.ExecuteDescribeComponentParams) (map[string]any, error)
	newDescribeComponentExec e.DescribeComponentCmdExec
}

// describeComponentFlags holds parsed flag values for the describe component command.
type describeComponentFlags struct {
	stack                string
	format               string
	file                 string
	processTemplates     bool
	processYamlFunctions bool
	useMocks             bool
	mocksMode            string
	query                string
	skip                 []string
	provenance           bool
	provenanceExplicit   bool
	errorMode            string
}

// parseDescribeComponentFlags extracts all flag values from the command.
func parseDescribeComponentFlags(cmd *cobra.Command) (describeComponentFlags, error) {
	flags := cmd.Flags()
	var f describeComponentFlags
	var err error

	if f.stack, err = flags.GetString("stack"); err != nil {
		return f, err
	}
	if f.format, err = flags.GetString("format"); err != nil {
		return f, err
	}
	if f.file, err = flags.GetString("file"); err != nil {
		return f, err
	}
	if f.processTemplates, err = flags.GetBool("process-templates"); err != nil {
		return f, err
	}
	if f.processYamlFunctions, err = flags.GetBool("process-functions"); err != nil {
		return f, err
	}
	rawUseMocks, err := flags.GetString(useMocksFlagName)
	if err != nil {
		return f, err
	}
	if f.useMocks, f.mocksMode, err = cfg.ParseUseMocksFlag(rawUseMocks); err != nil {
		return f, err
	}
	if f.query, err = flags.GetString("query"); err != nil {
		return f, err
	}
	if f.skip, err = flags.GetStringSlice("skip"); err != nil {
		return f, err
	}
	if f.provenance, err = flags.GetBool("provenance"); err != nil {
		return f, err
	}
	// An explicit --provenance beats the `describe.provenance` config default.
	f.provenanceExplicit = flags.Changed("provenance")
	return f, nil
}

// buildConfigAndStacksInfoFromFlags constructs ConfigAndStacksInfo from global CLI flags.
func buildConfigAndStacksInfoFromFlags(cmd *cobra.Command, component, stack string) schema.ConfigAndStacksInfo {
	flags := cmd.Flags()
	info := schema.ConfigAndStacksInfo{
		ComponentFromArg: component,
		Stack:            stack,
	}
	if bp, _ := flags.GetString("base-path"); bp != "" {
		info.BasePath = bp
	}
	if cfgFiles, _ := flags.GetStringSlice("config"); len(cfgFiles) > 0 {
		info.AtmosConfigFilesFromArg = cfgFiles
	}
	if cfgDirs, _ := flags.GetStringSlice("config-path"); len(cfgDirs) > 0 {
		info.AtmosConfigDirsFromArg = cfgDirs
	}
	if profiles, _ := flags.GetStringSlice("profile"); len(profiles) > 0 {
		info.ProfilesFromArg = profiles
	}
	return info
}

// resolveAuthManagerParams groups parameters for resolveAuthManager.
type resolveAuthManagerParams struct {
	props                *getRunnableDescribeComponentCmdProps
	atmosConfig          *schema.AtmosConfiguration
	component            string
	stack                string
	identityName         string
	identityExplicit     bool
	processYamlFunctions bool
}

// resolveAuthManager creates an AuthManager when identity is explicitly requested or when
// enabled YAML functions can read an identity-backed store. The latter manager is deliberately
// unauthenticated: the store resolver authenticates its configured identity only if the store
// is actually read, preserving describe component's non-eager inspection behavior.
func resolveAuthManager(p *resolveAuthManagerParams) (auth.AuthManager, error) {
	if authdeferred.ConfigureAuth(p.atmosConfig, p.identityName) {
		return p.atmosConfig.AuthManager.(auth.AuthManager), nil
	}
	needsStoreAuth := p.processYamlFunctions && hasIdentityBackedStore(p.atmosConfig)
	// Environment selection is just as explicit as --identity.
	explicit := p.identityExplicit || p.identityName != ""
	if !explicit && !needsStoreAuth {
		return nil, nil
	}

	mergedAuthConfig := auth.CopyGlobalAuthConfig(&p.atmosConfig.Auth)

	// Get component config to extract auth section (without YAML functions to avoid circular dependency).
	componentConfig, componentErr := p.props.executeDescribeComponent(&e.ExecuteDescribeComponentParams{
		Component:            p.component,
		Stack:                p.stack,
		ProcessTemplates:     false,
		ProcessYamlFunctions: false,
		Skip:                 nil,
		AuthManager:          nil,
	})
	if componentErr != nil {
		if errors.Is(componentErr, errUtils.ErrInvalidComponent) {
			return nil, componentErr
		}
		// For other errors (e.g., permission issues), continue with global auth config.
	} else {
		var err error
		mergedAuthConfig, err = auth.MergeStoredComponentAuthFromConfig(&p.atmosConfig.Auth, componentConfig, p.atmosConfig, cfg.AuthSectionName)
		if err != nil {
			return nil, err
		}
	}

	if !explicit {
		return auth.CreateManagerWithAtmosConfigForStack(mergedAuthConfig, p.atmosConfig, p.stack)
	}

	return CreateAuthManagerFromIdentityWithAtmosConfig(p.identityName, mergedAuthConfig, p.atmosConfig, p.stack)
}

// hasIdentityBackedStore reports whether a configured store requires Atmos identity
// resolution. Stores without an identity retain their ambient SDK credential behavior.
func hasIdentityBackedStore(atmosConfig *schema.AtmosConfiguration) bool {
	if atmosConfig == nil {
		return false
	}

	for name, storeConfig := range atmosConfig.StoresConfig {
		if storeConfig.Identity == "" {
			continue
		}
		if _, ok := atmosConfig.Stores[name].(store.IdentityAwareStore); ok {
			return true
		}
	}

	return false
}

func getRunnableDescribeComponentCmd(
	g getRunnableDescribeComponentCmdProps,
) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if err := g.checkAtmosConfigE(); err != nil {
			return err
		}

		if err := checkDescribeComponentSeparatedMocksMode(cmd, args); err != nil {
			return err
		}
		if len(args) != 1 {
			return fmt.Errorf("%w: the command requires one argument `component`", errUtils.ErrInvalidArguments)
		}

		if err := resolveDescribeComponentStack(cmd, args); err != nil {
			return err
		}

		f, err := parseDescribeComponentFlags(cmd)
		if err != nil {
			return err
		}
		if f.useMocks && !f.processYamlFunctions {
			return fmt.Errorf("%w: --use-mocks requires --process-functions=true", errUtils.ErrInvalidFlagValue)
		}

		component := args[0]
		needsPathResolution := g.isExplicitComponentPath(component)

		info := buildConfigAndStacksInfoFromFlags(cmd, component, f.stack)

		atmosConfig, err := g.initCliConfig(info, needsPathResolution)
		if err != nil {
			return handleConfigError(err, needsPathResolution, component, f.stack)
		}
		if cmd.Flags().Lookup(describeErrorModeFlagName) != nil {
			if err = resolveDescribeErrorModeFlag(cmd, viper.GetViper(), describeComponentErrorModeParser); err != nil {
				return err
			}
			if f.errorMode, err = cmd.Flags().GetString(describeErrorModeFlagName); err != nil {
				return err
			}
		}
		f.errorMode = e.ResolveErrorMode(f.errorMode, atmosConfig.Describe.ErrorMode)
		if f.errorMode != "strict" && f.errorMode != "warn" && f.errorMode != "silent" {
			return fmt.Errorf("%w: %q", e.ErrInvalidErrorMode, f.errorMode)
		}

		// Validated here (after resolveDescribeComponentStack's interactive prompt has
		// had a chance to fill it in, and after the flag-shape validations above) rather
		// than via cmd.MarkPersistentFlagRequired("stack"): that Cobra-native mechanism
		// runs BEFORE RunE and would bypass the prompt entirely. See
		// resolveDescribeComponentStack's doc comment for the full rationale.
		if f.stack == "" {
			return errUtils.ErrMissingStack
		}

		component, err = resolveComponentFromPathIfNeeded(&g, &atmosConfig, component, f.stack, needsPathResolution)
		if err != nil {
			return err
		}

		identityName := GetIdentityFromFlags(cmd, os.Args)
		identityExplicit := cmd.Flags().Changed(cfg.IdentityFlagName)
		authManager, err := resolveAuthManager(&resolveAuthManagerParams{
			props:                &g,
			atmosConfig:          &atmosConfig,
			component:            component,
			stack:                f.stack,
			identityName:         identityName,
			identityExplicit:     identityExplicit,
			processYamlFunctions: f.processYamlFunctions,
		})
		if err != nil {
			return err
		}

		return g.newDescribeComponentExec.ExecuteDescribeComponentCmd(e.DescribeComponentParams{
			Component:            component,
			Stack:                f.stack,
			ProcessTemplates:     f.processTemplates,
			ProcessYamlFunctions: f.processYamlFunctions,
			UseMocks:             f.useMocks,
			MocksMode:            f.mocksMode,
			Skip:                 f.skip,
			Query:                f.query,
			Format:               f.format,
			File:                 f.file,
			Provenance:           f.provenance,
			ProvenanceExplicit:   f.provenanceExplicit,
			ErrorMode:            f.errorMode,
			AuthManager:          authManager,
		})
	}
}

// describeComponentStackCompletion is the completion function used to prompt for a
// missing --stack flag. A package-level var (rather than calling StackFlagCompletion
// directly) so tests can substitute a fake completion function without needing a
// real Atmos config/stacks setup -- mirroring the existing seam pattern used for
// initCliConfig/executeDescribeStacks in cmd/terraform/shared/prompt.go.
var describeComponentStackCompletion flags.CompletionFunc = StackFlagCompletion

// resolveDescribeComponentStack fills in a missing `--stack` flag interactively when
// possible, writing the selection back onto cmd's own "stack" flag so the caller's
// subsequent cmd.Flags().GetString("stack") read (via parseDescribeComponentFlags)
// observes it.
//
// `describe component` used to enforce --stack via
// cmd.MarkPersistentFlagRequired("stack"), which is Cobra's own required-flag
// validation and runs BEFORE RunE -- so it always produced Cobra's generic
// "required flag(s) \"stack\" not set" error and never gave this interactive
// prompt a chance to run, even in a real terminal. Registering the flag as
// not-required and validating it here (after attempting the prompt) restores the
// documented `$ atmos describe component vpc` -> `? Choose a stack` behavior.
//
// Args is the command's positional args (already validated to be exactly the
// component name by cobra.ExactArgs(1)), passed through so StackFlagCompletion can
// filter the stack list down to stacks that actually define that component.
func resolveDescribeComponentStack(cmd *cobra.Command, args []string) error {
	stackFlag := cmd.Flags().Lookup("stack")
	if stackFlag == nil || stackFlag.Value.String() != "" || stackFlag.Changed {
		// Either there's no stack flag, a value is already present, or the user
		// explicitly set it (even to empty) -- nothing to prompt for.
		return nil
	}

	selected, err := flags.PromptForMissingRequired("stack", "Choose a stack", describeComponentStackCompletion, cmd, args)
	if err != nil {
		return fmt.Errorf("prompt for --stack: %w", err)
	}
	if selected == "" {
		// Not interactive, or no matching stacks -- let the caller's own
		// ErrMissingStack check report the missing flag.
		return nil
	}
	return stackFlag.Value.Set(selected)
}

// resolveComponentFromPathIfNeeded resolves a filesystem path to a component name when needed.
func resolveComponentFromPathIfNeeded(g *getRunnableDescribeComponentCmdProps, atmosConfig *schema.AtmosConfiguration, component, stack string, needsPathResolution bool) (string, error) {
	if !needsPathResolution {
		return component, nil
	}
	return g.resolveComponentFromPath(atmosConfig, component, stack)
}

// handleConfigError wraps config loading errors with path-resolution context when applicable.
func handleConfigError(err error, needsPathResolution bool, component, stack string) error {
	if !needsPathResolution {
		return errors.Join(errUtils.ErrFailedToInitConfig, err)
	}
	return errUtils.Build(errUtils.ErrPathResolutionFailed).
		WithHintf("Failed to initialize config for path: `%s`\n\nPath resolution requires valid Atmos configuration", component).
		WithHint("Verify `atmos.yaml` exists in your repository root or `.atmos/` directory\nRun `atmos describe config` to validate your configuration").
		WithContext("component_arg", component).
		WithContext("stack", stack).
		WithCause(err).
		WithExitCode(2).
		Err()
}

func init() {
	describeComponentCmd.DisableFlagParsing = false
	AddStackCompletion(describeComponentCmd)
	describeComponentCmd.PersistentFlags().StringP("format", "f", "yaml", "The output format")
	describeComponentCmd.PersistentFlags().String("file", "", "Write the result to the file")
	describeComponentCmd.PersistentFlags().Bool("process-templates", true, "Enable/disable Go template processing in Atmos stack manifests when executing the command")
	describeComponentCmd.PersistentFlags().Bool("process-functions", true, "Enable/disable YAML functions processing in Atmos stack manifests when executing the command")
	describeComponentCmd.PersistentFlags().String(useMocksFlagName, "", "Resolve Terraform state/output YAML functions from component mocks. Set a mode with =fallback (real state first, mocks only when missing) or =always (mocks only); a bare flag uses components.terraform.mocks.mode. Supported only by plan and describe commands")
	describeComponentCmd.PersistentFlags().Lookup(useMocksFlagName).NoOptDefVal = cfg.UseMocksTrue
	describeComponentCmd.PersistentFlags().StringSlice("skip", nil, "Skip executing a YAML function in the Atmos stack manifests when executing the command")
	describeComponentCmd.PersistentFlags().Bool("provenance", false, "Show where configuration values originated (enabled by default; disable with --provenance=false or describe.provenance in atmos.yaml)")
	describeComponentErrorModeParser = newDescribeErrorModeParser()
	describeComponentErrorModeParser.RegisterPersistentFlags(describeComponentCmd)
	if err := describeComponentErrorModeParser.BindToViper(viper.GetViper()); err != nil {
		errUtils.CheckErrorPrintAndExit(err, "", "")
	}

	// --stack is intentionally NOT marked required here (contrast with
	// MarkPersistentFlagRequired used elsewhere): that Cobra-native mechanism
	// validates before RunE ever runs, which would bypass
	// resolveDescribeComponentStack's interactive prompt entirely. Missing --stack
	// is instead validated in getRunnableDescribeComponentCmd after the prompt has
	// had a chance to fill it in.
	describeCmd.AddCommand(describeComponentCmd)
	internal.RegisterCommandMetadata(
		describeComponentCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/describe/component"),
	)
}
