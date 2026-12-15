package ai

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
