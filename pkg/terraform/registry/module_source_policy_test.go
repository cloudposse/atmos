package registry

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/http/proxy"
)

// getStatus issues a GET and returns the response status code, draining the body.
func getStatus(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// sourceURL builds a _source URL for an arbitrary path segment on srv.
func sourceURL(srv *proxy.Server, segment string) string {
	return srv.BaseURL() + "modules/" + moduleSourceSegment + "/" + segment + sourceExt
}

func TestModuleMirror_SourceServedOnlyWhenIssuedByThisRun(t *testing.T) {
	const gitGet = "git::https://github.com/org/mod.git?ref=v1.0.0"
	resolver := &fakeResolver{files: map[string]string{"main.tf": "# root\n"}}
	srv := startModuleProxy(t, downloadUpstream(t, gitGet, nil), resolver)
	other := NewModuleMirror(&fakeResolver{})

	t.Run("unsigned source is rejected", func(t *testing.T) {
		assert.Equal(t, http.StatusForbidden, getStatus(t, sourceURL(srv, encodeModuleSource(gitGet))))
	})

	t.Run("forged signature is rejected", func(t *testing.T) {
		forged := encodeModuleSource(gitGet) + sourceSigSeparator + base64.RawURLEncoding.EncodeToString(make([]byte, sourceKeyLen))
		assert.Equal(t, http.StatusForbidden, getStatus(t, sourceURL(srv, forged)))
	})

	t.Run("source signed by another run is rejected", func(t *testing.T) {
		assert.Equal(t, http.StatusForbidden, getStatus(t, sourceURL(srv, other.sourceSegment(gitGet))))
	})

	t.Run("signature for a different source is rejected", func(t *testing.T) {
		issued := mustGetXTerraformGet(t, srv.BaseURL()+"modules/registry.terraform.io/org/mod/aws/1.0.0/download")
		seg := strings.TrimSuffix(strings.TrimPrefix(issued, srv.BaseURL()+"modules/"+moduleSourceSegment+"/"), sourceExt)
		_, sig, ok := strings.Cut(seg, sourceSigSeparator)
		require.True(t, ok)
		swapped := encodeModuleSource("git::https://github.com/org/other.git?ref=v1") + sourceSigSeparator + sig
		assert.Equal(t, http.StatusForbidden, getStatus(t, sourceURL(srv, swapped)))
	})

	assert.Zero(t, resolver.callCount(), "rejected sources must never be fetched")

	t.Run("source issued by the download resolution is served", func(t *testing.T) {
		issued := mustGetXTerraformGet(t, srv.BaseURL()+"modules/registry.terraform.io/org/mod/aws/1.0.0/download")
		files := fetchTar(t, issued)
		assert.Equal(t, "# root\n", files["main.tf"])
		assert.Equal(t, []string{gitGet}, resolver.sources)
	})
}

func TestModuleMirror_SourceCacheSharedAcrossRuns(t *testing.T) {
	const gitGet = "git::https://github.com/org/mod.git?ref=v2.0.0"
	root := t.TempDir()
	upstream := downloadUpstream(t, gitGet, nil)

	start := func(resolver SourceResolver) *proxy.Server {
		srv := proxy.NewServer(proxy.Options{
			Mirrors: []proxy.Mirror{NewModuleMirror(resolver)},
			Store:   proxy.NewFileStore(root),
			Client:  &moduleHostRewriteClient{target: upstream.URL},
		})
		_, err := srv.Start(t.Context())
		require.NoError(t, err)
		t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
		return srv
	}
	download := "modules/registry.terraform.io/org/mod/aws/2.0.0/download"

	first := &fakeResolver{files: map[string]string{"main.tf": "# v2\n"}}
	run1 := start(first)
	url1 := mustGetXTerraformGet(t, run1.BaseURL()+download)
	assert.Equal(t, "# v2\n", fetchTar(t, url1)["main.tf"])
	require.Equal(t, 1, first.callCount())

	// A later run has a new signing key, and so issues a different URL, but the
	// cached tarball is keyed by the source alone and is served without a fetch.
	second := &fakeResolver{}
	run2 := start(second)
	url2 := mustGetXTerraformGet(t, run2.BaseURL()+download)
	assert.NotEqual(t, url1, url2)
	assert.Equal(t, "# v2\n", fetchTar(t, url2)["main.tf"])
	assert.Zero(t, second.callCount(), "a warm cache must be served without fetching the source again")
}

func TestModuleMirror_LocalSourcesNotRewritten(t *testing.T) {
	for _, source := range []string{"file:///etc", "/etc", "./local-module", "git::file:///tmp/repo"} {
		t.Run(source, func(t *testing.T) {
			srv := startModuleProxy(t, downloadUpstream(t, source, nil), &fakeResolver{})
			got := mustGetXTerraformGet(t, srv.BaseURL()+"modules/registry.terraform.io/org/mod/aws/1.0.0/download")
			assert.Equal(t, source, got, "a source the cache does not fetch is passed to Terraform unchanged")
		})
	}
}

func TestModuleMirror_SignedLocalSourceRejected(t *testing.T) {
	resolver := &fakeResolver{}
	m := NewModuleMirror(resolver)
	for _, source := range []string{"file:///etc", "/etc/hosts", "./local", "git::file:///tmp/repo", "hg::file:///tmp/repo"} {
		t.Run(source, func(t *testing.T) {
			_, err := m.routeSource(m.sourceSegment(source))
			require.ErrorIs(t, err, errUtils.ErrRegistryCacheRequestRejected)
			require.ErrorIs(t, err, errUtils.ErrModuleSourceNotSupported)
		})
	}
	assert.Zero(t, resolver.callCount())
}

func TestModuleSourceAllowed(t *testing.T) {
	tests := []struct {
		source string
		want   bool
	}{
		{"https://archives.example.com/mod-1.0.0.tar.gz", true},
		{"git::https://github.com/org/repo.git?ref=v1", true},
		{"git::ssh://git@github.com/org/repo.git?ref=v1", true},
		{"git@github.com:org/repo.git?ref=v1", true},
		{"git::git@github.com:org/repo.git?ref=v1", true},
		{"github.com/org/repo?ref=v1", true},
		{"s3::https://s3.amazonaws.com/bucket/mod.zip", true},
		{"s3://bucket/mod.zip", true},
		{"oci://ghcr.io/org/mod:v1", true},
		{"hg::https://hg.example.com/repo", true},
		{"http://archives.example.com/mod.tar.gz", false},
		{"file:///etc", false},
		{"/etc/hosts", false},
		{"./local", false},
		{"../up", false},
		{"git::file:///tmp/repo", false},
		{"git::/tmp/repo", false},
		{"hg::file:///tmp/repo", false},
		{"hg::http://hg.example.com/repo", false},
		{"gcs::https://www.googleapis.com/storage/v1/bucket/mod.zip", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			assert.Equal(t, tt.want, moduleSourceAllowed(tt.source))
		})
	}
}
