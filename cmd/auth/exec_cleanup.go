package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
)

// prepareGitLabAuthExec isolates credential files before authentication can write them.
// It preserves the configured realm and process cache without changing global environment.
func prepareGitLabAuthExec(execCtx *authExecContext, config *schema.AtmosConfiguration) error {
	defer perf.Track(nil, "auth.exec.prepareGitLabAuthExec")()

	// Configured identity keys are normalized by the manager; flags may use mixed case.
	identityName := execCtx.identity
	identities := execCtx.authManager.GetIdentities()
	if _, exists := identities[identityName]; !exists {
		identityName = strings.ToLower(identityName)
		if _, exists := identities[identityName]; !exists {
			// Authenticate offers profile fallback for identities outside the loaded config.
			return nil
		}
	}
	kind, err := execCtx.authManager.GetProviderKindForIdentity(identityName)
	if err != nil {
		return err
	}
	if kind != types.ProviderKindGitLabOIDC {
		return nil
	}
	execCtx.identity = identityName
	execCtx.ctx, execCtx.releaseSignals = signals.WithShutdownContext(execCtx.ctx)
	if err := execCtx.ctx.Err(); err != nil {
		return err
	}

	basePath, err := filepath.Abs(os.TempDir())
	if err != nil {
		return fmt.Errorf("%w: GitLab OIDC credential directory: %w", errUtils.ErrPathResolution, err)
	}
	execCtx.credentialDir, err = os.MkdirTemp(basePath, "atmos-auth-exec-")
	if err != nil {
		return fmt.Errorf("%w: GitLab OIDC credential directory: %w", errUtils.ErrCreateTempDir, err)
	}
	execCtx.authManager, err = auth.NewDefaultManagerWithOptions(&config.Auth, config.CliConfigPath,
		auth.WithCredentialFilesBasePath(execCtx.credentialDir))
	return err
}

// cleanupGitLabAuthExec removes only files owned by this invocation. Logging out
// the identity would also remove shared profiles and integration sessions (such as ECR).
func cleanupGitLabAuthExec(execCtx *authExecContext) error {
	defer perf.Track(nil, "auth.exec.cleanupGitLabAuthExec")()

	if execCtx == nil {
		return nil
	}
	if execCtx.releaseSignals != nil {
		defer execCtx.releaseSignals()
	}
	if execCtx.credentialDir == "" {
		return nil
	}
	if err := os.RemoveAll(execCtx.credentialDir); err != nil {
		return fmt.Errorf("%w: GitLab OIDC credential directory: %w", errUtils.ErrRemoveDirectory, err)
	}
	return nil
}

// cleanupFinishedGitLabAuthExec preserves a child's handled signal status but
// reports interruption that arrives later, while command-end revocation runs.
func cleanupFinishedGitLabAuthExec(execCtx *authExecContext, resultErr *error, childHandledShutdown bool) {
	if cleanupErr := cleanupGitLabAuthExec(execCtx); cleanupErr != nil {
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

// cleanupFailedGitLabAuthExec handles credentials written before setup returns an error.
func cleanupFailedGitLabAuthExec(execCtx *authExecContext, resultErr *error) {
	if *resultErr != nil {
		if cleanupErr := cleanupGitLabAuthExec(execCtx); cleanupErr != nil {
			*resultErr = errors.Join(*resultErr, cleanupErr)
		}
		if sig := signals.CancellationSignal(execCtx.ctx); sig != nil {
			*resultErr = errUtils.WithExitCode(*resultErr, signals.ExitCodeForSignal(sig))
		}
	}
}
