package config

import (
	"bytes"
	"reflect"
	"strings"
	"sync"

	"github.com/spf13/viper"
	goyaml "go.yaml.in/yaml/v3"
	yamlv3 "gopkg.in/yaml.v3"

	u "github.com/cloudposse/atmos/pkg/utils"
)

// appendParents links a temporary Viper that a configuration layer is assembled in to the Viper it is merged
// into, so an `!append` list in the layer also extends the values below the temporary Viper.
var appendParents = struct {
	sync.Mutex
	parents map[*viper.Viper]*viper.Viper
}{parents: make(map[*viper.Viper]*viper.Viper)}

// attachAppendParent registers parent as the Viper that child is merged into, and returns the cleanup.
func attachAppendParent(parent, child *viper.Viper) func() {
	appendParents.Lock()
	appendParents.parents[child] = parent
	appendParents.Unlock()
	return func() {
		appendParents.Lock()
		delete(appendParents.parents, child)
		appendParents.Unlock()
	}
}

// appendParent returns the Viper that v is merged into, or nil.
func appendParent(v *viper.Viper) *viper.Viper {
	appendParents.Lock()
	defer appendParents.Unlock()
	return appendParents.parents[v]
}

// appendLayer resolves the `!append` lists of one configuration file against the values below the file. The
// YAML function pass stores each list as an append wrapper; resolve replaces it with the inherited list
// followed by the items, or with the items alone when nothing, or a value that is not a list, is inherited.
type appendLayer struct {
	v     *viper.Viper
	paths []string
	lower map[string]any
}

// newAppendLayer returns the layer for content merged into v, or nil when content has no `!append` list. The
// values below the layer are looked up in the Viper that v is merged into until captureLower records them.
func newAppendLayer(v *viper.Viper, content []byte) *appendLayer {
	paths := taggedKeyPaths(content, u.AtmosYamlFuncAppend)
	if len(paths) == 0 {
		return nil
	}
	return &appendLayer{v: v, paths: paths, lower: map[string]any{}}
}

// captureAppendLayer returns the layer for content that is about to merge into v, with v's current values as
// the values below it.
func captureAppendLayer(v *viper.Viper, content []byte) *appendLayer {
	layer := newAppendLayer(v, content)
	layer.captureLower()
	return layer
}

// captureLower records the layer's Viper's current values as the values below the layer.
func (l *appendLayer) captureLower() {
	if l == nil {
		return
	}
	l.lower = l.v.AllSettings()
}

// forget removes the layer's own values from its Viper, which already read the file, so that the values
// captured later are the ones the lower layers set.
func (l *appendLayer) forget() {
	if l == nil {
		return
	}
	for _, path := range l.paths {
		deleteViperKey(l.v, path)
	}
}

// resolve replaces the append wrappers of the layer's lists with the resolved lists.
func (l *appendLayer) resolve() {
	if l == nil {
		return
	}
	for _, path := range l.paths {
		if items, ok := u.ExtractAppendListValue(l.v.Get(path)); ok {
			l.v.Set(path, appendToInherited(l.inherited(path), items))
		}
	}
}

// inherited returns the value below the layer at path: the captured value, or else the value of the Viper
// that the layer's Viper is merged into.
func (l *appendLayer) inherited(path string) any {
	if value, found := settingAt(l.lower, path); found {
		return value
	}
	for parent := appendParent(l.v); parent != nil; parent = appendParent(parent) {
		if parent.IsSet(path) {
			return parent.Get(path)
		}
	}
	return nil
}

// appendToInherited returns the inherited list followed by items, or items when the inherited value is not a
// list. The inherited list is copied, so the lower layer's value is not changed.
func appendToInherited(inherited any, items []any) []any {
	rv := reflect.ValueOf(inherited)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return items
	}
	result := make([]any, 0, rv.Len()+len(items))
	for i := range rv.Len() {
		result = append(result, rv.Index(i).Interface())
	}
	return append(result, items...)
}

// settingAt returns the value at a dotted, lower-case path of nested settings maps.
func settingAt(settings map[string]any, path string) (any, bool) {
	var current any = settings
	for _, segment := range strings.Split(path, ".") {
		parent, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if current, ok = parent[segment]; !ok {
			return nil, false
		}
	}
	return current, true
}

// copyAppendResults sets the resolved `!append` lists of content from v into target, which holds the same file
// with the lists still wrapped.
func copyAppendResults(v, target *viper.Viper, content []byte) {
	for _, path := range taggedKeyPaths(content, u.AtmosYamlFuncAppend) {
		target.Set(path, v.Get(path))
	}
}

// taggedKeyPaths returns the dotted, lower-case paths of the mapping values that content tags with tag, in
// document order. The top-level `commands` key is left out: commands are merged separately. Content that is
// not a YAML mapping has no paths here; its own merge reports a parse error.
func taggedKeyPaths(content []byte, tag string) []string {
	if !bytes.Contains(content, []byte(tag)) {
		return nil
	}
	var root goyaml.Node
	if goyaml.Unmarshal(content, &root) != nil || len(root.Content) == 0 {
		return nil
	}
	var paths []string
	collectTaggedPaths(root.Content[0], "", tag, &paths)
	return paths
}

// collectTaggedPaths appends the paths of the values tagged with tag in a mapping node and the mappings nested
// in it.
func collectTaggedPaths(node *goyaml.Node, prefix, tag string, paths *[]string) {
	if node.Kind != goyaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		path := strings.ToLower(node.Content[i].Value)
		if prefix != "" {
			path = prefix + "." + path
		}
		value := node.Content[i+1]
		switch {
		case path == commandsKey:
			continue
		case value.Tag == tag:
			*paths = append(*paths, path)
		default:
			collectTaggedPaths(value, path, tag, paths)
		}
	}
}

// dropAppendValues removes the `!append` lists from a mapping node and the mappings nested in it, so the
// import context of a file does not set them over the values its defaults and imports set before the file is
// re-applied. A list that holds an anchor is kept, so the aliases to it still resolve.
func dropAppendValues(node *yamlv3.Node) {
	if node.Kind != yamlv3.MappingNode {
		return
	}
	kept := node.Content[:0]
	for i := 0; i+1 < len(node.Content); i += 2 {
		value := node.Content[i+1]
		if value.Tag == u.AtmosYamlFuncAppend && !holdsAnchor(value) {
			continue
		}
		dropAppendValues(value)
		kept = append(kept, node.Content[i], value)
	}
	node.Content = kept
}

// holdsAnchor reports whether a node or any node in it declares an anchor.
func holdsAnchor(node *yamlv3.Node) bool {
	if node.Anchor != "" {
		return true
	}
	for _, child := range node.Content {
		if holdsAnchor(child) {
			return true
		}
	}
	return false
}
