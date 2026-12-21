package github

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTagEndpointScopes(t *testing.T) {
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"name":"project"}]`)
	}))
	t.Cleanup(repo.Close)
	chain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/org/tool/tags" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", `<http://`+r.Host+`/api/v3/repos/org/tool/tags?page=2>; rel="next"`)
			_, _ = io.WriteString(w, `[{"name":"new"}]`)
			return
		}
		_, _ = io.WriteString(w, `[{"name":"old"}]`)
	}))
	t.Cleanup(chain.Close)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", chain.URL+"/api/v3")
	t.Setenv("GITHUB_API_URL", repo.URL+"/api/v3")
	tags, err := ListTags(t.Context(), "org", "tool")
	require.NoError(t, err)
	require.Len(t, tags, 1)
	require.Equal(t, "project", tags[0].GetName())
	tags, err = ListToolchainTags(t.Context(), "org", "tool")
	require.NoError(t, err)
	require.Len(t, tags, 2)
	require.Equal(t, "new", tags[0].GetName())
	require.Equal(t, "old", tags[1].GetName())
	_, err = ListToolchainTags(t.Context(), "org", "missing")
	require.Error(t, err)
}
