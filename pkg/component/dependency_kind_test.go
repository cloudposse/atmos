package component

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Every registered type is a valid `kind`, including container (FR-009).
func TestValidateDependencyKinds(t *testing.T) {
	t.Cleanup(Reset)
	Reset()
	for _, kind := range []string{"terraform", "container", "packer"} {
		require.NoError(t, Register(&testProvider{componentType: kind}))
	}

	tests := []struct {
		name    string
		deps    []schema.ComponentDependency
		wantErr bool
	}{
		{name: "no dependencies"},
		{name: "empty kind defaults to the declaring type", deps: []schema.ComponentDependency{{Component: "a"}}},
		{name: "container is a valid target", deps: []schema.ComponentDependency{{Component: "image", Kind: "container"}}},
		{name: "terraform is a valid target", deps: []schema.ComponentDependency{{Component: "vpc", Kind: "terraform"}}},
		{name: "legacy file dependencies are not component kinds", deps: []schema.ComponentDependency{{Kind: "file", Path: "a.txt"}}},
		{name: "legacy folder dependencies are not component kinds", deps: []schema.ComponentDependency{{Kind: "folder", Path: "dir"}}},
		{name: "an unregistered kind fails", deps: []schema.ComponentDependency{{Component: "x", Kind: "cobol"}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDependencyKinds(tt.deps)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrDependencyResolution)
			// The error names the bad kind and lists the supported ones.
			assert.Contains(t, err.Error(), "cobol")
			assert.Contains(t, err.Error(), "container, packer, terraform")
		})
	}
}
