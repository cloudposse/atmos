package toolchain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestMiseConfigScopedAutomaticBatch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tool.toml"), []byte(`backends=[{full="aqua:older/tool",max_version="2.0.0"},"aqua:newer/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: t.TempDir(), Registries: []schema.ToolchainRegistry{{Name: "local", Type: "mise", Source: dir}}}}
	inst := NewInstallerForConfig(cfg)
	for _, x := range []struct{ o, v string }{{"older", "1.9.0"}, {"newer", "2.0.0"}} {
		dest := inst.GetBinaryPath(x.o, "tool", x.v, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o700))
		require.NoError(t, os.WriteFile(dest, []byte("fixture"), 0o700))
	}
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0", "mise:tool@2.0.0"}, false))
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:missing@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"tool@"}, false))
	cfg.Toolchain.FrozenLockFile = true
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
}
