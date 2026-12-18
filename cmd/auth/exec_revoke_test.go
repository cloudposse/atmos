package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

func TestRevokeEphemeralAuthExec(t *testing.T) {
	t.Run("nil execCtx is a no-op", func(t *testing.T) {
		assert.NotPanics(t, func() { revokeEphemeralAuthExec(nil) })
	})

	t.Run("nil auth manager is a no-op", func(t *testing.T) {
		assert.NotPanics(t, func() { revokeEphemeralAuthExec(&authExecContext{identity: "id"}) })
	})

	t.Run("empty identity is a no-op", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		m := authTypes.NewMockAuthManager(ctrl)
		// No EXPECT: RevokeEphemeralIntegrations must not be called.
		revokeEphemeralAuthExec(&authExecContext{authManager: m, identity: ""})
	})

	t.Run("not in CI is a no-op", func(t *testing.T) {
		preserved := telemetry.PreserveCIEnvVars()
		t.Cleanup(func() { telemetry.RestoreCIEnvVars(preserved) })

		ctrl := gomock.NewController(t)
		m := authTypes.NewMockAuthManager(ctrl)
		// No EXPECT: outside CI the broker must not revoke.
		revokeEphemeralAuthExec(&authExecContext{authManager: m, identity: "id"})
	})

	t.Run("in CI revokes", func(t *testing.T) {
		t.Setenv("CI", "true")
		ctrl := gomock.NewController(t)
		m := authTypes.NewMockAuthManager(ctrl)
		m.EXPECT().RevokeEphemeralIntegrations(gomock.Any(), "id", gomock.Any()).Return(nil)

		revokeEphemeralAuthExec(&authExecContext{authManager: m, identity: "id"})
	})

	t.Run("in CI a revoke error is swallowed", func(t *testing.T) {
		t.Setenv("CI", "true")
		ctrl := gomock.NewController(t)
		m := authTypes.NewMockAuthManager(ctrl)
		m.EXPECT().RevokeEphemeralIntegrations(gomock.Any(), "id", gomock.Any()).Return(errors.New("boom"))

		assert.NotPanics(t, func() { revokeEphemeralAuthExec(&authExecContext{authManager: m, identity: "id"}) })
	})
}

func TestRevokeEphemeralAuthExecAfterShutdown(t *testing.T) {
	t.Setenv("CI", "true")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var revokeCtx context.Context
	manager := authTypes.NewMockAuthManager(gomock.NewController(t))
	manager.EXPECT().RevokeEphemeralIntegrations(gomock.Any(), "id", gomock.Any()).
		DoAndReturn(func(cleanupCtx context.Context, _ string, _ *bool) error {
			revokeCtx = cleanupCtx
			assert.NoError(t, cleanupCtx.Err(), "shutdown must not prevent token revocation")
			return nil
		})

	revokeEphemeralAuthExec(&authExecContext{authManager: manager, identity: "id", ctx: ctx})

	require.NotNil(t, revokeCtx)
	_, hasDeadline := revokeCtx.Deadline()
	assert.False(t, hasDeadline, "each DELETE must receive its own HTTP timeout rather than sharing a deadline")
	assert.NoError(t, revokeCtx.Err())
}

func TestAuthExecSignalDuringRevocation(t *testing.T) {
	t.Setenv("CI", "true")
	for _, tc := range []struct {
		handled bool
		code    int
	}{{false, 0}, {false, 7}, {true, 0}, {true, 7}} {
		t.Run(fmt.Sprintf("child-handled-%t/exit-%d", tc.handled, tc.code), func(t *testing.T) {
			ctx, releaseSignals := signals.WithShutdownContext(t.Context())
			t.Cleanup(releaseSignals)
			if tc.handled {
				require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
			}
			started, release := make(chan struct{}), make(chan struct{})
			releaseRevocation := sync.OnceFunc(func() { close(release) })
			t.Cleanup(releaseRevocation)
			released := make(chan bool, 1)
			var revokeCtx context.Context
			manager := authTypes.NewMockAuthManager(gomock.NewController(t))
			manager.EXPECT().RevokeEphemeralIntegrations(gomock.Any(), "id", gomock.Any()).
				DoAndReturn(func(cleanupCtx context.Context, _ string, _ *bool) error {
					revokeCtx = cleanupCtx
					close(started)
					select {
					case <-release:
						released <- true
						return nil
					case <-cleanupCtx.Done():
						released <- false
						return cleanupCtx.Err()
					}
				})
			execCtx := &authExecContext{authManager: manager, identity: "id", ctx: ctx, releaseSignals: releaseSignals}
			done := make(chan error, 1)
			go func() {
				done <- func() (resultErr error) {
					defer cleanupFinishedAuthExec(execCtx, &resultErr, tc.handled)
					defer revokeEphemeralAuthExec(execCtx)
					if tc.code != 0 {
						return errUtils.ExitCodeError{Code: tc.code}
					}
					return nil
				}()
			}()
			<-started
			if !tc.handled {
				require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
			}
			assert.NoError(t, revokeCtx.Err(), "SIGTERM must leave the revocation context live")
			releaseRevocation()
			err := <-done
			assert.True(t, <-released, "revocation must finish through release, not context cancellation")
			if tc.handled {
				assert.Equal(t, tc.code, errUtils.GetExitCode(err), "preserve a child that handled shutdown")
			} else {
				require.Error(t, err, "interruption after child completion must not return success")
				assert.Equal(t, 143, errUtils.GetExitCode(err))
			}
		})
	}
}

// TestAuthExecRevokesOnEnvironmentFailure covers failure after authentication but before child launch.
func TestAuthExecRevokesOnEnvironmentFailure(t *testing.T) {
	t.Setenv("CI", "true")
	for _, tc := range []struct {
		name               string
		environmentFailure bool
	}{
		{name: "environment rejected", environmentFailure: true},
		{name: "authentication failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := authTypes.NewMockAuthManager(gomock.NewController(t))
			scope := &authExecContext{authManager: manager, identity: "runner", ctx: t.Context()}
			manager.EXPECT().GetCachedCredentials(scope.ctx, scope.identity).Return(nil, errUtils.ErrNoCredentialsFound)
			if tc.environmentFailure {
				manager.EXPECT().Authenticate(scope.ctx, scope.identity).Return(&authTypes.WhoamiInfo{}, nil)
				manager.EXPECT().PrepareShellEnvironment(scope.ctx, scope.identity, gomock.Any()).Return(nil, assert.AnError)
				manager.EXPECT().RevokeEphemeralIntegrations(gomock.Any(), scope.identity, gomock.Any()).Return(nil)
			} else {
				manager.EXPECT().Authenticate(scope.ctx, scope.identity).Return(nil, assert.AnError)
			}

			err := prepareExecEnvironment(scope, &schema.AtmosConfiguration{})

			require.ErrorIs(t, err, assert.AnError)
			assert.Empty(t, scope.envList)
		})
	}
}
