package yamlsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestShowEmbeddedRewritesSourcesInText(t *testing.T) {
	inner := Source{Tag: "!env", Argument: "X", File: "/stacks/dev.yaml", Line: 2}.Encode()
	data := map[string]any{
		"embedded": "a-" + inner + "-b",
		"nested":   "c-" + Source{Tag: "!template", Argument: "d-" + inner}.Encode(),
		"tagged":   inner,
		"plain":    "!env X",
		"folded":   &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.FoldedStyle, Value: "e-" + inner},
		"list":     []any{"f-" + inner, 1},
	}
	var node yaml.Node
	require.NoError(t, node.Encode(data))

	RestoreTags(&node)
	ShowEmbedded(&node)
	out, err := yaml.Marshal(&node)
	require.NoError(t, err)
	assert.Equal(t, "embedded: a-!env X-b\n"+
		"folded: e-!env X\n"+
		"list:\n    - f-!env X\n    - 1\n"+
		"nested: c-!template d-!env X\n"+
		"plain: '!env X'\n"+
		"tagged: !env \"X\"\n", string(out))

	ShowEmbedded(nil)
}

func TestShowEmbeddedKeepsTextWithoutSources(t *testing.T) {
	node := yaml.Node{Kind: yaml.ScalarNode, Style: yaml.FoldedStyle, Value: "long text"}
	ShowEmbedded(&node)
	assert.Equal(t, "long text", node.Value)
	assert.Equal(t, yaml.FoldedStyle, node.Style, "a value without sources keeps its style")
}
