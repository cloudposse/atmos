package starlark

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutomationLoadAttributeSyntax(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`output = module.load("lib.star").value`,
		"output = 42\nloader = module.load",
		`output = module.load("lib.star").value # trailing .load comment`,
		`output = module . load ("lib.star").value`,
		"output = (module. # comment mentioning .load\n load(\"lib.star\").value)",
		"output = module.\\\nload(\"lib.star\").value",
		"label = \"é\"; output = module.load(\"lib.star\").value",
		"# CRLF\r\noutput = module.load(\"lib.star\").value\r\n",
		"# CR\routput = module.load(\"lib.star\").value\r",
		"loader = module.load\noutput = loader(\"lib.star\").value",
		`alias = module
output = alias.load("lib.star").value`,
		`custom = struct(**{"load": lambda: 42, "Load": lambda: 7})
output = custom.load() + custom.Load() - 7`,
	} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			result, err := runSource(t, source, WithReadFile(func(string) ([]byte, error) {
				return []byte("value = 42"), nil
			}))
			require.NoError(t, err)
			assert.Equal(t, "42", result.Value)
		})
	}
}

func TestAutomationLoadAttributeError(t *testing.T) {
	t.Parallel()
	_, err := runSource(t, "value = module.load\nvalue(1)")
	require.ErrorContains(t, err, "module.load")
	assert.Contains(t, errorDetails(err), "test.star:2:")
	assert.NotContains(t, errorDetails(err), "module.Load")
}

func TestAutomationLoadAttributeRejectsOtherReservedUses(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"load = 1", "def load(): pass", "module.if(True)", `module.\x load`, "module.load \\"} {
		_, err := runSource(t, source)
		require.Error(t, err)
	}
}
