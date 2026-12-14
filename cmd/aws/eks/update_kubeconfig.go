package eks

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
)

// updateKubeconfigParser handles flag parsing with Viper precedence.
var updateKubeconfigParser *flags.StandardParser

// updateKubeconfigCmd executes 'aws eks update-kubeconfig' command.
var updateKubeconfigCmd = &cobra.Command{
	Use:   "update-kubeconfig",
	Short: "Update `kubeconfig` for an EKS cluster using AWS CLI",
	Long: `This command executes ` + "`" + `aws eks update-kubeconfig` + "`" + ` to download ` + "`" + `kubeconfig` + "`" + ` from an EKS cluster and saves it to a file. The command executes ` + "`" + `aws eks update-kubeconfig` + "`" + ` in three different ways:

1. If all the required parameters (cluster name and AWS profile/role) are provided on the command-line,
then ` + "`" + `atmos` + "`" + ` executes the command without requiring the ` + "`" + `atmos.yaml` + "`" + ` CLI config and context.

2. If 'component' and 'stack' are provided on the command-line,
   then ` + "`" + `atmos` + "`" + ` executes the command using the ` + "`" + `atmos.yaml` + "`" + ` CLI config and stack's context by searching for the following settings:
  - 'components.helmfile.cluster_name_template' in the 'atmos.yaml' CLI config (and calculates the '--name' parameter using the Go template; the deprecated 'components.helmfile.cluster_name_pattern' token syntax also works)
  - 'components.helmfile.helm_aws_profile_pattern' in the 'atmos.yaml' CLI config (and calculates the ` + "`" + `--profile` + "`" + ` parameter using the pattern)
  - 'components.helmfile.kubeconfig_path' in the 'atmos.yaml' CLI config
  - the variables for the component in the provided stack
  - 'region' from the variables for the component in the stack

3. Combination of the above. Provide a component and a stack, and override other parameters on the command line.

See https://docs.aws.amazon.com/cli/latest/reference/eks/update-kubeconfig.html for more information.`,

	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
	RunE: func(cmd *cobra.Command, args []string) error {
		defer perf.Track(nil, "eks.updateKubeconfig.RunE")()

		// Bind flags to Viper for precedence handling.
		v := viper.GetViper()
		if err := updateKubeconfigParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		flags := cmd.Flags()
		// --dry-run must not write the kubeconfig or run side effects such as
		// ECR logins on the Go SDK paths; the legacy path passes it to the AWS CLI.
		dryRun, _ := flags.GetBool("dry-run")

		// Read --kubeconfig from Viper so its KUBECONFIG/ATMOS_KUBECONFIG env bindings take
		// effect on both Go SDK paths. The AWS CLI path reads the flag itself (see below).
		kubeconfig := v.GetString("eks.kubeconfig")
		alias, _ := flags.GetString("alias")

		// If --integration is specified, use Go SDK path via auth manager.
		// Forward --kubeconfig/--alias as per-invocation overrides so the integration path
		// honors them the same way the direct path does.
		integration, _ := flags.GetString("integration")
		if integration != "" {
			if dryRun {
				return executeEKSUpdateKubeconfigViaIntegrationDryRun(integration, kubeconfig, alias)
			}
			return executeEKSUpdateKubeconfigViaIntegration(integration, kubeconfig, alias)
		}

		// If --name is provided without component/stack and without profile/role-arn,
		// use Go SDK direct path (requires identity).
		name, _ := flags.GetString("name")
		stack, _ := flags.GetString("stack")
		profile, _ := flags.GetString("profile")
		roleArn, _ := flags.GetString("role-arn")
		identity, _ := flags.GetString("identity")
		if name != "" && stack == "" && profile == "" && roleArn == "" && identity != "" {
			region, _ := flags.GetString("region")
			return runEKSUpdateKubeconfigDirect(&eksDirectRequest{
				clusterName: name, region: region, kubeconfigPath: kubeconfig, alias: alias, identityName: identity, dryRun: dryRun,
			})
		}

		// Legacy path: delegate to internal/exec for AWS CLI-based update. Only an explicit
		// --kubeconfig is passed to the AWS CLI here: without it, the CLI writes to the first
		// KUBECONFIG entry itself, and component mode uses components.helmfile.kubeconfig_path.
		return e.ExecuteAwsEksUpdateKubeconfigCommand(cmd, args)
	},
}

// https://docs.aws.amazon.com/cli/latest/reference/eks/update-kubeconfig.html.
func init() {
	// Create parser with update-kubeconfig-specific flags using functional options.
	// WithViperPrefix("eks") namespaces all Viper keys under "eks.*" to prevent
	// collision with global flags (e.g., "profile" → "eks.profile" in Viper).
	// Without this, the "profile" flag's AWS_PROFILE env binding overwrites the
	// global "profile" → ATMOS_PROFILE binding, causing all commands to treat
	// AWS_PROFILE as an Atmos configuration profile name (issue #2076).
	updateKubeconfigParser = flags.NewStandardParser(
		flags.WithViperPrefix("eks"),
		flags.WithStringFlag("stack", "s", "", "Specify the stack name"),
		flags.WithStringFlag("profile", "", "", "Specify the AWS CLI profile to use for authentication"),
		flags.WithStringFlag("name", "", "", "Specify the name of the EKS cluster to update the kubeconfig for"),
		flags.WithStringFlag("region", "", "", "Specify the AWS region where the EKS cluster is located"),
		flags.WithStringFlag("kubeconfig", "", "", "Specify the path to the kubeconfig file to be updated or created for accessing the EKS cluster."),
		flags.WithStringFlag("role-arn", "", "", "Specify the ARN of the IAM role to assume for authenticating with the EKS cluster."),
		flags.WithBoolFlag("dry-run", "", false, "Perform a dry run to simulate updating the kubeconfig without making any changes."),
		flags.WithBoolFlag("verbose", "", false, "Enable verbose logging to provide detailed output during the kubeconfig update process."),
		flags.WithStringFlag("alias", "", "", "Specify an alias to use for the cluster context name in the kubeconfig file."),
		flags.WithStringFlag("integration", "", "", "Named integration from auth.integrations (uses Go SDK instead of AWS CLI)"),
		flags.WithStringFlag("identity", "i", "", "Atmos identity to authenticate with (uses Go SDK instead of AWS CLI)"),
		// Environment variable bindings.
		flags.WithEnvVars("stack", "ATMOS_STACK"),
		flags.WithEnvVars("profile", "ATMOS_AWS_PROFILE", "AWS_PROFILE"),
		flags.WithEnvVars("region", "ATMOS_AWS_REGION", "AWS_REGION"),
		flags.WithEnvVars("kubeconfig", "ATMOS_KUBECONFIG", "KUBECONFIG"),
	)

	// Register flags with Cobra command.
	updateKubeconfigParser.RegisterFlags(updateKubeconfigCmd)

	// Bind to Viper for environment variable support.
	if err := updateKubeconfigParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	EksCmd.AddCommand(updateKubeconfigCmd)
	internal.RegisterCommandMetadata(
		updateKubeconfigCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/eks/update-kubeconfig"),
	)
}
