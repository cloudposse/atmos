package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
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

	messages := checkStackComponents(stacksMap, validate, nil)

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
	messages := checkStackComponents(stacksMap, func(string, map[string]any) error { return nil }, nil)
	assert.Empty(t, messages)
}

// TestValidateWithRegisteredProviderUnknownType verifies that a type without a registered
// provider is not checked.
func TestValidateWithRegisteredProviderUnknownType(t *testing.T) {
	assert.NoError(t, validateWithRegisteredProvider("no-such-component-type", map[string]any{"anything": true}))
}

// TestHasUnresolvedValue covers the template and YAML function detection.
func TestHasUnresolvedValue(t *testing.T) {
	def := delimiters.Default()
	assert.True(t, hasUnresolvedValue("{{ .vars.x }}", def))
	assert.True(t, hasUnresolvedValue(" !env X", def))
	assert.True(t, hasUnresolvedValue([]any{"a", map[string]any{"b": "!terraform.output x y"}}, def))
	assert.False(t, hasUnresolvedValue("watcher", def))
	assert.False(t, hasUnresolvedValue([]any{"a", map[string]any{"b": true}}, def))
	assert.False(t, hasUnresolvedValue(42, def))

	custom := delimiters.Delimiters{Left: "[[", Right: "]]"}
	assert.True(t, hasUnresolvedValue("[[ .vars.x ]]", custom))
	assert.False(t, hasUnresolvedValue("{{ .vars.x }}", custom))
}

// TestCheckStackComponentsCustomDelimiters verifies that values templated with the configured
// or the stack-level delimiters are skipped, and that a stack-level pair overrides the configured one.
func TestCheckStackComponentsCustomDelimiters(t *testing.T) {
	release := map[string]any{"bad": true, "timeout": "[[ .vars.timeout ]]"}
	stacksMap := map[string]any{
		"dev": map[string]any{
			cfg.ComponentsSectionName: map[string]any{
				cfg.HelmComponentType: map[string]any{
					"configured": map[string]any{"chart": "x", "release": release},
					"stack-level": map[string]any{
						"chart":   "x",
						"release": map[string]any{"bad": true, "timeout": "<% .vars.timeout %>"},
						"settings": map[string]any{"templates": map[string]any{"settings": map[string]any{
							"delimiters": []any{"<%", "%>"},
						}}},
					},
					"overridden": map[string]any{
						"chart":   "x",
						"release": release,
						"settings": map[string]any{"templates": map[string]any{"settings": map[string]any{
							"delimiters": []any{"<%", "%>"},
						}}},
					},
				},
			},
		},
	}
	validate := func(_ string, section map[string]any) error {
		if r, ok := section["release"].(map[string]any); ok && r["bad"] == true {
			return errTestComponentInvalid
		}
		return nil
	}

	messages := checkStackComponents(stacksMap, validate, []string{"[[", "]]"})

	require.Equal(t, []string{
		"invalid helm component 'overridden' in the stack manifest 'dev': component is invalid",
	}, messages)
}
