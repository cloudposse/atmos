// Package source provides just-in-time (JIT) vendoring of component sources
// from source configuration in stack manifests.
package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/downloader"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// ProvisionParams contains parameters for source provisioning.
type ProvisionParams struct {
	AtmosConfig     *schema.AtmosConfiguration
	ComponentType   string // "terraform", "helmfile", etc.
	Component       string
	Stack           string
	ComponentConfig map[string]any
	AuthContext     *schema.AuthContext
	Force           bool // Force re-vendor even if already exists.
}

// Provision vendors a component source based on source configuration.
// It extracts the source spec from component config, resolves it, and vendors
// to the appropriate target directory.
func Provision(ctx context.Context, params *ProvisionParams) error {
	defer perf.Track(nil, "source.Provision")()

	if params == nil {
		return errUtils.Build(errUtils.ErrNilParam).
			WithExplanation("provision params cannot be nil").
			Err()
	}

	if params.AuthContext != nil {
		ctx = downloader.WithAWSAuthContext(ctx, params.AuthContext.AWS)
	}

	// Extract source from component config.
	sourceSpec, err := ExtractSource(params.ComponentConfig)
	if err != nil {
		// An actual error occurred (e.g., invalid source spec).
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithExplanation("Failed to extract source").
			WithContext("component", params.Component).
			Err()
	}

	// No source configured - this is not an error, just skip.
	if sourceSpec == nil {
		return nil
	}

	// Determine the target directory with the same resolver the runtime (AutoProvisionSource) uses,
	// so this command provisions exactly the directory render/deploy later reads from.
	target, err := ResolveProvisionPath(params.AtmosConfig, params.ComponentType, params.Component, params.ComponentConfig)
	if err != nil {
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithExplanation("Failed to determine target directory").
			WithContext("component", params.Component).
			WithContext("stack", params.Stack).
			Err()
	}
	return withTargetLock(ctx, target, sourceSpec, params.Force, func(locked context.Context) error {
		return provisionTarget(locked, params, target, sourceSpec)
	})
}

func validatePullTarget(params *ProvisionParams, target *Target, spec *schema.VendorComponentSource) error {
	if !params.Force {
		return validateExistingPull(target, params.Stack, spec)
	}
	if target.policy == verifiedCheckout && target.IsWorkdir {
		_, err := checkCheckoutWorkdir(target, params.Stack, spec, params.Force)
		return err
	}
	return validateTargetOwner(target, params.Stack)
}

func validateExistingPull(target *Target, stack string, spec *schema.VendorComponentSource) error {
	if err := validateProvisionTarget(target, stack, spec); err != nil {
		return err
	}
	if target.policy != terraformRuntime || !target.IsWorkdir {
		return validateIsolatedPull(target, stack, spec)
	}
	owner, err := workdir.ReadMetadata(target.Dir)
	if err != nil {
		return err
	}
	if owner != nil && owner.RefreshPending {
		return fmt.Errorf("%w: interrupted publication, inspect the workdir and run source pull --force to recover", errUtils.ErrSourceProvision)
	}
	return nil
}

// A successful non-force pull must agree with the runner on source identity.
// Preserve the existing workdir when a different selection needs a refresh.
func validateIsolatedPull(target *Target, stack string, spec *schema.VendorComponentSource) error {
	if target.policy != verifiedCheckout || !target.IsWorkdir {
		return nil
	}
	owner, err := checkoutWorkdirOwner(target, stack)
	if err != nil || owner == nil {
		return err
	}
	changed, _ := checkMetadataChanges(owner, spec)
	if changed || owner.SourceSelection == "" {
		return fmt.Errorf("%w: cannot verify the isolated source, version and file filters. Inspect the workdir before running source pull --force", errUtils.ErrSourceProvision)
	}
	return nil
}

func provisionTarget(ctx context.Context, params *ProvisionParams, target *Target, sourceSpec *schema.VendorComponentSource) error {
	if err := validatePullTarget(params, target, sourceSpec); err != nil {
		return err
	}
	targetDir := target.Dir
	// Check if vendoring is needed.
	exists := !needsVendoring(targetDir)
	if target.policy == verifiedCheckout {
		exists = isNonEmptyDir(targetDir)
	}
	if !params.Force && exists {
		ui.Info(fmt.Sprintf("Component already exists at `%s` (use --force to re-vendor)", targetDir))
		restorePullLock(params, targetDir)
		return nil
	}

	return vendorPullTarget(ctx, params, target, sourceSpec)
}

func vendorPullTarget(ctx context.Context, params *ProvisionParams, target *Target, sourceSpec *schema.VendorComponentSource) error {
	targetDir := target.Dir
	// Build component identifier with optional version.
	componentID := params.Component
	if sourceSpec.Version != "" {
		componentID = fmt.Sprintf("%s@%s", params.Component, sourceSpec.Version)
	}

	// Vendor the source with spinner feedback.
	progressMsg := fmt.Sprintf("Vendoring `%s` from `%s`", componentID, downloader.RedactSource(sourceSpec.Uri))
	completedMsg := fmt.Sprintf("Vendored `%s` to `%s`", componentID, targetDir)
	var receipt downloader.ResolvedArtifact
	options, staged := publicationOptions(params, target, sourceSpec, &receipt)
	// Like automatic provisioning, take the stamp before copying, so an edit made during the
	// copy refreshes the workdir on the next run.
	stamp := ""
	if target.IsWorkdir && !staged {
		stamp = localSourceStamp(sourceSpec)
	}
	err := spinner.ExecWithSpinner(progressMsg, completedMsg, func() error {
		if err := VendorSource(ctx, params.AtmosConfig, sourceSpec, targetDir, options...); err != nil {
			return err
		}
		// Record provenance so `source delete` can prove it owns this directory.
		if staged {
			return nil
		}
		return recordProvenance(target, params.Stack, sourceSpec, &receipt)
	})
	if err != nil {
		return provisionFailure(err, "Failed to vendor component source", map[string]string{
			"source":    downloader.RedactSource(sourceSpec.Uri),
			"target":    targetDir,
			"component": params.Component,
			"stack":     params.Stack,
		}, "Verify source URI is accessible and credentials are valid")
	}
	if target.IsWorkdir {
		recordSourceStamp(targetDir, stamp, ui.New(nil))
	}

	restorePullLock(params, targetDir)
	return nil
}

// publicationOptions keeps automatic provisioning and explicit pulls on the
// same receipt and staging policy.
func publicationOptions(params *ProvisionParams, target *Target, sourceSpec *schema.VendorComponentSource, receipt *downloader.ResolvedArtifact) ([]VendorSourceOption, bool) {
	options := []VendorSourceOption{WithArtifactReceipt(receipt)}
	switch target.policy {
	case terraformRuntime:
		options = append(options, WithRuntimePreservation(params.ComponentConfig), withProvenance(target, params.Stack, sourceSpec, receipt), func(opts *vendorSourceOptions) {
			opts.repairGeneratedReceipt = params.Force && target.IsWorkdir && !target.EnforceOwner
		})
	case verifiedCheckout:
		options = append(options, func(opts *vendorSourceOptions) {
			opts.policy, opts.checkout, opts.stack, opts.force = verifiedCheckout, target, params.Stack, params.Force
		})
		if target.IsWorkdir {
			options = append(options, withCheckoutWorkdir(target, params.Stack, sourceSpec, receipt))
		} else {
			options = append(options, withProvenance(target, params.Stack, sourceSpec, receipt))
		}
	default:
		return options, false
	}
	return options, true
}

// localSourceFailure reports a failure that no source URI or credential change can fix: copying,
// ownership and publication conflicts, an unsafe or busy target, an invalid specification, a
// local file system error, or cancellation. A fetch or registry failure is not local.
func localSourceFailure(err error) bool {
	if errors.Is(err, errUtils.ErrSourceAccessDenied) || errors.Is(err, errUtils.ErrSourceNotFound) || errors.Is(err, errUtils.ErrSourceDownload) {
		return false
	}
	for _, local := range []error{
		errUtils.ErrSourceCopyFailed, errUtils.ErrUnsafeVendorTarget, errUtils.ErrSourceInvalidSpec,
		errUtils.ErrCacheLocked, errUtils.ErrCreateTempDir, errUtils.ErrNilParam, context.Canceled,
	} {
		if errors.Is(err, local) {
			return true
		}
	}
	var pathErr *fs.PathError
	return errors.As(err, &pathErr)
}

// provisionFailure wraps a source provisioning failure with outer context. When the cause already
// carries ErrSourceProvision (the downloader and vendoring layers build it themselves) the sentinel
// is not repeated: re-wrapping printed "source provisioning failed:" twice and duplicated the hint.
// The outer explanation, hint and context are added only for causes that do not carry it yet.
// The hint is about reaching the source, so it is left off failures that happen locally after the
// fetch, such as an ownership conflict in the component directory.
func provisionFailure(cause error, explanation string, context map[string]string, hint string) error {
	var builder *errUtils.ErrorBuilder
	if errors.Is(cause, errUtils.ErrSourceProvision) {
		builder = errUtils.Build(cause)
	} else {
		builder = errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(cause).
			WithExplanation(explanation)
		if hint != "" && !localSourceFailure(cause) {
			builder = builder.WithHint(hint)
		}
	}
	keys := make([]string, 0, len(context))
	for key := range context {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		builder = builder.WithContext(key, context[key])
	}
	return builder.Err()
}

func restorePullLock(params *ProvisionParams, dir string) {
	if params.ComponentType == cfg.TerraformComponentType {
		restoreInstanceLock(dir, params.ComponentConfig)
	}
}

// restoreInstanceLock seeds the vendored component dir's canonical .terraform.lock.hcl from a
// committed per-instance lock (.<stack>-<component>.terraform.lock.hcl), if present, so init
// honors the instance's pinned providers; the after.terraform.init hook completes and
// re-persists it. Best-effort: a restore failure is logged, not fatal.
func restoreInstanceLock(targetDir string, componentConfig map[string]any) {
	if err := provisioner.RestorePerInstanceLock(targetDir, targetDir, componentConfig); err != nil {
		log.Debug("Failed to restore per-instance provider lock", "error", err)
	}
}

// needsVendoring checks if the target directory needs vendoring.
// Returns true if directory doesn't exist or is empty.
func needsVendoring(targetDir string) bool {
	info, err := os.Stat(targetDir)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return true // Error accessing, assume needs vendoring.
	}
	if !info.IsDir() {
		return true // Not a directory, needs vendoring.
	}

	// Check if directory is empty.
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return true
	}
	return len(entries) == 0
}

// DetermineTargetDirectory determines where to vendor the component source.
// Priority:
// 1. Working_directory if specified in component config (metadata or settings).
// 2. Workdir path if provision.workdir.enabled is true: .workdir/<type>/<stack>-<component>/.
// 3. Default component path: <base_path>/<component>.
func DetermineTargetDirectory(
	atmosConfig *schema.AtmosConfiguration,
	componentType string,
	component string,
	componentConfig map[string]any,
) (string, error) {
	defer perf.Track(atmosConfig, "source.DetermineTargetDirectory")()

	// Check for working_directory override in metadata or settings.
	if workdir := getWorkingDirectoryOverride(componentConfig); workdir != "" {
		return workdir, nil
	}

	// Check if workdir is enabled - if so, use workdir path.
	if workdir.IsWorkdirEnabled(componentConfig) {
		return buildWorkdirPath(atmosConfig, componentType, component, componentConfig)
	}

	// Get component base path using resolved paths from atmosConfig.
	componentBasePath, err := resolveComponentBasePath(atmosConfig, componentType)
	if err != nil {
		return "", err
	}

	// A stack-level `components.terraform.base_path` places the component under its track folder.
	// The component must stay a strict subdirectory of the track folder, so a name that collapses
	// ("." or "child/..") cannot resolve to the directory shared by every component of the track.
	componentRoot := componentBasePath
	if componentType == cfg.TerraformComponentType {
		track, err := basepath.FromSection(atmosConfig, componentConfig)
		if err != nil {
			return "", err
		}
		componentRoot = filepath.Join(componentBasePath, filepath.FromSlash(track))
	}

	targetDir := filepath.Join(componentRoot, component)

	// Containment guard: component names come from user-controlled stack manifests. A name
	// containing ".." segments (e.g. "../escape-test-nowd") would otherwise resolve outside
	// componentBasePath via filepath.Join's implicit Clean(), vendoring the source into an
	// arbitrary sibling directory instead of under components/<type>/. This mirrors the
	// guards in internal/terraform_backend/terraform_backend_local.go's
	// resolveLocalBackendComponentPath and pkg/terraform/output/config.go's
	// extractComponentPath, except there is no safe fallback path to fall through to here -
	// this branch already IS the final default - so an escaping path is a hard error instead.
	// validateTargetIsComponentSubdirectory (rather than validateWithinComponentBasePath
	// directly) additionally rejects a component name that collapses to nothing (e.g. "." or
	// "child/.."), which would otherwise resolve targetDir to componentBasePath itself - see
	// its doc comment for why that must be a hard error on this specific call path.
	if err := validateWithinComponentBasePath(targetDir, componentBasePath); err != nil {
		return "", err
	}
	if err := validateTargetIsComponentSubdirectory(targetDir, componentRoot); err != nil {
		return "", err
	}

	return targetDir, nil
}

// validateWithinComponentBasePath verifies that targetDir resolves to a location inside (or
// equal to) componentBasePath, returning ErrPathTraversal if it does not. It runs two
// containment checks: first a cheap lexical check on the Abs-cleaned paths (catches component
// names containing literal ".." segments), then a symlink-aware check that resolves symlinks in
// the longest existing ancestor of each path and re-verifies containment (catches a symlink
// under componentBasePath -- e.g. componentBasePath/evil -> /etc -- that is lexically contained
// but resolves outside componentBasePath on disk). The target directory commonly does not exist
// yet (this guard runs before the target directory is created), so the symlink check only
// resolves the portion of the path that already exists and rejoins the rest.
func validateWithinComponentBasePath(targetDir, componentBasePath string) error {
	absTarget, errTarget := filepath.Abs(targetDir)
	absBase, errBase := filepath.Abs(componentBasePath)
	if errTarget != nil || errBase != nil {
		return errUtils.Build(errUtils.ErrPathTraversal).
			WithExplanationf("Failed to resolve component target directory `%s`", targetDir).
			Err()
	}

	if !isWithinBase(absTarget, absBase) {
		return errUtils.Build(fmt.Errorf("%w: component target directory `%s` resolves outside the component base path `%s`", errUtils.ErrPathTraversal, targetDir, componentBasePath)).
			WithExplanationf("Component target directory `%s` resolves outside the component base path `%s`", targetDir, componentBasePath).
			WithHint("Component names must not contain '..' segments that escape the components directory").
			WithContext("target_dir", absTarget).
			WithContext("component_base_path", absBase).
			Err()
	}

	// Lexical check passed. Resolve symlinks in whatever portion of each path already exists
	// on disk and re-check containment against the real filesystem location.
	resolvedTarget, err := resolveExistingSymlinks(absTarget)
	if err != nil {
		return errUtils.Build(errUtils.ErrPathTraversal).
			WithCause(err).
			WithExplanationf("Failed to resolve symlinks for component target directory `%s`", targetDir).
			WithContext("target_dir", absTarget).
			Err()
	}
	resolvedBase, err := resolveExistingSymlinks(absBase)
	if err != nil {
		return errUtils.Build(errUtils.ErrPathTraversal).
			WithCause(err).
			WithExplanationf("Failed to resolve symlinks for component base path `%s`", componentBasePath).
			WithContext("component_base_path", absBase).
			Err()
	}

	if !isWithinBase(resolvedTarget, resolvedBase) {
		return errUtils.Build(fmt.Errorf("%w: component target directory `%s` resolves outside the component base path `%s` through a symlink", errUtils.ErrPathTraversal, targetDir, componentBasePath)).
			WithExplanationf("Component target directory `%s` resolves outside the component base path `%s` through a symlink", targetDir, componentBasePath).
			WithHint("A symlink under the components directory points outside the component base path").
			WithContext("target_dir", absTarget).
			WithContext("resolved_target_dir", resolvedTarget).
			WithContext("component_base_path", absBase).
			WithContext("resolved_component_base_path", resolvedBase).
			Err()
	}

	return nil
}

// validateTargetIsComponentSubdirectory verifies targetDir is a genuine subdirectory of
// componentBasePath -- never equal to it -- on top of the standard containment checks performed
// by validateWithinComponentBasePath. It exists only for DetermineTargetDirectory's default
// vendoring-target branch, where targetDir is always constructed as
// filepath.Join(componentBasePath, component): if the resolved value equals componentBasePath
// itself, the component segment was "." or fully canceled out (e.g. "child/.."), silently
// collapsing this component's target onto the shared components/<type>/ directory. Provision
// would then vendor into (and needsVendoring/restoreInstanceLock would then operate on) that
// shared directory as though it belonged to a single component, risking overwriting or deleting
// sibling components already vendored there. Note that validateWithinComponentBasePath's own
// contract intentionally permits target == base (see its doc comment, and
// TestValidateWithinComponentBasePath_RootBase's "root base equals target" case, which other
// callers/tests rely on) so this stricter, equality-rejecting check is kept separate rather than
// folded into isWithinBase or validateWithinComponentBasePath.
func validateTargetIsComponentSubdirectory(targetDir, componentBasePath string) error {
	if err := validateWithinComponentBasePath(targetDir, componentBasePath); err != nil {
		return err
	}

	absTarget, errTarget := filepath.Abs(targetDir)
	absBase, errBase := filepath.Abs(componentBasePath)
	if errTarget != nil || errBase != nil {
		return errUtils.Build(errUtils.ErrPathTraversal).
			WithExplanationf("Failed to resolve component target directory `%s`", targetDir).
			Err()
	}

	if absTarget == absBase {
		return errUtils.Build(fmt.Errorf("%w: component target directory `%s` resolves to the component base path `%s` itself", errUtils.ErrPathTraversal, targetDir, componentBasePath)).
			WithExplanationf("Component target directory `%s` resolves to the component base path `%s` itself", targetDir, componentBasePath).
			WithHint("Component name must not be empty, '.', or resolve away to nothing (e.g. 'child/..')").
			WithContext("target_dir", absTarget).
			WithContext("component_base_path", absBase).
			Err()
	}

	return nil
}

// isWithinBase reports whether target is equal to or a descendant of base, using filepath.Rel
// to avoid the naive base+separator prefix check's edge case: when base resolves to a
// filesystem root ("/" on Unix, "C:\" on Windows), base already ends in the separator, so a
// literal base+sep prefix ("//" or "C:\\") never matches any real descendant, rejecting every
// valid target.
func isWithinBase(target, base string) bool {
	sep := string(filepath.Separator)
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+sep)
}

// resolveExistingSymlinks resolves symlinks in the longest existing ancestor of path and
// rejoins the (possibly non-existent) remainder. The path commonly does not exist yet when
// this runs, so a bare filepath.EvalSymlinks(path) would fail with ENOENT for the common case;
// this walks up to the nearest ancestor that does exist, resolves that, and rejoins the
// missing suffix. Only a genuine filesystem error while resolving an existing ancestor (e.g. a
// symlink loop) is returned; a not-exist condition at any level is expected and handled by
// walking further up. The path must already be absolute and lexically clean (filepath.Abs'd).
func resolveExistingSymlinks(path string) (string, error) {
	var suffix []string
	dir := path
	for {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			if len(suffix) == 0 {
				return resolved, nil
			}
			return filepath.Join(append([]string{resolved}, suffix...)...), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached the filesystem root without finding an existing ancestor. Should not
			// happen in practice -- componentBasePath is expected to exist -- but fall back to
			// the original path defensively rather than error.
			return path, nil
		}
		suffix = append([]string{filepath.Base(dir)}, suffix...)
		dir = parent
	}
}

// getWorkingDirectoryOverride checks for working_directory in metadata or settings.
func getWorkingDirectoryOverride(componentConfig map[string]any) string {
	if metadata, ok := componentConfig["metadata"].(map[string]any); ok {
		if workdir, ok := metadata["working_directory"].(string); ok && workdir != "" {
			return workdir
		}
	}
	if settings, ok := componentConfig["settings"].(map[string]any); ok {
		if workdir, ok := settings["working_directory"].(string); ok && workdir != "" {
			return workdir
		}
	}
	return ""
}

// resolveComponentBasePath resolves the component base path for a given component type.
func resolveComponentBasePath(atmosConfig *schema.AtmosConfiguration, componentType string) (string, error) {
	if atmosConfig == nil {
		return "", errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("AtmosConfiguration is nil").
			Err()
	}

	// Use pre-resolved absolute path if available.
	absPath := getResolvedAbsPath(atmosConfig, componentType)
	if absPath != "" {
		return absPath, nil
	}

	// Fall back to building path from config.
	return buildComponentPath(atmosConfig, componentType)
}

// getResolvedAbsPath returns the pre-resolved absolute path for a component type.
func getResolvedAbsPath(atmosConfig *schema.AtmosConfiguration, componentType string) string {
	switch componentType {
	case "terraform":
		return atmosConfig.TerraformDirAbsolutePath
	case "helmfile":
		return atmosConfig.HelmfileDirAbsolutePath
	case "packer":
		return atmosConfig.PackerDirAbsolutePath
	case "ansible":
		return atmosConfig.AnsibleDirAbsolutePath
	case "kubernetes":
		return atmosConfig.KubernetesDirAbsolutePath
	case "helm":
		return atmosConfig.HelmDirAbsolutePath
	case "aws/cloudformation":
		return atmosConfig.CloudFormationDirAbsolutePath
	default:
		return ""
	}
}

// buildComponentPath builds the component path from config base paths.
func buildComponentPath(atmosConfig *schema.AtmosConfiguration, componentType string) (string, error) {
	configBasePath := getComponentBasePath(atmosConfig, componentType)
	if configBasePath == "" {
		return "", errUtils.Build(errUtils.ErrInvalidConfig).
			WithExplanation("Component base path not configured").
			WithContext("component_type", componentType).
			Err()
	}

	// Use configured path directly if absolute.
	if filepath.IsAbs(configBasePath) {
		return configBasePath, nil
	}

	// Join with atmos base path.
	basePath := atmosConfig.BasePath
	if basePath == "" {
		basePath = "."
	}
	return filepath.Join(basePath, configBasePath), nil
}

// getComponentBasePath returns the base path for a component type.
func getComponentBasePath(atmosConfig *schema.AtmosConfiguration, componentType string) string {
	if atmosConfig == nil {
		return ""
	}

	switch componentType {
	case "terraform":
		return atmosConfig.Components.Terraform.BasePath
	case "helmfile":
		return atmosConfig.Components.Helmfile.BasePath
	case "packer":
		return atmosConfig.Components.Packer.BasePath
	case "ansible":
		return atmosConfig.Components.Ansible.BasePath
	case "kubernetes":
		return atmosConfig.Components.Kubernetes.BasePath
	case "aws/cloudformation":
		return atmosConfig.Components.CloudFormation.BasePath
	default:
		return ""
	}
}

// buildWorkdirPath constructs the workdir path: .workdir/<componentType>/<stack>-<component>/.
func buildWorkdirPath(
	atmosConfig *schema.AtmosConfiguration,
	componentType string,
	component string,
	componentConfig map[string]any,
) (string, error) {
	// Get stack name from component config.
	stack, _ := componentConfig["atmos_stack"].(string)
	if stack == "" {
		return "", errUtils.Build(errUtils.ErrSourceProvision).
			WithExplanation("Stack name required when workdir is enabled").
			WithHint("The 'atmos_stack' field must be present in component config for workdir provisioning").
			Err()
	}

	basePath := atmosConfig.BasePath
	if basePath == "" {
		basePath = "."
	}

	return workdir.BuildPath(basePath, componentType, component, stack, componentConfig)
}
