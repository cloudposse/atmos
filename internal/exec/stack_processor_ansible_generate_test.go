package exec

import (
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAnsibleComponentGenerate(t *testing.T) {
	files := map[string]any{"hosts.ini": "localhost"}
	component := map[string]any{"generate": files, "vars": map[string]any{"enabled": true}}
	stack := map[string]any{"components": map[string]any{"ansible": map[string]any{"demo": component}}, "generate": map[string]any{"terraform.tf": "terraform {}"}}
	result, _, err := ProcessStackConfig(&schema.AtmosConfiguration{}, "/test/stacks", "/test/terraform", "/test/helmfile", "/test/packer", "/test/ansible",
		"ansible-component-generate.yaml", stack, false, false, "", map[string]map[string][]string{}, map[string]map[string]any{}, false)
	require.NoError(t, err)
	components := result[cfg.ComponentsSectionName].(map[string]any)
	demo := components[cfg.AnsibleComponentType].(map[string]any)["demo"].(map[string]any)
	require.Equal(t, files, demo[cfg.GenerateSectionName], "component generate lost during assembly")
}
