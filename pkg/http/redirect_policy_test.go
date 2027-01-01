package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// headerSink records the credential headers of the request it receives.
type headerSink struct {
	got chan http.Header
}

func newHeaderSink(t *testing.T, tls bool) (*httptest.Server, *headerSink) {
	t.Helper()
	sink := &headerSink{got: make(chan http.Header, 1)}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sink.got <- r.Header.Clone()
		_, _ = w.Write([]byte("ok"))
	})
	var srv *httptest.Server
	if tls {
		srv = httptest.NewTLSServer(handler)
	} else {
		srv = httptest.NewServer(handler)
	}
	t.Cleanup(srv.Close)
	return srv, sink
}

func redirectTo(t *testing.T, tls bool, target string) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.Path, http.StatusFound)
	})
	var srv *httptest.Server
	if tls {
		srv = httptest.NewTLSServer(handler)
	} else {
		srv = httptest.NewServer(handler)
	}
	t.Cleanup(srv.Close)
	return srv
}

func doWithCredentials(t *testing.T, client *DefaultClient, target string) error {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target+"/file", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("Proxy-Authorization", "Basic proxy")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

func TestWithStrictRedirects_DropsCredentialsOnOriginChange(t *testing.T) {
	// Same host (127.0.0.1), different port: Go's default policy keeps the headers.
	sinkSrv, sink := newHeaderSink(t, false)
	start := redirectTo(t, false, sinkSrv.URL)

	client := NewDefaultClient(WithStrictRedirects())
	require.NoError(t, doWithCredentials(t, client, start.URL))

	got := <-sink.got
	assert.Empty(t, got.Get("Authorization"))
	assert.Empty(t, got.Get("Cookie"))
	assert.Empty(t, got.Get("Proxy-Authorization"))
}

func TestWithStrictRedirects_KeepsCredentialsOnSameOrigin(t *testing.T) {
	sink := make(chan http.Header, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/moved", http.StatusFound)
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		sink <- r.Header.Clone()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewDefaultClient(WithStrictRedirects())
	require.NoError(t, doWithCredentials(t, client, srv.URL))
	assert.Equal(t, "Bearer secret-token", (<-sink).Get("Authorization"))
}

func TestWithStrictRedirects_RefusesHTTPSToHTTP(t *testing.T) {
	sinkSrv, sink := newHeaderSink(t, false)
	start := redirectTo(t, true, sinkSrv.URL)

	client := NewDefaultClient(WithTransport(start.Client().Transport), WithStrictRedirects())
	err := doWithCredentials(t, client, start.URL)
	require.ErrorIs(t, err, errUtils.ErrRedirectDowngrade)
	assert.Empty(t, sink.got, "the http target must not be contacted")
}

func TestWithStrictRedirects_OverridesGitHubTokenPolicy(t *testing.T) {
	client := NewDefaultClient(WithStrictRedirects(), WithGitHubToken("token"))
	via := []*http.Request{{URL: &url.URL{Scheme: "https", Host: "example.com"}}}
	req := &http.Request{URL: &url.URL{Scheme: "http", Host: "example.com"}, Header: http.Header{}}
	require.ErrorIs(t, client.HTTPClient().CheckRedirect(req, via), errUtils.ErrRedirectDowngrade)
}

func TestStrictRedirectPolicy_HopLimit(t *testing.T) {
	via := make([]*http.Request, maxRedirectHops)
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}, Header: http.Header{}}
	require.ErrorIs(t, strictRedirectPolicy(req, via), errUtils.ErrRedirectLimitExceeded)
	require.NoError(t, strictRedirectPolicy(req, nil))
}

func TestRedirectOrigin(t *testing.T) {
	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		require.NoError(t, err)
		return u
	}
	assert.Equal(t, redirectOrigin(parse("https://Example.com./a")), redirectOrigin(parse("https://example.com:443/b")))
	assert.Equal(t, redirectOrigin(parse("http://example.com/a")), redirectOrigin(parse("http://example.com:80/b")))
	assert.NotEqual(t, redirectOrigin(parse("https://example.com/a")), redirectOrigin(parse("http://example.com/a")))
	assert.NotEqual(t, redirectOrigin(parse("https://example.com/a")), redirectOrigin(parse("https://example.com:8443/a")))
}
