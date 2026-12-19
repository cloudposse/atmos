package emulator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/container"
	"github.com/cloudposse/atmos/pkg/schema"
)

// runningEmulatorInfo builds a container.Info that FindInstance will match for
// the dev/emulator/aws instance, with a live host-port binding.
func runningEmulatorInfo(hostPort int) container.Info {
	return container.Info{
		ID:     "container-abc",
		Name:   "atmos-dev-emulator-aws",
		Image:  testDriverImage,
		Status: "running",
		Labels: map[string]string{
			container.LabelInstance:      container.InstanceAddress("dev", "emulator", "aws"),
			container.LabelStack:         "dev",
			container.LabelComponentType: "emulator",
			container.LabelComponent:     "aws",
		},
		Ports: []container.PortBinding{{ContainerPort: 4566, HostPort: hostPort, Protocol: "tcp"}},
	}
}

func TestManager_Resolve_Running(t *testing.T) {
	ctrl := gomock.NewController(t)
	runtime := NewMockRuntime(ctrl)
	runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{runningEmulatorInfo(54321)}, nil)
	runtime.EXPECT().Inspect(gomock.Any(), "container-abc").Return(&container.Info{}, nil)

	m := newManagerWithRuntime(runtime)
	endpoint, profile, err := m.Resolve(context.Background(), &Spec{Driver: testDriverName}, "dev", "aws")
	require.NoError(t, err)

	assert.Equal(t, TargetAWS, endpoint.Target)
	assert.Equal(t, 54321, endpoint.Ports[4566])
	assert.Equal(t, "http://127.0.0.1:54321", profile.Env["AWS_ENDPOINT_URL"])
	assert.Equal(t, "1", profile.Env["TEST_DRIVER"], "manager returns the resolved driver's profile env")
	assert.Equal(t, true, profile.Provider["test_flag"], "manager returns the resolved driver's provider fragment")
}

func TestManager_EndpointPrefersTCPBinding(t *testing.T) {
	t.Setenv(envEmulatorEndpointHost, "")
	restore := stubEndpointHostDetection(t, false, "")
	defer restore()
	info := runningEmulatorInfo(54321)
	info.Ports = []container.PortBinding{
		{ContainerPort: 4566, HostPort: 0, Protocol: "tcp", Bind: "::1"},
		{ContainerPort: 4566, HostPort: 54322, Protocol: "udp", Bind: "::1"},
		{ContainerPort: 4566, HostPort: 54321, Protocol: "tcp", Bind: "127.0.0.1"},
		{ContainerPort: 4566, HostPort: 54323, Protocol: "tcp", Bind: "::1"},
	}
	ctrl := gomock.NewController(t)
	runtime := NewMockRuntime(ctrl)
	runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{info}, nil)
	runtime.EXPECT().Inspect(gomock.Any(), "container-abc").Return(&container.Info{}, nil)
	spec := &Spec{Driver: testDriverName, Container: &schema.ContainerRunStep{Ports: []schema.ContainerPort{
		{Container: 4566, Protocol: "tcp", Host: "[::1]:54323"},
		{Container: 4566, Protocol: "tcp", Host: "127.0.0.1:54321"},
		{Container: 4566, Protocol: "udp", Host: "[::1]:54322"},
	}}}
	endpoint, err := newManagerWithRuntime(runtime).endpoint(context.Background(), runtime, spec, "dev", "aws")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:54321", endpoint.URL("http"))
}

func TestManager_Resolve_GitHubJobContainerUsesNetworkAliasEndpoint(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ATMOS_EMULATOR_USE_CURRENT_CONTAINER_NETWORK", "")
	restore := stubEndpointHostDetection(t, true, "")
	defer restore()

	ctrl := gomock.NewController(t)
	runtime := NewMockRuntime(ctrl)
	gomock.InOrder(
		runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{runningEmulatorInfo(54321)}, nil),
		runtime.EXPECT().Inspect(gomock.Any(), "container-abc").Return(&container.Info{Networks: []string{"github_network_123"}}, nil),
		runtime.EXPECT().Inspect(gomock.Any(), gomock.Any()).Return(&container.Info{Networks: []string{"github_network_123"}}, nil),
	)

	m := newManagerWithRuntime(runtime)
	endpoint, profile, err := m.Resolve(context.Background(), &Spec{Driver: testDriverName}, "dev", "aws")
	require.NoError(t, err)

	assert.Equal(t, "dev-aws", endpoint.Host)
	assert.Equal(t, 4566, endpoint.Ports[4566])
	assert.Equal(t, "http://dev-aws:4566", profile.Env["AWS_ENDPOINT_URL"])
}

func TestManager_Resolve_NotRunning(t *testing.T) {
	ctrl := gomock.NewController(t)
	runtime := NewMockRuntime(ctrl)
	runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{}, nil)

	m := newManagerWithRuntime(runtime)
	_, _, err := m.Resolve(context.Background(), &Spec{Driver: testDriverName}, "dev", "aws")
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrEmulatorNotRunning)
}

func TestManager_Ps_FiltersByStack(t *testing.T) {
	ctrl := gomock.NewController(t)
	runtime := NewMockRuntime(ctrl)
	other := runningEmulatorInfo(40000)
	other.Labels[container.LabelStack] = "prod" // different stack — excluded.
	runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{runningEmulatorInfo(54321), other}, nil)

	m := newManagerWithRuntime(runtime)
	statuses, err := m.Ps(context.Background(), "dev")
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.Equal(t, "aws", statuses[0].Name)
	assert.Equal(t, testDriverImage, statuses[0].Image)
	assert.Equal(t, "atmos-dev-emulator-aws", statuses[0].Container)
	assert.Equal(t, "container-abc", statuses[0].ID)
}

func TestManagerNamedConfigRejectsInvalidHost(t *testing.T) {
	m := newManagerWithRuntime(nil)
	cfg, err := m.namedConfig(&Spec{
		Driver:    testDriverName,
		Container: &schema.ContainerRunStep{Ports: []schema.ContainerPort{{Host: "localhost:4566", Container: 4566}}},
	}, "dev", "aws", nil, false)
	require.ErrorIs(t, err, errUtils.ErrContainerRuntimeOperation)
	require.ErrorContains(t, err, "ports[0].host")
	assert.Nil(t, cfg)
}

func TestManagerExplicitNetworkUsesPublishedPorts(t *testing.T) {
	t.Setenv("ATMOS_EMULATOR_USE_CURRENT_CONTAINER_NETWORK", "true")
	defer stubEndpointHostDetection(t, true, "")()
	for _, port := range []int{0, 54321} {
		runtime := NewMockRuntime(gomock.NewController(t))
		runtime.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{runningEmulatorInfo(port)}, nil)
		runtime.EXPECT().Inspect(gomock.Any(), "container-abc").Return(&container.Info{Networks: []string{"dedicated"}}, nil)
		spec := &Spec{Driver: testDriverName, Container: &schema.ContainerRunStep{RunArgs: []string{"--network=dedicated"}}}
		endpoint, err := newManagerWithRuntime(runtime).endpoint(t.Context(), runtime, spec, "dev", "aws")
		require.NoError(t, err)
		assert.NotEqual(t, "dev-aws", endpoint.Host)
		assert.Equal(t, port, endpoint.Ports[4566])
	}
}

type privateGitDriver struct{ testDriver }

func (privateGitDriver) Name() string   { return "test/private-git" }
func (privateGitDriver) Target() string { return TargetGit }
func (privateGitDriver) Defaults() ContainerDefaults {
	return ContainerDefaults{Image: testDriverImage, Ports: []int{3000}}
}
func init() { RegisterDriver(privateGitDriver{}) }

func TestPrivateGitEndpointWithRetry(t *testing.T) {
	t.Setenv("ATMOS_EMULATOR_USE_CURRENT_CONTAINER_NETWORK", "true")
	defer stubEndpointHostDetection(t, true, "")()
	spec := &Spec{Driver: privateGitDriver{}.Name(), Container: &schema.ContainerRunStep{ManagedNetwork: &schema.ManagedNetwork{Name: "demo"}, Ports: []schema.ContainerPort{}}}
	for _, networks := range [][]string{{"aaa-ci", "demo"}, {"aaa-ci"}} {
		rt := NewMockRuntime(gomock.NewController(t))
		info := runningEmulatorInfo(0)
		info.Ports = nil
		info.Labels = container.InstanceLabels("dev", "emulator", "git")
		gomock.InOrder(
			rt.EXPECT().List(gomock.Any(), gomock.Any()).Return([]container.Info{info}, nil),
			rt.EXPECT().Inspect(gomock.Any(), info.ID).Return(&container.Info{Networks: []string{"demo"}}, nil),
			rt.EXPECT().Inspect(gomock.Any(), gomock.Any()).Return(&container.Info{Networks: networks}, nil),
		)
		m := newManagerWithRuntime(rt)
		m.SetOperationRetry(func(_ context.Context, _ string, invoke func() error) error { return invoke() })
		runtime, err := m.runtimeFor(t.Context())
		require.NoError(t, err)
		endpoint, err := m.endpoint(t.Context(), runtime, spec, "dev", "git")
		require.NoError(t, err)
		if len(networks) == 2 {
			require.Equal(t, "http://git:3000", endpoint.URL("http"))
		} else {
			require.Empty(t, endpoint.URL("http"))
		}
	}
}
