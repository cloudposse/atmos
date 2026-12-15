package manifest

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/script/dialect"
)

const (
	declarationSteps = 100_000
	maxModules       = 128
	maxDepth         = 64
	maxNodes         = 100_000
)

// StarExtension distinguishes entry points from ordinary Starlark libraries.
const StarExtension = ".atmos.star"

// IsNative identifies declarations that need decoding before YAML processing.
func IsNative(path string) bool {
	defer perf.Track(nil, "manifest.IsNative")()
	return IsHCL(path) || strings.HasSuffix(path, StarExtension)
}

// DecodeNative uses the caller's source reader for the complete module graph.
func DecodeNative(ctx context.Context, path, source string, read func(string) (string, error)) ([]Document, error) {
	defer perf.Track(nil, "manifest.DecodeNative")()
	if IsHCL(path) {
		return DecodeHCL(path, source)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	host := &declarations{entry: filepath.Clean(path), read: read, modules: map[string]starlark.StringDict{}}
	thread := &starlark.Thread{Name: path, Load: host.load}
	thread.SetMaxExecutionSteps(declarationSteps)
	stop := context.AfterFunc(ctx, func() { thread.Cancel(ctx.Err().Error()) })
	defer stop()
	_, err := host.exec(thread, host.entry, source)
	if err != nil {
		var eval *starlark.EvalError
		if errors.As(err, &eval) {
			return nil, fmt.Errorf("%w: %s: %s", errUtils.ErrInvalidStackManifest, path, eval.Backtrace())
		}
		return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, path, err)
	}
	if len(host.docs) == 0 {
		return nil, fmt.Errorf("%w: %s: expected stack.new(name) in entry file", errUtils.ErrInvalidStackManifest, path)
	}
	return host.docs, nil
}

type declarations struct {
	entry        string
	read         func(string) (string, error)
	modules      map[string]starlark.StringDict
	docs         []Document
	nodes        int
	initializing int
}

func (d *declarations) exec(t *starlark.Thread, path, source string) (starlark.StringDict, error) {
	globals := starlark.StringDict{
		"module":    namespace("module", "load", d.loadModule),
		"stack":     namespace("stack", "new", d.stack),
		"component": namespace("component", "new", d.newComponent),
		"print":     starlark.None,
	}
	opts := &syntax.FileOptions{TopLevelControl: true}
	program, err := dialect.Compile(opts, path, source, globals)
	if err != nil {
		return nil, err
	}
	values, err := program.Init(t, globals)
	values.Freeze()
	return values, err
}

type builtinFunc = func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error)

func namespace(name, method string, fn builtinFunc) *starlarkstruct.Module {
	return &starlarkstruct.Module{Name: name, Members: starlark.StringDict{method: starlark.NewBuiltin(name+"."+method, fn)}}
}

func (d *declarations) loadModule(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var path string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "path", &path); err != nil {
		return nil, err
	}
	values, err := d.load(t, path)
	if err != nil {
		return nil, err
	}
	public := starlark.StringDict{}
	for k, v := range values {
		if !strings.HasPrefix(k, "_") {
			public[k] = v
		}
	}
	return &starlarkstruct.Module{Name: path, Members: public}, nil
}

func (d *declarations) load(t *starlark.Thread, name string) (starlark.StringDict, error) {
	if filepath.IsAbs(name) || !strings.HasSuffix(name, ".star") || strings.HasSuffix(name, StarExtension) {
		return nil, fmt.Errorf("%w: expected relative .star library, got %q", errUtils.ErrInvalidStackManifest, name)
	}
	path := filepath.Join(filepath.Dir(caller(t)), name)
	if values, ok := d.modules[path]; ok {
		if values == nil {
			return nil, fmt.Errorf("%w: cyclic load of %s", errUtils.ErrInvalidStackManifest, path)
		}
		return values, nil
	}
	if len(d.modules) >= maxModules {
		return nil, fmt.Errorf("%w: too many Starlark modules at %s", errUtils.ErrInvalidStackManifest, path)
	}
	d.modules[path] = nil
	if d.read == nil {
		return nil, fmt.Errorf("%w: no source reader for %s", errUtils.ErrInvalidStackManifest, path)
	}
	source, err := d.read(path)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	// Only module initialization is restricted. Once it returns, calling
	// an exported factory contributes declarations to the current entry.
	d.initializing++
	defer func() { d.initializing-- }()
	values, err := d.exec(t, path, source)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	d.modules[path] = values
	return values, nil
}

func caller(t *starlark.Thread) string {
	for i := 0; i < t.CallStackDepth(); i++ {
		if p := t.CallFrame(i).Pos; p.Line > 0 {
			return p.Filename()
		}
	}
	return ""
}
