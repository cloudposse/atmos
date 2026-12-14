package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
)

var errTestComponentInvalid = errors.New("component is invalid")

// TestCheckStackComponents verifies which components the stack-level provider check visits,
// the order of the reported messages, and that components whose checked fields still hold
// templates or YAML functions are skipped.
func TestCheckStackComponents(t *testing.T) {
	stacksMap := map[string]any{
		"deploy/prod": map[string]any{
			cfg.ComponentsSectionName: map[string]any{
				cfg.HelmComponentType: map[string]any{
					"bad": map[string]any{"chart": "x", "release": map[string]any{"bad": true}},
				},
			},
		},
		"deploy/dev": map[string]any{
			cfg.ComponentsSectionName: map[string]any{
				cfg.HelmComponentType: map[string]any{
					"ok":         map[string]any{"chart": "x"},
					"bad":        map[string]any{"chart": "x", "release": map[string]any{"bad": true}},
					"templated":  map[string]any{"chart": "x", "release": map[string]any{"bad": true, "timeout": "{{ .vars.timeout }}"}},
					"yaml-func":  map[string]any{"chart": "x", "release": map[string]any{"bad": true, "timeout": "!env HELM_TIMEOUT"}},
					"not-a-map":  "ignored",
					"vars-templ": map[string]any{"chart": "x", "vars": map[string]any{"a": "{{ .x }}"}, "release": map[string]any{"bad": true}},
				},
				cfg.KubernetesComponentType: map[string]any{
					"manifests": map[string]any{"provider": "helm"},
				},
				cfg.TerraformComponentType: map[string]any{
					"vpc": map[string]any{"bad": true},
				},
			},
		},
		"no-components": map[string]any{"vars": map[string]any{}},
		"not-a-map":     "ignored",
	}

	var visited []string
	validate := func(componentType string, section map[string]any) error {
		visited = append(visited, componentType)
		if release, ok := section["release"].(map[string]any); ok && release["bad"] == true {
			return errTestComponentInvalid
		}
		if section["provider"] == "helm" {
			return errTestComponentInvalid
		}
		return nil
	}

	messages := checkStackComponents(stacksMap, validate)

	require.Equal(t, []string{
		"invalid helm component 'bad' in the stack manifest 'deploy/dev': component is invalid",
		"invalid helm component 'vars-templ' in the stack manifest 'deploy/dev': component is invalid",
		"invalid kubernetes component 'manifests' in the stack manifest 'deploy/dev': component is invalid",
		"invalid helm component 'bad' in the stack manifest 'deploy/prod': component is invalid",
	}, messages)
	assert.NotContains(t, visited, cfg.TerraformComponentType, "only helm and kubernetes components are checked")
}

// TestCheckStackComponentsNoFindings verifies that valid components produce no messages.
func TestCheckStackComponentsNoFindings(t *testing.T) {
	stacksMap := map[string]any{
		"dev": map[string]any{
			cfg.ComponentsSectionName: map[string]any{
				cfg.HelmComponentType: map[string]any{"ok": map[string]any{"chart": "x"}},
			},
		},
	}
	messages := checkStackComponents(stacksMap, func(string, map[string]any) error { return nil })
	assert.Empty(t, messages)
}

// TestValidateWithRegisteredProviderUnknownType verifies that a type without a registered
// provider is not checked.
func TestValidateWithRegisteredProviderUnknownType(t *testing.T) {
	assert.NoError(t, validateWithRegisteredProvider("no-such-component-type", map[string]any{"anything": true}))
}

// TestHasUnresolvedValue covers the template and YAML function detection.
func TestHasUnresolvedValue(t *testing.T) {
	assert.True(t, hasUnresolvedValue("{{ .vars.x }}"))
	assert.True(t, hasUnresolvedValue(" !env X"))
	assert.True(t, hasUnresolvedValue([]any{"a", map[string]any{"b": "!terraform.output x y"}}))
	assert.False(t, hasUnresolvedValue("watcher"))
	assert.False(t, hasUnresolvedValue([]any{"a", map[string]any{"b": true}}))
	assert.False(t, hasUnresolvedValue(42))
}
