package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
)

// prepareAuthCredentialScope isolates files before authentication can write them.
// It preserves the configured realm and process cache without changing global environment.
func prepareAuthCredentialScope(execCtx *authExecContext, config *schema.AtmosConfiguration, prefix string) error {
	return prepareAuthCredentialScopeAt(execCtx, config, os.TempDir(), prefix)
}

// prepareAuthCredentialScopeAt lets a nested export live under its owning invocation.
func prepareAuthCredentialScopeAt(execCtx *authExecContext, config *schema.AtmosConfiguration, parent, prefix string) error {
	defer perf.Track(nil, "auth.exec.prepareAuthCredentialScope")()

	if !types.ManagerRequiresFreshAuthentication(execCtx.authManager, execCtx.identity) {
		return nil
	}
	execCtx.ctx, execCtx.releaseSignals = signals.WithShutdownContext(execCtx.ctx)
	if err := execCtx.ctx.Err(); err != nil {
		return err
	}

	basePath, err := filepath.Abs(parent)
	if err != nil {
		return fmt.Errorf("%w: invocation credential directory: %w", errUtils.ErrPathResolution, err)
	}
	execCtx.credentialDir, err = os.MkdirTemp(basePath, prefix)
	if err != nil {
		return fmt.Errorf("%w: invocation credential directory: %w", errUtils.ErrCreateTempDir, err)
	}
	execCtx.authManager, err = auth.NewDefaultManagerWithOptions(&config.Auth, config.CliConfigPath,
		auth.WithCredentialFilesBasePath(execCtx.credentialDir))
	return err
}

// cleanupAuthCredentialScope removes only files owned by this invocation. Logging out
// the identity would also remove shared profiles and integration sessions (such as ECR).
func cleanupAuthCredentialScope(execCtx *authExecContext) error {
	defer perf.Track(nil, "auth.exec.cleanupAuthCredentialScope")()

	if execCtx == nil {
		return nil
	}
	if execCtx.releaseSignals != nil {
		defer execCtx.releaseSignals()
	}
	return removeAuthCredentialDir(execCtx.credentialDir)
}

// removeAuthCredentialDir deletes an invocation-owned directory; an empty path means nothing is owned.
func removeAuthCredentialDir(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("%w: invocation credential directory: %w", errUtils.ErrRemoveDirectory, err)
	}
	return nil
}

// cleanupFinishedAuthExec preserves a child's handled signal status but
// reports interruption that arrives later, while command-end revocation runs.
func cleanupFinishedAuthExec(execCtx *authExecContext, resultErr *error, childHandledShutdown bool) {
	if cleanupErr := cleanupAuthCredentialScope(execCtx); cleanupErr != nil {
		*resultErr = errors.Join(*resultErr, cleanupErr)
	}
	if !childHandledShutdown {
		if sig := signals.CancellationSignal(execCtx.ctx); sig != nil {
			// Use the same exit-code carrier as the child, placing shutdown first
			// so a later interruption takes precedence over the completed child.
			*resultErr = errors.Join(
				fmt.Errorf("%w: %w", errUtils.ExitCodeError{Code: signals.ExitCodeForSignal(sig)}, context.Cause(execCtx.ctx)),
				*resultErr)
		}
	}
}

// cleanupFailedAuthCredentialScope handles credentials written before setup returns an error.
func cleanupFailedAuthCredentialScope(execCtx *authExecContext, resultErr *error) {
	if *resultErr != nil {
		if cleanupErr := cleanupAuthCredentialScope(execCtx); cleanupErr != nil {
			*resultErr = errors.Join(*resultErr, cleanupErr)
		}
		if sig := signals.CancellationSignal(execCtx.ctx); sig != nil {
			*resultErr = errUtils.WithExitCode(*resultErr, signals.ExitCodeForSignal(sig))
		}
	}
}
