package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func componentsOf(byType map[string][]string) map[string]any {
	components := map[string]any{}
	for componentType, names := range byType {
		section := map[string]any{}
		for _, name := range names {
			section[name] = map[string]any{}
		}
		components[componentType] = section
	}
	return map[string]any{"components": components}
}

func TestCheckUniqueComponentNames(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		wantIn  []string
		wantErr bool
	}{
		{name: "no components section", config: map[string]any{}},
		{name: "unique names pass", config: componentsOf(map[string][]string{"terraform": {"vpc", "app"}, "container": {"app-image"}})},
		{name: "one type with many components passes", config: componentsOf(map[string][]string{"terraform": {"a", "b", "c"}})},
		{
			name:    "two types share a name",
			config:  componentsOf(map[string][]string{"terraform": {"app"}, "container": {"app"}}),
			wantErr: true,
			wantIn:  []string{`"app"`, "container and terraform", "prod"},
		},
		{
			name:    "three types share a name",
			config:  componentsOf(map[string][]string{"terraform": {"app"}, "helmfile": {"app"}, "container": {"app"}}),
			wantErr: true,
			wantIn:  []string{"container and helmfile and terraform"},
		},
		{
			name:    "every duplicate is listed",
			config:  componentsOf(map[string][]string{"terraform": {"a", "b"}, "helm": {"a", "b"}}),
			wantErr: true,
			wantIn:  []string{`"a" is defined as`, `"b" is defined as`},
		},
		{name: "a custom component type counts", config: componentsOf(map[string][]string{"terraform": {"app"}, "mytype": {"app"}}), wantErr: true, wantIn: []string{"mytype"}},
		{name: "names that differ in case are different", config: componentsOf(map[string][]string{"terraform": {"App"}, "container": {"app"}})},
		{name: "a section that is not a map is ignored", config: map[string]any{"components": map[string]any{"terraform": "not a map", "container": map[string]any{"app": map[string]any{}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkUniqueComponentNames("prod", tt.config)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrDuplicateComponentName)
			formatted := errUtils.Format(err, errUtils.FormatterConfig{})
			for _, want := range tt.wantIn {
				assert.Contains(t, formatted, want)
			}
			assert.Contains(t, formatted, "Rename one of the components", "the error says how to fix it")
		})
	}
}
