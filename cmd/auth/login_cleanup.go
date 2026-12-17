package auth

import (
	"context"
	"errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
)

// loginAuthManager owns temporary credential files for providers requiring fresh authentication.
type loginAuthManager struct {
	auth.AuthManager
	config *schema.AtmosConfiguration
}

// Authenticate preserves shared profiles and any scope owned by an enclosing command.
func (m *loginAuthManager) Authenticate(ctx context.Context, identityName string) (info *types.WhoamiInfo, resultErr error) {
	defer perf.Track(nil, "auth.login.Authenticate")()
	scope := &authExecContext{ctx: ctx, authManager: m.AuthManager, identity: identityName}
	defer finishAuthLogin(scope, &resultErr)
	if err := prepareAuthCredentialScope(scope, m.config, "atmos-auth-login-"); err != nil {
		return nil, err
	}
	return scope.authManager.Authenticate(scope.ctx, scope.identity)
}

// finishAuthLogin checks the final signal cause after releasing shutdown ownership.
func finishAuthLogin(scope *authExecContext, resultErr *error) {
	if cleanupErr := cleanupAuthCredentialScope(scope); cleanupErr != nil {
		*resultErr = errors.Join(*resultErr, cleanupErr)
	}
	if sig := signals.CancellationSignal(scope.ctx); scope.releaseSignals != nil && sig != nil {
		*resultErr = errUtils.WithExitCode(errors.Join(*resultErr, context.Cause(scope.ctx)), signals.ExitCodeForSignal(sig))
	}
}
