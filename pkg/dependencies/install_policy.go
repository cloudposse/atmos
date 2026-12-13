package dependencies

import (
	"fmt"
	"strings"

	"al.essio.dev/pkg/shellescape"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

// InstallPolicy returns the validated toolchain.install policy. An unset policy is
// auto. A nil configuration is auto as well, so callers without a loaded
// configuration behave like a project with the default.
//
// An unknown value fails loudly instead of falling back to a default, because a
// typo in a policy that gates downloads must never be guessed at.
func InstallPolicy(atmosConfig *schema.AtmosConfiguration) (schema.ToolchainInstall, error) {
	defer perf.Track(atmosConfig, "dependencies.InstallPolicy")()

	if atmosConfig == nil {
		return schema.ToolchainInstallAuto, nil
	}
	policy := atmosConfig.Toolchain.Install
	if !policy.IsValid() {
		return "", invalidInstallPolicyError(policy)
	}
	return atmosConfig.Toolchain.EffectiveInstall(), nil
}

// InstallsAutomatically reports whether the toolchain.install policy allows Atmos
// to download tools without an explicit `atmos toolchain install`. It is false
// only for the never policy.
func InstallsAutomatically(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	defer perf.Track(atmosConfig, "dependencies.InstallsAutomatically")()

	policy, err := InstallPolicy(atmosConfig)
	if err != nil {
		return false, err
	}
	return policy != schema.ToolchainInstallNever, nil
}

// invalidInstallPolicyError reports the invalid value with the supported policies and override locations.
func invalidInstallPolicyError(policy schema.ToolchainInstall) error {
	values := make([]string, 0, len(schema.ToolchainInstallValues))
	for _, value := range schema.ToolchainInstallValues {
		values = append(values, string(value))
	}
	return errUtils.Build(errUtils.ErrInvalidToolchainInstall).
		WithExplanationf("`%s` is not a valid toolchain.install value.", policy).
		WithHintf("Set `toolchain.install` (or `ATMOS_TOOLCHAIN_INSTALL`) to one of: %s", strings.Join(values, ", ")).
		WithContext("value", string(policy)).
		Err()
}

// requireInstalled turns the plan's explicit dependencies into PATH-only entries
// for the never policy. Nothing may be installed, so a dependency that is not
// installed is an error. Version constraints resolve against installed versions.
func requireInstalled(plan *toolPlan, ids *toolIdentity) error {
	var missing []declaration
	resolved := make(map[string]string, len(plan.install))
	for _, tool := range sortedKeys(plan.install) {
		version := plan.install[tool]
		_, system, err := ids.declarationIdentity(tool, version)
		if err != nil {
			return err
		}
		if system || version == toolchain.VersionSystem {
			resolved[tool] = version
			continue
		}
		id, err := ids.identity(tool, version, true)
		if err != nil {
			return fmt.Errorf("resolve dependency %q: %w", tool, err)
		}
		installed, ok := ids.installedKey(tool, id, version)
		if !ok {
			missing = append(missing, declaration{name: tool, version: version})
			continue
		}
		resolved[tool] = installed
	}
	if len(missing) > 0 {
		return notInstalledError(missing)
	}

	plan.install = nil
	for tool, version := range resolved {
		plan.present[tool] = version
	}
	return nil
}

// notInstalledError lists unavailable explicit dependencies and explains how to install them.
func notInstalledError(missing []declaration) error {
	b := errUtils.Build(errUtils.ErrToolNotInstalled)
	labels := make([]string, 0, len(missing))
	for _, dep := range missing {
		labels = append(labels, dep.name+" "+dep.version)
		if isConstraint(dep.version) && validSemverConstraint(dep.version) {
			b.WithHintf("Choose a version matching `%s` and replace VERSION in `atmos toolchain install %s`", dep.version, shellescape.Quote(dep.name+"@VERSION"))
		} else {
			b.WithHintf("Run `atmos toolchain install %s`", shellescape.Quote(dep.name+"@"+dep.version))
		}
	}
	tools := strings.Join(labels, ", ")
	return b.WithExplanationf("These dependencies are not installed: %s.", tools).
		WithHint("Set `toolchain.install` to `declared` or `auto` to let Atmos install dependencies automatically").
		WithContext("tools", tools).
		Err()
}

// installedOnly keeps the entries of deps whose tool is installed. It is the
// lenient counterpart of requireInstalled for callers that hand over a whole
// manifest rather than explicit dependencies: tools that are not installed, or
// that cannot be resolved, are skipped.
func installedOnly(deps map[string]string, ids *toolIdentity) map[string]string {
	present := make(map[string]string, len(deps))
	for _, tool := range sortedKeys(deps) {
		id, err := ids.identity(tool, deps[tool], true)
		if err != nil {
			log.Debug("Skipping tool: cannot be resolved and toolchain.install is never", logKeyTool, tool, "error", err)
			continue
		}
		version, ok := ids.installedKey(tool, id, strings.TrimSpace(deps[tool]))
		if !ok {
			log.Debug("Skipping tool: not installed and toolchain.install is never", logKeyTool, tool)
			continue
		}
		present[tool] = version
	}
	return present
}
