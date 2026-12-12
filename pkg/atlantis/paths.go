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
	configWatches, configDirs                       []string
	explicitConfig                                  bool
}

func newAtlantisPaths(config *schema.AtmosConfiguration) (*atlantisPaths, error) {
	commandDir := config.BasePathConfigDir
	if commandDir == "" {
		commandDir = strings.Split(config.CliConfigPath, ";")[0]
	}
	commandDir, err := filepath.Abs(commandDir)
	if err != nil {
		return nil, fmt.Errorf("%w: locating command directory: %w", errUtils.ErrAtlantisRepositoryConfig, err)
	}
	repository, err := atmosgit.GetRootAt(commandDir)
	if err != nil {
		// Generation is also useful before the project's first git init.
		repository = commandDir
	}
	paths := &atlantisPaths{repository: repository, commandDir: commandDir, terraformDir: config.TerraformDirAbsolutePath, stacksDir: config.StacksBaseAbsolutePath}
	sources := config.CLIConfigSources
	paths.explicitConfig = len(sources.SelectedFiles)+len(sources.SelectedDirs) > 0
	paths.configDirs = slices.Clone(sources.SelectedDirs)
	for _, file := range sources.SelectedFiles {
		paths.configDirs = append(paths.configDirs, filepath.Dir(file))
	}
	// A newly added atmos.yaml takes precedence over .atmos.yaml in a
	// --config-path directory. An explicit --config file has no alternate.
	configFiles := slices.Clone(sources.Loaded)
	for _, dir := range sources.SelectedDirs {
		configFiles = append(configFiles, filepath.Join(dir, cfg.AtmosConfigFileName), filepath.Join(dir, cfg.DotAtmosConfigFileName))
	}
	paths.configWatches, err = paths.watchConfigs(configFiles)
	if err != nil {
		return nil, err
	}
	return paths, nil
}

func (p *atlantisPaths) relativeToRepository(target string) (string, error) {
	// Git may return the physical checkout while Atmos retains an alias such
	// as /var on macOS. Resolve the existing prefix even for future files and globs.
	root := filesystem.EvalSymlinksBestEffort(p.repository)
	rel, err := filepath.Rel(root, filesystem.EvalSymlinksBestEffort(target))
	if err != nil {
		return "", fmt.Errorf("%w: resolving %q against the checkout: %w", errUtils.ErrAtlantisRepositoryConfig, target, err)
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
		return fmt.Errorf("%w: resolving output path %q: %w", errUtils.ErrAtlantisRepositoryConfig, output, err)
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
	paths := []string{filepath.Join(p.repository, componentDir, "**", "*"), atlantisFile}
	if !p.explicitConfig {
		paths = append(paths, filepath.Join(p.commandDir, "atmos.yaml"))
	}
	patterns, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	patterns = append(patterns, manifests...)
	dirs := append(slices.Clone(p.configDirs), p.commandDir, p.repository)
	slices.Sort(dirs)
	for _, dir := range slices.Compact(dirs) {
		fragments, err := p.watchFragmentDirs(dir)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, fragments...)
	}
	// Existing recursive watches already cover conventional config fragments.
	for _, watch := range p.configWatches {
		if !slices.ContainsFunc(patterns, func(pattern string) bool {
			dir, recursive := strings.CutSuffix(pattern, "/**/*")
			return recursive && strings.HasPrefix(watch, dir+"/")
		}) {
			patterns = append(patterns, watch)
		}
	}
	slices.Sort(patterns)
	return slices.Compact(patterns), nil
}

// watchConfigs includes repository-local merged inputs. Machine-local and downloaded
// configurations outside the checkout cannot be watched by Atlantis.
func (p *atlantisPaths) watchConfigs(files []string) ([]string, error) {
	root := filesystem.EvalSymlinksBestEffort(p.repository)
	var paths, links []string
	for _, path := range files {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("%w: locating config %q: %w", errUtils.ErrAtlantisRepositoryConfig, path, err)
		}
		rel, err := filepath.Rel(root, filesystem.EvalSymlinksBestEffort(absolute))
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		paths = append(paths, absolute)
		_, entries, err := p.configPath(absolute)
		if err != nil {
			return nil, err
		}
		links = append(links, entries...)
	}
	watches, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	return append(watches, links...), nil
}

// configPath preserves the spelling of links inside the checkout. The loader
// anchors a relative base_path to the selected filename, even when an ancestor
// is a symlink. Resolve the checkout boundary and validate each selected prefix.
func (p *atlantisPaths) configPath(path string) (string, []string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", nil, fmt.Errorf("%w: locating config %q: %w", errUtils.ErrAtlantisRepositoryConfig, path, err)
	}
	local := "."
	var links []string
	for {
		physical, err := p.relativeToRepository(dir)
		if err != nil {
			return "", nil, err
		}
		if physical == "." {
			break
		}
		_, link, err := p.inspectWatchPath(dir)
		if err != nil {
			return "", nil, err
		}
		if link != "" {
			links = append(links, link)
		}
		local = filepath.Join(filepath.Base(dir), local)
		dir = filepath.Dir(dir)
	}
	project, err := p.relativeToRepository(p.commandDir)
	if err != nil {
		return "", nil, err
	}
	relative, err := filepath.Rel(project, local)
	if err != nil {
		return "", nil, fmt.Errorf("%w: locating project-relative config %q: %w", errUtils.ErrAtlantisRepositoryConfig, path, err)
	}
	return filepath.ToSlash(relative), links, nil
}

func (p *atlantisPaths) watchFragmentDirs(dir string) ([]string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: locating fragment directory: %w", errUtils.ErrAtlantisRepositoryConfig, err)
	}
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
		candidates := manifestCandidates(base)
		for _, candidate := range candidates {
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
			paths = append(paths, candidates[0])
		}
	}
	targets, err := p.relativeWatches(paths)
	if err != nil {
		return nil, err
	}
	return append(targets, linkWatches...), nil
}

// The loader strips the final extension. For foo.yaml.tmpl this leaves foo.yaml.
func manifestCandidates(base string) []string {
	switch filepath.Ext(base) {
	case ".yaml", ".yml":
		// A regular manifest may itself have a double extension.
		return []string{base + ".tmpl", base + ".yaml", base + ".yml"}
	default:
		return []string{base + ".yaml", base + ".yml", base + ".yaml.tmpl", base + ".yml.tmpl"}
	}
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
			return nil, fmt.Errorf("%w: resolving project-relative path %q: %w", errUtils.ErrAtlantisRepositoryConfig, path, err)
		}
		paths[i] = filepath.ToSlash(rel)
	}
	return paths, nil
}
