package schema

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// expectKey is the YAML key of a step's success criteria.
const expectKey = "expect"

// expectPatternFields are the expect keys that hold regex patterns. Each accepts a single
// pattern string or a list, like the streams of `ready:`, matching the published schemas.
var expectPatternFields = []string{"stdout", "stderr", "output", "response"}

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
// Status decodes as before.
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
	rest := &yaml.Node{Kind: yaml.MappingNode, Tag: node.Tag, Line: node.Line, Column: node.Column}
	patterns := map[string][]yaml.Node{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if isExpectPatternField(key.Value) {
			patterns[key.Value] = append(patterns[key.Value], *value)
			continue
		}
		rest.Content = append(rest.Content, key, value)
	}
	if err := rest.Decode(&fresh); err != nil {
		return err
	}
	targets := map[string]*[]string{"stdout": &fresh.Stdout, "stderr": &fresh.Stderr, "output": &fresh.Output, "response": &fresh.Response}
	for key, values := range patterns {
		for i := range values {
			if err := decodeExpectPatterns(&values[i], targets[key]); err != nil {
				return fmt.Errorf("%w: `expect.%s` must be a pattern or a list of patterns", ErrWorkflowControlStepInvalid, key)
			}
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
