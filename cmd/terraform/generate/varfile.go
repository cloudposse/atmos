package generate

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/cmd/terraform/shared"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	comp "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
)

// varfileParser handles flag parsing for varfile command.
var varfileParser *flags.StandardParser

// varfileCmd generates varfile for a terraform component.
var varfileCmd = &cobra.Command{
	Use:                "varfile [component]",
	Short:              "Generate a varfile for a Terraform component",
	Long:               "This command generates a `varfile` for a specified Atmos Terraform component.",
	Args:               cobra.MaximumNArgs(1),
	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
	RunE: func(cmd *cobra.Command, args []string) error {
		var component string
		if len(args) > 0 {
			component = args[0]
		}

		// Use Viper to respect precedence (flag > env > config > default).
		v := viper.GetViper()

		// Bind varfile-specific flags to Viper.
		if err := varfileParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Get stack early so we can use it to filter component selection.
		stack := v.GetString("stack")

		// Prompt for component if missing.
		// If stack is already provided (via --stack flag), filter components to that stack.
		if component == "" {
			prompted, err := shared.PromptForComponent(cmd, stack)
			if err = shared.HandlePromptError(err, "component"); err != nil {
				return err
			}
			component = prompted
		}

		// Validate component after prompting.
		if component == "" {
			return errUtils.ErrMissingComponent
		}

		// Get remaining flag values from Viper.
		file := v.GetString("file")
		processTemplates := v.GetBool("process-templates")
		processFunctions := v.GetBool("process-functions")
		skip := v.GetStringSlice("skip")
		withSecrets := v.GetBool("with-secrets")

		// Prompt for stack if missing.
		if stack == "" {
			// A path argument such as "." is not a component key, so it must not filter the stack choices.
			promptComponent := component
			if comp.IsExplicitComponentPath(component) {
				promptComponent = ""
			}
			prompted, err := shared.PromptForStack(cmd, promptComponent)
			if err = shared.HandlePromptError(err, "stack"); err != nil {
				return err
			}
			stack = prompted
		}

		// Validate stack after prompting.
		if stack == "" {
			return errUtils.ErrMissingStack
		}

		// Get global flags from Viper (includes base-path, config, config-path, profile).
		globalFlags := flags.ParseGlobalFlags(cmd, v)

		// Build ConfigAndStacksInfo from global flags to honor config selection flags.
		configAndStacksInfo := schema.ConfigAndStacksInfo{
			AtmosBasePath:           globalFlags.BasePath,
			AtmosConfigFilesFromArg: globalFlags.Config,
			AtmosConfigDirsFromArg:  globalFlags.ConfigPath,
			ProfilesFromArg:         globalFlags.Profile,
		}

		// Resolve a path argument (such as ".") to the Atmos component in the stack.
		component, err := resolveVarfileComponent(component, stack, &configAndStacksInfo)
		if err != nil {
			return err
		}

		// Initialize Atmos configuration.
		atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
		if err != nil {
			return err
		}

		opts := &e.VarfileOptions{
			Component:   component,
			Stack:       stack,
			File:        file,
			WithSecrets: withSecrets,
			// --dry-run is inherited from the terraform command.
			DryRun: v.GetBool("dry-run"),
			ProcessingOptions: e.ProcessingOptions{
				ProcessTemplates: processTemplates,
				ProcessFunctions: processFunctions,
				Skip:             skip,
			},
		}
		return e.ExecuteGenerateVarfile(opts, &atmosConfig)
	},
}

// resolveVarfileComponent resolves a path-style component argument (such as "." or
// "components/terraform/vpc") to the Atmos component in the stack, the same way terraform plan and
// apply do. A plain component name is returned unchanged.
func resolveVarfileComponent(component, stack string, info *schema.ConfigAndStacksInfo) (string, error) {
	if !comp.IsExplicitComponentPath(component) {
		return component, nil
	}
	// Work on a copy so the caller's info is not changed.
	configInfo := *info
	configInfo.ComponentFromArg = component
	configInfo.Stack = stack
	if err := shared.ResolveComponentPath(&configInfo, cfg.TerraformComponentType); err != nil {
		return "", err
	}
	return configInfo.ComponentFromArg, nil
}

func init() {
	// Create parser with varfile-specific flags using functional options.
	varfileParser = flags.NewStandardParser(
		flags.WithStringFlag("stack", "s", "", "Atmos stack (required)"),
		flags.WithStringFlag("file", "f", "", "Path to the varfile to generate"),
		flags.WithBoolFlag("process-templates", "", true, "Enable Go template processing in Atmos stack manifests"),
		flags.WithBoolFlag("process-functions", "", true, "Enable YAML functions processing in Atmos stack manifests"),
		flags.WithStringSliceFlag("skip", "", []string{}, "Skip processing specific Atmos YAML functions"),
		flags.WithBoolFlag("with-secrets", "", false, "Write resolved secret values into the varfile (off by default so plaintext secrets never hit disk)"),
		flags.WithEnvVars("stack", "ATMOS_STACK"),
		flags.WithEnvVars("file", "ATMOS_FILE"),
		flags.WithEnvVars("process-templates", "ATMOS_PROCESS_TEMPLATES"),
		flags.WithEnvVars("process-functions", "ATMOS_PROCESS_FUNCTIONS"),
		flags.WithEnvVars("skip", "ATMOS_SKIP"),
		flags.WithEnvVars("with-secrets", "ATMOS_WITH_SECRETS"),
	)

	// Register flags with the command.
	varfileParser.RegisterFlags(varfileCmd)

	// Bind flags to Viper for environment variable support.
	if err := varfileParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Register shell completion for component.
	varfileCmd.ValidArgsFunction = shared.ComponentsArgCompletion

	GenerateCmd.AddCommand(varfileCmd)
	internal.RegisterCommandMetadata(
		varfileCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/terraform/generate/varfile"),
	)
}
