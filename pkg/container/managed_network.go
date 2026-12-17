package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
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

func (d *DockerRuntime) bridgeCommand(ctx context.Context, args ...string) ([]byte, error) {
	out, err := d.command(ctx, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: docker network: %w: %s", errUtils.ErrContainerRuntimeOperation, err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (r *retryRuntime) bridgeCommand(ctx context.Context, args ...string) ([]byte, error) {
	driver, ok := r.Runtime.(ManagedBridgeRuntime)
	if !ok {
		return nil, fmt.Errorf("%w: managed bridges require Docker", errUtils.ErrContainerRuntimeOperation)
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

func bridgeCreateArgs(stack string, spec *schema.ManagedNetwork) ([]string, error) {
	if spec.Name == "" || strings.HasPrefix(spec.Name, "-") || sanitizeNetworkToken(spec.Name) != spec.Name {
		return nil, fmt.Errorf("%w: invalid managed network name", errUtils.ErrContainerRuntimeOperation)
	}
	args := []string{networkSubcommand, "create", "--driver", "bridge", "--label", LabelStack + "=" + stack, "--label", managedNetworkLabel + "=" + spec.Name}
	if spec.Subnet != "" {
		prefix, err := netip.ParsePrefix(spec.Subnet)
		if err != nil || prefix != prefix.Masked() || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("%w: expected an IPv4 network prefix", errUtils.ErrContainerRuntimeOperation)
		}
		args = append(args, "--subnet", spec.Subnet)
	}
	return append(args, spec.Name), nil
}

func ensureBridge(ctx context.Context, driver ManagedBridgeRuntime, stack string, spec *schema.ManagedNetwork) (*managedBridge, error) {
	args, err := bridgeCreateArgs(stack, spec)
	if err != nil {
		return nil, err
	}
	ids, err := driver.bridgeCommand(ctx, networkSubcommand, "ls", "--no-trunc", "-q", "--filter", "name=^"+regexp.QuoteMeta(spec.Name)+"$")
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(ids))) == 0 {
		ids, err = driver.bridgeCommand(ctx, args...)
		if err != nil {
			return nil, err
		}
	}
	id := strings.TrimSpace(string(ids))
	if !networkIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: ambiguous managed network", errUtils.ErrContainerRuntimeOperation)
	}
	return inspectBridge(ctx, driver, id, stack, spec)
}

// Store the full ID on each member, so a later down cannot remove a replacement
// with the same name. Docker also refuses removal while an endpoint is attached.
func releaseBridge(ctx context.Context, runtime Runtime, stack, id string) error {
	if id == "" {
		return nil
	}
	driver, ok := runtime.(ManagedBridgeRuntime)
	if !ok || !networkIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid managed network identity", errUtils.ErrContainerRuntimeOperation)
	}
	bridge, err := inspectBridge(ctx, driver, id, stack, nil)
	if err != nil || len(bridge.Containers) > 0 {
		return err
	}
	// Stopped members have no active endpoint. They still need their network.
	remaining, err := runtime.List(ctx, map[string]string{"label": managedNetworkLabel + "=" + id})
	if err != nil || len(remaining) > 0 {
		return err
	}
	_, err = driver.bridgeCommand(ctx, networkSubcommand, "rm", id)
	return err
}

func withBridge(ctx context.Context, runtime Runtime, config *NamedConfig, name string) (*Named, error) {
	driver, ok := runtime.(ManagedBridgeRuntime)
	if !ok || HasExplicitNetworkOverride(config.RunArgs) || len(config.Networks) != 0 {
		return nil, fmt.Errorf("%w: managed network requires Docker without a network override", errUtils.ErrContainerRuntimeOperation)
	}
	bridge, err := ensureBridge(ctx, driver, config.Stack, config.ManagedNetwork)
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
		return nil, errors.Join(err, releaseBridge(ctx, runtime, config.Stack, bridge.ID))
	}
	return named, nil
}
