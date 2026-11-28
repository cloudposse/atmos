package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// StepRegistryEnvironment returns the environment a step's registry lookups should use, but
// only for a step whose artifacts declare `artifacts.images`. It returns nil for every other
// step, which leaves the lookup on the process environment. It takes the artifacts block so
// workflow steps and custom command steps share it.
func StepRegistryEnvironment(ctx context.Context, authManager types.AuthManager, artifacts *schema.Artifacts, identity string) (map[string]string, error) {
	defer perf.Track(nil, "workflow.StepRegistryEnvironment")()

	if artifacts == nil || len(artifacts.Images) == 0 {
		return nil, nil
	}
	return RegistryEnvironment(ctx, authManager, identity)
}

// RegistryEnvironment returns the process environment as the identity would see it, which
// carries the registry credentials (DOCKER_CONFIG) an Atmos Auth `aws/ecr` integration writes.
// A step's freshness check uses it to look up `artifacts.images` with the same credentials the
// step itself runs with.
//
// It mirrors how a step authenticates: cached credentials when valid, otherwise a full
// authentication. It returns nil without error when there is no identity or no auth manager,
// which leaves the lookup on the process environment (an ambient `docker login`).
func RegistryEnvironment(ctx context.Context, authManager types.AuthManager, identity string) (map[string]string, error) {
	defer perf.Track(nil, "workflow.RegistryEnvironment")()

	if identity == "" || authManager == nil {
		return nil, nil
	}
	if _, err := authManager.GetCachedCredentials(ctx, identity); err != nil {
		log.Debug("No valid cached credentials found, authenticating", "identity", identity, "error", err)
		if _, err = authManager.Authenticate(ctx, identity); err != nil {
			if errors.Is(err, errUtils.ErrUserAborted) {
				return nil, errUtils.ErrUserAborted
			}
			return nil, errUtils.WrapAuthenticationFailed(err, "identity %q", identity)
		}
	}
	env, err := authManager.PrepareShellEnvironment(ctx, identity, os.Environ())
	if err != nil {
		return nil, fmt.Errorf("%w: failed to prepare shell environment for identity %q: %w", errUtils.ErrAuthenticationFailed, identity, err)
	}
	return envpkg.SliceToMap(env), nil
}
