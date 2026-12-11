package yamlsource

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Unevaluated is an explicit YAML function that was not evaluated, as public Go APIs
// return it (see Public). It is a distinct type so that callers can tell it apart from
// an authored string such as '!env X', which is a literal since explicit tags.
//
// Unevaluated marshals to YAML as the tagged node it was written as (for example
// `!env "AWS_REGION"`), the same YAML the Atmos CLI prints. JSON has no tags, so in JSON
// it is the string "!tag argument".
//
// The guarantee holds for projects on an edition with explicit YAML tags (BehaviorKey). A
// project pinned to an earlier edition keeps the legacy form: an unevaluated function is the
// string "!tag argument", as before, because there a function and an authored string that
// reads the same cannot be told apart. Public never converts such strings.
type Unevaluated struct {
	// Tag is the function tag, such as "!terraform.output".
	Tag string
	// Arg is the function's argument as written, such as "vpc vpc_id". It is empty for a
	// function without an argument. A sequence argument is held in YAML flow style.
	Arg string
	// Sequence reports that the argument was written as a YAML sequence, such as
	// `!terraform.state [vpc, vpc_id]`. The value then marshals as a tagged flow sequence.
	Sequence bool
}

// Reflection types the converters and FindUnevaluated compare against.
var (
	stringType      = reflect.TypeOf("")
	unevaluatedType = reflect.TypeOf(Unevaluated{})
)

// String returns the readable spelling "!tag argument".
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func (u Unevaluated) String() string {
	return u.source().Expression()
}

// MarshalYAML returns the tagged YAML node the function was written as.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func (u Unevaluated) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.ScalarNode}
	restoreSource(node, u.source())
	return node, nil
}

// MarshalJSON returns the JSON string "!tag argument": JSON cannot represent a tag.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func (u Unevaluated) MarshalJSON() ([]byte, error) {
	return json.Marshal(u.String())
}

func (u Unevaluated) source() Source {
	return Source{Tag: u.Tag, Argument: u.Arg, Sequence: u.Sequence}
}

// unevaluatedValue returns the Unevaluated value for the interface rv when rv holds a
// string that is exactly one transported source. Only an interface without methods can hold
// a string, so it can hold an Unevaluated value too. A defined string type keeps its type.
// Sources nested in the argument become readable text.
func unevaluatedValue(rv reflect.Value) (reflect.Value, bool) {
	elem := rv.Elem()
	if elem.Type() != stringType {
		return reflect.Value{}, false
	}
	source, ok := Decode(elem.String())
	if !ok {
		return reflect.Value{}, false
	}
	unevaluated := Unevaluated{Tag: source.Tag, Arg: readable(source.Argument), Sequence: source.Sequence}
	out := reflect.New(rv.Type()).Elem()
	out.Set(reflect.ValueOf(unevaluated))
	return out, true
}

// Found is one Unevaluated value and its path in a public result.
type Found struct {
	// Path locates the value, such as "bucket", "assume_role.role_arn", or "subnets[1]". A key
	// that contains a path delimiter (".", "[", "]" or a double quote), or is empty, is written
	// as a quoted index, such as `tags["a.b"]`, so it cannot be confused with a nested key.
	Path string
	// Function is the unevaluated function.
	Function Unevaluated
}

// FindUnevaluated returns every Unevaluated value in value, which is a public result as
// Public returns it (maps, slices and arrays, including named types such as
// `type Vars map[string]any`, and the values they hold), ordered by path. A map whose keys are
// not all strings, such as YAML `1: a` decoded into map[any]any, writes a non-string key as
// `[key]`. A map or slice that contains itself is visited once per path; a value shared by two
// paths is reported under each, and a shared value without functions is searched only once.
// It does not walk structs or pointers, so a caller holding a struct, such as one UnmarshalYAML
// filled, checks its fields itself. It reports only values that kept the Unevaluated type: a
// function decoded into a typed string, such as a map[string]string value, is plain text and is
// not reported. Callers use it to reject configuration that must be fully evaluated, such as a
// Terraform backend.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func FindUnevaluated(value any) []Found {
	f := finder{active: map[identity]bool{}, clean: map[identity]bool{}}
	f.walk(reflect.ValueOf(value), "")
	return f.found
}

// finder collects Unevaluated values. Active holds the maps and slices on the current path, so a
// cycle stops at its first repetition. Clean holds the maps and slices already searched that hold
// no Unevaluated value and reached no cycle, so a value shared by many paths is searched once.
// Cuts counts the cycles stopped so far: a search that stopped one depended on the current path,
// so its value is not recorded as clean.
type finder struct {
	found  []Found
	active map[identity]bool
	clean  map[identity]bool
	cuts   int
}

func (f *finder) walk(rv reflect.Value, path string) {
	if !rv.IsValid() {
		return
	}
	if rv.Type() == unevaluatedType {
		f.found = append(f.found, Found{Path: path, Function: rv.Interface().(Unevaluated)})
		return
	}
	switch rv.Kind() {
	case reflect.Interface:
		if !rv.IsNil() {
			f.walk(rv.Elem(), path)
		}
	case reflect.Map:
		f.enter(rv, func() { f.walkMap(rv, path) })
	case reflect.Slice:
		f.enter(rv, func() { f.walkList(rv, path) })
	case reflect.Array:
		f.walkList(rv, path)
	default:
	}
}

// enter runs visit unless the map or slice rv is already on the current path or known to hold no
// Unevaluated value.
func (f *finder) enter(rv reflect.Value, visit func()) {
	if rv.IsNil() {
		return
	}
	id := identity{address: rv.Pointer(), typ: rv.Type()}
	if rv.Kind() == reflect.Slice {
		id.length = rv.Len()
	}
	if f.clean[id] {
		return
	}
	if f.active[id] {
		f.cuts++
		return
	}
	found, cuts := len(f.found), f.cuts
	f.active[id] = true
	visit()
	delete(f.active, id)
	if len(f.found) == found && f.cuts == cuts {
		f.clean[id] = true
	}
}

// mapEntryPath is one map entry with the path it is reported under. Entries are ordered by the
// key as spelled, then by the key's type for keys of different types that spell the same.
type mapEntryPath struct {
	path    string
	spelled string
	typ     string
	value   reflect.Value
}

func (f *finder) walkMap(rv reflect.Value, path string) {
	entries := make([]mapEntryPath, 0, rv.Len())
	for iter := rv.MapRange(); iter.Next(); {
		entries = append(entries, entryPath(path, iter.Key(), iter.Value()))
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].spelled != entries[j].spelled {
			return entries[i].spelled < entries[j].spelled
		}
		return entries[i].typ < entries[j].typ
	})
	for _, entry := range entries {
		f.walk(entry.value, entry.path)
	}
}

// entryPath returns the path of a map entry. A string key, held directly or in an interface,
// joins the path as a name; any other key is written as `[key]`, spelled without calling its
// methods.
func entryPath(path string, key, value reflect.Value) mapEntryPath {
	for key.Kind() == reflect.Interface && !key.IsNil() {
		key = key.Elem()
	}
	entry := mapEntryPath{spelled: keyOrder(key), typ: key.Type().String(), value: value}
	if key.Kind() == reflect.String {
		entry.path = joinPath(path, key.String())
	} else {
		entry.path = path + "[" + entry.spelled + "]"
	}
	return entry
}

func (f *finder) walkList(rv reflect.Value, path string) {
	for i := range rv.Len() {
		f.walk(rv.Index(i), path+"["+strconv.Itoa(i)+"]")
	}
}

// joinPath appends key to path, quoting a key that a reader could not tell apart from a
// nested path.
func joinPath(path, key string) string {
	if key == "" || strings.ContainsAny(key, `.[]"`) {
		return path + "[" + strconv.Quote(key) + "]"
	}
	if path == "" {
		return key
	}
	return path + "." + key
}
