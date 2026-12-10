package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func stackWithDependency(kind string) map[string]any {
	dep := map[string]any{"component": "app-image"}
	if kind != "" {
		dep["kind"] = kind
	}
	return map[string]any{"components": map[string]any{
		"terraform": map[string]any{"app": map[string]any{
			"dependencies": map[string]any{"components": []any{dep}},
		}},
		"container": map[string]any{"app-image": map[string]any{}},
	}}
}

func TestCheckDependencyKinds(t *testing.T) {
	registered := []string{"terraform", "helmfile", "container"}

	tests := []struct {
		name       string
		config     map[string]any
		registered []string
		wantErr    bool
		wantIn     []string
	}{
		{name: "container kind passes", config: stackWithDependency("container"), registered: registered},
		{name: "default kind passes", config: stackWithDependency(""), registered: registered},
		{name: "registered kind passes", config: stackWithDependency("helmfile"), registered: registered},
		{
			name: "unknown kind fails", config: stackWithDependency("nope"), registered: registered, wantErr: true,
			wantIn: []string{`"nope"`, "container", "helmfile", "terraform", "prod", `"app"`},
		},
		{name: "a type the stack defines passes", config: stackWithDependency("container"), registered: []string{"terraform"}},
		{name: "no registered types skips the check", config: stackWithDependency("nope"), registered: nil},
		{name: "no dependencies passes", config: map[string]any{"components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}}}, registered: registered},
		{name: "no components section passes", config: map[string]any{}, registered: registered},
		{
			name: "file and folder dependencies are not checked",
			config: map[string]any{"components": map[string]any{"terraform": map[string]any{"app": map[string]any{
				"dependencies": map[string]any{"files": []any{"a.txt"}, "folders": []any{"dir"}},
			}}}},
			registered: registered,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDependencyKinds("prod", tt.config, tt.registered)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrDependencyResolution)
			for _, want := range tt.wantIn {
				assert.Contains(t, err.Error(), want)
			}
		})
	}
}
