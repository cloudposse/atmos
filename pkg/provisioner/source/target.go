package source

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/autoinit"
)

// Target is the directory the source provisioner populates for one component instance.
//
// It is resolved by a single function, ResolveTarget, shared by the runtime (AutoProvisionSource,
// used by render/deploy/plan) and by the `source pull` / `source delete` commands, so the commands
// always act on exactly the directory the runtime reads from.
type Target struct {
	policy         publicationPolicy
	kind           string
	customWorkdir  bool
	runtimeDataDir string
	runtimeRoot    string
	// Instance is the stack component identity owning a source workdir.
	Instance string
	// EnforceOwner rejects reuse of an explicit workdir owned by another instance.
	EnforceOwner bool
	// Dir is the absolute or base-path-relative destination directory.
	Dir string
	// IsWorkdir reports that Dir is an isolated per-instance workdir rather than a shared
	// components/<type>/<component> directory.
	IsWorkdir bool
	// Component is the resolved component name (the base component, i.e. metadata.component, not
	// the instance name) that names the directory outside workdir mode.
	Component string
}

// ResolveTarget resolves where the source provisioner places a component's source.
//
// The component name is taken from the component configuration the same way AutoProvisionSource
// takes it (the base component: "component", then "metadata.component", then the instance name
// "atmos_component"); fallbackComponent is used only when the configuration carries no name at all.
// Unsafe names (absolute, volume-qualified, or escaping the components directory) are rejected
// before any filesystem path is built. Placement honors provision.workdir.enabled and
// working_directory exactly as the runtime does.
func ResolveTarget(
	atmosConfig *schema.AtmosConfiguration,
	componentType string,
	fallbackComponent string,
	componentConfig map[string]any,
) (*Target, error) {
	defer perf.Track(atmosConfig, "source.ResolveTarget")()

	target, err := resolveTargetPath(atmosConfig, componentType, fallbackComponent, componentConfig)
	if err != nil {
		return nil, err
	}
	return ownedTarget(target, componentConfig)
}

// ResolveProvisionPath defers checkout ownership reads until the caller holds
// the publication lock. Never use the returned path alone to authorize writes.
func ResolveProvisionPath(config *schema.AtmosConfiguration, kind, component string, section map[string]any) (*Target, error) {
	defer perf.Track(nil, "source.ResolveProvisionPath")()

	target, err := resolveTargetPath(config, kind, component, section)
	if err != nil || target.policy == verifiedCheckout {
		return target, err
	}
	return ownedTarget(target, section)
}

func ownedTarget(target *Target, section map[string]any) (*Target, error) {
	stack, _ := section["atmos_stack"].(string)
	if err := validateTargetOwner(target, stack); err != nil {
		return nil, err
	}
	return target, nil
}

func resolveTargetPath(
	atmosConfig *schema.AtmosConfiguration,
	componentType string,
	fallbackComponent string,
	componentConfig map[string]any,
) (*Target, error) {
	defer perf.Track(atmosConfig, "source.resolveTargetPath")()

	component := extractComponentName(componentConfig)
	if component == "" {
		component = fallbackComponent
	}
	if component == "" {
		return nil, errUtils.Build(errUtils.ErrSourceProvision).
			WithExplanation("Component name not found in configuration").
			Err()
	}
	if err := validateComponentName(component); err != nil {
		return nil, err
	}

	dir, isWorkdir, err := determineSourceTargetDirectory(atmosConfig, componentType, component, componentConfig)
	if err != nil {
		return nil, err
	}
	instance, _ := componentConfig["atmos_component"].(string)
	if instance == "" {
		instance = fallbackComponent
	}
	if instance == "" {
		instance = component
	}
	enforceOwner, err := enforceSourceWorkdirOwner(atmosConfig, componentConfig, isWorkdir)
	if err != nil {
		return nil, err
	}
	target := &Target{kind: componentType, policy: policyFor(componentType), Dir: dir, IsWorkdir: isWorkdir, Component: component, Instance: instance, EnforceOwner: enforceOwner}
	if err := setCustomWorkdir(target, atmosConfig, componentConfig); err != nil {
		return nil, err
	}
	return target, nil
}

func setCustomWorkdir(target *Target, atmosConfig *schema.AtmosConfiguration, componentConfig map[string]any) error {
	if !target.EnforceOwner {
		return nil
	}
	generated, buildErr := buildWorkdirPath(atmosConfig, target.kind, target.Component, componentConfig)
	if buildErr != nil {
		return buildErr
	}
	canonical, absErr := filepath.Abs(generated)
	if absErr != nil {
		return absErr
	}
	target.customWorkdir = !sameWorkdir(canonical, target.Dir)
	if target.policy != terraformRuntime {
		return nil
	}
	root, err := customRuntimeRoot(target.Dir, componentConfig)
	if err != nil {
		return err
	}
	target.runtimeRoot = root
	target.runtimeDataDir = resolveRuntimeDataDir(root, atmosConfig, componentConfig)
	return nil
}

func customRuntimeRoot(root string, componentConfig map[string]any) (string, error) {
	metadata, _ := componentConfig["metadata"].(map[string]any)
	subdir, _ := metadata["source_subdir"].(string)
	if subdir == "" {
		return legacyRuntimeRoot(root, metadata), nil
	}
	if !safeSourceRelative(filepath.ToSlash(subdir)) {
		return "", errUtils.ErrSourceInvalidSpec
	}
	return filepath.Join(root, subdir), nil
}

// Legacy module hints select an existing directory within the checkout.
func legacyRuntimeRoot(root string, metadata map[string]any) string {
	hint, _ := metadata["component"].(string)
	clean := filepath.Clean(hint)
	if !safeSourceRelative(filepath.ToSlash(clean)) {
		return root
	}
	candidate := filepath.Join(root, clean)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return root
}

// validateComponentName rejects component names that cannot safely name a directory under the
// components base path: absolute paths (Unix, UNC, or Windows drive-qualified, regardless of the
// host OS so a manifest behaves the same everywhere) and names that climb out of the base path.
// Without it an absolute metadata.component such as "/Users/me/x" is silently re-rooted under
// components/<type>/ by filepath.Join, leaving a junk tree that the runtime then cannot use.
func validateComponentName(name string) error {
	reject := func(reason string) error {
		return errUtils.Build(fmt.Errorf("%w: component `%s` %s", errUtils.ErrSourceComponentNameInvalid, name, reason)).
			WithHint("Set `metadata.component` to a path relative to the components directory, for example `vpc` or `networking/vpc`").
			WithContext("component", name).
			Err()
	}

	if filepath.IsAbs(name) || filepath.VolumeName(name) != "" ||
		strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || hasDriveLetterPrefix(name) {
		return reject("is an absolute path")
	}

	cleaned := path.Clean(strings.ReplaceAll(name, `\`, "/"))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return reject("escapes the components directory")
	}
	return nil
}

// hasDriveLetterPrefix reports a Windows drive-qualified name such as "C:\x" or "c:/x" or "C:x".
func hasDriveLetterPrefix(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	c := name[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// Match the subprocess environment, including explicit empty overrides.
func resolveRuntimeDataDir(dir string, config *schema.AtmosConfiguration, section map[string]any) string {
	return autoinit.DataDir(dir, func(key string) (string, bool) {
		switch values := section["env"].(type) {
		case map[string]any:
			// As in env.ConvertEnvVars, a null override is omitted, but an
			// explicit empty string clears an inherited value.
			if value, ok := values[key]; ok && value != nil && value != "null" {
				return fmt.Sprint(value), true
			}
		case map[string]string:
			if value, ok := values[key]; ok && value != "null" {
				return value, true
			}
		}
		if config != nil {
			value, ok := config.Env[key]
			return value, ok
		}
		return "", false
	})
}
