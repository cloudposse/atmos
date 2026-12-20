package container

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/schema"
)

type bridgeFixture struct {
	*MockRuntime
	t          *testing.T
	bridge     managedBridge
	exists     bool
	removed    bool
	inspectErr error
}

func newBridgeFixture(t *testing.T) *bridgeFixture {
	t.Helper()
	f := &bridgeFixture{MockRuntime: NewMockRuntime(gomock.NewController(t)), t: t}
	f.bridge.ID = strings.Repeat("a", 64)
	f.bridge.Driver = "bridge"
	f.bridge.Name = "demo"
	f.bridge.Labels = map[string]string{LabelStack: "local", managedNetworkLabel: "demo"}
	f.bridge.IPAM.Config = []struct{ Subnet string }{{"10.42.0.0/28"}}
	return f
}

func (f *bridgeFixture) bridgeCommand(_ context.Context, args ...string) ([]byte, error) {
	f.t.Helper()
	require.Equal(f.t, "network", args[0])
	switch args[1] {
	case "ls":
		if !f.exists {
			return nil, nil
		}
		for _, arg := range args {
			label, ok := strings.CutPrefix(arg, "label=")
			if !ok {
				continue
			}
			key, value, exact := strings.Cut(label, "=")
			got, present := f.bridge.Labels[key]
			if !present || exact && got != value {
				return nil, nil
			}
		}
	case "create":
		require.False(f.t, f.exists)
		require.Equal(f.t, []string{"--driver", "bridge", "--label", LabelStack + "=local", "--label", managedNetworkLabel + "=demo", "--subnet", "10.42.0.0/28"}, args[2:10])
		require.Equal(f.t, "demo", args[len(args)-1])
		for _, label := range args[2:] {
			key, value, ok := strings.Cut(label, "=")
			if ok && (key == LabelComponentType || key == LabelComponent) {
				f.bridge.Labels[key] = value
			}
		}
		f.exists = true
	case "inspect":
		if f.inspectErr != nil {
			return nil, f.inspectErr
		}
		if f.removed {
			return nil, errors.New("network not found")
		}
		return json.Marshal(f.bridge)
	case "rm":
		require.Equal(f.t, []string{f.bridge.ID}, args[2:])
		f.removed = true
		f.exists = false
	default:
		f.t.Fatal("unexpected network command")
	}
	return []byte(f.bridge.ID), nil
}

func TestManagedBridgeLifecycle(t *testing.T) {
	t.Parallel()
	f := newBridgeFixture(t)
	ctx := t.Context()
	spec := &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"}
	cfg := &NamedConfig{Stack: "local", ComponentType: "emulator", Component: "db", Image: "db", ManagedNetwork: spec}
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "db")).Return(nil, nil)
	f.EXPECT().Create(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *CreateConfig) (string, error) {
		lock, err := bridgeLock("demo")
		require.NoError(t, err)
		unlock, acquired, err := lock.TryExclusive()
		if acquired {
			unlock()
		}
		require.NoError(t, err)
		require.False(t, acquired)
		require.Equal(t, f.bridge.ID, c.Labels[managedNetworkLabel])
		require.Equal(t, []NetworkAttachment{{Name: f.bridge.ID, Aliases: []string{"db"}}}, c.Networks)
		return "member", nil
	})
	f.EXPECT().Start(ctx, "member").Return(nil)
	_, err := UpWithRuntime(ctx, f, cfg)
	require.NoError(t, err)
	_, err = ensureBridge(ctx, f, bridgeOwner{stack: "local"}, spec, nil)
	require.NoError(t, err)
	filter := map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}
	f.EXPECT().List(ctx, filter).Return([]Info{{Status: "exited"}}, nil)
	require.NoError(t, releaseBridge(ctx, f, "local", f.bridge.ID))
	require.False(t, f.removed)
	labels := InstanceLabels("local", "emulator", "db")
	labels[managedNetworkLabel] = f.bridge.ID
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "db")).Return([]Info{{ID: "member", Labels: labels, Status: "exited"}}, nil)
	f.EXPECT().Remove(ctx, "member", true).Return(nil)
	f.EXPECT().List(ctx, filter).Return(nil, nil)
	require.NoError(t, Down(ctx, f, "local", "emulator", "db"))
	require.True(t, f.removed)
}

func TestManagedBridgeRejectsForeignNetwork(t *testing.T) {
	t.Parallel()
	f := newBridgeFixture(t)
	f.exists = true
	spec := &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.1.0/28"}
	_, err := ensureBridge(t.Context(), f, bridgeOwner{stack: "local"}, spec, nil)
	require.Error(t, err)
	require.Error(t, releaseBridge(t.Context(), f, "different", f.bridge.ID))
	require.Error(t, releaseBridge(t.Context(), f, "local", strings.Repeat("b", 64)))
	f.bridge.Containers = map[string]json.RawMessage{"peer": json.RawMessage("{}")}
	require.NoError(t, releaseBridge(t.Context(), f, "local", f.bridge.ID))
	require.False(t, f.removed)
}

func TestManagedBridgeThroughDecorators(t *testing.T) {
	t.Parallel()
	f := newBridgeFixture(t)
	f.exists = true
	cached := struct {
		Runtime
		ManagedBridgeRuntime
	}{f, f}
	wrapped := WithRetry(cached, func(_ context.Context, _ string, run func() error) error {
		return run()
	})
	ctx := t.Context()
	cfg := &NamedConfig{
		Stack: "local", ComponentType: "container", Component: "atlantis", Image: "atlantis:local",
		ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"},
		RunArgs:        []string{"--ip=10.42.0.10"},
	}
	f.EXPECT().List(ctx, DiscoveryFilter("local", "container", "atlantis")).Return(nil, nil)
	f.EXPECT().Create(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *CreateConfig) (string, error) {
		require.Equal(t, []NetworkAttachment{{Name: f.bridge.ID, Aliases: []string{"atlantis"}}}, c.Networks)
		lock, err := bridgeLock("demo")
		require.NoError(t, err)
		unlock, acquired, err := lock.TryExclusive()
		if acquired {
			unlock()
		}
		require.NoError(t, err)
		require.False(t, acquired)
		require.Equal(t, f.bridge.ID, c.Labels[managedNetworkLabel])
		return "server", nil
	})
	f.EXPECT().Start(ctx, "server").Return(nil)
	_, err := UpWithRuntime(ctx, wrapped, cfg)
	require.NoError(t, err)
}

type failingBridge struct{ calls int }

func (b *failingBridge) bridgeCommand(context.Context, ...string) ([]byte, error) {
	b.calls++
	return nil, context.Canceled
}

func TestBridgeInvalidatesWithoutRetry(t *testing.T) {
	driver := &failingBridge{}
	invalidations := 0
	wrapped := ObserveBridgeErrors(driver, func() { invalidations++ })
	_, err := wrapped.bridgeCommand(t.Context(), "network", "create")
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, driver.calls)
	require.Equal(t, 1, invalidations)
}

func TestManagedBridgeRetryByIdentity(t *testing.T) {
	ctx := t.Context()
	f := newBridgeFixture(t)
	f.exists = true
	id := f.bridge.ID
	stack := "local"
	component := "retry-db"
	finish, err := bridgeOwner{stack: stack, kind: "emulator", component: component}.prepareBridgeRelease(ctx, f, id)
	require.NoError(t, err)
	filter := map[string]string{"label": managedNetworkLabel + "=" + id}
	f.EXPECT().List(ctx, filter).Return(nil, context.DeadlineExceeded)
	require.ErrorIs(t, finish(), context.DeadlineExceeded)
	f.EXPECT().List(ctx, DiscoveryFilter(stack, "emulator", component)).Return(nil, nil).Times(3)
	f.bridge.ID = strings.Repeat("b", 64)
	require.NoError(t, Down(ctx, f, stack, "emulator", component))
	require.False(t, f.removed)
	f.bridge.ID = id
	f.EXPECT().List(ctx, filter).Return(nil, nil)
	require.NoError(t, Down(ctx, f, stack, "emulator", component))
	require.True(t, f.removed)
	f.removed = false
	require.NoError(t, Down(ctx, f, stack, "emulator", component))
	require.False(t, f.removed)
}

func TestManagedBridgeLockContention(t *testing.T) {
	f := newBridgeFixture(t)
	lock, err := bridgeLock("demo")
	require.NoError(t, err)
	release, err := lock.Exclusive(t.Context())
	require.NoError(t, err)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = withBridge(ctx, f, &NamedConfig{Stack: "local", ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"}}, "member")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, f.exists)
}

func TestManagedBridgeFailedStartupReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := newBridgeFixture(t)
	cfg := &NamedConfig{Stack: "local", ComponentType: "emulator", Component: "startup-db", Image: "db", ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"}}
	filter := map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}
	f.EXPECT().Create(ctx, gomock.Any()).DoAndReturn(func(context.Context, *CreateConfig) (string, error) {
		cancel()
		return "", context.Canceled
	})
	f.EXPECT().List(gomock.Any(), filter).DoAndReturn(func(cleanupCtx context.Context, _ map[string]string) ([]Info, error) {
		require.NoError(t, cleanupCtx.Err())
		_, ok := cleanupCtx.Deadline()
		require.True(t, ok)
		return nil, context.DeadlineExceeded
	})
	_, err := withBridge(ctx, f, cfg, "startup-db")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, f.removed)
	ctx = t.Context()
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "startup-db")).Return(nil, nil)
	f.EXPECT().List(ctx, filter).Return(nil, nil)
	require.NoError(t, Down(ctx, f, "local", "emulator", "startup-db"))
	require.True(t, f.removed)
}

func TestManagedBridgeReusedRunningAttachment(t *testing.T) {
	f := newBridgeFixture(t)
	ctx := t.Context()
	cfg := &NamedConfig{Stack: "local", ComponentType: "emulator", Component: "db", Image: "db", ManagedNetwork: &schema.ManagedNetwork{Name: "demo"}}
	labels := InstanceLabels("local", "emulator", "db")
	labels[managedNetworkLabel] = f.bridge.ID
	member := strings.Repeat("b", 64)
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "db")).Return([]Info{{ID: member[:12], Labels: labels, Status: "running"}}, nil).Times(2)
	f.bridge.Containers = map[string]json.RawMessage{member: json.RawMessage("{}")}
	named, err := UpWithRuntime(ctx, f, cfg)
	require.NoError(t, err)
	require.True(t, named.AlreadyRunning)
	f.bridge.Containers = nil
	_, err = UpWithRuntime(ctx, f, cfg)
	require.ErrorContains(t, err, "disconnected")
}

func TestManagedBridgeReleaseAfterPeerDeletion(t *testing.T) {
	f := newBridgeFixture(t)
	f.exists = true
	ctx := t.Context()
	f.EXPECT().List(ctx, map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}).Return(nil, nil)
	require.NoError(t, releaseBridge(ctx, f, "local", f.bridge.ID))
	require.True(t, f.removed)
	require.NoError(t, releaseBridge(ctx, f, "local", f.bridge.ID))
}

func TestManagedBridgeRecordsCreationBeforeInspection(t *testing.T) {
	f := newBridgeFixture(t)
	ctx := t.Context()
	cfg := &NamedConfig{Stack: "local", ComponentType: "emulator", Component: "inspection-db", Image: "db", ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"}}
	f.inspectErr = context.Canceled
	_, err := withBridge(ctx, f, cfg, "inspection-db")
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, f.exists)
	require.False(t, f.removed)

	f.inspectErr = nil
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "inspection-db")).Return(nil, nil)
	f.EXPECT().List(ctx, map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}).Return(nil, nil)
	require.NoError(t, Down(ctx, f, "local", "emulator", "inspection-db"))
	require.True(t, f.removed)
}

func TestManagedBridgeCleansUpWhenReceiptWriteFails(t *testing.T) {
	f := newBridgeFixture(t)
	ctx := t.Context()
	component := fmt.Sprintf("%x-receipt-blocked", sha256.Sum256([]byte(t.TempDir())))
	cfg := &NamedConfig{
		Stack: "local", ComponentType: "emulator", Component: component, Image: "db",
		ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"},
	}
	blockBridgeReceipt(t, cfg)
	f.EXPECT().List(gomock.Any(), map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}).
		DoAndReturn(func(cleanupCtx context.Context, _ map[string]string) ([]Info, error) {
			require.NoError(t, cleanupCtx.Err())
			_, bounded := cleanupCtx.Deadline()
			require.True(t, bounded)
			return nil, nil
		})
	_, err := withBridge(ctx, f, cfg, component)
	require.ErrorContains(t, err, "record cleanup")
	require.True(t, f.removed)
}

func blockBridgeReceipt(t *testing.T, cfg *NamedConfig) string {
	t.Helper()
	dir, err := bridgeReleaseDir(cfg.Stack, cfg.ComponentType, cfg.Component)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(dir), bridgeDirMode))
	blocker, err := os.OpenFile(dir, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := os.Remove(dir); !errors.Is(err, os.ErrNotExist) {
			require.NoError(t, err)
		}
	})
	require.NoError(t, blocker.Close())
	return dir
}

func TestManagedBridgeDownRecoversWithoutReceipt(t *testing.T) {
	f := newBridgeFixture(t)
	ctx := t.Context()
	component := fmt.Sprintf("%x-unrecorded", sha256.Sum256([]byte(t.TempDir())))
	cfg := &NamedConfig{
		Stack: "local", ComponentType: "emulator", Component: component, Image: "db",
		ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"},
	}
	blocker := blockBridgeReceipt(t, cfg)
	filter := map[string]string{"label": managedNetworkLabel + "=" + f.bridge.ID}
	f.EXPECT().List(gomock.Any(), filter).Return(nil, context.DeadlineExceeded)
	_, err := withBridge(ctx, f, cfg, component)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, f.removed)
	require.NoError(t, os.Remove(blocker))
	f.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", component)).Return(nil, nil)
	f.EXPECT().List(ctx, filter).Return(nil, nil)
	require.NoError(t, Down(ctx, f, "local", "emulator", component))
	require.True(t, f.removed)
}

func TestManagedBridgeStartupSurvivesStaleReceipt(t *testing.T) {
	f := newBridgeFixture(t)
	ctx := t.Context()
	component := fmt.Sprintf("%x-stale", sha256.Sum256([]byte(t.TempDir())))
	cfg := &NamedConfig{
		Stack: "local", ComponentType: "emulator", Component: component, Image: "db",
		ManagedNetwork: &schema.ManagedNetwork{Name: "demo", Subnet: "10.42.0.0/28"},
	}
	dir, err := bridgeReleaseDir(cfg.Stack, cfg.ComponentType, cfg.Component)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	f.EXPECT().Create(ctx, gomock.Any()).Return("member", nil)
	f.EXPECT().Start(ctx, "member").DoAndReturn(func(context.Context, string) error {
		return os.WriteFile(filepath.Join(dir, f.bridge.ID, "blocked"), nil, 0o600)
	})
	named, err := withBridge(ctx, f, cfg, component)
	require.NoError(t, err)
	require.Equal(t, "member", named.ID())
	require.False(t, f.removed)
}

func TestRetryRuntimeWithoutBridgeCapabilityCanDownAbsentInstance(t *testing.T) {
	rt := NewMockRuntime(gomock.NewController(t))
	ctx := t.Context()
	rt.EXPECT().List(ctx, DiscoveryFilter("local", "emulator", "db")).Return(nil, nil)
	wrapped := WithRetry(rt, func(_ context.Context, _ string, run func() error) error { return run() })
	require.NoError(t, Down(ctx, wrapped, "local", "emulator", "db"))
}
