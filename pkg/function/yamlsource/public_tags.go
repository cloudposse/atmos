package yamlsource

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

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
	t := &tagger{dropped: map[*yaml.Node]bool{}}
	changed := t.visit(node)
	if len(t.dropped) > 0 {
		repair := &aliasRepair{
			dropped:    t.dropped,
			copying:    map[*yaml.Node]*yaml.Node{},
			anchors:    map[string]bool{},
			nextSuffix: map[string]int{},
		}
		collectAnchors(node, repair.anchors)
		repair.expand(node)
	}
	return changed
}

// tagger converts one document. Dropped holds every node of the mapping entries removed as
// duplicates, so aliases to anchors inside them can be repaired.
type tagger struct {
	dropped map[*yaml.Node]bool
}

func (t *tagger) visit(node *yaml.Node) bool {
	switch {
	case node.Kind == yaml.ScalarNode:
		return publicScalar(node)
	case node.Kind == yaml.MappingNode:
		return t.publicMapping(node)
	case node.Kind == yaml.SequenceNode && isFunctionTag(node.Tag):
		// The items are the function's argument, such as `!ci.labels [a, b]`: a source in them
		// becomes readable text, as in the argument of a tagged scalar.
		return publicArgument(node)
	default:
		changed := false
		for _, child := range node.Content {
			changed = t.visit(child) || changed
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
	return readableScalar(node)
}

// publicArgument makes every source inside a function's argument readable text, including a
// scalar that is exactly one source.
func publicArgument(node *yaml.Node) bool {
	if node.Kind == yaml.ScalarNode {
		return readableScalar(node)
	}
	changed := false
	for _, child := range node.Content {
		changed = publicArgument(child) || changed
	}
	return changed
}

// readableScalar replaces each source in the scalar's value with its readable text.
func readableScalar(node *yaml.Node) bool {
	text := readable(node.Value)
	if text == node.Value {
		return false
	}
	node.Value = text
	if !isFunctionTag(node.Tag) {
		// The readable text is a string, even where it no longer looks like one.
		node.Tag, node.Style = "!!str", 0
	}
	return true
}

// publicMapping converts a mapping's keys and values. A key never duplicates another key,
// which would make the document invalid. The YAML decoder compares scalar keys by value,
// whatever their tags, so the rules below compare values too:
//   - An authored key keeps its entry.
//   - A key that becomes readable text follows Public's map rule: among converted keys that
//     collide, the first in document order wins (the encoder writes map keys sorted by their
//     original spelling, as Public orders them).
//   - Tagged keys with the same tag and argument, which the transport kept apart while their
//     positions differed, keep the first in document order.
//   - A tagged key whose value another key already holds, such as `!env KEY` next to
//     `!template KEY` or `KEY`, is written as its readable text "!env KEY" instead, and is
//     dropped only if that text is taken as well.
func (t *tagger) publicMapping(node *yaml.Node) bool {
	pairs := make([]mappingPair, 0, len(node.Content)/2)
	changed := false
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		keyChanged := t.visit(key)
		valueChanged := t.visit(value)
		changed = changed || keyChanged || valueChanged
		pairs = append(pairs, mappingPair{key: key, value: value, converted: keyChanged && !isFunctionTag(key.Tag)})
	}
	filter := newKeyFilter(pairs)
	content := make([]*yaml.Node, 0, len(node.Content))
	for _, p := range pairs {
		if filter.keep(p) {
			content = append(content, p.key, p.value)
			continue
		}
		markDropped(p.key, t.dropped)
		markDropped(p.value, t.dropped)
	}
	if changed || filter.rewrote || len(content) != len(node.Content) {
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

// keyFilter decides, in document order, which entries of a mapping keep their key.
type keyFilter struct {
	// authored holds the values of the scalar keys that were written as they are.
	authored map[string]bool
	// kept holds the values of the other scalar keys already kept.
	kept map[string]bool
	// tagged holds the tag and argument of each function-tagged key already kept.
	tagged map[[2]string]bool
	// rewrote reports that a tagged key was written as its readable text.
	rewrote bool
}

func newKeyFilter(pairs []mappingPair) *keyFilter {
	filter := &keyFilter{authored: map[string]bool{}, kept: map[string]bool{}, tagged: map[[2]string]bool{}}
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
		return f.keepTagged(p.key)
	}
	if !p.converted {
		return true
	}
	return f.claim(p.key.Value)
}

// keepTagged keeps a function-tagged key under its tag when its value is free, and otherwise
// as its readable text when that is free.
func (f *keyFilter) keepTagged(key *yaml.Node) bool {
	id := [2]string{key.Tag, key.Value}
	if f.tagged[id] {
		return false
	}
	if f.claim(key.Value) {
		f.tagged[id] = true
		return true
	}
	text := (Source{Tag: key.Tag, Argument: key.Value}).Expression()
	if !f.claim(text) {
		return false
	}
	f.tagged[id] = true
	key.Tag, key.Value, key.Style = "!!str", text, 0
	f.rewrote = true
	return true
}

// claim records value as a kept key unless an authored or kept key already holds it.
func (f *keyFilter) claim(value string) bool {
	if f.authored[value] || f.kept[value] {
		return false
	}
	f.kept[value] = true
	return true
}

// isFunctionTag reports whether tag is a local tag such as !env, not a core tag such as !!str.
func isFunctionTag(tag string) bool {
	return len(tag) > 1 && tag[0] == '!' && tag[1] != '!'
}

// markDropped records node and every node under it.
func markDropped(node *yaml.Node, dropped map[*yaml.Node]bool) {
	dropped[node] = true
	for _, child := range node.Content {
		markDropped(child, dropped)
	}
}

// aliasRepair replaces each alias whose anchor was in a dropped entry with a copy of the value
// it referred to, so the document does not refer to an anchor it no longer defines. Copying holds
// the values being copied on the current path, mapped to their copies, so a value that refers to
// itself (`&saved [*saved]`) becomes a copy that refers to itself instead of being copied without
// end. Anchors holds every anchor name in the document, so such a copy gets a name of its own
// and no alias to a retained anchor is redirected to it. NextSuffix holds, for each base name,
// the suffix to try next, so naming many copies of one anchor does not rescan the taken suffixes.
type aliasRepair struct {
	dropped    map[*yaml.Node]bool
	copying    map[*yaml.Node]*yaml.Node
	anchors    map[string]bool
	nextSuffix map[string]int
}

// expand repairs the aliases under node.
func (r *aliasRepair) expand(node *yaml.Node) {
	if node.Kind == yaml.AliasNode && node.Alias != nil && r.dropped[node.Alias] {
		*node = *r.copy(node.Alias)
		return
	}
	for _, child := range node.Content {
		r.expand(child)
	}
}

// copy returns node without its anchor, with the aliases into dropped values expanded. A value
// already being copied on the current path, reached through an alias or directly, becomes an
// alias to its copy, which then gets a unique anchor defined before that alias.
func (r *aliasRepair) copy(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode && node.Alias != nil && r.dropped[node.Alias] {
		return r.copy(node.Alias)
	}
	if inProgress, ok := r.copying[node]; ok {
		if inProgress.Anchor == "" {
			inProgress.Anchor = r.uniqueAnchor(node.Anchor)
		}
		return &yaml.Node{Kind: yaml.AliasNode, Value: inProgress.Anchor, Alias: inProgress}
	}
	out := *node
	out.Anchor = ""
	r.copying[node] = &out
	defer delete(r.copying, node)
	if len(node.Content) > 0 {
		out.Content = make([]*yaml.Node, len(node.Content))
		for i, child := range node.Content {
			out.Content[i] = r.copy(child)
		}
	}
	return &out
}

// firstAnchorSuffix is the suffix of the second anchor with a base name: "saved", then "saved-2".
const firstAnchorSuffix = 2

// uniqueAnchor returns name, or name with the first free numeric suffix, and records it. The
// search for a base name resumes after the suffix it last gave out: anchors are only ever added,
// so every suffix before that one is still taken. Each candidate is still checked against every
// anchor in the document, so retained anchors such as "saved-3" are never reused.
func (r *aliasRepair) uniqueAnchor(name string) string {
	if name == "" {
		name = "repaired"
	}
	suffix := max(r.nextSuffix[name], firstAnchorSuffix)
	candidate := name
	for r.anchors[candidate] {
		candidate = name + "-" + strconv.Itoa(suffix)
		suffix++
	}
	r.nextSuffix[name] = suffix
	r.anchors[candidate] = true
	return candidate
}

// collectAnchors records the anchor of node and of every node under it.
func collectAnchors(node *yaml.Node, anchors map[string]bool) {
	if node.Anchor != "" {
		anchors[node.Anchor] = true
	}
	for _, child := range node.Content {
		collectAnchors(child, anchors)
	}
}
