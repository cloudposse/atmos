package yq

import (
	"strings"

	yaml "gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/perf"
)

// IsScalarString checks if the yq result appears to be a simple scalar string value
// that should not be parsed as YAML. This handles edge cases where the YAML parser
// would misinterpret the string (e.g., strings ending with colons).
func IsScalarString(s string) bool {
	defer perf.Track(nil, "yq.IsScalarString")()

	// Handle strings starting with # (comments would be stripped by YAML parser).
	if strings.HasPrefix(s, "#") && !strings.Contains(s, "\n") {
		return true
	}
	// Empty strings should go through YAML parsing which converts them to nil.
	// This is the expected behavior for YQ default value expressions.
	if s == "" {
		return false
	}
	// Check for YAML flow syntax (maps or arrays).
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return false
	}
	// Check for multi-line content (could be a YAML document).
	if strings.Contains(s, "\n") {
		return false
	}
	// Single-line strings ending with colons that don't have ": " pattern
	// are likely scalar values (like ARNs) that would be misinterpreted as maps.
	if strings.HasSuffix(s, ":") {
		if !strings.Contains(s, ": ") {
			return true
		}
	}
	return false
}

// isYAMLNullValue checks if a YAML node represents a null value.
func isYAMLNullValue(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && (node.Value == "" || node.Tag == "!!null")
}

// keyMatchesOriginalWithColon checks if the key plus trailing colon(s) matches the original string.
// Only single (:) and double (::) colon suffixes are handled, as real-world values like AWS ARNs
// use at most :: as a separator. Triple or more colons are not matched intentionally.
func keyMatchesOriginalWithColon(key, original string) bool {
	return key+":" == original || key+"::" == original
}

// IsMisinterpretedScalar checks if the YAML parser has misinterpreted a scalar string as a map.
// This happens when a string ends with colons (e.g., "value:" or "value::") which YAML
// interprets as a map key with a null value.
func IsMisinterpretedScalar(node *yaml.Node, originalResult string) bool {
	defer perf.Track(nil, "yq.IsMisinterpretedScalar")()

	// Navigate to document content if this is a document node.
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	// Only check mapping nodes with exactly one key-value pair.
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 {
		return false
	}
	keyNode := node.Content[0]
	valueNode := node.Content[1]
	// Check if this is a misinterpreted scalar: null value and key matches original with colon.
	if !isYAMLNullValue(valueNode) || keyNode.Kind != yaml.ScalarNode {
		return false
	}
	return keyMatchesOriginalWithColon(keyNode.Value, originalResult)
}

// ProcessYAMLNode walks a YAML node tree and adjusts the style of scalar
// string nodes that start with `#` so they round-trip without YAML
// re-interpreting them as comments.
//
// The perf.Track defer is on this entry point only; the recursive worker
// (processYAMLNodeInner) deliberately omits it to avoid inflating the
// metric across every tree node — see processCustomTags /
// processCustomTagsInner for the same pattern.
func ProcessYAMLNode(node *yaml.Node) {
	defer perf.Track(nil, "yq.ProcessYAMLNode")()
	processYAMLNodeInner(node)
}

// processYAMLNodeInner is the recursive worker for ProcessYAMLNode. No
// perf.Track here; the outer call wraps the whole walk with one tracked
// frame.
func processYAMLNodeInner(node *yaml.Node) {
	if node == nil {
		return
	}

	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && strings.HasPrefix(node.Value, "#") {
		node.Style = yaml.SingleQuotedStyle
	}

	for _, child := range node.Content {
		processYAMLNodeInner(child)
	}
}
