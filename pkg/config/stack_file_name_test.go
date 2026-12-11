package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStackFileName(t *testing.T) {
	base := filepath.Join(t.TempDir(), "stacks")
	tests := []struct {
		name     string
		basePath string
		file     string
		want     string
	}{
		{name: "yaml under the base path", basePath: base, file: filepath.Join(base, "orgs", "dev.yaml"), want: "orgs/dev"},
		{name: "yml extension", basePath: base, file: filepath.Join(base, "prod.yml"), want: "prod"},
		{name: "empty base path uses the file's directory", basePath: "", file: filepath.Join(base, "dev.yaml"), want: "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, filepath.ToSlash(StackFileName(tt.basePath, tt.file)))
		})
	}
}
