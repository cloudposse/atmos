package yamlsource

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestPublicTagsKeepsWholeSourcesInsideTaggedSequencesAsText(t *testing.T) {
	// An item of a tagged sequence is part of the function's argument: a source in it becomes
	// readable text, never a new tagged node.
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!ci.labels", Style: yaml.FlowStyle, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: marker("!env", "AWS_REGION")},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "plain"},
	}}
	assert.True(t, PublicTags(sequence))
	assert.Equal(t, "!!str", sequence.Content[0].Tag)
	assert.Equal(t, "!env AWS_REGION", sequence.Content[0].Value)

	out, err := yaml.Marshal(sequence)
	require.NoError(t, err)
	var labels []string
	require.NoError(t, yaml.Unmarshal(out, &labels), "the sequence must decode:\n%s", out)
	assert.Equal(t, []string{"!env AWS_REGION", "plain"}, labels, "the item reads as text, as Public's argument does")

	// A whole source outside a function's argument is still restored to its tagged node.
	untagged := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: marker("!env", "AWS_REGION")},
	}}
	assert.True(t, PublicTags(untagged))
	assert.Equal(t, "!env", untagged.Content[0].Tag)
	assert.Equal(t, "AWS_REGION", untagged.Content[0].Value)
}

func TestPublicTagsRepairsAliasesToDroppedEntries(t *testing.T) {
	// The converted key collides with the authored key and is dropped; its value defines the
	// anchor that a later entry refers to.
	saved := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "original", Anchor: "saved"}
	nested := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Anchor: "outer", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "inner"}, saved,
	}}
	document := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "k-" + marker("!env", "KEY")},
		nested,
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "k-!env KEY"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "authored"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "copy"},
		{Kind: yaml.AliasNode, Value: "saved", Alias: saved},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "whole"},
		{Kind: yaml.AliasNode, Value: "outer", Alias: nested},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "again"},
		{Kind: yaml.AliasNode, Value: "outer", Alias: nested},
	}}
	assert.True(t, PublicTags(document))

	out, err := yaml.Marshal(document)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, yaml.Unmarshal(out, &decoded), "the document must not refer to a removed anchor:\n%s", out)
	assert.Equal(t, map[string]any{
		"k-!env KEY": "authored",
		"copy":       "original",
		"whole":      map[string]any{"inner": "original"},
		"again":      map[string]any{"inner": "original"},
	}, decoded)
}

func TestPublicTagsKeepsAliasesToKeptEntries(t *testing.T) {
	// Nothing is dropped, so an alias stays an alias.
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("base: &saved {a: 1}\ncopy: *saved\nv: x\n"), &document))
	document.Content[0].Content[5].Value = marker("!env", "X")
	assert.True(t, PublicTags(&document))
	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	assert.Contains(t, string(out), "*saved")
}

func TestPublicTagsAvoidsKeysTheDecoderSeesAsDuplicates(t *testing.T) {
	// The decoder compares scalar keys by value, whatever their tags.
	tests := map[string]struct {
		document string
		want     map[string]any
	}{
		"two functions with the same argument": {
			document: "? !env KEY\n: a\n? !template KEY\n: b\n",
			want:     map[string]any{"KEY": "a", "!template KEY": "b"},
		},
		"a function and an authored key": {
			document: "? !env KEY\n: a\nKEY: b\n",
			want:     map[string]any{"!env KEY": "a", "KEY": "b"},
		},
		"the readable text is taken too": {
			document: "? !env KEY\n: a\nKEY: b\n'!env KEY': c\n",
			want:     map[string]any{"KEY": "b", "!env KEY": "c"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(test.document), &document))
			assert.True(t, PublicTags(&document), "the document changes")
			out, err := yaml.Marshal(&document)
			require.NoError(t, err)
			var decoded map[string]any
			require.NoError(t, yaml.Unmarshal(out, &decoded), "the document has no duplicate keys:\n%s", out)
			assert.Equal(t, test.want, decoded)
		})
	}

	// A tagged key whose value is free keeps its tag.
	var free yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("? !env KEY\n: a\nother: b\n"), &free))
	assert.False(t, PublicTags(&free))
	assert.Equal(t, "!env", free.Content[0].Content[0].Tag)
}

func TestPublicTagsRepairsAliasesToRecursiveDroppedValues(t *testing.T) {
	// The dropped value refers to itself, so the repaired copy must refer to itself too instead of
	// being copied without end.
	tests := map[string]struct {
		document string
		want     string
	}{
		"one alias": {
			document: "x: &saved [*saved]\nk-!env KEY: authored\ncopy: *saved\n",
			want:     "k-!env KEY: authored\ncopy: &saved [*saved]\n",
		},
		"two aliases": {
			document: "x: &saved [*saved]\nk-!env KEY: authored\ncopy: *saved\nagain: *saved\n",
			want:     "k-!env KEY: authored\ncopy: &saved [*saved]\nagain: &saved-2 [*saved-2]\n",
		},
		"an ancestor reached directly": {
			document: "x: &outer [&inner [*outer, *inner]]\nk-!env KEY: authored\ncopy: *inner\n",
			want:     "k-!env KEY: authored\ncopy: &inner [[*inner], *inner]\n",
		},
		"nested self-reference": {
			document: "x: &saved {inner: [*saved]}\nk-!env KEY: authored\ncopy: *saved\n",
			want:     "k-!env KEY: authored\ncopy: &saved {inner: [*saved]}\n",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(test.document), &document))
			// The first key becomes "k-!env KEY", which the authored key keeps, so its entry is dropped.
			document.Content[0].Content[0].Value = "k-" + marker("!env", "KEY")
			assert.True(t, PublicTags(&document))

			out, err := yaml.Marshal(&document)
			require.NoError(t, err)
			assert.Equal(t, test.want, string(out))
			var reparsed yaml.Node
			require.NoError(t, yaml.Unmarshal(out, &reparsed), "every alias refers to a defined anchor:\n%s", out)
		})
	}
}

func TestPublicTagsGivesRepairedAnchorsUniqueNames(t *testing.T) {
	// "again" refers to the retained &saved; the repaired copy must not take that name, or the
	// alias would resolve to the copy, which is defined later.
	var document yaml.Node
	input := "x: &outer {child: &saved [*saved]}\nk-!env KEY: authored\n" +
		"base: &saved kept\ncopy: *outer\nagain: *saved\n"
	require.NoError(t, yaml.Unmarshal([]byte(input), &document))
	document.Content[0].Content[0].Value = "k-" + marker("!env", "KEY")
	assert.True(t, PublicTags(&document))

	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	want := "k-!env KEY: authored\nbase: &saved kept\ncopy: {child: &saved-2 [*saved-2]}\nagain: *saved\n"
	assert.Equal(t, want, string(out))

	var reparsed yaml.Node
	require.NoError(t, yaml.Unmarshal(out, &reparsed))
	again := reparsed.Content[0].Content[7]
	require.Equal(t, yaml.AliasNode, again.Kind)
	assert.Equal(t, "kept", again.Alias.Value, "the retained alias still refers to the retained anchor")
}

func TestPublicTagsResumesSuffixesWithoutReusingRetainedAnchors(t *testing.T) {
	// The retained &saved-3 must be skipped even though the search for "saved" resumes after the
	// last suffix it gave out, or "again" would resolve to the repaired copy.
	var document yaml.Node
	input := "x: &saved [*saved]\nk-!env KEY: authored\nbase: &saved-3 kept\n" +
		"c1: *saved\nc2: *saved\nc3: *saved\nagain: *saved-3\n"
	require.NoError(t, yaml.Unmarshal([]byte(input), &document))
	document.Content[0].Content[0].Value = "k-" + marker("!env", "KEY")
	assert.True(t, PublicTags(&document))

	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	want := "k-!env KEY: authored\nbase: &saved-3 kept\n" +
		"c1: &saved [*saved]\nc2: &saved-2 [*saved-2]\nc3: &saved-4 [*saved-4]\nagain: *saved-3\n"
	assert.Equal(t, want, string(out))

	var reparsed yaml.Node
	require.NoError(t, yaml.Unmarshal(out, &reparsed))
	again := reparsed.Content[0].Content[11]
	require.Equal(t, yaml.AliasNode, again.Kind)
	assert.Equal(t, "kept", again.Alias.Value, "the retained alias still refers to the retained anchor")
}

func TestPublicTagsNamesManyRepairedCopiesOfOneAnchor(t *testing.T) {
	// Every surviving alias to the dropped recursive value gets its own copy and its own anchor.
	const copies = 10_000
	var input strings.Builder
	input.WriteString("x: &saved [*saved]\nk-!env KEY: authored\n")
	for i := range copies {
		input.WriteString("c" + strconv.Itoa(i) + ": *saved\n")
	}
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(input.String()), &document))
	document.Content[0].Content[0].Value = "k-" + marker("!env", "KEY")
	assert.True(t, PublicTags(&document))

	entries := document.Content[0].Content
	require.Len(t, entries, 2*(copies+1))
	assert.Equal(t, "saved", entries[3].Anchor)
	assert.Equal(t, "saved-2", entries[5].Anchor)
	assert.Equal(t, "saved-"+strconv.Itoa(copies), entries[len(entries)-1].Anchor)
	seen := map[string]bool{}
	for i := 3; i < len(entries); i += 2 {
		anchor := entries[i].Anchor
		require.False(t, seen[anchor], "anchor %q is given out once", anchor)
		seen[anchor] = true
	}
}
