package atmos

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestRegisterTools_NoAllowList_RegistersEverything(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	atmosConfig := &schema.AtmosConfiguration{}

	err := RegisterTools(registry, atmosConfig, nil)

	require.NoError(t, err)
	assert.Positive(t, registry.Count())
	_, err = registry.Get("atmos_list_stacks")
	assert.NoError(t, err, "atmos_list_stacks should be registered when no allow-list is configured")
	_, err = registry.Get("write_component_file")
	assert.NoError(t, err, "write_component_file should be registered when no allow-list is configured")
}

func TestRegisterTools_WithAllowList_FiltersRegistration(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Tools: schema.AIToolSettings{
				Allowed: []string{"atmos_list_stacks", "atmos_describe_*"},
			},
		},
	}

	err := RegisterTools(registry, atmosConfig, nil)

	require.NoError(t, err)
	assert.Equal(t, registry.Count(), len(registry.List()))

	_, err = registry.Get("atmos_list_stacks")
	assert.NoError(t, err, "atmos_list_stacks matches the allow-list exactly")

	_, err = registry.Get("atmos_describe_component")
	assert.NoError(t, err, "atmos_describe_component matches the atmos_describe_* wildcard")

	_, err = registry.Get("write_component_file")
	assert.Error(t, err, "write_component_file is not in the allow-list and must not be registered")

	const prefix = "atmos_describe_"
	for _, tool := range registry.List() {
		matched := tool.Name() == "atmos_list_stacks" || (len(tool.Name()) >= len(prefix) && tool.Name()[:len(prefix)] == prefix)
		assert.True(t, matched, "registered tool %q must match the allow-list", tool.Name())
	}
}

func TestRegisterTools_EmptyAllowList_TreatedAsUnset(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Tools: schema.AIToolSettings{
				Allowed: []string{},
			},
		},
	}

	err := RegisterTools(registry, atmosConfig, nil)

	require.NoError(t, err)
	_, err = registry.Get("write_component_file")
	assert.NoError(t, err, "an empty (unset) allow-list must not filter out any tools")
}

func TestIsToolAllowed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		allowed  []string
		toolName string
		expected bool
	}{
		{"no allow-list allows anything", nil, "any_tool", true},
		{"empty allow-list allows anything", []string{}, "any_tool", true},
		{"exact match allowed", []string{"list_stacks"}, "list_stacks", true},
		{"exact match not allowed", []string{"list_stacks"}, "write_component_file", false},
		{"wildcard match allowed", []string{"describe_*"}, "describe_component", true},
		{"wildcard match not allowed", []string{"describe_*"}, "list_stacks", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			atmosConfig := &schema.AtmosConfiguration{
				AI: schema.AISettings{
					Tools: schema.AIToolSettings{Allowed: tt.allowed},
				},
			}
			assert.Equal(t, tt.expected, isToolAllowed(atmosConfig, tt.toolName))
		})
	}
}

func TestRegisterReadOnlyTools_OnlyToolsWithoutApproval(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	require.NoError(t, RegisterReadOnlyTools(registry, &schema.AtmosConfiguration{}))

	require.Positive(t, registry.Count())
	for _, tool := range registry.List() {
		assert.False(t, tool.RequiresPermission(), "tool %q needs approval and must not be registered", tool.Name())
		assert.False(t, tool.IsRestricted(), "tool %q is restricted and must not be registered", tool.Name())
	}

	for _, name := range []string{"atmos_list_stacks", "atmos_describe_component", "read_component_file", "read_stack_file", "read_file", "search_files"} {
		_, err := registry.Get(name)
		assert.NoError(t, err, "read-only tool %q should be registered", name)
	}
	for _, name := range []string{"execute_bash_command", "execute_atmos_command", "write_component_file", "write_stack_file", "edit_file", "web_search", "atmos_config_set", "atmos_toolchain_add", "atmos_vendor_diff", "atmos_vendor_check_updates", "atmos_version_track_status", "atmos_list_findings", "atmos_describe_finding", "atmos_analyze_finding", "atmos_compliance_report", "atmos_auth_whoami", "atmos_describe_dependents", "get_template_context", "describe_affected", "atmos_secret_list", "atmos_validate_file", "atmos_validate_schema", "atmos_validate_stacks", "atmos_validate_component"} {
		_, err := registry.Get(name)
		assert.Error(t, err, "tool %q writes, executes, or reaches the network and must not be registered", name)
	}
}

func TestRegisterReadOnlyTools_HonorsAllowList(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{Tools: schema.AIToolSettings{Allowed: []string{"atmos_list_stacks", "execute_bash_command"}}},
	}
	require.NoError(t, RegisterReadOnlyTools(registry, atmosConfig))

	require.Equal(t, 1, registry.Count(), "only the allowed read-only tool is registered")
	_, err := registry.Get("atmos_list_stacks")
	assert.NoError(t, err)
	_, err = registry.Get("execute_bash_command")
	assert.Error(t, err, "an allowed tool that needs approval is still left out")
}

func TestRegisterTools_StillRegistersWriteTools(t *testing.T) {
	t.Parallel()

	registry := tools.NewRegistry()
	require.NoError(t, RegisterTools(registry, &schema.AtmosConfiguration{}, nil))

	readOnly := tools.NewRegistry()
	require.NoError(t, RegisterReadOnlyTools(readOnly, &schema.AtmosConfiguration{}))

	assert.Greater(t, registry.Count(), readOnly.Count())
	_, err := registry.Get("execute_bash_command")
	assert.NoError(t, err)
}
