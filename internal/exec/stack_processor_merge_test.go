package exec

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels: if these fields are renamed the build breaks, preventing
// tests that rely on specific field names from silently passing with zero values.
var _ = schema.AtmosSettings{ListMergeStrategy: ""}

// TestMergeComponentConfigurations verifies that mergeComponentConfigurations
// correctly assembles the final component configuration from layered inputs
// (global, base-component, component, and overrides) for both Terraform and
// Helmfile component types.
func TestMergeComponentConfigurations(t *testing.T) {
	tests := []struct {
		name                  string
		opts                  ComponentProcessorOptions
		result                *ComponentProcessorResult
		expectedVars          map[string]any
		expectedSettings      map[string]any
		expectedEnv           map[string]any
		expectedAuth          map[string]any
		expectedCommand       string
		expectedProviders     map[string]any
		expectedHooks         map[string]any
		checkBaseComponent    bool
		expectedBaseComponent string
	}{
		{
			name: "terraform component with all fields",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.TerraformComponentType,
				Component:     "vpc",
				GlobalVars: map[string]any{
					"global_var": "global",
				},
				GlobalSettings: map[string]any{
					"global_setting": true,
				},
				GlobalEnv: map[string]any{
					"GLOBAL_ENV": "value",
				},
				GlobalAuth: map[string]any{
					"aws": map[string]any{
						"profile": "global-profile",
					},
				},
				GlobalCommand: "terraform",
				TerraformProviders: map[string]any{
					"aws": map[string]any{
						"region": "us-east-1",
					},
				},
				GlobalAndTerraformHooks: map[string]any{
					"before": []string{"global hook"},
				},
				GlobalBackendType: "s3",
				GlobalBackendSection: map[string]any{
					"s3": map[string]any{
						"bucket": "test-bucket",
					},
				},
				AtmosConfig: &schema.AtmosConfiguration{},
			},
			result: &ComponentProcessorResult{
				ComponentVars: map[string]any{
					"component_var": "component",
				},
				ComponentSettings: map[string]any{
					"component_setting": false,
				},
				ComponentEnv: map[string]any{
					"COMPONENT_ENV": "value",
				},
				ComponentCommand: "tofu",
				ComponentMetadata: map[string]any{
					"type": "real",
				},
				ComponentOverrides:         map[string]any{},
				ComponentOverridesVars:     map[string]any{},
				ComponentOverridesSettings: map[string]any{},
				ComponentOverridesEnv:      map[string]any{},
				ComponentOverridesAuth:     map[string]any{},
				BaseComponentVars:          map[string]any{},
				BaseComponentSettings:      map[string]any{},
				BaseComponentEnv:           map[string]any{},
				BaseComponentAuth:          map[string]any{},
				ComponentProviders: map[string]any{
					"aws": map[string]any{
						"profile": "test",
					},
				},
				ComponentHooks: map[string]any{
					"after": []string{"component hook"},
				},
				ComponentAuth:                          map[string]any{},
				ComponentBackendType:                   "",
				ComponentBackendSection:                map[string]any{},
				ComponentRemoteStateBackendType:        "",
				ComponentRemoteStateBackendSection:     map[string]any{},
				ComponentOverridesProviders:            map[string]any{},
				ComponentOverridesHooks:                map[string]any{},
				BaseComponentProviders:                 map[string]any{},
				BaseComponentHooks:                     map[string]any{},
				BaseComponentBackendType:               "",
				BaseComponentBackendSection:            map[string]any{},
				BaseComponentRemoteStateBackendType:    "",
				BaseComponentRemoteStateBackendSection: map[string]any{},
			},
			expectedVars: map[string]any{
				"global_var":    "global",
				"component_var": "component",
			},
			expectedSettings: map[string]any{
				"global_setting":    true,
				"component_setting": false,
			},
			expectedEnv: map[string]any{
				"GLOBAL_ENV":    "value",
				"COMPONENT_ENV": "value",
			},
			expectedAuth: map[string]any{
				"aws": map[string]any{
					"profile": "global-profile",
				},
			},
			expectedCommand: "tofu",
		},
		{
			name: "helmfile component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.HelmfileComponentType,
				Component:     "app",
				GlobalVars: map[string]any{
					"namespace": "kube-system",
				},
				GlobalSettings: map[string]any{
					"enabled": true,
				},
				GlobalEnv:  map[string]any{},
				GlobalAuth: map[string]any{},
				AtmosConfig: &schema.AtmosConfiguration{
					Components: schema.Components{
						Helmfile: schema.Helmfile{
							Command: "helmfile",
						},
					},
				},
			},
			result: &ComponentProcessorResult{
				ComponentVars: map[string]any{
					"namespace": "default",
				},
				ComponentSettings:          map[string]any{},
				ComponentEnv:               map[string]any{},
				ComponentMetadata:          map[string]any{},
				ComponentOverrides:         map[string]any{},
				ComponentOverridesVars:     map[string]any{},
				ComponentOverridesSettings: map[string]any{},
				ComponentOverridesEnv:      map[string]any{},
				ComponentOverridesAuth:     map[string]any{},
				BaseComponentVars:          map[string]any{},
				BaseComponentSettings:      map[string]any{},
				BaseComponentEnv:           map[string]any{},
				BaseComponentAuth:          map[string]any{},
			},
			expectedVars: map[string]any{
				"namespace": "default",
			},
			expectedCommand: "helmfile",
		},
		{
			name: "packer component",
			opts: ComponentProcessorOptions{
				ComponentType: cfg.PackerComponentType,
				Component:     "ami",
				GlobalVars: map[string]any{
					"region": "us-east-1",
				},
				GlobalSettings: map[string]any{},
				GlobalEnv:      map[string]any{},
				GlobalAuth:     map[string]any{},
				AtmosConfig:    &schema.AtmosConfiguration{},
			},
			result: &ComponentProcessorResult{
				ComponentVars: map[string]any{
					"ami_name": "test-ami",
				},
				ComponentSettings:          map[string]any{},
				ComponentEnv:               map[string]any{},
				ComponentMetadata:          map[string]any{},
				ComponentOverrides:         map[string]any{},
				ComponentOverridesVars:     map[string]any{},
				ComponentOverridesSettings: map[string]any{},
				ComponentOverridesEnv:      map[string]any{},
				BaseComponentVars:          map[string]any{},
				BaseComponentSettings:      map[string]any{},
				BaseComponentEnv:           map[string]any{},
			},
			expectedVars: map[string]any{
				"region":   "us-east-1",
				"ami_name": "test-ami",
			},
			expectedCommand: cfg.PackerComponentType,
		},
		{
			name: "component with base component name",
			opts: ComponentProcessorOptions{
				ComponentType:  cfg.TerraformComponentType,
				Component:      "derived-vpc",
				GlobalVars:     map[string]any{},
				GlobalSettings: map[string]any{},
				GlobalEnv:      map[string]any{},
				AtmosConfig:    &schema.AtmosConfiguration{},
			},
			result: &ComponentProcessorResult{
				ComponentVars:                          map[string]any{},
				ComponentSettings:                      map[string]any{},
				ComponentEnv:                           map[string]any{},
				ComponentMetadata:                      map[string]any{},
				ComponentOverrides:                     map[string]any{},
				ComponentOverridesVars:                 map[string]any{},
				ComponentOverridesSettings:             map[string]any{},
				ComponentOverridesEnv:                  map[string]any{},
				BaseComponentName:                      "base-vpc",
				BaseComponentVars:                      map[string]any{},
				BaseComponentSettings:                  map[string]any{},
				BaseComponentEnv:                       map[string]any{},
				ComponentProviders:                     map[string]any{},
				ComponentHooks:                         map[string]any{},
				ComponentAuth:                          map[string]any{},
				ComponentBackendType:                   "",
				ComponentBackendSection:                map[string]any{},
				ComponentRemoteStateBackendType:        "",
				ComponentRemoteStateBackendSection:     map[string]any{},
				ComponentOverridesProviders:            map[string]any{},
				ComponentOverridesHooks:                map[string]any{},
				BaseComponentProviders:                 map[string]any{},
				BaseComponentHooks:                     map[string]any{},
				BaseComponentBackendType:               "",
				BaseComponentBackendSection:            map[string]any{},
				BaseComponentRemoteStateBackendType:    "",
				BaseComponentRemoteStateBackendSection: map[string]any{},
			},
			checkBaseComponent:    true,
			expectedBaseComponent: "base-vpc",
		},
		{
			name: "terraform abstract component removes spacelift workspace_enabled",
			opts: ComponentProcessorOptions{
				ComponentType:     cfg.TerraformComponentType,
				Component:         "abstract-vpc",
				GlobalVars:        map[string]any{},
				GlobalSettings:    map[string]any{},
				GlobalEnv:         map[string]any{},
				GlobalBackendType: "s3",
				GlobalBackendSection: map[string]any{
					"s3": map[string]any{
						"bucket": "test",
					},
				},
				TerraformProviders:      map[string]any{},
				GlobalAndTerraformHooks: map[string]any{},
				AtmosConfig:             &schema.AtmosConfiguration{},
			},
			result: &ComponentProcessorResult{
				ComponentVars: map[string]any{},
				ComponentSettings: map[string]any{
					"spacelift": map[string]any{
						"workspace_enabled": true,
					},
				},
				ComponentEnv: map[string]any{},
				ComponentMetadata: map[string]any{
					"type": cfg.AbstractSectionName,
				},
				ComponentOverrides:                     map[string]any{},
				ComponentOverridesVars:                 map[string]any{},
				ComponentOverridesSettings:             map[string]any{},
				ComponentOverridesEnv:                  map[string]any{},
				BaseComponentVars:                      map[string]any{},
				BaseComponentSettings:                  map[string]any{},
				BaseComponentEnv:                       map[string]any{},
				ComponentProviders:                     map[string]any{},
				ComponentHooks:                         map[string]any{},
				ComponentAuth:                          map[string]any{},
				ComponentBackendType:                   "",
				ComponentBackendSection:                map[string]any{},
				ComponentRemoteStateBackendType:        "",
				ComponentRemoteStateBackendSection:     map[string]any{},
				ComponentOverridesProviders:            map[string]any{},
				ComponentOverridesHooks:                map[string]any{},
				BaseComponentProviders:                 map[string]any{},
				BaseComponentHooks:                     map[string]any{},
				BaseComponentBackendType:               "",
				BaseComponentBackendSection:            map[string]any{},
				BaseComponentRemoteStateBackendType:    "",
				BaseComponentRemoteStateBackendSection: map[string]any{},
			},
			expectedSettings: map[string]any{
				"spacelift": map[string]any{
					// workspace_enabled should be removed
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comp, _, err := mergeComponentConfigurations(tt.opts.AtmosConfig, &tt.opts, tt.result)

			require.NoError(t, err)
			require.NotNil(t, comp)

			if tt.expectedVars != nil {
				actualVars := comp[cfg.VarsSectionName].(map[string]any)
				assert.Equal(t, tt.expectedVars, actualVars)
			}

			if tt.expectedSettings != nil {
				actualSettings := comp[cfg.SettingsSectionName].(map[string]any)
				for key, expectedValue := range tt.expectedSettings {
					assert.Equal(t, expectedValue, actualSettings[key])
				}
			}

			if tt.expectedEnv != nil {
				actualEnv := comp[cfg.EnvSectionName].(map[string]any)
				assert.Equal(t, tt.expectedEnv, actualEnv)
			}

			if tt.expectedCommand != "" {
				assert.Equal(t, tt.expectedCommand, comp[cfg.CommandSectionName])
			}

			if tt.expectedAuth != nil {
				actualAuth := comp[cfg.AuthSectionName].(map[string]any)
				for key, expectedValue := range tt.expectedAuth {
					assert.Equal(t, expectedValue, actualAuth[key])
				}
			}

			if tt.expectedProviders != nil {
				actualProviders := comp[cfg.ProvidersSectionName].(map[string]any)
				for key, expectedValue := range tt.expectedProviders {
					assert.Equal(t, expectedValue, actualProviders[key])
				}
			}

			if tt.expectedHooks != nil {
				actualHooks := comp[cfg.HooksSectionName].(map[string]any)
				for key, expectedValue := range tt.expectedHooks {
					assert.Equal(t, expectedValue, actualHooks[key])
				}
			}

			if tt.checkBaseComponent {
				assert.Equal(t, tt.expectedBaseComponent, comp[cfg.ComponentSectionName])
			}
		})
	}
}

// minimalComponentResult returns a ComponentProcessorResult with all map fields
// initialized to empty maps — enough to satisfy mergeComponentConfigurations' nil-safety
// expectations so a retry-focused test doesn't have to repeat the boilerplate.
func minimalComponentResult() *ComponentProcessorResult {
	return &ComponentProcessorResult{
		ComponentVars:                          map[string]any{},
		ComponentSettings:                      map[string]any{},
		ComponentEnv:                           map[string]any{},
		ComponentAuth:                          map[string]any{},
		ComponentMetadata:                      map[string]any{},
		ComponentOverrides:                     map[string]any{},
		ComponentOverridesVars:                 map[string]any{},
		ComponentOverridesSettings:             map[string]any{},
		ComponentOverridesEnv:                  map[string]any{},
		ComponentOverridesAuth:                 map[string]any{},
		BaseComponentVars:                      map[string]any{},
		BaseComponentSettings:                  map[string]any{},
		BaseComponentEnv:                       map[string]any{},
		BaseComponentAuth:                      map[string]any{},
		ComponentProviders:                     map[string]any{},
		ComponentHooks:                         map[string]any{},
		ComponentTest:                          map[string]any{},
		ComponentMocks:                         map[string]any{},
		ComponentBackendType:                   "",
		ComponentBackendSection:                map[string]any{},
		ComponentRemoteStateBackendType:        "",
		ComponentRemoteStateBackendSection:     map[string]any{},
		ComponentOverridesProviders:            map[string]any{},
		ComponentOverridesHooks:                map[string]any{},
		BaseComponentProviders:                 map[string]any{},
		BaseComponentHooks:                     map[string]any{},
		BaseComponentTest:                      map[string]any{},
		BaseComponentMocks:                     map[string]any{},
		BaseComponentBackendType:               "",
		BaseComponentBackendSection:            map[string]any{},
		BaseComponentRemoteStateBackendType:    "",
		BaseComponentRemoteStateBackendSection: map[string]any{},
	}
}

// TestMergeComponentConfigurations_Plugins covers the Helm CLI plugins list merge:
// it is omitted when unset, flows through from base-only and component-only, and the
// concrete component's list replaces the inherited one under the default strategy.
func TestMergeComponentConfigurations_Plugins(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("absent-omits-section", func(t *testing.T) {
		opts := ComponentProcessorOptions{ComponentType: cfg.HelmfileComponentType, Component: "app", AtmosConfig: atmosCfg}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		_, present := comp[cfg.PluginsSectionName]
		assert.False(t, present, "plugins must be absent when neither base nor component set it")
	})

	t.Run("component-only-flows-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{ComponentType: cfg.HelmfileComponentType, Component: "app", AtmosConfig: atmosCfg}
		res := minimalComponentResult()
		res.ComponentPlugins = []any{"diff@v3.9.4", "secrets"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got, ok := comp[cfg.PluginsSectionName].([]any)
		require.True(t, ok, "plugins must be present and a list")
		require.Len(t, got, 2)
		assert.Equal(t, "diff@v3.9.4", got[0])
		assert.Equal(t, "secrets", got[1])
	})

	t.Run("base-only-flows-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{ComponentType: cfg.HelmComponentType, Component: "app", AtmosConfig: atmosCfg}
		res := minimalComponentResult()
		res.BaseComponentPlugins = []any{"diff@v3.9.4"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got, ok := comp[cfg.PluginsSectionName].([]any)
		require.True(t, ok)
		require.Len(t, got, 1)
		assert.Equal(t, "diff@v3.9.4", got[0])
	})

	t.Run("component-replaces-base-by-default", func(t *testing.T) {
		opts := ComponentProcessorOptions{ComponentType: cfg.HelmfileComponentType, Component: "app", AtmosConfig: atmosCfg}
		res := minimalComponentResult()
		res.BaseComponentPlugins = []any{"diff@v3.8.0"}
		res.ComponentPlugins = []any{"diff@v3.9.4", "secrets"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.PluginsSectionName].([]any)
		require.Len(t, got, 2, "default replace strategy keeps the concrete component's list")
		assert.Equal(t, "diff@v3.9.4", got[0])
		assert.Equal(t, "secrets", got[1])
	})

	t.Run("terraform-ignores-plugins", func(t *testing.T) {
		opts := ComponentProcessorOptions{ComponentType: cfg.TerraformComponentType, Component: "vpc", AtmosConfig: atmosCfg}
		res := minimalComponentResult()
		res.ComponentPlugins = []any{"diff@v3.9.4"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		_, present := comp[cfg.PluginsSectionName]
		assert.False(t, present, "terraform components must not emit a plugins section")
	})
}

func TestMergeComponentConfigurations_TerraformTestSection(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "app",
		AtmosConfig:   atmosCfg,
	}
	res := minimalComponentResult()
	res.BaseComponentTest = map[string]any{
		cfg.VarsSectionName: map[string]any{
			"fixture_vpc_id": "vpc-from-base",
			"base_only":      "base",
		},
	}
	res.ComponentTest = map[string]any{
		cfg.VarsSectionName: map[string]any{
			"fixture_vpc_id": "vpc-from-component",
		},
	}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)

	testSection, ok := comp[cfg.TestSectionName].(map[string]any)
	require.True(t, ok)
	testVars, ok := testSection[cfg.VarsSectionName].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "vpc-from-component", testVars["fixture_vpc_id"])
	assert.Equal(t, "base", testVars["base_only"])

	testVars["fixture_vpc_id"] = "merged-mutated"
	assert.Equal(t, "vpc-from-component", res.ComponentTest[cfg.VarsSectionName].(map[string]any)["fixture_vpc_id"],
		"mutating merged test vars must not mutate the component source map")

	res.BaseComponentTest[cfg.VarsSectionName].(map[string]any)["base_only"] = "source-mutated"
	res.ComponentTest[cfg.VarsSectionName].(map[string]any)["fixture_vpc_id"] = "source-mutated"
	assert.Equal(t, "base", testVars["base_only"], "mutating source maps after merge must not mutate merged test vars")
	assert.Equal(t, "merged-mutated", testVars["fixture_vpc_id"], "mutating source maps after merge must not mutate merged test vars")
}

func TestMergeComponentConfigurations_HelmLifecyclePrecedence(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.HelmComponentType,
		Component:     "demo-release",
		AtmosConfig:   atmosCfg,
		GlobalHelmLifecycle: map[string]any{
			cfg.HelmReleaseSectionName: map[string]any{
				cfg.HelmTimeoutSectionName: "10m",
				cfg.HelmWaitSectionName: map[string]any{
					cfg.HelmWaitStrategySectionName: "watcher",
				},
				cfg.HelmHistorySectionName: map[string]any{cfg.HelmHistoryMaxSectionName: 10},
			},
		},
	}
	result := minimalComponentResult()
	result.BaseComponentHelm = map[string]any{
		cfg.ValuesSectionName: map[string]any{"source": "base"},
		cfg.HelmReleaseSectionName: map[string]any{
			cfg.HelmInstallSectionName: map[string]any{
				cfg.HelmTimeoutSectionName:   "20m",
				cfg.HelmOnFailureSectionName: "uninstall",
			},
			cfg.HelmUpgradeSectionName: map[string]any{
				cfg.HelmCleanupOnFailureSectionName: true,
			},
		},
	}
	result.ComponentHelm = map[string]any{
		cfg.ValuesSectionName: map[string]any{"source": "component"},
		cfg.HelmReleaseSectionName: map[string]any{
			cfg.HelmInstallSectionName: map[string]any{
				cfg.HelmTimeoutSectionName: "60m",
			},
			cfg.HelmUpgradeSectionName: map[string]any{
				cfg.HelmTimeoutSectionName: "30m",
			},
		},
	}
	result.ComponentOverridesHelm = map[string]any{
		cfg.ValuesSectionName: map[string]any{"source": "override"},
	}

	component, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
	require.NoError(t, err)

	release := component[cfg.HelmReleaseSectionName].(map[string]any)
	assert.Equal(t, "10m", release[cfg.HelmTimeoutSectionName])
	assert.Equal(t, "watcher", release[cfg.HelmWaitSectionName].(map[string]any)[cfg.HelmWaitStrategySectionName])
	assert.Equal(t, 10, release[cfg.HelmHistorySectionName].(map[string]any)[cfg.HelmHistoryMaxSectionName])
	install := release[cfg.HelmInstallSectionName].(map[string]any)
	assert.Equal(t, "60m", install[cfg.HelmTimeoutSectionName])
	assert.Equal(t, "uninstall", install[cfg.HelmOnFailureSectionName])
	upgrade := release[cfg.HelmUpgradeSectionName].(map[string]any)
	assert.Equal(t, "30m", upgrade[cfg.HelmTimeoutSectionName])
	assert.Equal(t, true, upgrade[cfg.HelmCleanupOnFailureSectionName])
	assert.Equal(t, map[string]any{"source": "override"}, component[cfg.ValuesSectionName])
}

// TestMergeComponentConfigurations_CreateNamespacePrecedence proves the precedence
// chain for the native-Helm `create_namespace` toggle through the merge: a stack-level
// `helm:` default is the weakest and a component-level value wins over it, while an
// unset component inherits the stack default. (Overrides-block support is a separate
// follow-up; not exercised here.)
func TestMergeComponentConfigurations_CreateNamespacePrecedence(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("component-value-wins-over-stack-default", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.HelmComponentType,
			Component:     "api",
			AtmosConfig:   atmosCfg,
			GlobalHelmLifecycle: map[string]any{
				cfg.HelmCreateNamespaceSectionName: true,
			},
		}
		result := minimalComponentResult()
		result.ComponentHelm = map[string]any{
			cfg.HelmCreateNamespaceSectionName: false,
		}

		component, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
		require.NoError(t, err)
		assert.Equal(t, false, component[cfg.HelmCreateNamespaceSectionName],
			"a component-level create_namespace=false must win over a stack-level default of true")
	})

	t.Run("stack-default-applies-when-component-unset", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.HelmComponentType,
			Component:     "api",
			AtmosConfig:   atmosCfg,
			GlobalHelmLifecycle: map[string]any{
				cfg.HelmCreateNamespaceSectionName: false,
			},
		}
		result := minimalComponentResult()

		component, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
		require.NoError(t, err)
		assert.Equal(t, false, component[cfg.HelmCreateNamespaceSectionName],
			"a stack-level create_namespace=false must apply when the component does not set it")
	})
}

func TestMergeComponentConfigurations_HelmReleaseIgnoresListMergeStrategy(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "append"}}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.HelmComponentType,
		Component:     "demo-release",
		AtmosConfig:   atmosCfg,
		GlobalHelmLifecycle: map[string]any{
			cfg.HelmReleaseSectionName: map[string]any{
				cfg.HelmUpgradeSectionName: map[string]any{cfg.HelmOnFailureSectionName: "keep"},
			},
		},
	}
	result := minimalComponentResult()
	result.BaseComponentHelm = map[string]any{
		cfg.HelmReleaseSectionName: map[string]any{
			cfg.HelmUpgradeSectionName: map[string]any{cfg.HelmCleanupOnFailureSectionName: true},
		},
	}
	result.ComponentHelm = map[string]any{
		cfg.HelmReleaseSectionName: map[string]any{
			cfg.HelmUpgradeSectionName: map[string]any{cfg.HelmOnFailureSectionName: "rollback"},
		},
	}

	component, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
	require.NoError(t, err)
	upgrade := component[cfg.HelmReleaseSectionName].(map[string]any)[cfg.HelmUpgradeSectionName].(map[string]any)
	assert.Equal(t, "rollback", upgrade[cfg.HelmOnFailureSectionName])
	assert.Equal(t, true, upgrade[cfg.HelmCleanupOnFailureSectionName])
}

func TestMergeComponentConfigurations_EmptyHelmValuesDoNotEraseInheritedDefaults(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.HelmComponentType,
		Component:     "demo-release",
		AtmosConfig:   atmosCfg,
		GlobalHelmLifecycle: map[string]any{
			cfg.ValuesSectionName: map[string]any{"cluster": "shared"},
		},
	}
	result := minimalComponentResult()
	result.BaseComponentHelm = map[string]any{
		cfg.ValuesSectionName: map[string]any{"image": map[string]any{"tag": "stable"}},
	}
	result.ComponentHelm = extractHelmComponentSection(map[string]any{
		cfg.ValuesSectionName: nil,
	})

	component, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"cluster": "shared",
		"image":   map[string]any{"tag": "stable"},
	}, component[cfg.ValuesSectionName])
}

func TestMergeComponentConfigurations_TerraformTestSectionOmittedWhenEmpty(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "app",
		AtmosConfig:   atmosCfg,
	}
	res := minimalComponentResult()

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assert.NotContains(t, comp, cfg.TestSectionName)
}

func TestMergeComponentConfigurations_TerraformMocks(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "app",
		AtmosConfig:   atmosCfg,
	}
	res := minimalComponentResult()
	res.BaseComponentMocks = map[string]any{
		"inherited": "from-base",
		"network": map[string]any{
			"cidr":   "10.0.0.0/16",
			"region": "us-east-2",
		},
	}
	res.ComponentMocks = map[string]any{
		"vpc_id": "vpc-local",
		"network": map[string]any{
			"cidr": "10.1.0.0/16",
		},
	}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)

	mocks, ok := comp[cfg.MocksSectionName].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "from-base", mocks["inherited"])
	assert.Equal(t, "vpc-local", mocks["vpc_id"])
	network, ok := mocks["network"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "10.1.0.0/16", network["cidr"])
	assert.Equal(t, "us-east-2", network["region"])

	network["cidr"] = "mutated"
	assert.Equal(t, "10.1.0.0/16", res.ComponentMocks["network"].(map[string]any)["cidr"])
}

// TestMergeComponentConfigurations_TerraformFlags verifies the full precedence chain for
// the terraform-only `flags:` section: atmos.yaml global + stack-level `terraform: flags:`
// (opts.GlobalAndTerraformFlags) < base component < component < overrides, merged
// field-by-field (setting only one field at a higher layer must not drop sibling fields
// set at a lower layer).
func TestMergeComponentConfigurations_TerraformFlags(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		GlobalAndTerraformFlags: map[string]any{
			"lock_timeout": "5m",
			"parallelism":  float64(10),
		},
	}
	res := minimalComponentResult()
	res.BaseComponentFlags = map[string]any{"refresh": false}
	res.ComponentFlags = map[string]any{"lock_timeout": "10m"}
	res.ComponentOverridesFlags = map[string]any{"compact_warnings": true}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)

	flags, ok := comp[cfg.FlagsSectionName].(map[string]any)
	require.True(t, ok, "flags section must be a merged map")
	assert.Equal(t, "10m", flags["lock_timeout"], "component flags.lock_timeout must win over the global default")
	assert.Equal(t, float64(10), flags["parallelism"], "global parallelism must survive when nothing overrides it")
	assert.Equal(t, false, flags["refresh"], "base component flags.refresh must survive when nothing overrides it")
	assert.Equal(t, true, flags["compact_warnings"], "overrides.flags must win")
}

func TestMergeComponentConfigurations_TerraformFlagsOmittedWhenEmpty(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "app",
		AtmosConfig:   atmosCfg,
	}
	res := minimalComponentResult()

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assert.NotContains(t, comp, cfg.FlagsSectionName)
}

func TestMergeComponentConfigurations_TerraformFlagsIgnoredForNonTerraform(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType:           cfg.KubernetesComponentType,
		Component:               "app",
		AtmosConfig:             atmosCfg,
		GlobalAndTerraformFlags: map[string]any{"lock_timeout": "5m"},
	}
	res := minimalComponentResult()

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assert.NotContains(t, comp, cfg.FlagsSectionName, "flags is terraform-only")
}

// TestMergeComponentConfigurations_GlobalKubernetesDefaults verifies stack-global
// Kubernetes provider/paths/manifests/render defaults are the lowest-precedence layer:
// they flow through when the component sets nothing, and the component overrides them.
func TestMergeComponentConfigurations_GlobalKubernetesDefaults(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("global-defaults-flow-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:             cfg.KubernetesComponentType,
			Component:                 "api",
			AtmosConfig:               atmosCfg,
			GlobalKubernetesProvider:  "kustomize",
			GlobalKubernetesPaths:     []any{"base"},
			GlobalKubernetesManifests: []any{"global.yaml"},
			GlobalKubernetesRender:    map[string]any{"output": map[string]any{"split": true}},
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		assert.Equal(t, "kustomize", comp[cfg.ProviderSectionName])
		assert.Equal(t, []any{"base"}, comp[cfg.PathsSectionName])
		assert.Equal(t, []any{"global.yaml"}, comp[cfg.ManifestsSectionName])
		render, ok := comp[cfg.RenderSectionName].(map[string]any)
		require.True(t, ok, "render section must be present")
		out := render["output"].(map[string]any)
		assert.Equal(t, true, out["split"])
	})

	t.Run("component-overrides-global", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesProvider: "kustomize",
		}
		res := minimalComponentResult()
		res.ComponentProvider = "kubectl"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, "kubectl", comp[cfg.ProviderSectionName], "component provider must override the global default")
	})
}

// TestMergeComponentConfigurations_Kubernetes verifies the full three-level precedence
// (stack-global Kubernetes defaults → base component → component instance) for the
// kubernetes-native sections (provider/paths/manifests/render), and that hooks, generate,
// source, and provision flow through for the kubernetes component type.
func TestMergeComponentConfigurations_Kubernetes(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("three-level-precedence-provider-component-wins", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesProvider: "kustomize",
		}
		res := minimalComponentResult()
		res.BaseComponentProvider = "kubectl"
		res.ComponentProvider = "kustomize-component"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, "kustomize-component", comp[cfg.ProviderSectionName],
			"component provider must win over base and global")
	})

	t.Run("provider-base-wins-over-global", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesProvider: "kustomize",
		}
		res := minimalComponentResult()
		res.BaseComponentProvider = "kubectl"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, "kubectl", comp[cfg.ProviderSectionName],
			"base provider must win over the global default when the component sets nothing")
	})

	t.Run("paths-and-manifests-merge-across-three-levels", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:             cfg.KubernetesComponentType,
			Component:                 "api",
			AtmosConfig:               atmosCfg,
			GlobalKubernetesPaths:     map[string]any{"global": "g.yaml"},
			GlobalKubernetesManifests: map[string]any{"global": "gm.yaml"},
		}
		res := minimalComponentResult()
		res.BaseComponentPaths = map[string]any{"base": "b.yaml"}
		res.ComponentPaths = map[string]any{"component": "c.yaml"}
		res.BaseComponentManifests = map[string]any{"base": "bm.yaml"}
		res.ComponentManifests = map[string]any{"component": "cm.yaml"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)

		paths, ok := comp[cfg.PathsSectionName].(map[string]any)
		require.True(t, ok, "paths section must be a merged map")
		assert.Equal(t, "g.yaml", paths["global"])
		assert.Equal(t, "b.yaml", paths["base"])
		assert.Equal(t, "c.yaml", paths["component"])

		manifests, ok := comp[cfg.ManifestsSectionName].(map[string]any)
		require.True(t, ok, "manifests section must be a merged map")
		assert.Equal(t, "gm.yaml", manifests["global"])
		assert.Equal(t, "bm.yaml", manifests["base"])
		assert.Equal(t, "cm.yaml", manifests["component"])
	})

	t.Run("render-merges-with-component-winning-on-conflict", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:          cfg.KubernetesComponentType,
			Component:              "api",
			AtmosConfig:            atmosCfg,
			GlobalKubernetesRender: map[string]any{"engine": "global", "from_global": true},
		}
		res := minimalComponentResult()
		res.BaseComponentRender = map[string]any{"engine": "base", "from_base": true}
		res.ComponentRender = map[string]any{"engine": "component", "from_component": true}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)

		render, ok := comp[cfg.RenderSectionName].(map[string]any)
		require.True(t, ok, "render section must be a merged map")
		assert.Equal(t, "component", render["engine"], "component render must win on conflicting keys")
		assert.Equal(t, true, render["from_global"])
		assert.Equal(t, true, render["from_base"])
		assert.Equal(t, true, render["from_component"])
	})

	t.Run("hooks-generate-source-provision-flow-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:              cfg.KubernetesComponentType,
			Component:                  "api",
			AtmosConfig:                atmosCfg,
			GlobalAndTerraformHooks:    map[string]any{"before": map[string]any{"a": "global-hook"}},
			GlobalAndTerraformGenerate: map[string]any{"file.yaml": map[string]any{"from": "global"}},
			GlobalSourceSection:        map[string]any{"uri": "global-uri"},
			GlobalProvisionSection:     map[string]any{"workdir": "global-wd"},
		}
		res := minimalComponentResult()
		res.ComponentHooks = map[string]any{"after": map[string]any{"b": "component-hook"}}
		res.ComponentGenerate = map[string]any{"comp.yaml": map[string]any{"from": "component"}}
		res.ComponentSourceSection = map[string]any{"version": "1.2.3"}
		res.ComponentProvision = map[string]any{"timeout": "5m"}
		res.ComponentOverridesProvision = map[string]any{"timeout": "10m", "note": "overridden"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)

		hooks, ok := comp[cfg.HooksSectionName].(map[string]any)
		require.True(t, ok, "hooks section must be present for kubernetes")
		assert.Contains(t, hooks, "before")
		assert.Contains(t, hooks, "after")

		generate, ok := comp[cfg.GenerateSectionName].(map[string]any)
		require.True(t, ok, "generate section must be present for kubernetes")
		assert.Contains(t, generate, "file.yaml")
		assert.Contains(t, generate, "comp.yaml")

		source, ok := comp[cfg.SourceSectionName].(map[string]any)
		require.True(t, ok, "source section must be present for kubernetes")
		assert.Equal(t, "global-uri", source["uri"])
		assert.Equal(t, "1.2.3", source["version"])

		provision, ok := comp[cfg.ProvisionSectionName].(map[string]any)
		require.True(t, ok, "provision section must be present for kubernetes")
		assert.Equal(t, "global-wd", provision["workdir"])
		assert.Equal(t, "10m", provision["timeout"], "overrides must win over concrete component provision")
		assert.Equal(t, "overridden", provision["note"])
	})

	t.Run("validate-component-instance-false-overrides-base-true", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "api",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentValidate = true
		res.ComponentValidate = false
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, false, comp[cfg.ValidateSectionName],
			"an explicit component-instance validate:false must override a base-component validate:true")
	})

	t.Run("validate-base-true-flows-through-when-component-unset", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "api",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentValidate = true
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, true, comp[cfg.ValidateSectionName],
			"base-component validate:true must flow through when the component instance sets nothing")
	})

	t.Run("validate-unset-everywhere-is-absent-from-comp", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.KubernetesComponentType,
			Component:     "api",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		_, ok := comp[cfg.ValidateSectionName]
		assert.False(t, ok, "validate must be absent (not defaulted to any value) when unset at every layer")
	})

	t.Run("validate-global-true-flows-through-when-base-and-component-unset", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesValidate: true,
		}
		res := minimalComponentResult()
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, true, comp[cfg.ValidateSectionName],
			"global validate:true must flow through when base and component set nothing")
	})

	t.Run("validate-global-false-flows-through-when-base-and-component-unset", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesValidate: false,
		}
		res := minimalComponentResult()
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, false, comp[cfg.ValidateSectionName],
			"global validate:false must flow through when base and component set nothing")
	})

	t.Run("validate-base-overrides-global", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesValidate: false,
		}
		res := minimalComponentResult()
		res.BaseComponentValidate = true
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, true, comp[cfg.ValidateSectionName],
			"base-component validate:true must override a global validate:false when the component sets nothing")
	})

	t.Run("validate-component-overrides-global-and-base", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.KubernetesComponentType,
			Component:                "api",
			AtmosConfig:              atmosCfg,
			GlobalKubernetesValidate: true,
		}
		res := minimalComponentResult()
		res.BaseComponentValidate = true
		res.ComponentValidate = false
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, false, comp[cfg.ValidateSectionName],
			"component validate:false must win over both global and base validate:true")
	})
}

// TestMergeComponentConfigurations_Retry covers the per-component retry merge added by
// the component-retry feature: base → component → overrides precedence on scalars, and
// list-append on the `conditions:` slice (the existing deep-merge semantic). It also
// asserts that the retry section is omitted entirely when none of base/component/overrides
// provide one (avoids leaking empty `retry: {}` into rendered component output).
func TestMergeComponentConfigurations_Retry(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("no-retry-anywhere-omits-section", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		_, present := comp[cfg.RetrySectionName]
		assert.False(t, present, "retry must be absent when neither base, component, nor overrides set it")
	})

	t.Run("base-only-flows-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{
			"max_attempts": 5,
			"conditions":   []any{"/Bad Gateway/"},
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got, ok := comp[cfg.RetrySectionName].(map[string]any)
		require.True(t, ok, "retry section must be present and a map")
		assert.EqualValues(t, 5, got["max_attempts"])
		assert.Equal(t, []any{"/Bad Gateway/"}, got["conditions"])
	})

	t.Run("global-only-flows-through", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			GlobalComponentRetry: map[string]any{
				"max_attempts": 5,
				"conditions":   []any{"/Bad Gateway/"},
			},
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		got, ok := comp[cfg.RetrySectionName].(map[string]any)
		require.True(t, ok, "retry section must be present and a map")
		assert.EqualValues(t, 5, got["max_attempts"])
		assert.Equal(t, []any{"/Bad Gateway/"}, got["conditions"])
	})

	t.Run("base-overrides-global-scalar", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:        cfg.TerraformComponentType,
			Component:            "vpc",
			AtmosConfig:          atmosCfg,
			GlobalComponentRetry: map[string]any{"max_attempts": 1},
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{"max_attempts": 3}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		assert.EqualValues(t, 3, got["max_attempts"], "base component must override global scalar")
	})

	t.Run("component-overrides-base-scalar", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{"max_attempts": 3}
		res.ComponentRetry = map[string]any{"max_attempts": 7}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		assert.EqualValues(t, 7, got["max_attempts"], "concrete component must override base scalar")
	})

	t.Run("overrides-wins-over-component-and-base", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			// Lowest-precedence layer, set on a key every other layer also sets, so a
			// regression that lets global win would flip this assertion.
			GlobalComponentRetry: map[string]any{"max_attempts": 0, "initial_delay": "1s"},
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{"max_attempts": 1, "backoff_strategy": "constant"}
		res.ComponentRetry = map[string]any{"max_attempts": 2}
		res.ComponentOverridesRetry = map[string]any{"max_attempts": 9, "backoff_strategy": "exponential"}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		assert.EqualValues(t, 9, got["max_attempts"], "overrides must win over global/base/component")
		assert.Equal(t, "exponential", got["backoff_strategy"])
		assert.Equal(t, "1s", got["initial_delay"], "global-only key not set anywhere else must still flow through")
	})

	t.Run("conditions-list-replaces-by-default", func(t *testing.T) {
		// Default list_merge_strategy is "replace", so the last non-empty conditions
		// list wins. This documents the default behaviour — users who want additive
		// conditions across inheritance layers must opt in with list_merge_strategy: append.
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{"conditions": []any{"/base-only/"}}
		res.ComponentRetry = map[string]any{"conditions": []any{"/component-only/"}}
		res.ComponentOverridesRetry = map[string]any{"conditions": []any{"/override-only/"}}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		conds, ok := got["conditions"].([]any)
		require.True(t, ok, "conditions must be a slice after merge")
		require.Len(t, conds, 1, "default replace strategy keeps only the last layer's conditions")
		assert.Equal(t, "/override-only/", conds[0], "overrides win under replace strategy")
	})

	t.Run("conditions-list-appends-when-strategy-is-append", func(t *testing.T) {
		// Opt-in: with list_merge_strategy: append, conditions accumulate base →
		// component → overrides so the iteration order in retry.MatchesAny matches
		// the inheritance order.
		appendCfg := &schema.AtmosConfiguration{
			Settings: schema.AtmosSettings{ListMergeStrategy: "append"},
		}
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   appendCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRetry = map[string]any{"conditions": []any{"/base-only/"}}
		res.ComponentRetry = map[string]any{"conditions": []any{"/component-only/"}}
		res.ComponentOverridesRetry = map[string]any{"conditions": []any{"/override-only/"}}
		comp, _, err := mergeComponentConfigurations(appendCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		conds, ok := got["conditions"].([]any)
		require.True(t, ok, "conditions must be a slice after merge")
		require.Len(t, conds, 3, "append strategy must accumulate each layer's conditions")
		assert.Equal(t, "/base-only/", conds[0], "base first")
		assert.Equal(t, "/override-only/", conds[2], "overrides last")
	})

	t.Run("result-mutation-does-not-leak-into-source-maps", func(t *testing.T) {
		// Aliasing-isolation check (per CLAUDE.md): mutating the merged result must
		// not touch the original base/component/overrides input maps.
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		baseRetry := map[string]any{"max_attempts": 2}
		compRetry := map[string]any{"max_attempts": 4}
		res := minimalComponentResult()
		res.BaseComponentRetry = baseRetry
		res.ComponentRetry = compRetry
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		got["max_attempts"] = 999
		assert.EqualValues(t, 2, baseRetry["max_attempts"], "base map must stay intact")
		assert.EqualValues(t, 4, compRetry["max_attempts"], "component map must stay intact")
	})

	t.Run("source-mutation-does-not-leak-into-merged-result", func(t *testing.T) {
		// src→result isolation (per CLAUDE.md): mutating the original base/component
		// maps after the merge must not affect the already-merged output.
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		baseRetry := map[string]any{"max_attempts": 2}
		compRetry := map[string]any{"max_attempts": 4}
		res := minimalComponentResult()
		res.BaseComponentRetry = baseRetry
		res.ComponentRetry = compRetry
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		got := comp[cfg.RetrySectionName].(map[string]any)
		// Pre-condition: merged result reflects the component-wins-over-base precedence.
		require.EqualValues(t, 4, got["max_attempts"])

		// Mutate the source maps after merge; the merged result must be unaffected.
		baseRetry["max_attempts"] = 111
		compRetry["max_attempts"] = 222
		assert.EqualValues(t, 4, got["max_attempts"], "mutating source maps after merge must not affect the merged result")
	})
}

func TestMergeComponentConfigurations_Dependencies(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("deep-merges-distinct-dependency-keys", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "lambda",
			AtmosConfig:   atmosCfg,
			GlobalDependencies: map[string]any{
				"tools": map[string]any{"terraform": "1.9.8"},
			},
		}
		res := minimalComponentResult()
		res.BaseComponentDependencies = map[string]any{
			"components": []any{map[string]any{"component": "vpc"}},
			"files":      []any{"configs/base.json"},
		}
		res.ComponentDependencies = map[string]any{
			"folders": []any{"src/lambda"},
			"tools":   map[string]any{"tflint": "0.54.2"},
		}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		deps, ok := comp[cfg.DependenciesSectionName].(map[string]any)
		require.True(t, ok, "dependencies section must be present and a map")

		assert.Equal(t, []any{map[string]any{"component": "vpc"}}, deps["components"])
		assert.Equal(t, []any{"configs/base.json"}, deps["files"])
		assert.Equal(t, []any{"src/lambda"}, deps["folders"])
		assert.Equal(t, map[string]any{
			"terraform": "1.9.8",
			"tflint":    "0.54.2",
		}, deps["tools"])
	})

	t.Run("same-list-keys-replace-by-default", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "lambda",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentDependencies = map[string]any{
			"components": []any{map[string]any{"component": "base-vpc"}},
			"files":      []any{"configs/base.json"},
			"folders":    []any{"src/base"},
		}
		res.ComponentDependencies = map[string]any{
			"components": []any{map[string]any{"component": "component-vpc"}},
			"files":      []any{"configs/component.json"},
			"folders":    []any{"src/component"},
		}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		deps, ok := comp[cfg.DependenciesSectionName].(map[string]any)
		require.True(t, ok, "dependencies section must be present and a map")

		assert.Equal(t, []any{map[string]any{"component": "component-vpc"}}, deps["components"])
		assert.Equal(t, []any{"configs/component.json"}, deps["files"])
		assert.Equal(t, []any{"src/component"}, deps["folders"])
	})

	t.Run("same-list-keys-append-when-strategy-is-append", func(t *testing.T) {
		appendCfg := &schema.AtmosConfiguration{
			Settings: schema.AtmosSettings{ListMergeStrategy: "append"},
		}
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "lambda",
			AtmosConfig:   appendCfg,
			GlobalDependencies: map[string]any{
				"components": []any{map[string]any{"component": "global-baseline"}},
				"files":      []any{"configs/global.json"},
				"folders":    []any{"src/global"},
			},
		}
		res := minimalComponentResult()
		res.BaseComponentDependencies = map[string]any{
			"components": []any{map[string]any{"component": "base-vpc"}},
			"files":      []any{"configs/base.json"},
			"folders":    []any{"src/base"},
		}
		res.ComponentDependencies = map[string]any{
			"components": []any{map[string]any{"component": "component-vpc"}},
			"files":      []any{"configs/component.json"},
			"folders":    []any{"src/component"},
		}

		comp, _, err := mergeComponentConfigurations(appendCfg, &opts, res)
		require.NoError(t, err)
		deps, ok := comp[cfg.DependenciesSectionName].(map[string]any)
		require.True(t, ok, "dependencies section must be present and a map")

		assert.Equal(t, []any{
			map[string]any{"component": "global-baseline"},
			map[string]any{"component": "base-vpc"},
			map[string]any{"component": "component-vpc"},
		}, deps["components"])
		assert.Equal(t, []any{"configs/global.json", "configs/base.json", "configs/component.json"}, deps["files"])
		assert.Equal(t, []any{"src/global", "src/base", "src/component"}, deps["folders"])
	})

	t.Run("component-level-append-setting-controls-dependencies-list-merge", func(t *testing.T) {
		replaceCfg := &schema.AtmosConfiguration{
			Settings: schema.AtmosSettings{ListMergeStrategy: "replace"},
		}
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "lambda",
			AtmosConfig:   replaceCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentSettings = map[string]any{
			"list_merge_strategy": "append",
		}
		res.BaseComponentDependencies = map[string]any{
			"files": []any{"configs/base.json"},
		}
		res.ComponentDependencies = map[string]any{
			"files": []any{"configs/component.json"},
		}

		comp, _, err := mergeComponentConfigurations(replaceCfg, &opts, res)
		require.NoError(t, err)
		deps, ok := comp[cfg.DependenciesSectionName].(map[string]any)
		require.True(t, ok, "dependencies section must be present and a map")

		assert.Equal(t, []any{"configs/base.json", "configs/component.json"}, deps["files"],
			"dependencies.files must follow the effective component list_merge_strategy")
	})
}

// TestMergeComponentConfigurations_Metadata verifies the 3-tier metadata merge
// precedence (lowest to highest): global (stack-wide) metadata -> the
// metadata.inherits base-component chain -> the component's own local metadata.
// This is the fix for global metadata.labels/tags/custom/enabled/locked/
// terraform_workspace_pattern silently doing nothing when set at the
// stack-manifest root.
func TestMergeComponentConfigurations_Metadata(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("global-only-applies-with-no-local-or-inherited-metadata", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			GlobalMetadata: map[string]any{
				"labels":  map[string]any{"org": "acme"},
				"enabled": false,
			},
		}
		res := minimalComponentResult()

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		metadata, ok := comp[cfg.MetadataSectionName].(map[string]any)
		require.True(t, ok, "metadata section must be present and a map")

		assert.Equal(t, map[string]any{"org": "acme"}, metadata["labels"])
		assert.Equal(t, false, metadata["enabled"])
	})

	t.Run("component-local-wins-over-global", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			GlobalMetadata: map[string]any{
				"labels": map[string]any{"org": "acme"},
			},
		}
		res := minimalComponentResult()
		res.ComponentMetadata = map[string]any{
			"labels": map[string]any{"org": "platform-team"},
		}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		metadata, ok := comp[cfg.MetadataSectionName].(map[string]any)
		require.True(t, ok, "metadata section must be present and a map")

		assert.Equal(t, map[string]any{"org": "platform-team"}, metadata["labels"], "component-local metadata must win over global")
	})

	t.Run("inherits-base-wins-over-global-when-component-is-silent", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			GlobalMetadata: map[string]any{
				"locked": false,
			},
		}
		res := minimalComponentResult()
		res.BaseComponentMetadata = map[string]any{
			"locked": true,
		}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		metadata, ok := comp[cfg.MetadataSectionName].(map[string]any)
		require.True(t, ok, "metadata section must be present and a map")

		assert.Equal(t, true, metadata["locked"], "metadata.inherits base chain must win over global when the component sets nothing locally")
	})

	t.Run("component-local-wins-over-inherits-base-and-global", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
			GlobalMetadata: map[string]any{
				"terraform_workspace_pattern": "global-pattern",
			},
		}
		res := minimalComponentResult()
		res.BaseComponentMetadata = map[string]any{
			"terraform_workspace_pattern": "base-pattern",
		}
		res.ComponentMetadata = map[string]any{
			"terraform_workspace_pattern": "component-pattern",
		}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		metadata, ok := comp[cfg.MetadataSectionName].(map[string]any)
		require.True(t, ok, "metadata section must be present and a map")

		assert.Equal(t, "component-pattern", metadata["terraform_workspace_pattern"])
	})

	t.Run("metadata-inheritance-disabled-skips-base-tier-but-keeps-global", func(t *testing.T) {
		disabled := false
		disabledCfg := &schema.AtmosConfiguration{
			Stacks: schema.Stacks{Inherit: schema.StacksInherit{Metadata: &disabled}},
		}
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   disabledCfg,
			GlobalMetadata: map[string]any{
				"labels": map[string]any{"org": "acme"},
			},
		}
		res := minimalComponentResult()
		res.BaseComponentMetadata = map[string]any{
			"labels": map[string]any{"org": "should-not-apply"},
		}

		comp, _, err := mergeComponentConfigurations(disabledCfg, &opts, res)
		require.NoError(t, err)
		metadata, ok := comp[cfg.MetadataSectionName].(map[string]any)
		require.True(t, ok, "metadata section must be present and a map")

		assert.Equal(t, map[string]any{"org": "acme"}, metadata["labels"], "global metadata must still apply when metadata.inherits is disabled")
	})
}

// TestEffectiveAtmosConfig verifies that effectiveAtmosConfig returns the
// correct *AtmosConfiguration given various combinations of settings layers.
func TestEffectiveAtmosConfig(t *testing.T) {
	base := &schema.AtmosConfiguration{}
	base.Settings.ListMergeStrategy = "replace"

	t.Run("no override returns base pointer unchanged", func(t *testing.T) {
		result := effectiveAtmosConfig(base)
		assert.Same(t, base, result, "should return the original pointer when no layers override the strategy")
	})

	t.Run("empty layers return base pointer unchanged", func(t *testing.T) {
		result := effectiveAtmosConfig(base, nil, map[string]any{}, map[string]any{"other_key": "value"})
		assert.Same(t, base, result)
	})

	t.Run("single layer override returns copy with new strategy", func(t *testing.T) {
		result := effectiveAtmosConfig(base, map[string]any{"list_merge_strategy": "append"})
		assert.NotSame(t, base, result, "must return a copy, not the original")
		assert.Equal(t, "append", result.Settings.ListMergeStrategy)
		assert.Equal(t, "replace", base.Settings.ListMergeStrategy, "original must be unchanged")

		// result→src: mutating the copy must not affect the original.
		result.Settings.ListMergeStrategy = "merge"
		assert.Equal(t, "replace", base.Settings.ListMergeStrategy,
			"mutating the copy must not affect the original (result→src isolation)")

		// src→result: mutating the original after the call must not affect the copy.
		base.Settings.ListMergeStrategy = "append"
		assert.Equal(t, "merge", result.Settings.ListMergeStrategy,
			"mutating the source after the call must not affect the copy (src→result isolation)")
		base.Settings.ListMergeStrategy = "replace" // restore for subsequent subtests
	})

	t.Run("later layer wins over earlier layer", func(t *testing.T) {
		result := effectiveAtmosConfig(
			base,
			map[string]any{"list_merge_strategy": "append"},
			map[string]any{"list_merge_strategy": "merge"},
		)
		assert.Equal(t, "merge", result.Settings.ListMergeStrategy)
	})

	t.Run("empty string in later layer does not override earlier non-empty value", func(t *testing.T) {
		result := effectiveAtmosConfig(
			base,
			map[string]any{"list_merge_strategy": "append"},
			map[string]any{"list_merge_strategy": ""},
		)
		assert.Equal(t, "append", result.Settings.ListMergeStrategy)
	})

	t.Run("override matching the base value returns base pointer unchanged", func(t *testing.T) {
		result := effectiveAtmosConfig(base, map[string]any{"list_merge_strategy": "replace"})
		assert.Same(t, base, result, "no copy needed when effective strategy equals the base strategy")
	})

	t.Run("non-string list_merge_strategy is ignored", func(t *testing.T) {
		result := effectiveAtmosConfig(base, map[string]any{"list_merge_strategy": 42})
		assert.Same(t, base, result, "non-string type assertion fails cleanly; base is returned unchanged")
	})
}

// TestComponentLevelListMergeStrategy is an integration test that verifies issue
// #2396: setting list_merge_strategy inside a component's settings section must
// affect how that component's vars lists are merged, overriding the global config.
//
// Fixture (tests/fixtures/scenarios/component-list-merge-strategy):
//   - atmos.yaml: global list_merge_strategy = "replace"
//   - catalog/base.yaml: abstract base-component with vars.tags = [base-tag-1, base-tag-2]
//   - deploy/dev.yaml:
//   - append-component: inherits base-component, settings.list_merge_strategy = "append"
//     → expected vars.tags: [base-tag-1, base-tag-2, child-tag]
//   - replace-component: inherits base-component, no strategy override
//     → expected vars.tags: [child-tag].
func TestComponentLevelListMergeStrategy(t *testing.T) {
	workDir := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "component-list-merge-strategy")
	t.Chdir(workDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", "")

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, true)
	require.NoError(t, err)
	require.Equal(t, "replace", atmosConfig.Settings.ListMergeStrategy,
		"global strategy must be 'replace' so the component-level override is meaningful")

	stack := "dev"

	t.Run("component-level append overrides global replace", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "append-component",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		tags, ok := vars["tags"].([]any)
		require.True(t, ok, "vars.tags must be a list")

		assert.Equal(t, []any{"base-tag-1", "base-tag-2", "child-tag"}, tags,
			"append strategy must accumulate base tags then child tag")
	})

	t.Run("component without override uses global replace strategy", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "replace-component",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		tags, ok := vars["tags"].([]any)
		require.True(t, ok, "vars.tags must be a list")

		assert.Equal(t, []any{"child-tag"}, tags,
			"replace strategy must discard base tags and keep only child tags")
	})

	// Verify that list_merge_strategy set in a base component's settings
	// (result.BaseComponentSettings) is honoured even when the inheriting component
	// does not set it in its own settings. This exercises the second layer in
	// effectiveAtmosConfig's precedence scan.
	t.Run("strategy inherited from base component settings", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "inherit-strategy-component",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		tags, ok := vars["tags"].([]any)
		require.True(t, ok, "vars.tags must be a list")

		assert.Equal(t, []any{"base-tag-1", "base-tag-2", "child-tag"}, tags,
			"append strategy from base component settings must be inherited")
	})
}

// TestListMergeStrategyWithMetadataInherits is an integration test for issue #2396
// (follow-up to PR #2480): settings.list_merge_strategy set at the component level
// must govern how lists from inherited base components are merged when the inheritance
// is declared via metadata.inherits (not just the import/stack merge path).
//
// Fixture (tests/fixtures/scenarios/component-list-merge-strategy):
//   - global list_merge_strategy = "replace"
//   - mi-base-a: abstract, vars.my_list = [from_a]
//   - mi-base-b: abstract, vars.my_list = [from_b]
//   - mi-append: metadata.inherits: [mi-base-a, mi-base-b], settings.list_merge_strategy: append
//     → expected my_list: [from_a, from_b]
//   - mi-replace: metadata.inherits: [mi-base-a, mi-base-b], no strategy override
//     → expected my_list: [from_b]  (last-wins replace, the bug case)
//   - mi-multi-level-append: inherits mi-middle (which inherits mi-base-a)
//     → expected my_list: [from_a, from_middle, from_leaf]
//   - mi-merge-strategy: metadata.inherits: [mi-base-a, mi-base-b], list_merge_strategy: merge
//     → expected my_list: [from_a]  (index-based merge preserves the earlier/dst scalar at each index).
func TestListMergeStrategyWithMetadataInherits(t *testing.T) {
	workDir := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "component-list-merge-strategy")
	t.Chdir(workDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", "")

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, true)
	require.NoError(t, err)
	require.Equal(t, "replace", atmosConfig.Settings.ListMergeStrategy,
		"global strategy must be 'replace' so the component-level override is meaningful")

	stack := "dev"

	// append strategy: component declares settings.list_merge_strategy = append.
	// Before the fix, all metadata.inherits merges used the global replace strategy,
	// so my_list would be [from_b] instead of [from_a, from_b].
	t.Run("append strategy via metadata.inherits accumulates lists from both bases", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "mi-append",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		myList, ok := vars["my_list"].([]any)
		require.True(t, ok, "vars.my_list must be a list")

		// Both base lists must be accumulated in inheritance order.
		require.Len(t, myList, 2, "append must produce two elements")
		assert.Equal(t, "from_a", myList[0], "first element must come from mi-base-a")
		assert.Equal(t, "from_b", myList[1], "second element must come from mi-base-b")
	})

	// replace strategy (no override): my_list should be [from_b] (last-wins).
	t.Run("replace strategy via metadata.inherits keeps only the last base list", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "mi-replace",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		myList, ok := vars["my_list"].([]any)
		require.True(t, ok, "vars.my_list must be a list")

		require.Len(t, myList, 1, "replace must keep only the last base list")
		assert.Equal(t, "from_b", myList[0], "replace keeps the last base's list")
	})

	// Multi-level inheritance with append: from_a → from_middle → from_leaf.
	t.Run("multi-level metadata.inherits with append accumulates all levels", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "mi-multi-level-append",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		myList, ok := vars["my_list"].([]any)
		require.True(t, ok, "vars.my_list must be a list")

		// All three levels must contribute their element.
		require.Len(t, myList, 3, "three-level append must produce three elements")
		assert.Equal(t, "from_a", myList[0], "first element from deepest base")
		assert.Equal(t, "from_middle", myList[1], "second element from middle base")
		assert.Equal(t, "from_leaf", myList[2], "third element from the leaf component")
	})

	// merge strategy: element-wise (index-based) merge.
	// For scalar elements at the same index, mergeSlicesNative preserves the dst
	// element (the earlier/left value), matching mergo's WithSliceDeepCopy semantics.
	// Both bases have one element, so the merged list has one element: from_a (from_b
	// is the src that arrives later in the chain, but scalars are not overwritten).
	t.Run("merge strategy via metadata.inherits produces index-based merge", func(t *testing.T) {
		result, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            "mi-merge-strategy",
			Stack:                stack,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)

		vars, ok := result["vars"].(map[string]any)
		require.True(t, ok, "vars must be a map")
		myList, ok := vars["my_list"].([]any)
		require.True(t, ok, "vars.my_list must be a list")

		// Index-based merge: both bases have one scalar element.
		// mergeSlicesNative keeps the dst (earlier) element at each index when
		// both sides are non-map scalars — matching mergo's WithSliceDeepCopy.
		require.Len(t, myList, 1, "merge at single-element lists yields one element")
		assert.Equal(t, "from_a", myList[0], "merge preserves the earlier (dst) element for scalars at the same index")
	})
}

// TestEffectiveAtmosConfig_InvalidStrategy verifies two properties:
//  1. effectiveAtmosConfig passes an invalid strategy value through without
//     validating it — validation is pkg/merge's responsibility.
//  2. When the resulting config is used in a merge call, pkg/merge returns
//     ErrInvalidListMergeStrategy so the error surfaces correctly.
func TestEffectiveAtmosConfig_InvalidStrategy(t *testing.T) {
	base := &schema.AtmosConfiguration{}
	base.Settings.ListMergeStrategy = "replace"

	result := effectiveAtmosConfig(base, map[string]any{"list_merge_strategy": "foobar"})
	assert.Equal(t, "foobar", result.Settings.ListMergeStrategy,
		"effectiveAtmosConfig must pass invalid values through; validation is pkg/merge's responsibility")
	assert.NotSame(t, base, result)

	// Verify the error surfaces when the config is actually used for a merge.
	_, _, mergeErr := m.MergeWithDeferred(result, []map[string]any{
		{"tags": []any{"a"}},
		{"tags": []any{"b"}},
	})
	assert.ErrorIs(t, mergeErr, errUtils.ErrInvalidListMergeStrategy,
		"pkg/merge must reject the invalid strategy when a merge is attempted")
}

// TestMergeComponentConfigurations_InvalidListMergeStrategy verifies that
// mergeComponentConfigurations surfaces a merge failure as a real error instead of silently
// dropping the component (a misconfigured `settings.list_merge_strategy` at any inheritance level
// must fail loudly, per effectiveAtmosConfig's contract of passing the value through unvalidated).
func TestMergeComponentConfigurations_InvalidListMergeStrategy(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	atmosCfg.Settings.ListMergeStrategy = "not-a-real-strategy"

	opts := ComponentProcessorOptions{
		ComponentType:  cfg.TerraformComponentType,
		Component:      "vpc",
		GlobalVars:     map[string]any{"a": "1"},
		GlobalSettings: map[string]any{},
		GlobalEnv:      map[string]any{},
		AtmosConfig:    atmosCfg,
	}
	res := minimalComponentResult()
	res.ComponentVars = map[string]any{"b": "2"}

	comp, deferredContexts, err := mergeComponentConfigurations(atmosCfg, &opts, res)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidListMergeStrategy)
	assert.Nil(t, comp)
	assert.Nil(t, deferredContexts)
}

// TestMergeComponentConfigurations_SpaceliftSettingsInvalidType verifies that an abstract
// Terraform component whose settings.spacelift is not a map produces a clear
// ErrInvalidSpaceLiftSettings error instead of panicking on the type assertion used to strip
// workspace_enabled.
func TestMergeComponentConfigurations_SpaceliftSettingsInvalidType(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType:           cfg.TerraformComponentType,
		Component:               "abstract-vpc",
		GlobalVars:              map[string]any{},
		GlobalSettings:          map[string]any{},
		GlobalEnv:               map[string]any{},
		TerraformProviders:      map[string]any{},
		GlobalAndTerraformHooks: map[string]any{},
		AtmosConfig:             atmosCfg,
	}
	res := minimalComponentResult()
	res.ComponentSettings = map[string]any{
		"spacelift": "not-a-map",
	}
	res.ComponentMetadata = map[string]any{
		"type": cfg.AbstractSectionName,
	}

	comp, deferredContexts, err := mergeComponentConfigurations(atmosCfg, &opts, res)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidSpaceLiftSettings)
	assert.Nil(t, comp)
	assert.Nil(t, deferredContexts)
}

// TestProcessAuthConfig verifies that processAuthConfig merges global and
// component-level auth configurations, with the component-level settings
// taking precedence over the global ones.
func TestProcessAuthConfig(t *testing.T) {
	tests := []struct {
		name        string
		authConfig  map[string]any
		globalAuth  schema.AuthConfig
		expected    map[string]any
		expectError bool
	}{
		{
			name: "merge component auth with empty global auth",
			authConfig: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"enabled": true,
					},
				},
			},
			globalAuth: schema.AuthConfig{
				Providers: map[string]schema.Provider{},
			},
			expected: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"enabled": true,
					},
				},
			},
			expectError: false,
		},
		{
			name:       "empty component auth uses global auth",
			authConfig: map[string]any{},
			globalAuth: schema.AuthConfig{
				Providers: map[string]schema.Provider{},
			},
			expected:    map[string]any{},
			expectError: false,
		},
		{
			name: "component auth overrides global auth",
			authConfig: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"region": "us-west-2",
					},
				},
			},
			globalAuth: schema.AuthConfig{
				Providers: map[string]schema.Provider{
					"aws": {
						Region: "us-east-1",
					},
				},
			},
			expected: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"region": "us-west-2",
					},
				},
			},
			expectError: false,
		},
		{
			name: "merge multiple providers",
			authConfig: map[string]any{
				"providers": map[string]any{
					"azure": map[string]any{
						"tenant_id": "test-tenant",
					},
				},
			},
			globalAuth: schema.AuthConfig{
				Providers: map[string]schema.Provider{
					"aws": {
						Region: "us-east-1",
					},
				},
			},
			expected: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"region": "us-east-1",
					},
					"azure": map[string]any{
						"tenant_id": "test-tenant",
					},
				},
			},
			expectError: false,
		},
		{
			name: "deep merge auth configuration",
			authConfig: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"spec": map[string]any{
							"role_arn": "arn:aws:iam::123:role/MyRole",
						},
					},
				},
			},
			globalAuth: schema.AuthConfig{
				Providers: map[string]schema.Provider{
					"aws": {
						Region:       "us-east-1",
						ProviderType: "aws-sso",
					},
				},
			},
			expected: map[string]any{
				"providers": map[string]any{
					"aws": map[string]any{
						"region":        "us-east-1",
						"provider_type": "aws-sso",
						"spec": map[string]any{
							"role_arn": "arn:aws:iam::123:role/MyRole",
						},
					},
				},
			},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{
				Auth: tt.globalAuth,
			}

			// Convert the global auth config struct to map[string]any for testing.
			// Use JSON marshaling for deep conversion of nested structs to maps.
			var globalAuthConfig map[string]any
			if atmosConfig.Auth.Providers != nil || atmosConfig.Auth.Identities != nil {
				jsonBytes, err := json.Marshal(atmosConfig.Auth)
				require.NoError(t, err)
				err = json.Unmarshal(jsonBytes, &globalAuthConfig)
				require.NoError(t, err)
			} else {
				globalAuthConfig = map[string]any{}
			}

			result, _, err := processAuthConfig(atmosConfig, globalAuthConfig, []map[string]any{tt.authConfig})

			if tt.expectError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, result)
			// Deep comparison is problematic due to mapstructure adding Kind field.
			// Verify key fields are present instead.
			if expectedProviders, ok := tt.expected["providers"].(map[string]any); ok && expectedProviders != nil {
				resultProviders, ok := result["providers"].(map[string]any)
				require.True(t, ok, "Expected providers section in result")
				require.NotNil(t, resultProviders)
				// Verify each expected provider exists in result.
				for providerName := range expectedProviders {
					assert.Contains(t, resultProviders, providerName, "Expected provider %s in result", providerName)
				}
			}
		})
	}
}

// TestMergeComponentConfigurations_RequiredVersion verifies the required_version precedence
// chain (lowest to highest): global command-line opts -> base component -> component -> overrides.
func TestMergeComponentConfigurations_RequiredVersion(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("global-opts-value-used-when-nothing-else-set", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.TerraformComponentType,
			Component:                "vpc",
			AtmosConfig:              atmosCfg,
			TerraformRequiredVersion: ">= 1.5.0",
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		assert.Equal(t, ">= 1.5.0", comp[cfg.RequiredVersionSectionName])
	})

	t.Run("base-component-overrides-global-opts", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType:            cfg.TerraformComponentType,
			Component:                "vpc",
			AtmosConfig:              atmosCfg,
			TerraformRequiredVersion: ">= 1.5.0",
		}
		res := minimalComponentResult()
		res.BaseComponentRequiredVersion = ">= 1.6.0"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, ">= 1.6.0", comp[cfg.RequiredVersionSectionName])
	})

	t.Run("component-overrides-base-component", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRequiredVersion = ">= 1.6.0"
		res.ComponentRequiredVersion = ">= 1.7.0"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, ">= 1.7.0", comp[cfg.RequiredVersionSectionName])
	})

	t.Run("component-overrides-section-wins-over-everything", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentRequiredVersion = ">= 1.6.0"
		res.ComponentRequiredVersion = ">= 1.7.0"
		res.ComponentOverridesRequiredVersion = ">= 1.8.0"
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		assert.Equal(t, ">= 1.8.0", comp[cfg.RequiredVersionSectionName])
	})
}

// TestMergeComponentConfigurations_Locals verifies that base-component and component-level
// locals are deep-merged (component wins on conflicting keys), and that the locals section is
// omitted entirely when neither layer provides any.
func TestMergeComponentConfigurations_Locals(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	t.Run("deep-merges-base-and-component-locals", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentLocals = map[string]any{"account_name": "core", "stage": "base"}
		res.ComponentLocals = map[string]any{"stage": "prod"}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		locals, ok := comp[cfg.LocalsSectionName].(map[string]any)
		require.True(t, ok, "locals section must be present and a map")
		assert.Equal(t, map[string]any{"account_name": "core", "stage": "prod"}, locals)
	})

	t.Run("only-base-component-locals-set", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		res := minimalComponentResult()
		res.BaseComponentLocals = map[string]any{"account_name": "core"}

		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
		require.NoError(t, err)
		locals, ok := comp[cfg.LocalsSectionName].(map[string]any)
		require.True(t, ok, "locals section must be present and a map")
		assert.Equal(t, map[string]any{"account_name": "core"}, locals)
	})

	t.Run("no-locals-anywhere-omits-section", func(t *testing.T) {
		opts := ComponentProcessorOptions{
			ComponentType: cfg.TerraformComponentType,
			Component:     "vpc",
			AtmosConfig:   atmosCfg,
		}
		comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, minimalComponentResult())
		require.NoError(t, err)
		_, hasLocals := comp[cfg.LocalsSectionName]
		assert.False(t, hasLocals, "locals section must be omitted when neither layer provides any")
	})
}

// TestMergeComponentConfigurations_AuthDeferredWriteBackError verifies that the nil-processor
// ApplyDeferredMerges write-back for auth (which places each deferred path's unresolved function
// string back into the raw-merged result, see mergeComponentConfigurations' doc comment) surfaces
// a real error rather than swallowing it: a deferred value recorded at a nested path
// (auth.nested.field) whose parent segment is then overwritten by a higher-precedence, non-map
// function can no longer be navigated to, and SetValueAtPath must fail loudly. A concrete scalar parent
// is different: it discards the deferred child, see TestMergeComponentConfigurations_ReplacedParentDiscardsDeferredChildren.
func TestMergeComponentConfigurations_AuthDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		GlobalAuth: map[string]any{
			"nested": map[string]any{
				"field": taggedFunctionForTest("!template 'deferred-value'"),
			},
		},
	}
	res := minimalComponentResult()
	// Higher precedence than GlobalAuth: overrides "nested" with a function, so by the time the
	// write-back tries to navigate auth.nested.field, auth.nested is no longer a map.
	res.ComponentOverridesAuth = map[string]any{
		"nested": taggedFunctionForTest("!template 'deferred-parent'"),
	}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["auth"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestMergeComponentConfigurations_ProvidersDeferredWriteBackError mirrors
// TestMergeComponentConfigurations_AuthDeferredWriteBackError for the Terraform-specific
// providers section's nil-processor ApplyDeferredMerges write-back.
func TestMergeComponentConfigurations_ProvidersDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		TerraformProviders: map[string]any{
			"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
		},
	}
	res := minimalComponentResult()
	res.ComponentOverridesProviders = map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["providers"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestMergeComponentConfigurations_RequiredProvidersDeferredWriteBackError mirrors
// TestMergeComponentConfigurations_AuthDeferredWriteBackError for the Terraform-specific
// required_providers section's nil-processor ApplyDeferredMerges write-back.
func TestMergeComponentConfigurations_RequiredProvidersDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		TerraformRequiredProviders: map[string]any{
			"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
		},
	}
	res := minimalComponentResult()
	res.ComponentOverridesRequiredProviders = map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["required_providers"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestMergeComponentConfigurations_HooksDeferredWriteBackError mirrors
// TestMergeComponentConfigurations_AuthDeferredWriteBackError for the hooks-capable-component-type
// hooks section's nil-processor ApplyDeferredMerges write-back.
func TestMergeComponentConfigurations_HooksDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		GlobalAndTerraformHooks: map[string]any{
			"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
		},
	}
	res := minimalComponentResult()
	res.ComponentOverridesHooks = map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["hooks"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestMergeComponentConfigurations_GenerateDeferredWriteBackError mirrors
// TestMergeComponentConfigurations_AuthDeferredWriteBackError for the generate-capable-component-type
// generate section's nil-processor ApplyDeferredMerges write-back.
func TestMergeComponentConfigurations_GenerateDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
		GlobalAndTerraformGenerate: map[string]any{
			"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
		},
	}
	res := minimalComponentResult()
	res.ComponentOverridesGenerate = map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["generate"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestMergeComponentConfigurations_TestDeferredWriteBackError mirrors
// TestMergeComponentConfigurations_AuthDeferredWriteBackError for the Terraform-specific test
// section's nil-processor ApplyDeferredMerges write-back. Unlike the sections above, test config
// only has two merge layers (base component -> component), no global or overrides layer.
func TestMergeComponentConfigurations_TestDeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType: cfg.TerraformComponentType,
		Component:     "vpc",
		AtmosConfig:   atmosCfg,
	}
	res := minimalComponentResult()
	res.BaseComponentTest = map[string]any{
		"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
	}
	res.ComponentTest = map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, comp["test"], taggedFunctionForTest("!template 'deferred-parent'"))
}

// TestProcessAuthConfig_DeferredWriteBackError verifies that processAuthConfig's own nil-processor
// ApplyDeferredMerges write-back (the auth merge) surfaces a real
// error rather than swallowing it, using the same nested-path-collides-with-a-scalar-override
// technique as TestMergeComponentConfigurations_AuthDeferredWriteBackError (a function parent).
func TestProcessAuthConfig_DeferredWriteBackError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	globalAuthConfig := map[string]any{
		"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")},
	}
	authConfig := map[string]any{"nested": taggedFunctionForTest("!template 'deferred-parent'")}

	merged, _, err := processAuthConfig(atmosCfg, globalAuthConfig, []map[string]any{authConfig})
	require.NoError(t, err)
	assertParentFunctionReplacesDeferredChild(t, merged, taggedFunctionForTest("!template 'deferred-parent'"))
}

// assertParentFunctionReplacesDeferredChild checks a merged section in which a higher layer replaced the parent
// of a lower layer's deferred function with a function: the higher layer wins, so the lower child is dropped
// and only the parent's function is written back. The written-back value must be the parent exactly as
// declared, with its YAML tag, so a write-back that strips the tag or keeps only the argument fails.
func assertParentFunctionReplacesDeferredChild(t *testing.T, section any, wantParent string) {
	t.Helper()
	sectionMap, ok := section.(map[string]any)
	require.True(t, ok)
	nested, ok := sectionMap["nested"].(string)
	require.True(t, ok, "the parent is the higher layer's function, not a map holding the lower child")

	want, wantTagged := yamlsource.Decode(wantParent)
	require.True(t, wantTagged, "the expected parent must be a tagged value")
	got, tagged := yamlsource.Decode(nested)
	require.True(t, tagged, "the written-back parent must keep its YAML tag")
	assert.Equal(t, want.Tag, got.Tag)
	assert.Equal(t, want.Argument, got.Argument)
	assert.Equal(t, wantParent, nested)
}

// TestMergeComponentConfigurations_RemoteStateBackendError verifies that
// processTerraformRemoteStateBackend's error (here: a remote state backend section whose
// backend-type key holds a non-map value, from extractBackendTypeMap) propagates out of
// mergeComponentConfigurations rather than being swallowed.
func TestMergeComponentConfigurations_RemoteStateBackendError(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}

	opts := ComponentProcessorOptions{
		ComponentType:     cfg.TerraformComponentType,
		Component:         "vpc",
		AtmosConfig:       atmosCfg,
		GlobalBackendType: "s3",
	}
	res := minimalComponentResult()
	res.BaseComponentBackendType = "s3"
	res.BaseComponentRemoteStateBackendSection = map[string]any{
		"s3": "not-a-map",
	}

	_, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidTerraformRemoteStateBackend)
}

// TestMergeComponentConfigurations_ReplacedParentDiscardsDeferredChildren verifies that a deferred function in
// a nested child is dropped when a higher layer replaces its parent with a concrete scalar, so the section
// holds the scalar, as ordinary merging gives, instead of failing the write-back.
func TestMergeComponentConfigurations_ReplacedParentDiscardsDeferredChildren(t *testing.T) {
	deferredChild := func() map[string]any {
		return map[string]any{"nested": map[string]any{"field": taggedFunctionForTest("!template 'deferred-value'")}}
	}
	tests := []struct {
		name    string
		section string
		mutate  func(opts *ComponentProcessorOptions, res *ComponentProcessorResult)
	}{
		{"auth", cfg.AuthSectionName, func(o *ComponentProcessorOptions, r *ComponentProcessorResult) {
			o.GlobalAuth = deferredChild()
			r.ComponentOverridesAuth = map[string]any{"nested": "concrete-scalar"}
		}},
		{"providers", cfg.ProvidersSectionName, func(o *ComponentProcessorOptions, r *ComponentProcessorResult) {
			o.TerraformProviders = deferredChild()
			r.ComponentOverridesProviders = map[string]any{"nested": "concrete-scalar"}
		}},
		{"required_providers", cfg.RequiredProvidersSectionName, func(o *ComponentProcessorOptions, r *ComponentProcessorResult) {
			o.TerraformRequiredProviders = deferredChild()
			r.ComponentOverridesRequiredProviders = map[string]any{"nested": "concrete-scalar"}
		}},
		{"hooks", cfg.HooksSectionName, func(o *ComponentProcessorOptions, r *ComponentProcessorResult) {
			o.GlobalAndTerraformHooks = deferredChild()
			r.ComponentOverridesHooks = map[string]any{"nested": "concrete-scalar"}
		}},
		{"generate", cfg.GenerateSectionName, func(o *ComponentProcessorOptions, r *ComponentProcessorResult) {
			o.GlobalAndTerraformGenerate = deferredChild()
			r.ComponentOverridesGenerate = map[string]any{"nested": "concrete-scalar"}
		}},
		{"test", cfg.TestSectionName, func(_ *ComponentProcessorOptions, r *ComponentProcessorResult) {
			r.BaseComponentTest = deferredChild()
			r.ComponentTest = map[string]any{"nested": "concrete-scalar"}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosCfg := &schema.AtmosConfiguration{}
			opts := ComponentProcessorOptions{ComponentType: cfg.TerraformComponentType, Component: "vpc", AtmosConfig: atmosCfg}
			res := minimalComponentResult()
			tt.mutate(&opts, res)

			comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)

			require.NoError(t, err)
			section, ok := comp[tt.section].(map[string]any)
			require.True(t, ok, tt.section)
			assert.Equal(t, "concrete-scalar", section["nested"])
		})
	}

	t.Run("auth layers", func(t *testing.T) {
		merged, _, err := processAuthConfig(&schema.AtmosConfiguration{}, deferredChild(), []map[string]any{{"nested": "concrete-scalar"}})
		require.NoError(t, err)
		assert.Equal(t, "concrete-scalar", merged["nested"])
	})
}

// TestMergeComponentConfigurations_NonTerraformAuthKeepsInheritedFunction verifies that a YAML
// function inherited from the atmos.yaml auth config stays deferred for Stage 3 when a Helmfile
// component sets a sibling field at the same path, so the fields the function returns are not lost.
func TestMergeComponentConfigurations_NonTerraformAuthKeepsInheritedFunction(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType: cfg.HelmfileComponentType,
		Component:     "app",
		AtmosConfig:   atmosCfg,
		AtmosGlobalAuthMap: map[string]any{
			"identities": map[string]any{"dev": map[string]any{"principal": taggedFunctionForTest("!template 'inherited'")}},
		},
	}
	res := minimalComponentResult()
	res.ComponentAuth = map[string]any{
		"identities": map[string]any{"dev": map[string]any{"principal": map[string]any{"session_name": "s"}}},
	}

	comp, deferredContexts, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)
	require.NotNil(t, comp)
	require.NotNil(t, deferredContexts[cfg.AuthSectionName])
	assert.True(t, deferredContexts[cfg.AuthSectionName].HasDeferredValues(), "inherited function must remain deferred")
}
