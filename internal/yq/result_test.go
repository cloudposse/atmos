package yq

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	yaml "gopkg.in/yaml.v3"
)

// TestIsScalarString tests the IsScalarString helper function.
func TestIsScalarString(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{
			name:     "string starting with hash",
			input:    "#value",
			expected: true,
		},
		{
			name:     "string starting with hash with newline",
			input:    "#value\nmore",
			expected: false,
		},
		{
			name:     "empty string",
			input:    "",
			expected: false, // Empty strings should go through YAML parsing which converts them to nil.
		},
		{
			name:     "string ending with single colon",
			input:    "value:",
			expected: true,
		},
		{
			name:     "string ending with double colon",
			input:    "value::",
			expected: true,
		},
		{
			name:     "ARN ending with double colon",
			input:    "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
			expected: true,
		},
		{
			name:     "ARN ending with single colon",
			input:    "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret:",
			expected: true,
		},
		{
			name:     "string with colon space pattern",
			input:    "key: value:",
			expected: false,
		},
		{
			name:     "JSON object",
			input:    `{"key": "value"}`,
			expected: false,
		},
		{
			name:     "JSON array",
			input:    `["a", "b"]`,
			expected: false,
		},
		{
			name:     "multiline string",
			input:    "line1\nline2",
			expected: false,
		},
		{
			name:     "regular string no colon",
			input:    "regular-value",
			expected: false,
		},
		{
			name:     "string with colon in middle",
			input:    "key:value",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsScalarString(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestProcessYAMLNode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected yaml.Style
	}{
		{
			name:     "string starting with hash",
			input:    "#value",
			expected: yaml.SingleQuotedStyle,
		},
		{
			name:     "regular string",
			input:    "regular",
			expected: 0, // Default style
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a node with the test input
			node := &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: tt.input,
			}

			// Process the node
			ProcessYAMLNode(node)

			// Check if the style was set correctly
			assert.Equal(t, tt.expected, node.Style)
		})
	}

	t.Run("complex nested structure", func(t *testing.T) {
		// Create a more complex document with multiple levels of nesting
		doc := &yaml.Node{
			Kind: yaml.DocumentNode,
			Content: []*yaml.Node{
				{
					Kind: yaml.MappingNode,
					Content: []*yaml.Node{
						{
							Kind:  yaml.ScalarNode,
							Tag:   "!!str",
							Value: "key1",
						},
						{
							Kind:  yaml.ScalarNode,
							Tag:   "!!str",
							Value: "#value1",
						},
						{
							Kind:  yaml.ScalarNode,
							Tag:   "!!str",
							Value: "key2",
						},
						{
							Kind: yaml.MappingNode,
							Content: []*yaml.Node{
								{
									Kind:  yaml.ScalarNode,
									Tag:   "!!str",
									Value: "nested_key",
								},
								{
									Kind:  yaml.ScalarNode,
									Tag:   "!!str",
									Value: "#nested_value",
								},
							},
						},
						{
							Kind:  yaml.ScalarNode,
							Tag:   "!!str",
							Value: "key3",
						},
						{
							Kind: yaml.SequenceNode,
							Content: []*yaml.Node{
								{
									Kind:  yaml.ScalarNode,
									Tag:   "!!str",
									Value: "#list_item1",
								},
								{
									Kind:  yaml.ScalarNode,
									Tag:   "!!str",
									Value: "regular_item",
								},
							},
						},
					},
				},
			},
		}

		// Process the document
		ProcessYAMLNode(doc)

		// Check if the style was set correctly for all hash values
		assert.Equal(t, yaml.SingleQuotedStyle, doc.Content[0].Content[1].Style, "First level hash value should have single quoted style")
		assert.Equal(t, yaml.SingleQuotedStyle, doc.Content[0].Content[3].Content[1].Style, "Nested hash value should have single quoted style")
		assert.Equal(t, yaml.SingleQuotedStyle, doc.Content[0].Content[5].Content[0].Style, "List hash value should have single quoted style")

		// Check that regular values were not changed
		assert.Equal(t, yaml.Style(0), doc.Content[0].Content[5].Content[1].Style, "Regular list item should not have style changed")
	})

	t.Run("nil node", func(t *testing.T) {
		// This should not panic
		ProcessYAMLNode(nil)
	})
}

// TestIsMisinterpretedScalar tests the IsMisinterpretedScalar helper function.
func TestIsMisinterpretedScalar(t *testing.T) {
	tests := []struct {
		name           string
		yamlContent    string
		originalResult string
		expected       bool
	}{
		{
			name:           "single colon suffix misinterpreted",
			yamlContent:    "value:\n",
			originalResult: "value:",
			expected:       true,
		},
		{
			name:           "double colon suffix misinterpreted",
			yamlContent:    "value:\n",
			originalResult: "value::",
			expected:       true,
		},
		{
			name:           "ARN with double colon",
			yamlContent:    "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password:\n",
			originalResult: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
			expected:       true,
		},
		{
			name:           "regular map not misinterpreted",
			yamlContent:    "key: value\n",
			originalResult: "key: value",
			expected:       false,
		},
		{
			name:           "scalar value not misinterpreted",
			yamlContent:    "simple-value\n",
			originalResult: "simple-value",
			expected:       false,
		},
		{
			name:           "multi-key map not misinterpreted",
			yamlContent:    "key1: value1\nkey2: value2\n",
			originalResult: "key1: value1\nkey2: value2",
			expected:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var node yaml.Node
			err := yaml.Unmarshal([]byte(tt.yamlContent), &node)
			require.NoError(t, err)

			result := IsMisinterpretedScalar(&node, tt.originalResult)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestIsYAMLNullValue tests the isYAMLNullValue helper function.
func TestIsYAMLNullValue(t *testing.T) {
	tests := []struct {
		name     string
		node     *yaml.Node
		expected bool
	}{
		{
			name: "null tag",
			node: &yaml.Node{
				Kind: yaml.ScalarNode,
				Tag:  "!!null",
			},
			expected: true,
		},
		{
			name: "empty value scalar",
			node: &yaml.Node{
				Kind:  yaml.ScalarNode,
				Value: "",
			},
			expected: true,
		},
		{
			name: "non-empty scalar",
			node: &yaml.Node{
				Kind:  yaml.ScalarNode,
				Value: "value",
			},
			expected: false,
		},
		{
			name: "mapping node",
			node: &yaml.Node{
				Kind: yaml.MappingNode,
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isYAMLNullValue(tt.node)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestKeyMatchesOriginalWithColon tests the keyMatchesOriginalWithColon helper function.
func TestKeyMatchesOriginalWithColon(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		original string
		expected bool
	}{
		{
			name:     "single colon match",
			key:      "value",
			original: "value:",
			expected: true,
		},
		{
			name:     "double colon match",
			key:      "value",
			original: "value::",
			expected: true,
		},
		{
			name:     "no match - no colon",
			key:      "value",
			original: "value",
			expected: false,
		},
		{
			name:     "no match - triple colon",
			key:      "value",
			original: "value:::",
			expected: false,
		},
		{
			name:     "ARN single colon",
			key:      "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret",
			original: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret:",
			expected: true,
		},
		{
			name:     "ARN double colon",
			key:      "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password",
			original: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := keyMatchesOriginalWithColon(tt.key, tt.original)
			assert.Equal(t, tt.expected, result)
		})
	}
}
