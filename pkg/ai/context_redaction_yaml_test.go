package ai

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestRedactSecrets_TagBeforeLineBreak verifies that a YAML tag or anchor on the key's line does
// not stop the quoted value on the next line from being masked.
func TestRedactSecrets_TagBeforeLineBreak(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "tag alone on the key line, quoted value on the next line",
			input:       redactionTestKey + ": !!str\n  \"sentinel-head\n  sentinel-tail\"\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "anchor alone on the key line, single-quoted value on the next line",
			input:       redactionTestKey + ": &pw\n  'sentinel-head\n  sentinel-tail'\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:     "tag with no value keeps the next sibling key",
			input:    redactionTestKey + ": !!null\nregion: us-east-2",
			contains: []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
		},
	})
}

// TestRedactSecrets_TaggedCollection verifies that a tag or anchor before [ or { masks the whole
// collection, and that the tag is not carried into the masked key.
func TestRedactSecrets_TaggedCollection(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "tagged multiline sequence",
			input:       redactionTestKey + ": !!seq [\n  sentinel-one,\n  sentinel-two\n]\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two", "!!seq"},
		},
		{
			name:        "anchored multiline mapping",
			input:       "api_keys: &keys {\n  one: sentinel-one,\n  two: sentinel-two\n}\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two", "&keys"},
		},
		{
			name:        "tag on the key line, collection on the next line",
			input:       redactionTestKey + ": !!seq\n  [sentinel-one,\n  sentinel-two]\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
	})
}

// TestRedactSecrets_BlockScalarBodyQuotes verifies that a quote inside a YAML block scalar body
// does not pair with a quote outside it and hide a later secret collection.
func TestRedactSecrets_BlockScalarBodyQuotes(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "double quote in a literal block body",
			input: "description: |\n  \"draft\napi_keys: [\n  sentinel-one,\n  sentinel-two\n]\n" +
				"note: closing \" quote\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name: "single quote in a folded block body with indicators and a comment",
			input: "vars:\n  description: >-2 # notes\n    it's 'draft\n  api_keys: [\n    sentinel-one\n  ]\n" +
				"  note: closing ' quote\n  region: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
		{
			name:        "multiline quoted secret after a block scalar is still masked",
			input:       "description: |\n  text\n" + redactionTestKey + ": \"sentinel-head token: [x\n  sentinel-tail\"\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
	})
}

// TestRedactSecrets_PlainScalarCommaIsNotFlowSeparator verifies that a comma in a block plain
// scalar does not make a later bracket open a flow collection, so a block secret is masked whole.
func TestRedactSecrets_PlainScalarCommaIsNotFlowSeparator(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "comma and brace in a plain description",
			input:       "description: see, {docs\nvars:\n  \"" + redactionTestKey + "\": 123, \"sentinel-tail\"\n  region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "comma and quote in a plain description",
			input:       "description: see, \"docs\napi_keys: [\n  sentinel-one\n]\nnote: x\" y\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
		{
			name:        "JSON members keep sibling fields",
			input:       "{\"" + redactionTestKey + "\": 123, \"region\": \"us-east-2\", \"list\": [1, {\"token\": 5, \"name\": \"x\"}]}",
			contains:    []string{`"region": "us-east-2"`, `"name": "x"`},
			notContains: []string{": 123", ": 5"},
		},
	})
}

// TestSyntaxScanner_RepeatedQueriesInsideOneQuotedScalar verifies that many queries inside one
// long quoted scalar all report the same scalar, and that scanning moves on past it.
func TestSyntaxScanner_RepeatedQueriesInsideOneQuotedScalar(t *testing.T) {
	body := strings.Repeat(`token": 123, "x `, 200)
	text := "description: '" + body + "'\nregion: us-east-2"
	open := strings.IndexByte(text, '\'')
	closing := strings.LastIndexByte(text, '\'')
	scan := &syntaxScanner{text: text}

	for i := open + 1; i < closing; i += 7 {
		gotOpen, gotClose, inside := scan.quotedAt(i)
		if !assert.True(t, inside, "position %d is inside the scalar", i) {
			return
		}
		assert.Equal(t, open, gotOpen)
		assert.Equal(t, closing, gotClose)
	}
	_, _, inside := scan.quotedAt(strings.Index(text, "region"))
	assert.False(t, inside, "text after the scalar is not quoted")
}
