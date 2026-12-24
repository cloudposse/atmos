package atmos

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realPath resolves symlinks in an existing path (macOS temp dirs live under a symlink).
func realPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	require.NoError(t, err)
	return resolved
}

// symlinkOrSkip creates a symlink or skips the test where symlinks are not permitted.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
}

func TestResolveWithinBasePath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "sub"), 0o755))
	require.NoError(t, os.MkdirAll(outside, 0o755))

	tests := []struct {
		name     string
		target   string
		expected string
		allowed  bool
	}{
		{name: "empty is the base", target: "", expected: realPath(t, base), allowed: true},
		{name: "dot is the base", target: ".", expected: realPath(t, base), allowed: true},
		{name: "relative inside", target: "sub", expected: realPath(t, filepath.Join(base, "sub")), allowed: true},
		{name: "absolute inside", target: filepath.Join(base, "sub"), expected: realPath(t, filepath.Join(base, "sub")), allowed: true},
		{name: "missing path inside", target: filepath.Join("sub", "new"), expected: filepath.Join(realPath(t, filepath.Join(base, "sub")), "new"), allowed: true},
		{name: "inner dot-dot stays inside", target: filepath.Join("sub", "..", "sub"), expected: realPath(t, filepath.Join(base, "sub")), allowed: true},
		{name: "parent escape", target: filepath.Join("..", "outside"), allowed: false},
		{name: "parent of base", target: "..", allowed: false},
		{name: "absolute outside", target: outside, allowed: false},
		{name: "sibling with base as prefix", target: base + "-other", allowed: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, ok := resolveWithinBasePath(base, tt.target)
			require.Equal(t, tt.allowed, ok)
			if tt.allowed {
				assert.Equal(t, tt.expected, resolved)
			} else {
				assert.Empty(t, resolved)
			}
		})
	}
}

func TestResolveWithinBasePath_Symlinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "sub"), 0o755))
	require.NoError(t, os.MkdirAll(outside, 0o755))

	symlinkOrSkip(t, outside, filepath.Join(base, "out"))
	symlinkOrSkip(t, filepath.Join(base, "sub"), filepath.Join(base, "in"))
	symlinkOrSkip(t, base, filepath.Join(root, "base-link"))

	t.Run("symlink to outside is refused", func(t *testing.T) {
		t.Parallel()

		_, ok := resolveWithinBasePath(base, "out")
		assert.False(t, ok)
	})

	t.Run("missing path under a symlink to outside is refused", func(t *testing.T) {
		t.Parallel()

		_, ok := resolveWithinBasePath(base, filepath.Join("out", "new", "dir"))
		assert.False(t, ok)
	})

	t.Run("symlink to inside is allowed and resolved", func(t *testing.T) {
		t.Parallel()

		resolved, ok := resolveWithinBasePath(base, "in")
		require.True(t, ok)
		assert.Equal(t, realPath(t, filepath.Join(base, "sub")), resolved)
	})

	t.Run("base given through a symlink", func(t *testing.T) {
		t.Parallel()

		resolved, ok := resolveWithinBasePath(filepath.Join(root, "base-link"), filepath.Join(base, "sub"))
		require.True(t, ok)
		assert.Equal(t, realPath(t, filepath.Join(base, "sub")), resolved)
	})
}

func TestResolveWithinBasePath_DotDotAfterSymlink(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	nested := filepath.Join(base, "nested")
	require.NoError(t, os.MkdirAll(filepath.Join(nested, "deep"), 0o755))
	symlinkOrSkip(t, filepath.Join(nested, "deep"), filepath.Join(base, "alias"))

	// Built by concatenation: filepath.Join would clean "alias/.." away before the test runs.
	sep := string(filepath.Separator)
	tests := map[string]string{
		"absolute": base + sep + "alias" + sep + "..",
		"relative": "alias" + sep + "..",
	}
	for name, target := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// The OS goes to the parent of the link target (nested), not of the link (base).
			resolved, ok := resolveWithinBasePath(base, target)
			require.True(t, ok)
			assert.Equal(t, realPath(t, nested), resolved)
		})
	}
}

func TestResolveWithinBasePath_DotDotAfterSymlinkToOutside(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	outsideDeep := filepath.Join(root, "outside", "deep")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(outsideDeep, "sub"), 0o755))
	symlinkOrSkip(t, filepath.Join(outsideDeep, "sub"), filepath.Join(base, "alias"))

	// alias/.. is outside/deep, even though cleaning the name first would give base.
	_, ok := resolveWithinBasePath(base, "alias"+string(filepath.Separator)+"..")
	assert.False(t, ok)
}

func TestResolveWithinBasePath_DanglingSymlinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	require.NoError(t, os.MkdirAll(base, 0o755))
	symlinkOrSkip(t, filepath.Join(root, "outside", "missing"), filepath.Join(base, "to-outside"))
	symlinkOrSkip(t, filepath.Join(base, "not-yet"), filepath.Join(base, "to-inside"))
	symlinkOrSkip(t, filepath.Join(base, "loop-b"), filepath.Join(base, "loop-a"))
	symlinkOrSkip(t, filepath.Join(base, "loop-a"), filepath.Join(base, "loop-b"))

	t.Run("dangling symlink to outside is refused", func(t *testing.T) {
		t.Parallel()

		_, ok := resolveWithinBasePath(base, "to-outside")
		assert.False(t, ok)
	})

	t.Run("missing path under a dangling symlink to outside is refused", func(t *testing.T) {
		t.Parallel()

		_, ok := resolveWithinBasePath(base, filepath.Join("to-outside", "new"))
		assert.False(t, ok)
	})

	t.Run("dangling symlink to inside resolves to its target", func(t *testing.T) {
		t.Parallel()

		resolved, ok := resolveWithinBasePath(base, "to-inside")
		require.True(t, ok)
		assert.Equal(t, filepath.Join(realPath(t, base), "not-yet"), resolved)
	})

	t.Run("symlink loop is refused", func(t *testing.T) {
		t.Parallel()

		_, ok := resolveWithinBasePath(base, "loop-a")
		assert.False(t, ok)
	})
}
