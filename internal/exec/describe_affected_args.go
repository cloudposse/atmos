package exec

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci"
	cfg "github.com/cloudposse/atmos/pkg/config"
	flagsPkg "github.com/cloudposse/atmos/pkg/flags"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	"github.com/cloudposse/atmos/pkg/ui"
)

// ParseDescribeAffectedCliArgs parses the command-line arguments of the `atmos describe affected` command.
func ParseDescribeAffectedCliArgs(cmd *cobra.Command, args []string) (DescribeAffectedCmdArgs, error) {
	defer perf.Track(nil, "exec.ParseDescribeAffectedCliArgs")()

	// Native discovery runs during configuration initialization, so it must see the command's cancellation.
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	var atmosConfig schema.AtmosConfiguration
	if info, err := ProcessCommandLineArgs("", cmd, args, nil); err != nil {
		return DescribeAffectedCmdArgs{}, err
	} else if atmosConfig, err = cfg.InitCliConfigWithContext(ctx, info, true); err != nil {
		return DescribeAffectedCmdArgs{}, err
	}
	if err := ValidateStacks(&atmosConfig); err != nil {
		return DescribeAffectedCmdArgs{}, err
	}
	// Process flags
	flags := cmd.Flags()

	result := DescribeAffectedCmdArgs{
		CLIConfig: &atmosConfig,
		Cmd:       cmd,
	}
	SetDescribeAffectedFlagValueInCliArgs(flags, &result)

	// Resolve --error-mode: explicit flag/env value wins, else atmos.yaml's
	// describe.error_mode, else "warn".
	result.ErrorMode = ResolveErrorMode(result.ErrorMode, atmosConfig.Describe.ErrorMode)

	if err := validateDescribeAffectedArgs(&result); err != nil {
		return DescribeAffectedCmdArgs{}, err
	}

	return result, nil
}

// validateDescribeAffectedArgs checks the parsed `describe affected` arguments for values and
// combinations that cannot be honored, and normalizes the --tags / --labels / --flatten values.
func validateDescribeAffectedArgs(a *DescribeAffectedCmdArgs) error {
	if err := validateDescribeAffectedBasics(a); err != nil {
		return err
	}
	if err := resolveAffectedSelectors(a); err != nil {
		return err
	}
	return resolveAffectedFlatten(a)
}

// validateDescribeAffectedBasics checks the output format, the repo-path combination, and the error mode.
func validateDescribeAffectedBasics(a *DescribeAffectedCmdArgs) error {
	switch a.Format {
	case "yaml", "json", "matrix":
	default:
		return ErrInvalidFormat
	}
	if a.RepoPath != "" && hasGitComparisonFlags(a) {
		return ErrRepoPathConflict
	}
	switch a.ErrorMode {
	case "strict", "warn", "silent":
	default:
		return fmt.Errorf("%w: %q", ErrInvalidErrorMode, a.ErrorMode)
	}
	return nil
}

// hasGitComparisonFlags reports whether any flag that selects a Git comparison target was set,
// which cannot be combined with --repo-path.
func hasGitComparisonFlags(a *DescribeAffectedCmdArgs) bool {
	return a.Base != "" || a.Ref != "" || a.SHA != "" || a.SSHKeyPath != "" || a.SSHKeyPassword != ""
}

// resolveAffectedSelectors normalizes the --tags and --labels selectors and rejects combinations
// that cannot be honored. The Atmos Pro upload is intentionally unfiltered, so a selector alongside
// --upload would filter the printed output while silently uploading everything.
//
// A selector that came from an environment variable (ATMOS_TAGS / ATMOS_LABELS) is ambient rather
// than a request for this run, so with --upload it is dropped with a warning; only a selector typed
// on the command line is an error.
func resolveAffectedSelectors(a *DescribeAffectedCmdArgs) error {
	a.Tags = tags.ParseTagsFlag(strings.Join(a.Tags, ","))

	labels, err := tags.ParseLabelsFlagFrom(a.LabelsRaw, affectedLabelsSource)
	if err != nil {
		return err
	}
	a.Labels = labels

	if !a.Upload {
		return nil
	}

	if len(a.Tags) > 0 && a.TagsEnvVar != "" {
		ui.Warningf("Ignoring %s: --upload always uploads the unfiltered affected set", a.TagsEnvVar)
		a.Tags = nil
	}
	if len(a.Labels) > 0 && a.LabelsEnvVar != "" {
		ui.Warningf("Ignoring %s: --upload always uploads the unfiltered affected set", a.LabelsEnvVar)
		a.Labels = nil
		a.LabelsRaw = ""
	}

	if len(a.Tags) > 0 || len(a.Labels) > 0 {
		return errUtils.Build(fmt.Errorf("%w: --tags/--labels is not supported with --upload (the upload is always unfiltered)", errUtils.ErrInvalidFlag)).
			WithHint("Run `atmos describe affected --upload` without selectors, and apply --tags/--labels in a separate `describe affected` step for the matrix.").
			WithHint("To override selectors supplied through ATMOS_TAGS/ATMOS_LABELS for this run, pass --tags= --labels=.").
			Err()
	}
	return nil
}

// resolveAffectedFlatten rejects --flatten combinations that cannot be honored. Flattening lifts
// dependents into the top-level list, so it needs --include-dependents, and the Atmos Pro upload is
// always the unflattened affected set. Upload is checked first because it forces IncludeDependents on.
//
// A flatten request that came from ATMOS_DESCRIBE_AFFECTED_FLATTEN is ambient rather than a request
// for this run, so it is dropped with a warning instead of failing the command.
func resolveAffectedFlatten(a *DescribeAffectedCmdArgs) error {
	if !a.Flatten {
		return nil
	}

	switch {
	case a.Upload && a.FlattenEnvVar != "":
		ui.Warningf("Ignoring %s: --upload always uploads the unflattened affected set", a.FlattenEnvVar)
		a.Flatten = false
	case a.Upload:
		return errUtils.Build(fmt.Errorf("%w: --flatten is not supported with --upload (the upload is always the unflattened affected set)", errUtils.ErrInvalidFlag)).
			WithHint("Run `atmos describe affected --upload` without --flatten, and use --flatten in a separate `describe affected` step for the matrix.").
			Err()
	case !a.IncludeDependents && a.FlattenEnvVar != "":
		ui.Warningf("Ignoring %s: --flatten requires --include-dependents", a.FlattenEnvVar)
		a.Flatten = false
	case !a.IncludeDependents:
		return errUtils.Build(fmt.Errorf("%w: --flatten requires --include-dependents", errUtils.ErrInvalidFlag)).
			WithHint("Add --include-dependents so there are dependents to lift into the top-level list.").
			Err()
	}
	return nil
}

// affectedFilter builds the component filter applied while computing the affected set.
func (a *DescribeAffectedCmdArgs) affectedFilter() AffectedFilter {
	return AffectedFilter{ExcludeLocked: a.ExcludeLocked, Tags: a.Tags, Labels: a.Labels}
}

// findAffectedFilter builds the filter handed to the strategy that computes the affected set. With
// `--include-dependents` and `--tags` / `--labels`, the selectors are deferred: a component that fails
// them can still have matching dependents, which are only known once the dependents are resolved, so
// the selectors are applied afterward by applySelectorsToAffectedForest.
func (a *DescribeAffectedCmdArgs) findAffectedFilter() AffectedFilter {
	f := a.affectedFilter()
	f.DeferSelectors = a.IncludeDependents && f.hasSelectors()
	return f
}

// SetDescribeAffectedFlagValueInCliArgs sets the flag values in CLI arguments.
func SetDescribeAffectedFlagValueInCliArgs(flags *pflag.FlagSet, describe *DescribeAffectedCmdArgs) {
	defer perf.Track(nil, "exec.SetDescribeAffectedFlagValueInCliArgs")()

	// By default, process templates and YAML functions
	describe.ProcessTemplates = true
	describe.ProcessYamlFunctions = true

	readChangedDescribeAffectedFlags(flags, describe)
	finalizeDescribeAffectedArgs(flags, describe)
}

// describeAffectedFlagTargets maps each typed flag name to the field it populates.
func describeAffectedFlagTargets(describe *DescribeAffectedCmdArgs) map[string]any {
	return map[string]any{
		"base":                           &describe.Base,
		"ref":                            &describe.Ref,
		"sha":                            &describe.SHA,
		"repo-path":                      &describe.RepoPath,
		"ssh-key":                        &describe.SSHKeyPath,
		"ssh-key-password":               &describe.SSHKeyPassword,
		"include-spacelift-admin-stacks": &describe.IncludeSpaceliftAdminStacks,
		"include-settings":               &describe.IncludeSettings,
		"upload":                         &describe.Upload,
		"clone-target-ref":               &describe.CloneTargetRef,
		"process-templates":              &describe.ProcessTemplates,
		"process-functions":              &describe.ProcessYamlFunctions,
		"skip":                           &describe.Skip,
		"pager":                          &describe.CLIConfig.Settings.Terminal.Pager,
		"stack":                          &describe.Stack,
		"format":                         &describe.Format,
		"file":                           &describe.OutputFile,
		"output-file":                    &describe.GithubOutputFile,
		"query":                          &describe.Query,
		"verbose":                        &describe.Verbose,
		"exclude-locked":                 &describe.ExcludeLocked,
		"tags":                           &describe.Tags,
		"labels":                         &describe.LabelsRaw,
		"flatten":                        &describe.Flatten,
		"error-mode":                     &describe.ErrorMode,
	}
}

// readChangedDescribeAffectedFlags copies every explicitly-set flag into its field on describe.
func readChangedDescribeAffectedFlags(flags *pflag.FlagSet, describe *DescribeAffectedCmdArgs) {
	flagsKeyValue := describeAffectedFlagTargets(describe)

	var err error
	for k := range flagsKeyValue {
		if !flags.Changed(k) {
			continue
		}
		switch v := flagsKeyValue[k].(type) {
		case *string:
			*v, err = flags.GetString(k)
		case *bool:
			*v, err = flags.GetBool(k)
		case *[]string:
			*v, err = flags.GetStringSlice(k)
		default:
			er := fmt.Errorf("%w: unsupported type %T for flag %s", errUtils.ErrInvalidFlag, v, k)
			errUtils.CheckErrorPrintAndExit(er, "", "")
		}
		errUtils.CheckErrorPrintAndExit(err, "", "")
	}
	// --include-dependents is a plain bool on `atmos describe affected` but a
	// depth-carrying string flag on the terraform commands (bare = unlimited,
	// --include-dependents=N bounds the expansion), so it cannot go through the
	// typed map above — read it according to the flag type actually registered.
	if flags.Changed(flagsPkg.FlagIncludeDependents) {
		describe.IncludeDependents, err = includeDependentsFlagValue(flags)
		errUtils.CheckErrorPrintAndExit(err, "", "")
	}
}

// finalizeDescribeAffectedArgs derives the dependent values: the base ref/SHA, the CI-detected
// base or head, the upload defaults, and the env-var provenance of the selector flags.
func finalizeDescribeAffectedArgs(flags *pflag.FlagSet, describe *DescribeAffectedCmdArgs) {
	// Resolve --base flag: auto-detect ref vs SHA and populate the appropriate field.
	if describe.Base != "" {
		if ci.IsCommitSHA(describe.Base) {
			describe.SHA = describe.Base
		} else {
			describe.Ref = describe.Base
		}
	}

	// The PR head SHA is resolved from the CI event whether or not `ci.enabled` is set, so upload
	// correlation works for every invocation. `ci.enabled` still controls the Git setup and the base
	// selection: with it off, or with an explicit --base/--ref/--sha, only the head SHA is taken and the
	// caller's comparison base is left unchanged.
	ciEnabled := describe.CLIConfig != nil && describe.CLIConfig.CI.Enabled
	if ciEnabled {
		trustCIWorkspace()
	}
	resolveBaseFromCI(describe, !ciEnabled || describe.Ref != "" || describe.SHA != "")

	// When uploading, always include dependents and settings for all affected components.
	if describe.Upload {
		describe.IncludeDependents = true
		describe.IncludeSettings = true
	}
	if describe.Format == "" {
		describe.Format = "json"
	}

	// Record which values came from environment variables rather than the command line, so the
	// validation can warn about an ambient value instead of failing on it. The lookups are nil-safe
	// because not every command that reuses this reader registers these flags.
	describe.TagsEnvVar, _ = flagsPkg.FlagValueFromEnv(flags.Lookup("tags"))
	describe.LabelsEnvVar, _ = flagsPkg.FlagValueFromEnv(flags.Lookup("labels"))
	describe.FlattenEnvVar, _ = flagsPkg.FlagValueFromEnv(flags.Lookup("flatten"))
}

// includeDependentsFlagValue reads the include-dependents flag as a boolean
// regardless of how the owning command registered it: `atmos describe affected`
// uses a bool flag, while the terraform commands use a depth-carrying string
// flag where any enabled depth (unlimited or bounded) means "include them".
func includeDependentsFlagValue(flags *pflag.FlagSet) (bool, error) {
	flag := flags.Lookup(flagsPkg.FlagIncludeDependents)
	if flag == nil {
		return false, nil
	}
	if flag.Value.Type() == "bool" {
		return flags.GetBool(flagsPkg.FlagIncludeDependents)
	}
	value, err := flags.GetString(flagsPkg.FlagIncludeDependents)
	if err != nil {
		return false, err
	}
	depth, err := flagsPkg.ParseClosureDepth(flagsPkg.FlagIncludeDependents, value)
	if err != nil {
		return false, err
	}
	return depth != 0, nil
}

// trustCIWorkspace trusts the GitHub Actions workspace before any git operation the CI provider is
// about to run. Because the user has opted into CI auto-detect (`ci.enabled: true`), it is appropriate
// to mutate the runner's git config (via `EnsureGitSafeDirectory`) so that downstream git commands —
// `merge-base`, the targeted `git fetch` for shallow clones, and the checkout-classified merged-PR
// lookups (merge-commit parents, payload-anchor fetches) — do not fail with "dubious ownership in
// repository" inside GitHub Actions container jobs. The helper is a no-op outside GitHub Actions, so it
// does nothing when running locally.
func trustCIWorkspace() {
	if err := atmosgit.EnsureGitSafeDirectory(); err != nil {
		// Non-fatal: subsequent git commands will surface a clearer error
		// if this actually matters. We log so the cause is visible.
		log.Warn("Failed to configure git safe.directory for GitHub Actions workspace", "error", err)
	}
}

// resolveBaseFromCI resolves the comparison base and the PR head commit from the CI provider.
//
// When baseExplicit is true the comparison base is not taken from CI — either the caller already chose
// it or `ci.enabled` is off — so only the PR head SHA is recorded (HeadSHAOverride); Ref, SHA, event
// type and target branch are left untouched.
func resolveBaseFromCI(describe *DescribeAffectedCmdArgs, baseExplicit bool) {
	defer perf.Track(nil, "exec.resolveBaseFromCI")()

	p := ci.Detect()
	if p == nil {
		return
	}

	// With an explicit base only the head SHA is needed, so read the event metadata instead of
	// resolving a base (which can run git merge-base and fetches).
	if baseExplicit {
		meta, err := ci.LookupEventMetadata(p)
		if err != nil {
			log.Warn("Failed to read CI event metadata", "provider", p.Name(), "error", err)
			return
		}
		if meta != nil {
			describe.HeadSHAOverride = meta.HeadSHA
		}
		return
	}

	resolution, err := p.ResolveBase()
	if err != nil {
		log.Warn("Failed to auto-detect CI base", "provider", p.Name(), "error", err)
		return
	}
	if resolution == nil {
		return
	}

	describe.Ref = resolution.Ref
	describe.SHA = resolution.SHA
	describe.HeadSHAOverride = resolution.HeadSHA
	describe.CIEventType = resolution.EventType
	describe.TargetBranch = resolution.TargetBranch

	base := resolution.SHA
	if base == "" {
		base = resolution.Ref
	}
	logArgs := []any{
		"provider", p.Name(),
		"event", resolution.EventType,
		"base", base,
		"source", resolution.Source,
	}
	// The checkout classification tells support which strategy family was
	// valid for this run — wrong-base incidents are diagnosable from this
	// one line instead of run-log archaeology.
	if resolution.Checkout != "" {
		logArgs = append(logArgs, "checkout", resolution.Checkout)
	}
	log.Info("Auto-detected CI base", logArgs...)
}
