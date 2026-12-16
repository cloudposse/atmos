package component

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
	provSource "github.com/cloudposse/atmos/pkg/provisioner/source"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

// workdirSubpathAppliedKey marks that the metadata.component subpath has
// already been joined onto provWorkdir.WorkdirPathKey within the current
// command lifecycle. The value stored here is a private-typed sentinel
// (subpathAppliedMarker) so YAML-author values cannot forge the marker —
// see TestApplyWorkdirSubpathToSection_UserYAMLCannotForgeSentinel.
//
// Lives in this package because read/write access is confined to
// pkg/component; placing the constant here keeps the protocol single-sourced
// next to the only code that uses it.
const workdirSubpathAppliedKey = "_workdir_subpath_applied"

// subpathAppliedMarker is the sentinel value stored under
// workdirSubpathAppliedKey. It is a private type so YAML-derived values
// (strings, bools, maps) cannot impersonate it via a type assertion.
type subpathAppliedMarker struct{}

// ResolveWorkdirSubpath returns workdirRoot joined with metadataSubpath if the
// joined directory exists on disk, otherwise workdirRoot unchanged.
//
// The metadata.component field has two valid uses for JIT components: (1) a
// real subdirectory inside the cloned repo where the module lives (e.g.
// `modules/iam-policy` for repos that organize modules under `modules/`), and
// (2) an inheritance/identity pointer naming an abstract base component when
// the cloned repo's files live at its root. Disambiguating by string shape
// alone is unreliable, so we disambiguate by filesystem existence: after the
// source provisioner has cloned, either the joined directory exists (case 1)
// or it doesn't (case 2). Stat failures other than ENOENT surface as errors
// so corrupt state isn't masked.
//
// ".." segments in the subpath are intentionally permitted: upstream modules
// often reference shared files via relative parent paths, and
// metadata.component is YAML-author controlled (same trust class as
// !exec / !template / !terraform.state). Absolute subpaths are rejected
// because they violate the documented contract.
func ResolveWorkdirSubpath(metadataSubpath, workdirRoot string) (string, error) {
	defer perf.Track(nil, "component.ResolveWorkdirSubpath")()

	if metadataSubpath == "" {
		return workdirRoot, nil
	}
	// metadata.component must be a relative subpath inside the provisioned
	// workdir. Reject absolute paths up front: filepath.Join cleans them into
	// a child of workdirRoot on Unix (so the join is non-escaping) and handles
	// drive letters specially on Windows, but in either case an absolute value
	// is nonsensical input and silently coercing it would mask author error.
	// On Windows, filepath.IsAbs returns false for volume-qualified relative
	// paths like "C:modules\iam-policy" (a drive-relative path interpreted
	// against the drive's current directory), so VolumeName is checked
	// separately to reject them as well.
	if filepath.IsAbs(metadataSubpath) || filepath.VolumeName(metadataSubpath) != "" {
		return "", errors.Join(errUtils.ErrWorkdirProvision, fmt.Errorf("workdir component subpath %q must be relative and must not include a volume prefix", metadataSubpath))
	}
	candidate := filepath.Join(workdirRoot, metadataSubpath)
	fi, err := os.Stat(candidate)
	if err == nil {
		if fi.IsDir() {
			return candidate, nil
		}
		return "", errors.Join(errUtils.ErrWorkdirProvision, fmt.Errorf("workdir component path %q exists but is not a directory", candidate))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", errors.Join(errUtils.ErrWorkdirProvision, fmt.Errorf("stat workdir component path %q: %w", candidate, err))
	}
	log.Debug("metadata.component subpath not found in workdir; using workdir root",
		"subpath", metadataSubpath, "workdirRoot", workdirRoot)
	return workdirRoot, nil
}

// ResolveConfiguredSubpath selects the explicit module under a copied local
// source root. Unlike the legacy metadata.component hint, an explicit source
// subdirectory must exist and cannot silently fall back to the root. Use it for paths that are
// resolved after the source is provisioned; callers that run before it use ResolvePendingSubpath.
func ResolveConfiguredSubpath(info *schema.ConfigAndStacksInfo, workdirRoot string) (string, error) {
	defer perf.Track(nil, "component.ResolveConfiguredSubpath")()

	selected, _, err := resolveConfiguredSubpath(info, workdirRoot, false)
	return selected, err
}

// ResolvePendingSubpath is ResolveConfiguredSubpath for callers that run before the source is
// provisioned, when an explicit source subdirectory may not exist yet. It returns the path the module
// will have and whether it exists now; every other failure, including an invalid subdirectory, is still
// an error.
func ResolvePendingSubpath(info *schema.ConfigAndStacksInfo, workdirRoot string) (string, bool, error) {
	defer perf.Track(nil, "component.ResolvePendingSubpath")()

	return resolveConfiguredSubpath(info, workdirRoot, true)
}

func resolveConfiguredSubpath(info *schema.ConfigAndStacksInfo, workdirRoot string, allowMissing bool) (string, bool, error) {
	metadata, _ := info.ComponentSection["metadata"].(map[string]any)
	subdir, _ := metadata["source_subdir"].(string)
	if subdir == "" {
		selected, err := ResolveWorkdirSubpath(info.BaseComponentPath, workdirRoot)
		return selected, err == nil, err
	}
	if err := validateSourceSubdir(subdir); err != nil {
		return "", false, err
	}
	selected := filepath.Join(workdirRoot, filepath.FromSlash(subdir))
	selectedInfo, err := os.Stat(selected)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return selected, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("%w: inspect source subdirectory: %w", errUtils.ErrWorkdirProvision, err)
	}
	if !selectedInfo.IsDir() {
		return "", false, fmt.Errorf("%w: source subdirectory is not a directory", errUtils.ErrWorkdirProvision)
	}
	if err := checkSourceSubdirBoundary(workdirRoot, selected); err != nil {
		return "", false, err
	}
	return selected, true, nil
}

func validateSourceSubdir(subdir string) error {
	if filepath.IsAbs(subdir) || filepath.VolumeName(subdir) != "" || strings.HasPrefix(subdir, "/") || strings.HasPrefix(subdir, `\`) {
		return fmt.Errorf("%w: invalid source subdirectory", errUtils.ErrWorkdirProvision)
	}
	for _, part := range strings.Split(filepath.ToSlash(subdir), "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%w: invalid source subdirectory", errUtils.ErrWorkdirProvision)
		}
	}
	return nil
}

func checkSourceSubdirBoundary(workdirRoot, selected string) error {
	root, err := filepath.EvalSymlinks(workdirRoot)
	if err != nil {
		return fmt.Errorf("%w: resolve source root: %w", errUtils.ErrWorkdirProvision, err)
	}
	module, err := filepath.EvalSymlinks(selected)
	if err != nil {
		return fmt.Errorf("%w: resolve source module: %w", errUtils.ErrWorkdirProvision, err)
	}
	rel, err := filepath.Rel(root, module)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: source subdirectory escapes its root", errUtils.ErrWorkdirProvision)
	}
	return nil
}

// ApplyWorkdirSubpathToSection resolves provWorkdir.WorkdirPathKey in
// info.ComponentSection against info.BaseComponentPath (joining the subpath
// only when it exists on disk; see ResolveWorkdirSubpath) and returns the
// resolved path, or "" when WorkdirPathKey is absent or empty. Stat errors
// propagate as a non-nil error.
//
// Mutates info.ComponentSection in place: writes the resolved path back to
// provWorkdir.WorkdirPathKey and sets a private-typed sentinel under
// workdirSubpathAppliedKey. ComponentSection is a shared map[string]any; the
// caller is responsible for ensuring no goroutine reads or writes the same
// section concurrently for the duration of this call.
//
// The mutation is idempotent: the sentinel prevents re-resolving across
// repeat calls (e.g. terraform init then terraform plan within one command
// lifecycle).
func ApplyWorkdirSubpathToSection(info *schema.ConfigAndStacksInfo) (string, error) {
	defer perf.Track(nil, "component.ApplyWorkdirSubpathToSection")()

	workdirPath, ok := info.ComponentSection[provWorkdir.WorkdirPathKey].(string)
	if !ok || workdirPath == "" {
		return "", nil
	}
	if _, applied := info.ComponentSection[workdirSubpathAppliedKey].(subpathAppliedMarker); applied {
		return workdirPath, nil
	}
	resolved, err := ResolveConfiguredSubpath(info, workdirPath)
	if err != nil {
		return "", err
	}
	info.ComponentSection[provWorkdir.WorkdirPathKey] = resolved
	info.ComponentSection[workdirSubpathAppliedKey] = subpathAppliedMarker{}
	return resolved, nil
}

// BuildAndResolveWorkdirPath computes the effective component working directory
// for a workdir-enabled component by deriving the workdir root from
// provWorkdir.BuildPath and joining metadata.component onto it (only when the
// subpath actually exists on disk; see ResolveWorkdirSubpath).
//
// Used by code paths that run after ProcessStacks has rebuilt ComponentSection
// (which does not carry WorkdirPathKey). Returns the resolved path, an
// existence flag (true when the resolved directory exists on disk), and any
// non-ENOENT stat error.
//
// The componentType parameter is one of cfg.{Terraform,Helmfile,Packer,Ansible}ComponentType.
func BuildAndResolveWorkdirPath(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	componentType string,
) (string, bool, error) {
	defer perf.Track(atmosConfig, "component.BuildAndResolveWorkdirPath")()

	resolved, err := resolveHookTarget(atmosConfig, info, componentType)
	if err != nil {
		return "", false, err
	}

	fi, statErr := os.Stat(resolved)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return resolved, false, nil
		}
		return "", false, errors.Join(errUtils.ErrWorkdirProvision, fmt.Errorf("stat workdir component path %q: %w", resolved, statErr))
	}
	if !fi.IsDir() {
		return "", false, errors.Join(errUtils.ErrWorkdirProvision, fmt.Errorf("workdir component path %q exists but is not a directory", resolved))
	}
	return resolved, true, nil
}

func resolveHookTarget(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, kind string) (string, error) {
	if provSource.HasSource(info.ComponentSection) {
		target, err := provSource.ResolveTarget(config, kind, info.FinalComponent, info.ComponentSection)
		if err != nil {
			return "", err
		}
		if !target.IsWorkdir {
			return sharedSourcePath(info, target.Dir)
		}
		return ResolveConfiguredSubpath(info, target.Dir)
	}
	root, err := provWorkdir.BuildPath(config.BasePath, kind, info.FinalComponent, info.Stack, info.ComponentSection)
	if err != nil {
		return "", err
	}
	return ResolveConfiguredSubpath(info, root)
}

// componentDirExists stats componentPath and reports whether it is an
// existing directory. ENOENT yields exists=false with a nil error (the
// boolean carries that signal to callers). An existing non-directory (e.g.
// a regular file at the expected directory location) is surfaced as an
// error rather than silently reported as missing — this mirrors the
// !fi.IsDir() guards in ResolveWorkdirSubpath and BuildAndResolveWorkdirPath
// so all three helpers reject the same invalid filesystem state. Other
// stat failures are wrapped with the provided sentinel so upstream can
// classify them (ErrWorkdirProvision for workdir-path failures,
// ErrInvalidComponent for the local component-dir fallback). The
// contextLabel identifies the call site in the wrapped message.
func componentDirExists(componentPath, contextLabel string, sentinel error) (bool, error) {
	fi, err := os.Stat(componentPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, errors.Join(sentinel, fmt.Errorf("%s %q: %w", contextLabel, componentPath, err))
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("%w: %s %q exists but is not a directory", sentinel, contextLabel, componentPath)
	}
	return true, nil
}

// ProvisionAndResolveComponentPath performs JIT source provisioning when the
// component declares a source, then resolves the effective component path by
// applying metadata.component as a subpath onto WorkdirPathKey when set.
// Returns the (possibly updated) component path, an existence flag, and any
// error.
//
// Error classification:
//   - AutoProvisionSource failures wrap errUtils.ErrProvisionerFailed (matches
//     the established pattern in pkg/provisioner/registry.go and
//     internal/exec/terraform_shell.go).
//   - Path resolution / stat / abs-subpath rejection failures wrap
//     errUtils.ErrWorkdirProvision.
//
// componentType is one of cfg.{Terraform,Helmfile,Packer,Ansible}ComponentType.
// The caller owns ctx — typically constructed with a per-call-site timeout
// (e.g., context.WithTimeout(parent, 5*time.Minute)) before invocation.
func ProvisionAndResolveComponentPath(
	ctx context.Context,
	writers provisioner.OutputWriters,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	componentType, fallbackComponentPath string,
) (string, bool, error) {
	defer perf.Track(atmosConfig, "component.ProvisionAndResolveComponentPath")()
	if info.DryRun {
		return resolveDryRunComponentPath(atmosConfig, info, componentType, fallbackComponentPath, provSource.HasSource(info.ComponentSection))
	}

	// Provision an isolated workdir for LOCAL Terraform components (no JIT source) up front — before
	// any backend.tf.json / varfile generation — so those generated files land in the per-run workdir
	// rather than the shared source component directory. Without this, the workdir provisioner only
	// ran at the before.terraform.init hook (i.e. after generation), so generated files were written
	// to the source dir and concurrent `atmos terraform plan --all` runs raced on the same source
	// backend.tf.json ("JSON data ends prematurely"). See #3192.
	//
	// Gated to Terraform: ProvisionWorkdir (workdir.Service.Provision) builds a terraform-specific
	// workdir path and reads the terraform components base path, and the before-init hook that also
	// runs it fires only for Terraform. This helper is shared by Helmfile/Packer/Ansible, so an
	// unconditional call would resolve a local non-Terraform component through a terraform workdir.
	//
	// ProvisionWorkdir is otherwise a self-gating no-op unless `provision.workdir.enabled: true` AND
	// the component has no JIT source (source components get their workdir from AutoProvisionSource
	// below), and it also no-ops when WorkdirPathKey is already set — so the later before.terraform.init
	// run of the same provisioner is idempotent.
	if componentType == cfg.TerraformComponentType {
		if err := provWorkdir.ProvisionWorkdir(ctx, atmosConfig, info.ComponentSection, info.AuthContext, writers); err != nil {
			return "", false, wrapWorkdirProvisionError(err)
		}
	}

	// Short-circuit components without a JIT source: only the fallback dir is
	// relevant, so do the stat here rather than up front (a non-ENOENT stat
	// failure on the fallback must not abort JIT for components that DO declare
	// a source — that was the legacy helmfile/packer behavior). The fallback is
	// a local component dir, not a workdir, so stat failures wrap
	// ErrInvalidComponent rather than ErrWorkdirProvision.
	if !provSource.HasSource(info.ComponentSection) {
		// A common footgun: declaring the JIT source under `metadata` instead of at the top level.
		// `metadata.source` is silently ignored (not a schema field), so the component then fails to
		// resolve with a confusing "does not exist" error. Warn so the misconfiguration is actionable.
		warnIfSourceMisplacedUnderMetadata(info)

		// A local workdir may have just been provisioned above; if so, resolve the
		// metadata.component subpath onto it and use it instead of the source dir.
		workdirPath, subpathErr := ApplyWorkdirSubpathToSection(info)
		if subpathErr != nil {
			return "", false, subpathErr
		}
		if workdirPath != "" {
			exists, err := componentDirExists(workdirPath, "workdir path", errUtils.ErrWorkdirProvision)
			return workdirPath, exists, err
		}

		exists, err := componentDirExists(fallbackComponentPath, "check component path", errUtils.ErrInvalidComponent)
		return fallbackComponentPath, exists, err
	}

	if autoErr := provSource.AutoProvisionSource(ctx, atmosConfig, componentType, info.ComponentSection, info.AuthContext, writers); autoErr != nil {
		return "", false, errors.Join(errUtils.ErrProvisionerFailed, fmt.Errorf("auto-provision component source: %w", autoErr))
	}

	workdirPath, subpathErr := ApplyWorkdirSubpathToSection(info)
	if subpathErr != nil {
		return "", false, subpathErr
	}
	if workdirPath != "" {
		exists, err := componentDirExists(workdirPath, "workdir path", errUtils.ErrWorkdirProvision)
		if err != nil {
			return "", false, err
		}
		return workdirPath, exists, nil
	}

	// A shared source can have a working_directory override. Use the same
	// destination as the provisioner, hooks and dry run even if a local copy exists.
	path, err := resolveSourceTargetPath(atmosConfig, info, componentType)
	if err != nil {
		return "", false, err
	}
	exists, err := componentDirExists(path, "re-check component path after provisioning", errUtils.ErrInvalidComponent)
	return path, exists, err
}

// DryRunDefersMissingPath reports whether an absent component directory is expected for this run.
// A dry run never downloads JIT source, so a source component that has not been provisioned yet has
// no directory to find, and executors must not reject it as a missing component. Components without
// a source keep failing when their local directory is missing.
func DryRunDefersMissingPath(info *schema.ConfigAndStacksInfo) bool {
	defer perf.Track(nil, "component.DryRunDefersMissingPath")()

	return info != nil && info.DryRun && provSource.HasSource(info.ComponentSection)
}

// applyDryRunWorkdirSubpath resolves the workdir subpath of a dry run, which never provisions the
// source, so an explicit source subdirectory that does not exist yet resolves to the path it will have.
// The section is then left untouched, so a later resolution after provisioning starts from the root.
//
// Locating a retained workdir is not a dry run and keeps the strict resolution.
func applyDryRunWorkdirSubpath(info *schema.ConfigAndStacksInfo) (string, error) {
	workdirPath, _ := info.ComponentSection[provWorkdir.WorkdirPathKey].(string)
	if !info.DryRun || workdirPath == "" {
		return ApplyWorkdirSubpathToSection(info)
	}
	if _, applied := info.ComponentSection[workdirSubpathAppliedKey].(subpathAppliedMarker); applied {
		return workdirPath, nil
	}
	selected, present, err := ResolvePendingSubpath(info, workdirPath)
	if err != nil {
		return "", err
	}
	if !present {
		return selected, nil
	}
	info.ComponentSection[provWorkdir.WorkdirPathKey] = selected
	info.ComponentSection[workdirSubpathAppliedKey] = subpathAppliedMarker{}
	return selected, nil
}

// resolveDryRunComponentPath validates placement without downloading source or copying a workdir.
// The existence result describes the current filesystem, not a simulated successful provision.
// A sourced component's directory follows source target rules, which honor an explicit
// working_directory for an enabled workdir.
func resolveDryRunComponentPath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentType, fallback string, sourced bool) (string, bool, error) {
	var err error
	isWorkdir := provWorkdir.IsWorkdirEnabled(info.ComponentSection) &&
		(componentType == cfg.TerraformComponentType || sourced)
	if sourced {
		fallback, err = resolveSourceTargetPath(atmosConfig, info, componentType)
	} else if componentType == cfg.TerraformComponentType && isWorkdir {
		fallback, err = provWorkdir.BuildPath(atmosConfig.BasePath, componentType, info.FinalComponent, info.Stack, info.ComponentSection)
	}
	if err != nil {
		return "", false, err
	}
	if isWorkdir {
		// The section now holds the root again, so a subpath applied by an earlier resolution no longer
		// describes it; clearing the marker lets this resolution select source_subdir once more.
		delete(info.ComponentSection, workdirSubpathAppliedKey)
		info.ComponentSection[provWorkdir.WorkdirPathKey] = fallback
	}
	path, err := applyDryRunWorkdirSubpath(info)
	if err != nil {
		return "", false, err
	}
	if path != "" {
		fallback = path
	}
	exists, err := componentDirExists(fallback, "check dry-run component path", errUtils.ErrInvalidComponent)
	return fallback, exists, err
}

// ResolveRetainedWorkdir records, without provisioning anything, the directory an earlier run
// populated and returns it. Reviewed saved plans use it to find their retained workdir in a new
// process, where only provisioning would otherwise set provWorkdir.WorkdirPathKey. The plan ran
// with the provider's module source, so an enabled workdir follows source target rules, including
// an explicit working_directory, even when the discovered section carries no source.
func ResolveRetainedWorkdir(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentType, fallbackComponentPath string) (string, error) {
	defer perf.Track(atmosConfig, "component.ResolveRetainedWorkdir")()

	sourced := provSource.HasSource(info.ComponentSection) || provWorkdir.IsWorkdirEnabled(info.ComponentSection)
	path, _, err := resolveDryRunComponentPath(atmosConfig, info, componentType, fallbackComponentPath, sourced)
	return path, err
}

func resolveSourceTargetPath(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentType string) (string, error) {
	target, err := provSource.ResolveTarget(config, componentType, info.FinalComponent, info.ComponentSection)
	if err != nil {
		return "", err
	}
	if target.IsWorkdir {
		return target.Dir, nil
	}
	return sharedSourcePath(info, target.Dir)
}

func sharedSourcePath(info *schema.ConfigAndStacksInfo, root string) (string, error) {
	metadata, _ := info.ComponentSection["metadata"].(map[string]any)
	subdir, _ := metadata["source_subdir"].(string)
	if subdir == "" {
		return root, nil
	}
	if info.DryRun {
		selected, _, err := ResolvePendingSubpath(info, root)
		return selected, err
	}
	return ResolveConfiguredSubpath(info, root)
}

// wrapWorkdirProvisionError classifies a workdir provisioning failure as ErrWorkdirProvision without
// repeating the sentinel text. The workdir service already returns builder errors that wrap the
// sentinel together with an explanation, context and hints; joining a second copy of the sentinel
// printed "workdir provisioning failed" twice and dropped that explanation from the rendered error.
func wrapWorkdirProvisionError(err error) error {
	if errors.Is(err, errUtils.ErrWorkdirProvision) {
		return err
	}
	return errUtils.Build(errUtils.ErrWorkdirProvision).WithCause(err).Err()
}

// sourceMisplacedUnderMetadata reports whether a component nests `source` under `metadata`, where
// JIT source provisioning never reads it. The provisioner reads a top-level `source:` (a sibling of
// `vars`/`settings`/`metadata`); `metadata.source` is not a schema field, so it is silently dropped
// and the component then fails to resolve. An empty-string `source` is treated as absent, matching
// HasSource.
func sourceMisplacedUnderMetadata(componentSection schema.AtmosSectionMapType) bool {
	metadata, ok := componentSection[cfg.MetadataSectionName].(map[string]any)
	if !ok {
		return false
	}
	source, ok := metadata[cfg.SourceSectionName]
	if !ok || source == nil {
		return false
	}
	if s, isStr := source.(string); isStr {
		return s != ""
	}
	return true
}

// warnIfSourceMisplacedUnderMetadata warns when a component declares `source` under `metadata`
// instead of at the top level, turning an otherwise-silent misconfiguration into an actionable hint.
func warnIfSourceMisplacedUnderMetadata(info *schema.ConfigAndStacksInfo) {
	if !sourceMisplacedUnderMetadata(info.ComponentSection) {
		return
	}
	log.Warn("Ignoring `source` nested under `metadata`: JIT source provisioning reads a top-level "+
		"`source:` on the component (a sibling of `vars`/`settings`/`metadata`), not `metadata.source`. "+
		"Move `source` up one level to vendor this component on demand.",
		"component", info.ComponentFromArg)
}
