package exec

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

var errNoCachedCredentials = errors.New("no cached credentials")

// TestPrepareExtendedStepExecutorReplacesStepEnv checks that a step without an identity does not
// inherit credential variables an earlier step's identity prepared in the run's executor.
func TestPrepareExtendedStepExecutorReplacesStepEnv(t *testing.T) {
	executor := stepPkg.NewStepExecutor()
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	workflow := &schema.WorkflowDefinition{}

	recovery := prepareExtendedStepExecutor(workflow, []string{"BASE=1", "AWS_SECRET_ACCESS_KEY=recovery"}, extendedStepOptions{
		Executor: executor, AuthManager: manager, Identity: "prod", EnvironmentIdentity: "prod",
	})
	require.Equal(t, "recovery", recovery.Env["AWS_SECRET_ACCESS_KEY"], "the identity step runs with its credentials")

	script := prepareExtendedStepExecutor(workflow, []string{"BASE=1"}, extendedStepOptions{Executor: executor, AuthManager: manager})

	assert.NotContains(t, script.Env, "AWS_SECRET_ACCESS_KEY", "a later identity-free step must not keep another step's credentials")
	assert.Equal(t, "1", script.Env["BASE"])
}

// TestPrepareStepEnvironmentSerializesCredentialPreparation checks that steps preparing credentials
// concurrently on one auth manager (parallel or matrix children) never authenticate at the same time,
// since the manager keeps the chain it is authenticating as shared state.
func TestPrepareStepEnvironmentSerializesCredentialPreparation(t *testing.T) {
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	var active, maxActive atomic.Int32
	manager.EXPECT().GetCachedCredentials(gomock.Any(), gomock.Any()).Return(nil, errNoCachedCredentials).AnyTimes()
	manager.EXPECT().Authenticate(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, string) (*authtypes.WhoamiInfo, error) {
		now := active.Add(1)
		for {
			highest := maxActive.Load()
			if now <= highest || maxActive.CompareAndSwap(highest, now) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		return &authtypes.WhoamiInfo{}, nil
	}).AnyTimes()
	manager.EXPECT().PrepareShellEnvironment(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, identity string, env []string) ([]string, error) {
			return append(env, "IDENTITY="+identity), nil
		}).AnyTimes()

	identities := []string{"dev", "staging", "prod", "audit"}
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

	assert.Equal(t, int32(1), maxActive.Load(), "one login at a time on the shared manager")
	for i, identity := range identities {
		require.NoError(t, errs[i])
		assert.Contains(t, envs[i], "IDENTITY="+identity, "each step gets its own identity's environment")
	}
}
