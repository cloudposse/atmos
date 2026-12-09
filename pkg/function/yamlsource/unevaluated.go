package yamlsource

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"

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

// stringType is the reflection type of string.
var stringType = reflect.TypeOf("")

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
	// Path locates the value, such as "bucket", "assume_role.role_arn", or "subnets[1]".
	Path string
	// Function is the unevaluated function.
	Function Unevaluated
}

// FindUnevaluated returns every Unevaluated value in value, which is a public result as
// Public returns it (maps with string keys, slices of any, and the values they hold),
// ordered by path. Callers use it to reject configuration that must be fully evaluated,
// such as a Terraform backend.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func FindUnevaluated(value any) []Found {
	var found []Found
	findUnevaluated(value, "", &found)
	return found
}

func findUnevaluated(value any, path string, found *[]Found) {
	switch v := value.(type) {
	case Unevaluated:
		*found = append(*found, Found{Path: path, Function: v})
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			findUnevaluated(v[key], joinPath(path, key), found)
		}
	case []any:
		for i, item := range v {
			findUnevaluated(item, path+"["+strconv.Itoa(i)+"]", found)
		}
	}
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
