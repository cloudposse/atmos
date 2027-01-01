package downloader

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	gitDirName          = ".git"
	gitConfigFileName   = "config"
	gitHeadFileName     = "HEAD"
	gitModulesDirName   = "modules"
	gitRemoteSection    = "remote"
	gitSubmoduleSection = "submodule"
)

// gitURLKeys are, per config section, the options that hold a URL git connects to.
var gitURLKeys = map[string][]string{
	gitRemoteSection:    {"url", "pushurl"},
	gitSubmoduleSection: {"url"},
}

// StripCloneRemoteCredentials removes credentials from the URLs recorded in the git config files
// of the clone at repoDir. A clone made from a URL with a token in its userinfo
// (e.g. https://x-access-token:<token>@github.com/org/repo.git) keeps that URL as
// remote.origin.url, and submodules with relative URLs inherit it (submodule.<name>.url in
// .git/config, and remote.origin.url in each .git/modules/**/config). This rewrites those URLs
// without the credentials. Every other setting is kept. A directory without a .git directory
// (not a git clone) is left as is.
//
// Run it only when the clone is not fetched through its remotes again: later fetches would no
// longer send the removed credentials.
func StripCloneRemoteCredentials(repoDir string) error {
	defer perf.Track(nil, "downloader.StripCloneRemoteCredentials")()

	gitDir := filepath.Join(repoDir, gitDirName)
	info, err := os.Stat(gitDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return gitRemoteCredentialsError(err)
	}
	if err != nil || !info.IsDir() {
		return nil
	}
	if err := stripConfigFileCredentials(filepath.Join(gitDir, gitConfigFileName)); err != nil {
		return err
	}
	return stripSubmoduleConfigCredentials(filepath.Join(gitDir, gitModulesDirName))
}

// stripSubmoduleConfigCredentials rewrites the git config file of every submodule repository under
// modulesDir, where git keeps the repositories of (nested) submodules. Only a repository's own config file
// is read: a branch or reflog named "config" under refs/ or logs/ is not git configuration.
func stripSubmoduleConfigCredentials(modulesDir string) error {
	entries, err := os.ReadDir(modulesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return gitRemoteCredentialsError(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := stripSubmoduleDirCredentials(filepath.Join(modulesDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// stripSubmoduleDirCredentials rewrites the config file of the submodule repository at dir and of the
// submodules nested in it. A directory that is not a repository is a level of a submodule name with "/"
// (e.g. modules/libs/child), so the repositories below it are processed.
func stripSubmoduleDirCredentials(dir string) error {
	if !isGitRepositoryDir(dir) {
		return stripSubmoduleConfigCredentials(dir)
	}
	if err := stripConfigFileCredentials(filepath.Join(dir, gitConfigFileName)); err != nil {
		return err
	}
	return stripSubmoduleConfigCredentials(filepath.Join(dir, gitModulesDirName))
}

// isGitRepositoryDir reports whether dir is a git repository directory, which always holds a HEAD file.
func isGitRepositoryDir(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, gitHeadFileName))
	return err == nil && info.Mode().IsRegular()
}

// stripConfigFileCredentials removes credentials from the URLs in the git config file at
// configPath. A missing file is left as is; the file is written only when a value changes.
func stripConfigFileCredentials(configPath string) error {
	info, err := os.Stat(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return gitRemoteCredentialsError(err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return gitRemoteCredentialsError(err)
	}

	cfg := gitconfig.New()
	if err := gitconfig.NewDecoder(bytes.NewReader(data)).Decode(cfg); err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrGitRemoteCredentials, configPath, err)
	}

	if !stripRemoteURLCredentials(cfg) {
		return nil
	}

	var out bytes.Buffer
	if err := gitconfig.NewEncoder(&out).Encode(cfg); err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrGitRemoteCredentials, configPath, err)
	}
	if err := os.WriteFile(configPath, out.Bytes(), info.Mode().Perm()); err != nil {
		return gitRemoteCredentialsError(err)
	}
	return nil
}

// stripRemoteURLCredentials removes credentials from every remote and submodule URL option in
// cfg and reports whether any value changed.
func stripRemoteURLCredentials(cfg *gitconfig.Config) bool {
	changed := false
	for _, section := range cfg.Sections {
		keys := urlKeysFor(section)
		if keys == nil {
			continue
		}
		for _, sub := range section.Subsections {
			for _, opt := range sub.Options {
				if !isURLKey(opt, keys) {
					continue
				}
				if clean := StripURLCredentials(opt.Value); clean != opt.Value {
					opt.Value = clean
					changed = true
				}
			}
		}
	}
	return changed
}

// urlKeysFor returns the URL option names of section, or nil when it has none.
func urlKeysFor(section *gitconfig.Section) []string {
	for name, keys := range gitURLKeys {
		if section.IsName(name) {
			return keys
		}
	}
	return nil
}

// isURLKey reports whether opt is one of keys.
func isURLKey(opt *gitconfig.Option, keys []string) bool {
	for _, key := range keys {
		if opt.IsKey(key) {
			return true
		}
	}
	return false
}

// gitRemoteCredentialsError wraps err with ErrGitRemoteCredentials.
func gitRemoteCredentialsError(err error) error {
	return fmt.Errorf("%w: %w", errUtils.ErrGitRemoteCredentials, err)
}
