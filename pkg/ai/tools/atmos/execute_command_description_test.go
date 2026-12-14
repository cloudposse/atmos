package atmos

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecuteAtmosCommandTool_DescriptionNamesRealTools checks that every tool the description
// points the model to ("use <tool>") is a tool Atmos actually registers.
func TestExecuteAtmosCommandTool_DescriptionNamesRealTools(t *testing.T) {
	t.Parallel()

	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	registered := map[string]bool{}
	for _, tool := range append(coreToolList(atmosConfig), writeAndExecutionToolList(atmosConfig)...) {
		registered[tool.Name()] = true
	}

	description := NewExecuteAtmosCommandTool(atmosConfig).Description()
	matches := regexp.MustCompile(`\(use ([a-z_]+)\)`).FindAllStringSubmatch(description, -1)
	require.NotEmpty(t, matches, "description should point to dedicated tools")

	for _, match := range matches {
		assert.True(t, registered[match[1]], "description names unknown tool %q", match[1])
	}
}
