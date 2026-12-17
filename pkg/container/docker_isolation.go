package container

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	dockerIDLength      = 64
	dockerShortIDLength = 12
)

type isolatedInstance struct {
	ID              string
	Config          struct{ Labels map[string]string }
	State           struct{ Running bool }
	NetworkSettings struct {
		Networks map[string]struct{ NetworkID string }
		Ports    map[string][]json.RawMessage
	}
}

// InternalInstanceID verifies the live endpoint before a caller substitutes
// in-container loopback for an unpublished service. Inspect by ID so neither a
// reused container name nor a replacement network can satisfy the check.
func (d *DockerRuntime) InternalInstanceID(ctx context.Context, id, instance, network string) (string, error) {
	defer perf.Track(nil, "container.DockerRuntime.InternalInstanceID")()

	return internalInstanceID(id, instance, network, func(kind, target string) ([]byte, error) {
		return d.command(ctx, kind, "inspect", "--format", "{{json .}}", target).Output()
	})
}

func internalInstanceID(id, instance, network string, inspect func(string, string) ([]byte, error)) (string, error) {
	raw, err := inspect("container", id)
	if err != nil {
		return "", fmt.Errorf("%w: inspect isolated instance: %w", errUtils.ErrContainerRuntimeOperation, err)
	}
	var info isolatedInstance
	if json.Unmarshal(raw, &info) != nil {
		return "", fmt.Errorf("%w: cannot verify isolated instance", errUtils.ErrContainerRuntimeOperation)
	}
	nid, err := info.networkID(id, instance, network)
	if err != nil {
		return "", err
	}
	raw, err = inspect("network", nid)
	if err != nil {
		return "", fmt.Errorf("%w: inspect internal network: %w", errUtils.ErrContainerRuntimeOperation, err)
	}
	var net struct {
		ID, Name   string
		Internal   bool
		Containers map[string]json.RawMessage
	}
	if json.Unmarshal(raw, &net) != nil || net.ID != nid || net.Name != network || !net.Internal || net.Containers[info.ID] == nil {
		return "", fmt.Errorf("%w: internal network membership unverified", errUtils.ErrContainerRuntimeOperation)
	}
	return info.ID, nil
}

func (info *isolatedInstance) networkID(id, instance, network string) (string, error) {
	if len(info.ID) != dockerIDLength || len(id) < dockerShortIDLength || !strings.HasPrefix(info.ID, id) ||
		!info.State.Running || info.Config.Labels[LabelInstance] != instance ||
		len(info.NetworkSettings.Networks) != 1 || info.NetworkSettings.Ports == nil {
		return "", fmt.Errorf("%w: cannot verify isolated instance", errUtils.ErrContainerRuntimeOperation)
	}
	return info.unpublishedNetworkID(network)
}

func (info *isolatedInstance) unpublishedNetworkID(network string) (string, error) {
	for _, bindings := range info.NetworkSettings.Ports {
		if len(bindings) > 0 {
			return "", fmt.Errorf("%w: unexpected published port", errUtils.ErrContainerRuntimeOperation)
		}
	}
	nid := info.NetworkSettings.Networks[network].NetworkID
	if len(nid) != dockerIDLength {
		return "", fmt.Errorf("%w: missing requested network", errUtils.ErrContainerRuntimeOperation)
	}
	return nid, nil
}
