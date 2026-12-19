package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	atmosoci "github.com/cloudposse/atmos/pkg/oci"
	"github.com/cloudposse/atmos/pkg/perf"
	pluginconfig "github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	pluginoci "github.com/cloudposse/atmos/pkg/plugin/oci"
	pluginplatform "github.com/cloudposse/atmos/pkg/plugin/platform"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/batch"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	ociDirectory         = "oci"
	privateDirectoryMode = 0o700
	payloadDirectory     = "payload"
)

var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// Cache stores verified release layouts and their materialized native payloads.
type Cache struct{ Directory string }

// NewCache chooses the existing XDG data boundary, with an optional explicit root.
func NewCache(directory string) (*Cache, error) {
	defer perf.Track(nil, "plugininstall.NewCache")()

	if directory == "" {
		var err error
		directory, err = xdg.GetXDGDataDir("plugins", privateDirectoryMode)
		if err != nil {
			return nil, err
		}
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	return &Cache{Directory: absolute}, nil
}

// CurrentPlatform selects the running process's platform, never an emulated fallback.
//
//nolint:lintroller // Trivial accessor, pure lookup, factory option, or delegation; exempt under repository tracking policy.
func CurrentPlatform() string { return pluginplatform.Current() }

func (c *Cache) location(digest, platform string) (string, error) {
	if !digestPattern.MatchString(digest) || !filepath.IsLocal(platform) || strings.Contains(platform, "\\") {
		return "", errUtils.ErrPluginInvalidConfig
	}
	return filepath.Join(c.Directory, "releases", strings.TrimPrefix(digest, "sha256:"), filepath.FromSlash(platform)), nil
}

// Installed checks locked bytes entirely offline before returning an executable directory.
func (c *Cache) Installed(entry *pluginlock.Entry, platform string) (string, error) {
	defer perf.Track(nil, "plugininstall.Cache.Installed")()
	return c.installed(context.Background(), entry, platform)
}

func (c *Cache) installed(ctx context.Context, entry *pluginlock.Entry, platform string) (string, error) {
	if _, err := c.location(entry.IndexDigest, platform); err != nil {
		return "", err
	}
	platform, err := pluginplatform.Select(entry.Platforms, platform)
	if err != nil {
		return "", err
	}
	directory, err := c.location(entry.IndexDigest, platform)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(directory); err != nil {
		return "", errors.Join(errUtils.ErrPluginNotInstalled, err)
	}
	// Avoid creating locks for absent releases. Recheck under the shared lock
	// because a purge can remove the directory while we wait for its writer.
	var payload string
	err = filelock.New(directory+".lock").WithShared(ctx, func() error {
		var verifyErr error
		payload, verifyErr = installedPayload(entry, platform, directory)
		return verifyErr
	})
	return payload, err
}

func installedPayload(entry *pluginlock.Entry, platform, directory string) (string, error) {
	if _, err := os.Stat(directory); err != nil {
		return "", errors.Join(errUtils.ErrPluginNotInstalled, err)
	}
	if evicted(directory) {
		// A variant can keep the directory alive after the base was removed.
		return "", errors.Join(errUtils.ErrPluginNotInstalled, os.ErrNotExist)
	}
	index, err := atmosoci.LoadIndex(filepath.Join(directory, ociDirectory), entry.IndexDigest)
	if err != nil {
		return "", errors.Join(errUtils.ErrPluginCacheCorrupt, errUtils.ErrOCIIntegrity, err)
	}
	release, err := pluginoci.Inspect(index, entry.IndexDigest)
	if err != nil {
		return "", errors.Join(errUtils.ErrPluginCacheCorrupt, err)
	}
	if err := pluginlock.CheckRelease(entry, release); err != nil {
		return "", err
	}
	payload := filepath.Join(directory, payloadDirectory)
	if err := release.VerifyInstalled(platform, payload); err != nil {
		return "", err
	}
	return payload, nil
}

// DiscoveryDirectory locates installed metadata without reading or hashing the payload.
// Call Installed before activating anything from this directory.
func (c *Cache) DiscoveryDirectory(entry *pluginlock.Entry, platform string) (string, error) {
	defer perf.Track(nil, "install.Cache.DiscoveryDirectory")()

	if _, err := c.location(entry.IndexDigest, platform); err != nil {
		return "", err
	}
	selected, err := pluginplatform.Select(entry.Platforms, platform)
	if err != nil {
		return "", err
	}
	directory, err := c.location(entry.IndexDigest, selected)
	if err != nil {
		return "", err
	}
	if evicted(directory) {
		return "", errUtils.ErrPluginNotInstalled
	}
	payload := filepath.Join(directory, payloadDirectory)
	if _, err := os.Stat(payload); err != nil {
		return "", errors.Join(errUtils.ErrPluginNotInstalled, err)
	}
	return payload, nil
}

// Store stages the chosen platform, validates extensions, then atomically promotes it.
// A partial download never replaces a usable installation.
func (c *Cache) Store(ctx context.Context, release *pluginoci.Release, platform string, descriptors *extension.Registry) (string, error) {
	defer perf.Track(nil, "plugininstall.Cache.Store")()

	return c.store(ctx, release, platform, descriptors, func(batch.Event) {})
}

func (c *Cache) store(ctx context.Context, release *pluginoci.Release, platform string, descriptors *extension.Registry, report progressReporter) (string, error) {
	if _, err := c.location(release.Digest, platform); err != nil {
		return "", err
	}
	platform, err := pluginplatform.Select(release.Platforms, platform)
	if err != nil {
		return "", err
	}
	directory, err := c.location(release.Digest, platform)
	if err != nil {
		return "", err
	}
	selected := release.Platforms[platform]
	if err := os.MkdirAll(filepath.Dir(directory), privateDirectoryMode); err != nil {
		return "", err
	}
	err = filelock.New(directory+".lock").WithExclusive(ctx, func() error {
		if _, err := os.Stat(directory); err == nil && !evicted(directory) {
			err := c.verifyExisting(release, platform, directory)
			if !errors.Is(err, errUtils.ErrPluginCacheCorrupt) {
				return err
			}
			if err := c.repair(release, directory); err != nil {
				return err
			}
		}
		return stageRelease(ctx, release, &cacheStage{directory: directory, platform: platform, selected: selected.Digest, descriptors: descriptors, report: report})
	})
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, payloadDirectory), nil
}

func (c *Cache) verifyExisting(release *pluginoci.Release, platform, directory string) error {
	index, err := atmosoci.LoadIndex(filepath.Join(directory, ociDirectory), release.Digest)
	if err != nil {
		return errors.Join(errUtils.ErrPluginCacheCorrupt, errUtils.ErrOCIIntegrity, err)
	}
	cached, err := pluginoci.Inspect(index, release.Digest)
	if err != nil {
		return errors.Join(errUtils.ErrPluginCacheCorrupt, err)
	}
	return cached.VerifyInstalled(platform, filepath.Join(directory, payloadDirectory))
}

// repair quarantines a corrupt release so Store can stage verified bytes in its place.
// The caller holds the release lock and has already resolved the release by digest.
func (c *Cache) repair(release *pluginoci.Release, directory string) error {
	moved, err := pluginconfig.Quarantine(directory, time.Now())
	if err != nil {
		return errors.Join(errUtils.ErrPluginCacheCorrupt, err)
	}
	ui.Warningf("Cached plugin release `%s` %s was corrupt; quarantined it at `%s` and re-fetching the verified release.", release.Name, release.Version, moved)
	return nil
}

func stageRelease(ctx context.Context, release *pluginoci.Release, target *cacheStage) error {
	stage, err := os.MkdirTemp(filepath.Dir(target.directory), ".install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := atmosoci.SaveSelection(filepath.Join(stage, ociDirectory), progressIndex{release.Index, target.report}, []v1.Hash{target.selected}); err != nil {
		return err
	}
	payload := filepath.Join(stage, payloadDirectory)
	target.report.phase("Verifying")
	// Verify the exact bytes we will promote, without fetching the layer again.
	staged := *release
	staged.Index, err = atmosoci.LoadIndex(filepath.Join(stage, ociDirectory), release.Digest)
	if err != nil {
		return err
	}
	if err := staged.Extract(target.platform, payload); err != nil {
		return err
	}
	if _, err := target.descriptors.Validate(payload, release.Definition.Spec.Capabilities); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target.report.phase("Installing")
	return promoteRelease(stage, target.directory)
}

type cacheStage struct {
	report              progressReporter
	directory, platform string
	selected            v1.Hash
	descriptors         *extension.Registry
}
