package exec

import (
	"errors"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/cloudposse/atmos/internal/tui/templates/term"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/proexec"
	"github.com/cloudposse/atmos/pkg/schema"
)

// affectedLabelsSource names both places a describe affected --labels value can come from,
// for error messages that cannot tell which one supplied it.
const affectedLabelsSource = "--labels (or ATMOS_LABELS)"

var ErrRepoPathConflict = errors.New("if the '--repo-path' flag is specified, the '--base', '--ref', '--sha', '--ssh-key' and '--ssh-key-password' flags can't be used")

type DescribeAffectedExecCreator func(atmosConfig *schema.AtmosConfiguration) DescribeAffectedExec

type DescribeAffectedCmdArgs component.DescribeAffectedCmdArgs

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_$GOFILE -package=$GOPACKAGE
type DescribeAffectedExec interface {
	Execute(*DescribeAffectedCmdArgs) error
}

type describeAffectedExec struct {
	atmosConfig                               *schema.AtmosConfiguration
	executeDescribeAffectedWithTargetRepoPath func(
		atmosConfig *schema.AtmosConfiguration,
		targetRefPath string,
		includeSpaceliftAdminStacks bool,
		includeSettings bool,
		stack string,
		processTemplates bool,
		processYamlFunctions bool,
		skip []string,
		filter AffectedFilter,
		authManager auth.AuthManager,
		authDisabled bool,
		errOptions DescribeStacksErrorOptions,
	) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error)
	executeDescribeAffectedWithTargetRefClone func(
		atmosConfig *schema.AtmosConfiguration,
		ref string,
		sha string,
		sshKeyPath string,
		sshKeyPassword string,
		includeSpaceliftAdminStacks bool,
		includeSettings bool,
		stack string,
		processTemplates bool,
		processYamlFunctions bool,
		skip []string,
		filter AffectedFilter,
		authManager auth.AuthManager,
		authDisabled bool,
		errOptions DescribeStacksErrorOptions,
	) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error)
	executeDescribeAffectedWithTargetRefCheckout func(
		atmosConfig *schema.AtmosConfiguration,
		ref string,
		sha string,
		targetBranch string,
		includeSpaceliftAdminStacks bool,
		includeSettings bool,
		stack string,
		processTemplates bool,
		processYamlFunctions bool,
		skip []string,
		filter AffectedFilter,
		authManager auth.AuthManager,
		authDisabled bool,
		errOptions DescribeStacksErrorOptions,
	) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error)
	addDependentsToAffected func(
		atmosConfig *schema.AtmosConfiguration,
		affected *[]schema.Affected,
		includeSettings bool,
		processTemplates bool,
		processYamlFunctions bool,
		skip []string,
		onlyInStack string,
		authManager auth.AuthManager,
		authDisabled bool,
		errOptions DescribeStacksErrorOptions,
	) error
	// addDependentsToAffectedWithFilter is used instead of addDependentsToAffected when the `--tags` /
	// `--labels` selectors are set, because it records each dependent's metadata for the pruning step.
	addDependentsToAffectedWithFilter func(
		atmosConfig *schema.AtmosConfiguration,
		affected *[]schema.Affected,
		opts *dependentsOptions,
	) error
	printOrWriteToFile func(
		atmosConfig *schema.AtmosConfiguration,
		format string,
		file string,
		data any,
	) error
	IsTTYSupportForStdout func() bool
	pageCreator           pager.PageCreator
}

// NewDescribeAffectedExec creates a new `describe affected` executor.
func NewDescribeAffectedExec(
	atmosConfig *schema.AtmosConfiguration,
) DescribeAffectedExec {
	defer perf.Track(atmosConfig, "exec.NewDescribeAffectedExec")()

	return &describeAffectedExec{
		atmosConfig: atmosConfig,
		executeDescribeAffectedWithTargetRepoPath:    ExecuteDescribeAffectedWithTargetRepoPathWithOptions,
		executeDescribeAffectedWithTargetRefClone:    ExecuteDescribeAffectedWithTargetRefCloneWithOptions,
		executeDescribeAffectedWithTargetRefCheckout: ExecuteDescribeAffectedWithTargetRefCheckoutWithOptions,
		addDependentsToAffected:                      addDependentsToAffected,
		addDependentsToAffectedWithFilter:            addDependentsToAffectedWithFilter,
		printOrWriteToFile:                           printOrWriteToFile,
		IsTTYSupportForStdout:                        term.IsTTYSupportForStdout,
		pageCreator:                                  pager.New(),
	}
}

// Execute executes `describe affected` command. It reports an execution
// record to Atmos Pro synchronously (warn-and-continue on failure) before
// returning, per the synchronous allowlist (terraform plan/apply, describe
// affected). The record's structured Data carries the same per-stack data
// already reported to the existing POST /api/v1/affected-stacks upload, as
// {"version": 1, "stacks": [...]} — unconditionally, not gated on --upload,
// since the affected list is already computed for every invocation
// (FR-006b, research.md Decision 22).
func (d *describeAffectedExec) Execute(a *DescribeAffectedCmdArgs) error {
	affected, commits, err := d.executeInner(a)

	// describe affected has no numeric "exit code" the way a shell command
	// does; 0/1 mirrors the success/failure convention used elsewhere in this
	// feature (e.g. internal/exec/terraform.go's captureExecMetadataSync).
	exitCode := 0
	if err != nil {
		exitCode = 1
	}
	// Flags MUST be sourced from the invoking Cobra command's own record of
	// explicitly-set flags, matching internal/exec/terraform.go's
	// captureExecMetadataSync (research.md Decision 14).
	flags := proexec.FlagsFromCommand(a.Cmd)

	in := &proexec.ExecRecordInput{
		Command:  "describe affected",
		Flags:    flags,
		ExitCode: exitCode,
		Data:     describeAffectedData(commits, affected),
	}
	if syncErr := proexec.CaptureSync(a.CLIConfig, in); syncErr != nil {
		log.Debug("Exec-metadata sync capture returned an error.", "error", syncErr)
	}

	return err
}

// executeInner contains the original `describe affected` execution logic. It
// returns the computed affected list alongside its error so Execute can
// attach it to the execution record's structured Data (FR-006b, research.md
// Decision 22) — the same slice already used for rendering/upload below, no
// second computation.
func (d *describeAffectedExec) executeInner(a *DescribeAffectedCmdArgs) ([]schema.Affected, affectedCommits, error) {
	defer perf.Track(nil, "exec.Execute")()

	// Built once and reused across every describe-stacks call this command makes (HEAD,
	// BASE, and any dependents resolution) so the end-of-command summary reports one
	// combined count instead of one per call site.
	errOptions, collector := ErrorOptionsFromMode(a.ErrorMode)

	resolution, err := d.resolveAffectedStacks(a, &errOptions)
	if err != nil {
		// The command still fails, but a base that is unavailable after the fetch fallback leaves the
		// head known, so the execution record can carry it with an empty base_sha.
		return nil, affectedCommitsOnResolveError(a.HeadSHAOverride, err, localRepoHead), err
	}
	affected := resolution.Affected
	commits := affectedCommitsFrom(a.HeadSHAOverride, resolution.HeadHead, resolution.BaseHead)

	// Add dependent components and stacks for each affected component, then apply the
	// `--tags` / `--labels` selectors to them and, with `--flatten`, lift them into the top-level list.
	if len(affected) > 0 && a.IncludeDependents {
		err = finalizeAffectedDependents(a.CLIConfig, &affected, &AffectedDependentsOptions{
			IncludeSettings:      a.IncludeSettings,
			ProcessTemplates:     a.ProcessTemplates,
			ProcessYamlFunctions: a.ProcessYamlFunctions,
			Skip:                 a.Skip,
			OnlyInStack:          a.Stack,
			AuthManager:          a.AuthManager,
			AuthDisabled:         a.AuthDisabled,
			ErrOptions:           errOptions,
			Filter:               a.affectedFilter(),
			Flatten:              a.Flatten,
		}, dependentsResolvers{plain: d.addDependentsToAffected, withFilter: d.addDependentsToAffectedWithFilter})
		if err != nil {
			return nil, commits, err
		}
	}

	// Strip unnecessary fields when uploading to Atmos Pro to reduce payload size
	// and stay within serverless function payload limits.
	if a.Upload {
		affected = StripAffectedForUpload(affected)
	}

	if err := d.view(a, resolution.RepoURL, resolution.HeadHead, resolution.BaseHead, affected); err != nil {
		return nil, commits, err
	}

	PrintErrorModeSummary(a.ErrorMode, collector)
	return affected, commits, nil
}

// AffectedDependentsOptions configures FinalizeAffectedDependents.
type AffectedDependentsOptions struct {
	IncludeSettings      bool
	ProcessTemplates     bool
	ProcessYamlFunctions bool
	Skip                 []string
	OnlyInStack          string
	AuthManager          auth.AuthManager
	AuthDisabled         bool
	ErrOptions           DescribeStacksErrorOptions
	// Filter holds the `--tags` / `--labels` selectors. When it has selectors they are applied to the
	// affected list and its dependents after the dependents are resolved, so the affected list must have
	// been computed with the selectors deferred (AffectedFilter.DeferSelectors).
	Filter AffectedFilter
	// Flatten lifts every dependent into the top-level list as an entry with the reason "dependent".
	Flatten bool
}

// dependentsResolvers are the two ways to resolve dependents; they are injectable so tests can stub the
// stack resolution behind them.
type dependentsResolvers struct {
	plain      func(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, includeSettings, processTemplates, processYamlFunctions bool, skip []string, onlyInStack string, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) error
	withFilter func(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, opts *dependentsOptions) error
}

// FinalizeAffectedDependents resolves the (nested) dependents of every affected component and shapes the
// result: with `--tags` / `--labels` selectors it prunes the dependents by them, keeps only the matching
// top-level components, and promotes the matching dependents of a dropped component; with Flatten it then
// lifts all remaining dependents into the top-level list. It is the single path shared by
// `describe affected --include-dependents` and `list affected --include-dependents`.
func FinalizeAffectedDependents(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, opts *AffectedDependentsOptions) error {
	defer perf.Track(atmosConfig, "exec.FinalizeAffectedDependents")()

	return finalizeAffectedDependents(atmosConfig, affected, opts, dependentsResolvers{
		plain:      addDependentsToAffected,
		withFilter: addDependentsToAffectedWithFilter,
	})
}

// finalizeAffectedDependents is FinalizeAffectedDependents with injectable dependents resolution.
func finalizeAffectedDependents(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, opts *AffectedDependentsOptions, resolve dependentsResolvers) error {
	if len(*affected) == 0 {
		return nil
	}

	// With `--tags` / `--labels`, dependents are resolved together with their metadata so the nested lists and
	// the top-level list can be pruned by the same selectors. `--exclude-locked` with `--flatten` needs the
	// metadata too, to drop locked dependents when they are lifted. Otherwise the original path is used unchanged.
	if opts.Filter.hasSelectors() || (opts.Filter.ExcludeLocked && opts.Flatten) {
		depOpts := &dependentsOptions{
			IncludeSettings:      opts.IncludeSettings,
			ProcessTemplates:     opts.ProcessTemplates,
			ProcessYamlFunctions: opts.ProcessYamlFunctions,
			Skip:                 opts.Skip,
			OnlyInStack:          opts.OnlyInStack,
			AuthManager:          opts.AuthManager,
			AuthDisabled:         opts.AuthDisabled,
			ErrOptions:           opts.ErrOptions,
			Filter:               opts.Filter,
			RecordMetadata:       opts.Filter.ExcludeLocked && opts.Flatten,
		}
		if err := resolve.withFilter(atmosConfig, affected, depOpts); err != nil {
			return err
		}
		// Does nothing without selectors. The dependent metadata is kept until after flattening, so
		// `--exclude-locked` can still see which dependents are locked when they are lifted.
		*affected = applySelectorsToAffectedForestKeepMetadata(*affected, opts.Filter, depOpts.stacks)
	} else if err := resolve.plain(atmosConfig, affected, opts.IncludeSettings, opts.ProcessTemplates, opts.ProcessYamlFunctions, opts.Skip, opts.OnlyInStack, opts.AuthManager, opts.AuthDisabled, opts.ErrOptions); err != nil {
		return err
	}

	if opts.Flatten {
		*affected = flattenAffectedDependents(*affected, opts.Filter)
	}

	// The metadata recorded for selector matching and locked detection is transient and never part of the output.
	clearAffectedDependentMetadata(*affected)
	return nil
}
