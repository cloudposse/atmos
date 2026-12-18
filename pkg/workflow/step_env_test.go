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
		_, env, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{StepName: "s", Env: src})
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
		_, env, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{AuthManager: m, Identity: "dev", StepName: "s", Env: &fakeEnvSource{layers: stepLayers}})
		require.NoError(t, err)
		assert.Equal(t, testStepDocker, env[testDockerConfig])
	})

	t.Run("no env source and no identity stays ambient", func(t *testing.T) {
		_, env, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{StepName: "s"})
		require.NoError(t, err)
		assert.Nil(t, env)
	})

	t.Run("env is not computed for a step without images", func(t *testing.T) {
		src := &fakeEnvSource{layers: stepLayers}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Paths: []string{"out"}}, &StepFreshnessOptions{StepName: "s", Env: src})
		require.NoError(t, err)
		assert.Nil(t, env)
		assert.Zero(t, src.called)
	})

	t.Run("an env that fails to render falls back to the ambient environment", func(t *testing.T) {
		_, env, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{StepName: "s", Env: &fakeEnvSource{err: errEnvRender}})
		require.NoError(t, err)
		assert.Nil(t, env)
	})
}

// scopeResolver renders `{{ NAME }}` markers from the overlay, so a test sees the scope each value renders in.
func scopeResolver(value string, overlay map[string]string) (string, error) {
	if strings.Contains(value, "FAIL") {
		return "", errEnvRender
	}
	out := value
	for key, v := range overlay {
		out = strings.ReplaceAll(out, "{{ "+key+" }}", v)
	}
	return out, nil
}

func TestRegistryEnvironment_Base(t *testing.T) {
	ctx := context.Background()

	t.Run("a base without layers is returned for no identity", func(t *testing.T) {
		got, err := RegistryEnvironment(ctx, nil, "", StepEnvLayers{Base: []string{"DOCKER_CONFIG=/global/docker", "A=1"}})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: "/global/docker", "A": "1"}, got)
	})

	t.Run("an empty but non-nil base is returned", func(t *testing.T) {
		got, err := RegistryEnvironment(ctx, nil, "", StepEnvLayers{Base: []string{}})
		require.NoError(t, err)
		assert.NotNil(t, got)
	})

	t.Run("no base and no layers stays ambient", func(t *testing.T) {
		got, err := RegistryEnvironment(ctx, nil, "", StepEnvLayers{})
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("a base with layers merges with layer precedence", func(t *testing.T) {
		got, err := RegistryEnvironment(ctx, nil, "", StepEnvLayers{
			Base:           []string{"DOCKER_CONFIG=/global/docker", "KEEP=base"},
			BeforeIdentity: []map[string]string{{testDockerConfig: "/before"}},
			AfterIdentity:  map[string]string{"AFTER": "x"},
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: "/before", "KEEP": "base", "AFTER": "x"}, got)
	})

	t.Run("a base without an auth manager is returned even with an identity", func(t *testing.T) {
		got, err := RegistryEnvironment(ctx, nil, "dev", StepEnvLayers{Base: []string{"DOCKER_CONFIG=/global/docker"}})
		require.NoError(t, err)
		assert.Equal(t, "/global/docker", got[testDockerConfig])
	})
}

func TestCommandStepEnv_SequentialRendering(t *testing.T) {
	t.Run("a later entry sees an earlier one over the base", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv: []string{"CONFIG_DIR=/old"},
			CommandEnv: []schema.CommandEnv{
				{Key: "CONFIG_DIR", Value: "/new"},
				{Key: testDockerConfig, Value: "{{ CONFIG_DIR }}"},
			},
			Resolve: scopeResolver,
		}).Layers()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"CONFIG_DIR": "/new", testDockerConfig: "/new"}, layers.BeforeIdentity[0])
	})

	t.Run("declared order matters", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv: []string{"CONFIG_DIR=/old"},
			CommandEnv: []schema.CommandEnv{
				{Key: testDockerConfig, Value: "{{ CONFIG_DIR }}"},
				{Key: "CONFIG_DIR", Value: "/new"},
			},
			Resolve: scopeResolver,
		}).Layers()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"CONFIG_DIR": "/new", testDockerConfig: "/old"}, layers.BeforeIdentity[0], "an entry renders only against the entries before it")
	})

	t.Run("the step env sees the command env", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv:    []string{"CONFIG_DIR=/old"},
			CommandEnv: []schema.CommandEnv{{Key: "CONFIG_DIR", Value: "/new"}},
			StepEnv:    map[string]string{testDockerConfig: "{{ CONFIG_DIR }}/docker"},
			Resolve:    scopeResolver,
		}).Layers()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: "/new/docker"}, layers.AfterIdentity)
	})

	t.Run("a valueCommand entry leaves the scope unchanged", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv: []string{"CONFIG_DIR=/old"},
			CommandEnv: []schema.CommandEnv{
				{Key: "CONFIG_DIR", ValueCommand: "echo /new"},
				{Key: testDockerConfig, Value: "{{ CONFIG_DIR }}"},
			},
			Resolve: scopeResolver,
		}).Layers()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: "/old"}, layers.BeforeIdentity[0])
	})

	t.Run("the caller's inputs are not modified", func(t *testing.T) {
		base := []string{"CONFIG_DIR=/old"}
		commandEnv := []schema.CommandEnv{{Key: "CONFIG_DIR", Value: "/new"}, {Key: testDockerConfig, Value: "{{ CONFIG_DIR }}"}}
		stepEnv := map[string]string{"S": "{{ CONFIG_DIR }}"}
		componentEnv := []string{"CONFIG_DIR=/component"}
		source := &CommandStepEnv{BaseEnv: base, ComponentEnv: componentEnv, CommandEnv: commandEnv, StepEnv: stepEnv, Resolve: scopeResolver}
		layers, err := source.Layers()
		require.NoError(t, err)

		// Inputs to the source stay as given.
		assert.Equal(t, []string{"CONFIG_DIR=/old"}, base)
		assert.Equal(t, "{{ CONFIG_DIR }}", commandEnv[1].Value)
		assert.Equal(t, map[string]string{"S": "{{ CONFIG_DIR }}"}, stepEnv)
		assert.Equal(t, []string{"CONFIG_DIR=/component"}, componentEnv)

		// Mutating the result does not reach the inputs.
		layers.BeforeIdentity[0]["CONFIG_DIR"] = "mutated"
		layers.AfterIdentity["S"] = "mutated"
		layers.Base[0] = "CONFIG_DIR=mutated"
		assert.Equal(t, []string{"CONFIG_DIR=/old"}, base)
		assert.Equal(t, map[string]string{"S": "{{ CONFIG_DIR }}"}, stepEnv)

		// A second call is not affected by the first one's scope.
		again, err := source.Layers()
		require.NoError(t, err)
		assert.Equal(t, "/new", again.BeforeIdentity[0][testDockerConfig])
		assert.Equal(t, "/new", again.AfterIdentity["S"])
	})

	t.Run("the component env reaches the executed environment but not the template scope", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv:      []string{"A=1"},
			ComponentEnv: []string{"DOCKER_CONFIG=/component", "A=2"},
			CommandEnv:   []schema.CommandEnv{{Key: "SEEN", Value: "{{ DOCKER_CONFIG }}"}},
			Resolve:      scopeResolver,
		}).Layers()
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"A=2", "DOCKER_CONFIG=/component"}, layers.Base)
		assert.Equal(t, map[string]string{"SEEN": "{{ DOCKER_CONFIG }}"}, layers.BeforeIdentity[0])
	})
}

func TestStepEnv_RenderFailureKeepsOtherLayers(t *testing.T) {
	t.Run("command env", func(t *testing.T) {
		layers, err := (&CommandStepEnv{
			BaseEnv: []string{"BASE=1"},
			CommandEnv: []schema.CommandEnv{
				{Key: "BAD", Value: "FAIL"},
				{Key: "GOOD", Value: "ok"},
			},
			StepEnv: map[string]string{"STEP": "s", "BADSTEP": "FAIL"},
			Resolve: scopeResolver,
		}).Layers()
		require.ErrorIs(t, err, errEnvRender)
		assert.Equal(t, []string{"BASE=1"}, layers.Base)
		assert.Equal(t, []map[string]string{{"GOOD": "ok"}}, layers.BeforeIdentity)
		assert.Equal(t, map[string]string{"STEP": "s"}, layers.AfterIdentity)
	})

	t.Run("workflow env", func(t *testing.T) {
		layers, err := (&WorkflowStepEnv{
			BaseEnv:       []string{"BASE=1"},
			WorkflowEnv:   map[string]string{"BAD": "FAIL", "WF": "w"},
			PersistentEnv: map[string]string{"P": "p"},
			Step:          &schema.WorkflowStep{Env: map[string]string{"BADSTEP": "FAIL", "STEP": "s"}},
			Resolve:       overlayResolver,
		}).Layers()
		require.ErrorIs(t, err, errEnvRender)
		assert.Equal(t, []string{"BASE=1"}, layers.Base)
		assert.Equal(t, []map[string]string{{"WF": "w"}, {"P": "p"}, {"STEP": "s"}}, layers.BeforeIdentity)
	})
}

func TestWorkflowStepEnv_ScopeMatchesExecution(t *testing.T) {
	// Workflow execution renders the workflow env and the step env against the base environment alone.
	layers, err := (&WorkflowStepEnv{
		BaseEnv:       []string{"X=base"},
		WorkflowEnv:   map[string]string{"X": "workflow"},
		PersistentEnv: map[string]string{"X": "persistent"},
		Step:          &schema.WorkflowStep{Env: map[string]string{"Y": "{{ X }}"}},
		Resolve:       scopeResolver,
	}).Layers()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"Y": "base"}, layers.BeforeIdentity[2])
}

func TestPrepareStepFreshness_BaseAndLoadTemplateData(t *testing.T) {
	images := &schema.Artifacts{Images: []string{"reg/app:{{ .Component.tag }}"}}

	t.Run("a global base value reaches the lookup with no identity and no layers", func(t *testing.T) {
		src := &fakeEnvSource{layers: StepEnvLayers{Base: []string{"DOCKER_CONFIG=/global/docker"}}}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Images: []string{"reg/app:v1"}}, &StepFreshnessOptions{StepName: "s", Env: src})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{testDockerConfig: "/global/docker"}, env)
	})

	t.Run("the data loads once before anything renders", func(t *testing.T) {
		loaded := 0
		resolve := func(s string) (string, error) {
			if loaded == 0 {
				return "", errEnvRender
			}
			return strings.ReplaceAll(s, "{{ .Component.tag }}", "v9"), nil
		}
		src := &componentEnvSource{loaded: &loaded}
		got, env, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          resolve,
			Env:              src,
			LoadTemplateData: func() error { loaded++; return nil },
		})
		require.NoError(t, err)
		assert.Equal(t, 1, loaded)
		assert.Equal(t, []string{"reg/app:v9"}, got.Images)
		assert.Equal(t, "/component/docker", env[testDockerConfig])
		assert.Equal(t, "/global", env["GLOBAL"], "the base survives")
		assert.Equal(t, []string{"reg/app:{{ .Component.tag }}"}, images.Images, "the declaration is not mutated")
	})

	t.Run("data loads up front even when every reference is constant", func(t *testing.T) {
		loaded := 0
		src := &componentEnvSource{loaded: &loaded}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Images: []string{"reg/app:v1"}}, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(s string) (string, error) { return s, nil },
			Env:              src,
			LoadTemplateData: func() error { loaded++; return nil },
		})
		require.NoError(t, err)
		assert.Equal(t, 1, loaded)
		assert.Equal(t, "/component/docker", env[testDockerConfig], "the lookup sees the component env")
	})

	t.Run("a loader failure fails the step before any lookup", func(t *testing.T) {
		errLoad := errors.New("load failed")
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Images: []string{"reg/app:v1"}}, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(s string) (string, error) { return s, nil },
			LoadTemplateData: func() error { return errLoad },
		})
		assert.ErrorIs(t, err, errLoad)
		assert.Nil(t, env)
	})

	t.Run("data is not loaded for a step without images", func(t *testing.T) {
		loaded := 0
		_, _, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Paths: []string{"out"}}, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(string) (string, error) { return "", errEnvRender },
			Env:              &fakeEnvSource{err: errEnvRender},
			LoadTemplateData: func() error { loaded++; return nil },
		})
		require.NoError(t, err)
		assert.Zero(t, loaded)
	})

	t.Run("an env that still fails after loading keeps the base and the rendered layers", func(t *testing.T) {
		loaded := 0
		src := &fakeEnvSource{
			layers: StepEnvLayers{Base: []string{"BASE=1"}, BeforeIdentity: []map[string]string{{"GOOD": "ok"}}},
			err:    errEnvRender,
		}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Images: []string{"reg/app:v1"}}, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(s string) (string, error) { return s, nil },
			Env:              src,
			LoadTemplateData: func() error { loaded++; return nil },
		})
		require.NoError(t, err)
		assert.Equal(t, 1, loaded, "loaded once, not once per failure")
		assert.Equal(t, map[string]string{"BASE": "1", "GOOD": "ok"}, env, "the layers that rendered are kept")
	})

	t.Run("an env that fails without a loader keeps the base", func(t *testing.T) {
		src := &fakeEnvSource{layers: StepEnvLayers{Base: []string{"BASE=1"}}, err: errEnvRender}
		_, env, err := PrepareStepFreshness(context.Background(), &schema.Artifacts{Images: []string{"reg/app:v1"}}, &StepFreshnessOptions{StepName: "s", Env: src})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"BASE": "1"}, env)
	})

	t.Run("an image that fails after loading is an error", func(t *testing.T) {
		_, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(string) (string, error) { return "", errEnvRender },
			LoadTemplateData: func() error { return nil },
		})
		assert.ErrorIs(t, err, errEnvRender)
	})

	t.Run("a loader failure is returned", func(t *testing.T) {
		errLoad := errors.New("load failed")
		_, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:         "s",
			Resolve:          func(string) (string, error) { return "", errEnvRender },
			LoadTemplateData: func() error { return errLoad },
		})
		assert.ErrorIs(t, err, errLoad)
	})
}

// componentEnvSource fails until the template data is loaded, then supplies the component env.
type componentEnvSource struct {
	loaded *int
}

func (c *componentEnvSource) Layers() (StepEnvLayers, error) {
	if *c.loaded == 0 {
		return StepEnvLayers{Base: []string{"GLOBAL=/global"}}, errEnvRender
	}
	return StepEnvLayers{Base: []string{"GLOBAL=/global"}, BeforeIdentity: []map[string]string{{testDockerConfig: "/component/docker"}}}, nil
}

func TestPrepareStepFreshness_RendersWithStepEnvironment(t *testing.T) {
	// withEnv renders `{{ .env.IMAGE_TAG }}` from the overlay, as the template variables do.
	withEnv := func(input string, overlay map[string]string) (string, error) {
		return strings.ReplaceAll(input, "{{ .env.IMAGE_TAG }}", overlay["IMAGE_TAG"]), nil
	}
	ambient := func(input string) (string, error) {
		return strings.ReplaceAll(input, "{{ .env.IMAGE_TAG }}", "stale"), nil
	}
	images := &schema.Artifacts{Images: []string{"reg/app:{{ .env.IMAGE_TAG }}"}}

	t.Run("custom command: command env beats the ambient value", func(t *testing.T) {
		got, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:    "s",
			Resolve:     ambient,
			ResolveWith: withEnv,
			Env: &CommandStepEnv{
				BaseEnv:    []string{"IMAGE_TAG=stale"},
				CommandEnv: []schema.CommandEnv{{Key: "IMAGE_TAG", Value: "fresh"}},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"reg/app:fresh"}, got.Images)
		assert.Equal(t, []string{"reg/app:{{ .env.IMAGE_TAG }}"}, images.Images, "the declaration is not mutated")
	})

	t.Run("custom command: an entry renders in declared order", func(t *testing.T) {
		got, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:    "s",
			Resolve:     ambient,
			ResolveWith: withEnv,
			Env: &CommandStepEnv{
				BaseEnv: []string{"BASE_TAG=base"},
				CommandEnv: []schema.CommandEnv{
					{Key: "SEED", Value: "{{ BASE_TAG }}-seed"},
					{Key: "IMAGE_TAG", Value: "{{ SEED }}-final"},
				},
				Resolve: scopeResolver,
			},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"reg/app:base-seed-final"}, got.Images)
	})

	t.Run("custom command: the component env is below the command env", func(t *testing.T) {
		got, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:    "s",
			Resolve:     ambient,
			ResolveWith: withEnv,
			Env:         &CommandStepEnv{ComponentEnv: []string{"IMAGE_TAG=component"}, BaseEnv: []string{"IMAGE_TAG=stale"}},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"reg/app:component"}, got.Images)

		got, _, err = PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
			StepName:    "s",
			Resolve:     ambient,
			ResolveWith: withEnv,
			Env: &CommandStepEnv{
				ComponentEnv: []string{"IMAGE_TAG=component"},
				CommandEnv:   []schema.CommandEnv{{Key: "IMAGE_TAG", Value: "command"}},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"reg/app:command"}, got.Images)
	})

	t.Run("workflow: step env beats persistent exports beats workflow env beats base", func(t *testing.T) {
		render := func(step *schema.WorkflowStep, persistent map[string]string) string {
			got, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{
				StepName:    "s",
				Resolve:     ambient,
				ResolveWith: withEnv,
				Env: &WorkflowStepEnv{
					BaseEnv:       []string{"IMAGE_TAG=base"},
					WorkflowEnv:   map[string]string{"IMAGE_TAG": "workflow"},
					PersistentEnv: persistent,
					Step:          step,
				},
			})
			require.NoError(t, err)
			return got.Images[0]
		}
		assert.Equal(t, "reg/app:workflow", render(&schema.WorkflowStep{}, nil))
		assert.Equal(t, "reg/app:exported", render(&schema.WorkflowStep{}, map[string]string{"IMAGE_TAG": "exported"}))
		assert.Equal(t, "reg/app:step", render(&schema.WorkflowStep{Env: map[string]string{"IMAGE_TAG": "step"}}, map[string]string{"IMAGE_TAG": "exported"}))
	})

	t.Run("without an env source the references render with Resolve", func(t *testing.T) {
		got, _, err := PrepareStepFreshness(context.Background(), images, &StepFreshnessOptions{StepName: "s", Resolve: ambient, ResolveWith: withEnv})
		require.NoError(t, err)
		assert.Equal(t, []string{"reg/app:stale"}, got.Images)
	})
}

func TestCommandStepEnv_TemplateEnv(t *testing.T) {
	t.Run("holds the base, the component env and the command env, never the identity", func(t *testing.T) {
		source := &CommandStepEnv{
			BaseEnv:      []string{"A=base", "B=base"},
			ComponentEnv: []string{"B=component", "C=component"},
			CommandEnv:   []schema.CommandEnv{{Key: "C", Value: "command"}},
			StepEnv:      map[string]string{"S": "{{ C }}"},
			Resolve:      scopeResolver,
		}
		layers, err := source.Layers()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"A": "base", "B": "component", "C": "command"}, layers.TemplateEnv)
		assert.Equal(t, map[string]string{"S": "command"}, layers.AfterIdentity, "the step env renders against the whole execution environment")

		layers.TemplateEnv["A"] = "mutated"
		assert.Equal(t, []string{"A=base", "B=base"}, source.BaseEnv)
	})
}
