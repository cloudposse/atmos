package custom

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestRegisterCustomComponentKindsBasePaths(t *testing.T) {
	config := &schema.AtmosConfiguration{
		Commands: []schema.Command{
			{Name: "a", Commands: []schema.Command{
				{Name: "bare", Component: &schema.CommandComponent{Type: "kindfirst"}},
				{Name: "declared", Component: &schema.CommandComponent{Type: "kindfirst", BasePath: "custom/first"}},
			}},
			{Name: "b", Component: &schema.CommandComponent{Type: "kindsecond"}},
		},
	}
	declared := map[string]string{}
	collectCustomComponentKinds(config.Commands, declared)
	assert.Equal(t, map[string]string{"kindfirst": "custom/first", "kindsecond": ""}, declared)
	assert.Equal(t, "custom/first", customKindBasePath(config, "kindfirst", declared["kindfirst"]))
	assert.Equal(t, filepath.ToSlash(filepath.Join("components", "kindsecond")), customKindBasePath(config, "kindsecond", ""))

	config.Components.Plugins = map[string]any{"kindsecond": map[string]any{"base_path": "plugins/second"}}
	assert.Equal(t, "plugins/second", customKindBasePath(config, "kindsecond", ""))
}
