package container

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const bridgeDirMode = 0o700

const (
	networkFilterFlag = "--filter"
	networkLabelFlag  = "--label"
)

const networkSubcommand = "network"

const managedNetworkLabel = "tools.atmos.managed-network"

var networkIDPattern = regexp.MustCompile("^[a-f0-9]{64}$")

// A managed bridge is opt-in. Never fall back to the default network if a
// requested subnet or name is unavailable.
type managedBridge struct {
	ID         string `json:"Id"`
	Name       string
	Driver     string
	Internal   bool
	Labels     map[string]string
	Containers map[string]json.RawMessage
	IPAM       struct{ Config []struct{ Subnet string } }
}

func (b *managedBridge) matches(stack string, spec *schema.ManagedNetwork) bool {
	if !networkIDPattern.MatchString(b.ID) || b.Driver != "bridge" || b.Internal || b.Labels[LabelStack] != stack || b.Labels[managedNetworkLabel] != b.Name || b.Name == "" {
		return false
	}
	if spec == nil {
		return true
	}
	return b.Name == spec.Name && b.matchesSubnet(spec.Subnet)
}

func (b *managedBridge) matchesSubnet(subnet string) bool {
	return subnet == "" || len(b.IPAM.Config) == 1 && b.IPAM.Config[0].Subnet == subnet
}

// ManagedBridgeRuntime lets runtime decorators preserve Docker bridge support
// without exposing arbitrary network commands to callers.
type ManagedBridgeRuntime interface {
	bridgeCommand(context.Context, ...string) ([]byte, error)
}

type observedBridge struct {
	ManagedBridgeRuntime
	onError func()
}

// ObserveBridgeErrors lets a runtime cache invalidate stale drivers without
// exposing the private Docker command interface or retrying a mutation.
func ObserveBridgeErrors(driver ManagedBridgeRuntime, onError func()) ManagedBridgeRuntime {
	defer perf.Track(nil, "container.ObserveBridgeErrors")()
	return observedBridge{ManagedBridgeRuntime: driver, onError: onError}
}

func (b observedBridge) bridgeCommand(ctx context.Context, args ...string) ([]byte, error) {
	data, err := b.ManagedBridgeRuntime.bridgeCommand(ctx, args...)
	if err != nil && b.onError != nil {
		b.onError()
	}
	return data, err
}

func (d *DockerRuntime) bridgeCommand(ctx context.Context, args ...string) ([]byte, error) {
	out, err := d.command(ctx, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: docker network: %w: %s", errUtils.ErrContainerRuntimeOperation, err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (r *retryRuntime) managedBridgeDriver() (ManagedBridgeRuntime, bool) {
	return managedBridgeDriver(r.Runtime)
}

func managedBridgeDriver(runtime Runtime) (ManagedBridgeRuntime, bool) {
	if wrapped, ok := runtime.(interface {
		managedBridgeDriver() (ManagedBridgeRuntime, bool)
	}); ok {
		return wrapped.managedBridgeDriver()
	}
	driver, ok := runtime.(ManagedBridgeRuntime)
	return driver, ok
}

func listManagedBridges(ctx context.Context, driver ManagedBridgeRuntime, filters ...string) ([]byte, error) {
	args := []string{networkSubcommand, "ls", "--no-trunc", "-q"}
	for _, filter := range filters {
		args = append(args, networkFilterFlag, filter)
	}
	return driver.bridgeCommand(ctx, args...)
}

func inspectBridge(ctx context.Context, driver ManagedBridgeRuntime, key, stack string, spec *schema.ManagedNetwork) (*managedBridge, error) {
	data, err := driver.bridgeCommand(ctx, networkSubcommand, "inspect", "--format", "{{json .}}", key)
	if err != nil {
		return nil, err
	}
	var bridge managedBridge
	if json.Unmarshal(data, &bridge) != nil || !bridge.matches(stack, spec) || bridge.ID != key {
		return nil, fmt.Errorf("%w: network identity or configuration mismatch", errUtils.ErrContainerRuntimeOperation)
	}
	return &bridge, nil
}

func verifyReusedBridge(ctx context.Context, runtime Runtime, config *NamedConfig, existing *Info) error {
	if config.ManagedNetwork == nil {
		return nil
	}
	driver, ok := managedBridgeDriver(runtime)
	id := existing.Labels[managedNetworkLabel]
	if !ok || !networkIDPattern.MatchString(id) || HasExplicitNetworkOverride(config.RunArgs) {
		return fmt.Errorf("%w: existing container lacks the requested managed network", errUtils.ErrContainerRuntimeOperation)
	}
	bridge, err := inspectBridge(ctx, driver, id, config.Stack, config.ManagedNetwork)
	if err != nil {
		return err
	}
	if IsContainerRunning(existing.Status) && !bridge.hasMember(existing.ID) {
		return fmt.Errorf("%w: running container is disconnected from the managed network", errUtils.ErrContainerRuntimeOperation)
	}
	return nil
}

func (b *managedBridge) hasMember(id string) bool {
	if id == "" {
		return false
	}
	matches := 0
	for member := range b.Containers {
		if strings.HasPrefix(member, id) {
			matches++
		}
	}
	return matches == 1
}

func bridgeCreateArgs(stack string, spec *schema.ManagedNetwork) ([]string, error) {
	if spec.Name == "" || strings.HasPrefix(spec.Name, "-") || sanitizeNetworkToken(spec.Name) != spec.Name {
		return nil, fmt.Errorf("%w: invalid managed network name", errUtils.ErrContainerRuntimeOperation)
	}
	args := []string{networkSubcommand, "create", "--driver", "bridge", networkLabelFlag, LabelStack + "=" + stack, networkLabelFlag, managedNetworkLabel + "=" + spec.Name}
	if spec.Subnet != "" {
		prefix, err := netip.ParsePrefix(spec.Subnet)
		if err != nil || prefix != prefix.Masked() || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("%w: expected an IPv4 network prefix", errUtils.ErrContainerRuntimeOperation)
		}
		args = append(args, "--subnet", spec.Subnet)
	}
	return append(args, spec.Name), nil
}

// Docker permits duplicate network names. Serialize lookup, creation and
// ownership verification across local Atmos processes sharing this cache.
func bridgeLock(name string) (*filelock.Lock, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "atmos", "network-locks")
	if err := os.MkdirAll(dir, bridgeDirMode); err != nil {
		return nil, err
	}
	return filelock.New(filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(name))))), nil
}

// The caller holds the name lock until the member has started or cleanup completes.
func ensureBridge(ctx context.Context, driver ManagedBridgeRuntime, owner bridgeOwner, spec *schema.ManagedNetwork, recordCreated func(string) error) (*managedBridge, error) {
	args, err := bridgeCreateArgs(owner.stack, spec)
	if err != nil {
		return nil, err
	}
	ids, err := listManagedBridges(ctx, driver, "name=^"+regexp.QuoteMeta(spec.Name)+"$")
	if err != nil {
		return nil, err
	}
	created := len(strings.TrimSpace(string(ids))) == 0
	if created {
		args = append(args[:len(args)-1],
			networkLabelFlag, LabelComponentType+"="+owner.kind,
			networkLabelFlag, LabelComponent+"="+owner.component,
			spec.Name)
		ids, err = driver.bridgeCommand(ctx, args...)
		if err != nil {
			return nil, err
		}
	}
	id := strings.TrimSpace(string(ids))
	if !networkIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: ambiguous managed network", errUtils.ErrContainerRuntimeOperation)
	}
	if created && recordCreated != nil {
		if err := recordCreated(id); err != nil {
			return nil, fmt.Errorf("record cleanup for newly created bridge %s: %w", id, err)
		}
	}
	return inspectBridge(ctx, driver, id, owner.stack, spec)
}

// Store the full ID on each member, so a later down cannot remove a replacement
// with the same name. Docker also refuses removal while an endpoint is attached.
func releaseBridge(ctx context.Context, runtime Runtime, stack, id string) error {
	if id == "" {
		return nil
	}
	driver, ok := managedBridgeDriver(runtime)
	if !ok || !networkIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid managed network identity", errUtils.ErrContainerRuntimeOperation)
	}
	bridge, err := inspectBridge(ctx, driver, id, stack, nil)
	if err != nil {
		return bridgeReleaseInspectError(ctx, driver, id, err)
	}
	lock, err := bridgeLock(bridge.Name)
	if err != nil {
		return err
	}
	return lock.WithExclusive(ctx, func() error { return releaseLockedBridge(ctx, runtime, driver, stack, id) })
}

func releaseLockedBridge(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime, stack, id string) error {
	bridge, err := inspectBridge(ctx, driver, id, stack, nil)
	if err != nil {
		return bridgeReleaseInspectError(ctx, driver, id, err)
	}
	if len(bridge.Containers) > 0 {
		return nil
	}
	// Stopped members have no active endpoint. They still need their network.
	remaining, err := runtime.List(ctx, map[string]string{"label": managedNetworkLabel + "=" + id})
	if err != nil || len(remaining) > 0 {
		return err
	}
	_, err = driver.bridgeCommand(ctx, networkSubcommand, "rm", id)
	return err
}

// A concurrent release may have removed this exact ID before inspection.
func bridgeReleaseInspectError(ctx context.Context, driver ManagedBridgeRuntime, id string, inspectErr error) error {
	ids, err := listManagedBridges(ctx, driver, "id="+id)
	if err == nil && strings.TrimSpace(string(ids)) == "" {
		return nil
	}
	return errors.Join(inspectErr, err)
}

func withBridge(ctx context.Context, runtime Runtime, config *NamedConfig, name string) (*Named, error) {
	driver, ok := managedBridgeDriver(runtime)
	if !ok || HasExplicitNetworkOverride(config.RunArgs) || len(config.Networks) != 0 {
		return nil, fmt.Errorf("%w: managed network requires Docker without a network override", errUtils.ErrContainerRuntimeOperation)
	}
	lock, err := bridgeLock(config.ManagedNetwork.Name)
	if err != nil {
		return nil, err
	}
	unlock, err := lock.Exclusive(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return startBridgeMember(ctx, runtime, driver, config, name)
}

// The caller holds the bridge name lock until startup or cleanup completes.
func startBridgeMember(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime, config *NamedConfig, name string) (*Named, error) {
	owner := bridgeOwner{stack: config.Stack, kind: config.ComponentType, component: config.Component}
	var createdReceipt string
	bridge, err := ensureBridge(ctx, driver, owner, config.ManagedNetwork, func(id string) error {
		var recordErr error
		createdReceipt, recordErr = owner.recordBridgeRelease(id)
		if recordErr != nil {
			return errors.Join(recordErr, cleanupFailedBridge(ctx, runtime, driver, config.Stack, id))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	copyConfig := *config
	copyConfig.Networks = []NetworkAttachment{{Name: bridge.ID, Aliases: []string{config.Component}}}
	copyConfig.Labels = map[string]string{}
	maps.Copy(copyConfig.Labels, config.Labels)
	copyConfig.Labels[managedNetworkLabel] = bridge.ID
	named, err := startNamedContainer(ctx, runtime, &copyConfig, name)
	if err != nil {
		dir, recordErr := owner.recordBridgeRelease(bridge.ID)
		cleanupErr := cleanupFailedBridge(ctx, runtime, driver, config.Stack, bridge.ID)
		if recordErr == nil && cleanupErr == nil {
			cleanupErr = forgetBridgeRelease(dir, bridge.ID)
		}
		return nil, errors.Join(err, recordErr, cleanupErr)
	}
	if createdReceipt != "" {
		if err := forgetBridgeRelease(createdReceipt, bridge.ID); err != nil {
			log.Warn("Failed to clear bridge startup receipt", "network", bridge.ID, "error", err)
		}
	}
	return named, nil
}

func cleanupFailedBridge(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime, stack, id string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failedStartCleanupTimeout)
	defer cancel()
	return releaseLockedBridge(cleanupCtx, runtime, driver, stack, id)
}

// Keep the exact network ID across the gap between deleting the member and
// releasing its bridge. A same-name replacement is never a cleanup target.
func bridgeReleaseDir(stack, kind, component string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	// codeql[go/weak-sensitive-data-hashing] -- hashes the stack, type and component names for a receipt directory, not a password.
	key := sha256.Sum256([]byte(strings.Join([]string{stack, kind, component}, "\x00")))
	return filepath.Join(cache, "atmos", "pending-bridges", fmt.Sprintf("%x", key)), nil
}

type bridgeOwner struct{ stack, kind, component string }

func (owner bridgeOwner) recordBridgeRelease(id string) (string, error) {
	if !networkIDPattern.MatchString(id) {
		return "", errUtils.ErrContainerRuntimeOperation
	}
	dir, err := bridgeReleaseDir(owner.stack, owner.kind, owner.component)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(filepath.Join(dir, id), bridgeDirMode)
}

func (owner bridgeOwner) prepareBridgeRelease(ctx context.Context, runtime Runtime, id string) (func() error, error) {
	if id == "" {
		return func() error { return nil }, nil
	}
	dir, err := owner.recordBridgeRelease(id)
	if err != nil {
		return nil, err
	}
	return func() error {
		if err := releaseBridge(ctx, runtime, owner.stack, id); err != nil {
			return err
		}
		return forgetBridgeRelease(dir, id)
	}, nil
}

func forgetBridgeRelease(dir, id string) error {
	err := os.Remove(filepath.Join(dir, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func retryBridgeRelease(ctx context.Context, runtime Runtime, stack, kind, component string) error {
	driver, ok := managedBridgeDriver(runtime)
	if !ok {
		return nil
	}
	dir, err := bridgeReleaseDir(stack, kind, component)
	if err != nil {
		return err
	}
	if err := releasePendingBridges(ctx, runtime, driver, stack, dir); err != nil {
		return err
	}
	return (bridgeOwner{stack: stack, kind: kind, component: component}).releaseUnrecordedBridges(ctx, runtime, driver)
}

// An owner label preserves discovery if both receipt creation and cleanup failed.
func (owner bridgeOwner) releaseUnrecordedBridges(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime) error {
	out, err := listManagedBridges(ctx, driver, "label="+LabelStack+"="+owner.stack,
		"label="+LabelComponentType+"="+owner.kind,
		"label="+LabelComponent+"="+owner.component,
		"label="+managedNetworkLabel)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(string(out)) {
		if err := owner.releaseDiscoveredBridge(ctx, runtime, driver, id); err != nil {
			return err
		}
	}
	return nil
}

func (owner bridgeOwner) releaseDiscoveredBridge(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime, id string) error {
	if !networkIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid discovered managed network identity", errUtils.ErrContainerRuntimeOperation)
	}
	bridge, err := inspectBridge(ctx, driver, id, owner.stack, nil)
	if err != nil {
		return bridgeReleaseInspectError(ctx, driver, id, err)
	}
	if bridge.Labels[LabelComponentType] != owner.kind || bridge.Labels[LabelComponent] != owner.component {
		return fmt.Errorf("%w: managed network creator mismatch", errUtils.ErrContainerRuntimeOperation)
	}
	// releaseBridge rechecks the immutable full ID, ownership and members under the name lock.
	return releaseBridge(ctx, runtime, owner.stack, id)
}

func releasePendingBridges(ctx context.Context, runtime Runtime, driver ManagedBridgeRuntime, stack, dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !networkIDPattern.MatchString(id) {
			return errUtils.ErrContainerRuntimeOperation
		}
		ids, err := listManagedBridges(ctx, driver, "id="+id)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(ids)) != id {
			// A different daemon may be selected. Preserve the receipt.
			continue
		}
		if err := releaseBridge(ctx, runtime, stack, id); err != nil {
			return err
		}
		if err := forgetBridgeRelease(dir, id); err != nil {
			return err
		}
	}
	return nil
}
