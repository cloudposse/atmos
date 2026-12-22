package valuesfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "values.yaml"), []byte("a: 1\n"), 0o600))
	absolute := filepath.Join(dir, "elsewhere", "values.yaml")

	tests := []struct {
		name          string
		ref           string
		componentPath string
		want          string
	}{
		{name: "empty ref", ref: "", componentPath: dir, want: ""},
		{name: "empty component path", ref: "values.yaml", componentPath: "", want: "values.yaml"},
		{name: "absolute ref", ref: absolute, componentPath: dir, want: absolute},
		{name: "dot-relative ref", ref: "./chart", componentPath: dir, want: filepath.Join(dir, "chart")},
		{name: "parent-relative ref", ref: filepath.Join("..", "shared", "values.yaml"), componentPath: dir, want: filepath.Join(dir, "..", "shared", "values.yaml")},
		{name: "ref present in the component directory", ref: "values.yaml", componentPath: dir, want: filepath.Join(dir, "values.yaml")},
		{name: "ref missing from the component directory", ref: filepath.Join("config", "values.yaml"), componentPath: dir, want: filepath.Join("config", "values.yaml")},
		{name: "repository reference", ref: "bitnami/nginx", componentPath: dir, want: "bitnami/nginx"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Resolve(tt.ref, tt.componentPath))
		})
	}
}
