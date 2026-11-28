package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	testDockerConfig = "DOCKER_CONFIG"
	testStepDocker   = "/step/docker"
)

var errEnvRender = errors.New("render failed")

// overlayResolver renders `{{ X }}` markers using the overlay, standing in for the step template engine.
func overlayResolver(value string, overlay map[string]string) (string, error) {
	if strings.Contains(value, "FAIL") {
		return "", errEnvRender
	}
	return strings.ReplaceAll(value, "{{ HOME_DIR }}", overlay["HOME_DIR"]), nil
}

func TestWorkflowStepEnv_PrecedenceAndRendering(t *testing.T) {
	base := []string{"HOME_DIR=/home/x", "DOCKER_CONFIG=/process/docker"}
	workflowEnv := map[string]string{testDockerConfig: "/workflow/docker", "WF": "{{ HOME_DIR }}/wf"}
	persistent := map[string]string{"WF": "persistent", "KEEP": "1"}
	step := &schema.WorkflowStep{
		Env:           map[string]string{testDockerConfig: testStepDocker, "RAW": "{{ HOME_DIR }}"},
		LiteralFields: []string{schema.LiteralFieldEnvPrefix + "RAW"},
	}

	layers, err := (&WorkflowStepEnv{BaseEnv: base, WorkflowEnv: workflowEnv, PersistentEnv: persistent, Step: step, Resolve: overlayResolver}).Layers()
	require.NoError(t, err)
	require.Len(t, layers.BeforeIdentity, 3)
	assert.Equal(t, map[string]string{testDockerConfig: "/workflow/docker", "WF": "/home/x/wf"}, layers.BeforeIdentity[0], "workflow env is rendered")
	assert.Equal(t, persistent, layers.BeforeIdentity[1])
	assert.Equal(t, map[string]string{testDockerConfig: testStepDocker, "RAW": "{{ HOME_DIR }}"}, layers.BeforeIdentity[2], "!literal value is not rendered")
	assert.Empty(t, layers.AfterIdentity)

	// Effective env without an identity: step beats persistent beats workflow beats process.
	got, err := RegistryEnvironment(context.Background(), nil, "", layers)
	require.NoError(t, err)
	assert.Equal(t, testStepDocker, got[testDockerConfig])
	assert.Equal(t, "persistent", got["WF"])
	assert.Equal(t, "/home/x", got["HOME_DIR"])

	// Inputs are not mutated.
	assert.Equal(t, map[string]string{testDockerConfig: "/workflow/docker", "WF": "{{ HOME_DIR }}/wf"}, workflowEnv)
	assert.Equal(t, map[string]string{"WF": "persistent", "KEEP": "1"}, persistent)
	assert.Equal(t, "{{ HOME_DIR }}", step.Env["RAW"])
	got["WF"] = "mutated"
	assert.Equal(t, "persistent", persistent["WF"])
}

func TestWorkflowStepEnv_RenderError(t *testing.T) {
	_, err := (&WorkflowStepEnv{WorkflowEnv: map[string]string{"A": "FAIL"}, Resolve: overlayResolver}).Layers()
	assert.ErrorIs(t, err, errEnvRender)
	_, err = (&WorkflowStepEnv{Step: &schema.WorkflowStep{Env: map[string]string{"A": "FAIL"}}, Resolve: overlayResolver}).Layers()
	assert.ErrorIs(t, err, errEnvRender)
}

func TestRegistryEnvironment_Layers(t *testing.T) {
	t.Setenv("ATMOS_LAYERS_TEST", "process")

	t.Run("no overrides and no identity stays ambient", func(t *testing.T) {
		got, err := RegistryEnvironment(context.Background(), nil, "", StepEnvLayers{BeforeIdentity: []map[string]string{nil, {}}})
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("nil base uses the process environment", func(t *testing.T) {
		got, err := RegistryEnvironment(context.Background(), nil, "", StepEnvLayers{BeforeIdentity: []map[string]string{{testDockerConfig: testStepDocker}}})
		require.NoError(t, err)
		assert.Equal(t, testStepDocker, got[testDockerConfig])
		assert.Equal(t, "process", got["ATMOS_LAYERS_TEST"])
	})

	t.Run("identity without a manager falls back to the layers", func(t *testing.T) {
		got, err := RegistryEnvironment(context.Background(), nil, "dev", StepEnvLayers{Base: []string{"A=1"}, BeforeIdentity: []map[string]string{{"B": "2"}}})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"A": "1", "B": "2"}, got)
	})

	t.Run("pre-identity layers reach the identity and the identity wins", func(t *testing.T) {
		m := types.NewMockAuthManager(gomock.NewController(t))
		m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
		m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, current []string) ([]string, error) {
				assert.Contains(t, current, "DOCKER_CONFIG=/step/docker")
				assert.Contains(t, current, "BASE=1")
				return append(current, "DOCKER_CONFIG=/identity/docker"), nil
			},
		)
		got, err := RegistryEnvironment(context.Background(), m, "dev", StepEnvLayers{Base: []string{"BASE=1"}, BeforeIdentity: []map[string]string{{testDockerConfig: testStepDocker}}})
		require.NoError(t, err)
		assert.Equal(t, "/identity/docker", got[testDockerConfig])
	})

	t.Run("post-identity layer overrides identity credentials", func(t *testing.T) {
		m := types.NewMockAuthManager(gomock.NewController(t))
		m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
		m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).Return([]string{"DOCKER_CONFIG=/identity/docker", "OTHER=x"}, nil)
		got, err := RegistryEnvironment(context.Background(), m, "dev", StepEnvLayers{AfterIdentity: map[string]string{testDockerConfig: testStepDocker}})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: testStepDocker, "OTHER": "x"}, got)
	})
}

func TestCommandStepEnv(t *testing.T) {
	cmdEnv := []schema.CommandEnv{
		{Key: " DOCKER_CONFIG ", Value: "{{ HOME_DIR }}/cmd"},
		{Key: "LIT", Value: "{{ HOME_DIR }}", LiteralFields: []string{"value"}},
		{Key: "RUN", ValueCommand: "echo hi"},
	}
	stepEnv := map[string]string{"S": "{{ HOME_DIR }}/s", "SLIT": "{{ HOME_DIR }}"}
	layers, err := (&CommandStepEnv{
		BaseEnv:           []string{"HOME_DIR=/home/x"},
		CommandEnv:        cmdEnv,
		StepEnv:           stepEnv,
		StepLiteralFields: []string{schema.LiteralFieldEnvPrefix + "SLIT"},
		Resolve:           overlayResolver,
	}).Layers()
	require.NoError(t, err)
	assert.Equal(t, []map[string]string{{testDockerConfig: "/home/x/cmd", "LIT": "{{ HOME_DIR }}"}}, layers.BeforeIdentity, "valueCommand entries are not evaluated")
	assert.Equal(t, map[string]string{"S": "/home/x/s", "SLIT": "{{ HOME_DIR }}"}, layers.AfterIdentity)
	assert.Equal(t, map[string]string{"S": "{{ HOME_DIR }}/s", "SLIT": "{{ HOME_DIR }}"}, stepEnv, "step env is not mutated")

	_, err = (&CommandStepEnv{CommandEnv: []schema.CommandEnv{{Key: "A", Value: "FAIL"}}, Resolve: overlayResolver}).Layers()
	assert.ErrorIs(t, err, errEnvRender)
	_, err = (&CommandStepEnv{StepEnv: map[string]string{"A": "FAIL"}, Resolve: overlayResolver}).Layers()
	assert.ErrorIs(t, err, errEnvRender)
}

// fakeEnvSource is a StepEnvSource test double.
type fakeEnvSource struct {
	layers StepEnvLayers
	err    error
	called int
}

func (f *fakeEnvSource) Layers() (StepEnvLayers, error) {
	f.called++
	return f.layers, f.err
}

func TestPrepareStepFreshness_UsesStepEnv(t *testing.T) {
	images := &schema.Artifacts{Images: []string{"reg/app:v1"}}
	stepLayers := StepEnvLayers{Base: []string{"A=1"}, BeforeIdentity: []map[string]string{{testDockerConfig: testStepDocker}}}

	t.Run("step DOCKER_CONFIG without identity reaches the registry env", func(t *testing.T) {
		src := &fakeEnvSource{layers: stepLayers}
		_, env, err := PrepareStepFreshness(context.Background(), images, StepFreshnessOptions{StepName: "s", Env: src})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"A": "1", testDockerConfig: testStepDocker}, env)
	})

	t.Run("step DOCKER_CONFIG with identity is handed to the identity", func(t *testing.T) {
		m := types.NewMockAuthManager(gomock.NewController(t))
		m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
		m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, current []string) ([]string, error) {
				assert.Contains(t, current, "DOCKER_CONFIG=/step/docker")
				return current, nil
			},
		)
		_, env, err := PrepareStepFreshness(context.Background(), images, StepFreshnessOptions{AuthManager: m, Identity: "dev", StepName: "s", Env: &fakeEnvSource{layers: stepLayers}})
		require.NoError(t, err)
		assert.Equal(t, testStepDocker, env[testDockerConfig])
	})

	t.Run("no env source and no identity stays ambient", func(t *testing.T) {
		_, env, err := PrepareStepFreshness(context.Background(), images, StepFreshnessOptions{StepName: "s"})
		require.NoError(t, err)
		assert.Nil(t, env)
	})

	t.Run("env is not computed for a step without images", func(t *testing.T) {
		src := &fakeEnvSource{layers: stepLayers}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Paths: []string{"out"}}, StepFreshnessOptions{StepName: "s", Env: src})
		require.NoError(t, err)
		assert.Nil(t, env)
		assert.Zero(t, src.called)
	})

	t.Run("an env that fails to render falls back to the ambient environment", func(t *testing.T) {
		_, env, err := PrepareStepFreshness(context.Background(), images, StepFreshnessOptions{StepName: "s", Env: &fakeEnvSource{err: errEnvRender}})
		require.NoError(t, err)
		assert.Nil(t, env)
	})
}
