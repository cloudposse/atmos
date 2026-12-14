package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
)

type describeDependentExecCreator func(atmosConfig *schema.AtmosConfiguration) exec.DescribeDependentsExec

// describeDependentsErrorModeParser is the minimal StandardParser wired to the
// --error-mode flag; see cmd/describe_error_mode_flag.go for why this command
// doesn't migrate to flags.NewStandardParser wholesale.
var describeDependentsErrorModeParser *flags.StandardParser

// describeDependentsCmd produces a list of Atmos components in Atmos stacks that depend on the provided Atmos component
var describeDependentsCmd = &cobra.Command{
	Use:     "dependents",
	Aliases: []string{"dependants"},
	Short:   "List Atmos components that depend on a given component",
	Long:    "This command generates a list of Atmos components within stacks that depend on the specified Atmos component. Optional dependencies declared with required: false are included when available and ignored when their targets are missing or disabled. See https://atmos.tools/stacks/dependencies/components.",
	Example: "atmos describe dependents vpc\n" +
		"atmos describe dependents vpc --stack plat-ue2-dev\n" +
		"atmos describe dependents nginx --stack plat-ue2-dev --type helmfile",
	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
	Args:               cobra.ExactArgs(1),
	ValidArgsFunction:  ComponentsArgCompletion,
	RunE: getRunnableDescribeDependentsCmd(
		checkAtmosConfig,
		exec.ProcessCommandLineArgs,
		cfg.InitCliConfig,
		exec.NewDescribeDependentsExec,
	),
}

func getRunnableDescribeDependentsCmd(
	checkAtmosConfig func(opts ...AtmosValidateOption),
	processCommandLineArgs func(componentType string, cmd *cobra.Command, args []string, additionalArgsAndFlags []string) (schema.ConfigAndStacksInfo, error),
	initCliConfig func(info schema.ConfigAndStacksInfo, validate bool) (schema.AtmosConfiguration, error),
	newDescribeDependentsExec describeDependentExecCreator,
) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		// Check Atmos configuration
		checkAtmosConfig()

		info, err := processCommandLineArgs("terraform", cmd, args, nil)
		if err != nil {
			return err
		}

		atmosConfig, err := initCliConfig(info, true)
		if err != nil {
			return err
		}

		// Resolve ATMOS_DESCRIBE_ERROR_MODE (via Viper) onto the --error-mode Cobra flag
		// before it's read below, so the legacy cmd.Flags()-based parsing picks it up.
		if err := resolveDescribeErrorModeFlag(cmd, viper.GetViper(), describeDependentsErrorModeParser); err != nil {
			return err
		}

		describe := &exec.DescribeDependentsExecProps{}
		err = setFlagsForDescribeDependentsCmd(cmd.Flags(), describe)
		if err != nil {
			return err
		}

		// Resolve --error-mode: explicit flag/env value wins, else atmos.yaml's
		// describe.error_mode, else "warn".
		describe.ErrorMode = exec.ResolveErrorMode(describe.ErrorMode, atmosConfig.Describe.ErrorMode)
		if err := validateDescribeDependentsErrorMode(describe); err != nil {
			return err
		}

		// Only create auth manager when YAML functions are enabled or identity is explicitly requested.
		// When functions are disabled (--process-functions=false), there are no YAML functions
		// (like !terraform.state) that need auth credentials, so identity resolution is unnecessary.
		identityName := GetIdentityFromFlags(cmd, os.Args)
		identityExplicit := cmd.Flags().Changed(cfg.IdentityFlagName)

		// Record an explicit "auth disabled" signal so the inner stack resolution skips
		// per-component auth. Mirrors the wiring in `cmd/describe_affected.go`.
		describe.AuthDisabled = identityName == cfg.IdentityFlagDisabledValue

		if !authdeferred.ConfigureAuth(&atmosConfig, identityName) && (describe.ProcessYamlFunctions || identityExplicit || identityName != "") {
			// Category B: describe dependents has no single target (component, stack) pair.
			// Use the SCAN wrapper to discover stack-level defaults.
			authManager, authErr := CreateAuthManagerFromIdentityWithStackScan(identityName, &atmosConfig.Auth, &atmosConfig)
			if authErr != nil {
				return authErr
			}
			describe.AuthManager = authManager
		}
		if describe.AuthManager == nil {
			describe.AuthManager, _ = atmosConfig.AuthManager.(auth.AuthManager)
		}
		atmosConfig.AuthManager = describe.AuthManager

		// Global --pager flag is now handled in cfg.InitCliConfig

		describe.Component = args[0]
		err = newDescribeDependentsExec(&atmosConfig).Execute(describe)
		return err
	}
}

func setFlagsForDescribeDependentsCmd(flags *pflag.FlagSet, describe *exec.DescribeDependentsExecProps) error {
	err := setStringFlagIfChanged(flags, "format", &describe.Format)
	if err != nil {
		return err
	}

	err = setStringFlagIfChanged(flags, "file", &describe.File)
	if err != nil {
		return err
	}

	err = setStringFlagIfChanged(flags, "stack", &describe.Stack)
	if err != nil {
		return err
	}

	err = setStringFlagIfChanged(flags, "query", &describe.Query)
	if err != nil {
		return err
	}

	err = setStringFlagIfChanged(flags, "type", &describe.ComponentType)
	if err != nil {
		return err
	}

	// `true` by default
	describe.ProcessTemplates = true
	err = setBoolFlagIfChanged(flags, "process-templates", &describe.ProcessTemplates)
	if err != nil {
		return err
	}

	// `true` by default
	describe.ProcessYamlFunctions = true
	err = setBoolFlagIfChanged(flags, "process-functions", &describe.ProcessYamlFunctions)
	if err != nil {
		return err
	}

	err = setSliceOfStringsFlagIfChanged(flags, "skip", &describe.Skip)
	if err != nil {
		return err
	}

	if describe.Format == "" {
		describe.Format = "json"
	}

	if describe.Format != "json" && describe.Format != "yaml" {
		return ErrInvalidFormat
	}

	err = setStringFlagIfChanged(flags, "error-mode", &describe.ErrorMode)
	if err != nil {
		return err
	}

	return nil
}

// validateDescribeDependentsErrorMode validates ErrorMode after it has been resolved
// against atmos.yaml's describe.error_mode (see exec.ResolveErrorMode).
func validateDescribeDependentsErrorMode(describe *exec.DescribeDependentsExecProps) error {
	if describe.ErrorMode != "strict" && describe.ErrorMode != "warn" && describe.ErrorMode != "silent" {
		return exec.ErrInvalidErrorMode
	}
	return nil
}

func init() {
	describeDependentsCmd.DisableFlagParsing = false

	AddStackCompletion(describeDependentsCmd)
	describeDependentsCmd.PersistentFlags().StringP("format", "f", "json", "The output format (`json` is default)")
	describeDependentsCmd.PersistentFlags().String("file", "", "Write the result to the file")
	describeDependentsCmd.PersistentFlags().StringP("query", "q", "", "Filter the output using a YQ expression")
	describeDependentsCmd.PersistentFlags().String("type", "", "Component type (e.g. terraform, helmfile); required when the component name is defined under more than one type in the stack")
	describeDependentsCmd.PersistentFlags().Bool("process-templates", true, "Enable/disable Go template processing in Atmos stack manifests when executing the command")
	describeDependentsCmd.PersistentFlags().Bool("process-functions", true, "Enable/disable YAML functions processing in Atmos stack manifests when executing the command")
	describeDependentsCmd.PersistentFlags().StringSlice("skip", nil, "Skip executing a YAML function when processing Atmos stack manifests")

	describeDependentsErrorModeParser = newDescribeErrorModeParser()
	describeDependentsErrorModeParser.RegisterPersistentFlags(describeDependentsCmd)
	if bindErr := describeDependentsErrorModeParser.BindToViper(viper.GetViper()); bindErr != nil {
		errUtils.CheckErrorPrintAndExit(bindErr, "", "")
	}

	err := describeDependentsCmd.MarkPersistentFlagRequired("stack")
	errUtils.CheckErrorPrintAndExit(err, "", "")

	describeCmd.AddCommand(describeDependentsCmd)
	internal.RegisterCommandMetadata(
		describeDependentsCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/describe/dependents"),
	)
}
