package exec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Atlantis resolves project.dir against the checkout and autoplan globs against project.dir.
type atlantisPaths struct {
	repository, commandDir, terraformDir, stacksDir string
}

func newAtlantisPaths(config *schema.AtmosConfiguration) (atlantisPaths, error) {
	commandDir := config.BasePathConfigDir
	if commandDir == "" {
		commandDir = strings.Split(config.CliConfigPath, ";")[0]
	}
	commandDir, err := filepath.Abs(commandDir)
	if err != nil {
		return atlantisPaths{}, err
	}
	repository, err := atmosgit.GetRootAt(commandDir)
	if err != nil {
		// Generation is also useful before the project's first git init.
		repository = commandDir
	}
	return atlantisPaths{repository: repository, commandDir: commandDir, terraformDir: config.TerraformDirAbsolutePath, stacksDir: config.StacksBaseAbsolutePath}, nil
}

func (p atlantisPaths) relativeToRepository(target string) (string, error) {
	rel, err := filepath.Rel(p.repository, target)
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q is outside the repository %q", errUtils.ErrAtlantisRepositoryConfig, target, p.repository)
	}
	return filepath.ToSlash(rel), nil
}

func (p atlantisPaths) manifestPath(name string) (string, error) {
	path := filepath.Join(p.stacksDir, filepath.FromSlash(name))
	// Stack processing strips the extension from both manifests and resolved imports.
	if _, err := os.Stat(path + ".yml"); err == nil {
		return path + ".yml", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path + ".yaml", nil
}

func (p atlantisPaths) watchPaths(componentDir, file string, imports []string) ([]string, error) {
	manifests, err := p.watchManifests(file, imports)
	if err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(p.repository, componentDir, "**", "*"), filepath.Join(p.commandDir, "atmos.yaml"), filepath.Join(p.repository, "atlantis.yaml")}
	patterns, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	patterns = append(patterns, manifests...)
	slices.Sort(patterns)
	return slices.Compact(patterns), nil
}

func (p atlantisPaths) watchManifests(file string, imports []string) ([]string, error) {
	paths := make([]string, 0, len(imports)+1)
	for _, name := range append(slices.Clone(imports), file) {
		path, err := p.manifestPath(name)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return p.relativeWatches(paths)
}

func (p atlantisPaths) relativeWatches(paths []string) ([]string, error) {
	for i, path := range paths {
		if _, err := p.relativeToRepository(path); err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(p.commandDir, path)
		if err != nil {
			return nil, err
		}
		paths[i] = filepath.ToSlash(rel)
	}
	return paths, nil
}
