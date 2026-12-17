package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// sameNameStacks defines `app` as both a terraform and a helmfile component in one stack, with
// one dependent of each type.
func sameNameStacks() map[string]any {
	return map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{"vars": map[string]any{"stage": "dev"}},
					"tf-consumer": map[string]any{
						"vars":         map[string]any{"stage": "dev"},
						"dependencies": map[string]any{"components": []any{map[string]any{"name": "app"}}},
					},
				},
				"helmfile": map[string]any{
					"app": map[string]any{"vars": map[string]any{"stage": "dev"}},
					"hf-consumer": map[string]any{
						"vars":         map[string]any{"stage": "dev"},
						"dependencies": map[string]any{"components": []any{map[string]any{"name": "app"}}},
					},
				},
			},
		},
	}
}

func dependentNames(dependents []schema.Dependent) []string {
	names := make([]string, 0, len(dependents))
	for i := range dependents {
		names = append(names, dependents[i].Component)
	}
	return names
}

func TestResolveProvidedComponentSection(t *testing.T) {
	stacks := sameNameStacks()

	t.Run("ambiguous name is rejected when requested", func(t *testing.T) {
		_, _, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "app", Stack: "dev", rejectAmbiguousType: true})
		require.ErrorIs(t, err, errUtils.ErrAmbiguousComponentType)
		assert.Equal(t, 2, errUtils.GetExitCode(err))
	})

	t.Run("explicit type selects that type", func(t *testing.T) {
		section, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "app", Stack: "dev", ComponentType: "helmfile", rejectAmbiguousType: true})
		require.NoError(t, err)
		assert.Equal(t, "helmfile", componentType)
		assert.NotNil(t, section)
	})

	t.Run("explicit type that does not define the component returns no section", func(t *testing.T) {
		section, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "tf-consumer", Stack: "dev", ComponentType: "helmfile"})
		require.NoError(t, err)
		assert.Equal(t, "helmfile", componentType)
		assert.Nil(t, section)
	})

	t.Run("unique name is resolved without a type", func(t *testing.T) {
		section, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "hf-consumer", Stack: "dev", rejectAmbiguousType: true})
		require.NoError(t, err)
		assert.Equal(t, "helmfile", componentType)
		assert.NotNil(t, section)
	})

	t.Run("internal kind from affected traversal selects that type", func(t *testing.T) {
		section, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "app", Stack: "dev", componentType: "helmfile", rejectAmbiguousType: true})
		require.NoError(t, err)
		assert.Equal(t, "helmfile", componentType)
		assert.NotNil(t, section)
	})

	t.Run("explicit type wins over the internal kind", func(t *testing.T) {
		_, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "app", Stack: "dev", ComponentType: "terraform", componentType: "helmfile"})
		require.NoError(t, err)
		assert.Equal(t, "terraform", componentType)
	})

	t.Run("ambiguity check is opt-in", func(t *testing.T) {
		_, componentType, err := resolveProvidedComponentSection(stacks, &DescribeDependentsArgs{Component: "app", Stack: "dev"})
		require.NoError(t, err)
		assert.Equal(t, "terraform", componentType, "without the check the first type in search order wins, as before")
	})

	t.Run("unknown stack defines no types", func(t *testing.T) {
		assert.Empty(t, componentTypesDefining(stacks, "prod", "app"))
	})
}

func TestExecuteDescribeDependents_ComponentType(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("helmfile type returns the helmfile dependent", func(t *testing.T) {
		dependents, err := ExecuteDescribeDependents(atmosConfig, &DescribeDependentsArgs{
			Component: "app", Stack: "dev", ComponentType: "helmfile", Stacks: sameNameStacks(), rejectAmbiguousType: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"hf-consumer"}, dependentNames(dependents))
	})

	t.Run("terraform type returns the terraform dependent", func(t *testing.T) {
		dependents, err := ExecuteDescribeDependents(atmosConfig, &DescribeDependentsArgs{
			Component: "app", Stack: "dev", ComponentType: "terraform", Stacks: sameNameStacks(), rejectAmbiguousType: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"tf-consumer"}, dependentNames(dependents))
	})

	t.Run("no type is an error for an ambiguous name", func(t *testing.T) {
		_, err := ExecuteDescribeDependents(atmosConfig, &DescribeDependentsArgs{
			Component: "app", Stack: "dev", Stacks: sameNameStacks(), rejectAmbiguousType: true,
		})
		require.ErrorIs(t, err, errUtils.ErrAmbiguousComponentType)
	})
}

// TestDescribeDependentsExec_PassesComponentType verifies the command path forwards --type and
// asks for ambiguous names to be rejected.
func TestDescribeDependentsExec_PassesComponentType(t *testing.T) {
	var got *DescribeDependentsArgs
	d := &describeDependentsExec{
		atmosConfig: &schema.AtmosConfiguration{},
		executeDescribeDependents: func(_ *schema.AtmosConfiguration, args *DescribeDependentsArgs) ([]schema.Dependent, error) {
			got = args
			return nil, errUtils.ErrAmbiguousComponentType
		},
	}

	err := d.Execute(&DescribeDependentsExecProps{Component: "app", Stack: "dev", ComponentType: "helmfile", Format: "json"})
	require.ErrorIs(t, err, errUtils.ErrAmbiguousComponentType)
	require.NotNil(t, got)
	assert.Equal(t, "helmfile", got.ComponentType)
	assert.True(t, got.rejectAmbiguousType)
}
