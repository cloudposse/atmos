package yamlsource

import "gopkg.in/yaml.v3"

// PublicTags is the YAML-node counterpart of Public, for YAML documents that public Go
// APIs return. Explicit YAML function tags are kept: the document reads as the Atmos CLI
// prints it, and as Unevaluated values marshal. Only the transport is removed: a scalar
// that is exactly one transported source becomes its tagged node, and a source a template
// interpolated into other text (including the argument of a tagged node) becomes the
// readable text "!tag argument". It reports whether anything changed.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func PublicTags(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	switch node.Kind {
	case yaml.ScalarNode:
		return publicScalar(node)
	case yaml.MappingNode:
		return publicMapping(node)
	default:
		changed := false
		for _, child := range node.Content {
			changed = PublicTags(child) || changed
		}
		return changed
	}
}

// publicScalar removes the transport from one scalar.
func publicScalar(node *yaml.Node) bool {
	tagged := isFunctionTag(node.Tag)
	if source, ok := Decode(node.Value); ok && !tagged {
		restoreSource(node, Source{Tag: source.Tag, Argument: readable(source.Argument), Sequence: source.Sequence})
		return true
	}
	text := readable(node.Value)
	if text == node.Value {
		return false
	}
	node.Value = text
	if !tagged {
		// The readable text is a string, even where it no longer looks like one.
		node.Tag, node.Style = "!!str", 0
	}
	return true
}

// publicMapping converts a mapping's keys and values. A key never duplicates another key,
// which would make the document invalid. A key that becomes readable text follows Public's
// map rule: an authored key that already reads "!tag argument" keeps its entry, and among
// converted keys that collide the first in document order wins (the encoder writes map keys
// sorted by their original spelling, as Public orders them). Tagged keys with the same tag
// and argument, which the transport kept apart while their positions differed, keep the
// first in document order.
func publicMapping(node *yaml.Node) bool {
	pairs := make([]mappingPair, 0, len(node.Content)/2)
	changed := false
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		keyChanged := PublicTags(key)
		valueChanged := PublicTags(value)
		changed = changed || keyChanged || valueChanged
		pairs = append(pairs, mappingPair{key: key, value: value, converted: keyChanged && !isFunctionTag(key.Tag)})
	}
	content := dropCollidingKeys(pairs)
	if changed || len(content) != len(node.Content) {
		node.Content = content
		return true
	}
	return false
}

// mappingPair is one key and value of a mapping; converted marks a key that became text.
type mappingPair struct {
	key, value *yaml.Node
	converted  bool
}

// dropCollidingKeys returns the mapping content without converted keys that duplicate an
// authored key or an earlier converted key, and without tagged keys that repeat an earlier one.
func dropCollidingKeys(pairs []mappingPair) []*yaml.Node {
	filter := newKeyFilter(pairs)
	content := make([]*yaml.Node, 0, 2*len(pairs))
	for _, p := range pairs {
		if filter.keep(p) {
			content = append(content, p.key, p.value)
		}
	}
	return content
}

// keyFilter decides, in document order, which entries of a mapping keep their key.
type keyFilter struct {
	// authored holds the plain string keys that were written as they are.
	authored map[string]bool
	// taken holds the converted keys already kept.
	taken map[string]bool
	// tagged holds the tag and argument of each function-tagged key already kept.
	tagged map[[2]string]bool
}

func newKeyFilter(pairs []mappingPair) *keyFilter {
	filter := &keyFilter{authored: map[string]bool{}, taken: map[string]bool{}, tagged: map[[2]string]bool{}}
	for _, p := range pairs {
		if !p.converted && p.key.Kind == yaml.ScalarNode && !isFunctionTag(p.key.Tag) {
			filter.authored[p.key.Value] = true
		}
	}
	return filter
}

// keep reports whether the entry keeps its key, and records the key when it does. Keys that
// are not scalars, and authored keys, are always kept.
func (f *keyFilter) keep(p mappingPair) bool {
	if p.key.Kind != yaml.ScalarNode {
		return true
	}
	if isFunctionTag(p.key.Tag) {
		key := [2]string{p.key.Tag, p.key.Value}
		if f.tagged[key] {
			return false
		}
		f.tagged[key] = true
		return true
	}
	if !p.converted {
		return true
	}
	if f.authored[p.key.Value] || f.taken[p.key.Value] {
		return false
	}
	f.taken[p.key.Value] = true
	return true
}

// isFunctionTag reports whether tag is a local tag such as !env, not a core tag such as !!str.
func isFunctionTag(tag string) bool {
	return len(tag) > 1 && tag[0] == '!' && tag[1] != '!'
}
