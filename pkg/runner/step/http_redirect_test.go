package step

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/api"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestHTTPRedirectPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config string
		wantHits     int32
		wantError    bool
	}{
		{"default", "", 1, false},
		{"explicit_true", "follow_redirects: true", 1, false},
		{"wrong_page", "follow_redirects: false", 0, true},
		{"direct_status", "follow_redirects: false\nexpect:\n  status: [302]", 0, false},
		{"authenticated_post", "follow_redirects: false\nmethod: POST\nheaders:\n  Authorization: Bearer synthetic", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hits, authenticated atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/target" {
					hits.Add(1)
					_, _ = io.WriteString(w, "unrelated page")
					return
				}
				if r.Method == http.MethodPost && r.Header.Get("Authorization") == "Bearer synthetic" {
					authenticated.Add(1)
				}
				http.Redirect(w, r, "/target", http.StatusFound)
			}))
			defer server.Close()
			handler := mustGetHTTPHandler(t)
			var s schema.WorkflowStep
			require.NoError(t, yaml.Unmarshal([]byte("name: direct\ntype: http\nurl: "+server.URL+"\n"+tc.config), &s))
			require.NoError(t, handler.Validate(&s))
			result, err := handler.Execute(t.Context(), &s, NewVariables())
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				if tc.wantHits == 0 {
					require.Equal(t, http.StatusFound, result.Metadata[metaStatusCode])
				} else {
					require.Equal(t, "unrelated page", result.Value)
				}
			}
			require.Equal(t, tc.wantHits, hits.Load())
			if s.Method == http.MethodPost {
				require.EqualValues(t, 1, authenticated.Load())
			}
		})
	}
}

func TestHTTPAutomationRedirectOption(t *testing.T) {
	t.Parallel()
	s, err := decodeAutomationStep(&api.StepCall{Type: "http", Configuration: map[string]any{"url": "http://127.0.0.1/", "follow_redirects": false}})
	require.NoError(t, err)
	require.NotNil(t, s.FollowRedirects)
	require.False(t, *s.FollowRedirects)
}

func TestHTTPQuietSuccess(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ready")
	}))
	defer server.Close()
	handler := mustGetHTTPHandler(t)
	var status strings.Builder
	vars := NewVariables()
	vars.OutputWriters.Stderr = &status
	step := schema.WorkflowStep{Type: "http", URL: server.URL, Output: "none"}
	result, err := handler.Execute(t.Context(), &step, vars)
	require.NoError(t, err)
	require.Empty(t, status.String())
	require.Equal(t, "ready", result.Value)
	require.Equal(t, http.StatusOK, result.Metadata[metaStatusCode])

	step.Output = ""
	_, err = handler.Execute(t.Context(), &step, vars)
	require.NoError(t, err)
	require.Contains(t, status.String(), "received HTTP 200")
}
