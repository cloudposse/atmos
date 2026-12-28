package cachepaths

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsRunState(t *testing.T) {
	clones := filepath.Join("stack-imports", "abc"+ClonesDirSuffix)
	tests := []struct {
		name string
		rel  string
		want bool
	}{
		{name: "lock file", rel: filepath.Join(clones, LockName), want: true},
		{name: "leases directory", rel: filepath.Join(clones, LeasesDirName), want: true},
		{name: "lease", rel: filepath.Join(clones, LeasesDirName, "v-1", "lease-1"), want: true},
		{name: "cache root is the parent", rel: filepath.Join("abc"+ClonesDirSuffix, LockName), want: true},
		{name: "source directory", rel: clones},
		{name: "pointer file", rel: filepath.Join(clones, "current")},
		{name: "leases directory in a clone", rel: filepath.Join(clones, "v-1", LeasesDirName, "a.yaml")},
		{name: "lock file in a clone", rel: filepath.Join(clones, "v-1", LockName)},
		{name: "other directory", rel: filepath.Join("vendor", LeasesDirName, "a")},
		{name: "single element", rel: LockName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsRunState(tt.rel))
		})
	}
}
