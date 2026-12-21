package dependencies

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findComponentSectionInCachedStacks(stacks map[string]any, stack, name string) map[string]any {
	section, _ := LookupComponent(stacks, stack, name, "", []string{"terraform", "helmfile", "packer"})
	return section
}

func TestLookupComponentKind(t *testing.T) {
	t.Parallel()
	sections := map[string]any{}
	for _, kind := range []string{"zeta", "alpha", "terraform", "helmfile"} {
		sections[kind] = map[string]any{"web": map[string]any{"marker": kind}}
	}
	stacks := map[string]any{"prod": map[string]any{"components": sections}}
	for _, tc := range []struct {
		kind  string
		order []string
		want  string
	}{
		{"helmfile", []string{"terraform"}, "helmfile"},
		{"", []string{"missing", "terraform"}, "terraform"},
		{"", nil, "alpha"},
	} {
		section, kind := LookupComponent(stacks, "prod", "web", tc.kind, tc.order)
		require.Equal(t, tc.want, kind)
		require.Equal(t, tc.want, section["marker"])
	}
	section, kind := LookupComponent(stacks, "prod", "web", "missing", nil)
	require.Nil(t, section)
	require.Equal(t, "missing", kind)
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

func TestFindComponentSectionInCachedStacks_InvalidStackSection(t *testing.T) {
	t.Parallel()

	// Stack section is not a map.
	stacks := map[string]any{"bad": "not-a-map"}
	assert.Nil(t, findComponentSectionInCachedStacks(stacks, "bad", "vpc"))

	// Components section is not a map.
	stacks2 := map[string]any{"dev": map[string]any{"components": "not-a-map"}}
	assert.Nil(t, findComponentSectionInCachedStacks(stacks2, "dev", "vpc"))
}
