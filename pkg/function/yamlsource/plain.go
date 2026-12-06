package yamlsource

import (
	"fmt"
	"reflect"
	"sort"

	"gopkg.in/yaml.v3"
)

// Plain returns value with every transported source replaced by its readable
// "!tag argument" expression, the form Atmos returned before explicit YAML tags.
// It walks maps (keys and values), slices, arrays, pointers, interfaces, and the
// exported fields of structs, so typed sections such as provenance records are
// converted as well.
//
// Public Go APIs call Plain before returning results: the transport encodes a
// per-process random id and the absolute path of the manifest, so it must never
// reach callers outside the configuration pipeline. Containers are copied only
// when something inside them changes; the input is never modified.
//
// Each pointer, map, and slice is converted once, so a value shared by several
// paths is converted once and stays shared in the result, and a cycle in the input
// becomes the same cycle in the copy. Trees of any depth are converted.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func Plain(value any) any {
	if value == nil {
		return nil
	}
	root := reflect.ValueOf(value)
	converted, changed := newConverter(root).value(root)
	if !changed {
		return value
	}
	return converted.Interface()
}

// PlainMap is Plain for the map[string]any results most public APIs return.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func PlainMap(value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	// The map conversion returns either the input or a new map of the same type.
	root := reflect.ValueOf(value)
	converted, _ := newConverter(root).mapValue(root)
	return converted.Interface().(map[string]any)
}

// identity names one pointer, map, or slice of the input. The length tells apart
// slices that share a backing array.
type identity struct {
	address uintptr
	typ     reflect.Type
	length  int
}

// conversion records the result for an identity. While done is false the value is
// still being built; a reference reached again in that state is a cycle.
type conversion struct {
	value   reflect.Value
	changed bool
	done    bool
}

type converter struct {
	seen map[identity]*conversion
	// holds lists the pointers, maps, and slices from which a transported source is
	// reachable. Anything else is returned as is, so a cyclic or shared value without
	// sources is never copied.
	holds map[identity]bool
}

// newConverter indexes every pointer, map, and slice reachable from root.
func newConverter(root reflect.Value) *converter {
	index := &sourceIndex{nodes: map[identity]*indexNode{}}
	index.explore(root, &index.root)
	return &converter{seen: map[identity]*conversion{}, holds: index.reaching()}
}

// indexNode records whether a pointer, map, or slice holds a source in its own inline
// content (strings, structs, arrays, interfaces), and which identities it refers to.
type indexNode struct {
	direct bool
	next   []identity
}

// sourceIndex is the reference graph of the converted value.
type sourceIndex struct {
	nodes map[identity]*indexNode
	root  indexNode
}

// explore walks rv's inline content, attributing sources and references to owner. Each
// pointer, map, and slice is explored once, with its own node as the owner.
func (x *sourceIndex) explore(rv reflect.Value, owner *indexNode) {
	if !rv.IsValid() {
		return
	}
	switch rv.Kind() {
	case reflect.String:
		owner.direct = owner.direct || Contains(rv.String())
	case reflect.Interface:
		if !rv.IsNil() {
			x.explore(rv.Elem(), owner)
		}
	case reflect.Struct, reflect.Array:
		x.exploreInline(rv, owner)
	default:
		x.exploreIdentity(rv, owner)
	}
}

// exploreInline explores the exported fields of a struct or the elements of an array.
func (x *sourceIndex) exploreInline(rv reflect.Value, owner *indexNode) {
	if rv.Kind() == reflect.Array {
		for i := range rv.Len() {
			x.explore(rv.Index(i), owner)
		}
		return
	}
	for i := range rv.NumField() {
		if rv.Type().Field(i).IsExported() {
			x.explore(rv.Field(i), owner)
		}
	}
}

// exploreIdentity records a reference from owner to a pointer, map, or slice and explores it once.
func (x *sourceIndex) exploreIdentity(rv reflect.Value, owner *indexNode) {
	id, ok := identityOf(rv)
	if !ok {
		return
	}
	owner.next = append(owner.next, id)
	if _, seen := x.nodes[id]; seen {
		return
	}
	node := &indexNode{}
	x.nodes[id] = node
	switch rv.Kind() {
	case reflect.Pointer:
		x.explore(rv.Elem(), node)
	case reflect.Map:
		for iter := rv.MapRange(); iter.Next(); {
			x.explore(iter.Key(), node)
			x.explore(iter.Value(), node)
		}
	default:
		for i := range rv.Len() {
			x.explore(rv.Index(i), node)
		}
	}
}

// reaching returns the identities from which a node holding a source can be reached.
func (x *sourceIndex) reaching() map[identity]bool {
	referrers := make(map[identity][]identity, len(x.nodes))
	var queue []identity
	for id, node := range x.nodes {
		for _, next := range node.next {
			referrers[next] = append(referrers[next], id)
		}
		if node.direct {
			queue = append(queue, id)
		}
	}
	holds := make(map[identity]bool, len(queue))
	for _, id := range queue {
		holds[id] = true
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, referrer := range referrers[id] {
			if !holds[referrer] {
				holds[referrer] = true
				queue = append(queue, referrer)
			}
		}
	}
	return holds
}

// identityOf returns the identity of a non-nil pointer, map, or slice that can hold strings.
func identityOf(rv reflect.Value) (identity, bool) {
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map:
		if rv.IsNil() {
			return identity{}, false
		}
		return identity{address: rv.Pointer(), typ: rv.Type()}, true
	case reflect.Slice:
		if rv.IsNil() || rv.Len() == 0 || rv.Type().Elem().Kind() == reflect.Uint8 {
			return identity{}, false
		}
		return identity{address: rv.Pointer(), typ: rv.Type(), length: rv.Len()}, true
	default:
		return identity{}, false
	}
}

// holdsSource reports whether a source is reachable from a pointer, map, or slice.
func (c *converter) holdsSource(rv reflect.Value) bool {
	id, ok := identityOf(rv)
	return ok && c.holds[id]
}

// value converts rv and reports whether the result differs from rv.
func (c *converter) value(rv reflect.Value) (reflect.Value, bool) {
	if !rv.IsValid() {
		return rv, false
	}
	switch rv.Kind() {
	case reflect.String:
		return plainString(rv)
	case reflect.Interface:
		return c.interfaceValue(rv)
	case reflect.Pointer:
		return c.pointer(rv)
	case reflect.Struct:
		return c.structValue(rv)
	default:
		return c.container(rv)
	}
}

// container converts maps, slices, and arrays; other kinds hold no strings and are returned as is.
func (c *converter) container(rv reflect.Value) (reflect.Value, bool) {
	switch rv.Kind() {
	case reflect.Map:
		return c.mapValue(rv)
	case reflect.Slice:
		return c.slice(rv)
	case reflect.Array:
		return c.sequence(rv, reflect.New(rv.Type()).Elem())
	default:
		return rv, false
	}
}

func plainString(rv reflect.Value) (reflect.Value, bool) {
	text := rv.String()
	readable := Expression(text)
	if readable == text {
		return rv, false
	}
	out := reflect.New(rv.Type()).Elem()
	out.SetString(readable)
	return out, true
}

func (c *converter) interfaceValue(rv reflect.Value) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	inner, changed := c.value(rv.Elem())
	if !changed {
		return rv, false
	}
	out := reflect.New(rv.Type()).Elem()
	out.Set(inner)
	return out, true
}

// visit returns the recorded result for id. A reference reached while its value is
// still being built is a cycle: it resolves to the copy, which therefore counts as changed.
func (c *converter) visit(id identity) (reflect.Value, bool, bool) {
	recorded, ok := c.seen[id]
	if !ok {
		return reflect.Value{}, false, false
	}
	if !recorded.done {
		return recorded.value, true, true
	}
	return recorded.value, recorded.changed, true
}

// finish records the result for id: the original value when nothing changed, otherwise the copy.
func (c *converter) finish(id identity, original, copied reflect.Value, changed bool) (reflect.Value, bool) {
	recorded := c.seen[id]
	recorded.done, recorded.changed = true, changed
	if !changed {
		recorded.value = original
		return original, false
	}
	return copied, true
}

func (c *converter) pointer(rv reflect.Value) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	if !c.holdsSource(rv) {
		return rv, false
	}
	id := identity{address: rv.Pointer(), typ: rv.Type()}
	if value, changed, ok := c.visit(id); ok {
		return value, changed
	}
	// Allocate the pointee and convert the pointer to rv's own type, so a defined
	// pointer type (type P *T) is preserved.
	pointee := reflect.New(rv.Type().Elem())
	copied := pointee.Convert(rv.Type())
	c.seen[id] = &conversion{value: copied}
	inner, changed := c.value(rv.Elem())
	if changed {
		pointee.Elem().Set(inner)
	}
	return c.finish(id, rv, copied, changed)
}

// mapEntry is one converted map entry; keyChanged marks keys that held a transported source.
type mapEntry struct {
	key, value reflect.Value
	keyChanged bool
	order      string
}

// mapValue converts keys and values. A converted key never replaces another entry: an
// authored key that already reads "!tag argument" keeps its value, and among converted keys
// that collide the one whose original spelling sorts first wins, so the result is deterministic.
func (c *converter) mapValue(rv reflect.Value) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	if !c.holdsSource(rv) {
		return rv, false
	}
	id := identity{address: rv.Pointer(), typ: rv.Type()}
	if value, changed, ok := c.visit(id); ok {
		return value, changed
	}
	copied := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	c.seen[id] = &conversion{value: copied}

	entries := make([]mapEntry, 0, rv.Len())
	changed := false
	for iter := rv.MapRange(); iter.Next(); {
		key, keyChanged := c.value(iter.Key())
		value, valueChanged := c.value(iter.Value())
		changed = changed || keyChanged || valueChanged
		entries = append(entries, mapEntry{key: key, value: value, keyChanged: keyChanged, order: fmt.Sprint(iter.Key().Interface())})
	}
	if changed {
		writeEntries(copied, entries)
	}
	return c.finish(id, rv, copied, changed)
}

// writeEntries stores entries in out. Entries with unchanged keys are written first, then
// converted keys in the order of their original spelling, skipping any key already present.
func writeEntries(out reflect.Value, entries []mapEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].keyChanged != entries[j].keyChanged {
			return !entries[i].keyChanged
		}
		return entries[i].order < entries[j].order
	})
	for _, entry := range entries {
		if entry.keyChanged && out.MapIndex(entry.key).IsValid() {
			continue
		}
		out.SetMapIndex(entry.key, entry.value)
	}
}

func (c *converter) slice(rv reflect.Value) (reflect.Value, bool) {
	if rv.IsNil() || rv.Len() == 0 || rv.Type().Elem().Kind() == reflect.Uint8 {
		return rv, false
	}
	if !c.holdsSource(rv) {
		return rv, false
	}
	id := identity{address: rv.Pointer(), typ: rv.Type(), length: rv.Len()}
	if value, changed, ok := c.visit(id); ok {
		return value, changed
	}
	copied := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	c.seen[id] = &conversion{value: copied}
	_, changed := c.sequence(rv, copied)
	return c.finish(id, rv, copied, changed)
}

// sequence converts the elements of a slice or array into out, which has the same type and length.
func (c *converter) sequence(rv, out reflect.Value) (reflect.Value, bool) {
	changed := false
	for i := range rv.Len() {
		item, itemChanged := c.value(rv.Index(i))
		changed = changed || itemChanged
		out.Index(i).Set(item)
	}
	if !changed {
		return rv, false
	}
	return out, true
}

// structValue copies a struct and converts its exported fields. Unexported fields
// keep their values: they cannot be set through reflection and are not part of a
// public result.
func (c *converter) structValue(rv reflect.Value) (reflect.Value, bool) {
	out := reflect.New(rv.Type()).Elem()
	out.Set(rv)
	changed := false
	for i := range rv.NumField() {
		if !rv.Type().Field(i).IsExported() {
			continue
		}
		field, fieldChanged := c.value(rv.Field(i))
		if fieldChanged {
			out.Field(i).Set(field)
			changed = true
		}
	}
	if !changed {
		return rv, false
	}
	return out, true
}

// PlainTags is the YAML-node counterpart of Plain. It replaces each node that
// RestoreTags tagged with an explicit YAML function by a plain string scalar
// holding "!tag argument", and rewrites transported sources embedded in other
// scalars (for example a template that interpolated a function value into text),
// so the document decodes without custom tag support (for example with Terraform's
// yamldecode). Core tags such as !!str are kept. It reports whether anything changed.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func PlainTags(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	if isFunctionTag(node.Tag) {
		plainTaggedNode(node)
		return true
	}
	if node.Kind == yaml.ScalarNode {
		readable := Expression(node.Value)
		if readable == node.Value {
			return false
		}
		node.Value, node.Tag, node.Style = readable, "!!str", 0
		return true
	}
	changed := false
	for _, child := range node.Content {
		changed = PlainTags(child) || changed
	}
	return changed
}

// isFunctionTag reports whether tag is a local tag such as !env, not a core tag such as !!str.
func isFunctionTag(tag string) bool {
	return len(tag) > 1 && tag[0] == '!' && tag[1] != '!'
}

// plainTaggedNode turns a tagged scalar or flow sequence into the string "!tag argument".
func plainTaggedNode(node *yaml.Node) {
	argument := node.Value
	if node.Kind != yaml.ScalarNode {
		untagged := *node
		untagged.Tag = ""
		untagged.Style = yaml.FlowStyle
		if encoded, err := yaml.Marshal(&untagged); err == nil {
			argument = trimTrailingNewline(string(encoded))
		}
	}
	node.Value = (Source{Tag: node.Tag, Argument: argument}).Expression()
	node.Kind, node.Tag, node.Style, node.Content = yaml.ScalarNode, "!!str", 0, nil
}

func trimTrailingNewline(text string) string {
	for len(text) > 0 && (text[len(text)-1] == '\n' || text[len(text)-1] == '\r') {
		text = text[:len(text)-1]
	}
	return text
}
