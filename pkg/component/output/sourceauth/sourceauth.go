// Package sourceauth gives an output reader the identity of the source component (FR-007d).
//
// A read uses the identity that is configured for the source component, as `!terraform.state` does.
// The identity of the component that reads is never used. A source with no `auth` section uses the
// ambient environment, the same default as its own commands.
package sourceauth

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/component/output"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// PrepareFunc authenticates an identity and returns its environment.
type PrepareFunc func(ctx context.Context, atmosConfig *schema.AtmosConfiguration, identity string) ([]string, error)

// Prepare authenticates an identity and returns its environment. It is a variable so that the tests of
// each reader can use a fake identity and need no credentials.
var Prepare PrepareFunc = prepareIdentityEnvironment

// processEnv serializes the reads that change the process environment, because the environment is
// shared by every goroutine of the command.
var processEnv sync.Mutex

// Environment returns the environment variables that the identity of the source component adds or
// changes, as `KEY=value` entries. It returns nil when the source declares no `auth` section or no
// identity is selected. A failure to authenticate is an error that names the component and the stack.
func Environment(ctx context.Context, req *output.Request) ([]string, error) {
	defer perf.Track(req.AtmosConfig, "sourceauth.Environment")()

	// The comparison below reads the process environment, which a running read may have changed.
	processEnv.Lock()
	defer processEnv.Unlock()
	return environment(ctx, req)
}

func environment(ctx context.Context, req *output.Request) ([]string, error) {
	if auth, _ := req.Section[cfg.AuthSectionName].(map[string]any); len(auth) == 0 {
		return nil, nil
	}
	info := schema.ConfigAndStacksInfo{ComponentSection: req.Section}
	identity, err := deferred.DefaultIdentity(req.AtmosConfig, &info)
	if err != nil {
		return nil, wrap(req, err)
	}
	if identity == "" {
		return nil, nil
	}
	env, err := Prepare(ctx, req.AtmosConfig, identity)
	if err != nil {
		return nil, wrap(req, err)
	}
	return changedOnly(env, os.Environ()), nil
}

// Run runs fn with the identity of the source component in the process environment, then restores the
// environment. Every read that touches the process environment runs one at a time. A source with no
// identity runs fn as it is, under the same lock, so it never sees another read's identity.
func Run(ctx context.Context, req *output.Request, fn func() error) error {
	defer perf.Track(req.AtmosConfig, "sourceauth.Run")()

	processEnv.Lock()
	defer processEnv.Unlock()

	env, err := environment(ctx, req)
	if err != nil {
		return err
	}
	if len(env) == 0 {
		return fn()
	}
	restore := apply(env)
	defer restore()
	return fn()
}

func prepareIdentityEnvironment(ctx context.Context, atmosConfig *schema.AtmosConfiguration, identity string) ([]string, error) {
	authConfig := auth.CopyGlobalAuthConfig(&atmosConfig.Auth)
	manager, err := auth.CreateAndAuthenticateManagerWithAtmosConfig(identity, authConfig, cfg.IdentityFlagSelectValue, atmosConfig)
	if err != nil {
		return nil, err
	}
	return manager.PrepareShellEnvironment(ctx, identity, os.Environ())
}

// changedOnly keeps the entries of prepared that differ from the current environment.
func changedOnly(prepared, current []string) []string {
	have := make(map[string]string, len(current))
	for _, item := range current {
		if key, value, ok := strings.Cut(item, "="); ok {
			have[key] = value
		}
	}
	var changed []string
	for _, item := range prepared {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if existing, exists := have[key]; !exists || existing != value {
			changed = append(changed, item)
		}
	}
	return changed
}

// apply sets the entries in the process environment and returns the function that restores them.
func apply(env []string) func() {
	type previous struct {
		value string
		set   bool
	}
	saved := make(map[string]previous, len(env))
	for _, item := range env {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if _, seen := saved[key]; !seen {
			old, set := os.LookupEnv(key)
			saved[key] = previous{value: old, set: set}
		}
		_ = os.Setenv(key, value)
	}
	return func() {
		for key, prev := range saved {
			if prev.set {
				_ = os.Setenv(key, prev.value)
			} else {
				_ = os.Unsetenv(key)
			}
		}
	}
}

func wrap(req *output.Request, err error) error {
	return fmt.Errorf("%w: source component %q in stack %q: %w",
		errUtils.ErrFailedToInitializeAuthManager, req.Ref.Component, req.Ref.Stack, err)
}
