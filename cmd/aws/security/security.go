package security

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/aws/identity"
	pkgsecurity "github.com/cloudposse/atmos/pkg/aws/security"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// defaultMaxFindings is the default maximum number of security findings to fetch
// when the user has not specified --max-findings, $ATMOS_AWS_SECURITY_MAX_FINDINGS,
// or aws.security.max_findings in atmos.yaml. Pass 0 (or any non-positive value)
// to fetch all matching findings — useful for `--format json/sarif/ocsf` exports.
// AI cost is controlled separately (only mapped findings are sent to AI).
const defaultMaxFindings = 500

// maxFindingsUnset is the sentinel flag default that signals "user did not pass
// --max-findings, so fall through to ATMOS_AWS_SECURITY_MAX_FINDINGS, then
// aws.security.max_findings, then defaultMaxFindings". A user-supplied 0 is
// preserved and means "unlimited".
const maxFindingsUnset = -1

//go:embed markdown/atmos_aws_security.md
var securityLongMarkdown string

// securityParser handles flag parsing with Viper precedence for the security command.
var securityParser *flags.StandardParser

// SecurityCmd is the parent command for security subcommands.
var SecurityCmd = &cobra.Command{
	Use:   "security",
	Short: "AWS security commands",
	Long:  "Commands for analyzing AWS security findings and mapping them to Atmos components.",
	Args:  cobra.NoArgs,
}

// securityAnalyzeCmd represents the aws security analyze command.
var securityAnalyzeCmd = &cobra.Command{
	Use:   "analyze",
	Short: "Analyze AWS security findings for Atmos stacks",
	Long:  securityLongMarkdown,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		startTime := time.Now().UTC()
		// Bind parsed flags to Viper for precedence handling.
		v := viper.GetViper()
		if err := securityParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Get flags from Viper (supports CLI > ENV > config > defaults).
		stack := v.GetString("stack")
		component := v.GetString("component")
		severityStr := v.GetString("severity")
		sourceStr := v.GetString("source")
		formatStr := v.GetString("format")
		fileOutput := v.GetString("file")
		// maxFindings is resolved below after atmosConfig is loaded so we can
		// distinguish "user explicitly set 0" (unlimited) from "flag default,
		// fall through to config". See resolveMaxFindings.
		maxFindings := v.GetInt("max-findings")
		useAI := v.GetBool("ai")
		region := v.GetString("region")
		identityFlag := v.GetString("identity")
		noGroup := v.GetBool("no-group")
		frameworkStr := v.GetString("framework")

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

		// If --ai flag is passed, check that AI is enabled in configuration.
		if useAI && !atmosConfig.AI.Enabled {
			return errUtils.Build(errUtils.ErrAINotEnabled).
				WithExplanation("The `--ai` flag enables AI-powered analysis but requires an AI provider to be configured.").
				WithHint("Add `ai.enabled: true` to your `atmos.yaml`").
				WithHint("Configure a provider under `ai.providers` (e.g. `anthropic`, `bedrock`, `openai`)").
				WithHint("See https://atmos.tools/cli/configuration/ai for provider setup").
				WithExitCode(2).
				Err()
		}

		// Validate and parse flags.
		outputFormat, err := pkgsecurity.ParseOutputFormat(formatStr)
		if err != nil {
			return err
		}

		source, err := parseSource(sourceStr)
		if err != nil {
			return err
		}

		severities, err := parseSeverities(severityStr, atmosConfig.AWS.Security.DefaultSeverity)
		if err != nil {
			return err
		}

		maxFindings = resolveMaxFindings(cmd, maxFindings, atmosConfig.AWS.Security.MaxFindings)

		// Resolve region (from --region flag or config).
		if region == "" {
			region = atmosConfig.AWS.Security.Region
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
		if err := identity.ValidateAWSCredentials(credCtx, region, authCtx); err != nil {
			return err
		}

		// Note: stack and component are NOT passed to QueryOptions because
		// Security Hub has no concept of Atmos stacks. Filtering by stack/component
		// happens AFTER mapping (see filterByStackAndComponent below).
		opts := pkgsecurity.QueryOptions{
			Severity:    severities,
			Source:      source,
			Framework:   frameworkStr,
			MaxFindings: maxFindings,
			Region:      region,
			NoAI:        !useAI,
		}

		log.Debug(
			"Running security analysis",
			"stack", stack,
			"component", component,
			"severity", severityStr,
			"source", sourceStr,
			"format", formatStr,
			"max_findings", maxFindings,
			"ai", useAI,
		)

		// Create context with timeout.
		// AI analysis with multi-turn tools and retries needs more time than simple API calls.
		defaultTimeout := 120
		if useAI {
			defaultTimeout = 300
		}
		timeoutSeconds := defaultTimeout
		if atmosConfig.AI.TimeoutSeconds > 0 {
			timeoutSeconds = atmosConfig.AI.TimeoutSeconds
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
		defer cancel()

		// Fetch findings.
		if outputFormat == pkgsecurity.FormatMarkdown {
			if maxFindings <= 0 {
				ui.Info("Fetching all security findings (no limit) — this may take a while for large accounts...")
			} else {
				ui.Info("Fetching security findings...")
			}
		}
		fetcher := pkgsecurity.NewFindingFetcher(&atmosConfig, authCtx)
		findings, err := fetcher.FetchFindings(ctx, &opts)
		if err != nil {
			return fmt.Errorf("%w: %w", errUtils.ErrAWSSecurityFetchFailed, err)
		}

		if len(findings) == 0 {
			ui.Success("No security findings match the specified filters. No report written.")
			return nil
		}

		// Map findings to Atmos components.
		if outputFormat == pkgsecurity.FormatMarkdown {
			ui.Infof("Mapping %d findings to Atmos components...", len(findings))
		}
		mapper := pkgsecurity.NewComponentMapper(&atmosConfig, authCtx)
		findings, err = mapper.MapFindings(ctx, findings)
		if err != nil {
			return fmt.Errorf("%w: %w", errUtils.ErrAWSSecurityMappingFailed, err)
		}

		// Filter by stack and component AFTER mapping.
		// Security Hub doesn't know about Atmos stacks — we can only filter after
		// findings are mapped to components/stacks via tags or heuristics.
		if stack != "" || component != "" {
			findings = filterByStackAndComponent(findings, stack, component)
			ui.Infof("Filtered to %d findings matching stack=%q component=%q", len(findings), stack, component)
			if len(findings) == 0 {
				ui.Success("No findings match the specified stack/component after mapping. No report written.")
				return nil
			}
		}

		// AI analysis (only when --ai flag is set).
		if useAI {
			if outputFormat == pkgsecurity.FormatMarkdown {
				ui.Info("Analyzing findings with AI...")
			}

			// Initialize read-only tools for multi-turn analysis (API providers).
			// CLI providers fall back to single-prompt mode automatically.
			var toolReg *tools.Registry
			var toolExec *tools.Executor
			if atmosConfig.AI.Tools.Enabled {
				toolReg, toolExec = initReadOnlyTools(&atmosConfig)
			}

			analyzer, analyzerErr := pkgsecurity.NewFindingAnalyzer(ctx, &atmosConfig, toolReg, toolExec)
			if analyzerErr != nil {
				ui.Warningf("AI analysis unavailable: %s (continuing without AI)", analyzerErr)
			} else {
				findings, err = analyzer.AnalyzeFindings(ctx, findings)
				if err != nil {
					return fmt.Errorf("%w: %w", errUtils.ErrAWSSecurityAnalysisFailed, err)
				}
			}
		}

		// Build report.
		tagMapping := &atmosConfig.AWS.Security.TagMapping
		report := buildSecurityReport(findings, stack, component, tagMapping)
		report.GroupFindings = !noGroup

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

		// Render output.
		report.Invocation = buildReportInvocation(startTime, region, findings, stack)
		renderer := pkgsecurity.NewReportRenderer(outputFormat)

		// For Markdown to stdout, render with colors via ui.Markdown().
		if outputFormat == pkgsecurity.FormatMarkdown && fileOutput == "" {
			var buf strings.Builder
			if err := renderer.RenderSecurityReport(&buf, report); err != nil {
				return err
			}
			ui.Markdown(buf.String())
		} else {
			if err := renderer.RenderSecurityReport(output, report); err != nil {
				return err
			}
			if fileOutput != "" {
				ui.Successf("Report saved to %s", fileOutput)
			}
		}

		return nil
	},
}

func init() {
	// Create parser with security-specific flags using functional options.
	securityParser = flags.NewStandardParser(
		flags.WithStringFlag("stack", "s", "", "Target stack to analyze"),
		flags.WithStringFlag("component", "c", "", "Target component within the stack"),
		flags.WithStringFlag("severity", "", "", "Comma-separated severity filter (default: aws.security.default_severity, or critical,high)"),
		flags.WithStringFlag("source", "", "all", "Finding source: security-hub, config, inspector, guardduty, macie, access-analyzer, all"),
		flags.WithStringFlag("framework", "", "", "Compliance framework filter"),
		flags.WithStringFlag("format", "f", "markdown", "Output format: markdown, json, yaml, csv, sarif, ocsf"),
		flags.WithStringFlag("file", "", "", "Write output to file instead of stdout"),
		flags.WithIntFlag("max-findings", "", maxFindingsUnset, fmt.Sprintf("Maximum findings to fetch (0 = unlimited, default %d)", defaultMaxFindings)),
		flags.WithStringFlag("region", "", "", "AWS region override"),
		flags.WithStringFlag("identity", "i", "", "Atmos Auth identity for AWS credentials"),
		flags.WithBoolFlag("no-group", "", false, "Disable grouping of duplicate findings"),
		flags.WithEnvVars("stack", "ATMOS_STACK"),
		flags.WithEnvVars("identity", "ATMOS_AWS_SECURITY_IDENTITY"),
		flags.WithEnvVars("format", "ATMOS_AWS_SECURITY_FORMAT"),
		flags.WithEnvVars("max-findings", "ATMOS_AWS_SECURITY_MAX_FINDINGS"),
		flags.WithEnvVars("region", "ATMOS_AWS_SECURITY_REGION"),
	)

	// Register flags on the analyze subcommand.
	securityParser.RegisterFlags(securityAnalyzeCmd)

	// Bind flags to Viper for environment variable support.
	if err := securityParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	SecurityCmd.AddCommand(securityAnalyzeCmd)
	internal.RegisterCommandMetadata(
		SecurityCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/security"),
	)
	internal.RegisterCommandMetadata(
		securityAnalyzeCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/security/analyze"),
	)
}

// Finding is a type alias for the security package Finding type (used in buildSecurityReport).
type Finding = pkgsecurity.Finding

// buildSecurityReport constructs a Report from mapped findings.
func buildSecurityReport(findings []Finding, stack, component string, tagMapping *schema.AWSSecurityTagMapping) *pkgsecurity.Report {
	report := &pkgsecurity.Report{
		GeneratedAt:    time.Now().UTC(),
		Stack:          stack,
		Component:      component,
		TotalFindings:  len(findings),
		SeverityCounts: make(map[pkgsecurity.Severity]int),
		Findings:       findings,
		TagMapping:     tagMapping,
	}

	for i := range findings {
		report.SeverityCounts[findings[i].Severity]++
		if findings[i].Mapping != nil && findings[i].Mapping.Mapped {
			report.MappedCount++
		} else {
			report.UnmappedCount++
		}
	}

	return report
}

func buildReportInvocation(startTime time.Time, region string, findings []Finding, stack string) *pkgsecurity.ReportInvocation {
	endTime := time.Now().UTC()
	return &pkgsecurity.ReportInvocation{
		CommandLine:         strings.Join(os.Args, " "),
		Arguments:           append([]string(nil), os.Args[1:]...),
		StartTimeUTC:        startTime,
		EndTimeUTC:          endTime,
		ExitCode:            0,
		ExitCodeDescription: "Success",
		WorkingDirectory:    mustGetwd(),
		ExecutionSuccessful: true,
		AccountsScanned:     uniqueFindingValues(findings, func(f *Finding) string { return f.AccountID }),
		RegionsScanned:      uniqueRegions(region, findings),
		StacksScanned:       uniqueStacks(stack, findings),
	}
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

func uniqueRegions(region string, findings []Finding) []string {
	values := uniqueFindingValues(findings, func(f *Finding) string { return f.Region })
	if len(values) == 0 && region != "" {
		return []string{region}
	}
	return values
}

func uniqueStacks(stack string, findings []Finding) []string {
	values := uniqueFindingValues(findings, func(f *Finding) string {
		if f.Mapping == nil {
			return ""
		}
		return f.Mapping.Stack
	})
	if len(values) == 0 && stack != "" {
		return []string{stack}
	}
	return values
}

func uniqueFindingValues(findings []Finding, valueFn func(*Finding) string) []string {
	seen := make(map[string]struct{})
	for i := range findings {
		value := valueFn(&findings[i])
		if value == "" {
			continue
		}
		seen[value] = struct{}{}
	}
	values := make([]string, 0, len(seen))
	for value := range seen {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

// resolveMaxFindings determines the effective max findings value using flag
// precedence: an explicit user-supplied value wins, then the config value,
// then defaultMaxFindings. Critically, a user-supplied 0 (or negative) is
// preserved and means "unlimited" — the fetcher treats <= 0 as no limit.
//
// The flagValue argument is what Viper returned for the flag, which equals
// maxFindingsUnset (-1) when the user did not pass --max-findings and no env
// override applied, or the user/env value otherwise.
func resolveMaxFindings(cmd *cobra.Command, flagValue, configValue int) int {
	// User explicitly passed --max-findings on the CLI (any value, including 0).
	if cmd != nil && cmd.Flags().Changed("max-findings") {
		return flagValue
	}
	// User set ATMOS_AWS_SECURITY_MAX_FINDINGS (Viper picked it up via env binding).
	// Treat any value != maxFindingsUnset as an explicit override, including 0.
	if flagValue != maxFindingsUnset {
		return flagValue
	}
	// Otherwise fall back to atmos.yaml then to the documented default.
	if configValue > 0 {
		return configValue
	}
	return defaultMaxFindings
}

// parseSource validates and returns the finding source.
func parseSource(source string) (pkgsecurity.Source, error) {
	switch strings.ToLower(source) {
	case "all", "":
		return pkgsecurity.SourceAll, nil
	case "security-hub", "securityhub":
		return pkgsecurity.SourceSecurityHub, nil
	case "config":
		return pkgsecurity.SourceConfig, nil
	case "inspector":
		return pkgsecurity.SourceInspector, nil
	case "guardduty":
		return pkgsecurity.SourceGuardDuty, nil
	case "macie":
		return pkgsecurity.SourceMacie, nil
	case "access-analyzer", "accessanalyzer":
		return pkgsecurity.SourceAccessAnalyzer, nil
	default:
		return "", errUtils.ErrAWSSecurityInvalidSource
	}
}

// severityMap maps severity name strings to their typed constants.
var severityMap = map[string]pkgsecurity.Severity{
	"CRITICAL":      pkgsecurity.SeverityCritical,
	"HIGH":          pkgsecurity.SeverityHigh,
	"MEDIUM":        pkgsecurity.SeverityMedium,
	"LOW":           pkgsecurity.SeverityLow,
	"INFORMATIONAL": pkgsecurity.SeverityInformational,
}

// parseSeverities parses and validates the severity filter string.
func parseSeverities(severityStr string, defaults []string) ([]pkgsecurity.Severity, error) {
	if severityStr == "" && len(defaults) == 0 {
		return []pkgsecurity.Severity{pkgsecurity.SeverityCritical, pkgsecurity.SeverityHigh}, nil
	}

	parts := strings.Split(severityStr, ",")
	if severityStr == "" {
		parts = defaults
	}

	var severities []pkgsecurity.Severity
	for _, p := range parts {
		sev, ok := severityMap[strings.ToUpper(strings.TrimSpace(p))]
		if !ok {
			return nil, errUtils.ErrAWSSecurityInvalidSeverity
		}
		severities = append(severities, sev)
	}

	return severities, nil
}

// filterByStackAndComponent filters findings to those matching the specified stack and/or component.
// Matching is done on the mapped stack/component names (after finding-to-code mapping).
// If stack is empty, all stacks match. If component is empty, all components match.
// Unmapped findings are excluded when filtering by stack or component.
func filterByStackAndComponent(findings []Finding, stack, component string) []Finding {
	var filtered []Finding
	for i := range findings {
		f := &findings[i]

		// Unmapped findings can't match stack/component filters.
		if f.Mapping == nil || !f.Mapping.Mapped {
			continue
		}

		// Stack filter: exact match or prefix match (e.g., "plat-use2-prod" matches "plat-use2-prod-vpc").
		if stack != "" && f.Mapping.Stack != stack && !strings.HasPrefix(f.Mapping.Stack, stack+nameSep) {
			continue
		}

		// Component filter: exact match.
		if component != "" && f.Mapping.Component != component {
			continue
		}

		filtered = append(filtered, *f)
	}
	return filtered
}

// nameSep is the separator for stack name prefix matching.
const nameSep = "-"

// initReadOnlyTools creates a read-only tool registry and executor for AI security analysis.
// Returns nil, nil if tool setup fails (analysis falls back to single-prompt mode).
func initReadOnlyTools(atmosConfig *schema.AtmosConfiguration) (*tools.Registry, *tools.Executor) {
	registry := tools.NewRegistry()
	if err := atmosTools.RegisterTools(registry, atmosConfig, nil); err != nil {
		log.Debug("Failed to register tools for security analysis", "error", err)
		return nil, nil
	}

	// Read-only tools don't require permissions.
	permConfig := &permission.Config{Mode: permission.ModeAllow}
	permChecker := permission.NewChecker(permConfig, nil)
	executor := tools.NewExecutor(registry, permChecker, tools.DefaultTimeout)

	log.Debug("Initialized tools for security analysis", "count", registry.Count())
	return registry, executor
}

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

	return extractAWSAuthContext(authManager, identityName)
}

// logKeyIdentity is the log key for identity name.
const logKeyIdentity = "identity"

// stackInfoProvider is a narrow interface for reading auth context from an auth manager.
type stackInfoProvider interface {
	GetStackInfo() *schema.ConfigAndStacksInfo
}

// extractAWSAuthContext reads the AWSAuthContext populated by PostAuthenticate → SetAuthContext.
func extractAWSAuthContext(authManager stackInfoProvider, identityName string) (*schema.AWSAuthContext, error) {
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
