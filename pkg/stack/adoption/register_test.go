package adoption

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestManifestPreviewAndSave(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	r := Registration{Project: root, Stack: "dev", DryRun: true, Output: &out}
	target := filepath.Join(root, "stacks", "dev.yaml")
	data := []byte("components: {}\n")
	require.NoError(t, r.WriteManifest(target, nil, data, 0o600))
	require.Contains(t, out.String(), "+++ b/atmos.yaml")
	require.Contains(t, out.String(), "+++ b/stacks/dev.yaml")
	require.NoFileExists(t, filepath.Join(root, "atmos.yaml"))
	require.NoFileExists(t, target)

	r.DryRun = false
	require.NoError(t, r.WriteManifest(target, nil, data, 0o600))
	saved, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, data, saved)
	config, err := os.ReadFile(filepath.Join(root, "atmos.yaml"))
	require.NoError(t, err)
	require.Equal(t, StarterConfig, string(config))
	out.Reset()
	require.NoError(t, r.WriteManifest(target, saved, data, 0o600))
	require.Contains(t, out.String(), "Already configured")
}

func TestManifestConflicts(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "stacks")
	r := Registration{Project: root, Stack: "dev", Output: new(bytes.Buffer)}
	config := guidanceFile(t, root, "atmos.yaml", "base_path: elsewhere\n")
	manifest := filepath.Join(dir, "dev.yaml")
	err := r.WriteManifest(manifest, nil, []byte("components: {}"), 0o600)
	require.ErrorIs(t, err, errUtils.ErrInvalidStackConfig)
	require.NoFileExists(t, manifest)
	data, err := os.ReadFile(config)
	require.NoError(t, err)
	require.Equal(t, "base_path: elsewhere\n", string(data))

	// An explicit name overrides a manifest's filename. Resolving it must reject
	// duplicates before selecting either file as a write destination.
	guidanceFile(t, dir, "dev.yaml", "components: {}\n")
	guidanceFile(t, dir, "other.yaml", "name: dev\n")
	_, err = StandaloneDestination(dir, "dev")
	require.ErrorIs(t, err, errUtils.ErrInvalidStackConfig)
	require.ErrorContains(t, err, "dev.yaml")
	require.ErrorContains(t, err, "other.yaml")
}

func TestWriteFilesChecksAllReviewedFilesBeforeSaving(t *testing.T) {
	root := t.TempDir()
	configPath := guidanceFile(t, root, "atmos.yaml", "base_path: .\n")
	manifestPath := guidanceFile(t, root, "stacks/dev.yaml", "name: dev\n")
	cfg, err := OpenFile(configPath)
	require.NoError(t, err)
	mf, err := OpenFile(manifestPath)
	require.NoError(t, err)
	cfg.After = []byte("base_path: other\n")
	mf.After = []byte("name: demo\n")
	r := Registration{Project: root, DryRun: true, Output: new(bytes.Buffer), reviewed: make(map[string]reviewedFile)}
	require.NoError(t, r.WriteFiles(cfg, mf))

	concurrent := []byte("name: changed\n")
	require.NoError(t, os.WriteFile(manifestPath, concurrent, 0o600))
	latest, err := OpenFile(manifestPath)
	require.NoError(t, err)
	latest.After = mf.After
	r.DryRun = false
	require.ErrorContains(t, r.WriteFiles(cfg, latest), "changed after preview")
	preserved, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Equal(t, cfg.Before, preserved)
	preserved, err = os.ReadFile(manifestPath)
	require.NoError(t, err)
	require.Equal(t, concurrent, preserved)
}

func TestWriteManifestRequiresReviewedProposal(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "stacks", "dev.yaml")
	r := Registration{Project: root, DryRun: true, Output: new(bytes.Buffer), reviewed: make(map[string]reviewedFile)}
	preview := []byte("vars: [!include ./dev.tfvars]\n")
	require.NoError(t, r.WriteManifest(path, nil, preview, 0o600))
	r.DryRun = false
	changed := []byte("vars: [!include ./prod.tfvars]\n")
	require.ErrorIs(t, r.WriteManifest(path, nil, changed, 0o600), ErrPreviewChanged)
	require.NoFileExists(t, path)
	require.NoFileExists(t, filepath.Join(root, "atmos.yaml"))
	require.NoError(t, r.WriteManifest(path, nil, preview, 0o600))
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, preview, actual)
}
