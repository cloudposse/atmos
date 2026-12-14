package toolchain

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	maxConcurrencyFlagName = "max-concurrency"
	maxConcurrencyEnvVar   = "ATMOS_TOOLCHAIN_MAX_CONCURRENCY"
)

var installParser *flags.StandardParser

var installCmd = &cobra.Command{
	Use:   "install [tool...]",
	Short: "Install toolchain binaries and system packages",
	Long: `Install tools declared in the project versions file or named on the command line.
Use owner/repo@version for a registry binary or system:jq@1.7.1 for a system package. Pass --dry-run to preview the plan.`,
	Args: cobra.ArbitraryArgs,
	Example: `  atmos toolchain install hashicorp/terraform@1.5.0
  atmos toolchain install opentofu@1.6.0 tflint@0.50.0 kubectl@1.29.0`,
	RunE:          runInstall,
	SilenceUsage:  true, // Don't show usage on error.
	SilenceErrors: true, // Don't show errors twice.
}

func newInstallParser() *flags.StandardParser {
	return flags.NewStandardParser(
		flags.WithBoolFlag("viewport", "", false, "Show recent package manager output on a terminal"),
		flags.WithBoolFlag("dry-run", "", false, "Preview installation without changing packages"),
		flags.WithBoolFlag("reinstall", "", false, "Reinstall Atmos-managed binaries. Matching host packages are skipped."),
		flags.WithBoolFlag("default", "", false, "Set as default version in .tool-versions"),
		flags.WithIntFlag(maxConcurrencyFlagName, "", 0, "Maximum number of tools to install concurrently (default 4)"),
		flags.WithEnvVars("reinstall", "ATMOS_TOOLCHAIN_REINSTALL"),
		flags.WithEnvVars("default", "ATMOS_TOOLCHAIN_DEFAULT"),
		flags.WithEnvVars(maxConcurrencyFlagName, maxConcurrencyEnvVar),
	)
}

func init() {
	installParser = newInstallParser()
	installParser.RegisterFlags(installCmd)

	// Bind flags to Viper.
	if err := installParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}
	internal.RegisterCommandMetadata(
		installCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/toolchain/install"),
	)
}

func runInstall(cmd *cobra.Command, args []string) error {
	options, err := installOptions(cmd, args, installParser)
	if err != nil {
		return err
	}
	if handled, err := packageInstall(cmd, args, false, options); handled || err != nil {
		return err
	}
	if len(args) == 0 {
		return toolchain.RunInstallFromToolVersions(options.Reinstall, true, options.MaxConcurrency)
	}

	// Single tool: use single-tool flow.
	if len(args) == 1 {
		return toolchain.RunInstall(args[0], options.AsDefault, options.Reinstall, true, true)
	}

	// Multiple tools: use batch install.
	return toolchain.RunInstallBatchWithOptions(args, toolchain.BatchInstallOptions{
		Reinstall:      options.Reinstall,
		MaxConcurrency: options.MaxConcurrency,
	})
}

func installOptions(cmd *cobra.Command, args []string, parser *flags.StandardParser) (toolchain.PackageOptions, error) {
	v := viper.GetViper()
	if err := parser.BindFlagsToViper(cmd, v); err != nil {
		return toolchain.PackageOptions{}, err
	}
	maxConcurrency, err := resolveInstallMaxConcurrency(cmd)
	if err != nil {
		return toolchain.PackageOptions{}, err
	}
	asDefault := v.GetBool("default")
	if asDefault && len(args) != 1 {
		ui.Warning("--default flag is ignored when installing multiple tools")
		asDefault = false
	}
	return toolchain.PackageOptions{MaxConcurrency: maxConcurrency, Reinstall: v.GetBool("reinstall"), AsDefault: asDefault}, nil
}

func resolveInstallMaxConcurrency(cmd *cobra.Command) (int, error) {
	_, envSet := os.LookupEnv(maxConcurrencyEnvVar)
	return resolveInstallMaxConcurrencyFromSources(cmd, viper.GetViper(), toolchain.GetAtmosConfig(), envSet)
}

// resolveInstallMaxConcurrencyFromSources resolves the configured worker count.
// The CLI flag wins over the environment variable, which wins over atmos.yaml.
func resolveInstallMaxConcurrencyFromSources(cmd *cobra.Command, v *viper.Viper, config *schema.AtmosConfiguration, envSet bool) (int, error) {
	maxConcurrency := toolchain.DefaultInstallMaxConcurrency
	if config != nil && v.IsSet("toolchain.max_concurrency") {
		maxConcurrency = config.Toolchain.MaxConcurrency
	}
	if envSet {
		maxConcurrency = v.GetInt(maxConcurrencyFlagName)
	}
	if cmd != nil && cmd.Flags().Changed(maxConcurrencyFlagName) {
		maxConcurrency, _ = cmd.Flags().GetInt(maxConcurrencyFlagName)
	}
	if maxConcurrency < 1 {
		return 0, fmt.Errorf("%w: --max-concurrency, %s, and toolchain.max_concurrency must be at least 1", errUtils.ErrInvalidFlagValue, maxConcurrencyEnvVar)
	}
	return maxConcurrency, nil
}

// InstallCommandProvider implements the CommandProvider interface.
type InstallCommandProvider struct{}

func (i *InstallCommandProvider) GetCommand() *cobra.Command {
	return installCmd
}

func (i *InstallCommandProvider) GetName() string {
	return "install"
}

func (i *InstallCommandProvider) GetGroup() string {
	return "Toolchain Commands"
}

func (i *InstallCommandProvider) GetFlagsBuilder() flags.Builder {
	return installParser
}

func (i *InstallCommandProvider) GetPositionalArgsBuilder() *flags.PositionalArgsBuilder {
	return nil
}

func (i *InstallCommandProvider) GetCompatibilityFlags() map[string]compat.CompatibilityFlag {
	return nil
}
