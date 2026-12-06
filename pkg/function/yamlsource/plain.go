package yamlsource

import (
	"reflect"

	"gopkg.in/yaml.v3"
)

// maxPlainDepth bounds Plain's recursion. Configuration values are trees, but a
// pointer cycle in a caller's struct must not recurse forever.
const maxPlainDepth = 256

// Plain returns value with every transported source replaced by its readable
// "!tag argument" expression, the form Atmos returned before explicit YAML tags.
// It walks maps, slices, arrays, pointers, interfaces, and the exported fields of
// structs, so typed sections such as provenance records are converted as well.
//
// Public Go APIs call Plain before returning results: the transport encodes a
// per-process random id and the absolute path of the manifest, so it must never
// reach callers outside the configuration pipeline. Containers are copied only
// when something inside them changes; the input is never modified.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func Plain(value any) any {
	if value == nil {
		return nil
	}
	converted, changed := plainValue(reflect.ValueOf(value), 0)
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
	// plainMap returns either the input or a new map of the same type.
	converted, _ := plainMap(reflect.ValueOf(value), 0)
	return converted.Interface().(map[string]any)
}

// plainValue converts rv and reports whether the result differs from rv.
func plainValue(rv reflect.Value, depth int) (reflect.Value, bool) {
	if !rv.IsValid() || depth > maxPlainDepth {
		return rv, false
	}
	switch rv.Kind() {
	case reflect.String:
		return plainString(rv)
	case reflect.Interface:
		return plainInterface(rv, depth)
	case reflect.Pointer:
		return plainPointer(rv, depth)
	case reflect.Struct:
		return plainStruct(rv, depth)
	default:
		return plainContainer(rv, depth)
	}
}

// plainContainer converts maps, slices, and arrays; other kinds hold no strings and are returned as is.
func plainContainer(rv reflect.Value, depth int) (reflect.Value, bool) {
	switch rv.Kind() {
	case reflect.Map:
		return plainMap(rv, depth)
	case reflect.Slice:
		if rv.IsNil() || rv.Type().Elem().Kind() == reflect.Uint8 {
			return rv, false
		}
		return plainSequence(rv, reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len()), depth)
	case reflect.Array:
		return plainSequence(rv, reflect.New(rv.Type()).Elem(), depth)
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

func plainInterface(rv reflect.Value, depth int) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	inner, changed := plainValue(rv.Elem(), depth+1)
	if !changed {
		return rv, false
	}
	out := reflect.New(rv.Type()).Elem()
	out.Set(inner)
	return out, true
}

func plainPointer(rv reflect.Value, depth int) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	inner, changed := plainValue(rv.Elem(), depth+1)
	if !changed {
		return rv, false
	}
	out := reflect.New(rv.Type().Elem())
	out.Elem().Set(inner)
	return out, true
}

func plainMap(rv reflect.Value, depth int) (reflect.Value, bool) {
	if rv.IsNil() {
		return rv, false
	}
	out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	changed := false
	for iter := rv.MapRange(); iter.Next(); {
		item, itemChanged := plainValue(iter.Value(), depth+1)
		changed = changed || itemChanged
		out.SetMapIndex(iter.Key(), item)
	}
	if !changed {
		return rv, false
	}
	return out, true
}

// plainSequence converts the elements of a slice or array into out, which has the same type and length.
func plainSequence(rv, out reflect.Value, depth int) (reflect.Value, bool) {
	changed := false
	for i := range rv.Len() {
		item, itemChanged := plainValue(rv.Index(i), depth+1)
		changed = changed || itemChanged
		out.Index(i).Set(item)
	}
	if !changed {
		return rv, false
	}
	return out, true
}

// plainStruct copies a struct and converts its exported fields. Unexported fields
// keep their values: they cannot be set through reflection and are not part of a
// public result.
func plainStruct(rv reflect.Value, depth int) (reflect.Value, bool) {
	out := reflect.New(rv.Type()).Elem()
	out.Set(rv)
	changed := false
	for i := range rv.NumField() {
		if !rv.Type().Field(i).IsExported() {
			continue
		}
		field, fieldChanged := plainValue(rv.Field(i), depth+1)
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
// holding "!tag argument", so the document decodes without custom tag support
// (for example with Terraform's yamldecode). Core tags such as !!str are kept.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func PlainTags(node *yaml.Node) {
	if node == nil {
		return
	}
	if isFunctionTag(node.Tag) {
		plainTaggedNode(node)
		return
	}
	for _, child := range node.Content {
		PlainTags(child)
	}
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
