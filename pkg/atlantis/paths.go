package atlantis

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/filesystem"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Atlantis resolves project.dir against the checkout and autoplan globs against project.dir.
type atlantisPaths struct {
	repository, commandDir, terraformDir, stacksDir string
	outputFile                                      string
}

func newAtlantisPaths(config *schema.AtmosConfiguration) (*atlantisPaths, error) {
	commandDir := config.BasePathConfigDir
	if commandDir == "" {
		commandDir = strings.Split(config.CliConfigPath, ";")[0]
	}
	commandDir, err := filepath.Abs(commandDir)
	if err != nil {
		return nil, err
	}
	repository, err := atmosgit.GetRootAt(commandDir)
	if err != nil {
		// Generation is also useful before the project's first git init.
		repository = commandDir
	}
	return &atlantisPaths{repository: repository, commandDir: commandDir, terraformDir: config.TerraformDirAbsolutePath, stacksDir: config.StacksBaseAbsolutePath}, nil
}

func (p *atlantisPaths) relativeToRepository(target string) (string, error) {
	// Git may return the physical checkout while Atmos retains an alias such
	// as /var on macOS. Resolve the existing prefix even for future files and globs.
	root := filesystem.EvalSymlinksBestEffort(p.repository)
	rel, err := filepath.Rel(root, filesystem.EvalSymlinksBestEffort(target))
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q is outside the repository %q", errUtils.ErrAtlantisRepositoryConfig, target, p.repository)
	}
	return filepath.ToSlash(rel), nil
}

// Output filenames are relative to the caller's working directory. Exporting the
// configuration elsewhere still targets the usual Atlantis file in the checkout.
func (p *atlantisPaths) setOutputPath(output string) error {
	if output == "" {
		return nil
	}
	absolute, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	if _, err := p.relativeToRepository(absolute); err == nil {
		p.outputFile = absolute
	}
	return nil
}

func (p *atlantisPaths) watchPaths(componentDir, file string, imports []string) ([]string, error) {
	manifests, err := p.watchManifests(file, imports)
	if err != nil {
		return nil, err
	}
	atlantisFile := p.outputFile
	if atlantisFile == "" {
		atlantisFile = filepath.Join(p.repository, "atlantis.yaml")
	}
	paths := []string{filepath.Join(p.repository, componentDir, "**", "*"), filepath.Join(p.commandDir, "atmos.yaml"), atlantisFile}
	patterns, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	patterns = append(patterns, manifests...)
	for _, dir := range slices.Compact([]string{p.commandDir, p.repository}) {
		fragments, err := p.watchFragmentDirs(dir)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, fragments...)
	}
	slices.Sort(patterns)
	return slices.Compact(patterns), nil
}

func (p *atlantisPaths) watchFragmentDirs(dir string) ([]string, error) {
	var globs, links []string
	for _, name := range []string{cfg.AtmosDefaultImportsDirName, cfg.DotAtmosDefaultImportsDirName} {
		path := filepath.Join(dir, name)
		globs = append(globs, filepath.Join(path, "**", "*"))
		_, link, err := p.inspectWatchPath(path)
		if err != nil {
			return nil, err
		}
		if link != "" {
			links = append(links, link)
		}
	}
	targets, err := p.relativeWatches(globs)
	if err != nil {
		return nil, err
	}
	return append(targets, links...), nil
}

// inspectWatchPath reports existence and, for a symlink, the entry tracked by Git.
func (p *atlantisPaths) inspectWatchPath(path string) (exists bool, link string, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("%w: %w", errUtils.ErrAtlantisRepositoryConfig, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true, "", nil
	}
	// Resolve checkout aliases in the parent only, preserving the link name.
	dirs, err := p.relativeWatches([]string{filepath.Dir(path)})
	if err != nil {
		return false, "", err
	}
	return true, filepath.ToSlash(filepath.Join(dirs[0], filepath.Base(path))), nil
}

func (p *atlantisPaths) watchManifests(file string, imports []string) ([]string, error) {
	var paths, linkWatches []string
	for _, name := range append(slices.Clone(imports), file) {
		base := filepath.Join(p.stacksDir, filepath.FromSlash(name))
		if err := validateAtlantisManifestDir(filepath.Dir(base)); err != nil {
			return nil, err
		}
		// The loader strips extensions from manifests and imports. Both candidates
		// can exist even when only one is selected in stacks.included_paths.
		found := false
		for _, ext := range []string{".yaml", ".yml"} {
			candidate := base + ext
			exists, link, err := p.inspectWatchPath(candidate)
			if err != nil {
				return nil, err
			}
			if !exists {
				continue
			}
			paths = append(paths, candidate)
			found = true
			if link != "" {
				linkWatches = append(linkWatches, link)
			}
		}
		if !found {
			paths = append(paths, base+".yaml")
		}
	}
	targets, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	return append(targets, linkWatches...), nil
}

// On Windows, looking up a child of a regular file can report "not found".
// A missing manifest may be watched, but its existing parent must be a directory.
func validateAtlantisManifestDir(dir string) error {
	for {
		info, err := os.Stat(dir)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%w: manifest parent %q is not a directory", errUtils.ErrAtlantisRepositoryConfig, dir)
			}
			return nil
		}
		parent := filepath.Dir(dir)
		if !errors.Is(err, os.ErrNotExist) || parent == dir {
			return fmt.Errorf("%w: %w", errUtils.ErrAtlantisRepositoryConfig, err)
		}
		dir = parent
	}
}

func (p *atlantisPaths) relativeWatches(paths []string) ([]string, error) {
	project, err := p.relativeToRepository(p.commandDir)
	if err != nil {
		return nil, err
	}
	for i, path := range paths {
		target, err := p.relativeToRepository(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(project, target)
		if err != nil {
			return nil, err
		}
		paths[i] = filepath.ToSlash(rel)
	}
	return paths, nil
}
