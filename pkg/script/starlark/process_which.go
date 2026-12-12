package starlark

import (
	"go.starlark.net/starlark"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

// which resolves a program name the way exec.run would start it: against the PATH of the
// effective execution environment, including directories added by dependencies.tools, with
// names containing a separator resolved relative to the working directory. A name that does not
// resolve to an executable returns None rather than failing, so scripts can branch on it. A path
// argument replaces PATH for the search only, so a script can look up a program in the PATH it is
// about to hand to another tool; Windows still applies PATHEXT.
func (s *session) which(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var searchPath starlark.Value = starlark.None
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name, "path?", &searchPath); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, invalidArg("exec.which: name must not be empty")
	}
	if err := threadContext(thread).Err(); err != nil {
		return nil, err
	}
	env, err := processEnv(s.osEnvironment(thread, s.executionScope(thread).env), nil)
	if err != nil {
		return nil, err
	}
	env = s.tools.Environment(env)
	if searchPath != starlark.None {
		list, ok := starlark.AsString(searchPath)
		if !ok {
			return nil, invalidArg("exec.which: path must be a string or None, got %s", searchPath.Type())
		}
		env = script.EditProcessEnvironment(env, map[string]string{"PATH": list}, []string{"PATH"})
	}
	path, err := process.LookPath(s.executionScope(thread).dir, env, name)
	if err != nil {
		log.Debug("exec.which did not resolve the program", "name", name, "error", err)
		return starlark.None, nil
	}
	return starlark.String(path), nil
}
