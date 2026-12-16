package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/provisioner"
)

func TestPlaybookLockedOwnership(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, Provision(t.Context(), params))
	receipt := filepath.Join(dir, workdirReceipt)
	require.NoError(t, WithPlaybookSourceLock(t.Context(), dir, func(locked context.Context) error {
		require.NoError(t, os.Rename(receipt, receipt+".saved"))
		wait, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, Provision(wait, params), context.DeadlineExceeded)
		auto, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer stop()
		require.ErrorIs(t, AutoProvisionSource(auto, params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{}), context.DeadlineExceeded)
		require.NoError(t, os.Rename(receipt+".saved", receipt))
		return Provision(locked, params)
	}))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestPlaybookPullSelection(t *testing.T) {
	params, _, _ := isolatedFixture(t)
	delete(params.ComponentConfig, "provision")
	dir := filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo")
	require.NoError(t, Provision(t.Context(), params))
	require.NoError(t, Provision(t.Context(), params))
	before, err := os.ReadFile(filepath.Join(dir, sharedReceipt))
	require.NoError(t, err)
	spec := params.ComponentConfig["source"].(map[string]any)
	spec["version"] = "v2"
	require.Error(t, Provision(t.Context(), params))
	delete(spec, "version")
	spec["excluded_paths"] = []any{"site.yml"}
	require.Error(t, Provision(t.Context(), params))
	requirePlaybookBytes(t, dir, sharedReceipt, string(before))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestPlaybookDirectoryParity(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	const state = "terraform.tfstate"
	refreshWrite(t, src, state, "authored")
	empty := filepath.Join("files", "empty")
	require.NoError(t, os.MkdirAll(filepath.Join(src, empty), 0o700))
	require.NoError(t, Provision(t.Context(), params))
	require.DirExists(t, filepath.Join(dir, empty))
	requirePlaybookBytes(t, dir, state, "authored")
	require.NoError(t, os.Remove(filepath.Join(dir, sourceFilesManifest)))
	params.Force = true
	require.NoError(t, Provision(t.Context(), params))
	require.DirExists(t, filepath.Join(dir, empty))
	requirePlaybookBytes(t, dir, state, "authored")
	require.NoError(t, Provision(t.Context(), params))
}

func TestPlaybookGenerationPlan(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, Provision(t.Context(), params))
	for _, name := range []string{"site.yml", "roles/metadata.json", sharedReceipt, workdirReceipt, sourceFilesManifest, "../outside"} {
		require.Error(t, ValidatePlaybookGeneration(dir, dir, []string{"new.yml", name}))
	}
	require.NoError(t, ValidatePlaybookGeneration(dir, dir, []string{"new.yml"}))
	requirePlaybookBytes(t, dir, "site.yml", "new")
}

func TestPlaybookDirectoryRollback(t *testing.T) {
	p := sourcePublication{playbook: true, target: t.TempDir(), stage: t.TempDir(), backup: t.TempDir(), rename: os.Rename}
	require.NoError(t, os.MkdirAll(filepath.Join(p.stage, "files", "empty"), 0o700))
	refreshWrite(t, p.target, "site.yml", "old")
	require.Error(t, p.publish(t.Context(), []string{"site.yml"}, map[string]bool{"site.yml": true}))
	require.NoDirExists(t, filepath.Join(p.target, "files"))
	requirePlaybookBytes(t, p.target, "site.yml", "old")
}

func TestIsolatedPullSelection(t *testing.T) {
	params, dir, _ := isolatedFixture(t)
	require.NoError(t, Provision(t.Context(), params))
	before, err := os.ReadFile(filepath.Join(dir, workdirReceipt))
	require.NoError(t, err)
	spec := params.ComponentConfig["source"].(map[string]any)
	spec["version"] = "new-version"
	require.ErrorIs(t, Provision(t.Context(), params), errUtils.ErrSourceProvision)
	delete(spec, "version")
	spec["excluded_paths"] = []any{"site.yml"}
	require.ErrorIs(t, Provision(t.Context(), params), errUtils.ErrSourceProvision)
	requirePlaybookBytes(t, dir, workdirReceipt, string(before))
	requirePlaybookBytes(t, dir, "site.yml", "new")
	spec["excluded_paths"] = []any{"omit.yml"}
	require.NoError(t, Provision(t.Context(), params))
}

func TestPlaybookPathErrors(t *testing.T) {
	root := t.TempDir()
	p := sourcePublication{stage: filepath.Join(root, "missing"), target: root, playbook: true}
	err := p.publishDirectories()
	require.ErrorIs(t, err, errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = generationInventory(root)
	require.ErrorIs(t, err, errUtils.ErrFileOperation)
	require.ErrorIs(t, err, os.ErrNotExist)
	err = checkGeneratedFile(root, "invalid\x00name", nil)
	require.ErrorIs(t, err, errUtils.ErrFileOperation)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
}
