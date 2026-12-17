package auth

import (
	"context"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/signals"
)

func TestLoginAuthManagerAlreadyInterrupted(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			require.True(t, signals.HandleShutdownSignal(sig))
			manager := types.NewMockAuthManager(gomock.NewController(t))
			fresh := freshPolicyManager{AuthManager: manager, fresh: true}

			info, err := (&loginAuthManager{AuthManager: fresh}).Authenticate(ctx, "runner")

			assert.Nil(t, info)
			require.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, signals.ExitCodeForSignal(sig), errUtils.GetExitCode(err))
		})
	}
}

func TestFinishGitLabAuthLoginSignalAtRelease(t *testing.T) {
	for _, timing := range []string{"uninterrupted", "before release", "during release"} {
		t.Run(timing, func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			if timing == "before release" {
				require.True(t, signals.HandleShutdownSignal(syscall.SIGINT))
			}
			releaseSignals := func() {
				if timing != "uninterrupted" {
					require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
				}
				release()
			}
			var resultErr error

			scope := &authExecContext{ctx: ctx, releaseSignals: releaseSignals}
			finishAuthLogin(scope, &resultErr)

			switch timing {
			case "uninterrupted":
				require.NoError(t, resultErr)
				assert.Nil(t, signals.CancellationSignal(ctx), "normal release must not create a signal cause")
			case "before release":
				assert.Equal(t, 130, errUtils.GetExitCode(resultErr), "release must preserve the first signal")
				assert.Equal(t, syscall.SIGINT, signals.CancellationSignal(ctx))
			case "during release":
				assert.Equal(t, 143, errUtils.GetExitCode(resultErr), "the final check must include shutdown during release")
				assert.Equal(t, syscall.SIGTERM, signals.CancellationSignal(ctx))
			}
		})
	}
}
