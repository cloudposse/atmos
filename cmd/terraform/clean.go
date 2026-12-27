package terraform

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	e "github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	tfclean "github.com/cloudposse/atmos/pkg/terraform/clean"
)

// cleanParser handles flag parsing for clean command.
var cleanParser *flags.StandardParser

// cleanCmd represents the terraform clean command (custom Atmos command).
var cleanCmd = &cobra.Command{
	Use:   "clean <component>",
	Short: "Clean up Terraform state and artifacts",
	Long: `Remove temporary files, state locks, and other artifacts created during Terraform operations.

This helps reset the environment and ensures no leftover data interferes with subsequent runs.

Common use cases:
- Releasing locks on Terraform state files.
- Cleaning up temporary workspaces or plans.
- Preparing the environment for a fresh deployment.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// Get component from args (optional - if empty, cleans all components).
		var component string
		if len(args) > 0 {
			component = args[0]
		}

		// Use Viper to respect precedence (flag > env > config > default).
		v := viper.GetViper()

		// Bind terraform flags (--stack, etc.) to Viper.
		if err := terraformParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Bind clean-specific flags to Viper.
		if err := cleanParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Get flag values from Viper.
		stack := v.GetString("stack")
		force := v.GetBool("force")
		everything := v.GetBool("everything")
		skipLockFile := v.GetBool("skip-lock-file")
		dryRun := v.GetBool("dry-run")
		cache := v.GetBool("cache")

		// Prompt for component/stack if neither is provided.
		if component == "" && stack == "" {
			prompted, err := promptForComponent(cmd, stack) // stack is empty here.
			if err == nil && prompted != "" {
				component = prompted
			}
			prompted, err = promptForStack(cmd, component)
			if err == nil && prompted != "" {
				stack = prompted
			}
		}

		// Initialize Atmos configuration.
		atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
		if err != nil {
			return err
		}

		opts := &tfclean.Options{
			Component:    component,
			Stack:        stack,
			Force:        force,
			Everything:   everything,
			SkipLockFile: skipLockFile,
			DryRun:       dryRun,
			Cache:        cache,
		}

		// Create adapter with exec functions and execute clean.
		adapter := tfclean.NewExecAdapter(
			e.ProcessStacksForClean,
			e.ExecuteDescribeStacksForClean,
			e.GetGenerateFilenamesForComponent,
			e.CollectComponentsDirectoryObjectsForClean,
			e.ConstructTerraformComponentVarfileNameForClean,
			e.ConstructTerraformComponentPlanfileNameForClean,
			e.GetAllStacksComponentsPathsForClean,
		)
		service := tfclean.NewService(adapter)
		return service.Execute(opts, &atmosConfig)
	},
}

func init() {
	// Create parser with clean-specific flags using functional options.
	cleanParser = flags.NewStandardParser(
		// --everything is kept so existing scripts keep working, but it changes nothing: clean already
		// deletes local state by default, after confirmation. With a component and stack that is the
		// stack's workspace state under terraform.tfstate.d; with no component, the whole directory.
		flags.WithBoolFlag("everything", "", false, "Deprecated: has no effect. Local Terraform state is already deleted by default (the stack's workspace state, or all of `terraform.tfstate.d` when no component is given)"),
		flags.WithBoolFlag("force", "f", false, "Forcefully delete Terraform state files and directories without interaction"),
		flags.WithBoolFlag("skip-lock-file", "", false, "Skip deleting the `.terraform.lock.hcl` file"),
		flags.WithBoolFlag("cache", "", false, "Clean Terraform plugin cache directory"),
		flags.WithEnvVars("everything", "ATMOS_TERRAFORM_CLEAN_EVERYTHING"),
		flags.WithEnvVars("force", "ATMOS_TERRAFORM_CLEAN_FORCE"),
		flags.WithEnvVars("skip-lock-file", "ATMOS_TERRAFORM_CLEAN_SKIP_LOCK_FILE"),
		flags.WithEnvVars("cache", "ATMOS_TERRAFORM_CLEAN_CACHE"),
	)

	// Register flags with the command as persistent flags.
	cleanParser.RegisterPersistentFlags(cleanCmd)

	// Bind flags to Viper for environment variable support.
	if err := cleanParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	// Register completions for cleanCmd.
	RegisterTerraformCompletions(cleanCmd)

	// Attach to parent terraform command.
	terraformCmd.AddCommand(cleanCmd)
	internal.RegisterCommandMetadata(
		cleanCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/terraform/clean"),
	)
}
