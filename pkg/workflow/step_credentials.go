package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

const logKeyStep = "step"

// stepCredentialSlot lets one step at a time prepare identity credentials; see
// PrepareStepEnvironment. It is a one-slot channel rather than a mutex so a step waiting for it
// can stop when its context ends.
var stepCredentialSlot = make(chan struct{}, 1)

// StepEnvironmentRequest describes the environment one workflow or custom command step runs with.
type StepEnvironmentRequest struct {
	// BaseEnv is the system environment plus the global env and the toolchain PATH.
	BaseEnv []string
	// Identity is the step's identity; empty means the step runs without one.
	Identity string
	// StepName names the step in errors and logs.
	StepName string
	// AuthManager prepares the identity's credentials. It is required when Identity is set.
	AuthManager authTypes.AuthManager
	// WorkflowEnv, PersistentEnv and StepEnv are merged over BaseEnv in this order, so a later
	// layer wins: a step's env can override a value an earlier env step established.
	WorkflowEnv   map[string]string
	PersistentEnv map[string]string
	StepEnv       map[string]string
	// DeliversEnvironment reports whether the step hands the environment to a process, so an
	// identity-free step is checked for unmanaged credential variables.
	DeliversEnvironment bool
}

// PrepareStepEnvironment returns the complete environment for a step: the base environment with
// the workflow, persistent env-step and step values merged on top and, when the step has an
// identity, that identity's credentials.
func PrepareStepEnvironment(ctx context.Context, request *StepEnvironmentRequest) ([]string, error) {
	defer perf.Track(nil, "workflow.PrepareStepEnvironment")()

	// Make a copy of BaseEnv to avoid modifying the caller's slice.
	stepEnv := make([]string, len(request.BaseEnv))
	copy(stepEnv, request.BaseEnv)

	// Merge workflow, persistent env-step, and step env vars into a single map.
	// Later layers take precedence, so a current step's env can override a value
	// established by an earlier env step.
	// This ensures duplicate keys are resolved before adding to the environment.
	mergedEnv := make(map[string]string, len(request.WorkflowEnv))
	for k, v := range request.WorkflowEnv {
		mergedEnv[k] = v
	}
	for k, v := range request.PersistentEnv {
		mergedEnv[k] = v
	}
	for k, v := range request.StepEnv {
		mergedEnv[k] = v
	}
	if pathOverride, ok := mergedEnv["PATH"]; ok {
		// Workflow templates commonly extend PATH with the process PATH, for example
		// `PATH: /workspace/.context/bin:{{ env "PATH" }}`. At this point BaseEnv
		// has already added the workflow toolchain directories, so replacing PATH
		// would otherwise make declared tools unavailable to the step.
		mergedEnv["PATH"] = MergeWorkflowPath(pathOverride, LastEnvironmentValue(request.BaseEnv, "PATH"))
	}
	if len(mergedEnv) > 0 {
		stepEnv = append(stepEnv, envpkg.ConvertMapToSlice(mergedEnv)...)
	}

	// No identity specified, use base environment (system + global + toolchain + workflow + persistent + step env).
	if request.Identity == "" {
		if request.DeliversEnvironment {
			return stepEnv, guard.UnmanagedEnvironment(ctx)
		}
		return stepEnv, nil
	}

	if request.AuthManager == nil {
		return nil, errUtils.Build(errUtils.ErrAuthManager).
			WithExplanation("auth manager is not initialized").
			WithContext("identity", request.Identity).
			WithContext(logKeyStep, request.StepName).
			Err()
	}
	return prepareIdentityEnvironment(ctx, request, stepEnv)
}

// prepareIdentityEnvironment authenticates the step's identity when it has no valid cached
// credentials and returns stepEnv with the identity's credentials. Steps of a parallel or matrix
// group prepare credentials concurrently on one shared auth manager, which keeps the chain it is
// authenticating as manager state, so the whole sequence (cache check, login and environment
// preparation) runs for one step at a time.
func prepareIdentityEnvironment(ctx context.Context, request *StepEnvironmentRequest, stepEnv []string) ([]string, error) {
	canceled := func() error {
		return fmt.Errorf("%w: waiting to prepare credentials for identity %q in step %q: %w",
			errUtils.ErrAuthenticationFailed, request.Identity, request.StepName, ctx.Err())
	}
	select {
	case stepCredentialSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, canceled()
	}
	defer func() { <-stepCredentialSlot }()
	// A select with a free slot and an ended context picks either case, so a step canceled while
	// it waited can still get the slot: stop it here, before any login work.
	if ctx.Err() != nil {
		return nil, canceled()
	}

	if err := authenticateIfNeeded(ctx, request); err != nil {
		return nil, err
	}

	// Prepare shell environment with authentication credentials.
	// Pass stepEnv (system + global + toolchain + workflow + step) to let auth configure credentials.
	authEnv, authErr := request.AuthManager.PrepareShellEnvironment(ctx, request.Identity, stepEnv)
	if authErr != nil {
		return nil, fmt.Errorf("%w: failed to prepare shell environment for identity %q in step %q: %w", errUtils.ErrAuthenticationFailed, request.Identity, request.StepName, authErr)
	}

	log.Debug("Prepared environment with identity", "identity", request.Identity, logKeyStep, request.StepName)
	return authEnv, nil
}

// authenticateIfNeeded uses the identity's cached credentials when they are valid (a passive
// check, no prompts) and authenticates only when they are missing or expired.
func authenticateIfNeeded(ctx context.Context, request *StepEnvironmentRequest) error {
	_, err := request.AuthManager.GetCachedCredentials(ctx, request.Identity)
	if err == nil {
		return nil
	}
	if guard.IsCredentialPolicyFailure(err) {
		return err
	}
	log.Debug("No valid cached credentials found, authenticating", "identity", request.Identity, "error", err)
	// No valid cached credentials - perform full authentication.
	if _, err = request.AuthManager.Authenticate(ctx, request.Identity); err == nil {
		return nil
	}
	// Check for user cancellation - return clean error without wrapping.
	if errors.Is(err, errUtils.ErrUserAborted) {
		return errUtils.ErrUserAborted
	}
	// Scope with the identity first so it is never lost (the manager's own scope is deduplicated).
	return errUtils.WrapAuthenticationFailed(errUtils.WrapAuthenticationFailed(err, "identity %q", request.Identity), "step %q", request.StepName)
}

// LastEnvironmentValue returns the effective value for key in env, where later
// entries take precedence. This matches the environment semantics used for
// subprocesses and lets a toolchain PATH override the inherited system PATH.
func LastEnvironmentValue(env []string, key string) string {
	var value string
	for _, entry := range env {
		entryKey, entryValue, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(entryKey, key) {
			value = entryValue
		}
	}
	return value
}

// MergeWorkflowPath combines a workflow PATH override with the already
// toolchain-augmented PATH. When both values share a suffix, that suffix is
// retained once and toolchain directories are placed after the custom prefix.
func MergeWorkflowPath(overridePath string, toolchainPath string) string {
	if overridePath == "" || toolchainPath == "" {
		return overridePath
	}

	separator := string(os.PathListSeparator)
	overrideEntries := strings.Split(overridePath, separator)
	toolchainEntries := strings.Split(toolchainPath, separator)

	commonSuffix := 0
	for commonSuffix < len(overrideEntries) && commonSuffix < len(toolchainEntries) {
		overrideEntry := overrideEntries[len(overrideEntries)-1-commonSuffix]
		toolchainEntry := toolchainEntries[len(toolchainEntries)-1-commonSuffix]
		if overrideEntry != toolchainEntry {
			break
		}
		commonSuffix++
	}

	merged := make([]string, 0, len(overrideEntries))
	merged = append(merged, overrideEntries[:len(overrideEntries)-commonSuffix]...)
	merged = append(merged, toolchainEntries[:len(toolchainEntries)-commonSuffix]...)
	merged = append(merged, overrideEntries[len(overrideEntries)-commonSuffix:]...)
	return strings.Join(merged, separator)
}
