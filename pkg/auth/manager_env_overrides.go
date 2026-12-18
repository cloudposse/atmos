package auth

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// initCliConfigFn, createAuthManager, and setEnvWithRestoreFn are
// package-level hooks used by CreateAndAuthenticateManagerWithEnvOverrides.
// They are variables (not constants) only so tests can substitute fakes
// without needing real atmos config fixtures or simulating os.Setenv
// failures. Production code always uses the real defaults.
//
// Category B: the env-override entry point is used by the MCP server's scoped
// auth flow, which has no specific (component, stack) target. We route it
// through the SCAN variant so stack-level default identities (including those
// declared in imported _defaults.yaml files) are discovered after the env
// overrides trigger a fresh cfg.InitCliConfig. See
// docs/fixes/2026-04-08-atmos-auth-identity-resolution-fixes.md.
var (
	initCliConfigFn     = cfg.InitCliConfig
	createAuthManager   = CreateAndAuthenticateManagerWithStackScan
	setEnvWithRestoreFn = env.SetWithRestore
)

// managerEnvOverridesMu serializes calls to
// CreateAndAuthenticateManagerWithEnvOverrides. It is required for
// correctness, not just hardening: the function mutates os.Environ() and
// then reads it back via cfg.InitCliConfig (Viper). Without this lock,
// concurrent invocations would race — goroutine A's InitCliConfig could
// observe goroutine B's ATMOS_* overrides and load the wrong profile and
// identities for A.
//
// The lock lives at this composition layer (rather than inside
// env.SetWithRestore) because the unsafe pattern is the *read-after-write*
// across multiple steps. The env.SetWithRestore primitive on its own is
// fine for callers that don't subsequently read os.Environ().
var managerEnvOverridesMu sync.Mutex

// CreateAndAuthenticateManagerWithEnvOverrides builds and authenticates an
// AuthManager "as if" the given ATMOS_* environment variables were set on
// the parent process.
//
// It is the composition of three concerns a caller would otherwise orchestrate
// manually:
//
//  1. env.SetWithRestore — temporarily applies ATMOS_* variables from the
//     map to os.Environ() and returns a restore closure. The generic
//     save/set/restore primitive lives in pkg/env.
//  2. cfg.InitCliConfig — re-loads the atmos configuration so that
//     ATMOS_PROFILE / ATMOS_CLI_CONFIG_PATH / ATMOS_BASE_PATH from step 1
//     influence which profile and identities are discovered.
//  3. CreateAndAuthenticateManagerWithAtmosConfig — constructs and
//     authenticates the manager against the freshly-loaded config.
//
// Only keys with the ATMOS_* prefix in envOverrides are applied — other keys
// are silently ignored. This primitive is intentionally scoped to atmos
// config/identity resolution; callers that need to mutate arbitrary env
// variables should use env.SetWithRestore directly.
//
// The env overrides are reverted before this function returns. The returned
// manager's identity map and credentials are already populated during
// construction, so the restoration does not affect subsequent use.
//
// Returns (nil, nil) under the same conditions as
// CreateAndAuthenticateManagerWithAtmosConfig: authentication disabled, no
// identity specified, or no default identity configured. Callers that require
// a non-nil manager must check explicitly.
//
// Goroutine-safe: a package-level mutex (managerEnvOverridesMu) serializes
// concurrent calls to prevent races between the os.Environ() write and the
// subsequent cfg.InitCliConfig read. Concurrent callers will block rather
// than observe each other's overrides.
//
// The overrides never outlive ctx. Authentication does not honor a context, so a caller that
// stops waiting for a stalled one leaves this call running; the environment is then restored
// as soon as ctx is done, and not when the authentication returns, so nothing the caller does
// next (such as starting an AI CLI that inherits the environment) sees another server's
// settings. For the same reason a call whose ctx is done before its turn comes applies
// nothing, and a result completed after ctx is done is discarded.
func CreateAndAuthenticateManagerWithEnvOverrides(ctx context.Context, envOverrides map[string]string) (AuthManager, error) {
	defer perf.Track(nil, "auth.CreateAndAuthenticateManagerWithEnvOverrides")()

	// Serialize: see managerEnvOverridesMu doc for why this is correctness,
	// not just hardening.
	managerEnvOverridesMu.Lock()
	defer managerEnvOverridesMu.Unlock()

	// The caller may have stopped waiting while this call waited for its turn.
	if err := scopedAuthAbandoned(ctx); err != nil {
		return nil, err
	}

	atmosOnly := filterAtmosOverrides(envOverrides)

	restore, err := applyEnvOverrides(atmosOnly)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to apply ATMOS_* env overrides: %w", errUtils.ErrAuthManager, err)
	}
	restoreOnce := sync.OnceFunc(func() { restoreEnvOverrides(restore) })
	defer restoreOnce()
	stop := context.AfterFunc(ctx, restoreOnce)
	defer stop()

	loadedConfig, err := initCliConfigFn(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to initialize CLI config for scoped auth manager: %w", errUtils.ErrAuthManager, err)
	}

	// The configuration may have been read after the overrides were restored: do not
	// authenticate with it.
	if err := scopedAuthAbandoned(ctx); err != nil {
		return nil, err
	}

	manager, err := createAuthManager(
		"", &loadedConfig.Auth, cfg.IdentityFlagSelectValue, &loadedConfig,
	)
	if err != nil {
		return nil, err
	}
	if err := scopedAuthAbandoned(ctx); err != nil {
		return nil, err
	}
	return manager, nil
}

// scopedAuthAbandoned returns an error when the caller of a scoped authentication stopped
// waiting for it.
func scopedAuthAbandoned(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: scoped authentication stopped: %w", errUtils.ErrAuthManager, err)
	}
	return nil
}

// environMu guards the process environment while scoped overrides are applied or restored,
// and overrideBase. It is held only for those short steps, never across an authentication, so
// Environ does not wait for one.
var (
	environMu sync.Mutex
	// The process environment from before the scoped overrides in effect were applied, or
	// nil when none are.
	overrideBase []string
)

// applyEnvOverrides applies the scoped overrides to the process environment and records the
// environment from before them for Environ. On failure the overrides applied so far are
// restored and no restore function is returned.
func applyEnvOverrides(overrides map[string]string) (func(), error) {
	environMu.Lock()
	defer environMu.Unlock()

	base := os.Environ()
	restore, err := setEnvWithRestoreFn(overrides)
	if err != nil {
		if restore != nil {
			restore()
		}
		return nil, err
	}
	overrideBase = base
	return restore, nil
}

// restoreEnvOverrides restores the process environment from before the scoped overrides.
func restoreEnvOverrides(restore func()) {
	environMu.Lock()
	defer environMu.Unlock()

	restore()
	overrideBase = nil
}

// Environ returns a snapshot of the process environment, like os.Environ, that never contains
// the scoped ATMOS_* overrides of a CreateAndAuthenticateManagerWithEnvOverrides call in
// progress: while one runs, it returns the environment from before the overrides were applied.
// It does not wait for the authentication to finish.
//
// Use it to build the environment of a child process that can start while a scoped
// authentication runs; a plain os.Environ would hand its overrides, such as another server's
// ATMOS_PROFILE, to that child.
func Environ() []string {
	environMu.Lock()
	defer environMu.Unlock()

	if overrideBase != nil {
		return slices.Clone(overrideBase)
	}
	return os.Environ()
}

// filterAtmosOverrides returns a new map containing only the entries whose
// key has the canonical Atmos env-var prefix (cfg.AtmosEnvVarPrefix). Nil
// or empty input yields nil.
//
// Keys are normalized to uppercase before the prefix check and in the output.
// This matters because the main caller path (MCP server `env:` blocks in
// atmos.yaml / .atmos.d/mcp.yaml) loads the map via Viper, which lowercases
// all YAML map keys — so an authored `ATMOS_PROFILE: managers` reaches this
// function as `atmos_profile: managers` and would otherwise be silently
// dropped. See cloudposse/atmos#2349. Config loading now keeps the spelling of
// these keys, so the uppercase normalization here only matters for callers
// that pass keys in another case.
func filterAtmosOverrides(overrides map[string]string) map[string]string {
	if len(overrides) == 0 {
		return nil
	}
	out := make(map[string]string, len(overrides))
	for k, v := range overrides {
		normalized := strings.ToUpper(k)
		if strings.HasPrefix(normalized, cfg.AtmosEnvVarPrefix) {
			out[normalized] = v
		}
	}
	return out
}
