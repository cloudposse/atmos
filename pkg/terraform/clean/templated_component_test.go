package clean

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestResolveTemplatedComponentFolder processes the stack again with static-only, folder-scoped
// rendering only when the component folder is a template, and keeps the first result on failure.
func TestResolveTemplatedComponentFolder(t *testing.T) {
	templated := schema.ConfigAndStacksInfo{
		FinalComponent: "{{ .settings.track }}/vpc",
		ComponentSection: map[string]any{
			"metadata": map[string]any{"component": "{{ .settings.track }}/vpc"},
		},
	}
	plain := schema.ConfigAndStacksInfo{
		FinalComponent:   "vpc",
		ComponentSection: map[string]any{"component": "vpc"},
	}
	rendered := schema.ConfigAndStacksInfo{FinalComponent: "vpc", ComponentFolderPrefix: "beta"}

	tests := []struct {
		name      string
		config    schema.AtmosConfiguration
		resolved  schema.ConfigAndStacksInfo
		renderErr error
		wantCall  bool
		want      schema.ConfigAndStacksInfo
	}{
		{name: "templated metadata component is rendered", resolved: templated, wantCall: true, want: rendered},
		{name: "plain component is kept", resolved: plain, want: plain},
		{name: "render failure keeps the first result", resolved: templated, renderErr: errUtils.ErrInvalidTemplateFunc, wantCall: true, want: templated},
		{
			name:     "project delimiters decide what is a template",
			config:   schema.AtmosConfiguration{Templates: schema.Templates{Settings: schema.TemplatesSettings{Delimiters: []string{"[[", "]]"}}}},
			resolved: templated,
			want:     templated,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request *schema.ConfigAndStacksInfo
			service := NewService(&mockStackProcessor{
				processStacksFn: func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
					request = &info
					return rendered, tt.renderErr
				},
			})
			got := service.resolveTemplatedComponentFolder(&tt.config, schema.ConfigAndStacksInfo{ComponentFromArg: "net", Stack: "beta"}, tt.resolved)
			assert.Equal(t, tt.want, got)
			if !tt.wantCall {
				assert.Nil(t, request)
				return
			}
			require.NotNil(t, request)
			assert.True(t, request.StaticTemplatesOnly)
			assert.Equal(t, [][]string{{"component"}}, request.EvaluationPaths)
			assert.Equal(t, "net", request.ComponentFromArg)
		})
	}
}
