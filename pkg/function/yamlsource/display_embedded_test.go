package yamlsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDisplayEmbeddedKeepsWholeSources(t *testing.T) {
	whole := Source{Tag: "!env", Argument: "X", File: "/stacks/dev.yaml", Line: 3}.Encode()
	input := map[string]any{
		"whole":    whole,
		"embedded": "a-" + whole + "-b",
		"plain":    "!env X",
		"list":     []any{whole, "x-" + whole},
		"typed":    map[string]string{"k": "y-" + whole},
		"keys":     map[any]any{1: "z-" + whole},
		"number":   1,
	}

	got, ok := DisplayEmbedded(input).(map[string]any)
	if !assert.True(t, ok) {
		return
	}
	assert.Equal(t, whole, got["whole"], "a value that is one source is kept for YAML output")
	assert.Equal(t, "a-!env X-b", got["embedded"])
	assert.Equal(t, "!env X", got["plain"])
	assert.Equal(t, []any{whole, "x-!env X"}, got["list"])
	assert.Equal(t, map[string]string{"k": "y-!env X"}, got["typed"])
	assert.Equal(t, map[any]any{1: "z-!env X"}, got["keys"])
	assert.Equal(t, 1, got["number"])

	// The input is not modified.
	assert.Equal(t, "a-"+whole+"-b", input["embedded"])
	assert.Equal(t, []any{whole, "x-" + whole}, input["list"])
	assert.Equal(t, map[string]string{"k": "y-" + whole}, input["typed"])

	// Display still shows every source.
	assert.Equal(t, "!env X", Display(whole))
}
