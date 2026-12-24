package s3read

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequireExplicitCredentials(t *testing.T) {
	t.Parallel()
	require.Nil(t, New("", "example", "synthetic", ""))
	require.Nil(t, New("us-east-1", "", "synthetic", ""))
	require.Nil(t, New("us-east-1", "example", "", ""))
}

func TestSignRead(t *testing.T) {
	t.Parallel()
	signer := New("us-east-1", "example", "synthetic", "temporary")
	require.NotNil(t, signer)
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequestWithContext(t.Context(), method, "http://127.0.0.1/bucket/key", nil)
		require.NoError(t, err)
		require.NoError(t, signer.Sign(t.Context(), req))
		require.True(t, req.Header.Get("X-Amz-Security-Token") == "temporary")
		require.True(t, req.Header.Get("Authorization") != "")
	}
}
