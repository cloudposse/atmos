package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/validation"
)

// ValidateStacksCmd validates stacks
var ValidateStacksCmd = &cobra.Command{
	Use:                "stacks",
	Short:              "Validate stack manifest configurations",
	Long:               "This command validates the configuration of stack manifests in Atmos to ensure proper setup and compliance.",
	Example:            "validate stacks",
	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
	Args:               cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runValidateStacks(cmd, args)
	},
}

// runValidateStacks executes stack validation without terminating the process.
// It can therefore be composed by aggregate validators.
func runValidateStacks(cmd *cobra.Command, args []string) error {
	affectedFiles, affected, err := validationAffectedFiles(cmd)
	if err != nil {
		return err
	}
	excludes, err := validationExcludePatterns(cmd)
	if err != nil {
		return err
	}
	return runValidateStacksForFiles(cmd, args, affectedFiles, affected, excludes)
}

func runValidateStacksForFiles(cmd *cobra.Command, args []string, affectedFiles []string, affected bool, excludes []string) error {
	// A missing stacks directory is a valid no-op for this validator. The
	// executor below handles it explicitly, so do not reject the project while
	// loading the CLI configuration.
	if err := checkAtmosConfigE(WithStackValidation(false)); err != nil {
		return err
	}
	if affected && !affectedStacksApplicable(affectedFiles) {
		return validationNoAffectedFiles(cmd, "stack manifest")
	}
	format, err := validationFormat(cmd)
	if err != nil {
		return err
	}
	if format == validateFormatRich {
		return writeValidateStacksRichReport(cmd, excludes)
	}

	if len(excludes) > 0 {
		return exec.ValidateStacks(withValidationExcludedStackPaths(&atmosConfig, excludes))
	}
	return exec.ExecuteValidateStacksCmd(cmd, args)
}

// writeValidateStacksRichReport runs stack validation and renders a rich,
// source-context report when it fails.
func writeValidateStacksRichReport(cmd *cobra.Command, excludes []string) error {
	stackConfig := withValidationExcludedStackPaths(&atmosConfig, excludes)
	err := exec.ValidateStacksWithOptions(stackConfig, validateStacksOptions(excludes)...)
	if err == nil {
		message := "✓ All stacks validated successfully"
		if len(stackConfig.StackConfigFilesAbsolutePaths) == 0 {
			message = "✓ No stack manifests found to validate"
		}
		_, writeErr := fmt.Fprintln(cmd.OutOrStdout(), message)
		return writeErr
	}
	root := stackConfig.StacksBaseAbsolutePath
	if root == "" {
		var rootErr error
		root, rootErr = os.Getwd()
		if rootErr != nil {
			return rootErr
		}
	}
	output := validation.Rich(validation.FromGCCText("stacks", err.Error()), validation.DefaultRichOptions(root))
	if output != "" {
		if _, writeErr := fmt.Fprintln(cmd.OutOrStdout(), output); writeErr != nil {
			return writeErr
		}
	}
	return errUtils.ExitCodeError{Code: 1, Silent: true}
}

// validateStacksOptions selects the checks of a stack validation. Required dependency targets are checked
// only when every manifest is validated: a target defined in an excluded manifest would look missing.
func validateStacksOptions(excludes []string) []exec.ValidateStacksOption {
	if len(excludes) > 0 {
		return nil
	}
	return []exec.ValidateStacksOption{exec.WithDependencyValidation()}
}

func withValidationExcludedStackPaths(config *schema.AtmosConfiguration, excludes []string) *schema.AtmosConfiguration {
	if config == nil || len(excludes) == 0 {
		return config
	}
	copy := *config
	copy.Stacks.ExcludedPaths = append([]string{}, config.Stacks.ExcludedPaths...)
	stackBase := filepath.ToSlash(filepath.Clean(config.Stacks.BasePath))
	for _, exclude := range excludes {
		exclude = filepath.ToSlash(filepath.Clean(exclude))
		if stackBase != "." && strings.HasPrefix(exclude, stackBase+"/") {
			exclude = strings.TrimPrefix(exclude, stackBase+"/")
		}
		copy.Stacks.ExcludedPaths = append(copy.Stacks.ExcludedPaths, exclude)
	}
	return &copy
}

func init() {
	ValidateStacksCmd.DisableFlagParsing = false

	ValidateStacksCmd.PersistentFlags().String("schemas-atmos-manifest", "", "Specifies the path to a JSON schema file used to validate the structure and content of the Atmos manifest file")
	addValidationFormatFlag(ValidateStacksCmd)
	addAffectedValidationFlags(ValidateStacksCmd)
	addValidationExcludeFlag(ValidateStacksCmd)

	validateCmd.AddCommand(ValidateStacksCmd)
	internal.RegisterCommandMetadata(
		ValidateStacksCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/validate/stacks"),
	)
}
