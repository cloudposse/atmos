package yamlsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func parseDocument(t *testing.T, text string) *yaml.Node {
	t.Helper()
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(text), &document))
	return &document
}

func TestCaptureTagsRoundTripsWithRestoreTags(t *testing.T) {
	text := "bare: !repo-root \"\"\n" +
		"count: 1\n" +
		"labels: !ci.labels [\"a\", \"b c\"]\n" +
		"quoted: '!env X'\n" +
		"tagged: !env \"X\"\n" +
		"typed: !!str \"1\"\n"
	document := parseDocument(t, text)

	tag, ok := CaptureTags(document)
	require.True(t, ok, tag)

	var decoded map[string]any
	require.NoError(t, document.Decode(&decoded))
	tagged, isSource := Decode(decoded["tagged"].(string))
	require.True(t, isSource)
	assert.Equal(t, Source{Tag: "!env", Argument: "X"}, tagged)
	labels, isSource := Decode(decoded["labels"].(string))
	require.True(t, isSource)
	assert.Equal(t, Source{Tag: "!ci.labels", Argument: `["a", "b c"]`, Sequence: true}, labels)
	assert.Equal(t, "!env X", decoded["quoted"], "a quoted string is not a tag")
	assert.Equal(t, "1", decoded["typed"], "a YAML core tag is not a function tag")
	assert.Equal(t, 1, decoded["count"])

	RestoreTags(document)
	out, err := yaml.Marshal(document)
	require.NoError(t, err)
	assert.Equal(t, text, string(out))
}

func TestCaptureTagsKeepsAnchors(t *testing.T) {
	document := parseDocument(t, "a: &x !env \"X\"\nb: *x\n")

	_, ok := CaptureTags(document)
	require.True(t, ok)

	out, err := yaml.Marshal(document)
	require.NoError(t, err)
	var decoded map[string]string
	require.NoError(t, yaml.Unmarshal(out, &decoded), "the alias still resolves")
	assert.Equal(t, decoded["a"], decoded["b"])
	source, isSource := Decode(decoded["b"])
	require.True(t, isSource)
	assert.Equal(t, "!env X", source.Expression())
}

func TestCaptureTagsRejectsTaggedMappings(t *testing.T) {
	tag, ok := CaptureTags(parseDocument(t, "outer:\n  inner: !env {a: 1}\n"))
	assert.False(t, ok)
	assert.Equal(t, "!env", tag)

	tag, ok = CaptureTags(nil)
	assert.True(t, ok)
	assert.Empty(t, tag)
}
