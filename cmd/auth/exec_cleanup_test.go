package auth

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
)

type freshPolicyManager struct {
	types.AuthManager
	fresh bool
}

func (m freshPolicyManager) RequiresFreshAuthentication(string) bool { return m.fresh }

// TestPrepareAuthCredentialScope verifies that lifecycle policy, rather than a provider kind, selects private storage.
func TestPrepareAuthCredentialScope(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		t.Run(fmt.Sprint(fresh), func(t *testing.T) {
			delegate := types.NewMockAuthManager(gomock.NewController(t))
			manager := freshPolicyManager{AuthManager: delegate, fresh: fresh}
			scope := &authExecContext{authManager: manager, identity: "ROLE", ctx: t.Context()}
			t.Cleanup(func() { require.NoError(t, cleanupAuthCredentialScope(scope)) })
			err := prepareAuthCredentialScope(scope, &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{Keyring: schema.KeyringConfig{Type: types.CredentialStoreTypeMemory}},
			}, "atmos-auth-test-")
			require.NoError(t, err)
			if fresh {
				require.DirExists(t, scope.credentialDir)
				assert.True(t, filepath.IsAbs(scope.credentialDir))
			} else {
				assert.Empty(t, scope.credentialDir)
				assert.Same(t, delegate, scope.authManager.(freshPolicyManager).AuthManager)
			}
		})
	}
}

// No manager logout or integration cleanup may run; unexpected mock calls fail this test.
func TestCleanupGitLabAuthExecPreservesSessions(t *testing.T) {
	manager := types.NewMockAuthManager(gomock.NewController(t))
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mock-credentials"), []byte("synthetic"), 0o600))

	require.NoError(t, cleanupAuthCredentialScope(&authExecContext{authManager: manager, identity: "role", credentialDir: dir}))

	assert.NoDirExists(t, dir)
	for _, execCtx := range []*authExecContext{nil, {}, {identity: "role"}, {authManager: manager}} {
		require.NoError(t, cleanupAuthCredentialScope(execCtx))
	}
}

func TestCleanupGitLabAuthExecReportsFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, []byte("synthetic"), 0o600))

	invalidPath := file + "\x00"
	err := cleanupAuthCredentialScope(&authExecContext{credentialDir: invalidPath})

	require.ErrorIs(t, err, errUtils.ErrRemoveDirectory)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.FileExists(t, file)

	resultErr := errUtils.ErrAuthenticationFailed
	cleanupFailedAuthCredentialScope(&authExecContext{credentialDir: invalidPath}, &resultErr)
	assert.ErrorIs(t, resultErr, errUtils.ErrAuthenticationFailed, "cleanup failure must preserve the original setup error")
	assert.ErrorIs(t, resultErr, errUtils.ErrRemoveDirectory)
}

func TestCleanupFailedGitLabAuthExecAfterShutdown(t *testing.T) {
	ctx, release := signals.WithShutdownContext(context.Background())
	t.Cleanup(release)
	released := false
	execCtx := &authExecContext{
		ctx: ctx, credentialDir: filepath.Join(t.TempDir(), "invalid") + "\x00",
		releaseSignals: func() { released = true; release() },
	}
	require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
	resultErr := errUtils.ErrAuthenticationFailed

	cleanupFailedAuthCredentialScope(execCtx, &resultErr)

	assert.Equal(t, 143, errUtils.GetExitCode(resultErr))
	assert.ErrorIs(t, resultErr, errUtils.ErrAuthenticationFailed)
	assert.ErrorIs(t, resultErr, errUtils.ErrRemoveDirectory)
	assert.True(t, released, "cleanup failure must still release signal ownership")
}

func TestCleanupFailedGitLabAuthExecSignalDuringCleanup(t *testing.T) {
	for _, failCleanup := range []bool{false, true} {
		t.Run(fmt.Sprintf("cleanup-failure=%t", failCleanup), func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			directory := t.TempDir()
			if failCleanup {
				directory += "\x00"
			}
			execCtx := &authExecContext{
				ctx: ctx, credentialDir: directory,
				releaseSignals: func() {
					require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
					release()
				},
			}
			resultErr := errUtils.ErrAuthenticationFailed

			cleanupFailedAuthCredentialScope(execCtx, &resultErr)

			assert.Equal(t, 143, errUtils.GetExitCode(resultErr))
			assert.ErrorIs(t, resultErr, errUtils.ErrAuthenticationFailed)
			assert.Equal(t, syscall.SIGTERM, signals.CancellationSignal(ctx))
			if failCleanup {
				assert.ErrorIs(t, resultErr, errUtils.ErrRemoveDirectory)
			} else {
				assert.NoDirExists(t, directory)
			}
		})
	}
}

// A manager without the optional policy retains its normal profile fallback.
func TestPrepareAuthCredentialScopeUnknownIdentity(t *testing.T) {
	manager := types.NewMockAuthManager(gomock.NewController(t))
	scope := &authExecContext{authManager: manager, identity: "another-profile/role"}
	require.NoError(t, prepareAuthCredentialScope(scope, &schema.AtmosConfiguration{}, "atmos-auth-test-"))
	assert.Empty(t, scope.credentialDir)
}

func TestPrepareAuthCredentialScopeSetupError(t *testing.T) {
	for _, variable := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(variable, filepath.Join(t.TempDir(), "missing"))
	}
	scope := &authExecContext{ctx: t.Context(), authManager: freshPolicyManager{fresh: true}, identity: "role"}
	t.Cleanup(func() { require.NoError(t, cleanupAuthCredentialScope(scope)) })
	err := prepareAuthCredentialScope(scope, &schema.AtmosConfiguration{}, "atmos-auth-test-")
	require.ErrorIs(t, err, errUtils.ErrCreateTempDir)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.Empty(t, scope.credentialDir)
}

// TestDeferredGitLabCredentialScope verifies that a deferred manager preserves the root policy.
func TestDeferredGitLabCredentialScope(t *testing.T) {
	setupGitLabExecFixture(t, false)
	config, _, err := loadAuthManagerForEnv(newIdentityFlowTestCmd(t), viper.GetViper())
	require.NoError(t, err)
	manager := deferred.NewManager(deferred.AuthOptions{Config: config})
	require.True(t, types.ManagerRequiresFreshAuthentication(manager, "PRODUCTION"))
	require.False(t, types.ManagerRequiresFreshAuthentication(manager, "unknown"))
}
