package compliance

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/aws/identity"
	"github.com/cloudposse/atmos/pkg/aws/security"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

//go:embed markdown/atmos_aws_compliance.md
var complianceLongMarkdown string

// complianceParser handles flag parsing with Viper precedence for the compliance command.
var complianceParser *flags.StandardParser

// ComplianceCmd is the parent command for compliance subcommands.
var ComplianceCmd = &cobra.Command{
	Use:   "compliance",
	Short: "AWS compliance commands",
	Long:  "Commands for generating compliance posture reports against industry frameworks.",
	Args:  cobra.NoArgs,
}

// complianceReportCmd represents the aws compliance report command.
var complianceReportCmd = &cobra.Command{
	Use:   "report",
	Short: "Generate compliance posture reports",
	Long:  complianceLongMarkdown,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Bind parsed flags to Viper for precedence handling.
		v := viper.GetViper()
		if err := complianceParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Get flags from Viper (supports CLI > ENV > config > defaults).
		stack := v.GetString("stack")
		framework := v.GetString("framework")
		formatStr := v.GetString("format")
		fileOutput := v.GetString("file")
		controlsStr := v.GetString("controls")
		identityFlag := v.GetString("identity")

		// Parse comma-separated control IDs into a set for filtering.
		controlFilter := parseControlFilter(controlsStr)

		// Initialize configuration with global flags (--base-path, --config, etc.).
		globalFlags := flags.ParseGlobalFlags(cmd, v)
		configAndStacksInfo := schema.ConfigAndStacksInfo{
			BasePath:                globalFlags.BasePath,
			AtmosConfigFilesFromArg: globalFlags.Config,
			AtmosConfigDirsFromArg:  globalFlags.ConfigPath,
			ProfilesFromArg:         globalFlags.Profile,
		}
		atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
		if err != nil {
			return err
		}

		// Check if AWS security features are enabled.
		if !atmosConfig.AWS.Security.Enabled {
			return errUtils.Build(errUtils.ErrAWSSecurityNotEnabled).
				WithHint("Add `aws.security.enabled: true` to your `atmos.yaml`").
				WithHint("See https://atmos.tools/cli/configuration/aws for configuration reference").
				WithExitCode(2).
				Err()
		}

		// Validate output format.
		outputFormat, err := security.ParseOutputFormat(formatStr)
		if err != nil {
			return err
		}

		// Validate framework if specified.
		if framework != "" {
			if err := validateFramework(framework); err != nil {
				return err
			}
		}

		// Resolve Atmos Auth identity (from --identity flag or config).
		identityName := identityFlag
		if identityName == "" {
			identityName = atmosConfig.AWS.Security.Identity
		}
		authCtx, err := authenticateAndResolveAWS(&atmosConfig, identityName)
		if err != nil {
			return err
		}

		// Validate AWS credentials early before attempting any API calls.
		credCtx, credCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer credCancel()
		if err := identity.ValidateAWSCredentials(credCtx, "", authCtx); err != nil {
			return err
		}

		log.Debug(
			"Running compliance report",
			"stack", stack,
			"framework", framework,
			"format", formatStr,
			"controls", controlsStr,
		)

		// Create context with timeout.
		timeoutSeconds := 120
		if atmosConfig.AI.TimeoutSeconds > 0 {
			timeoutSeconds = atmosConfig.AI.TimeoutSeconds
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
		defer cancel()

		// Determine which frameworks to report on.
		frameworks := atmosConfig.AWS.Security.Frameworks
		if framework != "" {
			frameworks = []string{framework}
		}
		if len(frameworks) == 0 {
			frameworks = []string{"cis-aws"}
		}

		// Fetch compliance status for each framework.
		if outputFormat == security.FormatMarkdown {
			ui.Info("Generating compliance report...")
		}

		// Determine output destination.
		output := os.Stdout
		if fileOutput != "" {
			dir := filepath.Dir(fileOutput)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("failed to create output directory %q: %w", dir, err)
			}
			f, err := os.Create(fileOutput)
			if err != nil {
				return fmt.Errorf("failed to create output file %q: %w", fileOutput, err)
			}
			defer f.Close()
			output = f
		}

		fetcher := security.NewFindingFetcher(&atmosConfig, authCtx)
		renderer := security.NewReportRenderer(outputFormat)

		if err := renderComplianceReports(ctx, fetcher, renderer, frameworks, &complianceRenderOptions{
			stack:         stack,
			format:        outputFormat,
			toFile:        fileOutput != "",
			output:        output,
			controlFilter: controlFilter,
		}); err != nil {
			return err
		}

		if fileOutput != "" {
			ui.Successf("Report saved to %s", fileOutput)
		}

		return nil
	},
}

func init() {
	// Create parser with compliance-specific flags using functional options.
	complianceParser = flags.NewStandardParser(
		flags.WithStringFlag("stack", "s", "", "Target stack"),
		flags.WithStringFlag("framework", "", "", "Compliance framework: cis-aws, pci-dss, soc2, hipaa, nist"),
		flags.WithStringFlag("format", "f", "markdown", "Output format: markdown, json, yaml, csv, sarif, ocsf"),
		flags.WithStringFlag("file", "", "", "Write output to file instead of stdout"),
		flags.WithStringFlag("controls", "", "", "Specific control IDs to check"),
		flags.WithStringFlag("identity", "i", "", "Atmos Auth identity for AWS credentials"),
		flags.WithEnvVars("stack", "ATMOS_STACK"),
		flags.WithEnvVars("identity", "ATMOS_AWS_SECURITY_IDENTITY"),
		flags.WithEnvVars("framework", "ATMOS_AWS_COMPLIANCE_FRAMEWORK"),
		flags.WithEnvVars("format", "ATMOS_AWS_COMPLIANCE_FORMAT"),
	)

	// Register flags on the report subcommand.
	complianceParser.RegisterFlags(complianceReportCmd)

	// Bind flags to Viper for environment variable support.
	if err := complianceParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	ComplianceCmd.AddCommand(complianceReportCmd)
	internal.RegisterCommandMetadata(
		ComplianceCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/compliance"),
	)
	internal.RegisterCommandMetadata(
		complianceReportCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/compliance/report"),
	)
}

// complianceRenderOptions holds the per-run settings for rendering compliance reports.
type complianceRenderOptions struct {
	stack         string
	format        security.OutputFormat
	toFile        bool
	output        io.Writer
	controlFilter map[string]bool
}

// renderComplianceReports fetches and renders the compliance report of each framework.
// A framework without compliance data is reported as a warning on stderr for every
// output format, so machine-readable output on stdout stays clean while the user
// still learns that the framework was skipped.
func renderComplianceReports(
	ctx context.Context,
	fetcher security.FindingFetcher,
	renderer security.ReportRenderer,
	frameworks []string,
	opts *complianceRenderOptions,
) error {
	for _, fw := range frameworks {
		report, err := fetcher.FetchComplianceStatus(ctx, fw, opts.stack)
		if err != nil {
			return fmt.Errorf("%w: %w", errUtils.ErrAWSSecurityFetchFailed, err)
		}

		if report == nil {
			ui.Warningf("No compliance data available for framework: %s", fw)
			continue
		}

		// Filter report to specific control IDs if --controls was provided.
		if len(opts.controlFilter) > 0 {
			report = filterComplianceReport(report, opts.controlFilter)
		}

		// For Markdown to stdout, render with colors via ui.Markdown().
		if opts.format == security.FormatMarkdown && !opts.toFile {
			var buf strings.Builder
			if err := renderer.RenderComplianceReport(&buf, report); err != nil {
				return err
			}
			ui.Markdown(buf.String())
			continue
		}
		if err := renderer.RenderComplianceReport(opts.output, report); err != nil {
			return err
		}
	}
	return nil
}

// parseControlFilter parses a comma-separated list of control IDs into a set.
// Returns nil if the input is empty, meaning no filtering should be applied.
func parseControlFilter(controlsStr string) map[string]bool {
	controlsStr = strings.TrimSpace(controlsStr)
	if controlsStr == "" {
		return nil
	}
	filter := make(map[string]bool)
	for _, id := range strings.Split(controlsStr, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			filter[id] = true
		}
	}
	return filter
}

// filterComplianceReport returns a copy of the report containing only the controls
// whose IDs match the given filter set. Counts are recalculated accordingly.
func filterComplianceReport(report *security.ComplianceReport, controlFilter map[string]bool) *security.ComplianceReport {
	filtered := make([]security.ComplianceControl, 0, len(report.FailingDetails))
	for _, ctrl := range report.FailingDetails {
		if controlFilter[ctrl.ControlID] {
			filtered = append(filtered, ctrl)
		}
	}

	// Build a new report with recalculated counts.
	filteredReport := *report
	filteredReport.FailingDetails = filtered
	filteredReport.FailingControls = len(filtered)
	filteredReport.TotalControls = len(filtered) + report.PassingControls
	if filteredReport.TotalControls > 0 {
		const percentMultiplier = 100
		filteredReport.ScorePercent = float64(report.PassingControls) / float64(filteredReport.TotalControls) * percentMultiplier
	} else {
		filteredReport.ScorePercent = 0
	}
	return &filteredReport
}

// logKeyIdentity is the log key for identity name.
const logKeyIdentity = "identity"

// authenticateAndResolveAWS authenticates an Atmos Auth identity and returns the AWSAuthContext.
// Uses the standard auth flow (same as Terraform, S3 backend): authenticate → read AuthContext.AWS.
// Returns nil if identityName is empty (use default AWS credential chain).
func authenticateAndResolveAWS(atmosConfig *schema.AtmosConfiguration, identityName string) (*schema.AWSAuthContext, error) {
	if identityName == "" {
		return nil, nil
	}

	log.Debug("Authenticating Atmos Auth identity", logKeyIdentity, identityName)

	authManager, err := auth.CreateAndAuthenticateManagerWithAtmosConfig(
		identityName,
		&atmosConfig.Auth,
		cfg.IdentityFlagSelectValue,
		atmosConfig,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to authenticate identity %q: %w", identityName, err)
	}

	if authManager == nil {
		return nil, nil
	}

	stackInfo := authManager.GetStackInfo()
	if stackInfo == nil || stackInfo.AuthContext == nil || stackInfo.AuthContext.AWS == nil {
		return nil, fmt.Errorf("%w: identity %q authenticated but no AWS credentials were produced",
			errUtils.ErrAWSCredentialsNotValid, identityName)
	}

	authCtx := stackInfo.AuthContext.AWS
	log.Debug(
		"Resolved AWS auth context",
		logKeyIdentity, identityName,
		"profile", authCtx.Profile,
		"region", authCtx.Region,
	)
	return authCtx, nil
}

// validateFramework checks that the framework name is valid.
func validateFramework(framework string) error {
	validFrameworks := map[string]bool{
		"cis-aws": true,
		"pci-dss": true,
		"soc2":    true,
		"hipaa":   true,
		"nist":    true,
	}
	if !validFrameworks[framework] {
		return errUtils.ErrAWSSecurityInvalidFramework
	}
	return nil
}
