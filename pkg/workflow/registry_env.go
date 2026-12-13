package workflow

import (
	"context"
	"errors"
	"fmt"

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
func StepRegistryEnvironment(ctx context.Context, authManager types.AuthManager, artifacts *schema.Artifacts, identity string, layers StepEnvLayers) (map[string]string, error) {
	defer perf.Track(nil, "workflow.StepRegistryEnvironment")()

	if artifacts == nil || len(artifacts.Images) == 0 {
		return nil, nil
	}
	return RegistryEnvironment(ctx, authManager, identity, layers)
}

// RegistryEnvironment returns the environment the step executes with, which carries the registry
// credentials (DOCKER_CONFIG) the step's own env or an Atmos Auth `aws/ecr` integration provides.
// A step's freshness check uses it to look up `artifacts.images` with the same credentials the
// step itself runs with.
//
// The layers argument holds the step's own environment in execution order. The pre-identity layers are merged
// over the base environment and handed to the identity, which mirrors how a step authenticates:
// cached credentials when valid, otherwise a full authentication. The post-identity layer is
// applied on top of the identity's environment.
//
// With no identity (or no auth manager) the result is the base environment with the layers applied.
// A supplied base is always returned, because it can carry values the process environment lacks
// (a global `env` entry such as DOCKER_CONFIG). The result is nil only when no base is supplied
// and no layer changes anything, which leaves the lookup on the process environment (an ambient
// `docker login`).
func RegistryEnvironment(ctx context.Context, authManager types.AuthManager, identity string, layers StepEnvLayers) (map[string]string, error) {
	defer perf.Track(nil, "workflow.RegistryEnvironment")()

	if identity == "" || authManager == nil {
		if !layers.changesEnvironment() {
			return nil, nil
		}
		return layers.applyAfterIdentity(envpkg.SliceToMap(layers.beforeIdentity())), nil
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
	env, err := authManager.PrepareShellEnvironment(ctx, identity, layers.beforeIdentity())
	if err != nil {
		return nil, fmt.Errorf("%w: failed to prepare shell environment for identity %q: %w", errUtils.ErrAuthenticationFailed, identity, err)
	}
	return layers.applyAfterIdentity(envpkg.SliceToMap(env)), nil
}
