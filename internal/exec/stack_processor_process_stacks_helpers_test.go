package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestProcessComponent(t *testing.T) {
	tests := []struct {
		name              string
		opts              ComponentProcessorOptions
		expectedError     string
		expectedVars      map[string]any
		expectedSettings  map[string]any
		expectedEnv       map[string]any
		expectedLocals    map[string]any
		expectedMetadata  map[string]any
		expectedCommand   string
		expectedProviders map[string]any
		expectedHooks     map[string]any
		expectedAuth      map[string]any
	}{
		{
			name: "terraform component with all sections",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"region": "us-east-1",
					},
					cfg.SettingsSectionName: map[string]any{
						"enabled": true,
					},
					cfg.EnvSectionName: map[string]any{
						"ENV": "dev",
					},
					cfg.ProvidersSectionName: map[string]any{
						"aws": map[string]any{
							"region": "us-east-1",
						},
					},
					cfg.HooksSectionName: map[string]any{
						"before": []string{"echo test"},
					},
					cfg.AuthSectionName: map[string]any{
						"oidc": map[string]any{
							"enabled": true,
						},
					},
					cfg.MetadataSectionName: map[string]any{
						"type": "real",
					},
					cfg.CommandSectionName:     "tofu",
					cfg.BackendTypeSectionName: "s3",
					cfg.BackendSectionName: map[string]any{
						"s3": map[string]any{
							"bucket": "test-bucket",
						},
					},
					cfg.RemoteStateBackendTypeSectionName: "s3",
					cfg.RemoteStateBackendSectionName: map[string]any{
						"s3": map[string]any{
							"bucket": "test-state-bucket",
						},
					},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"region": "us-east-1",
			},
			expectedSettings: map[string]any{
				"enabled": true,
			},
			expectedEnv: map[string]any{
				"ENV": "dev",
			},
			expectedProviders: map[string]any{
				"aws": map[string]any{
					"region": "us-east-1",
				},
			},
			expectedHooks: map[string]any{
				"before": []string{"echo test"},
			},
			expectedAuth: map[string]any{
				"oidc": map[string]any{
					"enabled": true,
				},
			},
			expectedMetadata: map[string]any{
				"type": "real",
			},
			expectedCommand: "tofu",
		},
		{
			name: "terraform component with locals",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"region": "us-east-1",
					},
					cfg.LocalsSectionName: map[string]any{
						"environment": "dev",
						"team":        "platform",
					},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"region": "us-east-1",
			},
			expectedLocals: map[string]any{
				"environment": "dev",
				"team":        "platform",
			},
		},
		{
			name: "invalid locals section type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.LocalsSectionName: "invalid-not-a-map",
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component locals section",
		},
		{
			name: "helmfile component without terraform-specific sections",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.HelmfileComponentType,
				Component:     "app",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"namespace": "default",
					},
					cfg.SettingsSectionName: map[string]any{
						"enabled": true,
					},
					cfg.EnvSectionName: map[string]any{
						"KUBECONFIG": "/path/to/config",
					},
					cfg.MetadataSectionName: map[string]any{
						"type": "real",
					},
					cfg.CommandSectionName: "helmfile",
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"namespace": "default",
			},
			expectedSettings: map[string]any{
				"enabled": true,
			},
			expectedEnv: map[string]any{
				"KUBECONFIG": "/path/to/config",
			},
			expectedMetadata: map[string]any{
				"type": "real",
			},
			expectedCommand: "helmfile",
		},
		{
			name: "packer component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.PackerComponentType,
				Component:     "ami",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"ami_name": "test-ami",
					},
					cfg.SettingsSectionName: map[string]any{
						"enabled": true,
					},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"ami_name": "test-ami",
			},
			expectedSettings: map[string]any{
				"enabled": true,
			},
		},
		{
			name: "component with overrides",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"region": "us-east-1",
					},
					cfg.OverridesSectionName: map[string]any{
						cfg.VarsSectionName: map[string]any{
							"region": "us-west-2",
						},
						cfg.SettingsSectionName: map[string]any{
							"override": true,
						},
						cfg.CommandSectionName: "tofu",
					},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"region": "us-east-1",
			},
		},
		{
			name: "component with inheritance",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.ComponentSectionName: "base-vpc",
					cfg.VarsSectionName: map[string]any{
						"region": "us-east-1",
					},
				},
				AllComponentsMap: map[string]any{
					"base-vpc": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"cidr": "10.0.0.0/16",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"region": "us-east-1",
			},
		},
		{
			name: "invalid vars section",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: "invalid-not-a-map",
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component vars section",
		},
		{
			name: "invalid settings section",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.SettingsSectionName: []string{"invalid"},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component settings section",
		},
		{
			name: "terraform component with invalid spacelift settings",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.SettingsSectionName: map[string]any{
						"spacelift": "invalid-not-a-map",
					},
				},
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedError: "invalid spacelift settings section",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := processComponent(&tt.opts)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, result)

			if tt.expectedVars != nil {
				assert.Equal(t, tt.expectedVars, result.ComponentVars)
			}

			if tt.expectedSettings != nil {
				assert.Equal(t, tt.expectedSettings, result.ComponentSettings)
			}

			if tt.expectedEnv != nil {
				assert.Equal(t, tt.expectedEnv, result.ComponentEnv)
			}

			if tt.expectedLocals != nil {
				assert.Equal(t, tt.expectedLocals, result.ComponentLocals)
			}

			if tt.expectedMetadata != nil {
				assert.Equal(t, tt.expectedMetadata, result.ComponentMetadata)
			}

			if tt.expectedCommand != "" {
				assert.Equal(t, tt.expectedCommand, result.ComponentCommand)
			}

			if tt.expectedProviders != nil {
				assert.Equal(t, tt.expectedProviders, result.ComponentProviders)
			}

			if tt.expectedHooks != nil {
				assert.Equal(t, tt.expectedHooks, result.ComponentHooks)
			}

			if tt.expectedAuth != nil {
				assert.Equal(t, tt.expectedAuth, result.ComponentAuth)
			}
		})
	}
}

func TestExtractComponentSections(t *testing.T) {
	tests := []struct {
		name              string
		opts              ComponentProcessorOptions
		expectedError     string
		expectedVars      map[string]any
		expectedSettings  map[string]any
		expectedEnv       map[string]any
		expectedAuth      map[string]any
		expectedProviders map[string]any
		expectedHooks     map[string]any
		expectedBackend   map[string]any
	}{
		{
			name: "extract all sections for terraform component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"region": "us-east-1",
					},
					cfg.SettingsSectionName: map[string]any{
						"enabled": true,
					},
					cfg.EnvSectionName: map[string]any{
						"AWS_REGION": "us-east-1",
					},
					cfg.AuthSectionName: map[string]any{
						"oidc": map[string]any{
							"enabled": true,
						},
					},
					cfg.ProvidersSectionName: map[string]any{
						"aws": map[string]any{
							"region": "us-east-1",
						},
					},
					cfg.HooksSectionName: map[string]any{
						"before": []any{"echo before"},
					},
					cfg.BackendSectionName: map[string]any{
						"bucket": "test-bucket",
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"region": "us-east-1",
			},
			expectedSettings: map[string]any{
				"enabled": true,
			},
			expectedEnv: map[string]any{
				"AWS_REGION": "us-east-1",
			},
			expectedAuth: map[string]any{
				"oidc": map[string]any{
					"enabled": true,
				},
			},
			expectedProviders: map[string]any{
				"aws": map[string]any{
					"region": "us-east-1",
				},
			},
			expectedHooks: map[string]any{
				"before": []any{"echo before"},
			},
			expectedBackend: map[string]any{
				"bucket": "test-bucket",
			},
		},
		{
			name: "extract sections for helmfile component without terraform-specific sections",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.HelmfileComponentType,
				Component:     "app",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: map[string]any{
						"namespace": "default",
					},
					cfg.AuthSectionName: map[string]any{
						"oidc": map[string]any{
							"enabled": true,
						},
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedVars: map[string]any{
				"namespace": "default",
			},
			expectedAuth: map[string]any{
				"oidc": map[string]any{
					"enabled": true,
				},
			},
		},
		{
			name: "invalid vars section type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.VarsSectionName: "invalid-string",
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component vars section",
		},
		{
			name: "invalid auth section type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.AuthSectionName: "invalid-string",
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component auth section",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &ComponentProcessorResult{
				ComponentVars:     make(map[string]any),
				ComponentSettings: make(map[string]any),
				ComponentEnv:      make(map[string]any),
			}

			err := extractComponentSections(&tt.opts, result)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			if tt.expectedVars != nil {
				assert.Equal(t, tt.expectedVars, result.ComponentVars)
			}

			if tt.expectedSettings != nil {
				assert.Equal(t, tt.expectedSettings, result.ComponentSettings)
			}

			if tt.expectedEnv != nil {
				assert.Equal(t, tt.expectedEnv, result.ComponentEnv)
			}

			if tt.expectedAuth != nil {
				assert.Equal(t, tt.expectedAuth, result.ComponentAuth)
			}

			if tt.expectedProviders != nil {
				assert.Equal(t, tt.expectedProviders, result.ComponentProviders)
			}

			if tt.expectedHooks != nil {
				assert.Equal(t, tt.expectedHooks, result.ComponentHooks)
			}

			if tt.expectedBackend != nil {
				assert.Equal(t, tt.expectedBackend, result.ComponentBackendSection)
			}
		})
	}
}

// TestExtractComponentSections_Retry covers the retry extraction branch added by the
// component-retry feature: a valid retry map populates ComponentRetry verbatim (decoding
// happens later, after deep-merge), and a non-map value produces a precise per-component
// error so misconfiguration is caught at extraction time rather than at execution.
func TestExtractComponentSections_Retry(t *testing.T) {
	t.Run("valid-retry-map-populates-result", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.RetrySectionName: map[string]any{
					"max_attempts": 3,
					"conditions":   []any{"/Bad Gateway/"},
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		require.NotNil(t, result.ComponentRetry)
		assert.Equal(t, 3, result.ComponentRetry["max_attempts"])
	})

	t.Run("absent-retry-leaves-result-nil", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap:  map[string]any{},
			AtmosConfig:   &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		assert.Nil(t, result.ComponentRetry, "no retry key = nil result, never an empty map")
	})

	t.Run("non-map-retry-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.RetrySectionName: "not a map",
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := extractComponentSections(&opts, result)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "components.terraform.vpc.retry")
	})
}

// TestExtractComponentSections_Flags covers the terraform-only `flags:` section
// extraction, mirroring TestExtractComponentSections_Retry's style: a valid map
// populates ComponentFlags, an absent section defaults to an empty map (matching the
// analogous generate-section behavior, not retry's nil-on-absent), a non-map errors, and
// non-terraform component types never populate ComponentFlags at all.
func TestExtractComponentSections_Flags(t *testing.T) {
	t.Run("valid-flags-map-populates-result", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.FlagsSectionName: map[string]any{
					"lock_timeout": "5m",
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		require.NotNil(t, result.ComponentFlags)
		assert.Equal(t, "5m", result.ComponentFlags["lock_timeout"])
	})

	t.Run("absent-flags-section-defaults-to-empty-map", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap:  map[string]any{},
			AtmosConfig:   &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		assert.Empty(t, result.ComponentFlags)
	})

	t.Run("non-map-flags-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.FlagsSectionName: "not a map",
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := extractComponentSections(&opts, result)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentFlags)
		assert.Contains(t, err.Error(), "components.terraform.vpc.flags")
	})

	t.Run("non-terraform-component-type-ignores-flags", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.FlagsSectionName: map[string]any{"lock_timeout": "5m"},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		assert.Nil(t, result.ComponentFlags, "flags is terraform-only")
	})
}

// TestExtractComponentSections_Plugins covers the Helm CLI plugins list extraction:
// helm and helmfile components capture the raw list, terraform ignores it, and an
// absent section leaves the result nil.
func TestExtractComponentSections_Plugins(t *testing.T) {
	plugins := []any{"diff@v3.9.4", "secrets"}

	for _, componentType := range []string{cfg.HelmfileComponentType, cfg.HelmComponentType} {
		t.Run(componentType+"-captures-plugins", func(t *testing.T) {
			opts := ComponentProcessorOptions{
				ComponentType: componentType,
				Component:     "app",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.PluginsSectionName: plugins,
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			}
			result := &ComponentProcessorResult{}
			require.NoError(t, extractComponentSections(&opts, result))
			require.NotNil(t, result.ComponentPlugins)
			got, ok := result.ComponentPlugins.([]any)
			require.True(t, ok)
			require.Len(t, got, 2)
			assert.Equal(t, "diff@v3.9.4", got[0])
			assert.Equal(t, "secrets", got[1])
		})
	}

	t.Run("terraform-ignores-plugins", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.PluginsSectionName: plugins,
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		assert.Nil(t, result.ComponentPlugins)
	})

	t.Run("absent-plugins-leaves-result-nil", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.HelmfileComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap:  map[string]any{},
			AtmosConfig:   &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))
		assert.Nil(t, result.ComponentPlugins)
	})
}

func TestExtractHelmLifecycleSections(t *testing.T) {
	section := map[string]any{
		cfg.ChartSectionName:        "charts/demo-release",
		cfg.ValuesSectionName:       map[string]any{"cluster": "shared"},
		cfg.RepositoriesSectionName: []any{map[string]any{"name": "internal"}},
		cfg.HelmReleaseSectionName: map[string]any{
			cfg.HelmTimeoutSectionName: "30m",
			cfg.HelmWaitSectionName: map[string]any{
				cfg.HelmWaitStrategySectionName: "watcher",
			},
			cfg.HelmHistorySectionName: map[string]any{cfg.HelmHistoryMaxSectionName: 10},
			cfg.HelmUpgradeSectionName: map[string]any{cfg.HelmOnFailureSectionName: "rollback"},
		},
		"unrecognized": "ignored",
	}

	component := extractHelmComponentSection(section)
	assert.Equal(t, "charts/demo-release", component[cfg.ChartSectionName])
	assert.Equal(t, section[cfg.HelmReleaseSectionName], component[cfg.HelmReleaseSectionName])
	assert.NotContains(t, component, "unrecognized")

	defaults := extractHelmLifecycleSection(section)
	assert.NotContains(t, defaults, cfg.ChartSectionName)
	assert.Equal(t, map[string]any{"cluster": "shared"}, defaults[cfg.ValuesSectionName])
	assert.Equal(t, []any{map[string]any{"name": "internal"}}, defaults[cfg.RepositoriesSectionName])
	assert.Equal(t, section[cfg.HelmReleaseSectionName], defaults[cfg.HelmReleaseSectionName])

	overrides := extractHelmOverrideSection(section)
	assert.Equal(t, map[string]any{"cluster": "shared"}, overrides[cfg.ValuesSectionName])
	assert.NotContains(t, overrides, cfg.ChartSectionName)
	assert.NotContains(t, overrides, cfg.RepositoriesSectionName)
	assert.NotContains(t, overrides, cfg.HelmReleaseSectionName)
	assert.NotContains(t, overrides, "unrecognized")
}

func TestExtractHelmSectionsIgnoreBareNullValues(t *testing.T) {
	section := map[string]any{
		cfg.ChartSectionName:  ".",
		cfg.ValuesSectionName: nil,
	}

	component := extractHelmComponentSection(section)
	assert.Equal(t, ".", component[cfg.ChartSectionName])
	assert.NotContains(t, component, cfg.ValuesSectionName)
	assert.NotContains(t, extractHelmLifecycleSection(section), cfg.ValuesSectionName)
	assert.NotContains(t, extractHelmOverrideSection(section), cfg.ValuesSectionName)
}

// TestExtractHelmComponentSectionCreateNamespace is a regression test for the
// native-Helm `create_namespace` toggle being silently dropped by the stack
// processor. The toggle is read downstream in pkg/component/helm, but the stack
// processor only carries a whitelist of Helm fields into the final component
// config, so before the fix `create_namespace` never reached the executor and
// the default of true always won (see docs/fixes for details).
func TestExtractHelmComponentSectionCreateNamespace(t *testing.T) {
	// Compile-time guard: a rename of the constant fails the build.
	_ = cfg.HelmCreateNamespaceSectionName

	t.Run("explicit-false-survives-extraction", func(t *testing.T) {
		section := map[string]any{
			cfg.ChartSectionName:               ".",
			"namespace":                        "lakehouse-api",
			cfg.HelmCreateNamespaceSectionName: false,
		}

		component := extractHelmComponentSection(section)
		require.Contains(t, component, cfg.HelmCreateNamespaceSectionName,
			"create_namespace must be carried through to the final component config")
		assert.Equal(t, false, component[cfg.HelmCreateNamespaceSectionName])
	})

	t.Run("explicit-true-survives-extraction", func(t *testing.T) {
		section := map[string]any{
			cfg.ChartSectionName:               ".",
			cfg.HelmCreateNamespaceSectionName: true,
		}

		component := extractHelmComponentSection(section)
		require.Contains(t, component, cfg.HelmCreateNamespaceSectionName)
		assert.Equal(t, true, component[cfg.HelmCreateNamespaceSectionName])
	})

	t.Run("absent-key-left-unset-so-reader-default-applies", func(t *testing.T) {
		section := map[string]any{
			cfg.ChartSectionName: ".",
		}

		component := extractHelmComponentSection(section)
		assert.NotContains(t, component, cfg.HelmCreateNamespaceSectionName)
	})

	t.Run("survives-full-component-extraction", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.HelmComponentType,
			Component:     "api",
			StackName:     "dev",
			ComponentMap: map[string]any{
				cfg.ChartSectionName:               ".",
				"name":                             "api",
				"namespace":                        "lakehouse-api",
				cfg.HelmCreateNamespaceSectionName: false,
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))

		require.Contains(t, result.ComponentHelm, cfg.HelmCreateNamespaceSectionName,
			"create_namespace must reach result.ComponentHelm to flow into the final component config")
		assert.Equal(t, false, result.ComponentHelm[cfg.HelmCreateNamespaceSectionName])
	})

	t.Run("carried-as-stack-level-helm-lifecycle-default", func(t *testing.T) {
		section := map[string]any{
			cfg.ValuesSectionName:              map[string]any{"cluster": "shared"},
			cfg.HelmCreateNamespaceSectionName: false,
		}

		defaults := extractHelmLifecycleSection(section)
		require.Contains(t, defaults, cfg.HelmCreateNamespaceSectionName,
			"create_namespace set on stack-level helm defaults must apply to every helm component")
		assert.Equal(t, false, defaults[cfg.HelmCreateNamespaceSectionName])
	})

	t.Run("not-accepted-in-overrides-block-yet", func(t *testing.T) {
		// create_namespace via an overrides block is a separate follow-up (needs the
		// helm_overrides schema + type/global override propagation). Guard the current
		// contract: the overrides whitelist stays narrow and drops it for now.
		section := map[string]any{
			cfg.ValuesSectionName:              map[string]any{"cluster": "shared"},
			cfg.HelmCreateNamespaceSectionName: false,
		}

		overrides := extractHelmOverrideSection(section)
		assert.NotContains(t, overrides, cfg.HelmCreateNamespaceSectionName)
	})
}

// TestExtractComponentSections_Kubernetes covers the kubernetes-specific extraction
// branch: provider (scalar), paths/manifests (passed through verbatim as `any`), render
// (map), plus the hooks/generate/source/provision sections that kubernetes supports.
func TestExtractComponentSections_Kubernetes(t *testing.T) {
	t.Run("all-kubernetes-sections-extracted", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.VarsSectionName:      map[string]any{"replicas": 3},
				cfg.ProviderSectionName:  "kustomize",
				cfg.PathsSectionName:     []any{"base/deployment.yaml", "base/service.yaml"},
				cfg.ManifestsSectionName: map[string]any{"deployment": "d.yaml"},
				cfg.RenderSectionName:    map[string]any{"engine": "kustomize"},
				cfg.HooksSectionName:     map[string]any{"before": []any{"echo hi"}},
				cfg.GenerateSectionName:  map[string]any{"file.yaml": map[string]any{"format": "yaml"}},
				cfg.SourceSectionName:    map[string]any{"uri": "github.com/example/repo"},
				cfg.ProvisionSectionName: map[string]any{"workdir": "."},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))

		assert.Equal(t, map[string]any{"replicas": 3}, result.ComponentVars)
		assert.Equal(t, "kustomize", result.ComponentProvider)
		paths, ok := result.ComponentPaths.([]any)
		require.True(t, ok, "paths must round-trip as []any")
		require.Len(t, paths, 2)
		assert.Equal(t, "base/deployment.yaml", paths[0])
		assert.Equal(t, "base/service.yaml", paths[len(paths)-1])
		manifests, ok := result.ComponentManifests.(map[string]any)
		require.True(t, ok, "manifests must round-trip as map")
		assert.Equal(t, "d.yaml", manifests["deployment"])
		assert.Equal(t, map[string]any{"engine": "kustomize"}, result.ComponentRender)
		assert.Equal(t, map[string]any{"before": []any{"echo hi"}}, result.ComponentHooks)
		assert.Equal(t, map[string]any{"file.yaml": map[string]any{"format": "yaml"}}, result.ComponentGenerate)
		assert.Equal(t, "github.com/example/repo", result.ComponentSourceSection["uri"])
		assert.Equal(t, ".", result.ComponentProvision["workdir"])
	})

	t.Run("invalid-provider-type-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.ProviderSectionName: map[string]any{"not": "a string"},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := extractComponentSections(&opts, result)
		require.Error(t, err)
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
		assert.Contains(t, err.Error(), "components.kubernetes.app.provider")
	})

	t.Run("invalid-render-type-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.RenderSectionName: "not a map",
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := extractComponentSections(&opts, result)
		require.Error(t, err)
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
		assert.Contains(t, err.Error(), "components.kubernetes.app.render")
	})
}

// TestSupportsComponentTypeHelpers is a truth-table for the supports* capability helpers
// that gate which sections each component type extracts and merges.
func TestSupportsComponentTypeHelpers(t *testing.T) {
	tests := []struct {
		componentType   string
		hooks           bool
		generate        bool
		sourceProvision bool
	}{
		{cfg.TerraformComponentType, true, true, true},
		{cfg.KubernetesComponentType, true, true, true},
		{cfg.HelmComponentType, true, true, true},
		{cfg.HelmfileComponentType, true, false, true},
		{cfg.PackerComponentType, false, false, true},
		{"unknown-type", false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.componentType, func(t *testing.T) {
			assert.Equal(t, tt.hooks, supportsComponentHooks(tt.componentType), "supportsComponentHooks")
			assert.Equal(t, tt.generate, supportsGenerate(tt.componentType), "supportsGenerate")
			assert.Equal(t, tt.sourceProvision, supportsSourceProvision(tt.componentType), "supportsSourceProvision")
		})
	}
}

func TestProcessComponentOverrides(t *testing.T) {
	tests := []struct {
		name                    string
		opts                    ComponentProcessorOptions
		expectedError           string
		expectedOverridesVars   map[string]any
		expectedOverridesEnv    map[string]any
		expectedOverridesCmd    string
		expectedOverridesHooks  map[string]any
		expectedOverridesExists bool
	}{
		{
			name: "process overrides for terraform component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.OverridesSectionName: map[string]any{
						cfg.VarsSectionName: map[string]any{
							"region": "us-west-2",
						},
						cfg.EnvSectionName: map[string]any{
							"AWS_REGION": "us-west-2",
						},
						cfg.CommandSectionName: "tofu",
						cfg.HooksSectionName: map[string]any{
							"before": []any{"echo override"},
						},
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedOverridesVars: map[string]any{
				"region": "us-west-2",
			},
			expectedOverridesEnv: map[string]any{
				"AWS_REGION": "us-west-2",
			},
			expectedOverridesCmd: "tofu",
			expectedOverridesHooks: map[string]any{
				"before": []any{"echo override"},
			},
			expectedOverridesExists: true,
		},
		{
			name: "no overrides section",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap:  map[string]any{},
				AtmosConfig:   &schema.AtmosConfiguration{},
			},
			expectedOverridesExists: false,
		},
		{
			name: "invalid overrides section type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.OverridesSectionName: "invalid-string",
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component overrides section",
		},
		{
			name: "invalid overrides vars section type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.OverridesSectionName: map[string]any{
						cfg.VarsSectionName: "invalid-string",
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component overrides vars section",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &ComponentProcessorResult{}

			err := processComponentOverrides(&tt.opts, result)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			//nolint:nestif // Test validation with multiple conditional checks.
			if tt.expectedOverridesExists {
				require.NotNil(t, result.ComponentOverrides)

				if tt.expectedOverridesVars != nil {
					assert.Equal(t, tt.expectedOverridesVars, result.ComponentOverridesVars)
				}

				if tt.expectedOverridesEnv != nil {
					assert.Equal(t, tt.expectedOverridesEnv, result.ComponentOverridesEnv)
				}

				if tt.expectedOverridesCmd != "" {
					assert.Equal(t, tt.expectedOverridesCmd, result.ComponentOverridesCommand)
				}

				if tt.expectedOverridesHooks != nil {
					assert.Equal(t, tt.expectedOverridesHooks, result.ComponentOverridesHooks)
				}
			} else {
				assert.Empty(t, result.ComponentOverrides)
			}
		})
	}
}

// TestProcessComponentOverrides_Retry covers the retry-overrides extraction added by
// the component-retry feature. Overrides retry must populate ComponentOverridesRetry on
// success and produce a precise error on a non-map type (the value still goes through
// merge later, so a wrong type here would only surface as a confusing downstream error).
func TestProcessComponentOverrides_Retry(t *testing.T) {
	t.Run("valid-overrides-retry-populates-result", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.OverridesSectionName: map[string]any{
					cfg.RetrySectionName: map[string]any{
						"max_attempts": 9,
					},
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, processComponentOverrides(&opts, result))
		require.NotNil(t, result.ComponentOverridesRetry)
		assert.Equal(t, 9, result.ComponentOverridesRetry["max_attempts"])
	})

	t.Run("non-map-overrides-retry-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.OverridesSectionName: map[string]any{
					cfg.RetrySectionName: 42, // not a map.
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := processComponentOverrides(&opts, result)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "components.terraform.vpc.overrides.retry")
	})
}

// TestProcessComponentOverrides_Provision covers the provision-overrides extraction.
// `provision` is only wired up for component types that support source/provision delivery
// (see supportsSourceProvision), so it must populate ComponentOverridesProvision for those
// types on success and produce a precise error on a non-map type.
func TestProcessComponentOverrides_Provision(t *testing.T) {
	tests := []struct {
		name               string
		componentType      string
		component          string
		provisionOverride  any
		expectedError      string
		expectedProvision  map[string]any
		expectNilProvision bool
	}{
		{
			name:              "valid overrides.provision populates result",
			componentType:     cfg.HelmfileComponentType,
			component:         "app",
			provisionOverride: map[string]any{"workdir": "/tmp/override-wd"},
			expectedProvision: map[string]any{"workdir": "/tmp/override-wd"},
		},
		{
			name:              "non-map overrides.provision returns error",
			componentType:     cfg.HelmfileComponentType,
			component:         "app",
			provisionOverride: 42, // not a map.
			expectedError:     "components.helmfile.app.overrides.provision",
		},
		{
			name:              "Ansible preserves provision overrides",
			componentType:     cfg.AnsibleComponentType,
			component:         "playbook",
			provisionOverride: map[string]any{"workdir": map[string]any{"enabled": true}},
			expectedProvision: map[string]any{"workdir": map[string]any{"enabled": true}},
		},
		{
			name:               "unsupported kind ignores provision overrides",
			componentType:      "unknown-type",
			component:          "example",
			provisionOverride:  map[string]any{"workdir": "/tmp/ignored"},
			expectNilProvision: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := ComponentProcessorOptions{
				ComponentType: tt.componentType,
				Component:     tt.component,
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.OverridesSectionName: map[string]any{
						cfg.ProvisionSectionName: tt.provisionOverride,
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			}
			result := &ComponentProcessorResult{}
			err := processComponentOverrides(&opts, result)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}
			require.NoError(t, err)

			if tt.expectNilProvision {
				assert.Nil(t, result.ComponentOverridesProvision)
				return
			}
			assert.Equal(t, tt.expectedProvision, result.ComponentOverridesProvision)
		})
	}
}

// TestProcessComponentOverrides_Flags covers the flags-overrides extraction added by the
// declarative terraform flags feature, mirroring TestProcessComponentOverrides_Retry's
// style. Overrides flags must populate ComponentOverridesFlags on success and produce a
// precise error on a non-map type; it must also be a terraform-only extraction — other
// component types must never populate ComponentOverridesFlags even when an
// overrides.flags key is present.
func TestProcessComponentOverrides_Flags(t *testing.T) {
	t.Run("valid-overrides-flags-populates-result", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.OverridesSectionName: map[string]any{
					cfg.FlagsSectionName: map[string]any{
						"lock_timeout": "15m",
					},
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, processComponentOverrides(&opts, result))
		require.NotNil(t, result.ComponentOverridesFlags)
		assert.Equal(t, "15m", result.ComponentOverridesFlags["lock_timeout"])
	})

	t.Run("non-map-overrides-flags-returns-error", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.OverridesSectionName: map[string]any{
					cfg.FlagsSectionName: 42, // not a map.
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		err := processComponentOverrides(&opts, result)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentOverridesFlags)
		assert.Contains(t, err.Error(), "components.terraform.vpc.overrides.flags")
	})

	t.Run("non-terraform-component-type-ignores-flags-override", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "app",
			StackName:     "test-stack",
			ComponentMap: map[string]any{
				cfg.OverridesSectionName: map[string]any{
					cfg.FlagsSectionName: map[string]any{
						"lock_timeout": "15m",
					},
				},
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, processComponentOverrides(&opts, result))
		assert.Nil(t, result.ComponentOverridesFlags, "flags overrides is terraform-only")
	})
}

func TestProcessComponentInheritance(t *testing.T) {
	tests := []struct {
		name                 string
		opts                 ComponentProcessorOptions
		expectedError        string
		expectedBaseComps    []string
		expectedInheritChain []string
	}{
		{
			name: "component with single base component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.ComponentSectionName: "base-vpc",
				},
				AllComponentsMap: map[string]any{
					"base-vpc": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"cidr": "10.0.0.0/16",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedBaseComps: []string{"base-vpc"},
		},
		{
			name: "component with metadata.inherits",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.MetadataSectionName: map[string]any{
						cfg.InheritsSectionName: []any{"mixin1", "mixin2"},
					},
				},
				AllComponentsMap: map[string]any{
					"mixin1": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"var1": "value1",
						},
					},
					"mixin2": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"var2": "value2",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedBaseComps: []string{"mixin1", "mixin2"}, // Empty string no longer added.
		},
		{
			name: "invalid component attribute type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.ComponentSectionName: 123, // Invalid: should be string
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component attribute",
		},
		{
			name: "invalid metadata.inherits type",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.MetadataSectionName: map[string]any{
						cfg.InheritsSectionName: "invalid-string", // Invalid: should be array
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component metadata.inherits section",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &ComponentProcessorResult{
				ComponentMetadata: make(map[string]any),
			}

			// Extract metadata first if it exists.
			if metadata, ok := tt.opts.ComponentMap[cfg.MetadataSectionName]; ok {
				result.ComponentMetadata, _ = metadata.(map[string]any)
			}

			err := processComponentInheritance(&tt.opts, result)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			if tt.expectedBaseComps != nil {
				assert.ElementsMatch(t, tt.expectedBaseComps, result.BaseComponents)
			}

			if tt.expectedInheritChain != nil {
				assert.Equal(t, tt.expectedInheritChain, result.ComponentInheritanceChain)
			}
		})
	}
}

func TestProcessTopLevelComponentInheritance(t *testing.T) {
	tests := []struct {
		name              string
		opts              ComponentProcessorOptions
		expectedError     string
		expectedBaseComps []string
	}{
		{
			name: "component with valid base component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				ComponentMap: map[string]any{
					cfg.ComponentSectionName: "base-vpc",
				},
				AllComponentsMap: map[string]any{
					"base-vpc": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"cidr": "10.0.0.0/16",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedBaseComps: []string{"base-vpc"},
		},
		{
			name: "no component attribute",
			opts: ComponentProcessorOptions{
				ComponentType:    cfg.TerraformComponentType,
				Component:        "vpc",
				Stack:            "test-stack",
				StackName:        "test-stack",
				ComponentMap:     map[string]any{},
				AtmosConfig:      &schema.AtmosConfiguration{},
				AllComponentsMap: map[string]any{},
			},
			expectedBaseComps: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &ComponentProcessorResult{
				BaseComponents: []string{},
			}
			baseComponentConfig := &schema.BaseComponentConfig{}
			componentInheritanceChain := []string{}

			err := processTopLevelComponentInheritance(&tt.opts, result, baseComponentConfig, &componentInheritanceChain)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			if tt.expectedBaseComps != nil {
				assert.ElementsMatch(t, tt.expectedBaseComps, result.BaseComponents)
			}
		})
	}
}

func TestProcessMetadataInheritance(t *testing.T) {
	tests := []struct {
		name              string
		componentMetadata map[string]any
		allComponentsMap  map[string]any
		opts              ComponentProcessorOptions
		expectedError     string
		expectedBaseComps []string
	}{
		{
			name: "metadata with valid inherits list",
			componentMetadata: map[string]any{
				cfg.InheritsSectionName: []any{"mixin1", "mixin2"},
			},
			allComponentsMap: map[string]any{
				"mixin1": map[string]any{
					cfg.VarsSectionName: map[string]any{"var1": "value1"},
				},
				"mixin2": map[string]any{
					cfg.VarsSectionName: map[string]any{"var2": "value2"},
				},
			},
			opts: ComponentProcessorOptions{
				ComponentType:            cfg.TerraformComponentType,
				Component:                "derived",
				Stack:                    "test-stack",
				StackName:                "test-stack",
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			expectedBaseComps: []string{"mixin1", "mixin2"}, // Empty string no longer added.
		},
		{
			name:              "no metadata.inherits",
			componentMetadata: map[string]any{},
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				AtmosConfig:   &schema.AtmosConfiguration{},
			},
			expectedBaseComps: []string{}, // No base components when nothing is specified.
		},
		{
			name: "invalid inherits item type",
			componentMetadata: map[string]any{
				cfg.InheritsSectionName: []any{123}, // Invalid: should be string
			},
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived",
				Stack:         "test-stack",
				StackName:     "test-stack",
				AtmosConfig:   &schema.AtmosConfiguration{},
			},
			expectedError: "invalid component metadata.inherits section",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &ComponentProcessorResult{
				ComponentMetadata: tt.componentMetadata,
				BaseComponents:    []string{},
			}
			baseComponentConfig := &schema.BaseComponentConfig{}
			componentInheritanceChain := []string{}

			tt.opts.AllComponentsMap = tt.allComponentsMap

			err := processMetadataInheritance(&tt.opts, result, baseComponentConfig, &componentInheritanceChain)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			if tt.expectedBaseComps != nil {
				assert.ElementsMatch(t, tt.expectedBaseComps, result.BaseComponents)
			}
		})
	}
}

func TestApplyBaseComponentConfig(t *testing.T) {
	baseComponentConfig := &schema.BaseComponentConfig{
		FinalBaseComponentName: "base-vpc",
		BaseComponentVars: map[string]any{
			"cidr": "10.0.0.0/16",
		},
		BaseComponentSettings: map[string]any{
			"enabled": true,
		},
		BaseComponentEnv: map[string]any{
			"AWS_REGION": "us-east-1",
		},
		BaseComponentLocals: map[string]any{
			"environment": "dev",
			"team":        "platform",
		},
		BaseComponentCommand: "terraform",
		BaseComponentProviders: map[string]any{
			"aws": map[string]any{"region": "us-east-1"},
		},
		BaseComponentHooks: map[string]any{
			"before": []string{"echo test"},
		},
		BaseComponentBackendType: "s3",
		BaseComponentBackendSection: map[string]any{
			"bucket": "test-bucket",
		},
		BaseComponentRemoteStateBackendType: "s3",
		BaseComponentRemoteStateBackendSection: map[string]any{
			"bucket": "test-state-bucket",
		},
		ComponentInheritanceChain: []string{"base-vpc"},
	}

	opts := &ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
	}

	result := &ComponentProcessorResult{}
	componentInheritanceChain := []string{}

	applyBaseComponentConfig(opts, result, baseComponentConfig, &componentInheritanceChain)

	assert.Equal(t, "base-vpc", result.BaseComponentName)
	assert.Equal(t, baseComponentConfig.BaseComponentVars, result.BaseComponentVars)
	assert.Equal(t, baseComponentConfig.BaseComponentSettings, result.BaseComponentSettings)
	assert.Equal(t, baseComponentConfig.BaseComponentEnv, result.BaseComponentEnv)
	assert.Equal(t, baseComponentConfig.BaseComponentLocals, result.BaseComponentLocals)
	assert.Equal(t, "terraform", result.BaseComponentCommand)
	assert.Equal(t, baseComponentConfig.BaseComponentProviders, result.BaseComponentProviders)
	assert.Equal(t, baseComponentConfig.BaseComponentHooks, result.BaseComponentHooks)
	assert.Equal(t, "s3", result.BaseComponentBackendType)
	assert.Equal(t, baseComponentConfig.BaseComponentBackendSection, result.BaseComponentBackendSection)
	assert.Equal(t, "s3", result.BaseComponentRemoteStateBackendType)
	assert.Equal(t, baseComponentConfig.BaseComponentRemoteStateBackendSection, result.BaseComponentRemoteStateBackendSection)
	assert.Equal(t, []string{"base-vpc"}, componentInheritanceChain)
}

func TestProcessInheritedComponent(t *testing.T) {
	tests := []struct {
		name              string
		opts              ComponentProcessorOptions
		result            ComponentProcessorResult
		inheritValue      any
		expectedError     string
		expectedBaseComps []string
	}{
		{
			name: "valid inherited component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				AllComponentsMap: map[string]any{
					"base-vpc": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"cidr": "10.0.0.0/16",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			result: ComponentProcessorResult{
				BaseComponents: []string{},
			},
			inheritValue:      "base-vpc",
			expectedBaseComps: []string{"base-vpc"},
		},
		{
			name: "invalid inherit value type - not a string",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				AtmosConfig:   &schema.AtmosConfiguration{},
			},
			result: ComponentProcessorResult{
				BaseComponents: []string{},
			},
			inheritValue:  123, // Invalid: should be string
			expectedError: "invalid component metadata.inherits section",
		},
		{
			name: "component not found - CheckBaseComponentExists false",
			opts: ComponentProcessorOptions{
				ComponentType:            cfg.TerraformComponentType,
				Component:                "derived-vpc",
				Stack:                    "test-stack",
				StackName:                "test-stack",
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			result: ComponentProcessorResult{
				BaseComponents: []string{},
			},
			inheritValue:      "nonexistent-component",
			expectedBaseComps: []string{"nonexistent-component"},
		},
		{
			name: "component not found - CheckBaseComponentExists true",
			opts: ComponentProcessorOptions{
				ComponentType:            cfg.TerraformComponentType,
				Component:                "derived-vpc",
				Stack:                    "test-stack",
				StackName:                "test-stack",
				AllComponentsMap:         map[string]any{},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: true,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			result: ComponentProcessorResult{
				BaseComponents: []string{},
			},
			inheritValue:  "nonexistent-component",
			expectedError: "component not defined in any config files",
		},
		{
			name: "multiple inherited components processing",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "derived-vpc",
				Stack:         "test-stack",
				StackName:     "test-stack",
				AllComponentsMap: map[string]any{
					"mixin1": map[string]any{
						cfg.VarsSectionName: map[string]any{
							"var1": "value1",
						},
					},
				},
				ComponentsBasePath:       "/test/components",
				CheckBaseComponentExists: false,
				AtmosConfig:              &schema.AtmosConfiguration{},
			},
			result: ComponentProcessorResult{
				BaseComponents: []string{"base-vpc"},
			},
			inheritValue:      "mixin1",
			expectedBaseComps: []string{"base-vpc", "mixin1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear cache before each test case to ensure isolation.
			ClearBaseComponentConfigCache()

			baseComponentConfig := &schema.BaseComponentConfig{}
			componentInheritanceChain := []string{}

			err := processInheritedComponent(&tt.opts, &tt.result, baseComponentConfig, &componentInheritanceChain, tt.inheritValue)

			if tt.expectedError != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
				return
			}

			require.NoError(t, err)

			if tt.expectedBaseComps != nil {
				assert.ElementsMatch(t, tt.expectedBaseComps, tt.result.BaseComponents)
			}
		})
	}
}

// TestExtractHelmComponentSectionCapabilities guards the native-Helm
// `kube_version` and `api_versions` render settings against being dropped by the
// stack processor's Helm field whitelist before they reach pkg/component/helm.
func TestExtractHelmComponentSectionCapabilities(t *testing.T) {
	// Compile-time guard: a rename of the constants fails the build.
	_ = cfg.HelmKubeVersionSectionName
	_ = cfg.HelmAPIVersionsSectionName

	apiVersions := []any{"monitoring.coreos.com/v1", "monitoring.coreos.com/v1/ServiceMonitor"}

	t.Run("survives-full-component-extraction", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.HelmComponentType,
			Component:     "loki",
			StackName:     "dev",
			ComponentMap: map[string]any{
				cfg.ChartSectionName:           "grafana/loki",
				cfg.HelmKubeVersionSectionName: "1.37.0",
				cfg.HelmAPIVersionsSectionName: apiVersions,
			},
			AtmosConfig: &schema.AtmosConfiguration{},
		}
		result := &ComponentProcessorResult{}
		require.NoError(t, extractComponentSections(&opts, result))

		assert.Equal(t, "1.37.0", result.ComponentHelm[cfg.HelmKubeVersionSectionName])
		assert.Equal(t, apiVersions, result.ComponentHelm[cfg.HelmAPIVersionsSectionName])
	})

	t.Run("absent-keys-left-unset", func(t *testing.T) {
		component := extractHelmComponentSection(map[string]any{cfg.ChartSectionName: "."})
		assert.NotContains(t, component, cfg.HelmKubeVersionSectionName)
		assert.NotContains(t, component, cfg.HelmAPIVersionsSectionName)
	})
}

// TestExtractHelmLifecycleSectionRender verifies that a stack-level helm.render
// default reaches every Helm component, like the other lifecycle defaults.
func TestExtractHelmLifecycleSectionRender(t *testing.T) {
	render := map[string]any{"output_dir": "rendered"}
	section := map[string]any{
		cfg.RenderSectionName: render,
		cfg.ChartSectionName:  "charts/demo",
	}

	defaults := extractHelmLifecycleSection(section)
	require.Contains(t, defaults, cfg.RenderSectionName, "stack-level helm.render must apply to every helm component")
	assert.Equal(t, render, defaults[cfg.RenderSectionName])
	assert.NotContains(t, defaults, cfg.ChartSectionName, "chart is component-specific and must not be lifted")
	assert.NotContains(t, extractHelmLifecycleSection(map[string]any{}), cfg.RenderSectionName)
}
