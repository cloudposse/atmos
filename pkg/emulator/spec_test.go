package emulator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestFromComponentSection_FullSpec(t *testing.T) {
	section := map[string]any{
		"driver":   "test/aws",
		"cloud":    "aws",
		"region":   "us-west-2",
		"services": []any{"s3", "sqs"},
		"container": map[string]any{
			"image": "custom/img:1.5",
			"ports": []any{map[string]any{"container": 4566}},
			"env":   map[string]any{"FLOCI_AZ_TLS_ENABLED": "true"},
		},
	}

	spec, err := FromComponentSection(section)
	require.NoError(t, err)
	assert.Equal(t, "test/aws", spec.Driver)
	assert.Equal(t, "aws", spec.Cloud)
	assert.Equal(t, "us-west-2", spec.Region)
	assert.Equal(t, []string{"s3", "sqs"}, spec.Services)
	require.NotNil(t, spec.Container)
	assert.Equal(t, "custom/img:1.5", spec.Container.Image)
	assert.Equal(t, "true", spec.Container.Env["FLOCI_AZ_TLS_ENABLED"])
	require.Len(t, spec.Container.Ports, 1)
	assert.Equal(t, 4566, spec.Container.Ports[0].Container)
}

func TestSpec_Validate(t *testing.T) {
	t.Run("missing driver", func(t *testing.T) {
		spec := Spec{}
		err := spec.Validate()
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrEmulatorConfigInvalid)
	})

	t.Run("unknown driver", func(t *testing.T) {
		spec := Spec{Driver: "nope"}
		err := spec.Validate()
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrUnknownEmulatorDriver)
	})

	t.Run("cloud mismatches driver target", func(t *testing.T) {
		spec := Spec{Driver: testDriverName, Cloud: "gcp"}
		err := spec.Validate()
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrEmulatorTargetMismatch)
	})

	t.Run("valid", func(t *testing.T) {
		spec := Spec{Driver: testDriverName, Cloud: "aws"}
		require.NoError(t, spec.Validate())
	})
}

func TestSpec_Target_DerivedFromDriver(t *testing.T) {
	spec := Spec{Driver: testDriverName} // no explicit cloud.
	target, err := spec.Target()
	require.NoError(t, err)
	assert.Equal(t, TargetAWS, target)
}

func TestSpec_Image_ExplicitBeatsDriverDefault(t *testing.T) {
	explicit := Spec{Driver: testDriverName, Container: &schema.ContainerRunStep{Image: "custom/img:1"}}
	img, err := explicit.Image()
	require.NoError(t, err)
	assert.Equal(t, "custom/img:1", img)

	defaulted := Spec{Driver: testDriverName}
	img, err = defaulted.Image()
	require.NoError(t, err)
	assert.Equal(t, testDriverImage, img, "falls back to the driver default image")
}

func TestSpec_ContainerPorts_DefaultsFromDriver(t *testing.T) {
	spec := Spec{Driver: testDriverName} // no explicit ports.
	ports, err := spec.ContainerPorts()
	require.NoError(t, err)
	require.Len(t, ports, 1)
	assert.Equal(t, testDriverPort, ports[0].Container)
	assert.Zero(t, ports[0].Host, "host port auto-assigned (0) unless pinned")
}

func TestEmulatorPortPublication(t *testing.T) {
	const (
		giteaPort    = 3000
		loopbackPort = 3002
	)

	for _, tc := range []struct {
		name   string
		config map[string]any
		count  int
	}{
		{"omitted", map[string]any{}, 1},
		{"null", map[string]any{"ports": nil}, 1},
		{"empty", map[string]any{"ports": []any{}}, 0},
		{"explicit", map[string]any{"ports": []any{map[string]any{"host": "127.0.0.1:3002", "container": giteaPort}}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := FromComponentSection(map[string]any{"driver": testDriverName, "container": tc.config})
			require.NoError(t, err)
			cfg, err := newManagerWithRuntime(nil).namedConfig(&spec, "local", "demo", nil, false)
			require.NoError(t, err)
			require.Len(t, cfg.Ports, tc.count)
			if tc.name == "explicit" {
				assert.Equal(t, "127.0.0.1", cfg.Ports[0].Bind)
				assert.Equal(t, loopbackPort, cfg.Ports[0].HostPort)
				assert.Equal(t, giteaPort, cfg.Ports[0].ContainerPort)
			} else if tc.count > 0 {
				assert.Equal(t, testDriverPort, cfg.Ports[0].ContainerPort)
				assert.Zero(t, cfg.Ports[0].HostPort)
			}
		})
	}
}

func TestManagedNetworkPrivatePorts(t *testing.T) {
	spec, err := FromComponentSection(map[string]any{"driver": testDriverName, "container": map[string]any{
		"managed_network": map[string]any{"name": "demo", "subnet": "10.42.0.0/28"},
		"ports":           []any{},
	}})
	require.NoError(t, err)
	require.NotNil(t, spec.Container.ManagedNetwork)
	require.Equal(t, "demo", spec.Container.ManagedNetwork.Name)
	cfg, err := newManagerWithRuntime(nil).namedConfig(&spec, "local", "db", nil, false)
	require.NoError(t, err)
	require.Empty(t, cfg.Ports)
	ports, ok := containerPorts(&spec)
	require.True(t, ok)
	require.Equal(t, map[int]int{testDriverPort: testDriverPort}, ports)
	require.Equal(t, "db", endpointAlias(&spec, "demo", "local", "db"))
	require.Equal(t, "local-db", endpointAlias(&spec, "other", "local", "db"))
}
