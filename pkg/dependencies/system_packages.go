package dependencies

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

// resolveSystemDependencies separates host requirements before the native
// installer receives its input. A header-only package contributes no PATH entry.
func resolveSystemDependencies(env *ToolchainEnvironment, cfg *schema.AtmosConfiguration, deps map[string]string, allowInstall bool, installed map[string]*toolchain.SystemSelection) (map[string]string, error) {
	remaining := deps
	copied := false
	for _, name := range slices.Sorted(maps.Keys(deps)) {
		s := installed[name]
		var err error
		if s == nil {
			s, err = selectDependency(cfg, name, deps[name], allowInstall)
		}
		if err != nil {
			return nil, fmt.Errorf("dependency %s: %w", name, err)
		}
		if s == nil {
			continue
		}
		if !copied {
			remaining = maps.Clone(deps)
			copied = true
		}
		delete(remaining, name)
		if err := env.addSelectedDependency(cfg, s, allowInstall); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}

// selectDependency resolves PATH requests before checking any package provider.
func selectDependency(cfg *schema.AtmosConfiguration, name, version string, allowInstall bool) (*toolchain.SystemSelection, error) {
	if version == toolchain.VersionSystem {
		return toolchain.ResolvePathRequest(cfg, name, version)
	}
	if allowInstall {
		return toolchain.ResolveSystem(context.Background(), cfg, name, version, false)
	}
	return toolchain.ResolveInstalledSystem(context.Background(), cfg, name, version)
}

func (env *ToolchainEnvironment) addSelectedDependency(cfg *schema.AtmosConfiguration, s *toolchain.SystemSelection, allowInstall bool) error {
	if s.Request == toolchain.VersionSystem {
		path, err := s.PathExecutable()
		if err != nil {
			return err
		}
		env.protectCommand(s.Package, path)
		return env.recordSelection(s.Name, path, s.Package)
	}
	path, err := toolchain.EnsureSystemDependency(cfg, s, allowInstall)
	if err != nil {
		return err
	}
	return env.addSystemBinary(s.Name, path)
}

func (env *ToolchainEnvironment) addSystemBinary(name, path string) error {
	if path == "" {
		return nil
	}
	if err := env.recordSelection(name, path); err != nil {
		return err
	}
	dir, err := toolchain.SystemBinaryDir(path)
	if err != nil {
		return err
	}
	if !slices.Contains(env.dirs, dir) {
		env.dirs = append(env.dirs, dir)
	}
	return nil
}

func (env *ToolchainEnvironment) protectCommand(name, binary string) {
	if env.protected == nil {
		env.protected = make(map[string]string)
	}
	env.protected[name] = binary
}

// A directory already selected for another package may bundle this package's
// primary executable. Isolate the primary in that case, keeping both packages'
// other entrypoints in their original order.
func (env *ToolchainEnvironment) checkBundledCommand(binary string) {
	dir, name := filepath.Dir(binary), filepath.Base(binary)
	if runtime.GOOS == "windows" {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	for _, earlier := range env.dirs {
		if earlier == dir {
			return
		}
		if _, err := exec.LookPath(filepath.Join(earlier, name)); err == nil {
			env.protectCommand(name, binary)
			return
		}
	}
}

// RebasePath preserves executable selections when a component supplies a replacement PATH.
func (env *ToolchainEnvironment) RebasePath(base string) (string, error) {
	defer perf.Track(nil, "dependencies.ToolchainEnvironment.RebasePath")()
	_, path, err := env.selectedCommandDirs(env.PrependToPath(base))
	return path, err
}

// Expose only the selected executable when a different PATH entry shadows it.
func (env *ToolchainEnvironment) selectedCommandDirs(path string) ([]string, string, error) {
	var dirs []string
	for _, name := range sortedKeys(env.protected) {
		dir, err := toolchain.ExternalBinaryDir(name, env.protected[name], path)
		if err != nil {
			return nil, "", err
		}
		if dir != "" {
			dirs = append([]string{dir}, dirs...)
			path = envpkg.PrependToPath(path, dir)
		}
	}
	return dirs, path, nil
}
