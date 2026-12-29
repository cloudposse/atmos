package terraform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRootPickerSelectsSiblingTerraformRoots(t *testing.T) {
	base := t.TempDir()
	app := filepath.Join(base, "app")
	network := filepath.Join(base, "network")
	for _, dir := range []string{app, network} {
		require.NoError(t, os.Mkdir(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte("terraform {}"), 0o600))
	}
	for _, tc := range []struct {
		start, want string
		keys        []string
	}{
		{start: base, want: app, keys: []string{"2", "1"}},
		{start: app, want: network, keys: []string{"2", "3", "1"}},
	} {
		w, out := prompts(t, base, tc.keys...)
		path, err := w.browseOriginalDirectory(tc.start)
		require.NoError(t, err)
		want, err := filepath.EvalSymlinks(tc.want)
		require.NoError(t, err)
		require.Equal(t, want, path)
		require.Contains(t, out.String(), "Use this directory")
	}
}
