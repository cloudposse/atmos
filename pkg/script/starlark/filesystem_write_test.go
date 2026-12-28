package starlark

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/script"
)

func TestWriteFilePathsAndOverwrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")
	run := func(source string) (script.Result, error) {
		return New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Env: map[string]string{"ABS": path}, Source: source})
	}
	result, err := run(`fs.write_file("data.json", "café\n")
output = fs.read_file(env["ABS"])`)
	require.NoError(t, err)
	assert.Equal(t, "café\n", result.Value)
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	_, err = run(`fs.write_file(env["ABS"], "replacement")`)
	require.ErrorIs(t, err, os.ErrExist)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "café\n", string(content))
	result, err = run(`fs.write_file(env["ABS"], "new", overwrite=True, mode=0o644)
output = fs.read_file("data.json")`)
	require.NoError(t, err)
	assert.Equal(t, "new", result.Value)
	info, err = os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	_, err = run(`fs.write_file("missing/child", "data")`)
	require.ErrorIs(t, err, os.ErrNotExist)
	for _, source := range []string{`fs.write_file("", "data")`, `fs.write_file("bad", "data", mode=-1)`, `fs.write_file("bad", "data", mode=0o1000)`, `fs.write_file("bad", 42)`} {
		_, err = run(source)
		require.Error(t, err)
	}
}

func TestWriteFileDryRunAndCancellation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	source := `fs.write_file("unexpected", "secret")`
	_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Source: source, DryRun: true})
	require.NoError(t, err)
	require.NoFileExists(t, filepath.Join(dir, "unexpected"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = New().Execute(ctx, script.Spec{WorkingDirectory: dir, Source: source})
	require.ErrorIs(t, err, context.Canceled)
	require.NoFileExists(t, filepath.Join(dir, "unexpected"))
}

func TestWriteFileAtomicModesAndBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o755))
	_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Env: map[string]string{"DATA": string([]byte{'n', 'e', 'w', 0, 255})}, Source: `fs.write_file("file", env["DATA"], overwrite=True)`})
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, []byte{'n', 'e', 'w', 0, 255}, data)
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o755), info.Mode().Perm())
	}
	if err := os.Symlink(path, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	_, err = New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Source: `fs.write_file("link", "bad", overwrite=True)`})
	require.ErrorContains(t, err, "regular file")
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, []byte{'n', 'e', 'w', 0, 255}, data)
}

func TestYAMLSyntaxOnly(t *testing.T) {
	for _, content := range []string{"", "---\na: !custom value\n---\nb: !env OTHER\n", "? [a,b]\n: c\n", "a: 1\na: 2\n"} {
		_, err := New().Execute(t.Context(), script.Spec{Env: map[string]string{"YAML": content}, Source: `yaml.validate(env["YAML"])`})
		require.NoError(t, err, content)
	}
	_, err := New().Execute(t.Context(), script.Spec{Source: `yaml.validate("a: valid\n---\na: [broken\n")`})
	require.Error(t, err)
}

func TestWriteFileRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, "child", "out")
	require.NoError(t, os.MkdirAll(root, 0o700))
	run := func(src string) error {
		_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Env: map[string]string{"ROOT": root}, Source: src})
		return err
	}
	require.NoError(t, run(`os.chdir("child")
fs.write_file("report", "first", root="out", mode=0o640)`))
	file := filepath.Join(root, "report")
	// Capture the original ID from a handle. On Windows os.Stat can defer
	// looking up the ID by name until after the replacement.
	original, err := os.Open(file)
	require.NoError(t, err)
	before, err := original.Stat()
	require.NoError(t, original.Close())
	require.NoError(t, err)
	reference := filepath.Join(dir, "reference")
	require.NoError(t, os.WriteFile(reference, nil, 0o640))
	expected, err := os.Stat(reference)
	require.NoError(t, err)
	require.Equal(t, expected.Mode().Perm(), before.Mode().Perm())
	require.ErrorIs(t, run(`fs.write_file("report", "duplicate", root=env["ROOT"])`), os.ErrExist)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "first", string(data))
	require.NoError(t, run(`fs.write_file("report", "new", root=env["ROOT"], overwrite=True, mode=0o777)`))
	after, err := os.Stat(file)
	require.NoError(t, err)
	require.False(t, os.SameFile(before, after))
	require.Equal(t, before.Mode().Perm(), after.Mode().Perm())
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	require.NoError(t, run(`fs.write_file("fresh", "created", root=env["ROOT"], overwrite=True)`))
	for _, src := range []string{`fs.write_file("missing/file", "x", root=env["ROOT"])`, `fs.write_file("missing/file", "x", root=env["ROOT"],overwrite=True)`, `fs.write_file("file","x",root="missing")`} {
		require.ErrorIs(t, run(src), os.ErrNotExist)
	}
	require.NoDirExists(t, filepath.Join(root, "missing"))
	require.NoDirExists(t, filepath.Join(dir, "missing"))
	require.NoError(t, run(`fs.write_file("ordinary","unchanged")`))
	require.FileExists(t, filepath.Join(dir, "ordinary"))
	require.ErrorContains(t, run(`fs.write_file("file","x",root="ordinary")`), "existing directory")
}

func TestWriteFileRootValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, src := range []string{
		`fs.write_file("file","x",root="")`, `fs.write_file("file","x",root=None)`, `fs.write_file("file","x",root=12)`,
		`fs.write_file(env["ABS"],"x",root=".")`, `fs.write_file("~/file","x",root=".")`, `fs.write_file("../file","x",root=".")`,
		`fs.write_file(".","x",root=".")`, `fs.write_file("bad\x00name","x",root=".")`, `fs.write_file("file","x",root="bad\x00name")`,
	} {
		_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Source: src, Env: map[string]string{"ABS": filepath.Join(dir, "file")}})
		require.ErrorContains(t, err, "root", src)
	}
	require.NoFileExists(t, filepath.Join(dir, "file"))
}

func TestWriteFileRootLinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "inside"), 0o700))
	if err := os.Symlink(root, filepath.Join(dir, "alias")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		require.NoError(t, err)
	}
	require.NoError(t, os.Symlink(filepath.Join(root, "inside"), filepath.Join(root, "link")))
	require.NoError(t, os.Symlink("..", filepath.Join(root, "outside")))
	require.NoError(t, os.Symlink(filepath.Join("inside", "data"), filepath.Join(root, "leaf")))
	run := func(src string) error {
		_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Source: src})
		return err
	}
	require.NoError(t, run(`fs.write_file("link/data","original",root="alias")`))
	require.ErrorIs(t, run(`fs.write_file("leaf","x",root="alias")`), os.ErrExist)
	require.ErrorContains(t, run(`fs.write_file("leaf","x",root="alias",overwrite=True)`), "regular file")
	require.ErrorContains(t, run(`fs.write_file("outside/data","x",root="alias")`), "outside root")
	require.ErrorContains(t, run(`fs.write_file("outside/data","x",root="alias",overwrite=True)`), "outside root")
	require.NoFileExists(t, filepath.Join(dir, "data"))
	data, err := os.ReadFile(filepath.Join(root, "inside", "data"))
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}
