package yamlsource

import (
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Public returns value without the internal source transport, for results that leave
// Atmos through a public Go API. An explicit YAML function that was not evaluated, held
// where any value can be stored (a map value or slice element of type any), becomes an
// Unevaluated value, which marshals back to the tagged YAML node. Callers can therefore
// tell an unevaluated function apart from an authored string such as '!env X', which
// stays a string. A source that cannot be replaced by a typed value is shown as the
// readable text "!tag argument" instead: a typed string field (such as in provenance
// records), a map key, or a source a template interpolated into larger text.
//
// Public walks maps (keys and values), slices, arrays, pointers, interfaces, and the
// exported fields of structs. The transport encodes a per-process random id and the
// absolute path of the manifest, so it must never reach callers outside the
// configuration pipeline. Containers are copied only when something inside them
// changes; the input is never modified.
//
// Each pointer, map, and slice is converted once, so a value shared by several
// paths is converted once and stays shared in the result, and a cycle in the input
// becomes the same cycle in the copy. Trees of any depth are converted. Pointers, maps,
// and slices are identified by address and type, so sharing is kept only between
// references of the same type: a map held both as map[string]any and as a named type such
// as `type Vars map[string]any` is copied once per type, and writes through one copy do not
// reach the other. Slices are also identified by length: slices of different lengths that
// share a backing array are copied separately, so their copies no longer share storage.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func Public(value any) any {
	if value == nil {
		return nil
	}
	// value is held by an interface, so a whole source at the root becomes Unevaluated too.
	root := reflect.ValueOf(&value).Elem()
	converted, changed := newConverter(root).value(root)
	if !changed {
		return value
	}
	return converted.Interface()
}

// PublicMap is Public for the map[string]any results most public APIs return.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func PublicMap(value map[string]any) map[string]any {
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
		switch field := rv.Type().Field(i); {
		case field.IsExported():
			x.explore(rv.Field(i), owner)
		case promotesFields(&field):
			x.exploreInline(rv.Field(i), owner)
		}
	}
}

// promotesFields reports whether field is an unexported embedded struct whose exported
// fields callers can still read through promotion (type Record struct{ hidden }).
// An unexported embedded pointer is skipped: the copy could not replace it without
// changing the input's pointee.
func promotesFields(field *reflect.StructField) bool {
	return field.Anonymous && !field.IsExported() && field.Type.Kind() == reflect.Struct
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

// readable is the public spelling of value: each source, including sources nested in
// another source's argument (such as an !env value interpolated into a !template), becomes
// "!tag argument". Expression keeps nested sources for explicit evaluators; public output
// must not. Text without sources is unchanged.
// Readable returns value with each transported source, whole or inside other text, replaced by
// its readable text "!tag argument", as Public writes a typed string. Text without a source is
// returned unchanged.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func Readable(value string) string {
	return readable(value)
}

func readable(value string) string {
	if source, ok := Decode(value); ok {
		return readableSource(source)
	}
	// The resolver below never fails.
	out, _ := Replace(value, func(_ string, source Source) (string, error) {
		return readableSource(source), nil
	})
	return out
}

func readableSource(source Source) string {
	return (Source{Tag: source.Tag, Argument: readable(source.Argument)}).Expression()
}

func plainString(rv reflect.Value) (reflect.Value, bool) {
	text := rv.String()
	public := readable(text)
	if public == text {
		return rv, false
	}
	out := reflect.New(rv.Type()).Elem()
	out.SetString(public)
	return out, true
}

// interfaceValue converts the value held by an interface. A whole transported source
// becomes an Unevaluated value when the interface type can hold one.
func (c *converter) interfaceValue(rv reflect.Value) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	if unevaluated, ok := unevaluatedValue(rv); ok {
		return unevaluated, true
	}
	return c.wrap(rv)
}

// key converts a map key. A key is never replaced by an Unevaluated value: the key of a
// map with string keys cannot hold one, and keys of other maps are converted the same way
// so that both maps of an equivalent configuration have the same keys.
func (c *converter) key(rv reflect.Value) (reflect.Value, bool) {
	if rv.Kind() != reflect.Interface {
		return c.value(rv)
	}
	if rv.IsNil() {
		return rv, false
	}
	return c.wrap(rv)
}

// wrap converts the value held by the non-nil interface rv and stores the result in a new
// interface value of the same type.
func (c *converter) wrap(rv reflect.Value) (reflect.Value, bool) {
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
// that collide the one whose original spelling (see keyOrder) sorts first wins. The choice is
// deterministic whenever those spellings differ, which they always do for string keys; keys
// that spell identically keep map iteration order. Only converted keys are spelled, without
// calling their methods, so converting a map never runs code reachable from an unchanged key.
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
		key, keyChanged := c.key(iter.Key())
		value, valueChanged := c.value(iter.Value())
		changed = changed || keyChanged || valueChanged
		entry := mapEntry{key: key, value: value, keyChanged: keyChanged}
		if keyChanged {
			entry.order = keyOrder(iter.Key())
		}
		entries = append(entries, entry)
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

// structValue copies a struct and converts its exported fields, including exported fields
// promoted through an unexported embedded struct. Other unexported fields keep their
// values: they cannot be set through reflection and are not part of a public result.
func (c *converter) structValue(rv reflect.Value) (reflect.Value, bool) {
	out := reflect.New(rv.Type()).Elem()
	out.Set(rv)
	if !c.convertFields(rv, out) {
		return rv, false
	}
	return out, true
}

// convertFields converts src's public fields into dst, an addressable copy of src.
func (c *converter) convertFields(src, dst reflect.Value) bool {
	changed := false
	for i := range src.NumField() {
		switch field := src.Type().Field(i); {
		case field.IsExported():
			converted, fieldChanged := c.value(src.Field(i))
			if fieldChanged {
				dst.Field(i).Set(converted)
				changed = true
			}
		case promotesFields(&field):
			// Exported fields of an unexported embedded struct remain settable.
			changed = c.convertFields(src.Field(i), dst.Field(i)) || changed
		}
	}
	return changed
}

// keyOrder spells a map key for ordering through reflection only, so no String, Error or
// other method of the key runs. Pointers, channels and functions spell as their address.
func keyOrder(rv reflect.Value) string {
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return "nil"
		}
		return keyOrder(rv.Elem())
	case reflect.Struct, reflect.Array:
		parts := make([]string, 0, compositeLen(rv))
		for i := range compositeLen(rv) {
			parts = append(parts, keyOrder(compositeElem(rv, i)))
		}
		return "{" + strings.Join(parts, " ") + "}"
	case reflect.Pointer, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return "0x" + strconv.FormatUint(uint64(rv.Pointer()), addressBase)
	default:
		return scalarOrder(rv)
	}
}

// Bases and bit sizes for spelling map keys with strconv.
const (
	addressBase    = 16
	decimalBase    = 10
	float64Bits    = 64
	complex128Bits = 128
)

// scalarOrder spells a string, boolean or number key.
func scalarOrder(rv reflect.Value) string {
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return strconv.FormatBool(rv.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), decimalBase)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), decimalBase)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'g', -1, float64Bits)
	case reflect.Complex64, reflect.Complex128:
		return strconv.FormatComplex(rv.Complex(), 'g', -1, complex128Bits)
	default:
		return rv.Type().String()
	}
}

func compositeLen(rv reflect.Value) int {
	if rv.Kind() == reflect.Struct {
		return rv.NumField()
	}
	return rv.Len()
}

func compositeElem(rv reflect.Value, i int) reflect.Value {
	if rv.Kind() == reflect.Struct {
		return rv.Field(i)
	}
	return rv.Index(i)
}
