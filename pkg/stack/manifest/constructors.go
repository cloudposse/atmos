package manifest

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

type stackHandle struct {
	*starlarkstruct.Module
	doc Document
}

func (d *declarations) stack(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var vars *starlark.Dict
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, nameKey, &name, "vars?", &vars); err != nil {
		return nil, err
	}
	if !identifier.MatchString(name) {
		return nil, fmt.Errorf("%w: invalid stack name %q", errUtils.ErrInvalidStackManifest, name)
	}
	for _, doc := range d.docs {
		if doc.Name == name {
			return nil, fmt.Errorf("%w: stack %q already declared", errUtils.ErrInvalidStackManifest, name)
		}
	}
	if d.initializing != 0 {
		return nil, fmt.Errorf("%w: module initialization cannot declare stacks; call a factory from %s", errUtils.ErrInvalidStackManifest, d.entry)
	}
	doc := Document{Name: name, Config: map[string]any{nameKey: name}, Positions: u.PositionMap{}}
	c := capture{nodes: &d.nodes, thread: t, doc: doc}
	c.record(nameKey)
	if vars != nil {
		value, err := c.copy("vars", vars, 0)
		if err != nil {
			return nil, err
		}
		doc.Config["vars"] = value
	}
	d.docs = append(d.docs, doc)
	h := &stackHandle{doc: doc}
	h.Module = namespace("stack", "export", h.export)
	h.Members[nameKey] = starlark.String(name)
	return h, nil
}

func (s *stackHandle) export(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var format string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "format", &format); err != nil {
		return nil, err
	}
	data, err := Export(s.doc, format)
	return starlark.String(data), err
}

// Export serializes a complete declaration without evaluating tagged operations.
func Export(doc Document, format string) ([]byte, error) {
	defer perf.Track(nil, "manifest.Export")()
	text, err := u.ConvertToYAML(doc.Config)
	src := []byte(text)
	if err != nil {
		return nil, err
	}
	switch format {
	case "yaml":
		return src, nil
	case "hcl":
		return Convert(doc.Name+".yaml", src, format)
	default:
		return nil, fmt.Errorf("%w: expected format yaml or hcl, got %q", errUtils.ErrInvalidStackManifest, format)
	}
}

func section(parent map[string]any, key string) map[string]any {
	child, ok := parent[key].(map[string]any)
	if !ok {
		child = map[string]any{}
		parent[key] = child
	}
	return child
}

func (d *declarations) newComponent(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name, impl string
	kind := "terraform"
	var owner *stackHandle
	var vars, settings, provision *starlark.Dict
	var source starlark.Value
	var native fieldArgs
	params := native.parameters(
		nameKey, &name, "stack", &owner, "kind?", &kind, "component?", &impl,
		"vars?", &vars, "settings?", &settings, "source?", &source, "provision?", &provision,
	)
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, params...); err != nil {
		return nil, err
	}
	if !identifier.MatchString(name) || (kind != cloudFormationKind && !identifier.MatchString(kind)) {
		return nil, fmt.Errorf("%w: invalid component %q of kind %q", errUtils.ErrInvalidStackManifest, name, kind)
	}
	group := section(section(owner.doc.Config, "components"), kind)
	path := "components." + kind + "." + name
	if _, ok := group[name]; ok {
		return nil, fmt.Errorf("%w: %s.%s already declared", errUtils.ErrInvalidStackManifest, owner.doc.Name, path)
	}
	component := section(group, name)
	c := capture{nodes: &d.nodes, thread: t, doc: owner.doc, component: component, name: name, kind: kind}
	c.record(path)
	if impl != "" {
		section(component, "metadata")["component"] = impl
		c.record(path + ".metadata.component")
	}
	if err := c.captureSections(path, vars, settings, provision); err != nil {
		return nil, err
	}
	if err := native.capture(&c, path); err != nil {
		return nil, err
	}
	if err := c.captureSource(path+".source", source); err != nil {
		return nil, err
	}
	return componentHandle(owner, kind, name), nil
}

func (c *capture) captureSections(path string, vars, settings, provision *starlark.Dict) error {
	for _, field := range []struct {
		key  string
		dict *starlark.Dict
	}{{"vars", vars}, {"settings", settings}, {"provision", provision}} {
		if field.dict == nil {
			continue
		}
		value, err := c.copy(path+"."+field.key, field.dict, 0)
		if err != nil {
			return err
		}
		c.component[field.key] = value
	}
	return nil
}

// Keep source in its authored form. The provisioner resolves paths and versions
// when an operation needs files, never while evaluating the catalog.
func (c *capture) captureSource(path string, source starlark.Value) error {
	if source == nil {
		return nil
	}
	value, err := c.copy(path, source, 0)
	if err != nil {
		return err
	}
	uri, _ := value.(string)
	if spec, ok := value.(map[string]any); ok {
		uri, _ = spec["uri"].(string)
		if version, supplied := spec["version"]; supplied {
			if pin, ok := version.(string); !ok || strings.TrimSpace(pin) == "" {
				return fmt.Errorf("%w: %s.%s.version must be a nonempty string", errUtils.ErrInvalidStackManifest, c.doc.Name, path)
			}
		}
	}
	if strings.TrimSpace(uri) == "" {
		return fmt.Errorf("%w: %s.%s requires a URI string or a dictionary with a nonempty uri", errUtils.ErrInvalidStackManifest, c.doc.Name, path)
	}
	c.component["source"] = value
	return nil
}

func componentHandle(owner *stackHandle, kind, name string) *starlarkstruct.Module {
	handle := namespace("component", "output", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var key string
		if err := starlark.UnpackArgs(b.Name(), args, kwargs, nameKey, &key); err != nil {
			return nil, err
		}
		if !identifier.MatchString(key) {
			return nil, fmt.Errorf("%w: invalid output %q", errUtils.ErrInvalidStackManifest, key)
		}
		return &output{Module: &starlarkstruct.Module{Name: "output"}, owner: owner, kind: kind, name: name, key: key}, nil
	})
	handle.Members[nameKey] = starlark.String(name)
	return handle
}

type output struct {
	*starlarkstruct.Module
	owner           *stackHandle
	kind, name, key string
}

type capture struct {
	thread    *starlark.Thread
	doc       Document
	component map[string]any
	name      string
	kind      string
	nodes     *int
}

func (c *capture) record(path string) {
	frames := c.thread.CallStack()
	if len(frames) < 2 {
		return
	}
	// The entry's call site owns the value. Preserve the factory location as
	// an additional computed source so the caller can trace inherited defaults.
	outer := frames[0].Pos
	pos := u.Position{Line: int(outer.Line), Column: int(outer.Col)}
	inner := frames.At(1).Pos
	if inner != outer {
		if rel, err := filepath.Rel(filepath.Dir(outer.Filename()), inner.Filename()); err == nil {
			pos.Declaration = &u.DeclarationPosition{File: rel, Line: int(inner.Line), Column: int(inner.Col)}
		}
	}
	c.doc.Positions[path] = pos
}

func (c *capture) reference(path string, ref *output) (any, error) {
	if ref.kind != "terraform" || ref.owner.doc.Name != c.doc.Name || c.component == nil || (ref.kind == c.kind && ref.name == c.name) {
		return nil, fmt.Errorf("%w: %s.%s: expected another Terraform producer in this stack, got %s/%s/%s", errUtils.ErrInvalidStackManifest, c.doc.Name, path, ref.kind, ref.owner.doc.Name, ref.name)
	}
	deps := section(c.component, "dependencies")
	edges, _ := deps["components"].([]any)
	for _, edge := range edges {
		if edge.(map[string]any)[nameKey] == ref.name {
			return ref.node(), nil
		}
	}
	edge := map[string]any{nameKey: ref.name}
	if c.kind != ref.kind {
		edge["kind"] = ref.kind
	}
	deps["components"] = append(edges, edge)
	return ref.node(), nil
}

func (r *output) node() *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!terraform.state", Value: strings.Join([]string{r.name, r.owner.doc.Name, "." + r.key}, " ")}
}

func (c *capture) copy(path string, v starlark.Value, depth int) (any, error) {
	(*c.nodes)++
	if depth > maxDepth || *c.nodes > maxNodes {
		return nil, fmt.Errorf("%w: %s.%s: cyclic or oversized declaration", errUtils.ErrInvalidStackManifest, c.doc.Name, path)
	}
	c.record(path)
	switch value := v.(type) {
	case *output:
		return c.reference(path, value)
	case *starlark.Dict:
		return c.copyDict(path, value, depth)
	case starlark.Tuple, *starlark.List:
		seq := v.(starlark.Indexable)
		result := []any{}
		for i := 0; i < seq.Len(); i++ {
			item, err := c.copy(u.AppendJSONPathIndex(path, i), seq.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			result = append(result, item)
		}
		return result, nil
	}
	return c.scalar(path, v)
}

func (c *capture) scalar(path string, v starlark.Value) (any, error) {
	switch value := v.(type) {
	case starlark.NoneType:
		return nil, nil
	case starlark.String:
		return string(value), nil
	case starlark.Bool:
		return bool(value), nil
	case starlark.Int:
		if n, ok := value.Int64(); ok {
			return n, nil
		}
	case starlark.Float:
		if n := float64(value); !math.IsInf(n, 0) && !math.IsNaN(n) {
			return n, nil
		}
	}
	return nil, fmt.Errorf("%w: %s.%s: unsupported %s", errUtils.ErrInvalidStackManifest, c.doc.Name, path, v.Type())
}

func (c *capture) copyDict(path string, value *starlark.Dict, depth int) (any, error) {
	result := map[string]any{}
	for _, pair := range value.Items() {
		key, ok := starlark.AsString(pair[0])
		if !ok {
			return nil, fmt.Errorf("%w: %s.%s requires string keys", errUtils.ErrInvalidStackManifest, c.doc.Name, path)
		}
		item, err := c.copy(path+"."+key, pair[1], depth+1)
		if err != nil {
			return nil, err
		}
		result[key] = item
	}
	return result, nil
}
