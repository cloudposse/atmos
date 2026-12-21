package list

import (
	"fmt"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/degradation"
	"github.com/cloudposse/atmos/pkg/list/column"
	"github.com/cloudposse/atmos/pkg/list/extract"
	"github.com/cloudposse/atmos/pkg/list/filter"
	"github.com/cloudposse/atmos/pkg/list/format"
	"github.com/cloudposse/atmos/pkg/list/renderer"
	listSort "github.com/cloudposse/atmos/pkg/list/sort"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// Table columns for list affected - uses colored status dot for interactive display.
var tableAffectedColumns = []column.Config{
	{Name: " ", Value: "{{ .status }}", Width: 1},
	{Name: "Component", Value: "{{ .component }}"},
	{Name: "Stack", Value: "{{ .stack }}"},
	{Name: "Type", Value: "{{ .component_type }}"},
	{Name: "Affected", Value: "{{ .affected }}"},
	{Name: "File", Value: "{{ .file }}"},
}

// Data columns for list affected - uses semantic status text for machine-readable output.
var dataAffectedColumns = []column.Config{
	{Name: "Status", Value: "{{ .status_text }}"},
	{Name: "Component", Value: "{{ .component }}"},
	{Name: "Stack", Value: "{{ .stack }}"},
	{Name: "Type", Value: "{{ .component_type }}"},
	{Name: "Affected", Value: "{{ .affected }}"},
	{Name: "File", Value: "{{ .file }}"},
}

// AffectedCommandOptions contains options for the list affected command.
type AffectedCommandOptions struct {
	Info        *schema.ConfigAndStacksInfo
	Cmd         *cobra.Command
	Args        []string
	ColumnsFlag []string
	FilterSpec  string
	SortSpec    string
	Delimiter   string

	// Git comparison options.
	Ref            string
	SHA            string
	RepoPath       string
	SSHKeyPath     string
	SSHKeyPassword string
	CloneTargetRef bool

	// Content options.
	IncludeDependents bool
	Stack             string

	// Processing options.
	ProcessTemplates bool
	ProcessFunctions bool
	Skip             []string
	ExcludeLocked    bool
	Tags             []string // Keep only components whose `metadata.tags` contain any of these.
	LabelsRaw        string   // Raw --labels value; keep only components whose `metadata.labels` contain all pairs.
	ErrorMode        string   // How to handle recoverable errors: "strict" (default), "warn", or "silent".

	// Auth options.
	IdentityName string // Identity name from --identity flag or ATMOS_IDENTITY env var.
}

// affectedLabelsSource names both places a list affected --labels value can come from,
// for error messages that cannot tell which one supplied it.
const affectedLabelsSource = "--labels (or ATMOS_COMPONENT_LABELS)"

// finalizeAffectedDependents resolves and shapes the dependents of the affected components. It is a
// variable so tests can observe the call without resolving real stacks.
var finalizeAffectedDependents = e.FinalizeAffectedDependents

// affectedFilter builds the component filter from the exclude-locked, tags, and labels options.
//
// With --include-dependents the tags and labels selectors are deferred: a component that fails them
// can still have dependents that pass them, so the selectors are applied after the dependents are
// resolved (see resolveAffectedDependents) instead of while the affected set is computed.
func (opts *AffectedCommandOptions) affectedFilter() (e.AffectedFilter, error) {
	labels, err := tags.ParseLabelsFlagFrom(opts.LabelsRaw, affectedLabelsSource)
	if err != nil {
		return e.AffectedFilter{}, err
	}
	filter := e.AffectedFilter{ExcludeLocked: opts.ExcludeLocked, Tags: opts.Tags, Labels: labels}
	filter.DeferSelectors = opts.IncludeDependents && (len(filter.Tags) > 0 || len(filter.Labels) > 0)
	return filter, nil
}

// dependentsRunContext carries the authentication and error-handling settings shared by the
// affected computation and the dependents resolution that follows it.
type dependentsRunContext struct {
	AuthManager  auth.AuthManager
	AuthDisabled bool
	ErrOptions   e.DescribeStacksErrorOptions
}

// resolveAffectedDependents resolves the dependents of the affected components when --include-dependents
// is set, applying the tags and labels selectors to them. Settings are always included, matching the
// affected computation, because the rendered rows read enabled/locked status from them.
func resolveAffectedDependents(
	atmosConfig *schema.AtmosConfiguration,
	opts *AffectedCommandOptions,
	affected *[]schema.Affected,
	run *dependentsRunContext,
) error {
	if !opts.IncludeDependents {
		return nil
	}

	filter, err := opts.affectedFilter()
	if err != nil {
		return err
	}
	return finalizeAffectedDependents(atmosConfig, affected, &e.AffectedDependentsOptions{
		IncludeSettings:      true,
		ProcessTemplates:     opts.ProcessTemplates,
		ProcessYamlFunctions: opts.ProcessFunctions,
		Skip:                 opts.Skip,
		OnlyInStack:          opts.Stack,
		AuthManager:          run.AuthManager,
		AuthDisabled:         run.AuthDisabled,
		ErrOptions:           run.ErrOptions,
		Filter:               filter,
	})
}

// ExecuteListAffectedCmd executes the list affected command.
func ExecuteListAffectedCmd(opts *AffectedCommandOptions) error {
	defer perf.Track(nil, "list.ExecuteListAffectedCmd")()

	log.Trace("ExecuteListAffectedCmd starting")

	if err := validateAffectedOptions(opts); err != nil {
		return err
	}

	// Initialize CLI config.
	atmosConfig, err := cfg.InitCliConfig(*opts.Info, true)
	if err != nil {
		return fmt.Errorf("failed to initialize config: %w", err)
	}

	// Resolve --error-mode: explicit flag/env value wins, else atmos.yaml's
	// list.error_mode, else "warn".
	opts.ErrorMode = e.ResolveErrorMode(opts.ErrorMode, atmosConfig.List.ErrorMode)

	// Only create auth manager when YAML functions are enabled or identity is explicitly requested.
	// When functions are disabled (--process-functions=false), there are no YAML functions
	// (like !terraform.state) that need auth credentials, so identity resolution is unnecessary.
	// This matches the gating pattern used by describe stacks/affected/dependents.
	var authManager auth.AuthManager
	if !authdeferred.ConfigureAuth(&atmosConfig, opts.IdentityName) {
		// Category B: list affected operates on multiple affected components across stacks without a
		// single target (component, stack) pair. Use the SCAN variant so stack-level defaults
		// (including defaults declared in imported _defaults.yaml) are discovered. See
		// docs/fixes/2026-04-08-atmos-auth-identity-resolution-fixes.md.
		authManager, err = auth.CreateAndAuthenticateManagerWithStackScan(
			opts.IdentityName, &atmosConfig.Auth, cfg.IdentityFlagSelectValue, &atmosConfig,
		)
		if err != nil {
			return err
		}
	}

	// Get format flag.
	if authManager == nil {
		authManager, _ = atmosConfig.AuthManager.(auth.AuthManager)
	}
	atmosConfig.AuthManager = authManager

	formatFlag, err := opts.Cmd.Flags().GetString("format")
	if err != nil {
		return fmt.Errorf("failed to get format flag: %w", err)
	}

	// Default to table format if not specified.
	if formatFlag == "" {
		formatFlag = string(format.FormatTable)
	}

	// Get affected components using existing describe affected logic.
	// Always include settings so we can extract enabled/locked status.
	var result *affectedResult
	err = spinner.ExecWithSpinnerDynamic(
		"Comparing",
		func() (string, error) {
			var innerErr error
			result, innerErr = getAffectedComponents(&atmosConfig, opts, authManager)
			if innerErr != nil {
				return "", innerErr
			}
			// Return dynamic completion message with refs (base...head = "what changed from base to head").
			if result.LocalRef != "" && result.RemoteRef != "" {
				return fmt.Sprintf("Compared `%s`...`%s`", result.RemoteRef, result.LocalRef), nil
			}
			return "Compared branches", nil
		},
	)
	if err != nil {
		return fmt.Errorf("failed to get affected components: %w", err)
	}

	if result == nil {
		return fmt.Errorf("%w: getAffectedComponents returned a nil result", errUtils.ErrNilResult)
	}

	if len(result.Affected) == 0 {
		ui.Success("No affected components found")
		return nil
	}

	// Render output for affected components.
	if err := renderAffected(&atmosConfig, result.Affected, opts, formatFlag); err != nil {
		return err
	}

	e.PrintErrorModeSummary(opts.ErrorMode, result.Collector)
	return nil
}

// renderAffected renders the affected components to output.
func renderAffected(atmosConfig *schema.AtmosConfiguration, affected []schema.Affected, opts *AffectedCommandOptions, formatFlag string) error {
	defer perf.Track(atmosConfig, "list.renderAffected")()

	// Extract affected into renderer-compatible format.
	data := extract.Affected(affected, opts.IncludeDependents)

	// Get column configuration (format-aware: table uses colored dot, data formats use semantic text).
	columns := getAffectedColumns(atmosConfig, opts.ColumnsFlag, formatFlag)

	// Create column selector.
	selector, err := column.NewSelector(columns, column.BuildColumnFuncMap())
	if err != nil {
		return fmt.Errorf("failed to create column selector: %w", err)
	}

	// Build filters.
	filters, err := buildAffectedFilters(opts.FilterSpec)
	if err != nil {
		return fmt.Errorf("failed to build filters: %w", err)
	}

	// Build sorters.
	sorters, err := buildAffectedSorters(opts.SortSpec, columns)
	if err != nil {
		return fmt.Errorf("failed to build sorters: %w", err)
	}

	// Create renderer and render output.
	r := renderer.New(filters, selector, sorters, format.Format(formatFlag), opts.Delimiter)
	return r.Render(data)
}

// affectedResult holds the results from getAffectedComponents.
type affectedResult struct {
	Affected     []schema.Affected
	LocalRef     string
	RemoteRef    string
	RemoteRepoID string
	Collector    *degradation.Collector
}

// getAffectedComponents calls the existing describe affected logic.
func getAffectedComponents(atmosConfig *schema.AtmosConfiguration, opts *AffectedCommandOptions, authManager auth.AuthManager) (*affectedResult, error) {
	defer perf.Track(atmosConfig, "list.getAffectedComponents")()

	authDisabled := opts.IdentityName == cfg.IdentityFlagDisabledValue
	errOptions, collector := e.ErrorOptionsFromMode(opts.ErrorMode)

	// A glob --stack computes every stack and is matched afterwards; a literal stack name is
	// passed through so the affected computation is scoped to it.
	scoped := *opts
	var stackPattern string
	scoped.Stack, stackPattern = affectedStackScope(opts.Stack)

	logicResult, err := executeAffectedLogic(atmosConfig, &scoped, authManager, authDisabled, errOptions)
	if err != nil {
		return nil, err
	}
	if logicResult.affected, err = scopeAffectedToStackPattern(atmosConfig, &scoped, logicResult.affected, stackPattern, &dependentsRunContext{AuthManager: authManager, AuthDisabled: authDisabled, ErrOptions: errOptions}); err != nil {
		return nil, err
	}

	result := &affectedResult{
		Affected:     logicResult.affected,
		RemoteRepoID: logicResult.remoteRepoID,
		Collector:    collector,
	}
	setRefNames(result, opts, logicResult.localHead)
	return result, nil
}

// scopeAffectedToStackPattern applies a glob --stack pattern to the affected components and to their
// dependents. The pattern is applied before the dependents are resolved and again afterwards:
// resolving dependents with deferred tags or labels selectors can promote a dependent to a root
// entry, and a promoted root from a non-matching stack must not remain.
func scopeAffectedToStackPattern(
	atmosConfig *schema.AtmosConfiguration,
	opts *AffectedCommandOptions,
	affected []schema.Affected,
	pattern string,
	run *dependentsRunContext,
) ([]schema.Affected, error) {
	affected, err := filterAffectedByStackPattern(affected, pattern)
	if err != nil {
		return nil, err
	}
	if err := resolveAffectedDependents(atmosConfig, opts, &affected, run); err != nil {
		return nil, err
	}
	if err := pruneAffectedDependentsByStackPattern(affected, pattern); err != nil {
		return nil, err
	}
	return filterAffectedByStackPattern(affected, pattern)
}

// affectedLogicResult holds results from executeAffectedLogic.
type affectedLogicResult struct {
	affected     []schema.Affected
	localHead    *plumbing.Reference
	remoteRepoID string
}

// executeAffectedLogic calls the appropriate describe affected function based on options.
func executeAffectedLogic(atmosConfig *schema.AtmosConfiguration, opts *AffectedCommandOptions, authManager auth.AuthManager, authDisabled bool, errOptions e.DescribeStacksErrorOptions) (*affectedLogicResult, error) {
	switch {
	case opts.RepoPath != "":
		return executeAffectedWithRepoPath(atmosConfig, opts, authManager, authDisabled, errOptions)
	case opts.CloneTargetRef:
		return executeAffectedWithClone(atmosConfig, opts, authManager, authDisabled, errOptions)
	default:
		return executeAffectedWithCheckout(atmosConfig, opts, authManager, authDisabled, errOptions)
	}
}

// executeAffectedWithRepoPath computes the affected components against an already cloned target repository path.
func executeAffectedWithRepoPath(atmosConfig *schema.AtmosConfiguration, opts *AffectedCommandOptions, authManager auth.AuthManager, authDisabled bool, errOptions e.DescribeStacksErrorOptions) (*affectedLogicResult, error) {
	filter, err := opts.affectedFilter()
	if err != nil {
		return nil, err
	}
	affected, _, _, repoID, err := e.ExecuteDescribeAffectedWithTargetRepoPathWithOptions(
		atmosConfig,
		opts.RepoPath,
		false, // includeSpaceliftAdminStacks
		true,  // includeSettings — list affected always wants enabled/locked status.
		opts.Stack,
		opts.ProcessTemplates,
		opts.ProcessFunctions,
		opts.Skip,
		filter,
		authManager,
		authDisabled,
		errOptions,
	)
	if err != nil {
		return nil, err
	}
	return &affectedLogicResult{affected: affected, localHead: nil, remoteRepoID: repoID}, nil
}

// executeAffectedWithClone computes the affected components by cloning the target reference.
func executeAffectedWithClone(atmosConfig *schema.AtmosConfiguration, opts *AffectedCommandOptions, authManager auth.AuthManager, authDisabled bool, errOptions e.DescribeStacksErrorOptions) (*affectedLogicResult, error) {
	filter, err := opts.affectedFilter()
	if err != nil {
		return nil, err
	}
	affected, localHead, _, repoID, err := e.ExecuteDescribeAffectedWithTargetRefCloneWithOptions(
		atmosConfig,
		opts.Ref,
		opts.SHA,
		opts.SSHKeyPath,
		opts.SSHKeyPassword,
		false, // includeSpaceliftAdminStacks
		true,  // includeSettings — list affected always wants enabled/locked status.
		opts.Stack,
		opts.ProcessTemplates,
		opts.ProcessFunctions,
		opts.Skip,
		filter,
		authManager,
		authDisabled,
		errOptions,
	)
	if err != nil {
		return nil, err
	}
	return &affectedLogicResult{affected: affected, localHead: localHead, remoteRepoID: repoID}, nil
}

// executeAffectedWithCheckout computes the affected components by checking out the target reference in a worktree.
func executeAffectedWithCheckout(atmosConfig *schema.AtmosConfiguration, opts *AffectedCommandOptions, authManager auth.AuthManager, authDisabled bool, errOptions e.DescribeStacksErrorOptions) (*affectedLogicResult, error) {
	filter, err := opts.affectedFilter()
	if err != nil {
		return nil, err
	}
	affected, localHead, _, repoID, err := e.ExecuteDescribeAffectedWithTargetRefCheckoutWithOptions(
		atmosConfig,
		opts.Ref,
		opts.SHA,
		"",    // targetBranch — list affected does not yet plumb CI auto-detection.
		false, // includeSpaceliftAdminStacks
		true,  // includeSettings — list affected always wants enabled/locked status.
		opts.Stack,
		opts.ProcessTemplates,
		opts.ProcessFunctions,
		opts.Skip,
		filter,
		authManager,
		authDisabled,
		errOptions,
	)
	if err != nil {
		return nil, err
	}
	return &affectedLogicResult{affected: affected, localHead: localHead, remoteRepoID: repoID}, nil
}

// setRefNames sets the local and remote ref names in the result based on the option type and local repo head.
// When localRepoHead is nil (e.g., detached HEAD state), LocalRef remains empty which is handled gracefully
// by the caller - the spinner will display a generic "Compared branches" message instead.
func setRefNames(result *affectedResult, opts *AffectedCommandOptions, localRepoHead *plumbing.Reference) {
	if opts.RepoPath != "" {
		result.LocalRef = "HEAD"
		result.RemoteRef = opts.RepoPath
	} else {
		if localRepoHead != nil {
			result.LocalRef = localRepoHead.Name().String()
		}
		result.RemoteRef = selectRemoteRef(opts.SHA, opts.Ref)
	}
}

// getAffectedColumns returns column configuration from CLI flag, atmos.yaml, or defaults.
// For table format, uses colored status dot; for data formats (JSON/YAML/CSV/TSV), uses semantic status text.
func getAffectedColumns(atmosConfig *schema.AtmosConfiguration, columnsFlag []string, formatFlag string) []column.Config {
	defer perf.Track(atmosConfig, "list.getAffectedColumns")()

	// If --columns flag is provided, parse it (user takes responsibility for format).
	if len(columnsFlag) > 0 {
		columns, err := parseAffectedColumnsFlag(columnsFlag)
		if err == nil && len(columns) > 0 {
			return columns
		}
	}

	// Select columns based on output format.
	switch format.Format(formatFlag) {
	case format.FormatJSON, format.FormatYAML, format.FormatCSV, format.FormatTSV:
		return dataAffectedColumns
	default:
		return tableAffectedColumns
	}
}

// selectRemoteRef returns the remote ref to compare against.
// Prefers SHA if provided, otherwise uses Ref, falls back to refs/remotes/origin/HEAD.
func selectRemoteRef(sha, ref string) string {
	switch {
	case sha != "":
		return sha
	case ref != "":
		return ref
	default:
		return "refs/remotes/origin/HEAD"
	}
}

// affectedRowFields lists the fields of an affected row (see extract.Affected). In a named
// --columns spec, a bare word naming one of them is a field reference; any other bare word is literal text.
var affectedRowFields = []string{
	"component", "component_type", "component_path", "stack", "stack_slug", "namespace", "tenant",
	"environment", "stage", "affected", "affected_all", "file", "folder", "spacelift_stack",
	"atlantis_project", "is_dependent", "depth", "dependents_count", "settings", "enabled", "locked",
	"status", "status_text", "deleted", "deletion_type",
}

// parseAffectedColumnsFlag parses column specifications from CLI flag.
// It accepts the same forms as the other list commands (see column.ParseSpec): a simple field
// name such as "component", or "Name=template" where a value without template syntax is
// treated as a field name when it names an affected field ("Name=stack" -> "{{ .stack }}") and as
// literal text otherwise ("Reason=manual" renders "manual"). Returns the default table
// columns when no specification yields a column.
func parseAffectedColumnsFlag(columnsFlag []string) ([]column.Config, error) {
	defer perf.Track(nil, "list.parseAffectedColumnsFlag")()

	columns := column.ParseSpecsForFields(columnsFlag, affectedRowFields)
	if len(columns) == 0 {
		return tableAffectedColumns, nil
	}

	return columns, nil
}

// buildAffectedFilters creates filters from filter specification.
func buildAffectedFilters(filterSpec string) ([]filter.Filter, error) {
	defer perf.Track(nil, "list.buildAffectedFilters")()

	if filterSpec == "" {
		return nil, nil
	}

	// Support filtering by affected reason, component, stack, etc.
	// Format: "field:value" or "field=value".
	var filters []filter.Filter

	// Parse filter spec (could be extended later).
	idx := -1
	for i, c := range filterSpec {
		if c == ':' || c == '=' {
			idx = i
			break
		}
	}
	if idx > 0 && idx < len(filterSpec)-1 {
		field := filterSpec[:idx]
		value := filterSpec[idx+1:]
		filters = append(filters, filter.NewColumnFilter(field, value))
	}

	return filters, nil
}

// buildAffectedSorters creates sorters from sort specification.
func buildAffectedSorters(sortSpec string, columns []column.Config) ([]*listSort.Sorter, error) {
	defer perf.Track(nil, "list.buildAffectedSorters")()

	// If user provided explicit sort spec, use it.
	if sortSpec != "" {
		return listSort.ParseSortSpec(sortSpec)
	}

	// Build map of available column names.
	columnNames := make(map[string]bool)
	for _, col := range columns {
		columnNames[col.Name] = true
	}

	// Default sort by Stack, then Component.
	if columnNames["Stack"] && columnNames["Component"] {
		return []*listSort.Sorter{
			listSort.NewSorter("Stack", listSort.Ascending),
			listSort.NewSorter("Component", listSort.Ascending),
		}, nil
	}

	return nil, nil
}
