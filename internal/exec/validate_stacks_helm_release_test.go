package exec_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/internal/exec"
	_ "github.com/cloudposse/atmos/pkg/component/helm" // Registers the native Helm component provider.
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// writeHelmReleaseValidationProject writes a project with one native Helm component whose
// release section is releaseYAML, and changes into it.
func writeHelmReleaseValidationProject(t *testing.T, releaseYAML string) schema.AtmosConfiguration {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks", "deploy"), 0o755))
	atmosYAML := "base_path: \".\"\n" +
		"stacks:\n  base_path: \"stacks\"\n  included_paths: [\"deploy/**/*\"]\n  name_pattern: \"{stage}\"\n" +
		"logs:\n  level: \"Warning\"\n"
	manifest := "vars:\n  stage: dev\n" +
		"components:\n" +
		"  helm:\n" +
		"    nginx:\n" +
		"      chart: bitnami/nginx\n" +
		"      release:\n" + releaseYAML
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "deploy", "dev.yaml"), []byte(manifest), 0o644))

	t.Chdir(dir)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return atmosConfig
}

// TestValidateStacksRejectsHelmWaitJobsWithoutWaitStrategy verifies that `validate stacks`
// reports a Helm release policy that every Helm command would reject.
func TestValidateStacksRejectsHelmWaitJobsWithoutWaitStrategy(t *testing.T) {
	atmosConfig := writeHelmReleaseValidationProject(t, "        wait:\n          jobs: true\n")

	err := exec.ValidateStacks(&atmosConfig)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid helm component 'nginx'")
	assert.Contains(t, err.Error(), "requires watcher or legacy wait strategy")
}

// TestValidateStacksAcceptsHelmWaitJobsWithWatcher verifies the valid combination passes.
func TestValidateStacksAcceptsHelmWaitJobsWithWatcher(t *testing.T) {
	atmosConfig := writeHelmReleaseValidationProject(t, "        wait:\n          jobs: true\n          strategy: watcher\n")

	require.NoError(t, exec.ValidateStacks(&atmosConfig))
}
