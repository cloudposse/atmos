package list

import (
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/list/dependencies"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// Flag names.
	flagColumns     = "columns"
	flagSkip        = "skip"
	flagFormat      = "format"
	flagIncludeKind = "include-kind"
	flagTags        = "tags"
	flagLabels      = "labels"

	// Viper keys for the tags and labels selectors. These are deliberately namespaced: a bare
	// "tags" or "labels" key is resolved by Viper's AutomaticEnv() from ATMOS_TAGS / ATMOS_LABELS,
	// which belong to the terraform family and must not narrow list commands.
	tagsViperKey   = "list.tags"
	labelsViperKey = "list.labels"

	// The vendor tags key is separate from tagsViperKey: Viper checks every environment variable bound
	// to a key, so sharing "list.tags" would let ATMOS_VENDOR_TAGS narrow the component-metadata list
	// commands and ATMOS_COMPONENT_TAGS narrow `list vendor`.
	vendorTagsViperKey = "list.vendor.tags"

	// Environment variables.
	envListColumns = "ATMOS_LIST_COLUMNS"

	// Flag descriptions.
	descColumns = "Columns to display (comma-separated, overrides atmos.yaml)"
)

// Named wrapper functions for list command flags.
// Follow With* naming convention from pkg/flags/ API.
// Each function appends flag options to the provided slice.
//
// Design principles:
// - One function per flag (granular composition)
// - Consistent naming: With{FlagName}Flag
// - Reusable across multiple list commands
// - Each command chooses only the flags it needs
// - Single source of truth for flag configuration

// WithFormatFlag adds output format flag with environment variable support.
// Used by: components, stacks, workflows, vendor, values, vars, metadata, settings, instances.
func WithFormatFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithFormatFlag")()

	*options = append(
		*options,
		flags.WithStringFlag(flagFormat, "f", "", "Output format: table, json, yaml, csv, tsv, tree, matrix"),
		flags.WithEnvVars(flagFormat, "ATMOS_LIST_FORMAT"),
		flags.WithValidValues(flagFormat, "table", "json", "yaml", "csv", "tsv", "tree", "matrix"),
	)
}

// WithDependenciesFormatFlag adds the output format flag for the dependencies
// command, which supports tree (default), json, yaml, and levels.
// Uses ATMOS_LIST_DEPENDENCIES_FORMAT (not ATMOS_LIST_FORMAT) so that users
// who export ATMOS_LIST_FORMAT=table/csv/matrix for other list verbs are not
// affected; the dependencies subcommand rejects those values.
// Used by: dependencies.
func WithDependenciesFormatFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithDependenciesFormatFlag")()

	*options = append(
		*options,
		flags.WithStringFlag(flagFormat, "f", "", "Output format: tree (default), json, yaml, levels"),
		flags.WithEnvVars(flagFormat, "ATMOS_LIST_DEPENDENCIES_FORMAT"),
		flags.WithValidValues(flagFormat, "tree", "json", "yaml", dependencies.FormatLevels),
	)
}

// WithIncludeKindFlag identifies the component kind in structured dependency output.
func WithIncludeKindFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithIncludeKindFlag")()
	*options = append(
		*options,
		flags.WithBoolFlag(flagIncludeKind, "", false, "Include the component kind in JSON and YAML dependency references"),
		flags.WithEnvVars(flagIncludeKind, "ATMOS_LIST_DEPENDENCIES_INCLUDE_KIND"),
	)
}

// WithDirectionFlag adds the dependency direction flag.
// Used by: dependencies.
func WithDirectionFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithDirectionFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("direction", "d", "both", "Dependency direction to show: both, forward (what it depends on), or reverse (what depends on it)"),
		flags.WithEnvVars("direction", "ATMOS_LIST_DIRECTION"),
		flags.WithValidValues("direction", "both", "forward", "reverse"),
	)
}

// WithOutputFileFlag adds output file flag for writing results in key=value format (for $GITHUB_OUTPUT).
// Used by: instances (with --format=matrix).
func WithOutputFileFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithOutputFileFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("output-file", "o", "", "Write output to file in key=value format (for $GITHUB_OUTPUT)"),
		flags.WithEnvVars("output-file", "ATMOS_LIST_OUTPUT_FILE"),
	)
}

// WithDelimiterFlag adds CSV/TSV delimiter flag.
// Used by: workflows, vendor, values, vars, metadata, settings, instances.
func WithDelimiterFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithDelimiterFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("delimiter", "", "", "Delimiter for CSV/TSV output"),
		flags.WithEnvVars("delimiter", "ATMOS_LIST_DELIMITER"),
	)
}

// WithInstancesColumnsFlag adds column selection flag for list instances command.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: instances.
func WithInstancesColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithInstancesColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithMetadataColumnsFlag adds column selection flag for list metadata and components commands.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: metadata, components.
func WithMetadataColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithMetadataColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithComponentsColumnsFlag adds column selection flag for list components command.
// Components command uses the same columns as metadata.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: components.
func WithComponentsColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithComponentsColumnsFlag")()

	// Components share metadata columns.
	WithMetadataColumnsFlag(options)
}

// WithStacksColumnsFlag adds column selection flag for list stacks command.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: stacks.
func WithStacksColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithStacksColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithWorkflowsColumnsFlag adds column selection flag for list workflows command.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: workflows.
func WithWorkflowsColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithWorkflowsColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithVendorColumnsFlag adds column selection flag for list vendor command.
// Tab completion is registered via RegisterFlagCompletionFunc in the command init.
// Used by: vendor.
func WithVendorColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithVendorColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithStackFlag adds stack filter flag for filtering by stack pattern (glob).
// Used by: components, vendor, values, vars, metadata, settings, instances.
func WithStackFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithStackFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("stack", "s", "", "Filter by stack pattern (glob, e.g., 'plat-*-prod')"),
		flags.WithEnvVars("stack", "ATMOS_STACK"),
	)
}

// WithFilterFlag adds YQ filter expression flag with environment variable support.
// Used by: components, vendor, instances.
func WithFilterFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithFilterFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("filter", "", "", "Filter expression using YQ syntax"),
		flags.WithEnvVars("filter", "ATMOS_LIST_FILTER"),
	)
}

// WithSortFlag adds sort specification flag with environment variable support.
// Format: "column1:asc,column2:desc".
// Used by: components, stacks, workflows, vendor, instances.
func WithSortFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithSortFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("sort", "", "", "Sort by column:order (e.g., 'stack:asc,component:desc')"),
		flags.WithEnvVars("sort", "ATMOS_LIST_SORT"),
	)
}

// WithEnabledFlag adds enabled filter flag for filtering by enabled status.
// Nil value = all, true = enabled only, false = disabled only.
// Used by: components.
func WithEnabledFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithEnabledFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("enabled", "", false, "Filter by enabled status (omit for all, --enabled=true for enabled only)"),
		flags.WithEnvVars("enabled", "ATMOS_COMPONENT_ENABLED"),
	)
}

// WithLockedFlag adds locked filter flag for filtering by locked status.
// Nil value = all, true = locked only, false = unlocked only.
// Used by: components.
func WithLockedFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithLockedFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("locked", "", false, "Filter by locked status (omit for all, --locked=true for locked only)"),
		flags.WithEnvVars("locked", "ATMOS_COMPONENT_LOCKED"),
	)
}

// WithTypeFlag adds component type filter flag with environment variable support.
// Valid values: "real", "abstract", "all".
// Used by: components.
func WithTypeFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithTypeFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("type", "t", "real", "Component type: real, abstract, all"),
		flags.WithEnvVars("type", "ATMOS_COMPONENT_TYPE"),
		flags.WithValidValues("type", "real", "abstract", "all"),
	)
}

// WithTagsFlag adds a tags filter flag (comma-separated, matches any).
// Used by: components.
func WithTagsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithTagsFlag")()

	*options = append(
		*options,
		flags.WithStringFlag(flagTags, "", "", "Filter by tags (comma-separated, matches any): --tags=production,tier-1"),
		flags.WithEnvVars(flagTags, "ATMOS_COMPONENT_TAGS"),
		flags.WithViperKey(flagTags, tagsViperKey),
	)
}

// WithVendorTagsFlag adds a tags filter flag for vendor manifest tags.
// Vendor tags come from `tags:` entries on vendor manifest sources
// (vendor.yaml), not from component `metadata.tags`, so the env var is
// deliberately distinct from ATMOS_COMPONENT_TAGS — sharing it would make a
// component-metadata filter exported for other list commands silently filter
// vendor listings by an unrelated concept.
// Used by: vendor.
func WithVendorTagsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithVendorTagsFlag")()

	*options = append(
		*options,
		flags.WithStringFlag(flagTags, "", "", "Filter by vendor manifest tags (comma-separated, matches any): --tags=networking,storage"),
		flags.WithEnvVars(flagTags, "ATMOS_VENDOR_TAGS"),
		flags.WithViperKey(flagTags, vendorTagsViperKey),
	)
}

// WithLabelsFlag adds a labels filter flag (comma-separated key=value or key:value pairs, matches all).
// Used by: components.
func WithLabelsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithLabelsFlag")()

	*options = append(
		*options,
		flags.WithStringArrayFlag(flagLabels, "", nil, "Filter by labels (comma-separated key=value or key:value pairs within an occurrence, and/or repeated, matches all): --labels=cost-center=platform,compliance=sox or --labels cost-center=platform --labels compliance=sox"),
		flags.WithEnvVars(flagLabels, "ATMOS_COMPONENT_LABELS"),
		flags.WithViperKey(flagLabels, labelsViperKey),
	)
}

// WithComponentFlag adds component filter flag for filtering stacks by component.
// Used by: stacks.
func WithComponentFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithComponentFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("component", "c", "", "Filter stacks by component name"),
		flags.WithEnvVars("component", "ATMOS_COMPONENT"),
	)
}

// WithFileFlag adds workflow file filter flag.
// Used by: workflows.
func WithFileFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithFileFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("file", "", "", "Filter workflows by file path"),
		flags.WithEnvVars("file", "ATMOS_WORKFLOW_FILE"),
	)
}

// WithMaxColumnsFlag adds max columns limit flag for values/metadata/settings.
// Used by: values, vars, metadata, settings.
func WithMaxColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithMaxColumnsFlag")()

	*options = append(
		*options,
		flags.WithIntFlag("max-columns", "", 0, "Maximum number of columns to display (0 = no limit)"),
		flags.WithEnvVars("max-columns", "ATMOS_LIST_MAX_COLUMNS"),
	)
}

// WithQueryFlag adds YQ query expression flag for filtering values.
// Used by: values, vars, metadata, settings.
func WithQueryFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithQueryFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("query", "q", "", "YQ expression to filter values (e.g., '.vars.region')"),
		flags.WithEnvVars("query", "ATMOS_LIST_QUERY"),
	)
}

// WithAbstractFlag adds abstract component inclusion flag.
// Used by: values, vars.
func WithAbstractFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithAbstractFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("abstract", "", false, "Include abstract components in output"),
		flags.WithEnvVars("abstract", "ATMOS_ABSTRACT"),
	)
}

// WithProcessTemplatesFlag adds the --process-templates flag that controls Go
// template processing of stack manifests. Go template functions include
// `atmos.Component(...)` (see internal/exec/template_funcs.go). Default: true
// for parity with `describe affected` / `describe stacks` / `describe component`.
func WithProcessTemplatesFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithProcessTemplatesFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("process-templates", "", true, "Enable/disable Go template processing in Atmos stack manifests when executing the command"),
		flags.WithEnvVars("process-templates", "ATMOS_PROCESS_TEMPLATES"),
	)
}

// WithProcessFunctionsFlag adds the --process-functions flag that controls
// YAML function evaluation (e.g. `!terraform.state`, `!terraform.output`,
// `!store`, `!aws.*`). This is distinct from Go template functions like
// `atmos.Component(...)`, which are controlled by --process-templates.
// Default: true for parity with `describe affected` / `describe stacks` /
// `describe component`.
func WithProcessFunctionsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithProcessFunctionsFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("process-functions", "", true, "Enable/disable YAML functions processing in Atmos stack manifests when executing the command"),
		flags.WithEnvVars("process-functions", "ATMOS_PROCESS_FUNCTIONS"),
	)
}

// WithErrorModeFlag adds the --error-mode flag controlling how recoverable YAML-function
// failures (e.g. a Terraform backend that has not been provisioned yet) are handled during
// processing. Named to match this codebase's existing --failure-mode convention (see
// cmd/terraform/{plan,apply,destroy,deploy}.go) rather than introducing a second
// "-mode"-suffixed flag naming style.
//
//	warn (default): substitute (computed) for the unresolved value, and print one summary
//	    warning at the end of the command if anything was degraded.
//	silent: same substitution as warn, but no summary warning is printed. Full detail is
//	    still available via --logs-level=Debug in either mode.
//	strict: fail immediately, matching this feature's original (pre-default-flip) behavior.
//
// The Go-level default is intentionally "" (not "warn"): an unset flag/env value must be
// distinguishable from an explicit choice so exec.ResolveErrorMode can fall back to
// atmos.yaml's `list.error_mode` before finally defaulting to "warn". Callers must call
// exec.ResolveErrorMode(v.GetString("error-mode"), atmosConfig.List.ErrorMode) after loading
// atmosConfig.
//
// Used by: stacks, components, settings.
func WithErrorModeFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithErrorModeFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("error-mode", "", "", "How to handle recoverable errors (e.g. a Terraform backend not yet provisioned): warn (degrade + summary, default), silent (degrade, no summary), or strict (fail immediately). Defaults to atmos.yaml's list.error_mode, or warn"),
		flags.WithEnvVars("error-mode", "ATMOS_LIST_ERROR_MODE"),
		flags.WithValidValues("error-mode", "strict", "warn", "silent"),
	)
}

// WithUploadFlag adds upload to Pro API flag.
// Used by: instances.
func WithUploadFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithUploadFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("upload", "", false, "Upload instances to Atmos Pro API"),
		flags.WithEnvVars("upload", "ATMOS_UPLOAD"),
	)
}

// WithProvenanceFlag adds provenance display flag for tree format.
// Used by: instances, stacks.
func WithProvenanceFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithProvenanceFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("provenance", "", false, "Show import provenance (only works with --format=tree)"),
		flags.WithEnvVars("provenance", "ATMOS_PROVENANCE"),
	)
}

// WithAffectedColumnsFlag adds column selection flag for list affected command.
// Used by: affected.
func WithAffectedColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithAffectedColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithAliasesColumnsFlag adds column selection flag for list aliases command.
// Used by: aliases.
func WithAliasesColumnsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithAliasesColumnsFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagColumns, "", []string{}, descColumns),
		flags.WithEnvVars(flagColumns, envListColumns),
	)
}

// WithRefFlag adds git reference flag for comparing branches.
// Used by: affected.
func WithRefFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithRefFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("ref", "", "", "Git reference with which to compare the current branch"),
		flags.WithEnvVars("ref", "ATMOS_AFFECTED_REF"),
	)
}

// WithSHAFlag adds git commit SHA flag for comparing branches.
// Used by: affected.
func WithSHAFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithSHAFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("sha", "", "", "Git commit SHA with which to compare the current branch"),
		flags.WithEnvVars("sha", "ATMOS_AFFECTED_SHA"),
	)
}

// WithRepoPathFlag adds repository path flag for comparing with a cloned repo.
// Used by: affected.
func WithRepoPathFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithRepoPathFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("repo-path", "", "", "Filesystem path to the already cloned target repository"),
		flags.WithEnvVars("repo-path", "ATMOS_AFFECTED_REPO_PATH"),
	)
}

// WithSSHKeyFlag adds SSH key path flag for cloning private repos.
// Used by: affected.
func WithSSHKeyFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithSSHKeyFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("ssh-key", "", "", "Path to PEM-encoded private key to clone private repos using SSH"),
		flags.WithEnvVars("ssh-key", "ATMOS_AFFECTED_SSH_KEY"),
	)
}

// WithSSHKeyPasswordFlag adds SSH key password flag.
// Used by: affected.
func WithSSHKeyPasswordFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithSSHKeyPasswordFlag")()

	*options = append(
		*options,
		flags.WithStringFlag("ssh-key-password", "", "", "Encryption password for the PEM-encoded private key"),
		flags.WithEnvVars("ssh-key-password", "ATMOS_AFFECTED_SSH_KEY_PASSWORD"),
	)
}

// WithCloneTargetRefFlag adds clone target ref flag.
// Used by: affected.
func WithCloneTargetRefFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithCloneTargetRefFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("clone-target-ref", "", false, "Clone the target reference instead of checking it out"),
		flags.WithEnvVars("clone-target-ref", "ATMOS_AFFECTED_CLONE_TARGET_REF"),
	)
}

// WithIncludeDependentsFlag adds include dependents flag.
// Used by: affected.
func WithIncludeDependentsFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithIncludeDependentsFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("include-dependents", "", false, "Include dependent components and stacks"),
		flags.WithEnvVars("include-dependents", "ATMOS_AFFECTED_INCLUDE_DEPENDENTS"),
	)
}

// WithClosureFlags adds the depth-carrying dependency-closure preview flags
// (--include-dependencies/--include-dependents: bare = unlimited, =N bounds
// the expansion), matching the terraform bulk commands so a list command can
// preview the exact selection a bulk run would execute.
// Used by: components, stacks, instances.
func WithClosureFlags(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithClosureFlags")()

	*options = append(
		*options,
		flags.WithStringFlag(flags.FlagIncludeDependencies, "", "", "Also include everything the selected components depend on (their prerequisites). Optionally bound the expansion: --include-dependencies=N"),
		flags.WithEnvVars(flags.FlagIncludeDependencies, "ATMOS_INCLUDE_DEPENDENCIES"),
		flags.WithNoOptDefValNoSpaceValue(flags.FlagIncludeDependencies, flags.ClosureDepthUnlimited),
		flags.WithStringFlag(flags.FlagIncludeDependents, "", "", "Also include everything that depends on the selected components. Optionally bound the expansion: --include-dependents=N"),
		flags.WithEnvVars(flags.FlagIncludeDependents, "ATMOS_INCLUDE_DEPENDENTS"),
		flags.WithNoOptDefValNoSpaceValue(flags.FlagIncludeDependents, flags.ClosureDepthUnlimited),
	)
}

// parseListClosureOptions parses the depth-carrying closure preview flags
// registered by WithClosureFlags into their internal encoding (0 = off,
// -1 = unlimited, N>0 = N levels).
func parseListClosureOptions(v *viper.Viper, includeDependencies, includeDependents *int) error {
	defer perf.Track(nil, "list.parseListClosureOptions")()

	var err error
	if *includeDependencies, err = flags.ParseClosureDepth(flags.FlagIncludeDependencies, v.GetString(flags.FlagIncludeDependencies)); err != nil {
		return err
	}
	*includeDependents, err = flags.ParseClosureDepth(flags.FlagIncludeDependents, v.GetString(flags.FlagIncludeDependents))
	return err
}

// WithExcludeLockedFlag adds exclude locked components flag.
// Used by: affected.
func WithExcludeLockedFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithExcludeLockedFlag")()

	*options = append(
		*options,
		flags.WithBoolFlag("exclude-locked", "", false, "Exclude locked components (metadata.locked: true)"),
		flags.WithEnvVars("exclude-locked", "ATMOS_AFFECTED_EXCLUDE_LOCKED"),
	)
}

// WithSkipFlag adds skip YAML functions flag.
// Used by: instances, components, metadata, sources, stacks.
func WithSkipFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithSkipFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagSkip, "", nil, "Skip executing a YAML function in the Atmos stack manifests when executing the command"),
		flags.WithEnvVars(flagSkip, "ATMOS_SKIP"),
	)
}

// WithAffectedSkipFlag adds skip YAML functions flag for list affected.
// ATMOS_AFFECTED_SKIP is preserved as a backward-compatible alias for `list affected`.
func WithAffectedSkipFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithAffectedSkipFlag")()

	*options = append(
		*options,
		flags.WithStringSliceFlag(flagSkip, "", nil, "Skip executing a YAML function in the Atmos stack manifests when executing the command"),
		flags.WithEnvVars(flagSkip, "ATMOS_SKIP", "ATMOS_AFFECTED_SKIP"),
	)
}

// NewListParser creates a StandardParser with specified flag builders.
// Each command composes only the flags it needs by passing the appropriate With* functions.
//
// Example:
//
//	parser := NewListParser(
//	    WithFormatFlag,
//	    WithColumnsFlag,
//	    WithStackFlag,
//	)
func NewListParser(builders ...func(*[]flags.Option)) *flags.StandardParser {
	defer perf.Track(nil, "list.NewListParser")()

	options := []flags.Option{}

	// Apply each builder function to compose the flag set
	for _, builder := range builders {
		builder(&options)
	}

	return flags.NewStandardParser(options...)
}
