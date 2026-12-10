package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalWorkspaceDirectory(t *testing.T) {
	t.Setenv("TF_DATA_DIR", "")
	dir := t.TempDir()
	file := filepath.Join(dir, "main.tf")
	write := func(path, body string) { t.Helper(); require.NoError(t, os.WriteFile(path, []byte(body), 0o600)) }
	for _, native := range []string{"terraform {", "terraform {\n cloud {}\n}", "terraform {\n backend \"s3\" {}\n}", "terraform {\n backend \"local\" { workspace_dir = var.path }\n}"} {
		write(file, native)
		_, err := LocalWorkspaceDirectory(dir, false)
		require.Error(t, err)
	}
	write(file, "terraform {\n backend \"local\" { workspace_dir = \"workspaces\" }\n}")
	actual, err := LocalWorkspaceDirectory(dir, false)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "workspaces"), actual)
	write(filepath.Join(dir, "main.tofu"), "terraform {\n backend \"s3\" {}\n}")
	_, err = LocalWorkspaceDirectory(dir, true)
	require.ErrorContains(t, err, "local backend")
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".terraform"), 0o700))
	cache := filepath.Join(dir, ".terraform", "terraform.tfstate")
	for _, data := range []string{"[", `{"backend":{"type":"s3"}}`, `{"backend":{"type":"local","config":{"path":"custom"}}}`, `{"backend":{"config":{"path":[]}}}`} {
		write(cache, data)
		_, err = LocalWorkspaceDirectory(dir, false)
		require.Error(t, err)
	}
	write(cache, `{"backend":{"type":"local","config":{"path":null,"workspace_dir":"workspaces"}}}`)
	write(filepath.Join(dir, "outputs.tf.json"), "{}")
	_, err = LocalWorkspaceDirectory(dir, false)
	require.NoError(t, err)
	_, err = LocalWorkspaceDirectory(file, false)
	require.Error(t, err)
}

func TestResolveLocalStateFromSelectedInitCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TF_DATA_DIR", t.TempDir())
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"local\" {\n  workspace_dir = \"declared-spaces\"\n  path = \"declared.state\"\n }\n}"), 0o600))
	cache := t.TempDir()
	options := LocalStateOptions{DataDir: cache, UseCachedPaths: true}
	for _, tc := range []struct{ body, state, spaces string }{
		{"", "declared.state", "declared-spaces"},
		{`{"backend":{"type":"local","config":{"path":"saved.state","workspace_dir":"saved-spaces"}}}`, "saved.state", "saved-spaces"},
		{`{"backend":{"type":"local","config":{"path":null}}}`, "terraform.tfstate", "terraform.tfstate.d"},
	} {
		if tc.body != "" {
			require.NoError(t, os.WriteFile(filepath.Join(cache, "terraform.tfstate"), []byte(tc.body), 0o600))
		}
		layout, err := ResolveLocalStateWithOptions(root, false, options)
		require.NoError(t, err)
		require.Equal(t, filepath.Join(root, tc.state), layout.Path("default"))
		require.Equal(t, filepath.Join(root, tc.spaces, "blue", "terraform.tfstate"), layout.Path("blue"))
	}
	for _, data := range []string{"{", `{"backend":{"type":"local","config":null}}`, `{"backend":{"type":"local","config":{"workspace_dir":[]}}}`, `{"backend":{"type":"remote"}}`} {
		require.NoError(t, os.WriteFile(filepath.Join(cache, "terraform.tfstate"), []byte(data), 0o600))
		_, err := ResolveLocalStateWithOptions(root, false, options)
		require.Error(t, err)
	}
}

func TestLocalBackendTypeChange(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"http\" {}\n}\n"), 0o600))
	options := LocalStateOptions{DataDir: dataDir, UseCachedPaths: true, RejectBackendChange: true}
	_, err := ResolveLocalStateWithOptions(root, false, options)
	require.ErrorIs(t, err, ErrNonLocalBackend)
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "terraform.tfstate"), []byte(`{"backend":{"type":"local","config":{}}}`), 0o600))
	_, err = ResolveLocalStateWithOptions(root, false, options)
	require.ErrorContains(t, err, "backend configuration changed")
	require.NotErrorIs(t, err, ErrNonLocalBackend)
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"local\" {}\n}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "terraform.tfstate"), []byte(`{"backend":{"type":"http","config":{}}}`), 0o600))
	_, err = ResolveLocalStateWithOptions(root, false, options)
	require.ErrorContains(t, err, "initialized backend is http")
	require.NotErrorIs(t, err, ErrNonLocalBackend)
}
