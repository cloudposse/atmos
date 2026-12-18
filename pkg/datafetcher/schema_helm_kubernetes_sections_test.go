package datafetcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHelmKubernetesHelmfileSectionSchemas checks that both stack manifest schemas accept the
// type-level and component-level sections the stack processor applies to native Helm, Kubernetes,
// and Helmfile components, and reject the sections it does not apply.
func TestHelmKubernetesHelmfileSectionSchemas(t *testing.T) {
	schemaPaths := []string{
		filepath.Join("schema", "atmos", "manifest", "1.0.json"),
		filepath.Join("schema", "stacks", "stack-config", "1.0.json"),
	}

	valid := []struct {
		name     string
		manifest map[string]any
	}{
		{
			name: "type-level helm create_namespace",
			manifest: map[string]any{
				"helm": map[string]any{"create_namespace": false},
			},
		},
		{
			name: "bare helm values at every level",
			manifest: map[string]any{
				"helm": map[string]any{
					"values":    nil,
					"overrides": map[string]any{"values": nil},
				},
				"components": map[string]any{
					"helm": map[string]any{
						"demo": map[string]any{
							"chart":     "demo",
							"values":    nil,
							"overrides": map[string]any{"values": nil},
						},
					},
				},
			},
		},
		{
			name: "type-level kubernetes command dependencies source provision validate",
			manifest: map[string]any{
				"kubernetes": map[string]any{
					"command":      "kubectl",
					"auth":         map[string]any{},
					"dependencies": map[string]any{},
					"source":       map[string]any{"uri": "github.com/cloudposse/atmos"},
					"provision":    map[string]any{},
					"validate":     false,
				},
			},
		},
		{
			name: "component-level kubernetes overrides",
			manifest: map[string]any{
				"components": map[string]any{
					"kubernetes": map[string]any{
						"app": map[string]any{
							"overrides": map[string]any{
								"vars":     map[string]any{"replicas": 2},
								"env":      map[string]any{"KUBECONFIG": "/tmp/kubeconfig"},
								"settings": map[string]any{"enabled": true},
								"command":  "kubectl",
								"hooks":    map[string]any{},
							},
						},
					},
				},
			},
		},
		{
			name: "helmfile overrides without terraform-only sections",
			manifest: map[string]any{
				"helmfile": map[string]any{
					"overrides": map[string]any{
						"vars":     map[string]any{"replicas": 2},
						"env":      map[string]any{"HELM_DEBUG": "true"},
						"settings": map[string]any{"enabled": true},
						"command":  "helmfile",
					},
				},
			},
		},
	}

	invalid := []struct {
		name     string
		field    string
		manifest map[string]any
	}{
		{
			name:  "type-level helm create_namespace wrong type",
			field: "helm.create_namespace",
			manifest: map[string]any{
				"helm": map[string]any{"create_namespace": "yes"},
			},
		},
		{
			name:  "helm values list",
			field: "helm.values",
			manifest: map[string]any{
				"helm": map[string]any{"values": []any{"a"}},
			},
		},
		{
			name:  "type-level kubernetes unknown key",
			field: "kubernetes",
			manifest: map[string]any{
				"kubernetes": map[string]any{"chart": "demo"},
			},
		},
		{
			name:  "kubernetes overrides with helm values",
			field: "components.kubernetes.app.overrides",
			manifest: map[string]any{
				"components": map[string]any{
					"kubernetes": map[string]any{
						"app": map[string]any{
							"overrides": map[string]any{"values": map[string]any{}},
						},
					},
				},
			},
		},
		{
			name:  "helmfile overrides providers",
			field: "helmfile.overrides",
			manifest: map[string]any{
				"helmfile": map[string]any{
					"overrides": map[string]any{"providers": map[string]any{"aws": map[string]any{}}},
				},
			},
		},
		{
			name:  "helmfile overrides required_version",
			field: "helmfile.overrides",
			manifest: map[string]any{
				"helmfile": map[string]any{
					"overrides": map[string]any{"required_version": ">= 1.0"},
				},
			},
		},
	}

	for _, schemaPath := range schemaPaths {
		t.Run(schemaPath, func(t *testing.T) {
			schemaData, err := os.ReadFile(schemaPath)
			require.NoError(t, err)

			for _, tt := range valid {
				t.Run(tt.name, func(t *testing.T) {
					result := validateHelmManifest(t, schemaData, tt.manifest)
					assert.True(t, result.Valid(), "valid manifest was rejected: %v", result.Errors())
				})
			}

			for _, tt := range invalid {
				t.Run(tt.name, func(t *testing.T) {
					result := validateHelmManifest(t, schemaData, tt.manifest)
					require.False(t, result.Valid(), "invalid manifest was accepted")
					fields := make([]string, 0, len(result.Errors()))
					for _, validationErr := range result.Errors() {
						fields = append(fields, validationErr.Field())
					}
					assert.Contains(t, fields, tt.field, "rejection did not cite the expected field: %v", result.Errors())
				})
			}
		})
	}
}
