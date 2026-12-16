package lockfile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestRequireSelectedArtifacts(t *testing.T) {
	lock := New()
	lock.Artifacts["id-vpc"] = Artifact{Name: "vpc"}
	lock.Artifacts["id-eks"] = Artifact{Name: "eks"}

	tests := []struct {
		name       string
		lock       *LockFile
		components []string
		wantErr    bool
	}{
		{name: "empty selection selects everything", lock: lock, components: nil},
		{name: "single match", lock: lock, components: []string{"vpc"}},
		{name: "partial match is enough", lock: lock, components: []string{"missing", "eks"}},
		{name: "no match", lock: lock, components: []string{"missing"}, wantErr: true},
		{name: "empty lock", lock: New(), components: []string{"vpc"}, wantErr: true},
		{name: "nil lock", lock: nil, components: []string{"vpc"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RequireSelectedArtifacts(tt.lock, tt.components)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, errUtils.ErrVendorSelectorNoLockMatch)
			for _, component := range tt.components {
				assert.Contains(t, err.Error(), component)
			}
		})
	}
}
