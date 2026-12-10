package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// mixedTypeStacks builds an in-memory stacks map in which components of different types depend on a
// container component. It needs no files, so the test runs without a repository or a fixture tree.
//
// The target type of a dependency is its `kind`, and it defaults to the type of the declaring
// component. A link across types therefore needs an explicit `kind`.
//
//   - terraform `app`, helmfile `chart` and packer `ami` declare `kind: container`: linked.
//   - terraform `legacy` uses `settings.depends_on`, which has no kind: it means a terraform target.
//   - packer `no-kind` uses `dependencies.components` without a kind: it means a packer target.
//   - terraform `unrelated` depends on nothing.
func mixedTypeStacks() map[string]any {
	vars := func() map[string]any { return map[string]any{"stage": "prod"} }
	onContainer := func() map[string]any {
		return map[string]any{
			"components": []any{map[string]any{"component": "app-image", "kind": "container"}},
		}
	}
	return map[string]any{
		"prod": map[string]any{
			"components": map[string]any{
				"container": map[string]any{
					"app-image": map[string]any{"vars": vars()},
				},
				"terraform": map[string]any{
					"app":       map[string]any{"vars": vars(), "dependencies": onContainer()},
					"unrelated": map[string]any{"vars": vars()},
					"legacy": map[string]any{
						"vars": vars(),
						"settings": map[string]any{
							"depends_on": map[any]any{1: map[string]any{"component": "app-image"}},
						},
					},
				},
				"helmfile": map[string]any{
					"chart": map[string]any{"vars": vars(), "dependencies": onContainer()},
				},
				"packer": map[string]any{
					"ami": map[string]any{"vars": vars(), "dependencies": onContainer()},
					"no-kind": map[string]any{
						"vars": vars(),
						"dependencies": map[string]any{
							"components": []any{map[string]any{"component": "app-image"}},
						},
					},
				},
			},
		},
	}
}

// TestDescribeDependents_AcrossComponentTypes proves that `describe dependents` (the lookup that
// `describe affected --include-dependents` uses) links components of different types. It needs no
// output contract: the links come from the declared dependencies only.
func TestDescribeDependents_AcrossComponentTypes(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	dependents, err := ExecuteDescribeDependents(atmosConfig, &DescribeDependentsArgs{
		Component: "app-image",
		Stack:     "prod",
		Stacks:    mixedTypeStacks(),
	})
	require.NoError(t, err)

	got := map[string]string{}
	for i := range dependents {
		got[dependents[i].Component] = dependents[i].ComponentType
	}

	require.Positive(t, len(dependents), "the container component must have dependents")
	assert.Equal(t, map[string]string{
		"app":   "terraform",
		"chart": "helmfile",
		"ami":   "packer",
	}, got)
	// The kind defaults to the declaring type, so these two mean a same-type target and are not
	// linked to the container component. This pins the current behavior.
	assert.NotContains(t, got, "legacy", "settings.depends_on has no kind, so it cannot cross types")
	assert.NotContains(t, got, "no-kind", "a dependency without a kind targets the declaring type")
	assert.NotContains(t, got, "unrelated", "a component with no dependency must not be listed")
}

// TestDescribeDependents_AcrossComponentTypes_NoDependents is the negative path: a component that
// nothing depends on has no dependents, whatever its type.
func TestDescribeDependents_AcrossComponentTypes_NoDependents(t *testing.T) {
	dependents, err := ExecuteDescribeDependents(&schema.AtmosConfiguration{}, &DescribeDependentsArgs{
		Component: "unrelated",
		Stack:     "prod",
		Stacks:    mixedTypeStacks(),
	})
	require.NoError(t, err)
	assert.Empty(t, dependents)
}
