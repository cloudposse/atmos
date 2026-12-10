package ansible

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Names of the component keys that declare the output source (FR-007a).
const (
	outputSectionName = "output"
	outputCommandKey  = "command"
	outputSectionHint = "declare `output.command` on the Ansible component"
)

// commandRunner runs the declared command and returns its standard output. It is a function type so
// tests need no shell.
type commandRunner func(ctx context.Context, command, dir string, env []string) (string, error)

// outputReader reads the outputs of an Ansible component (FR-007a). Atmos declares no keys for
// Ansible: each top-level key of the JSON object that the user's command prints is an output.
type outputReader struct {
	run commandRunner
}

// NewOutputReader returns the Ansible output reader that runs the declared command with the given runner.
func NewOutputReader(run commandRunner) output.Reader {
	return &outputReader{run: run}
}

func init() {
	output.Register(cfg.AnsibleComponentType, NewOutputReader(runInAtmosShell))
}

// runInAtmosShell runs the command with the Atmos shell, so it works on every supported platform.
// The shell call does not take a context, so a run that outlives the context is abandoned, and the
// caller returns at the limit (FR-007b).
func runInAtmosShell(ctx context.Context, command, dir string, env []string) (string, error) {
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := u.ExecuteShellAndReturnOutput(command, "ansible-output", dir, env, false)
		done <- result{out: out, err: err}
	}()
	select {
	case r := <-done:
		return r.out, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Contract declares no keys: the keys belong to the user's command.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{Type: cfg.AnsibleComponentType}
}

// Read runs the declared command and publishes each top-level key of the JSON object it prints.
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "ansible.outputReader.Read")()

	command := declaredCommand(req.Section)
	if command == "" {
		return output.Set{}, fmt.Errorf("%w: component %q in stack %q publishes no outputs; %s",
			errUtils.ErrOutputNotFound, req.Ref.Component, req.Ref.Stack, outputSectionHint)
	}

	dir, err := workingDirectory(req)
	if err != nil {
		return output.Set{}, err
	}

	// The command runs with the environment of the source identity (FR-007d). The component `env`
	// section comes after it, so a value that the user sets wins over the identity.
	identityEnv, err := sourceauth.Environment(ctx, req)
	if err != nil {
		return output.Set{}, err
	}
	maskIdentitySecrets(identityEnv)

	stdout, err := r.run(ctx, command, dir, append(identityEnv, environment(req.Section)...))
	if err != nil {
		return output.Set{}, fmt.Errorf("run the output command of component %q in stack %q: %w", req.Ref.Component, req.Ref.Stack, err)
	}

	var object map[string]any
	if err := json.Unmarshal([]byte(stdout), &object); err != nil || object == nil {
		return output.Set{}, fmt.Errorf("%w: the output command of component %q in stack %q must print one JSON object on standard output",
			errUtils.ErrInvalidComponent, req.Ref.Component, req.Ref.Stack)
	}

	values := make(map[string]output.Value, len(object))
	for key, value := range object {
		values[key] = output.Value{Value: value, Kind: output.KeyOther}
	}
	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.AnsibleComponentType,
		Values:    values,
		ReadAt:    time.Now(),
	}, nil
}

// secretNameParts mark an identity variable whose value is a secret. The other values, such as a
// region, are not masked, so they stay readable in the output.
var secretNameParts = []string{"SECRET", "TOKEN", "KEY", "PASSWORD", "CREDENTIAL", "SESSION"}

// maskIdentitySecrets registers the secret values of the identity environment with the masker, so the
// output of the command cannot print them in clear text.
func maskIdentitySecrets(env []string) {
	for _, item := range env {
		name, value, ok := strings.Cut(item, "=")
		if !ok || value == "" {
			continue
		}
		upper := strings.ToUpper(name)
		for _, part := range secretNameParts {
			if strings.Contains(upper, part) {
				iolib.RegisterSecret(value)
				break
			}
		}
	}
}

// declaredCommand returns `output.command` of the component, or an empty string.
func declaredCommand(section map[string]any) string {
	declared, _ := section[outputSectionName].(map[string]any)
	command, _ := declared[outputCommandKey].(string)
	return command
}

// workingDirectory is the component directory, as for the other commands of the component.
func workingDirectory(req *output.Request) (string, error) {
	final, _ := req.Section[cfg.ComponentSectionName].(string)
	if final == "" {
		final = req.Ref.Component
	}
	dir, err := u.GetComponentPath(req.AtmosConfig, cfg.AnsibleComponentType, "", final)
	if err != nil {
		return "", fmt.Errorf("%w: component path: %w", errUtils.ErrPathResolution, err)
	}
	return filepath.Clean(dir), nil
}

// environment turns the `env` section of the component into KEY=value pairs, in a stable order.
func environment(section map[string]any) []string {
	envSection, _ := section[cfg.EnvSectionName].(map[string]any)
	keys := make([]string, 0, len(envSection))
	for key := range envSection {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, fmt.Sprintf("%s=%v", key, envSection[key]))
	}
	return env
}
