package schema

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// expectKey is the YAML key of a step's success criteria.
const expectKey = "expect"

// expectPatternFields are the expect keys that hold regex patterns. Each accepts a single
// pattern string or a list, like the streams of `ready:`, matching the published schemas.
var expectPatternFields = []string{"stdout", "stderr", "output", "response"}

// expectFields are every key `expect:` accepts, in the order error messages list them.
var expectFields = []string{"status", "response", "stdout", "stderr", "output"}

// resolveYAMLAlias follows alias nodes to the node they name, so `*anchor` decodes like the
// anchored value.
func resolveYAMLAlias(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

// UnmarshalYAML decodes expect criteria. The pattern fields (stdout, stderr, output, response)
// accept a single pattern string as a one-element list, and aliases resolve to their anchors.
// Merge keys (`<<`) resolve first, so an explicit key overrides a merged one, and a key written
// twice is rejected: a list is the way to give alternative patterns. An unknown key is rejected
// too, because the nested decode does not inherit the caller's strict mode and would otherwise
// drop a misspelled criterion such as `stdot`. Status decodes as before.
func (e *Expect) UnmarshalYAML(node *yaml.Node) error {
	type plain Expect
	node = resolveYAMLAlias(node)
	var fresh plain
	if node.Kind != yaml.MappingNode {
		// Let the YAML decoder report the shape error it always has.
		if err := node.Decode(&fresh); err != nil {
			return err
		}
		*e = Expect(fresh)
		return nil
	}
	pairs, err := flattenYAMLMapping(node, expectKey)
	if err != nil {
		return err
	}
	rest := &yaml.Node{Kind: yaml.MappingNode, Tag: node.Tag, Line: node.Line, Column: node.Column}
	patterns := map[string]*yaml.Node{}
	for i := 0; i+1 < len(pairs); i += 2 {
		key, value := pairs[i], pairs[i+1]
		if !isExpectField(key.Value) {
			return fmt.Errorf("%w: `%s` does not support %q; use %s", ErrWorkflowControlStepInvalid, expectKey, key.Value, strings.Join(expectFields, ", "))
		}
		if isExpectPatternField(key.Value) {
			patterns[key.Value] = value
			continue
		}
		rest.Content = append(rest.Content, key, value)
	}
	if err := rest.Decode(&fresh); err != nil {
		return err
	}
	targets := map[string]*[]string{"stdout": &fresh.Stdout, "stderr": &fresh.Stderr, "output": &fresh.Output, "response": &fresh.Response}
	for key, value := range patterns {
		if err := decodeExpectPatterns(value, targets[key]); err != nil {
			return fmt.Errorf("%w: `expect.%s` must be a pattern or a list of patterns", ErrWorkflowControlStepInvalid, key)
		}
	}
	*e = Expect(fresh)
	return nil
}

// decodeExpectPatterns decodes one pattern field. A null value leaves the field unset.
func decodeExpectPatterns(node *yaml.Node, out *[]string) error {
	node = resolveYAMLAlias(node)
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		*out = nil
		return nil
	}
	return decodeStringOrSlice(node, out)
}

// flattenYAMLMapping returns the key and value nodes of a mapping, alternating, with YAML merge
// keys (`<<`) resolved. An explicit key overrides a merged one, and among merged mappings the
// first listed wins, as the YAML merge rules specify. A key written twice in the same mapping is
// rejected before its value is decoded, naming the key under field. A mapping that merges itself,
// directly or through other mappings, is rejected instead of recursing without end.
func flattenYAMLMapping(node *yaml.Node, field string) ([]*yaml.Node, error) {
	f := yamlMappingFlattener{field: field, path: map[*yaml.Node]bool{}, done: map[*yaml.Node][]*yaml.Node{}}
	return f.flatten(node)
}

// yamlMappingFlattener resolves the merges of one decode. The path field holds the mappings whose
// merges are being resolved, to detect cycles; the done field memoizes the pairs of every mapping already
// flattened, so a mapping merged many times, such as each level of a chain merging the previous
// one twice, is flattened once instead of once per path that reaches it.
type yamlMappingFlattener struct {
	field string
	path  map[*yaml.Node]bool
	done  map[*yaml.Node][]*yaml.Node
}

// flatten flattens node. Each mapping leaves path when its recursion returns, so the same mapping
// merged twice without a cycle, such as `<<: [*a, *a]`, stays valid. A completed mapping cannot
// be on the active path, so its memoized pairs never hide a cycle.
func (f *yamlMappingFlattener) flatten(node *yaml.Node) ([]*yaml.Node, error) {
	if pairs, ok := f.done[node]; ok {
		return pairs, nil
	}
	if f.path[node] {
		return nil, fmt.Errorf("%w: the merge key `<<` in `%s` merges itself; remove the cyclic merge", ErrWorkflowControlStepInvalid, f.field)
	}
	f.path[node] = true
	defer delete(f.path, node)
	seen := map[string]bool{}
	var pairs, merges []*yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind == yaml.ScalarNode && key.ShortTag() == "!!merge" {
			merges = append(merges, value)
			continue
		}
		if seen[key.Value] {
			return nil, fmt.Errorf("%w: `%s.%s` is defined more than once; list alternative patterns in one field", ErrWorkflowControlStepInvalid, f.field, key.Value)
		}
		seen[key.Value] = true
		pairs = append(pairs, key, value)
	}
	for _, merge := range merges {
		var err error
		if pairs, err = f.appendMergedPairs(pairs, seen, merge); err != nil {
			return nil, err
		}
	}
	// Clip the memoized slice so a caller appending to it never writes into shared storage.
	pairs = slices.Clip(pairs)
	f.done[node] = pairs
	return pairs, nil
}

// appendMergedPairs appends the pairs of the mappings a merge key names, skipping keys already
// in seen, so earlier keys keep precedence.
func (f *yamlMappingFlattener) appendMergedPairs(pairs []*yaml.Node, seen map[string]bool, merge *yaml.Node) ([]*yaml.Node, error) {
	sources, err := yamlMergeSources(merge, f.field)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		merged, err := f.flatten(source)
		if err != nil {
			return nil, err
		}
		for i := 0; i+1 < len(merged); i += 2 {
			if !seen[merged[i].Value] {
				seen[merged[i].Value] = true
				pairs = append(pairs, merged[i], merged[i+1])
			}
		}
	}
	return pairs, nil
}

// yamlMergeSources returns the mappings a merge key names: one mapping or a list of mappings.
func yamlMergeSources(value *yaml.Node, field string) ([]*yaml.Node, error) {
	value = resolveYAMLAlias(value)
	items := []*yaml.Node{value}
	if value.Kind == yaml.SequenceNode {
		items = value.Content
	}
	sources := make([]*yaml.Node, 0, len(items))
	for _, item := range items {
		item = resolveYAMLAlias(item)
		if item.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%w: the merge key `<<` in `%s` must name a mapping or a list of mappings", ErrWorkflowControlStepInvalid, field)
		}
		sources = append(sources, item)
	}
	return sources, nil
}

func isExpectField(key string) bool {
	for _, field := range expectFields {
		if key == field {
			return true
		}
	}
	return false
}

func isExpectPatternField(key string) bool {
	for _, field := range expectPatternFields {
		if key == field {
			return true
		}
	}
	return false
}

// normalizeExpectValue returns m with single-pattern expect fields wrapped in a list, so the
// mapstructure decode path accepts the same shorthand as UnmarshalYAML. The caller's map is never
// modified.
func normalizeExpectValue(m map[string]any) map[string]any {
	criteria, ok := stringifyTaskMap(m[expectKey])
	if !ok {
		return m
	}
	normalized := make(map[string]any, len(criteria))
	changed := false
	for key, value := range criteria {
		if pattern, isString := value.(string); isString && isExpectPatternField(key) {
			value = []any{pattern}
			changed = true
		}
		normalized[key] = value
	}
	if !changed {
		return m
	}
	copied := make(map[string]any, len(m))
	for key, value := range m {
		copied[key] = value
	}
	copied[expectKey] = normalized
	return copied
}
