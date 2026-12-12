package base

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestNewProviderHTTPClient_RejectsCleartextRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://gateway.example.invalid/redirected", http.StatusFound)
	}))
	t.Cleanup(server.Close)

	client := NewProviderHTTPClient(0)
	client.Transport = server.Client().Transport

	resp, err := client.Get(server.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureRedirect)
}

func TestNewProviderHTTPClient_AllowsSecureAndLoopbackRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/https" {
			http.Redirect(w, r, "/done", http.StatusFound)
			return
		}
		if r.URL.Path == "/done" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Loopback http (e.g. a local gateway) stays allowed.
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	t.Cleanup(source.Close)

	client := NewProviderHTTPClient(0)
	client.Transport = source.Client().Transport

	for _, path := range []string{"/https", "/loopback"} {
		resp, err := client.Get(source.URL + path)
		require.NoError(t, err, path)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNoContent, resp.StatusCode, path)
	}
}
