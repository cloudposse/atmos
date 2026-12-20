package ansible

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPrivatePlaybookVariables(t *testing.T) {
	checkout := t.TempDir()
	info := &schema.ConfigAndStacksInfo{ContextPrefix: "dev", Component: "demo", ComponentVarsSection: map[string]any{"secret": "synthetic-value"}}
	original := constructVarfilePath(checkout, info)
	require.NoError(t, os.WriteFile(original, []byte("authored"), 0o600))
	seen := map[string]bool{}
	for _, outcome := range []error{nil, os.ErrPermission, context.Canceled} {
		ctx, cancel := context.WithCancel(t.Context())
		var dir string
		err := withPlaybookVars(ctx, checkout, info, func(file string) error {
			dir = filepath.Dir(file)
			require.False(t, seen[dir])
			seen[dir] = true
			require.True(t, filepath.IsAbs(file))
			relative, relErr := filepath.Rel(checkout, file)
			require.False(t, relErr == nil && filepath.IsLocal(relative))
			data, readErr := os.ReadFile(file)
			require.NoError(t, readErr)
			require.Contains(t, string(data), "synthetic-value")
			if runtime.GOOS != "windows" {
				stat, statErr := os.Stat(file)
				require.NoError(t, statErr)
				require.Equal(t, os.FileMode(0o600), stat.Mode().Perm())
			}
			if errors.Is(outcome, context.Canceled) {
				cancel()
				return ctx.Err()
			}
			return outcome
		})
		cancel()
		require.ErrorIs(t, err, outcome)
		require.NotEmpty(t, dir)
		require.NoDirExists(t, dir)
		contents, err := os.ReadFile(original)
		require.NoError(t, err)
		require.Equal(t, "authored", string(contents))
	}
}

func TestPlaybookVarsOutsideSourceRoot(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	root := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	sub := filepath.Join(root, "playbooks")
	tmp := filepath.Join(root, "tmp")
	require.NoError(t, os.MkdirAll(sub, 0o700))
	require.NoError(t, os.MkdirAll(tmp, 0o700))
	info := &schema.ConfigAndStacksInfo{FinalComponent: "demo", ComponentSection: map[string]any{"source": "./library", "metadata": map[string]any{"source_subdir": "playbooks"}}}
	checkout, err := checkSelectedPlaybook(config, info, sub, "")
	require.NoError(t, err)
	require.Equal(t, root, checkout)
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, tmp)
	}
	require.ErrorContains(t, withPlaybookVars(t.Context(), checkout, info, func(string) error { t.Fatal("unexpected execution"); return nil }), "outside the checkout")
	require.NoError(t, os.Remove(tmp))
	_, err = privateVarsBase(checkout)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "temporary directory links")
}

func TestSourcedGenerationPreflight(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	config.Components.Ansible.AutoGenerateFiles = true
	config.Components.Terraform.AutoGenerateFiles = false
	root := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".atmos"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".atmos", "source-files.json"), []byte(`{"files":["site.yml"]}`), 0o600))
	entry := filepath.Join(root, "site.yml")
	require.NoError(t, os.WriteFile(entry, []byte("original"), 0o600))
	plan := map[string]any{"site.yml": "replacement", "new.txt": "supported"}
	info := &schema.ConfigAndStacksInfo{FinalComponent: "demo", ComponentSection: map[string]any{"source": "./library", "generate": plan}}
	require.Error(t, maybeAutoGenerateFiles(config, info, root))
	config.Components.Terraform.AutoGenerateFiles = true
	require.Error(t, maybeAutoGenerateFiles(config, info, root))
	require.NoFileExists(t, filepath.Join(root, "new.txt"))
	data, err := os.ReadFile(entry)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
	delete(plan, "site.yml")
	require.NoError(t, maybeAutoGenerateFiles(config, info, root))
	require.NoError(t, maybeAutoGenerateFiles(config, info, root))
	require.FileExists(t, filepath.Join(root, "new.txt"))
	plan["new.txt"] = "updated"
	require.NoError(t, maybeAutoGenerateFiles(config, info, root))
	requirePlaybookBytes(t, root, "new.txt", "updated")
	require.NoError(t, os.WriteFile(filepath.Join(root, "new.txt"), []byte("edited"), 0o600))
	require.Error(t, maybeAutoGenerateFiles(config, info, root))
	requirePlaybookBytes(t, root, "new.txt", "edited")
}

func TestAnsibleIndependentGeneration(t *testing.T) {
	root := t.TempDir()
	config := &schema.AtmosConfiguration{}
	config.Components.Ansible.AutoGenerateFiles = true
	config.Components.Terraform.AutoGenerateFiles = false
	info := &schema.ConfigAndStacksInfo{FinalComponent: "demo", ComponentSection: map[string]any{"generate": map[string]any{"input.txt": "supported"}}}
	require.NoError(t, maybeAutoGenerateFiles(config, info, root))
	require.FileExists(t, filepath.Join(root, "input.txt"), "Ansible generation inherited Terraform switch")
}

func generationFailure(t *testing.T, content string, block bool) error {
	t.Helper()
	root := t.TempDir()
	if block {
		require.NoError(t, os.Mkdir(filepath.Join(root, "input.txt"), 0o700))
	}
	config := &schema.AtmosConfiguration{}
	config.Components.Ansible.AutoGenerateFiles = true
	info := &schema.ConfigAndStacksInfo{FinalComponent: "demo", ComponentSection: map[string]any{"generate": map[string]any{"input.txt": content}}}
	return maybeAutoGenerateFiles(config, info, root)
}

func TestGenerationRenderStopsExecution(t *testing.T) {
	require.Error(t, generationFailure(t, "{{", false), "ignored render error")
}

func TestGenerationWriteStopsExecution(t *testing.T) {
	require.Error(t, generationFailure(t, "text", true), "ignored write error")
}

func TestLocalGenerationCollision(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		base := t.TempDir()
		config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
		config.Components.Ansible.AutoGenerateFiles = true
		config.Components.Terraform.AutoGenerateFiles = enabled
		root := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".atmos"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".atmos", "source-files.json"), []byte(`{"files":["site.yml"]}`), 0o600))
		path := filepath.Join(root, "local.txt")
		require.NoError(t, os.WriteFile(path, []byte("local"), 0o600))
		before, err := os.Stat(path)
		require.NoError(t, err)
		plan := map[string]any{"local.txt": "replacement", "new.txt": "generated"}
		info := &schema.ConfigAndStacksInfo{FinalComponent: "demo", ComponentSection: map[string]any{"source": "./library", "generate": plan}}
		err = maybeAutoGenerateFiles(config, info, root)
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		require.Equal(t, "local", string(data), "local generation overwrote file")
		require.Error(t, err)
		after, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, before.Mode(), after.Mode())
		require.NoFileExists(t, filepath.Join(root, "new.txt"))
	}
}

func TestNewReceiptFailure(t *testing.T)         { checkReceiptFailure(t, false) }
func TestReplacementReceiptFailure(t *testing.T) { checkReceiptFailure(t, true) }

func checkReceiptFailure(t *testing.T, replace bool) {
	t.Helper()
	root := t.TempDir()
	receipt := filepath.Join(root, generatedReceipt)
	require.NoError(t, os.MkdirAll(filepath.Dir(receipt), 0o700))
	path := filepath.Join(root, "hosts.ini")
	g, err := readGeneratedInputs(receipt)
	require.NoError(t, err)
	if replace {
		require.NoError(t, g.publish(root, map[string][]byte{"hosts.ini": []byte("old")}))
		require.NoError(t, os.Chmod(path, 0o600))
		require.NoError(t, os.Rename(receipt, receipt+".saved"))
	}
	require.NoError(t, os.Mkdir(receipt, 0o700))
	pending := map[string][]byte{"hosts.ini": []byte("new")}
	require.Error(t, g.publish(root, pending))
	require.NoError(t, os.Remove(receipt))
	if replace {
		require.NoError(t, os.Rename(receipt+".saved", receipt))
		before, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		require.Equal(t, "old", string(before), "replaced before receipt")
	} else {
		require.NoFileExists(t, path, "installed before receipt")
	}
	g, err = readGeneratedInputs(receipt)
	require.NoError(t, err)
	require.NoError(t, g.publish(root, pending))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	if replace {
		stat, statErr := os.Stat(path)
		require.NoError(t, statErr)
		if runtime.GOOS != "windows" {
			require.Equal(t, os.FileMode(0o600), stat.Mode().Perm())
		}
	}
}
