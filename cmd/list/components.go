package list

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/degradation"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/global"
	"github.com/cloudposse/atmos/pkg/list/column"
	"github.com/cloudposse/atmos/pkg/list/dependencies"
	"github.com/cloudposse/atmos/pkg/list/extract"
	"github.com/cloudposse/atmos/pkg/list/filter"
	"github.com/cloudposse/atmos/pkg/list/format"
	"github.com/cloudposse/atmos/pkg/list/renderer"
	listSort "github.com/cloudposse/atmos/pkg/list/sort"
	perf "github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	"github.com/cloudposse/atmos/pkg/ui"
)

var componentsParser *flags.StandardParser

// ComponentsOptions contains parsed flags for the components command.
type ComponentsOptions struct {
	global.Flags
	Stack            string
	Type             string
	Enabled          *bool
	Locked           *bool
	Format           string
	Columns          []string
	Sort             string
	Query            string
	Abstract         bool
	ProcessTemplates bool
	ProcessFunctions bool
	Skip             []string
	ErrorMode        string
	Tags             []string
	LabelsRaw        []string
	// IncludeDependencies/IncludeDependents preview the dependency closure
	// (0 = off, -1 = unlimited, N>0 = N levels): the listed components are
	// exactly the ones a terraform bulk run with the same selection flags
	// would execute.
	IncludeDependencies int
	IncludeDependents   int
}

// componentsCmd lists atmos components.
var componentsCmd = &cobra.Command{
	Use:   "components",
	Short: "List all Atmos components with filtering, sorting, and formatting options",
	Long:  `List Atmos components with support for filtering by stack, type, enabled/locked status, custom column selection, sorting, and multiple output formats.`,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Get Viper instance for flag/env precedence.
		v := viper.GetViper()

		// Check Atmos configuration (honors --base-path, --config, --config-path, --profile).
		if err := checkAtmosConfig(cmd, v); err != nil {
			return err
		}

		// Parse flags using StandardParser with Viper precedence.
		if err := componentsParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		opts := parseComponentsOptions(cmd, v)
		if err := parseListClosureOptions(v, &opts.IncludeDependencies, &opts.IncludeDependents); err != nil {
			return err
		}

		return listComponentsWithOptions(cmd, args, opts)
	},
}

// parseComponentsOptions maps viper state into a ComponentsOptions struct.
// Extracted from the RunE closure so the viper→options mapping can be
// unit-tested without driving the whole cobra command.
//
// Enabled/Locked are tri-state (*bool): nil when the flag was not
// explicitly set by the user (so the caller shows all components); true/
// false otherwise. `cmd.Flags().Changed()` is used instead of
// `v.IsSet()` because the latter returns true when a default value is
// registered — we only want to filter when the user actually passed the
// flag.
func parseComponentsOptions(cmd *cobra.Command, v *viper.Viper) *ComponentsOptions {
	var enabledPtr *bool
	if cmd.Flags().Changed("enabled") {
		val := v.GetBool("enabled")
		enabledPtr = &val
	}
	var lockedPtr *bool
	if cmd.Flags().Changed("locked") {
		val := v.GetBool("locked")
		lockedPtr = &val
	}
	return &ComponentsOptions{
		Flags:            flags.ParseGlobalFlags(cmd, v),
		Stack:            v.GetString("stack"),
		Type:             explicitComponentType(cmd, v),
		Enabled:          enabledPtr,
		Locked:           lockedPtr,
		Format:           v.GetString("format"),
		Columns:          v.GetStringSlice("columns"),
		Sort:             v.GetString("sort"),
		Query:            v.GetString("query"),
		Abstract:         v.GetBool("abstract"),
		ProcessTemplates: v.GetBool("process-templates"),
		ProcessFunctions: v.GetBool("process-functions"),
		Skip:             v.GetStringSlice("skip"),
		ErrorMode:        v.GetString("error-mode"),
		Tags:             tags.ParseTagsFlag(v.GetString(tagsViperKey)),
		LabelsRaw:        tags.ReadLabelsFlagKey(v, labelsViperKey),
	}
}

// columnsCompletionForComponents provides dynamic tab completion for --columns flag.
// Returns column names from atmos.yaml components.list.columns configuration.
func columnsCompletionForComponents(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	defer perf.Track(nil, "list.components.columnsCompletionForComponents")()

	// Load atmos configuration with CLI flags.
	configAndStacksInfo, err := e.ProcessCommandLineArgs("list", cmd, args, nil)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	atmosConfig, err := config.InitCliConfig(configAndStacksInfo, false)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	// Extract column names from atmos.yaml configuration.
	if len(atmosConfig.Components.List.Columns) > 0 {
		var columnNames []string
		for _, col := range atmosConfig.Components.List.Columns {
			columnNames = append(columnNames, col.Name)
		}
		return columnNames, cobra.ShellCompDirectiveNoFileComp
	}

	// If no custom columns configured, return empty list.
	return nil, cobra.ShellCompDirectiveNoFileComp
}

func init() {
	// Create parser with components-specific flags using flag wrappers.
	componentsParser = NewListParser(
		WithFormatFlag,
		WithComponentsColumnsFlag,
		WithSortFlag,
		WithQueryFlag,
		WithStackFlag,
		WithTypeFlag,
		WithEnabledFlag,
		WithLockedFlag,
		WithAbstractFlag,
		WithProcessTemplatesFlag,
		WithProcessFunctionsFlag,
		WithSkipFlag,
		WithErrorModeFlag,
		WithTagsFlag,
		WithLabelsFlag,
		WithClosureFlags,
	)

	// Register flags.
	componentsParser.RegisterFlags(componentsCmd)

	// Customize query flag usage for the components command: the query selects rows.
	if queryFlag := componentsCmd.Flags().Lookup("query"); queryFlag != nil {
		queryFlag.Usage = "Filter components using a YQ select expression (e.g., 'select(.locked == true)')"
	}

	// Register dynamic tab completion for --columns flag.
	if err := componentsCmd.RegisterFlagCompletionFunc("columns", columnsCompletionForComponents); err != nil {
		panic(err)
	}

	// Bind flags to Viper for environment variable support.
	if err := componentsParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}
	internal.RegisterCommandMetadata(
		componentsCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/list/components"),
	)
}

func listComponentsWithOptions(cmd *cobra.Command, args []string, opts *ComponentsOptions) error {
	defer perf.Track(nil, "list.components.listComponentsWithOptions")()

	// Reject a malformed --query before any work, so it fails the same way whether or not
	// components are found.
	if opts.Query != "" {
		if err := filter.ValidateSelectQuery(opts.Query); err != nil {
			return err
		}
	}

	// Initialize configuration and extract components.
	result, err := initAndExtractComponents(cmd, args, opts)
	if err != nil {
		return err
	}
	defer printErrorModeSummary(opts.ErrorMode, result.collector)

	if len(result.components) == 0 {
		ui.Info("No components found")
		return nil
	}

	// Build and execute render pipeline.
	return renderComponents(result.atmosConfig, opts, result.components)
}

// explicitComponentType returns the --type value only when the user supplied it, through the
// flag or the ATMOS_COMPONENT_TYPE environment variable, and "" for the implicit default.
func explicitComponentType(cmd *cobra.Command, v *viper.Viper) string {
	if cmd.Flags().Changed("type") {
		return v.GetString("type")
	}
	// An empty value counts as unset: viper ignores it and falls back to the default.
	if value, set := os.LookupEnv("ATMOS_COMPONENT_TYPE"); set && value != "" {
		return v.GetString("type")
	}
	return ""
}

// componentsExtractResult bundles initAndExtractComponents' outputs so the function stays
// within revive's function-result-limit.
type componentsExtractResult struct {
	atmosConfig *schema.AtmosConfiguration
	components  []map[string]any
	collector   *degradation.Collector
}

// initAndExtractComponents initializes config and extracts components from stacks. The
// returned Collector (nil unless opts.ErrorMode is "warn"/"silent") should be summarized
// via printErrorModeSummary only after the caller has finished writing output.
func initAndExtractComponents(cmd *cobra.Command, args []string, opts *ComponentsOptions) (componentsExtractResult, error) {
	defer perf.Track(nil, "list.components.initAndExtractComponents")()

	// Process command line args to get ConfigAndStacksInfo with CLI flags.
	configAndStacksInfo, err := e.ProcessCommandLineArgs("list", cmd, args, nil)
	if err != nil {
		return componentsExtractResult{}, err
	}

	atmosConfig, err := config.InitCliConfigWithContext(cmd.Context(), configAndStacksInfo, true)
	if err != nil {
		return componentsExtractResult{}, fmt.Errorf("%w: %w", errUtils.ErrInitializingCLIConfig, err)
	}

	// If format is empty, check command-specific config.
	if opts.Format == "" && atmosConfig.Components.List.Format != "" {
		opts.Format = atmosConfig.Components.List.Format
	}

	// Resolve --error-mode: explicit flag/env value wins, else atmos.yaml's
	// list.error_mode, else "warn".
	opts.ErrorMode = e.ResolveErrorMode(opts.ErrorMode, atmosConfig.List.ErrorMode)

	// Create AuthManager for authentication support.
	authManager, err := createAuthManagerForList(cmd, &atmosConfig, opts.ProcessTemplates, opts.ProcessFunctions)
	if err != nil {
		return componentsExtractResult{}, err
	}
	skip := opts.Skip

	labels, err := tags.ParseLabelsFlag(opts.LabelsRaw)
	if err != nil {
		return componentsExtractResult{}, err
	}
	errOpts, collector := describeStacksErrorOptions(opts.ErrorMode)

	// With closure flags, the whole describe/extract flow goes through the
	// shared scoped closure engine: only the stacks (and components) the
	// closure touches are ever evaluated, matching the terraform bulk paths.
	if opts.IncludeDependencies != 0 || opts.IncludeDependents != 0 {
		atmosConfig.ListEvaluationPaths = column.RequiredPaths(getComponentColumns(&atmosConfig, opts.Columns))
		if atmosConfig.ListEvaluationPaths != nil {
			atmosConfig.ListEvaluationPaths = append(atmosConfig.ListEvaluationPaths, []string{"metadata"}, []string{"dependencies"}, []string{"settings", "depends_on"})
		}
		components, closureErr := extractComponentsViaScopedClosure(&atmosConfig, opts, labels, &scopedDescribeDeps{authManager: authManager, skip: skip, errOpts: errOpts})
		if closureErr != nil {
			return componentsExtractResult{}, closureErr
		}
		return componentsExtractResult{atmosConfig: &atmosConfig, components: components, collector: collector}, nil
	}

	// Without closure flags, --tags/--labels also scope the describe pass
	// (early-skip): components excluded by the selectors never evaluate
	// templates/YAML functions/auth.
	//
	// evalSections narrows evaluation to the sections the final column set (plus `metadata`,
	// which extract.UniqueComponents and buildComponentFilters always need for
	// enabled/locked/tags/labels/type/status) actually reads — see resolveComponentsEvalSections.
	evalSections := resolveComponentsEvalSections(&atmosConfig, opts)
	errOpts.EvaluationPaths = column.RequiredPaths(getComponentColumns(&atmosConfig, opts.Columns))
	if errOpts.EvaluationPaths != nil {
		errOpts.EvaluationPaths = append(errOpts.EvaluationPaths, []string{"metadata"})
	}
	stacksMap, err := e.ExecuteDescribeStacksWithEvalSections(
		&atmosConfig, "", nil, nil, nil,
		false, // ignoreMissingFiles
		opts.ProcessTemplates,
		opts.ProcessFunctions,
		false, // includeEmptyStacks
		skip,
		authManager,
		opts.Tags,
		labels,
		errOpts,
		evalSections,
	)
	if err != nil {
		return componentsExtractResult{}, fmt.Errorf("%w: %w", errUtils.ErrExecuteDescribeStacks, err)
	}

	// Extract unique components (deduplicated across all stacks).
	// This is the original "list components" behavior - showing unique component definitions.
	// Pass the stack pattern to filter which stacks to consider when deduplicating.
	components, err := extract.UniqueComponents(stacksMap, opts.Stack)
	if err != nil {
		return componentsExtractResult{}, err
	}

	return componentsExtractResult{atmosConfig: &atmosConfig, components: components, collector: collector}, nil
}

// extractComponentsViaScopedClosure lists the unique components inside the
// dependency closure using the shared three-phase scoped evaluation: the seed
// (stack glob + tags/labels selectors) picks the roots on a lightweight
// structural pass, and only the closure's own components are then fully
// evaluated. Closure members are kept even when they do not match the
// selectors that seeded them.
func extractComponentsViaScopedClosure(
	atmosConfig *schema.AtmosConfiguration,
	opts *ComponentsOptions,
	labels map[string]string,
	describeDeps *scopedDescribeDeps,
) ([]map[string]any, error) {
	defer perf.Track(nil, "list.components.extractComponentsViaScopedClosure")()

	describe := newScopedDescribeFunc(atmosConfig, describeDeps)

	direction, depths := dependencies.ClosureScope(opts.IncludeDependencies, opts.IncludeDependents)
	leftDelim, rightDelim := tags.TemplateDelims(atmosConfig.Templates.Settings.Delimiters)
	result, err := dependencies.ResolveScopedClosure(describe, &dependencies.ScopeRequest{
		Stack:            opts.Stack,
		Tags:             opts.Tags,
		Labels:           labels,
		Direction:        direction,
		Depths:           depths,
		ProcessTemplates: opts.ProcessTemplates,
		ProcessFunctions: opts.ProcessFunctions,
		LeftDelim:        leftDelim,
		RightDelim:       rightDelim,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrExecuteDescribeStacks, err)
	}

	// The resolved stacks map holds only closure components, but keep the
	// membership filter as the authoritative row gate (derived components can
	// ride along with a components-narrowed describe).
	components, err := extract.UniqueComponents(result.Stacks, "")
	if err != nil {
		return nil, err
	}
	return filterRowsByComponentNames(components, dependencies.ComponentNames(result.Closure)), nil
}

// filterRowsByComponentNames keeps rows whose "component" field is in names.
func filterRowsByComponentNames(rows []map[string]any, names []string) []map[string]any {
	allowed := make(map[string]struct{}, len(names))
	for _, name := range names {
		allowed[name] = struct{}{}
	}
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name, _ := row["component"].(string)
		if _, ok := allowed[name]; ok {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

// renderComponents builds the render pipeline and renders components.
func renderComponents(atmosConfig *schema.AtmosConfiguration, opts *ComponentsOptions, components []map[string]any) error {
	defer perf.Track(nil, "list.components.renderComponents")()

	// Build filters.
	filters, err := buildComponentFilters(opts)
	if err != nil {
		return err
	}

	// Apply --query last so it selects among the rows the other filters kept.
	if opts.Query != "" {
		queryFilter, err := filter.NewYQSelectFilter(opts.Query, atmosConfig)
		if err != nil {
			return err
		}
		filters = append(filters, queryFilter)
	}

	// Get column configuration.
	columns := getComponentColumns(atmosConfig, opts.Columns)

	// Build column selector.
	selector, err := column.NewSelector(columns, column.BuildColumnFuncMap())
	if err != nil {
		return fmt.Errorf("error creating column selector: %w", err)
	}

	// Build sorters.
	sorters, err := buildComponentSorters(opts.Sort)
	if err != nil {
		return fmt.Errorf("error parsing sort specification: %w", err)
	}

	// Create renderer and execute pipeline.
	outputFormat := format.Format(opts.Format)
	r := renderer.New(filters, selector, sorters, outputFormat, "")

	return r.Render(components)
}

// buildComponentFilters creates filters based on command options.
// Note: --stack filter is not applicable to unique components (use "list instances" for per-stack filtering).
func buildComponentFilters(opts *ComponentsOptions) ([]filter.Filter, error) {
	defer perf.Track(nil, "list.components.buildComponentFilters")()

	var filters []filter.Filter

	// Note: Stack filter is intentionally not applied here.
	// "list components" shows unique component definitions, not per-stack instances.
	// Use "atmos list instances --stack=xxx" for per-stack filtering.

	// Type filter (targets the component_type field). --abstract is equivalent to
	// --type all: --type defaults to "real", so without this check the default
	// would always hide abstract components and --abstract would have no effect.
	// An explicit --type abstract still narrows the output to abstract components.
	// An empty Type means --type was not supplied (see explicitComponentType), so only
	// the implicit default is widened; an explicit --type real stays real.
	componentType := opts.Type
	if componentType == "" {
		componentType = componentTypeReal
		if opts.Abstract {
			componentType = componentTypeAll
		}
	}
	if componentType != componentTypeAll {
		filters = append(filters, filter.NewColumnFilter("component_type", componentType))
	}

	// Enabled filter (tri-state: nil = all, true = enabled only, false = disabled only).
	if opts.Enabled != nil {
		filters = append(filters, filter.NewBoolFilter("enabled", opts.Enabled))
	}

	// Locked filter (tri-state: nil = all, true = locked only, false = unlocked only).
	if opts.Locked != nil {
		filters = append(filters, filter.NewBoolFilter("locked", opts.Locked))
	}

	// Tags/labels row filters (any-match / all-match). Skipped with the
	// closure preview: the closure membership already selected the rows, and
	// closure members must not be re-pruned by the selectors that seeded them.
	if opts.IncludeDependencies == 0 && opts.IncludeDependents == 0 {
		if len(opts.Tags) > 0 {
			filters = append(filters, filter.NewTagFilter("tags", opts.Tags))
		}
		labels, err := tags.ParseLabelsFlag(opts.LabelsRaw)
		if err != nil {
			return nil, err
		}
		if len(labels) > 0 {
			filters = append(filters, filter.NewLabelFilter("labels", labels))
		}
	}

	return filters, nil
}

// resolveComponentsEvalSections computes the evaluation-scope filter (see
// column.RequiredSections/e.ExecuteDescribeStacksWithEvalSections) for the column set this
// invocation will actually render, resolved from the same flag + atmos.yaml merge
// getComponentColumns uses. `metadata` is unconditionally folded in: extract.UniqueComponents
// always reads it (enabled/locked/type/tags/labels/status derive from it, and abstract-component
// filtering depends on metadata.type), independent of which columns are displayed — see
// enrichUniqueComponentMetadata in pkg/list/extract/components.go. Returns nil (full eager
// evaluation, the historical behavior) whenever RequiredSections can't statically prove which
// sections are safe to skip.
func resolveComponentsEvalSections(atmosConfig *schema.AtmosConfiguration, opts *ComponentsOptions) []string {
	defer perf.Track(nil, "list.components.resolveComponentsEvalSections")()

	columns := getComponentColumns(atmosConfig, opts.Columns)
	sections, ok := column.RequiredSections(columns)
	if !ok {
		return nil
	}
	return column.EnsureSection(sections, "metadata")
}

// getComponentColumns returns column configuration for unique components listing.
func getComponentColumns(atmosConfig *schema.AtmosConfiguration, columnsFlag []string) []column.Config {
	defer perf.Track(nil, "list.components.getComponentColumns")()

	// If --columns flag is provided, parse it and return.
	if len(columnsFlag) > 0 {
		return parseColumnsFlag(columnsFlag)
	}

	// Check new config path: list.components.columns.
	if len(atmosConfig.List.Components.Columns) > 0 {
		var configs []column.Config
		for _, col := range atmosConfig.List.Components.Columns {
			configs = append(configs, column.Config{
				Name:  col.Name,
				Value: col.Value,
				Width: col.Width,
			})
		}
		return configs
	}

	// Default columns: show unique component information.
	// Note: Stack is not included because this lists unique components, not instances.
	// Note: We intentionally do NOT fall back to components.list.columns here because
	// that configuration is designed for instances (per-stack data), not unique components.
	return []column.Config{
		{Name: "Component", Value: "{{ .component }}"},
		{Name: "Type", Value: "{{ .type }}"},
		{Name: "Stacks", Value: "{{ .stack_count }}"},
	}
}

// buildComponentSorters creates sorters from sort specification.
func buildComponentSorters(sortSpec string) ([]*listSort.Sorter, error) {
	defer perf.Track(nil, "list.components.buildComponentSorters")()

	if sortSpec == "" {
		// Default sort: by component name ascending for deterministic output.
		return []*listSort.Sorter{
			listSort.NewSorter("Component", listSort.Ascending),
		}, nil
	}

	return listSort.ParseSortSpec(sortSpec)
}

// parseColumnsFlag parses column specifications from CLI flag.
// Supports two formats:
//   - Simple field name: "component" → Name: "component", Value: "{{ .component }}"
//   - Named column with template: "Name=template" → Name: "Name", Value: "template"
//
// Examples:
//
//	--columns component,stack,type
//	--columns "Component={{ .component }},Stack={{ .stack }}"
//	--columns component --columns stack
func parseColumnsFlag(columnsFlag []string) []column.Config {
	defer perf.Track(nil, "list.components.parseColumnsFlag")()

	var configs []column.Config

	for _, spec := range columnsFlag {
		cfg := parseColumnSpec(spec)
		if cfg.Name != "" {
			configs = append(configs, cfg)
		}
	}

	return configs
}

// parseColumnSpec parses a single column specification.
// Format: "name" or "Name=template".
func parseColumnSpec(spec string) column.Config {
	defer perf.Track(nil, "list.components.parseColumnSpec")()

	spec = strings.TrimSpace(spec)
	if spec == "" {
		return column.Config{}
	}

	// Check for Name=template format.
	if idx := strings.Index(spec, "="); idx > 0 {
		name := strings.TrimSpace(spec[:idx])
		value := strings.TrimSpace(spec[idx+1:])

		// If value doesn't contain template syntax, wrap it.
		if !strings.Contains(value, "{{") {
			value = "{{ ." + value + " }}"
		}

		return column.Config{
			Name:  name,
			Value: value,
		}
	}

	// Simple field name: auto-generate template.
	// Use title case for display name.
	name := strings.Title(spec) //nolint:staticcheck // strings.Title is deprecated but works for simple ASCII column names
	value := "{{ ." + spec + " }}"

	return column.Config{
		Name:  name,
		Value: value,
	}
}
