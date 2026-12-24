package registry

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/http/proxy"
)

// errResolver always fails, to exercise produceSource's resolve-error path.
type errResolver struct{}

func (errResolver) Resolve(context.Context, string, string) error {
	return errors.New("resolve boom")
}

// errReader fails on the first Read, to exercise extractModuleSource's read-error path.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }

func TestModuleMirror_Route(t *testing.T) {
	m := NewModuleMirror(&fakeResolver{})

	t.Run("passthrough for unrecognized endpoint", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/modules/registry.terraform.io/ns/name/aws/extra/endpoint", nil)
		route, err := m.Route(r)
		require.NoError(t, err)
		assert.Equal(t, proxy.KindPassthrough, route.Kind)
		assert.Equal(t, "https://registry.terraform.io/v1/modules/ns/name/aws/extra/endpoint", route.Upstream.URL)
	})

	t.Run("invalid path with too few segments", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/modules/too/short", nil)
		_, err := m.Route(r)
		require.ErrorIs(t, err, ErrInvalidModulePath)
	})

	t.Run("source sub-route with undecodable encoding", func(t *testing.T) {
		// "@@@" is URL-legal but not valid base64url and carries no signature.
		_, err := m.routeSource("@@@")
		require.ErrorIs(t, err, errUtils.ErrRegistryCacheRequestRejected)
	})
}

func TestExtractModuleSource(t *testing.T) {
	t.Run("X-Terraform-Get header form", func(t *testing.T) {
		resp := &http.Response{
			Header: http.Header{xTerraformGetHeader: {"git::https://example.com/repo.git?ref=v1"}},
			Body:   io.NopCloser(strings.NewReader("body ignored")),
		}
		src, viaHeader, err := extractModuleSource(resp)
		require.NoError(t, err)
		assert.True(t, viaHeader)
		assert.Equal(t, "git::https://example.com/repo.git?ref=v1", src)
	})

	t.Run("JSON location body form", func(t *testing.T) {
		resp := &http.Response{
			Header: http.Header{},
			Body:   io.NopCloser(strings.NewReader(`{"location":"https://archives.example.com/m.tar.gz"}`)),
		}
		src, viaHeader, err := extractModuleSource(resp)
		require.NoError(t, err)
		assert.False(t, viaHeader)
		assert.Equal(t, "https://archives.example.com/m.tar.gz", src)
	})

	t.Run("neither header nor location is an error", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}
		_, _, err := extractModuleSource(resp)
		require.ErrorIs(t, err, ErrInvalidModulePath)
	})

	t.Run("body read failure", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(errReader{})}
		_, _, err := extractModuleSource(resp)
		require.Error(t, err)
	})
}

func TestServeDownloadResolution_DecodeError(t *testing.T) {
	rec := httptest.NewRecorder()
	err := NewModuleMirror(&fakeResolver{}).serveDownloadResolution(rec, strings.NewReader("not json"), "https://proxy.local/")
	require.Error(t, err)
}

func TestProduceSource_ResolveError(t *testing.T) {
	m := NewModuleMirror(errResolver{})
	_, _, err := m.produceSource(context.Background(), "git::https://example.com/repo.git")
	require.ErrorIs(t, err, ErrModuleSourceFetch)
}

func TestProduceSource_TarsAndCleansUp(t *testing.T) {
	resolver := &fakeResolver{files: map[string]string{
		"main.tf":             "# root\n",
		"modules/sub/main.tf": "# sub\n",
	}}
	m := NewModuleMirror(resolver)

	rc, contentType, err := m.produceSource(context.Background(), "git::https://example.com/repo.git?ref=v1")
	require.NoError(t, err)
	assert.Equal(t, contentTypeTarGz, contentType)

	files := readGzTar(t, rc) // exercises cleanupReadCloser.Read + tarGzDir + writeTarEntry.
	require.NoError(t, rc.Close())

	assert.Equal(t, "# root\n", files["main.tf"])
	assert.Equal(t, "# sub\n", files["modules/sub/main.tf"])
}

func TestTarGzDir_WalkError(t *testing.T) {
	// A non-existent root makes WalkDir return an error that tarGzDir surfaces.
	err := tarGzDir(filepath.Join(t.TempDir(), "does-not-exist"), io.Discard)
	require.Error(t, err)
}

func TestTarGzDir_PacksDirsFilesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nested", "a.txt"), []byte("alpha"), 0o644))

	wantSymlink := runtime.GOOS != "windows"
	if wantSymlink {
		if err := os.Symlink("nested/a.txt", filepath.Join(root, "link")); err != nil {
			wantSymlink = false // some CI filesystems disallow symlinks.
		}
	}

	var buf strings.Builder
	require.NoError(t, tarGzDir(root, &stringWriter{&buf}))

	names, contents := readGzTarRaw(t, strings.NewReader(buf.String()))
	assert.Contains(t, names, "nested/")
	assert.Contains(t, names, "nested/a.txt")
	assert.Equal(t, "alpha", contents["nested/a.txt"])
	if wantSymlink {
		assert.Contains(t, names, "link")
	}
}

func TestTarGzDir_SkipsSymlinksOutsideRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs extra privileges on Windows")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "module")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nested", "a.txt"), []byte("alpha"), 0o644))
	outside := filepath.Join(parent, "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("not part of the module"), 0o644))

	links := map[string]string{
		"in-tree":                      "nested/a.txt",
		filepath.Join("nested", "up"):  "../nested/a.txt",
		"absolute":                     outside,
		"escapes":                      "../outside.txt",
		filepath.Join("nested", "esc"): "../../outside.txt",
	}
	for name, target := range links {
		require.NoError(t, os.Symlink(target, filepath.Join(root, name)))
	}

	var buf strings.Builder
	require.NoError(t, tarGzDir(root, &stringWriter{&buf}))
	names, _ := readGzTarRaw(t, strings.NewReader(buf.String()))

	assert.Contains(t, names, "in-tree")
	assert.Contains(t, names, "nested/up")
	assert.Contains(t, names, "nested/a.txt")
	assert.NotContains(t, names, "absolute")
	assert.NotContains(t, names, "escapes")
	assert.NotContains(t, names, "nested/esc")
}

func TestSymlinkInTree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	tests := []struct {
		name string
		path string
		link string
		want bool
	}{
		{"sibling", filepath.Join(root, "l"), "a.txt", true},
		{"self dir", filepath.Join(root, "l"), ".", true},
		{"up and back in", filepath.Join(root, "d", "l"), filepath.Join("..", "a.txt"), true},
		{"parent of root", filepath.Join(root, "l"), "..", false},
		{"escape", filepath.Join(root, "d", "l"), filepath.Join("..", "..", "x"), false},
		{"absolute", filepath.Join(root, "l"), filepath.Join(root, "a.txt"), false},
		{"rooted", filepath.Join(root, "l"), "/a.txt", false},
		{"empty", filepath.Join(root, "l"), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, symlinkInTree(root, tt.path, tt.link))
		})
	}
}

// TestSymlinkInTree_FollowsSymlinksOnTheWay covers targets that pass through other
// symlinks: they are judged by where they resolve, not by their text alone.
func TestSymlinkInTree_FollowsSymlinksOnTheWay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs extra privileges on Windows")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "module")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested", "deep", "deeper"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("other"), 0o644))

	links := map[string]string{
		// alias -> . makes "alias/.." the parent of root.
		"alias":  ".",
		"escape": rawLinkPath("alias", "..", "outside.txt"),
		// up -> deep/deeper, so up/../../../a.txt is root/a.txt.
		filepath.Join("nested", "up"):    filepath.Join("deep", "deeper"),
		filepath.Join("nested", "valid"): rawLinkPath("up", "..", "..", "..", "a.txt"),
		// A loop is never in-tree.
		"loop-a": "loop-b",
		"loop-b": "loop-a",
	}
	for name, target := range links {
		require.NoError(t, os.Symlink(target, filepath.Join(root, name)))
	}

	tests := []struct {
		name string
		want bool
	}{
		{"alias", true},
		{"escape", false},
		{filepath.Join("nested", "up"), true},
		{filepath.Join("nested", "valid"), true},
		{"loop-a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(root, tt.name)
			assert.Equal(t, tt.want, symlinkInTree(root, path, links[tt.name]))
		})
	}
}

// rawLinkPath joins symlink target components with the OS separator without cleaning
// them, so ".." components stay in the link text (filepath.Join would remove them).
func rawLinkPath(parts ...string) string {
	return strings.Join(parts, string(filepath.Separator))
}

// stringWriter adapts a strings.Builder to io.Writer for tarGzDir.
type stringWriter struct{ b *strings.Builder }

func (w *stringWriter) Write(p []byte) (int, error) { return w.b.Write(p) }

// readGzTar reads a gzip-tar stream's regular files into a path->content map.
func readGzTar(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	_, contents := readGzTarRaw(t, r)
	return contents
}

// readGzTarRaw returns all entry names plus the regular-file contents of a gzip-tar.
func readGzTarRaw(t *testing.T, r io.Reader) (names []string, contents map[string]string) {
	t.Helper()
	gz, err := gzip.NewReader(r)
	require.NoError(t, err)
	defer gz.Close()

	contents = map[string]string{}
	tr := tar.NewReader(gz)
	for {
		hdr, rerr := tr.Next()
		if errors.Is(rerr, io.EOF) {
			break
		}
		require.NoError(t, rerr)
		names = append(names, hdr.Name)
		if hdr.Typeflag == tar.TypeReg {
			b, rerr := io.ReadAll(tr)
			require.NoError(t, rerr)
			contents[hdr.Name] = string(b)
		}
	}
	return names, contents
}

func TestSymlinkInTree_BackslashIsAFileNameOnPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`on Windows a leading "\" makes the target rooted`)
	}
	root := t.TempDir()
	// The backslash is part of each file name, not a path separator, so the files are written by name
	// inside root.
	dir, err := os.OpenRoot(root)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dir.Close() })
	require.NoError(t, dir.WriteFile(`\config.txt`, []byte("cfg"), 0o644))
	require.NoError(t, dir.WriteFile(`a\b.txt`, []byte("ab"), 0o644))
	require.NoError(t, os.Symlink(`\config.txt`, filepath.Join(root, "cfg")))
	require.NoError(t, os.Symlink(`a\b.txt`, filepath.Join(root, "ab")))

	assert.True(t, symlinkInTree(root, filepath.Join(root, "cfg"), `\config.txt`), `"\config.txt" is a file in the module on POSIX`)
	assert.True(t, symlinkInTree(root, filepath.Join(root, "ab"), `a\b.txt`))
}

func TestIsRootedLink(t *testing.T) {
	assert.True(t, isRootedLink(""))
	assert.True(t, isRootedLink("/etc/passwd"))
	assert.False(t, isRootedLink("a/b"))
	assert.False(t, isRootedLink("../a"))
	if runtime.GOOS == "windows" {
		assert.True(t, isRootedLink(`\config.txt`))
		assert.True(t, isRootedLink(`C:x`))
		assert.True(t, isRootedLink(`C:\x`))
	} else {
		assert.False(t, isRootedLink(`\config.txt`))
	}
}

func TestSplitLinkPath(t *testing.T) {
	assert.Equal(t, []string{"a", "..", "b"}, splitLinkPath("a/./../b/"))
	if runtime.GOOS == "windows" {
		assert.Equal(t, []string{"a", "b"}, splitLinkPath(`a\b`))
	} else {
		assert.Equal(t, []string{`a\b`}, splitLinkPath(`a\b`))
	}
}
