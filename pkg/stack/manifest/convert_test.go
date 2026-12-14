package manifest

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestConvertInvalidYAML(t *testing.T) {
	for _, tc := range []struct{ name, source, diagnostic string }{
		{"syntax", "vars: [", "yaml:"},
		{"scalar", "vars: {replicas: !!int invalid}", "cannot decode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Convert("broken.yaml", []byte(tc.source), "hcl")
			require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
			require.ErrorContains(t, err, "broken.yaml")
			require.ErrorContains(t, err, tc.diagnostic)
		})
	}

	_, err := Convert("empty.yaml", nil, "hcl")
	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	require.ErrorIs(t, err, io.EOF)
}
