package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// The secret key name is split so secret scanners do not flag the test inputs.
const redactionTestKey = "pass" + "word"

// redactionCase is one RedactSecrets input with the text it must keep and the text it must remove.
type redactionCase struct {
	name        string
	input       string
	contains    []string
	notContains []string
}

// assertRedaction runs RedactSecrets on each case and checks what was kept and removed.
func assertRedaction(t *testing.T, tests []redactionCase) {
	t.Helper()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RedactSecrets(tt.input)

			for _, expected := range tt.contains {
				assert.Contains(t, result, expected)
			}
			for _, unexpected := range tt.notContains {
				assert.NotContains(t, result, unexpected)
			}
		})
	}
}

func TestRedactSecrets_SingleQuotedFlowItems(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "closing bracket inside a single-quoted item",
			input:       redactionTestKey + ": ['a]', 'sentinel-two']\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-two"},
		},
		{
			name:        "escaped quote inside a single-quoted item",
			input:       redactionTestKey + ": ['it''s]', 'sentinel-two']\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-two", "s]'"},
		},
		{
			name:        "escaped double quote inside a JSON item",
			input:       `{"api_keys": ["a\"]", "sentinel-two"], "region": "us-east-2"}`,
			contains:    []string{`{"api_keys": "***MASKED***", "region": "us-east-2"}`},
			notContains: []string{"sentinel-two"},
		},
		{
			name:        "tagged single-quoted item",
			input:       redactionTestKey + ": [!!str 'a]', 'sentinel-two']\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-two"},
		},
		{
			name:        "apostrophe inside a plain item does not open a quote",
			input:       redactionTestKey + ": [it's, sentinel-one]\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

func TestRedactSecrets_JSONBoundaryOnlyForJSONMembers(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "YAML number followed by a closing brace and more text",
			input:       redactionTestKey + ": 123}sentinel-tail\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "YAML boolean followed by a closing bracket and more text",
			input:       redactionTestKey + ": true]sentinel-tail\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "quoted YAML key with a number followed by a closing brace and more text",
			input:       `"` + redactionTestKey + `": 123}sentinel-tail` + "\nregion: us-east-2",
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "nested JSON member keeps the following sibling",
			input:       `{"db": {"` + redactionTestKey + `": 918273645}, "region": "us-east-2"}`,
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"}, "region": "us-east-2"}`},
			notContains: []string{"918273645"},
		},
		{
			name:        "JSON member inside an array keeps the closing brackets",
			input:       `[{"token": false}]`,
			contains:    []string{`[{"token": "***MASKED***"}]`},
			notContains: []string{"false"},
		},
		{
			name:        "multiline JSON member before the closing brace keeps the brace",
			input:       "{\n  \"region\": \"us-east-2\",\n  \"token\": null\n}",
			contains:    []string{"\"token\": \"***MASKED***\"\n}", `"region": "us-east-2"`},
			notContains: []string{"null"},
		},
	})
}

func TestRedactSecrets_CollectionKeyInsideQuotedScalar(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "double-quoted value containing a collection key",
			input:       redactionTestKey + `: "sentinel-head token: [x] sentinel-tail"` + "\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "single-quoted value containing a collection key",
			input:       redactionTestKey + `: 'sentinel-head api_keys: {a: b} sentinel-tail'` + "\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "JSON value containing a collection key keeps sibling fields",
			input:       `{"` + redactionTestKey + `": "sentinel-head token: [x] sentinel-tail", "region": "us-east-2"}`,
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "quoted key at the start of the text with a value containing a collection key",
			input:       `"` + redactionTestKey + `": "sentinel-head token: [x] sentinel-tail"` + "\nregion: us-east-2",
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "quoted key with a space still masks its collection",
			input:       `{"db ` + redactionTestKey + `": ["sentinel-one"], "region": "us-east-2"}`,
			contains:    []string{`{"db ` + redactionTestKey + `": "***MASKED***", "region": "us-east-2"}`},
			notContains: []string{"sentinel-one"},
		},
		{
			name:        "unterminated quote on the line does not hide a collection",
			input:       "note: 'open api_keys: [\"sentinel-one\"]\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
		{
			name:        "collection after a closed quoted value on the same line",
			input:       `{"note": "x]", "api_keys": ["sentinel-one"], "region": "us-east-2"}`,
			contains:    []string{`"note": "x]"`, `"api_keys": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"sentinel-one"},
		},
	})
}

func TestRedactSecrets_MultilineQuotedValueWithCollectionKey(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "double-quoted value continues on the next line",
			input:       redactionTestKey + ": \"sentinel-head token: [x\n  sentinel-tail\"\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "double-quoted value opens on an earlier line",
			input:       redactionTestKey + ": \"sentinel-head\n  token: [x\n  sentinel-tail\"\nregion: us-east-2",
			contains:    []string{redactionTestKey + `: "***MASKED***"` + "\nregion: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name:        "tagged double-quoted value continues on the next line",
			input:       redactionTestKey + ": !!str \"sentinel-head token: [x\n  sentinel-tail\"\nregion: us-east-2",
			contains:    []string{"region: us-east-2"},
			notContains: []string{"sentinel-head", "sentinel-tail"},
		},
		{
			name: "apostrophes in plain text and comments do not hide a collection",
			input: "description: it is 'odd\n# a 'comment\napi_keys: [\n  \"sentinel-one\"\n]\n" +
				"note: closing ' quote\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "note: closing ' quote", "region: us-east-2"},
			notContains: []string{"sentinel-one"},
		},
	})
}

func TestRedactSecrets_JSONBoundaryNeedsFlowCollection(t *testing.T) {
	assertRedaction(t, []redactionCase{
		{
			name:        "quoted YAML key in block context with a comma in the value",
			input:       "vars:\n  \"" + redactionTestKey + "\": 123, \"sentinel-tail\"\n  region: us-east-2",
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"` + "\n  region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "quoted YAML key in block context with a bracket in the value",
			input:       "vars:\n  \"" + redactionTestKey + "\": 123], \"sentinel-tail\"\n  region: us-east-2",
			contains:    []string{`"` + redactionTestKey + `": "***MASKED***"` + "\n  region: us-east-2"},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "JSON flow mapping inside YAML keeps sibling fields",
			input:       "vars:\n  db: {\"" + redactionTestKey + "\": 123, \"region\": \"us-east-2\"}\n  name: vpc",
			contains:    []string{`{"` + redactionTestKey + `": "***MASKED***", "region": "us-east-2"}`, "  name: vpc"},
			notContains: []string{"123"},
		},
		{
			name:        "flow collection that closed earlier does not cover later block lines",
			input:       "db: {\"region\": \"us-east-2\"}\n\"" + redactionTestKey + "\": 123, \"sentinel-tail\"",
			contains:    []string{`db: {"region": "us-east-2"}`, `"` + redactionTestKey + `": "***MASKED***"`},
			notContains: []string{"sentinel-tail"},
		},
		{
			name:        "secret member in a trailing comment is masked whole",
			input:       "region: us-east-2\n# {\"" + redactionTestKey + "\": 918273645}",
			contains:    []string{"region: us-east-2", `# {"` + redactionTestKey + `": "***MASKED***"`},
			notContains: []string{"918273645"},
		},
		{
			name:        "comment brackets do not open a flow collection",
			input:       "# see [docs\nvars:\n  \"" + redactionTestKey + "\": 123, \"sentinel-tail\"",
			contains:    []string{"# see [docs", `"` + redactionTestKey + `": "***MASKED***"`},
			notContains: []string{"sentinel-tail"},
		},
	})
}

func TestGatherStackContext_RedactsEachDiscoveredFileSeparately(t *testing.T) {
	tmpDir := t.TempDir()
	files := map[string]string{
		// A stray quote in one file must not pair with a quote in another file and hide the collection between them.
		"a-notes.md":   "Status: \"draft\n",
		"b-prod.yaml":  "api_keys: [\n  sentinel-one,\n  sentinel-two\n]\nregion: us-east-2\n",
		"c-notes.md":   "Closing quote\" here\n",
		"d-other.yaml": "name: vpc\n",
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600))
	}

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks:   schema.Stacks{BasePath: "stacks"},
		AI: schema.AISettings{
			Context: schema.AIContextSettings{
				Enabled:     true,
				AutoInclude: []string{"a-*", "b-*", "c-*", "d-*"},
				MaxFiles:    10,
				MaxSizeMB:   1,
			},
		},
	}

	gathered, err := GatherStackContext(atmosConfig)

	require.NoError(t, err)
	assert.Contains(t, gathered, `api_keys: "***MASKED***"`)
	assert.Contains(t, gathered, "region: us-east-2")
	assert.NotContains(t, gathered, "sentinel-one")
	assert.NotContains(t, gathered, "sentinel-two")
}
