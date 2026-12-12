package yamlsource

import (
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// RestoreTags restores explicit tags for public YAML output and YAML template
// passes. Plain strings, including quoted function expressions, are unchanged.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func RestoreTags(node *yaml.Node) {
	if node == nil {
		return
	}
	if node.Kind == yaml.ScalarNode {
		if source, ok := Decode(node.Value); ok {
			// A restored node's children are its literal argument, such as the labels of a
			// !ci.labels sequence: decoding them again would turn a label that happens to equal
			// a transported source into a tagged node the tag then rejects.
			restoreSource(node, source)
			return
		}
	}
	for _, child := range node.Content {
		RestoreTags(child)
	}
}

// ShowEmbedded rewrites each source that is left in a scalar's text as its "!tag argument"
// expression. Run it after RestoreTags on YAML that is output for people or other tools: a
// source inside larger text, such as a template that interpolates an unevaluated function, or
// inside a restored tag's argument, cannot be restored as a tag. Never run it on YAML that
// Atmos parses again, which needs the sources to evaluate them.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func ShowEmbedded(node *yaml.Node) {
	if node == nil {
		return
	}
	if node.Kind == yaml.ScalarNode && Contains(node.Value) {
		node.Value = showSources(node.Value)
		// The transport made the text long enough to be folded; the expression is not.
		node.Style &^= yaml.FoldedStyle
	}
	for _, child := range node.Content {
		ShowEmbedded(child)
	}
}

// showSources replaces each source in value with its expression, including sources nested in
// an argument.
func showSources(value string) string {
	// The resolver below never fails.
	shown, _ := Replace(value, func(_ string, source Source) (string, error) {
		return showSources(source.Expression()), nil
	})
	return shown
}

// restoreSource rewrites a transported source as its tagged YAML node. A sequence argument
// is restored as a tagged flow sequence: a quoted scalar would change the argument's YAML
// kind, which tags that require a sequence (such as !ci.labels) reject when re-parsed.
func restoreSource(node *yaml.Node, source Source) {
	if source.Sequence {
		if sequence, ok := parseSequence(source.Argument); ok {
			node.Kind, node.Tag, node.Value = yaml.SequenceNode, source.Tag, ""
			node.Style = yaml.FlowStyle
			node.Content = sequence.Content
			return
		}
	}
	node.Tag, node.Value = source.Tag, source.Argument
	node.Style = yaml.TaggedStyle | yaml.DoubleQuotedStyle
}

// CaptureTags is the reverse of RestoreTags: it replaces each node with an explicit local tag,
// such as !env, by its transported source, so the value keeps its tag identity when it is
// decoded to Go values. A sequence argument is kept as a flow sequence, which RestoreTags turns
// back into a tagged sequence. A node's anchor is kept, so aliases to it still resolve.
//
// A tag on a mapping cannot be a function argument. CaptureTags then returns that tag and false;
// nodes visited before it may already be replaced.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func CaptureTags(node *yaml.Node) (string, bool) {
	if node == nil {
		return "", true
	}
	if isLocalTag(node.Tag) {
		value, ok := captureSource(node)
		if !ok {
			return node.Tag, false
		}
		*node = yaml.Node{
			Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Anchor: node.Anchor,
			Line: node.Line, Column: node.Column,
		}
		return "", true
	}
	for _, child := range node.Content {
		if tag, ok := CaptureTags(child); !ok {
			return tag, false
		}
	}
	return "", true
}

// isLocalTag reports whether tag is an explicit local tag such as !env, not a YAML core tag.
func isLocalTag(tag string) bool {
	return strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!")
}

// captureSource encodes a tagged scalar or sequence as a transported source.
func captureSource(node *yaml.Node) (string, bool) {
	switch node.Kind {
	case yaml.ScalarNode:
		return Source{Tag: node.Tag, Argument: node.Value}.Encode(), true
	case yaml.SequenceNode:
		sequence := *node
		sequence.Tag, sequence.Style, sequence.Anchor = "!!seq", yaml.FlowStyle, ""
		encoded, err := yaml.Marshal(&sequence)
		if err != nil {
			return "", false
		}
		return Source{Tag: node.Tag, Argument: strings.TrimSpace(string(encoded)), Sequence: true}.Encode(), true
	default:
		return "", false
	}
}

// parseSequence decodes a flow-sequence argument, reporting false for anything else.
func parseSequence(argument string) (*yaml.Node, bool) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(argument), &document); err != nil || len(document.Content) != 1 {
		return nil, false
	}
	sequence := document.Content[0]
	if sequence.Kind != yaml.SequenceNode {
		return nil, false
	}
	return sequence, true
}

// Display returns an ordinary representation for output formats without YAML
// tags. Internal JSON cloning should retain the transport strings instead.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func Display(value any) any {
	return display(value, Expression)
}

// DisplayEmbedded shows only the sources inside larger text as their expressions. A value
// that is exactly one source is kept, so YAML output can still restore its tag. Use it before
// a value is serialized as YAML, which restores whole sources but cannot restore embedded ones.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func DisplayEmbedded(value any) any {
	return display(value, embeddedExpression)
}

// embeddedExpression shows the sources in value as expressions unless value is one source.
func embeddedExpression(value string) string {
	if _, whole := Decode(value); whole {
		return value
	}
	return Expression(value)
}

// display rewrites every string in value with show, walking maps, slices and typed containers.
func display(value any, show func(string) string) any {
	switch v := value.(type) {
	case string:
		return show(v)
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			result[key] = display(item, show)
		}
		return result
	case map[any]any:
		result := make(map[any]any, len(v))
		for key, item := range v {
			result[key] = display(item, show)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = display(item, show)
		}
		return result
	default:
		return displayTyped(value, show)
	}
}

// displayTyped converts transported sources inside typed containers such as
// map[string]string or []string. The container type is preserved, and the input is
// returned unchanged unless a nested value actually differs.
func displayTyped(value any, show func(string) string) any {
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Map && rv.Kind() != reflect.Slice {
		return value
	}
	if rv.IsNil() || !holdsDisplayable(rv.Type().Elem()) {
		return value
	}
	if rv.Kind() == reflect.Map {
		return displayMap(rv, show)
	}
	return displaySlice(rv, show)
}

// displayMap converts the values of a typed map, copying it only when one changes.
func displayMap(rv reflect.Value, show func(string) string) any {
	elemType := rv.Type().Elem()
	out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	changed := false
	for iter := rv.MapRange(); iter.Next(); {
		item, itemChanged := displayElem(iter.Value(), elemType, show)
		changed = changed || itemChanged
		out.SetMapIndex(iter.Key(), item)
	}
	if !changed {
		return rv.Interface()
	}
	return out.Interface()
}

// displaySlice converts the elements of a typed slice, copying it only when one changes.
func displaySlice(rv reflect.Value, show func(string) string) any {
	elemType := rv.Type().Elem()
	out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	changed := false
	for i := range rv.Len() {
		item, itemChanged := displayElem(rv.Index(i), elemType, show)
		changed = changed || itemChanged
		out.Index(i).Set(item)
	}
	if !changed {
		return rv.Interface()
	}
	return out.Interface()
}

// holdsDisplayable reports whether values of the type can contain a transported source.
// Byte slices and other scalar containers are skipped without being walked.
func holdsDisplayable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface, reflect.Map, reflect.Slice:
		return true
	case reflect.String:
		return t == reflect.TypeOf("")
	default:
		return false
	}
}

// displayElem converts one container element, keeping the original when the result
// cannot be stored back in the element type.
func displayElem(item reflect.Value, elemType reflect.Type, show func(string) string) (reflect.Value, bool) {
	converted := display(item.Interface(), show)
	if converted == nil {
		return item, false
	}
	cv := reflect.ValueOf(converted)
	if !cv.Type().AssignableTo(elemType) {
		return item, false
	}
	return cv, !reflect.DeepEqual(converted, item.Interface())
}
