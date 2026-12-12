package emulator

import (
	"fmt"
	"strings"

	"github.com/google/shlex"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/container"
	"github.com/cloudposse/atmos/pkg/perf"
)

// CommandOverride returns the argv from `container.command`, or nil when it is
// not set. The string is tokenized with shell-style quoting, as the container
// component does, and the arguments are passed to the image entrypoint directly
// (no shell). A malformed command, such as an unbalanced quote, is a config error.
func (s *Spec) CommandOverride() ([]string, error) {
	defer perf.Track(nil, "emulator.Spec.CommandOverride")()

	if s.Container == nil || strings.TrimSpace(s.Container.Command) == "" {
		return nil, nil
	}
	args, err := shlex.Split(s.Container.Command)
	if err != nil {
		return nil, fmt.Errorf("%w: container.command %q: %w", errUtils.ErrEmulatorConfigInvalid, s.Container.Command, err)
	}
	return args, nil
}

// PullPolicy returns the image pull policy from `container.pull`: `missing` (the
// default), `always`, or `never`. Any other value is a config error.
func (s *Spec) PullPolicy() (string, error) {
	defer perf.Track(nil, "emulator.Spec.PullPolicy")()

	if s.Container == nil {
		return container.PullMissing, nil
	}
	switch policy := strings.ToLower(strings.TrimSpace(s.Container.Pull)); policy {
	case "":
		return container.PullMissing, nil
	case container.PullMissing, container.PullAlways, container.PullNever:
		return policy, nil
	default:
		return "", fmt.Errorf("%w: container.pull %q (want %s, %s, or %s)", errUtils.ErrEmulatorConfigInvalid,
			s.Container.Pull, container.PullMissing, container.PullAlways, container.PullNever)
	}
}

// resolveCommand returns the run-args and command for the emulator container.
//
// The command is `container.command` when set, otherwise the driver's default.
// Under a rootless runtime a driver may replace the entrypoint and command (k3s
// does, to nest cgroups). That replacement and a user command cannot both apply,
// so the combination is rejected instead of dropping one of them.
func (m *Manager) resolveCommand(spec *Spec, rootless bool) (runArgs, command []string, err error) {
	defer perf.Track(nil, "emulator.Manager.resolveCommand")()

	defaultCommand, err := spec.DefaultCommand()
	if err != nil {
		return nil, nil, err
	}
	userCommand, err := spec.CommandOverride()
	if err != nil {
		return nil, nil, err
	}
	runArgs, command, err = m.resolveRootlessRun(spec, defaultCommand, rootless)
	if err != nil {
		return nil, nil, err
	}
	if userCommand == nil {
		return runArgs, command, nil
	}
	override, err := spec.RootlessOverride()
	if err != nil {
		return nil, nil, err
	}
	if rootless && override.Applies {
		return nil, nil, fmt.Errorf("%w: container.command cannot be used with driver %q under a rootless container runtime: "+
			"the driver replaces the entrypoint and command there; remove container.command or use a rootful runtime",
			errUtils.ErrEmulatorConfigInvalid, spec.Driver)
	}
	return runArgs, userCommand, nil
}
