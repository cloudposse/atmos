package install

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/perf"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	pluginplatform "github.com/cloudposse/atmos/pkg/plugin/platform"
)

// Purge evicts only the locked release for the selected platform. A project
// can have a valid lock without ever installing the release on this machine.
func (c *Cache) Purge(ctx context.Context, entry *pluginlock.Entry, platform string) error {
	defer perf.Track(nil, "plugininstall.Cache.Purge")()
	selected, err := pluginplatform.Select(entry.Platforms, platform)
	if errors.Is(err, errUtils.ErrPluginUnsupportedPlatform) {
		return nil
	}
	if err != nil {
		return err
	}
	directory, err := c.location(entry.IndexDigest, selected)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(c.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	relative, err := filepath.Rel(c.Directory, directory)
	if err != nil {
		return err
	}
	target, err := purgeTarget(root, relative)
	if err != nil || target == nil {
		return err
	}
	return filelock.New(directory+".lock").WithExclusive(ctx, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return purgePlatform(root, relative, target)
	})
}

const (
	evictionMarker = ".purged"
	evictionMode   = 0o600
)

func evicted(directory string) bool {
	info, err := os.Lstat(filepath.Join(directory, evictionMarker))
	return err == nil && info.Mode().IsRegular()
}

func purgePlatform(root *os.Root, relative string, target os.FileInfo) error {
	// An unqualified architecture directory may also hold separately cached
	// variants (e.g. linux/amd64/v3). Never recursively remove the entire tree.
	release, err := root.OpenRoot(relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release.Close()
	info, err := release.Stat(".")
	if err != nil {
		return err
	}
	if target == nil || !os.SameFile(target, info) {
		return errUtils.ErrPluginCacheCorrupt
	}
	for _, name := range []string{payloadDirectory, ociDirectory, "signatures.json"} {
		if err := release.RemoveAll(name); err != nil {
			return err
		}
	}
	entries, err := fs.ReadDir(release.FS(), ".")
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return root.Remove(relative)
	}
	return markEvicted(release)
}

// A surviving variant needs its parent directory. Distinguish deliberate
// eviction from damage to an installed release without trusting missing files.
func markEvicted(release *os.Root) error {
	file, err := release.OpenFile(evictionMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, evictionMode)
	if errors.Is(err, os.ErrExist) {
		info, err := release.Lstat(evictionMarker)
		if err != nil || !info.Mode().IsRegular() {
			return errUtils.ErrPluginCacheCorrupt
		}
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// Keep the marker until both verified trees are in place. A failed promotion
// remains absent and can be retried under the same platform lock.
func promoteRelease(stage, directory string) error {
	if !evicted(directory) {
		return os.Rename(stage, directory)
	}
	parent, err := os.OpenRoot(filepath.Dir(directory))
	if err != nil {
		return err
	}
	defer parent.Close()
	base := filepath.Base(directory)
	if info, err := parent.Lstat(base); err != nil || !info.IsDir() {
		return errUtils.ErrPluginCacheCorrupt
	}
	for _, name := range []string{ociDirectory, payloadDirectory} {
		dest := filepath.Join(base, name)
		if err := parent.RemoveAll(dest); err != nil {
			return err
		}
		if err := parent.Rename(filepath.Join(filepath.Base(stage), name), dest); err != nil {
			return err
		}
	}
	return parent.Remove(filepath.Join(base, evictionMarker))
}

func purgeTarget(root *os.Root, relative string) (os.FileInfo, error) {
	// Reject redirected parents, including links to another release in the cache.
	var target os.FileInfo
	path := ""
	for _, component := range strings.Split(relative, string(filepath.Separator)) {
		path = filepath.Join(path, component)
		info, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		target = info
		if !info.IsDir() {
			return nil, errUtils.ErrPluginCacheCorrupt
		}
	}
	return target, nil
}
