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
			// The quote starts the body line, so it would open a quoted scalar that hides the
			// collection if the folded header with indicators and a comment were not recognized.
			name: "single quote in a folded block body with indicators and a comment",
			input: "vars:\n  description: >-2 # notes\n    'draft text\n  api_keys: [\n    sentinel-one\n  ]\n" +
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

// TestRedactSecrets_CommentInSecretCollection verifies that a closing bracket in a comment inside a
// secret collection does not end the collection early and leave the later items unmasked.
func TestRedactSecrets_CommentInSecretCollection(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "bracket in a comment between items",
			input:       "api_keys: [\n  sentinel-one, # old list ]\n  sentinel-two\n]\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "hash inside a word is not a comment",
			input:       "api_keys: [sentinel#one, sentinel-two]\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel#one", "sentinel-two"},
		},
	})
}

// TestRedactSecrets_EmptySecretKeyKeepsNextField verifies that a secret key with no value does not
// mask the sibling field on the next line, while an indented value below the key is still masked.
func TestRedactSecrets_EmptySecretKeyKeepsNextField(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:     "empty value followed by a sibling key",
			input:    "vars:\n  " + redactionTestKey + ":\n  region: us-east-2",
			contains: []string{"region: us-east-2"},
		},
		{
			name:        "indented quoted value on the next line",
			input:       "vars:\n  " + redactionTestKey + ":\n    \"sentinel-value\"\n  region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-value"},
		},
	})
}

// TestRedactSecrets_TaggedBlockScalar verifies that a tag or anchor before a block scalar indicator
// does not leave the scalar body unmasked, and that the next sibling field is kept.
func TestRedactSecrets_TaggedBlockScalar(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "tag before a literal block",
			input:       redactionTestKey + ": !!str |\n  sentinel-body\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-body"},
		},
		{
			name:        "anchor and tag before a folded block",
			input:       "vars:\n  " + redactionTestKey + ": &pw !!str >-\n    sentinel-body\n  region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-body"},
		},
	})
}

// TestRedactSecrets_KeyInsideBlockScalarBody verifies that a key-like string in a block scalar body
// is not treated as a secret collection, so an unclosed example bracket does not mask the rest of
// the text, and a real secret collection after the block is still masked.
func TestRedactSecrets_KeyInsideBlockScalarBody(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "unclosed example collection in a literal block",
			input: "description: |\n  example: api_keys: [\nname: kept-sibling\napi_keys: [\n  sentinel-one\n]\n" +
				"region: us-east-2",
			contains:    []string{"name: kept-sibling", `api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

// TestRedactSecrets_LongBracketRunInPlainScalar verifies masking after a long run of brackets in a
// block plain scalar. The scanner walks such a run once, so this stays fast as the run grows.
func TestRedactSecrets_LongBracketRunInPlainScalar(t *testing.T) {
	run := strings.Repeat("[", 200_000)
	input := "description: x" + run + "\napi_keys: [\n  sentinel-one\n]\nregion: us-east-2"

	result := RedactSecrets(input)

	assert.Contains(t, result, `api_keys: "***MASKED***"`)
	assert.Contains(t, result, "region: us-east-2")
	assert.NotContains(t, result, "sentinel-one")
}

// TestRedactSecrets_DashInPlainScalarIsNotIndicator verifies that a - inside a plain scalar does
// not let the following quote open a quoted scalar that hides a later secret collection.
func TestRedactSecrets_DashInPlainScalarIsNotIndicator(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "quote after a dash in a plain description",
			input: "note: see - \"x\n" + redactionTestKey + ": [\n  sentinel-one,\n  sentinel-two\n]\n" +
				"other: \"y\"",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, `other: "y"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "quoted item after a real sequence indicator stays one scalar",
			input:       "items:\n  - \"token: [x\"\n" + redactionTestKey + ": [sentinel-one]\nregion: us-east-2",
			contains:    []string{"\n" + redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

// TestRedactSecrets_CollectionExampleInComment verifies that an unclosed collection example in a
// comment is not treated as a secret collection, so the fields after it are kept.
func TestRedactSecrets_CollectionExampleInComment(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "unclosed example in a comment",
			input:       "# example: api_keys: [\nname: kept-sibling\napi_keys: [\n  sentinel-one\n]\nregion: us-east-2",
			contains:    []string{"name: kept-sibling", "\napi_keys: \"***MASKED***\"\nregion: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

// TestRedactSecrets_PlainScalarContinuation verifies that a secret written as a multiline plain
// scalar is masked through its continuation lines, and that the next sibling field is kept.
func TestRedactSecrets_PlainScalarContinuation(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "continuation lines indented under the key",
			input:       "vars:\n  " + redactionTestKey + ": sentinel-head\n    sentinel-tail\n\n  region: us-east-2",
			contains:    []string{"  " + redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "anchor before a multiline plain value",
			input:       redactionTestKey + ": &pw sentinel-head\n  sentinel-tail\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "tag and anchor before a multiline plain value",
			input:       "vars:\n  " + redactionTestKey + ": !!str &pw sentinel-head\n    sentinel-tail\n  region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "single-line plain value keeps the sibling",
			input:       "vars:\n  " + redactionTestKey + ": sentinel-value\n  region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-value"},
		},
	})
}

// TestRedactSecrets_FlowMappingPlainValue verifies that a plain secret value in a YAML flow
// mapping is masked up to the flow boundary, so the sibling fields and the closing brace are kept.
func TestRedactSecrets_FlowMappingPlainValue(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "sibling after the secret",
			input:       "db: {" + redactionTestKey + ": sentinel-value, region: us-east-2}",
			contains:    []string{redactionTestKey + `: "***MASKED***", region: us-east-2}`},
			notContains: []string{"sentinel-value"},
		},
		{
			name:        "secret last in the mapping",
			input:       "db: {region: us-east-2, " + redactionTestKey + ": sentinel-value}\nname: kept",
			contains:    []string{"region: us-east-2", redactionTestKey + `: "***MASKED***"}`, "name: kept"},
			notContains: []string{"sentinel-value"},
		},
	})
}

// TestRedactSecrets_CommentInBlockCollection verifies that a standalone comment at the key's
// indentation does not end a secret block collection, and that a comment before the next sibling
// field does not pull that field into the masked value.
func TestRedactSecrets_CommentInBlockCollection(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "comment between items",
			input:       "api_keys:\n  - sentinel-one\n# rotated monthly\n  - sentinel-two\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "comment before the next sibling",
			input:       "api_keys:\n  - sentinel-one\n# about the region\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "# about the region", "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

// TestRedactSecrets_LongTagChainBeforeBracketRun verifies masking after a long run of tag-like words
// followed by a run of brackets in a plain scalar. The scanner classifies the chain once, so this
// stays fast as both runs grow.
func TestRedactSecrets_LongTagChainBeforeBracketRun(t *testing.T) {
	chain := strings.Repeat("!t ", 20_000) + "!" + strings.Repeat("[", 20_000)
	input := "description: x " + chain + "\napi_keys: [\n  sentinel-one\n]\nregion: us-east-2"

	result := RedactSecrets(input)

	assert.Contains(t, result, `api_keys: "***MASKED***"`)
	assert.Contains(t, result, "region: us-east-2")
	assert.NotContains(t, result, "sentinel-one")
}

// TestRedactSecrets_KeyLikeLineInsideQuotedSecret verifies that a key-like line inside a multiline
// quoted secret is not masked as its own key, which would split the quoted secret and leave its
// tail unmasked.
func TestRedactSecrets_KeyLikeLineInsideQuotedSecret(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "plain token line inside a double-quoted password",
			input: redactionTestKey + ": \"sentinel-head\n  token: note\n    inner-body\n  sentinel-tail\"\n" +
				"region: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "inner-body", "sentinel-tail"},
		},
		{
			name:        "block-scalar-like line inside a single-quoted password",
			input:       redactionTestKey + ": 'sentinel-head\n  secret: |\n    inner-body\n  sentinel-tail'\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "inner-body", "sentinel-tail"},
		},
	})
}

// TestRedactSecrets_QuoteInHeredocBody verifies that a quote inside an HCL heredoc body does not
// pair with a quote after the heredoc and hide a later secret heredoc from the multiline pass.
func TestRedactSecrets_QuoteInHeredocBody(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name: "quote at the start of a heredoc body line",
			input: "note = <<EOT\n\"draft\nEOT\n" + redactionTestKey + " = <<EOT\nsentinel-body\nEOT\n" +
				"region = \"us-east-2\"",
			contains:    []string{`region = "us-east-2"`},
			notContains: []string{"sentinel-body"},
		},
		{
			name: "heredocs inside an HCL object",
			input: "settings = {\n  note = <<EOT\n\"draft\nEOT\n  " + redactionTestKey + " = <<EOT\nsentinel-body\nEOT\n}\n" +
				"region = \"us-east-2\"",
			contains:    []string{`region = "us-east-2"`},
			notContains: []string{"sentinel-body"},
		},
		{
			name:        "indented heredoc terminator",
			input:       "note = <<-EOT\n  \"draft\n  EOT\n" + redactionTestKey + " = <<-EOT\n  sentinel-body\n  EOT\nregion = \"us-east-2\"",
			contains:    []string{`region = "us-east-2"`},
			notContains: []string{"sentinel-body"},
		},
	})
}
