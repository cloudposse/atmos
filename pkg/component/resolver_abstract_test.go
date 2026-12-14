package component

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// abstractComponent returns a stack component section marked abstract that points at the given folder.
func abstractComponent(folder string) map[string]any {
	return map[string]any{
		"metadata": map[string]any{
			"type":      "abstract",
			"component": folder,
		},
	}
}

// TestFindComponentMatches_AbstractComponents verifies that path-based resolution offers only
// deployable components when the folder is also referenced by abstract base components.
func TestFindComponentMatches_AbstractComponents(t *testing.T) {
	tests := []struct {
		name       string
		components map[string]any
		expected   []string
	}{
		{
			name: "abstract base is not a candidate next to a concrete component",
			components: map[string]any{
				"vpc/defaults": abstractComponent("vpc"),
				"vpc":          map[string]any{"vars": map[string]any{"name": "vpc"}},
			},
			expected: []string{"vpc"},
		},
		{
			name: "abstract direct key is not a candidate next to a concrete alias",
			components: map[string]any{
				"vpc":     abstractComponent("vpc"),
				"vpc-dev": map[string]any{"metadata": map[string]any{"component": "vpc"}},
			},
			expected: []string{"vpc-dev"},
		},
		{
			name: "several concrete components stay ambiguous",
			components: map[string]any{
				"vpc/defaults": abstractComponent("vpc"),
				"vpc-a":        map[string]any{"metadata": map[string]any{"component": "vpc"}},
				"vpc-b":        map[string]any{"component": "vpc"},
			},
			expected: []string{"vpc-a", "vpc-b"},
		},
		{
			name: "only abstract components still resolve so they can be inspected",
			components: map[string]any{
				"vpc/defaults": abstractComponent("vpc"),
			},
			expected: []string{"vpc/defaults"},
		},
		{
			name: "empty direct key section is a candidate",
			components: map[string]any{
				"vpc/defaults": abstractComponent("vpc"),
				"vpc":          nil,
			},
			expected: []string{"vpc"},
		},
		{
			name: "non-abstract metadata type is a candidate",
			components: map[string]any{
				"vpc/defaults": abstractComponent("vpc"),
				"vpc":          map[string]any{"metadata": map[string]any{"type": "real"}},
			},
			expected: []string{"vpc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := findComponentMatches(tt.components, "vpc")
			require.Len(t, matches, len(tt.expected))
			assert.Equal(t, tt.expected, matches)
		})
	}
}

// TestHandleComponentMatches_AbstractBaseIsNotAmbiguous verifies that an abstract base component
// sharing the folder of a concrete component no longer makes the path ambiguous.
func TestHandleComponentMatches_AbstractBaseIsNotAmbiguous(t *testing.T) {
	components := map[string]any{
		"vpc/defaults": abstractComponent("vpc"),
		"vpc":          map[string]any{},
	}

	resolved, err := handleComponentMatches(findComponentMatches(components, "vpc"), "vpc", "dev", "terraform")
	require.NoError(t, err)
	assert.Equal(t, "vpc", resolved)
}
