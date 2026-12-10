package output

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func resolveStacks() map[string]any {
	return map[string]any{
		"prod": map[string]any{"components": map[string]any{
			"container": map[string]any{"app-image": map[string]any{}, "shared": map[string]any{}},
			"terraform": map[string]any{"app": map[string]any{}, "shared": map[string]any{}},
		}},
		"empty": map[string]any{},
	}
}

func TestResolveType(t *testing.T) {
	tests := []struct {
		name    string
		ref     ComponentRef
		want    string
		wantErr error
		inMsg   []string
	}{
		{name: "single type", ref: ComponentRef{Component: "app-image", Stack: "prod"}, want: "container"},
		{name: "other type", ref: ComponentRef{Component: "app", Stack: "prod"}, want: "terraform"},
		{
			name: "two types share the name", ref: ComponentRef{Component: "shared", Stack: "prod"},
			wantErr: errUtils.ErrOutputAmbiguousComponent, inMsg: []string{"container and terraform", "rename"},
		},
		{name: "unknown component", ref: ComponentRef{Component: "ghost", Stack: "prod"}, wantErr: errUtils.ErrOutputComponentNotFound},
		{name: "unknown stack", ref: ComponentRef{Component: "app", Stack: "dev"}, wantErr: errUtils.ErrOutputComponentNotFound},
		{name: "stack without components", ref: ComponentRef{Component: "app", Stack: "empty"}, wantErr: errUtils.ErrOutputComponentNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveType(resolveStacks(), tt.ref)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				for _, m := range tt.inMsg {
					assert.Contains(t, err.Error(), m)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
