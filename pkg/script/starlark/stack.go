package starlark

import (
	"encoding/json"
	"maps"
	"strings"

	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/script"
	climodule "github.com/cloudposse/atmos/pkg/script/starlark/stdlib/cli"
	"github.com/cloudposse/atmos/pkg/stack/scriptinventory"
)

const (
	stackNameField   = "name"
	stackCommandName = "stack"
)

var stackLifecycleVerbs = []string{"plan", "test", "deploy", "destroy"}

// newStack captures the manifest by value so later edits to a caller's dictionary
// cannot change an already declared stack.
func (s *session) newStack(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var config, vars *starlark.Dict
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, stackNameField, &name, "config?", &config, "vars?", &vars); err != nil {
		return nil, err
	}
	if !scriptinventory.ValidName(name) {
		return nil, invalidArg("stack.new requires a nonempty, single-segment stack name")
	}
	manifest, err := stackManifest(name, config, vars)
	if err != nil {
		return nil, err
	}
	encoded, err := starlark.Call(t, starjson.Module.Members["encode"], starlark.Tuple{manifest}, nil)
	if err != nil {
		return nil, err
	}
	text, _ := starlark.AsString(encoded)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stackDefinitions == nil {
		s.stackDefinitions = map[string]json.RawMessage{}
	}
	if _, exists := s.stackDefinitions[name]; exists {
		return nil, invalidArg("stack %q already declared", name)
	}
	s.stackDefinitions[name] = json.RawMessage(text)
	members := starlark.StringDict{stackNameField: starlark.String(name)}
	for _, verb := range stackLifecycleVerbs {
		members[verb] = starlark.NewBuiltin("stack."+verb, s.stackMethod(name, verb))
	}
	return module("stack "+name, members), nil
}

func stackManifest(name string, config, vars *starlark.Dict) (*starlark.Dict, error) {
	manifest := new(starlark.Dict)
	if err := manifest.SetKey(starlark.String(stackNameField), starlark.String(name)); err != nil {
		return nil, err
	}
	if vars != nil {
		if err := manifest.SetKey(starlark.String("vars"), vars); err != nil {
			return nil, err
		}
	}
	if config != nil {
		for _, key := range manifest.Keys() {
			if _, found, err := config.Get(key); err != nil {
				return nil, err
			} else if found {
				return nil, invalidArg("stack.new received %s twice", key)
			}
		}
		manifest = config.Union(manifest)
	}
	return manifest, nil
}

func (s *session) stackMethod(name, verb string) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var flags *starlark.Dict
		if err := starlark.UnpackArgs(b.Name(), args, kwargs, "flags?", &flags); err != nil {
			return nil, err
		}
		bound, err := boundStackFlags(verb, name, flags)
		if err != nil {
			return nil, err
		}
		dispatch, err := s.globals["atmos"].(starlark.HasAttrs).Attr(stackCommandName)
		if err != nil {
			return nil, err
		}
		if dispatch == nil {
			return nil, invalidArg("stack command is unavailable")
		}
		return starlark.Call(t, dispatch, starlark.Tuple{starlark.String(verb)}, []starlark.Tuple{{starlark.String("flags"), bound}})
	}
}

func boundStackFlags(verb, name string, flags *starlark.Dict) (*starlark.Dict, error) {
	bound := new(starlark.Dict)
	if flags != nil {
		for _, item := range flags.Items() {
			key, _ := starlark.AsString(item[0])
			switch strings.TrimLeft(key, "-") {
			case stackCommandName, "s":
				return nil, invalidArg("%s selects stack %q; omit the stack flag", verb, name)
			}
			if err := bound.SetKey(item[0], item[1]); err != nil {
				return nil, err
			}
		}
	}
	if err := bound.SetKey(starlark.String(stackCommandName), starlark.String(name)); err != nil {
		return nil, err
	}
	return bound, nil
}

// Resolve the same registered command for raw and structured calls, including
// global flags before either command word.
func (s *session) stackEnvironment(t *starlark.Thread, argv, env []string) ([]string, func(), error) {
	s.mu.Lock()
	defs := maps.Clone(s.stackDefinitions)
	s.mu.Unlock()
	if len(defs) == 0 {
		return env, nil, nil
	}
	path := s.engine.commands.CommandPath(argv)
	switch strings.Join(path, " ") {
	case "stack plan", "stack test", "stack deploy", "stack destroy", "stack get",
		"describe component", "describe stacks", "list instances":
	case "describe affected", "list affected":
		return nil, nil, invalidArg("affected comparisons require revision-backed stacks; computed stacks exist only in this script")
	case "", "stack", "describe", "list":
		// Preserve direct custom commands and ordinary group help. An unresolved
		// flag prefix could otherwise dispatch a lifecycle command against disk.
		if plainCommandOrHelp(argv, path) {
			return env, nil, nil
		}
		return nil, nil, invalidArg("could not resolve the command against the computed stack inventory; specify a registered subcommand and its flags")
	default:
		return env, nil, nil
	}
	if !climodule.InRun(t) {
		return nil, nil, invalidArg("computed stack commands require a cli.command run callback")
	}
	ref, cleanup, err := scriptinventory.Write(defs)
	if err != nil {
		return nil, nil, err
	}
	return script.ProcessEnvironment(env, map[string]string{scriptinventory.Env: ref}), cleanup, nil
}

func plainCommandOrHelp(argv, path []string) bool {
	if len(argv) == 0 {
		return false
	}
	switch argv[0] {
	case "--help", "-h":
		return len(argv) == 1
	case "stack", "describe", "list":
		return len(argv) == 1 || (len(argv) == 2 && (argv[1] == "--help" || argv[1] == "-h"))
	default:
		return len(path) == 0 && !strings.HasPrefix(argv[0], "-")
	}
}
