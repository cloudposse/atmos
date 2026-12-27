package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
)

// describeStacksWorkspace runs one Terraform component through the describe stacks processor
// and returns the workspace it reports for the component in the given stack.
func describeStacksWorkspace(t *testing.T, stack, component string, componentSection map[string]any) string {
	t.Helper()

	p := newMinimalProcessor()
	allTypeComponents := map[string]any{component: componentSection}

	err := p.processComponentEntry(
		stack, "", cfg.TerraformSectionName,
		component, componentSection, allTypeComponents,
		processComponentTypeOpts{buildWorkspace: true},
	)
	require.NoError(t, err)

	stackMap, ok := p.finalStacksMap[stack].(map[string]any)
	require.True(t, ok, "stack %q missing from the describe stacks result", stack)
	components, ok := stackMap[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok)
	terraform, ok := components[cfg.TerraformSectionName].(map[string]any)
	require.True(t, ok)
	entry, ok := terraform[component].(map[string]any)
	require.True(t, ok, "component %q missing from stack %q", component, stack)
	workspace, ok := entry[cfg.WorkspaceSectionName].(string)
	require.True(t, ok, "component %q has no workspace", component)
	return workspace
}

// TestDescribeStacks_WorkspaceMatchesDescribeComponent verifies that describe stacks reports the
// same Terraform workspace that describe component and terraform commands select: a component
// whose metadata.component names a different component gets `<stack>-<component>`.
func TestDescribeStacks_WorkspaceMatchesDescribeComponent(t *testing.T) {
	tests := []struct {
		name             string
		component        string
		componentSection map[string]any
		expected         string
	}{
		{
			name:      "plain component uses the stack name",
			component: "vpc",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
			},
			expected: "dev",
		},
		{
			name:      "derived component appends its own name",
			component: "vpc-blue",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
				cfg.MetadataSectionName: map[string]any{
					cfg.ComponentSectionName: "vpc",
				},
			},
			expected: "dev-vpc-blue",
		},
		{
			name:      "base component path in a subfolder",
			component: "vpc",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "prod/vpc",
				cfg.MetadataSectionName: map[string]any{
					cfg.ComponentSectionName: "prod/vpc",
				},
			},
			expected: "dev-vpc",
		},
		{
			name:      "metadata.component naming the component itself uses the stack name",
			component: "vpc",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
				cfg.MetadataSectionName: map[string]any{
					cfg.ComponentSectionName: "vpc",
				},
			},
			expected: "dev",
		},
		{
			name:      "metadata.terraform_workspace overrides the derived name",
			component: "vpc-blue",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
				cfg.MetadataSectionName: map[string]any{
					cfg.ComponentSectionName: "vpc",
					"terraform_workspace":    "custom-blue",
				},
			},
			expected: "custom-blue",
		},
		{
			name:      "metadata.terraform_workspace_pattern sees the derived component",
			component: "vpc-blue",
			componentSection: map[string]any{
				cfg.ComponentSectionName: "vpc",
				cfg.MetadataSectionName: map[string]any{
					cfg.ComponentSectionName:      "vpc",
					"terraform_workspace_pattern": "{component}-{base-component}",
				},
			},
			expected: "vpc-blue-vpc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, describeStacksWorkspace(t, "dev", tt.component, tt.componentSection))
		})
	}
}
