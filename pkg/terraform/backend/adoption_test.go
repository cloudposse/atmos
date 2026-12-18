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

func TestOverrideBackendReplacement(t *testing.T) {
	for _, tc := range []struct {
		name, base, override, config string
		tofu, remote                 bool
	}{
		{"remote replaced by local", "backend \"s3\" {}", "override.tf", "backend \"local\" { path = \"shared.tfstate\" }", false, false},
		{"local replaced by remote", "backend \"local\" {}", "a_override.tf", "backend \"s3\" {}", false, true},
		{"omitted settings reset", "backend \"local\" { workspace_dir = \"old\" }", "a_override.tf", "backend \"local\" { path = \"shared.tfstate\" }", false, false},
		{"tofu override", "backend \"s3\" {}", "override.tofu", "backend \"local\" { path = \"shared.tfstate\" }", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TF_DATA_DIR", "")
			dir := t.TempDir()
			for name, block := range map[string]string{"z.tf": tc.base, tc.override: tc.config} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("terraform {\n"+block+"\n}"), 0o600))
			}
			got, err := ResolveLocalState(dir, tc.tofu)
			if tc.remote {
				require.ErrorIs(t, err, ErrNonLocalBackend)
				return
			}
			require.NoError(t, err)
			require.Equal(t, filepath.Join(dir, "shared.tfstate"), got.DefaultPath)
			require.Equal(t, filepath.Join(dir, "terraform.tfstate.d"), got.Workspaces)
		})
	}
}

func TestBackendOverrideOrderAndCache(t *testing.T) {
	dir := t.TempDir()
	cache := t.TempDir()
	for name, body := range map[string]string{
		"z.tf":                 "terraform {\n cloud {}\n}",
		"override.tf":          "terraform {\n backend \"http\" {}\n}",
		"y_override.tf.json":   `{"terraform":{"backend":{"local":{"path":"shared.tfstate"}}}}`,
		"z_override.tf":        "terraform {\n required_version = \">= 1.0\"\n}",
		"z.tofu":               "terraform {\n backend \"http\" {}\n}",
		"y_override.tofu.json": `{"terraform":{"backend":{"local":{"path":"tofu.tfstate"}}}}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	for _, tc := range []struct {
		tofu bool
		path string
	}{{false, "shared.tfstate"}, {true, "tofu.tfstate"}} {
		cacheFile := filepath.Join(cache, "terraform.tfstate")
		writeCache := func(path string) {
			t.Helper()
			body := `{"backend":{"type":"local","config":{"path":"` + path + `"}}}`
			require.NoError(t, os.WriteFile(cacheFile, []byte(body), 0o600))
		}
		writeCache(tc.path)
		opts := LocalStateOptions{DataDir: cache}
		got, err := ResolveLocalStateWithOptions(dir, tc.tofu, opts)
		require.NoError(t, err)
		require.Equal(t, filepath.Join(dir, tc.path), got.DefaultPath)
		writeCache("different.tfstate")
		_, err = ResolveLocalStateWithOptions(dir, tc.tofu, opts)
		require.ErrorContains(t, err, "cached backend path differs")
	}
}

func TestDuplicateBackendDeclarations(t *testing.T) {
	for _, name := range []string{"primary.tf", "override.tf"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			block := "terraform {\n backend \"local\" {}\n}\n"
			if name == "override.tf" {
				block += block
			} else {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte(block), 0o600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(block), 0o600))
			_, err := ResolveLocalState(dir, false)
			require.ErrorContains(t, err, "multiple backend")
		})
	}
}

func TestInvalidBackendBlocksWithOverrides(t *testing.T) {
	for _, body := range []string{
		"terraform \"unexpected\" {}",
		"terraform {\n backend {}\n}",
		"terraform {\n backend \"local\" {\n nested {}\n }\n}",
	} {
		t.Run(body, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "override.tf"), []byte(body), 0o600))
			_, err := ResolveLocalStateWithOptions(dir, false, LocalStateOptions{DataDir: t.TempDir()})
			require.Error(t, err)
			require.Contains(t, err.Error(), "override.tf")
		})
	}
}
