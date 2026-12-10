package output

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func testSet() Set {
	return Set{
		Component: "app-image",
		Stack:     "prod",
		Type:      "container",
		Values: map[string]Value{
			"image":    {Value: "registry/app:1.2", Kind: KeyIdentifying},
			"digest":   {Value: "sha256:abc", Kind: KeyIdentifying},
			"commit":   {Value: "", Kind: KeyMetadata, Empty: true},
			"built_at": {Value: "2026-12-09T00:00:00Z", Kind: KeyMetadata},
		},
	}
}

func TestSet_Get(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		want    any
		wantErr error
		inMsg   []string
	}{
		{name: "identifying key", key: "image", want: "registry/app:1.2"},
		{name: "metadata key present", key: "built_at", want: "2026-12-09T00:00:00Z"},
		{
			name: "unknown key names the key, the component and the published keys", key: "nope",
			wantErr: errUtils.ErrOutputKeyNotFound,
			inMsg:   []string{`"nope"`, "app-image", "prod", "built_at, commit, digest, image"},
		},
		{
			name: "empty metadata key fails with a hint", key: "commit",
			wantErr: errUtils.ErrOutputMetadataEmpty,
			inMsg:   []string{"commit", "label"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := testSet().Get(tt.key)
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

func TestSet_Keys_Sorted(t *testing.T) {
	assert.Equal(t, []string{"built_at", "commit", "digest", "image"}, testSet().Keys())
}

func TestComponentRef_String(t *testing.T) {
	assert.Equal(t, "app-image/prod", ComponentRef{Component: "app-image", Stack: "prod"}.String())
}
