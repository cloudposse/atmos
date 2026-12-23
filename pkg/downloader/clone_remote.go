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
	gitDirName        = ".git"
	gitConfigFileName = "config"
	gitRemoteSection  = "remote"
)

// gitRemoteURLKeys are the remote options that hold a URL git connects to.
var gitRemoteURLKeys = []string{"url", "pushurl"}

// StripCloneRemoteCredentials removes credentials from the remote URLs recorded in the
// .git/config of the clone at repoDir. A clone made from a URL with a token in its userinfo
// (e.g. https://x-access-token:<token>@github.com/org/repo.git) keeps that URL as
// remote.origin.url; this rewrites it to the same URL without the credentials. Every other
// setting in the file is kept. A directory without a .git/config (not a git clone) is left as is.
//
// Run it only when the clone is not fetched through its remote again: later fetches would no
// longer send the removed credentials.
func StripCloneRemoteCredentials(repoDir string) error {
	defer perf.Track(nil, "downloader.StripCloneRemoteCredentials")()

	configPath := filepath.Join(repoDir, gitDirName, gitConfigFileName)
	info, err := os.Stat(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrGitRemoteCredentials, err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrGitRemoteCredentials, err)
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
		return fmt.Errorf("%w: %w", errUtils.ErrGitRemoteCredentials, err)
	}
	return nil
}

// stripRemoteURLCredentials removes credentials from every remote URL option in cfg and reports
// whether any value changed.
func stripRemoteURLCredentials(cfg *gitconfig.Config) bool {
	changed := false
	for _, section := range cfg.Sections {
		if !section.IsName(gitRemoteSection) {
			continue
		}
		for _, sub := range section.Subsections {
			for _, opt := range sub.Options {
				if !isRemoteURLKey(opt) {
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

// isRemoteURLKey reports whether opt is a remote option that holds a URL.
func isRemoteURLKey(opt *gitconfig.Option) bool {
	for _, key := range gitRemoteURLKeys {
		if opt.IsKey(key) {
			return true
		}
	}
	return false
}
