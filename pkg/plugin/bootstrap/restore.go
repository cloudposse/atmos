package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/catalog"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/plugin/manage"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/batch"
)

// inCI reports whether the process runs in CI. Tests replace it.
var inCI = telemetry.IsCI

// ensureSelections shares explicit installation's verification and transaction path for packages
// an ordinary command needs (see neededPackages). Existing locks remain immutable; only missing
// declarations acquire locks.
//
// Decision table for each needed package:
//   - locked and cached and intact: nothing to do, no network access.
//   - locked, not cached: restore the exact locked digest (also allowed in CI, because the lock
//     makes the result reproducible).
//   - not locked: install and write the lock, except in CI, which is refused with
//     ErrPluginUnlockedInCI because an unreviewed lock must not be created by a pipeline.
//   - cached release corrupt: treated as missing and restored, unless the process is offline or
//     in CI, in which case the hinted corruption error is returned and the cache is untouched.
//
// Every restoration prints one notice naming the source, digest and signature status.
func ensureSelections(ctx context.Context, atmos *schema.AtmosConfiguration, pending map[string]schema.PluginPackage, unlocked []string, implicit *catalogPackage) error {
	if len(pending) == 0 {
		return nil
	}
	if len(unlocked) != 0 && inCI() {
		if implicit != nil {
			return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrPluginUnlockedInCI, implicit.alias)).
				WithHint("Set OP_SERVICE_ACCOUNT_TOKEN in CI, or resolve a desktop secret locally and commit the reviewed .atmos.plugins.lock.yaml.").Err()
		}
		return unlockedInCI(unlocked)
	}
	return restorePending(ctx, atmos, pending, unlocked, implicit)
}

func restorePending(ctx context.Context, atmos *schema.AtmosConfiguration, pending map[string]schema.PluginPackage, unlocked []string, implicit *catalogPackage) error {
	registry, err := Descriptors()
	if err != nil {
		return err
	}
	installer, err := install.NewService(atmos, registry)
	if err != nil {
		return err
	}
	installer.DeferSuccess = batch.SupportsLiveProgress()
	selected := *atmos
	selected.Plugins.Packages = pending
	manager := manage.Manager{Project: ProjectDirectory(atmos), Config: &selected, Installer: installer}
	options := manage.RestoreOptions{}
	if implicit != nil && slices.Contains(unlocked, implicit.alias) {
		pin, err := implicit.resolve(ctx, &manager)
		if err != nil {
			return err
		}
		options.CatalogPins = map[string]catalog.Version{implicit.alias: *pin}
	}
	if err := manager.Restore(ctx, options); err != nil {
		return err
	}
	return announceRestored(atmos, slices.Sorted(maps.Keys(pending)), installer.DeferSuccess)
}

func unlockedInCI(aliases []string) error {
	slices.Sort(aliases)
	return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrPluginUnlockedInCI, strings.Join(aliases, ", "))).
		WithHint("Run `atmos plugin install` locally and commit `.atmos.plugins.lock.yaml`, so CI restores the exact reviewed release.").
		Err()
}

// announceRestored prints one notice per automatically restored package.
func announceRestored(atmos *schema.AtmosConfiguration, aliases []string, compact bool) error {
	file, err := pluginlock.Load(ProjectDirectory(atmos))
	if err != nil {
		return err
	}
	for _, alias := range aliases {
		entry, found := file.Spec.Packages[alias]
		if !found {
			continue
		}
		if compact {
			announceCompact(alias, &entry)
			continue
		}
		summary := fmt.Sprintf("Plugin `%s` was installed automatically from `%s` (version %s, digest `%s`)", alias, entry.Source, entry.Version, entry.IndexDigest)
		switch signature := entry.Verification; {
		case signature.Signature == "" || signature.Signature == "unverified":
			ui.Info(summary)
			warnUnverified(alias)
		case signature.Identity != "":
			ui.Infof("%s; signature %s by %s.", summary, signature.Signature, signature.Identity)
		default:
			ui.Infof("%s; signature %s.", summary, signature.Signature)
		}
	}
	return nil
}

// announceCompact retains the repository and digest for unverified packages.
// The lockfile and noninteractive output retain the full verification details.
func announceCompact(alias string, entry *pluginlock.Entry) {
	const digestPrefix = 12
	if entry.Verification.Signature == "verified" {
		ui.Success(fmt.Sprintf("Installed `%s` %s · signature verified", alias, entry.Version))
		return
	}
	ui.Success(fmt.Sprintf("Installed `%s` %s automatically", alias, entry.Version))
	digest := strings.TrimPrefix(entry.IndexDigest, "sha256:")
	if len(digest) > digestPrefix {
		digest = digest[:digestPrefix] + "…"
	}
	source := strings.TrimPrefix(entry.Source, "oci://")
	ui.Writeln("  " + ui.FormatInline(fmt.Sprintf("`%s@sha256:%s`", source, digest)))
	warnUnverified(alias)
}

func warnUnverified(alias string) {
	ui.Warningf("The signature for plugin `%s` is unverified. Review `.atmos.plugins.lock.yaml` before committing it.", alias)
}

// missingSelections returns the packages to restore and, among them, those with no lock entry.
func missingSelections(atmos *schema.AtmosConfiguration, declarations map[string]schema.PluginPackage, file *pluginlock.File, cache *install.Cache, implicit *catalogPackage) (pending map[string]schema.PluginPackage, unlocked []string, err error) {
	pending = make(map[string]schema.PluginPackage)
	for _, alias := range slices.Sorted(maps.Keys(declarations)) {
		declaration := declarations[alias]
		entry, found := file.Spec.Packages[alias]
		if !found {
			pending[alias] = declaration
			unlocked = append(unlocked, alias)
			continue
		}
		if entry.Source != declaration.Source || entry.Constraint != declaration.Version {
			return nil, nil, fmt.Errorf("%w: %s", errUtils.ErrPluginFrozenDrift, alias)
		}
		restore, err := needsRestore(atmos, cache, alias, &entry, implicit)
		if err != nil {
			return nil, nil, err
		}
		if restore {
			pending[alias] = declaration
		}
	}
	return pending, unlocked, nil
}

func needsRestore(atmos *schema.AtmosConfiguration, cache *install.Cache, alias string, entry *pluginlock.Entry, implicit *catalogPackage) (bool, error) {
	_, err := cache.Installed(entry, install.CurrentPlatform())
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, errUtils.ErrPluginCacheCorrupt):
		if implicit != nil && (atmos.Plugins.Policy.Offline || inCI()) {
			return false, cache.CorruptReleaseError(err, alias, entry, install.CurrentPlatform(), install.RepairImplicit)
		}
		if atmos.Plugins.Policy.Offline {
			return false, cache.CorruptReleaseError(err, alias, entry, install.CurrentPlatform(), install.RepairOffline)
		}
		if inCI() {
			return false, cache.CorruptReleaseError(err, alias, entry, install.CurrentPlatform(), install.RepairAutomatic)
		}
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return true, nil
	default:
		return false, fmt.Errorf("%s: %w", alias, err)
	}
}
