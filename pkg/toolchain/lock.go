package toolchain

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// LockOptions configures RunLock.
type LockOptions struct {
	MaxConcurrency int
}

// lockResult is the outcome of attempting to lock a single tool.
type lockResult int

const (
	lockResultLocked lockResult = iota
	lockResultFailed
)

// lockOutcome pairs a tool's lock result with its report message. Workers return this
// instead of printing directly so RunLock can report in a stable order rather than
// interleaving concurrent workers' output.
type lockOutcome struct {
	result  lockResult
	message string
}

// RunLock resolves and downloads every tool configured in .tool-versions (or just the
// named tools, if given) to compute a real checksum and write/update its
// toolchain.lock.yaml entry -- without extracting/installing the binary into the real
// toolchain tree. This lets an already-installed project populate or refresh its lock
// file without needing to reinstall every tool with --reinstall first.
//
// Tools are locked concurrently, bounded by opts.MaxConcurrency (must be >= 1).
func RunLock(toolNames []string, opts LockOptions) error {
	defer perf.Track(nil, "toolchain.Lock")()

	if config := GetAtmosConfig(); config != nil && config.Toolchain.FrozenLockFile {
		return errUtils.ErrFrozenLockfile
	}

	if opts.MaxConcurrency < 1 {
		return fmt.Errorf("%w: max concurrency must be at least 1", errUtils.ErrInvalidFlagValue)
	}

	if config := GetAtmosConfig(); config != nil && !config.Toolchain.UseLockFile {
		ui.Warning("toolchain.use_lock_file is not set to true in atmos.yaml -- writing toolchain.lock.yaml, but `atmos toolchain install` won't verify against it until use_lock_file is enabled.")
	}

	filePath := GetToolVersionsFilePath()
	toolVersions, err := LoadToolVersions(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to load %s: %w", errUtils.ErrToolVersionsFileOperation, filePath, err)
	}

	targets, err := resolveLockTargets(toolVersions, toolNames)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		ui.Writef("No artifacts to lock in %s\n", filePath)
		return nil
	}

	ui.Infof("Locking %d tool(s)...", len(targets))

	// runConcurrentBatchWithLiveProgress live-renders a spinner per in-flight tool plus an
	// overall N/M progress bar, exactly like `atmos toolchain install`'s batch mode -- each
	// tool's line prints via the matching ui.* style as soon as it completes, instead of every
	// result being silently buffered and dumped at once after the whole batch finishes.
	outcomes := runConcurrentBatchWithLiveProgress(
		targets,
		opts.MaxConcurrency,
		func(tool toolInfo) string { return fmt.Sprintf("%s/%s@%s", tool.owner, tool.repo, tool.version) },
		lockOneTool,
		func(outcome lockOutcome) (string, batchLineStyle) {
			if outcome.result == lockResultFailed {
				return outcome.message, batchLineError
			}
			return outcome.message, batchLineSuccess
		},
	)
	failed := tallyLockOutcomes(outcomes)
	if failed > 0 {
		return fmt.Errorf("%w: %d tool lock(s) failed", errUtils.ErrToolInstall, failed)
	}
	return nil
}

// tallyLockOutcomes counts each outcome's result and prints the one-line summary. Individual
// per-tool lines are already printed live as each tool completes by
// runConcurrentBatchWithLiveProgress, so this only tallies -- it doesn't print them again.
func tallyLockOutcomes(outcomes []lockOutcome) int {
	var locked, failed int
	for _, outcome := range outcomes {
		switch outcome.result {
		case lockResultLocked:
			locked++
		case lockResultFailed:
			failed++
		}
	}
	var segments []string
	if locked > 0 {
		segments = append(segments, fmt.Sprintf("Locked %d tool(s)", locked))
	}
	if failed > 0 {
		segments = append(segments, fmt.Sprintf("%d failed", failed))
	}
	if len(segments) == 0 {
		segments = append(segments, "Locked 0 tool(s)")
	}
	ui.Writef("%s\n", strings.Join(segments, ", "))
	return failed
}

// resolveLockTargets builds the list of tool@version entries to lock. An empty toolNames
// locks every version configured for every tool in .tool-versions, matching install's own
// per-version granularity (buildToolList expands multi-version lines into one entry per
// version) -- sorted for deterministic reporting, since buildToolList iterates a map.
// Explicit toolNames each resolve to just their default (first) version.
func resolveLockTargets(toolVersions *ToolVersions, toolNames []string) ([]toolInfo, error) {
	installer := NewInstaller()

	all := len(toolNames) == 0
	if all {
		toolNames = slices.Sorted(maps.Keys(toolVersions.Tools))
	}
	targets := make([]toolInfo, 0, len(toolNames))
	for _, name := range toolNames {
		key := name
		versions := toolVersions.Tools[key]
		if !all {
			id, version, err := explicitLockVersion(toolVersions, name, installer.GetResolver())
			if err != nil {
				return nil, err
			}
			key, versions = id, []string{version}
		}
		for _, v := range versions {
			target, err := lockTarget(installer, key, v, all)
			if err != nil {
				return nil, err
			}
			if target != nil && !slices.Contains(targets, *target) {
				targets = append(targets, *target)
			}
		}
	}
	if all {
		sort.Slice(targets, func(i, j int) bool {
			a, b := targets[i], targets[j]
			if a.owner != b.owner {
				return a.owner < b.owner
			}
			if a.repo != b.repo {
				return a.repo < b.repo
			}
			return a.version < b.version
		})
	}
	return targets, nil
}

func explicitLockVersion(manifest *ToolVersions, name string, resolver ToolResolver) (string, string, error) {
	version, err := pathManifestVersion(GetAtmosConfig(), manifest, name)
	if err != nil || version == VersionSystem {
		return name, version, err
	}
	key, version, found := LookupToolVersion(name, manifest, resolver)
	if !found {
		return "", "", fmt.Errorf("%w: tool '%s' not configured in .tool-versions", ErrToolNotFound, name)
	}
	return key, version, nil
}

// System packages have no artifact lock. When permitted, lock their exact
// native fallback so a frozen install can use it on another host.
func lockTarget(inst *Installer, name, version string, all bool) (*toolInfo, error) {
	cfg := GetAtmosConfig()
	if version == VersionSystem {
		if _, err := externalCommandName(cfg, name); err != nil {
			return nil, err
		}
		ui.Infof("Skipped %s (provided by PATH)", name)
		return nil, nil
	}
	recipe, err := SystemRecipe(cfg, name)
	if err != nil {
		return nil, err
	}
	if recipe != nil {
		selection, err := nativeLockSelection(cfg, name, version, recipe.Managers["atmos"])
		if err != nil {
			return nil, err
		}
		if selection.Manager == "" {
			return unavailableLockTarget(name, version, all)
		}
		name, version = recipe.Managers["atmos"], selection.Pin
	}
	owner, repo, err := inst.ParseToolSpecWithVersion(name, version)
	if err != nil {
		if all && recipe == nil {
			return nil, nil
		} // Preserve aggregate lock's handling of unknown native names.
		return nil, fmt.Errorf("%w: failed to resolve tool '%s': %w", errUtils.ErrInvalidToolSpec, name, err)
	}
	return &toolInfo{name: name, owner: owner, repo: repo, version: version}, nil
}

func nativeLockSelection(cfg *schema.AtmosConfiguration, name, version, target string) (*SystemSelection, error) {
	selection := &SystemSelection{Name: name, Request: version}
	if target == "" || (cfg != nil && len(cfg.Toolchain.Prefer) > 0 && !slices.Contains(cfg.Toolchain.Prefer, "atmos")) {
		return selection, nil
	}
	return selection, selectNative(cfg, selection, target, false)
}

func unavailableLockTarget(name, version string, all bool) (*toolInfo, error) {
	message := fmt.Sprintf("%s@%s has no lockable native fallback", name, version)
	if all {
		ui.Warning(message)
		return nil, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrInvalidToolSpec, message)
}

// lockOneTool resolves tool's version (handling "latest"), fetches its registry metadata,
// and downloads+verifies the artifact to write its toolchain.lock.yaml entry. Called
// concurrently by runConcurrentBatchWithLiveProgress's workers, so it must not print directly.
func lockOneTool(tool toolInfo) lockOutcome {
	label := fmt.Sprintf("%s/%s", tool.owner, tool.repo)

	installer := NewInstaller(WithForceLockFile())

	var err error
	if tool.name != "" {
		installer, tool.owner, tool.repo, err = installer.BindToolSpec(tool.name, tool.version)
		if err != nil {
			return lockOutcome{result: lockResultFailed, message: fmt.Sprintf("%s@%s: %v", label, tool.version, err)}
		}
	}
	installer, err = resolveLatestVersionWithSpinner(installer, &tool, true, &spinnerControl{})
	if err != nil {
		return lockOutcome{result: lockResultFailed, message: fmt.Sprintf("%s@%s: failed to resolve version: %v", label, tool.version, err)}
	}
	label = tool.owner + "/" + tool.repo
	registryTool, err := installer.FindTool(tool.owner, tool.repo, tool.version)
	if err != nil {
		return lockOutcome{result: lockResultFailed, message: fmt.Sprintf("%s@%s: %v", label, tool.version, err)}
	}

	if err := installer.LockTool(registryTool, tool.version); err != nil {
		return lockOutcome{result: lockResultFailed, message: fmt.Sprintf("%s@%s: %v", label, tool.version, err)}
	}

	return lockOutcome{result: lockResultLocked, message: fmt.Sprintf("%s@%s locked", label, tool.version)}
}
