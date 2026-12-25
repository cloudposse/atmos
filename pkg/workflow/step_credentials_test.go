package workflow

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
)

var errNoCachedCredentials = errors.New("no cached credentials")

// prepareStepEnvironment calls PrepareStepEnvironment with positional arguments, as the
// internal/exec adapter does.
func prepareStepEnvironment(ctx context.Context, baseEnv []string, identity, stepName string, authManager authTypes.AuthManager,
	workflowEnv, persistentEnv, stepEnv map[string]string, deliversEnvironment bool,
) ([]string, error) {
	return PrepareStepEnvironment(ctx, &StepEnvironmentRequest{
		BaseEnv: baseEnv, Identity: identity, StepName: stepName, AuthManager: authManager,
		WorkflowEnv: workflowEnv, PersistentEnv: persistentEnv, StepEnv: stepEnv, DeliversEnvironment: deliversEnvironment,
	})
}

// TestPrepareStepEnvironmentSerializesCredentialPreparation checks that steps preparing credentials
// concurrently on one auth manager (parallel or matrix children) run the whole credential sequence
// one at a time. The manager keeps the identity it authenticated as its own state and prepares the
// environment from that state, as a real manager keeps its chain, so a login that slipped in
// between another step's login and environment preparation would hand that step the wrong identity.
func TestPrepareStepEnvironmentSerializesCredentialPreparation(t *testing.T) {
	manager := authTypes.NewMockAuthManager(gomock.NewController(t))
	identities := []string{"dev", "staging", "prod", "audit"}
	var mu sync.Mutex
	authenticated := ""
	var logins atomic.Int32
	manager.EXPECT().GetCachedCredentials(gomock.Any(), gomock.Any()).Return(nil, errNoCachedCredentials).AnyTimes()
	manager.EXPECT().Authenticate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, identity string) (*authTypes.WhoamiInfo, error) {
		mu.Lock()
		authenticated = identity
		mu.Unlock()
		logins.Add(1)
		return &authTypes.WhoamiInfo{}, nil
	}).AnyTimes()
	manager.EXPECT().PrepareShellEnvironment(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, env []string) ([]string, error) {
			// Wait until every step has logged in, or for a second: an implementation that let
			// the other logins run before this preparation would change the manager's state
			// here. A serialized one makes each step wait out the second, so the test is slower
			// but still passes.
			deadline := time.Now().Add(time.Second)
			for logins.Load() < int32(len(identities)) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			mu.Lock()
			defer mu.Unlock()
			return append(env, "IDENTITY="+authenticated), nil
		}).AnyTimes()

	envs := make([][]string, len(identities))
	errs := make([]error, len(identities))
	var wg sync.WaitGroup
	for i, identity := range identities {
		wg.Add(1)
		go func() {
			defer wg.Done()
			envs[i], errs[i] = prepareStepEnvironment(t.Context(), []string{"BASE=1"}, identity, identity, manager, nil, nil, nil, true)
		}()
	}
	wg.Wait()

	for i, identity := range identities {
		require.NoError(t, errs[i])
		assert.Contains(t, envs[i], "IDENTITY="+identity, "each step gets the environment of the identity it logged in as")
	}
}

// TestPrepareStepEnvironmentStopsWaitingWhenCanceled checks that a step waiting for another step's
// credential preparation stops when its context ends, and that a step without an identity never
// waits.
func TestPrepareStepEnvironmentStopsWaitingWhenCanceled(t *testing.T) {
	manager := authTypes.NewMockAuthManager(gomock.NewController(t))
	release, err := credentialSlots.acquire(t.Context(), manager) // Another step is preparing credentials.
	require.NoError(t, err)
	t.Cleanup(release)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = prepareStepEnvironment(ctx, []string{"BASE=1"}, "prod", "deploy", manager, nil, nil, nil, true)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)

	env, err := prepareStepEnvironment(t.Context(), []string{"BASE=1"}, "", "build", nil, nil, nil, nil, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"BASE=1"}, env)
}

// TestPrepareStepEnvironmentStopsWhenCanceledWithAFreeSlot checks that an ended context stops a
// step before it logs in even when the credential slot is free. The select then picks either case,
// the same as when a cancel and a slot release race, so each run covers the check after the slot
// is taken; the slot is released either way.
func TestPrepareStepEnvironmentStopsWhenCanceledWithAFreeSlot(t *testing.T) {
	manager := authTypes.NewMockAuthManager(gomock.NewController(t)) // Any login call fails the test.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	for range 20 {
		_, err := prepareStepEnvironment(ctx, []string{"BASE=1"}, "prod", "deploy", manager, nil, nil, nil, true)
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, credentialSlots.inUse(), "a canceled step must release the slot")
	}
}

// TestPrepareStepEnvironmentDoesNotWaitForAnotherManager checks that the credential slot is per
// auth manager: a step on one manager (another workflow run, say) does not wait while a step on a
// different manager is preparing credentials, and the slots are removed once no step uses them.
func TestPrepareStepEnvironmentDoesNotWaitForAnotherManager(t *testing.T) {
	ctrl := gomock.NewController(t)
	busy := authTypes.NewMockAuthManager(ctrl)
	release, err := credentialSlots.acquire(t.Context(), busy) // A slow login on the other manager.
	require.NoError(t, err)

	cached := authTypes.NewMockAuthManager(ctrl)
	cached.EXPECT().GetCachedCredentials(gomock.Any(), "prod").Return(&authTypes.WhoamiInfo{}, nil)
	cached.EXPECT().PrepareShellEnvironment(gomock.Any(), "prod", gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, env []string) ([]string, error) {
			return append(env, "IDENTITY=prod"), nil
		})

	done := make(chan error, 1)
	go func() {
		_, err := prepareStepEnvironment(t.Context(), []string{"BASE=1"}, "prod", "rollback", cached, nil, nil, nil, true)
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("a step on one auth manager must not wait for a step on another")
	}

	release()
	assert.Zero(t, credentialSlots.inUse(), "a slot no step uses is removed")
}

// TestPrepareStepEnvironment tests the prepareStepEnvironment function.
func TestPrepareStepEnvironment_NoIdentity(t *testing.T) {
	// When no identity is specified, should return base environment with workflow/step env merged.
	baseEnv := []string{"BASE_VAR=base-value"}
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	// Should return the base environment.
	assert.Contains(t, env, "BASE_VAR=base-value")
}

// TestPrepareStepEnvironment_NilAuthManager tests prepareStepEnvironment with nil auth manager.
func TestPrepareStepEnvironment_NilAuthManager(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "some-identity", "step1", nil, nil, nil, nil, true)

	assert.ErrorIs(t, err, errUtils.ErrAuthManager)
	assert.Nil(t, env)
}

// TestPrepareStepEnvironment_WithBaseEnv tests prepareStepEnvironment with base env variables.
// Note: The caller (ExecuteWorkflow) is now responsible for merging global env into baseEnv.
func TestPrepareStepEnvironment_WithBaseEnv(t *testing.T) {
	// Simulate baseEnv that already includes global env (as caller would construct).
	baseEnv := []string{
		"GLOBAL_VAR_1=value1",
		"GLOBAL_VAR_2=value2",
	}

	// When no identity is specified, should return base environment.
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env vars are included.
	assert.Contains(t, env, "GLOBAL_VAR_1=value1")
	assert.Contains(t, env, "GLOBAL_VAR_2=value2")
}

// TestPrepareStepEnvironment_EmptyBaseEnv tests prepareStepEnvironment with empty base env.
func TestPrepareStepEnvironment_EmptyBaseEnv(t *testing.T) {
	baseEnv := []string{}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	// With empty baseEnv and no workflow/step env, should return empty.
	assert.Empty(t, env)
}

// TestPrepareStepEnvironment_WithWorkflowEnv tests prepareStepEnvironment with workflow-level env.
func TestPrepareStepEnvironment_WithWorkflowEnv(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"WORKFLOW_VAR": "workflow-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, nil, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env and workflow env vars are included.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "WORKFLOW_VAR=workflow-value")
}

func TestPrepareStepEnvironment_PreservesToolchainPathWithWorkflowPathOverride(t *testing.T) {
	separator := string(os.PathListSeparator)
	systemPath := strings.Join([]string{"/usr/local/bin", "/usr/bin"}, separator)
	baseEnv := []string{
		"PATH=" + systemPath,
		"PATH=" + strings.Join([]string{"/toolchain/bat", systemPath}, separator),
	}
	workflowEnv := map[string]string{
		"PATH": strings.Join([]string{"/workspace/.context/bin", systemPath}, separator),
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, nil, true)

	require.NoError(t, err)
	assert.Contains(t, env, "PATH="+strings.Join([]string{
		"/workspace/.context/bin",
		"/toolchain/bat",
		systemPath,
	}, separator))
}

// TestPrepareStepEnvironment_WithStepEnv tests prepareStepEnvironment with step-level env.
func TestPrepareStepEnvironment_WithStepEnv(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	stepEnv := map[string]string{
		"STEP_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, stepEnv, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env and step env vars are included.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "STEP_VAR=step-value")
}

// TestPrepareStepEnvironment_StepOverridesWorkflow tests that step env overrides workflow env.
func TestPrepareStepEnvironment_StepOverridesWorkflow(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	stepEnv := map[string]string{
		"MY_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, stepEnv, true)

	assert.NoError(t, err)

	// Check that step value is present (not workflow value).
	assert.Contains(t, env, "MY_VAR=step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
}

func TestPrepareStepEnvironment_PersistentEnvPrecedence(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	persistentEnv := map[string]string{
		"MY_VAR": "env-step-value",
	}
	stepEnv := map[string]string{
		"MY_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, persistentEnv, stepEnv, true)

	require.NoError(t, err)
	assert.Contains(t, env, "MY_VAR=step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
	assert.NotContains(t, env, "MY_VAR=env-step-value")
}

func TestPrepareStepEnvironment_PersistentEnvOverridesWorkflow(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	persistentEnv := map[string]string{
		"MY_VAR": "env-step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, persistentEnv, nil, true)

	require.NoError(t, err)
	assert.Contains(t, env, "MY_VAR=env-step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
}

// TestPrepareStepEnvironment_MergesWorkflowAndStep tests that different keys are merged.
func TestPrepareStepEnvironment_MergesWorkflowAndStep(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"WORKFLOW_VAR": "workflow-value",
	}
	stepEnv := map[string]string{
		"STEP_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, stepEnv, true)

	assert.NoError(t, err)

	// Check that base, workflow, and step vars are all present.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "WORKFLOW_VAR=workflow-value")
	assert.Contains(t, env, "STEP_VAR=step-value")
}
