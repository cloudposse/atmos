package shell

import (
	"context"
	"os"
	"strconv"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
)

// SessionOption configures an interactive shell session.
type SessionOption func(*sessionOptions)

type sessionOptions struct {
	ctx     context.Context
	globals map[string]string
}

// WithSessionContext makes the caller responsible for shutdown and credential cleanup.
// The supplied environment must already include global settings before authentication.
func WithSessionContext(ctx context.Context) SessionOption {
	defer perf.Track(nil, "shell.WithSessionContext")()

	return func(options *sessionOptions) { options.ctx = ctx }
}

// WithSessionGlobals supplies global settings for shells without a prepared credential scope.
func WithSessionGlobals(globals map[string]string) SessionOption {
	defer perf.Track(nil, "shell.WithSessionGlobals")()

	return func(options *sessionOptions) { options.globals = globals }
}

// RunSession launches a prepared shell and reports whether shutdown reached the child.
func RunSession(command string, args []string, identity string, prepared []string, opts ...SessionOption) (bool, error) {
	defer perf.Track(nil, "shell.RunSession")()

	var options sessionOptions
	for _, opt := range opts {
		opt(&options)
	}
	level := Level() + 1
	if err := SetLevel(level); err != nil {
		return false, err
	}
	defer DecrementLevel()

	if options.ctx != nil {
		// Reapplying global settings could restore credentials removed during authentication.
		env := authShellEnv(prepared, identity, level, nil)
		return runCommandContext(options.ctx, append([]string{command}, args...), env, shellEscalation())
	}
	return false, StartInteractive(command, args, authShellEnv(prepared, identity, level, options.globals))
}

// shellEscalation returns the signals that follow SIGTERM for an interactive shell,
// which ignores SIGTERM: SIGHUP on Unix and none on Windows.
func shellEscalation() []os.Signal {
	if len(shellTerminationSignals) < 2 {
		return nil
	}
	return shellTerminationSignals[1:]
}

// kubeconfigEnvVar is the path list Kubernetes clients read their kubeconfig files from.
const kubeconfigEnvVar = "KUBECONFIG"

// authShellEnv builds the environment of an `atmos auth shell` session from the prepared
// authentication environment, the shell-specific variables and the global `env` section of
// atmos.yaml.
//
// The prepared KUBECONFIG is kept. It is a path list that already holds the paths of a global
// `env.KUBECONFIG` next to the identity's kubeconfig files, so replacing it with the global value
// would remove the identity's clusters from the shell.
func authShellEnv(sanitizedEnv []string, identityName string, shellLevel int, globalEnv map[string]string) []string {
	shellEnv := append([]string{}, sanitizedEnv...)
	shellEnv = envpkg.UpdateEnvVar(shellEnv, "ATMOS_IDENTITY", identityName)
	shellEnv = envpkg.UpdateEnvVar(shellEnv, LevelEnvVar, strconv.Itoa(shellLevel))

	// Append global env from atmos.yaml.
	_, preparedKubeconfig := envpkg.SliceToMap(shellEnv)[kubeconfigEnvVar]
	for k, v := range globalEnv {
		if preparedKubeconfig && k == kubeconfigEnvVar {
			continue
		}
		shellEnv = envpkg.UpdateEnvVar(shellEnv, k, v)
	}
	return shellEnv
}
