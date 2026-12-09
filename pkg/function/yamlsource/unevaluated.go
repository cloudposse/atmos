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
// Public returns it (maps with string keys, slices and arrays, including named types such as
// `type Vars map[string]any`, and the values they hold), ordered by path. A map or slice that
// contains itself is visited once per path; a value shared by two paths is reported under each.
// Callers use it to reject configuration that must be fully evaluated, such as a Terraform
// backend.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func FindUnevaluated(value any) []Found {
	f := finder{active: map[identity]bool{}}
	f.walk(reflect.ValueOf(value), "")
	return f.found
}

// finder collects Unevaluated values. Active holds the maps and slices on the current path, so a
// cycle stops at its first repetition.
type finder struct {
	found  []Found
	active map[identity]bool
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
		if rv.Type().Key().Kind() == reflect.String {
			f.enter(rv, func() { f.walkMap(rv, path) })
		}
	case reflect.Slice:
		f.enter(rv, func() { f.walkList(rv, path) })
	case reflect.Array:
		f.walkList(rv, path)
	default:
	}
}

// enter runs visit unless the map or slice rv is already on the current path.
func (f *finder) enter(rv reflect.Value, visit func()) {
	if rv.IsNil() {
		return
	}
	id := identity{address: rv.Pointer(), typ: rv.Type()}
	if rv.Kind() == reflect.Slice {
		id.length = rv.Len()
	}
	if f.active[id] {
		return
	}
	f.active[id] = true
	defer delete(f.active, id)
	visit()
}

func (f *finder) walkMap(rv reflect.Value, path string) {
	keys := make([]string, 0, rv.Len())
	values := make(map[string]reflect.Value, rv.Len())
	for iter := rv.MapRange(); iter.Next(); {
		key := iter.Key().String()
		keys = append(keys, key)
		values[key] = iter.Value()
	}
	sort.Strings(keys)
	for _, key := range keys {
		f.walk(values[key], joinPath(path, key))
	}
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
