package registry

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestMiseCatalog(t *testing.T) {
	ctx := t.Context()
	c, err := readMiseSnapshot()
	require.NoError(t, err)
	require.Greater(t, len(c.entries), 1000)
	r := newMiseRegistry(&schema.ToolchainRegistry{Name: "public"})
	id, err := r.resolve("jq", "1.7")
	require.NoError(t, err)
	require.Equal(t, "jqlang/jq", id)
	_, err = r.resolve("never-existed", "")
	require.ErrorIs(t, err, ErrToolNotFound)
	_, err = r.resolve("bundler", "")
	require.ErrorContains(t, err, "gem:bundler")
	reg, err := LoadNamedFromConfig(nil, "mise")
	require.NoError(t, err)
	meta, err := reg.GetMetadata(ctx)
	require.NoError(t, err)
	require.Equal(t, len(c.entries), meta.ToolCount)
	rows, err := r.Search(ctx, "JSON processor", WithOffset(0), WithLimit(2))
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	rows, err = r.ListAll(ctx, WithListOffset(2), WithListLimit(7))
	require.NoError(t, err)
	require.Len(t, rows, 7)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = r.ListAll(cancelled)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, r.LoadLocalConfig(""))
	r.aqua = func() ToolRegistry { return nil }
	_, err = r.GetTool("jqlang", "jq")
	require.ErrorIs(t, err, ErrRegistryNotRegistered)
	_, err = r.GetLatestVersion("jqlang", "jq")
	require.ErrorIs(t, err, ErrRegistryNotRegistered)
	mock := &mockRegistry{tools: map[string]*Tool{"jqlang/jq": {Name: "jq"}}}
	r.aqua = func() ToolRegistry { return mock }
	tool, err := r.GetToolWithVersion("jqlang", "jq", "1.7")
	require.NoError(t, err)
	require.Equal(t, "aqua:jqlang/jq", tool.Backend)
	require.Equal(t, "public", tool.Registry)
	_, err = r.GetLatestVersion("jqlang", "jq")
	require.NoError(t, err)
	mock.err = errors.New("upstream unavailable")
	_, err = r.GetTool("jqlang", "jq")
	require.ErrorIs(t, err, mock.err)
	_, err = r.GetTool("bad", "unknown")
	require.ErrorIs(t, err, ErrToolNotFound)
}

func TestMiseSourcesAndPriority(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "registry")
	require.NoError(t, os.Mkdir(p, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(p, "tool.toml"), []byte(`aliases=["other"]
backends=[{full="aqua:first/tool",max_version="2.0",min_version="1.0"}, {full="aqua:no/tool",platforms=["imaginary"]}, {full="aqua:alternate/tool",options={rename_exe="x"}}, "aqua:second/tool"]
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(p, "README"), nil, 0o600))
	m := schema.ToolchainRegistry{Name: "local", Type: "mise", Source: "file://" + d, Priority: 50}
	a := schema.ToolchainRegistry{Name: "project", Type: "atmos", Priority: 150, Tools: map[string]any{"project/tool": map[string]any{}}}
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{m, a}}}
	for _, tc := range []struct{ name, v, id string }{{"tool", "1.2", "project/tool"}, {"other", "1.2", "first/tool"}, {"mise:tool", "2.0", "second/tool"}, {"mise:tool", "0.5", "second/tool"}, {"mise:tool", "latest", "second/tool"}} {
		id, err := ResolveCatalogName(cfg, tc.name, tc.v)
		require.NoError(t, err)
		require.Equal(t, tc.id, id)
	}
	id, err := ResolveCatalogName(nil, "mise:jq", "")
	require.NoError(t, err)
	require.Equal(t, "jqlang/jq", id)
	_, err = ResolveCatalogName(cfg, "mise:nothing", "")
	require.ErrorIs(t, err, ErrToolNotFound)
	_, err = ResolveCatalogName(cfg, "nothing", "")
	require.ErrorIs(t, err, ErrToolNotFound)
	_, err = backendTarget(&miseEntry{OS: []string{"unknown"}}, "")
	require.ErrorContains(t, err, "platform")
	require.False(t, miseBackendEligible(map[string]any{"max_version": "bad"}, "1"))
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: d, Ref: "tag"})
	require.ErrorContains(t, err, "local")
	r := newMiseRegistry(&m)
	_, err = r.GetToolWithVersion("first", "tool", "3.0")
	require.ErrorIs(t, err, ErrToolNotFound)
	require.NoError(t, os.WriteFile(filepath.Join(p, "broken.toml"), []byte("a = [!"), 0o600))
	r = newMiseRegistry(&m)
	_, err = r.GetTool("first", "tool")
	require.ErrorContains(t, err, "broken")
	_, err = r.resolve("tool", "")
	require.Error(t, err)
	_, err = r.Search(t.Context(), "")
	require.Error(t, err)
	_, err = r.GetMetadata(t.Context())
	require.Error(t, err)
	require.Error(t, newMiseCatalog().add("bad", []byte("a = 1")))
}

func TestMiseRemoteCache(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write(miseSnapshot)
		case "/bad":
			_, _ = w.Write([]byte("not an archive"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	source := schema.ToolchainRegistry{Source: server.URL + "/ok"}
	for range 2 {
		_, err := loadMiseSource(&source)
		require.NoError(t, err)
	}
	c, err := readMiseSource(&source, true)
	require.NoError(t, err)
	require.NotEmpty(t, c.entries)
	_, err = readMiseSource(&schema.ToolchainRegistry{Source: server.URL + "/offline"}, true)
	require.ErrorIs(t, err, ErrCatalogUnavailableOffline)
	require.EqualValues(t, 1, calls.Load())
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: server.URL + "/absent"})
	require.ErrorContains(t, err, "404")
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: server.URL + "/bad"})
	require.Error(t, err)
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: server.URL, Ref: "tag"})
	require.ErrorContains(t, err, "ref")
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: "http://%zz"})
	require.Error(t, err)
	server.Close()
	require.NoError(t, filepath.Walk(cache, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if filepath.Ext(p) == ".gz" {
			return os.Chtimes(p, time.Time{}, time.Unix(100, 0))
		}
		return nil
	}))
	_, err = loadMiseSource(&source)
	require.NoError(t, err)
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: server.URL + "/missing-cache"})
	require.Error(t, err)
	for _, tc := range []struct{ name, data string }{{"README", "ignore"}, {"registry/test.toml", "nothing=1"}} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tr := tar.NewWriter(gz)
		require.NoError(t, tr.WriteHeader(&tar.Header{Name: tc.name, Size: int64(len(tc.data)), Mode: 0o600}))
		_, err := tr.Write([]byte(tc.data))
		require.NoError(t, err)
		require.NoError(t, tr.Close())
		require.NoError(t, gz.Close())
		_, err = readMiseArchive(&buf)
		require.Error(t, err)
	}
}

type miseTestTransport func(*http.Request) (*http.Response, error)

func (fn miseTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestMisePinnedRevisionOffline(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	var paths []string
	http.DefaultTransport = miseTestTransport(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(miseSnapshot)), Header: make(http.Header)}, nil
	})
	const pin = "9c5c584c910b698f3f1607dafb55c0e990ceb4eb"
	for _, ref := range []string{pin, pin, ""} {
		source := schema.ToolchainRegistry{Ref: ref}
		if ref == "" {
			source.Source = "https://github.com/jdx/mise"
		}
		c, err := loadMiseSource(&source)
		require.NoError(t, err)
		require.NotEmpty(t, c.entries["jq"].Backends)
	}
	require.Equal(t, []string{"https://codeload.github.com/jdx/mise/tar.gz/" + pin, "https://codeload.github.com/jdx/mise/tar.gz/main"}, paths)
}

type miseAquaFinder struct {
	mockRegistry
	err error
}

func (f *miseAquaFinder) ResolveShortName(string) (string, string, error) {
	return "canonical", "tool", f.err
}

func TestMiseConfiguredBackend(t *testing.T) {
	old := defaultRegistryFactory
	t.Cleanup(func() { defaultRegistryFactory = old })
	finder := &miseAquaFinder{}
	defaultRegistryFactory = func() ToolRegistry { return finder }
	aqua := schema.ToolchainRegistry{Name: "mirror", Type: "aqua", Priority: 90}
	mise := schema.ToolchainRegistry{Name: "catalog", Type: "mise"}
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{mise, aqua}}}
	id, err := ResolveCatalogName(cfg, "tool", "1")
	require.NoError(t, err)
	require.Equal(t, "canonical/tool", id)
	finder.err = errors.New("fetch failed")
	_, err = ResolveCatalogName(cfg, "tool", "1")
	require.ErrorIs(t, err, finder.err)
	finder.err = ErrToolNotFound
	_, err = ResolveCatalogName(cfg, "missing", "1")
	require.ErrorIs(t, err, ErrToolNotFound)
	reg, err := LoadNamedFromConfig(cfg, "catalog")
	require.NoError(t, err)
	_, err = reg.GetTool("jqlang", "jq")
	require.ErrorIs(t, err, ErrToolNotFound)
	_, err = LoadFromConfig(nil)
	require.NoError(t, err)
	_, err = AquaBackend(nil)
	require.NoError(t, err)
	cfg.Toolchain.Registries[1].Ref = "bad"
	_, err = LoadNamedFromConfig(cfg, "catalog")
	require.Error(t, err)
	_, err = ResolveCatalogName(cfg, "x", "")
	require.Error(t, err)
	defaultRegistryFactory = nil
	_, err = AquaBackend(nil)
	require.ErrorIs(t, err, ErrRegistryNotRegistered)
}

func TestMiseBackendEligibility(t *testing.T) {
	for _, raw := range []map[string]any{
		{"full": "aqua:a/b", "unknown": true}, {"full": "aqua:a/b", "options": true}, {"full": "aqua:a/b", "platforms": "linux"}, {"full": "aqua:a/b", "min_version": 3},
	} {
		_, err := backendTarget(&miseEntry{Backends: []any{raw}}, "1.0")
		require.Error(t, err)
	}
	_, err := backendTarget(&miseEntry{OS: []string{"absent"}, Backends: []any{"aqua:a/b"}}, "1")
	require.ErrorContains(t, err, "aqua:a/b")
	_, err = loadMiseSource(&schema.ToolchainRegistry{Source: filepath.Join(t.TempDir(), "absent")})
	require.Error(t, err)
}

func TestMisePlatformSelectors(t *testing.T) {
	for _, tc := range []struct {
		platform, arch, selector string
		want                     bool
	}{
		{"windows", "arm64", "windows-x64", true}, {"windows", "arm64", "x64", true}, {"linux", "386", "x86", true}, {"linux", "loong64", "loongarch64", true}, {"macos", "amd64", "macos-x64", true}, {"linux", "arm64", "x64", false},
	} {
		require.Equal(t, tc.want, misePlatformMatches([]any{tc.selector}, tc.platform, tc.arch))
	}
	require.True(t, misePlatformMatches(nil, "linux", "amd64"))
}

func TestMiseMirrorPriority(t *testing.T) {
	r := &URLRegistry{indexCache: map[string]*Tool{"o/r": {Name: "binary", RepoName: "r", RepoOwner: "o"}}}
	o, n, err := r.ResolveShortName("binary")
	require.NoError(t, err)
	require.Equal(t, "o/r", o+"/"+n)
	_, _, err = r.ResolveShortName("absent")
	require.ErrorIs(t, err, ErrToolNotFound)
	r.indexCache["other/r"] = &Tool{RepoName: "r", RepoOwner: "other"}
	_, _, err = r.ResolveShortName("r")
	require.ErrorContains(t, err, "ambiguous")
	r.indexErr = errors.New("offline")
	_, _, err = r.ResolveShortName("r")
	require.ErrorIs(t, err, r.indexErr)
}

func TestMiseCompositeLatestSources(t *testing.T) {
	metadata := PrioritizedRegistry{Name: "inline", Priority: 100, Registry: &mockRegistry{err: ErrVersionQueryUnsupported}}
	missing := PrioritizedRegistry{Name: "private", Priority: 90, Registry: &mockRegistry{err: ErrToolNotFound}}
	releases := PrioritizedRegistry{Name: "releases", Registry: &mockRegistry{}}
	for _, test := range []struct {
		name    string
		sources []PrioritizedRegistry
		wantErr error
	}{
		{"metadata only", []PrioritizedRegistry{metadata, missing}, ErrVersionQueryUnsupported},
		{"all absent", []PrioritizedRegistry{missing}, ErrToolNotFound},
		{"configured releases", []PrioritizedRegistry{metadata, missing, releases}, nil},
		{"outage", []PrioritizedRegistry{metadata, {Name: "offline", Priority: 90, Registry: &mockRegistry{err: ErrHTTPRequest}}, releases}, ErrHTTPRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			v, err := NewCompositeRegistry(test.sources).GetLatestVersion("hashicorp", "terraform")
			if test.wantErr == nil {
				require.NoError(t, err)
				require.Equal(t, "v1.0.0", v)
			} else {
				require.ErrorIs(t, err, test.wantErr)
			}
		})
	}
}
