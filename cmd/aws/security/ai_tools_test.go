package security

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// securityToolsConfig builds a configuration with the given tool settings and a temp base path.
func securityToolsConfig(t *testing.T, settings *schema.AIToolSettings) *schema.AtmosConfiguration {
	t.Helper()
	settings.Enabled = true
	return &schema.AtmosConfiguration{
		BasePath: filepath.Join(t.TempDir(), "base"),
		AI:       schema.AISettings{Enabled: true, Tools: *settings},
	}
}

func TestInitReadOnlyTools_OffersOnlyReadOnlyTools(t *testing.T) {
	registry, executor := initReadOnlyTools(securityToolsConfig(t, &schema.AIToolSettings{}))
	require.NotNil(t, registry)
	require.NotNil(t, executor)

	offered := executor.ListTools()
	require.Positive(t, len(offered))
	for _, tool := range offered {
		assert.False(t, tool.RequiresPermission(), "tool %q needs approval and must not be offered", tool.Name())
	}
	for _, name := range []string{"execute_bash_command", "execute_atmos_command", "write_component_file", "write_stack_file", "edit_file"} {
		_, err := registry.Get(name)
		assert.Error(t, err, "tool %q must not be offered to the security analysis model", name)
	}
	_, err := registry.Get("atmos_describe_component")
	assert.NoError(t, err, "read-only tools stay available")
}

func TestInitReadOnlyTools_BlockedToolIsRefused(t *testing.T) {
	_, executor := initReadOnlyTools(securityToolsConfig(t, &schema.AIToolSettings{Blocked: []string{"atmos_list_stacks"}}))
	require.NotNil(t, executor)

	_, err := executor.Execute(context.Background(), "atmos_list_stacks", nil)

	require.ErrorIs(t, err, errUtils.ErrAIToolBlocked)
}

func TestInitReadOnlyTools_RestrictedToolIsRefusedWithoutPrompting(t *testing.T) {
	_, executor := initReadOnlyTools(securityToolsConfig(t, &schema.AIToolSettings{Mode: "allow", Restricted: []string{"atmos_list_stacks"}}))
	require.NotNil(t, executor)

	_, err := executor.Execute(context.Background(), "atmos_list_stacks", nil)

	require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
}

func TestInitReadOnlyTools_InvalidModeDisablesTools(t *testing.T) {
	registry, executor := initReadOnlyTools(securityToolsConfig(t, &schema.AIToolSettings{Mode: "sometimes"}))

	assert.Nil(t, registry)
	assert.Nil(t, executor)
}
