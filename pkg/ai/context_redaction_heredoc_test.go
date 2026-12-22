package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// The secret collection key is split so secret scanners do not flag the test inputs.
const heredocTestCollectionKey = "api_" + "keys"

// TestRedactSecrets_HeredocLookalikeInYAML verifies that a YAML plain scalar that begins with <<
// does not hide the keys after it: YAML has no heredocs, so text that only looks like a heredoc
// body is still searched for secret keys.
func TestRedactSecrets_HeredocLookalikeInYAML(t *testing.T) {
	collection := heredocTestCollectionKey + ": [\n  sentinel-one,\n  sentinel-two\n]\n"
	assertRedaction(t, []redactionCase{
		{
			name:        "unterminated plain scalar",
			input:       "note: <<EOT\n" + collection + "region: us-east-2",
			contains:    []string{heredocTestCollectionKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "plain scalar with a later terminator line",
			input:       "note: <<EOT\n" + collection + "EOT\nregion: us-east-2",
			contains:    []string{heredocTestCollectionKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "sequence item",
			input:       "notes:\n  - <<EOT\n" + collection + "region: us-east-2",
			contains:    []string{heredocTestCollectionKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
	})
}

// TestRedactSecrets_KeyInsideHeredocBody verifies that key-like text inside a genuine HCL heredoc
// body is still masked, so a heredoc can never hide a secret.
func TestRedactSecrets_KeyInsideHeredocBody(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "top-level attribute",
			input: "note = <<EOT\n" + heredocTestCollectionKey + ": [\n  sentinel-one,\n  sentinel-two\n]\nEOT\n" +
				"region = \"us-east-2\"",
			contains:    []string{`region = "us-east-2"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name: "object element",
			input: "settings = {\n  note = <<EOT\n" + heredocTestCollectionKey + ": [sentinel-one, sentinel-two]\nEOT\n}\n" +
				"region = \"us-east-2\"",
			contains:    []string{`region = "us-east-2"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
	})
}

func TestGatherStackContext_HeredocLookalikeInYAML(t *testing.T) {
	tmpDir := t.TempDir()
	stack := "note: <<EOT\n" + heredocTestCollectionKey + ": [\n  sentinel-one,\n  sentinel-two\n]\nregion: us-east-2\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "prod.yaml"), []byte(stack), 0o600))

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks:   schema.Stacks{BasePath: "stacks"},
		AI: schema.AISettings{
			Context: schema.AIContextSettings{
				Enabled:     true,
				AutoInclude: []string{"*.yaml"},
				MaxFiles:    10,
				MaxSizeMB:   1,
			},
		},
	}

	gathered, err := GatherStackContext(atmosConfig)

	require.NoError(t, err)
	assert.Contains(t, gathered, heredocTestCollectionKey+`: "***MASKED***"`)
	assert.Contains(t, gathered, "region: us-east-2")
	assert.NotContains(t, gathered, "sentinel-one")
	assert.NotContains(t, gathered, "sentinel-two")
}
