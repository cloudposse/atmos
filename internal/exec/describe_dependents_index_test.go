package exec

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	comp "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// fakeComponentProvider is a minimal comp.ComponentProvider stub used to
// populate the component registry in tests. Internal/exec's test binary
// cannot import the real pkg/component/{helm,kubernetes,...} packages to
// trigger their init()-time registration (those packages import
// internal/exec, which would be an import cycle), so tests that need to
// prove behavior generalizes over "whatever is registered" register a fake
// provider directly instead.
type fakeComponentProvider struct {
	componentType string
}

func (f *fakeComponentProvider) GetType() string                                 { return f.componentType }
func (f *fakeComponentProvider) GetGroup() string                                { return "Test" }
func (f *fakeComponentProvider) GetBasePath(_ *schema.AtmosConfiguration) string { return "" }

func (f *fakeComponentProvider) ListComponents(_ context.Context, _ string, _ map[string]any) ([]string, error) {
	return nil, nil
}

func (f *fakeComponentProvider) ValidateComponent(_ map[string]any) error { return nil }
func (f *fakeComponentProvider) Execute(_ *comp.ExecutionContext) error   { return nil }
func (f *fakeComponentProvider) GenerateArtifacts(_ *comp.ExecutionContext) error {
	return nil
}
func (f *fakeComponentProvider) GetAvailableCommands() []string { return nil }

// registerFakeComponentTypes registers a fake provider for each given type in
// the shared component registry, and restores the original providers via
// t.Cleanup. Callers must not call t.Parallel(): the registry is shared,
// mutable, global state, so any two callers running concurrently would race.
// Every caller is marked //nolint:paralleltest for this reason.
func registerFakeComponentTypes(t *testing.T, types ...string) {
	t.Helper()
	original := comp.ListProviders()
	t.Cleanup(func() {
		comp.Reset()
		for _, providers := range original {
			for _, provider := range providers {
				require.NoError(t, comp.Register(provider))
			}
		}
	})
	comp.Reset()
	for _, typ := range types {
		require.NoError(t, comp.Register(&fakeComponentProvider{componentType: typ}))
	}
}

func TestBuildDependencyIndex_Empty(t *testing.T) {
	t.Parallel()

	idx := buildDependencyIndex(map[string]any{})
	assert.Empty(t, idx, "empty stacks should produce empty index")
}

func TestBuildDependencyIndex_NoDependencies(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"vpc": map[string]any{
						"vars": map[string]any{"region": "us-east-1"},
					},
				},
			},
		},
	}
	idx := buildDependencyIndex(stacks)
	assert.Empty(t, idx, "components without depends_on should produce empty index")
}

func TestBuildDependencyIndex_IgnoresInvalidVars(t *testing.T) {
	t.Parallel()

	idx, err := buildDependencyIndexWithError(map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{"tenant": []any{"invalid"}},
						"dependencies": map[string]any{"components": []any{
							map[string]any{"component": "vpc"},
						}},
					},
				},
			},
		},
	})

	require.Error(t, err)
	assert.Nil(t, idx)
	require.ErrorContains(t, err, `component "app"`)
	require.ErrorContains(t, err, `stack "dev"`)
}

func TestBuildDependencyIndex_WithDependencies(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"eks-cluster": map[string]any{
						"vars": map[string]any{
							"namespace":   "acme",
							"tenant":      "dev",
							"environment": "use1",
							"stage":       "compute",
						},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
					"rds": map[string]any{
						"vars": map[string]any{
							"namespace":   "acme",
							"tenant":      "dev",
							"environment": "use1",
							"stage":       "data",
						},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
								map[string]any{"component": "eks-cluster"},
							},
						},
					},
				},
			},
		},
	}

	idx := buildDependencyIndex(stacks)

	// "vpc" should have 2 dependents: eks-cluster and rds.
	require.Len(t, idx["vpc"], 2, "vpc should have 2 dependents")
	names := []string{idx["vpc"][0].StackComponentName, idx["vpc"][1].StackComponentName}
	assert.Contains(t, names, "eks-cluster")
	assert.Contains(t, names, "rds")

	// "eks-cluster" should have 1 dependent: rds.
	require.Len(t, idx["eks-cluster"], 1)
	assert.Equal(t, "rds", idx["eks-cluster"][0].StackComponentName)

	// "rds" should have no dependents.
	assert.Empty(t, idx["rds"])
}

func TestBuildDependencyIndex_SkipsAbstractComponents(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"abstract-component": map[string]any{
						"metadata": map[string]any{"type": "abstract"},
						"vars":     map[string]any{"region": "us-east-1"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
				},
			},
		},
	}
	idx := buildDependencyIndex(stacks)
	assert.Empty(t, idx["vpc"], "abstract components should be skipped")
}

func TestBuildDependencyIndex_SkipsDisabledComponents(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"disabled-component": map[string]any{
						"metadata": map[string]any{"enabled": false},
						"vars":     map[string]any{"region": "us-east-1"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
				},
			},
		},
	}
	idx := buildDependencyIndex(stacks)
	assert.Empty(t, idx["vpc"], "disabled components should be skipped")
}

func TestBuildDependencyIndex_MultipleStacks(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{"tenant": "dev", "environment": "use1"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
				},
			},
		},
		"prod-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{"tenant": "prod", "environment": "use1"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
				},
			},
		},
	}
	idx := buildDependencyIndex(stacks)
	require.Len(t, idx["vpc"], 2, "vpc should have dependents from both stacks")
	stackNames := []string{idx["vpc"][0].StackName, idx["vpc"][1].StackName}
	assert.Contains(t, stackNames, "dev-use1")
	assert.Contains(t, stackNames, "prod-use1")
}

func TestFindComponentSectionInCachedStacks(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"vpc": map[string]any{
						"vars": map[string]any{"cidr": "10.0.0.0/16"},
					},
				},
			},
		},
	}

	// Found.
	section := findComponentSectionInCachedStacks(stacks, "dev-use1", "vpc")
	require.NotNil(t, section)
	vars := section["vars"].(map[string]any)
	assert.Equal(t, "10.0.0.0/16", vars["cidr"])

	// Not found — wrong stack.
	assert.Nil(t, findComponentSectionInCachedStacks(stacks, "prod-use1", "vpc"))

	// Not found — wrong component.
	assert.Nil(t, findComponentSectionInCachedStacks(stacks, "dev-use1", "rds"))
}

func TestFindDependentsFromIndex_NoMatches(t *testing.T) {
	t.Parallel()

	args := &DescribeDependentsArgs{Component: "vpc", Stack: "dev-use1", DepIndex: dependencyIndex{}}
	providedVars := &schema.Context{Namespace: "acme", Tenant: "dev"}

	result, err := findDependentsFromIndex(nil, args, providedVars, false)
	require.NoError(t, err)
	assert.Nil(t, result, "no index entries should return nil")
}

func TestFindComponentSectionInCachedStacks_Helmfile(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"helmfile": map[string]any{
					"nginx": map[string]any{
						"vars": map[string]any{"chart": "nginx"},
					},
				},
			},
		},
	}
	// Found via helmfile path.
	section := findComponentSectionInCachedStacks(stacks, "dev-use1", "nginx")
	require.NotNil(t, section)
	assert.Equal(t, "nginx", section["vars"].(map[string]any)["chart"])
}

func TestFindComponentSectionInCachedStacks_AllTypesWithPrecedence(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"packer": map[string]any{
					"image": map[string]any{"vars": map[string]any{"source": "packer"}},
				},
				"terraform": map[string]any{
					"image": map[string]any{"vars": map[string]any{"source": "terraform"}},
				},
			},
		},
	}

	section := findComponentSectionInCachedStacks(stacks, "dev-use1", "image")
	require.NotNil(t, section)
	assert.Equal(t, "terraform", section["vars"].(map[string]any)["source"])
}

func TestFindComponentSectionInCachedStacks_PackerOnly(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"packer": map[string]any{
					"image": map[string]any{"vars": map[string]any{"source": "packer"}},
				},
			},
		},
	}

	section := findComponentSectionInCachedStacks(stacks, "dev-use1", "image")
	require.NotNil(t, section)
	assert.Equal(t, "packer", section["vars"].(map[string]any)["source"])
}

// TestFindComponentSectionInCachedStacks_RegisteredProviderTypes guards
// against a dependency resolving to nothing for any component type
// registered via the component-provider registry (previously only
// terraform/helmfile were checked here).
//
//nolint:paralleltest // registerFakeComponentTypes mutates the shared component registry (comp.Reset/comp.Register); must run serially.
func TestFindComponentSectionInCachedStacks_RegisteredProviderTypes(t *testing.T) {
	registerFakeComponentTypes(t, cfg.HelmComponentType, cfg.KubernetesComponentType, "test-provider")
	require.NotEmpty(t, comp.ListTypes(), "test setup should have registered fake provider types")

	for _, componentType := range comp.ListTypes() {
		stacks := map[string]any{
			"dev-use1": map[string]any{
				"components": map[string]any{
					componentType: map[string]any{
						"widget": map[string]any{
							"vars": map[string]any{"marker": componentType},
						},
					},
				},
			},
		}

		section := findComponentSectionInCachedStacks(stacks, "dev-use1", "widget")
		require.NotNil(t, section, "component type %q should resolve", componentType)
		assert.Equal(t, componentType, section["vars"].(map[string]any)["marker"])
	}
}

//nolint:paralleltest // registerFakeComponentTypes mutates the shared component registry (comp.Reset/comp.Register); must run serially.
func TestComponentSectionSearchOrder_IncludesLegacyAndRegisteredTypes(t *testing.T) {
	registerFakeComponentTypes(t, cfg.HelmComponentType, cfg.KubernetesComponentType, "test-provider")
	require.NotEmpty(t, comp.ListTypes(), "test setup should have registered fake provider types")

	order := componentSectionSearchOrder()
	assert.Contains(t, order, cfg.TerraformComponentType)
	assert.Contains(t, order, cfg.HelmfileComponentType)
	assert.Contains(t, order, cfg.PackerComponentType)
	for _, componentType := range comp.ListTypes() {
		assert.Contains(t, order, componentType)
	}
}

func TestFindComponentSectionInCachedStacks_InvalidStackSection(t *testing.T) {
	t.Parallel()

	// Stack section is not a map.
	stacks := map[string]any{"bad": "not-a-map"}
	assert.Nil(t, findComponentSectionInCachedStacks(stacks, "bad", "vpc"))

	// Components section is not a map.
	stacks2 := map[string]any{"dev": map[string]any{"components": "not-a-map"}}
	assert.Nil(t, findComponentSectionInCachedStacks(stacks2, "dev", "vpc"))
}

func TestFindDependentsByScan_SkipsAbstractAndSelf(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					// Self — should be skipped.
					"vpc": map[string]any{
						"vars": map[string]any{"tenant": "dev"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
					// Abstract — should be skipped.
					"abstract-thing": map[string]any{
						"metadata": map[string]any{"type": "abstract"},
						"vars":     map[string]any{"tenant": "dev"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
					// Valid dependent.
					"app": map[string]any{
						"vars": map[string]any{"tenant": "dev", "environment": "use1"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
					// No vars — should be skipped.
					"no-vars": map[string]any{
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc"},
							},
						},
					},
					// No dependencies — should be skipped.
					"no-deps": map[string]any{
						"vars": map[string]any{"tenant": "dev"},
					},
					// Invalid component map — should be skipped.
					"bad": "not-a-map",
				},
				// Invalid component type section — should be skipped.
				"invalid-type": "not-a-map",
			},
		},
		"prod-use1": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"vpc": map[string]any{
						"vars": map[string]any{"tenant": "dev"},
						"dependencies": map[string]any{
							"components": []any{
								map[string]any{"component": "vpc", "stack": "dev-use1"},
							},
						},
					},
				},
			},
		},
		// Invalid stack section — should be skipped.
		"bad-stack": "not-a-map",
		// Missing components — should be skipped.
		"empty-stack": map[string]any{"no-components": true},
	}

	args := &DescribeDependentsArgs{
		Component: "vpc",
		Stack:     "dev-use1",
	}
	providedVars := &schema.Context{Tenant: "dev"}

	deps, err := findDependentsByScan(nil, args, stacks, providedVars, false)
	require.NoError(t, err)
	require.Len(t, deps, 2, "only the valid same-stack and cross-stack dependents should be returned")
	actual := []string{
		deps[0].Component + "@" + deps[0].Stack,
		deps[1].Component + "@" + deps[1].Stack,
	}
	assert.ElementsMatch(t, []string{"app@dev-use1", "vpc@prod-use1"}, actual)
}

func TestFindDependentsFromIndex_SkipsSelfReference(t *testing.T) {
	t.Parallel()

	idx := dependencyIndex{
		"vpc": {
			{
				StackName:          "dev-use1",
				StackComponentName: "vpc", // Self-reference.
				StackComponentType: "terraform",
				StackComponentVars: schema.Context{Tenant: "dev"},
				DepSource:          dependencySourceDependenciesComponents,
				DependsOn:          schema.ComponentDependency{Component: "vpc"},
			},
		},
	}
	args := &DescribeDependentsArgs{Component: "vpc", Stack: "dev-use1", DepIndex: idx}
	providedVars := &schema.Context{Tenant: "dev"}

	result, err := findDependentsFromIndex(nil, args, providedVars, false)
	require.NoError(t, err)
	assert.Empty(t, result, "self-references should be skipped")
}

func TestFindDependentsFromIndex_IncludesCrossStackSameNameDependent(t *testing.T) {
	t.Parallel()

	idx := dependencyIndex{
		"vpc": {
			{
				StackName:          "prod-use1",
				StackComponentName: "vpc",
				StackComponentType: "terraform",
				StackComponentVars: schema.Context{Tenant: "dev"},
				DepSource:          dependencySourceDependenciesComponents,
				DependsOn: schema.ComponentDependency{
					Component: "vpc",
					Stack:     "dev-use1",
				},
			},
		},
	}
	args := &DescribeDependentsArgs{Component: "vpc", Stack: "dev-use1", DepIndex: idx}
	providedVars := &schema.Context{Tenant: "dev"}

	result, err := findDependentsFromIndex(nil, args, providedVars, false)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "vpc", result[0].Component)
	assert.Equal(t, "prod-use1", result[0].Stack)
}

func TestExecuteDescribeDependents_IgnoresOptionalAvailableCrossTypeTarget(t *testing.T) {
	t.Parallel()

	optional := false
	stacks := map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"image": map[string]any{
						"metadata": map[string]any{"enabled": false},
						"vars":     map[string]any{"tenant": "dev"},
					},
					"app": map[string]any{
						"vars": map[string]any{"tenant": "dev"},
						"dependencies": map[string]any{
							"components": []any{map[string]any{"component": "image", "kind": "packer", "required": optional}},
						},
					},
				},
				"packer": map[string]any{
					"image": map[string]any{"vars": map[string]any{"tenant": "dev"}},
				},
			},
		},
	}

	for _, test := range []struct {
		name  string
		index dependencyIndex
	}{
		{
			name: "index",
			index: dependencyIndex{
				"image": {
					{
						StackName:          "dev",
						StackComponentName: "app",
						StackComponentType: "terraform",
						StackComponentVars: schema.Context{Tenant: "dev"},
						DepSource:          dependencySourceDependenciesComponents,
						DependsOn: schema.ComponentDependency{
							Component: "image",
							Kind:      "packer",
							Required:  &optional,
						},
					},
				},
			},
		},
		{name: "scan"},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			args := &DescribeDependentsArgs{
				Component: "image",
				Stack:     "dev",
				Stacks:    stacks,
				DepIndex:  test.index,
			}

			dependents, err := ExecuteDescribeDependents(&schema.AtmosConfiguration{}, args)
			require.NoError(t, err)
			require.Empty(t, dependents)
		})
	}
}

func TestExecuteDescribeDependents_IgnoresRequiredUnavailableCrossTypeTarget(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"image": map[string]any{"vars": map[string]any{"tenant": "dev"}},
					"app": map[string]any{
						"vars": map[string]any{"tenant": "dev"},
						"dependencies": map[string]any{
							"components": []any{map[string]any{"component": "image", "kind": "packer"}},
						},
					},
				},
				"packer": map[string]any{
					"image": map[string]any{
						"metadata": map[string]any{"enabled": false},
						"vars":     map[string]any{"tenant": "dev"},
					},
				},
			},
		},
	}

	for _, test := range []struct {
		name  string
		index dependencyIndex
	}{
		{
			name: "index",
			index: dependencyIndex{
				"image": {
					{
						StackName:          "dev",
						StackComponentName: "app",
						StackComponentType: "terraform",
						StackComponentVars: schema.Context{Tenant: "dev"},
						DepSource:          dependencySourceDependenciesComponents,
						DependsOn: schema.ComponentDependency{
							Component: "image",
							Kind:      "packer",
						},
					},
				},
			},
		},
		{name: "scan"},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			args := &DescribeDependentsArgs{
				Component: "image",
				Stack:     "dev",
				Stacks:    stacks,
				DepIndex:  test.index,
			}

			dependents, err := ExecuteDescribeDependents(&schema.AtmosConfiguration{}, args)
			require.NoError(t, err)
			require.Empty(t, dependents)
		})
	}
}

func TestFindDependentsByScan_ReportsInvalidVarsContext(t *testing.T) {
	t.Parallel()

	stacks := map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{"tenant": []any{"invalid"}},
						"dependencies": map[string]any{
							"components": []any{map[string]any{"component": "image"}},
						},
					},
				},
			},
		},
	}

	_, err := findDependentsByScan(nil, &DescribeDependentsArgs{Component: "image", Stack: "dev"}, stacks, &schema.Context{}, false)
	require.Error(t, err)
	require.ErrorContains(t, err, `component "app"`)
	require.ErrorContains(t, err, `stack "dev"`)
}

func TestDependencyIndexOutputBoundAttributes(t *testing.T) {
	t.Parallel()
	ref := yamlsource.Source{Tag: "!terraform.state", Argument: "vpc .attrs", ComponentOutput: true}.Encode()
	vars := map[string]any{"attributes": ref, "stage": "dev"}
	stacks := map[string]any{"dev": map[string]any{"components": map[string]any{"terraform": map[string]any{
		"vpc": map[string]any{"vars": map[string]any{"attributes": ref}},
		"app": map[string]any{
			"vars":         vars,
			"dependencies": map[string]any{"components": []any{map[string]any{"component": "vpc"}}},
		},
	}}}}
	index, err := buildDependencyIndexWithError(stacks)
	require.NoError(t, err)
	require.Len(t, index["vpc"], 1)
	entry := index["vpc"][0]
	require.Equal(t, ref, entry.StackComponentVarsSection["attributes"])
	require.Equal(t, schema.Context{Stage: "dev"}, entry.StackComponentVars)
	for _, idx := range []dependencyIndex{index, nil} {
		dependents, err := ExecuteDescribeDependents(&schema.AtmosConfiguration{}, &DescribeDependentsArgs{
			Stack: "dev", Component: "vpc", Stacks: stacks, DepIndex: idx,
		})
		require.NoError(t, err)
		require.Len(t, dependents, 1)
		require.Equal(t, "app", dependents[0].Component)
	}
	vars["attributes"] = "invalid"
	_, err = buildDependencyIndexWithError(stacks)
	require.ErrorContains(t, err, "attributes")
}

func TestDependentNamesWithOutputBoundAttributes(t *testing.T) {
	t.Parallel()
	config := &schema.AtmosConfiguration{}
	config.Stacks.NamePattern = "{stage}"
	const withAttrs = "{component}-{attributes}"
	const componentOnly = "{component}"
	unresolved := yamlsource.Source{Tag: "!terraform.state", Argument: "vpc .attrs", ComponentOutput: true}.Encode()
	for _, tc := range []struct {
		attributes                        any
		spaceliftPattern, atlantisPattern string
		wantSpacelift, wantAtlantis       string
	}{
		{unresolved, withAttrs, withAttrs, "", ""},
		{unresolved, componentOnly, componentOnly, "app", "app"},
		{unresolved, withAttrs, componentOnly, "", "app"},
		{unresolved, componentOnly, withAttrs, "app", ""},
		{[]any{"blue", "green"}, withAttrs, withAttrs, "app-blue-green", "app-blue-green"},
	} {
		entry := dependencyIndexEntry{
			StackName: "dev", StackComponentType: "terraform", StackComponentName: "app",
			StackComponentVarsSection: map[string]any{"stage": "dev", "attributes": tc.attributes},
			SettingsSection: map[string]any{
				"spacelift": map[string]any{"workspace_enabled": true, "stack_name_pattern": tc.spaceliftPattern},
				"atlantis":  map[string]any{"project_template": map[string]any{"name": tc.atlantisPattern}},
			},
		}
		d := buildDependentEntry(config, &DescribeDependentsArgs{}, &entry)
		require.Equal(t, tc.wantSpacelift, d.SpaceliftStack)
		require.Equal(t, tc.wantAtlantis, d.AtlantisProject)
	}
}

func TestDependentNamesWithOutputBoundContextTokens(t *testing.T) {
	t.Parallel()
	config := &schema.AtmosConfiguration{}
	config.Stacks.NamePattern = "{tenant}"
	ref := yamlsource.Source{Tag: "!terraform.state", Argument: "env .identity", ComponentOutput: true}.Encode()
	for _, field := range []string{"namespace", "tenant", "environment", "stage", "region", "attributes"} {
		vars := map[string]any{"tenant": "acme", field: ref}
		for _, tc := range []struct{ pattern, want string }{
			{"{component}-{" + field + "}", ""},
			{"{component}", "app"},
		} {
			entry := dependencyIndexEntry{
				StackName: "dev", StackComponentType: "terraform", StackComponentName: "app",
				StackComponentVarsSection: vars,
				SettingsSection: map[string]any{
					"spacelift": map[string]any{"workspace_enabled": true, "stack_name_pattern": tc.pattern},
					"atlantis":  map[string]any{"project_template": map[string]any{"name": tc.pattern}},
				},
			}
			d := buildDependentEntry(config, &DescribeDependentsArgs{}, &entry)
			require.Equal(t, tc.want, d.AtlantisProject, field)
			require.Equal(t, tc.want, d.SpaceliftStack, field)
		}
	}
}

func TestSameNameCrossKindDependents(t *testing.T) {
	t.Parallel()
	component := func() map[string]any {
		return map[string]any{"web": map[string]any{
			"vars":         map[string]any{},
			"dependencies": map[string]any{"components": []any{map[string]any{"name": "web", "kind": "terraform"}}},
		}}
	}
	stacks := map[string]any{"prod": map[string]any{"components": map[string]any{"terraform": component(), "helmfile": component()}}}
	args := &DescribeDependentsArgs{Stack: "prod", Component: "web", componentType: "terraform", DepIndex: buildDependencyIndex(stacks)}
	scanned, err := findDependentsByScan(nil, args, stacks, &schema.Context{}, false)
	require.NoError(t, err)
	indexed, err := findDependentsFromIndexWithStacks(nil, args, &schema.Context{}, false, stacks)
	require.NoError(t, err)
	for _, deps := range [][]schema.Dependent{scanned, indexed} {
		require.Len(t, deps, 1)
		require.Equal(t, "helmfile", deps[0].ComponentType)
		require.Equal(t, "web", deps[0].Component)
	}
}
