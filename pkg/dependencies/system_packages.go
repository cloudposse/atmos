package dependencies

import (
	"context"
	"fmt"
	"maps"
	"slices"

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
		if allowInstall {
			s, err = toolchain.ResolveSystem(context.Background(), cfg, name, deps[name], false)
		} else if s == nil {
			s, err = toolchain.ResolveInstalledSystem(context.Background(), cfg, name, deps[name])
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
		path, err := toolchain.EnsureSystemDependency(cfg, s, allowInstall)
		if err != nil {
			return nil, err
		}
		if err := env.addSystemBinary(name, path); err != nil {
			return nil, err
		}
	}
	return remaining, nil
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
