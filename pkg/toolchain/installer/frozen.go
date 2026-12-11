package installer

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// requireFrozenEntry checks policy even for warm binary caches. A cache hit must
// not make a missing project lock entry acceptable in CI.
func (i *Installer) requireFrozenEntry(owner, repo, version string) error {
	if !i.frozenLockFile {
		return nil
	}
	if version == "latest" {
		return fmt.Errorf("%w: latest is not an exact version", errUtils.ErrFrozenLockfile)
	}
	lf, err := loadInstallerLockFile(i.lockFilePath)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrFrozenLockfile, i.lockFilePath, err)
	}
	platform := runtime.GOOS + "_" + runtime.GOARCH
	tool := lf.Tools[owner+"/"+repo]
	if tool != nil && tool.Versions[version] != nil {
		entry := tool.Versions[version].Platforms[platform]
		if entry != nil && entry.Checksum != "" && entry.URL != "" {
			return nil
		}
	}
	return fmt.Errorf("%w: %s has no complete entry for %s/%s@%s (%s); run atmos toolchain lock with frozen mode disabled",
		errUtils.ErrFrozenLockfile, i.lockFilePath, owner, repo, version, platform)
}

// CheckFrozenEntry applies the same artifact policy to native fallbacks.
func (i *Installer) CheckFrozenEntry(owner, repo, version string) error {
	defer perf.Track(nil, "installer.Installer.CheckFrozenEntry")()
	return i.requireFrozenEntry(owner, repo, version)
}

// LockedVersions lists versions that have a complete artifact for this platform.
func (i *Installer) LockedVersions(owner, repo string) ([]string, error) {
	defer perf.Track(nil, "installer.Installer.LockedVersions")()
	if i.lockFilePath == "" {
		return nil, nil
	}
	f, err := loadInstallerLockFile(i.lockFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []string
	if tool := f.Tools[owner+"/"+repo]; tool != nil {
		for v, entry := range tool.Versions {
			if entry != nil {
				if p := entry.Platforms[runtime.GOOS+"_"+runtime.GOARCH]; p != nil && p.Checksum != "" && p.URL != "" {
					result = append(result, v)
				}
			}
		}
	}
	return result, nil
}

// BoundSource describes the catalog and backend selected for this installer.
func (i *Installer) BoundSource() (string, string) {
	defer perf.Track(nil, "installer.Installer.BoundSource")()
	if i.selectedID == "" {
		return "", ""
	}
	return i.selectedRegistry, "aqua:" + i.selectedID
}
