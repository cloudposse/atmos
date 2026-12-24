package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	envpkg "github.com/cloudposse/atmos/pkg/env"
)

// TestAuthShellEnvKeepsPreparedKubeconfig verifies that a global `env.KUBECONFIG` does not
// replace the path list prepared for the identity, which already holds the global paths.
func TestAuthShellEnvKeepsPreparedKubeconfig(t *testing.T) {
	integration := filepath.Join("atmos", "kube", "config")
	global := filepath.Join("team", "kubeconfig")
	prepared := strings.Join([]string{integration, global}, string(os.PathListSeparator))

	env := authShellEnv(
		[]string{"HOME=/home/user", "KUBECONFIG=" + prepared},
		"dev-admin", 2,
		map[string]string{"KUBECONFIG": global, "TEAM": "platform"},
	)

	got := envpkg.SliceToMap(env)
	assert.Equal(t, prepared, got["KUBECONFIG"], "the prepared path list must survive the global env")
	assert.Equal(t, "platform", got["TEAM"], "other global env values still apply")
	assert.Equal(t, "dev-admin", got["ATMOS_IDENTITY"])
	assert.Equal(t, "/home/user", got["HOME"])

	count := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "KUBECONFIG=") {
			count++
		}
	}
	require.Equal(t, 1, count, "KUBECONFIG must appear once")
}

// TestAuthShellEnvAppliesGlobalKubeconfigWithoutPreparedValue is the negative path: with no
// prepared KUBECONFIG, the global value applies like any other global env value.
func TestAuthShellEnvAppliesGlobalKubeconfigWithoutPreparedValue(t *testing.T) {
	global := filepath.Join("team", "kubeconfig")

	env := authShellEnv([]string{"HOME=/home/user"}, "dev-admin", 1, map[string]string{"KUBECONFIG": global})

	got := envpkg.SliceToMap(env)
	assert.Equal(t, global, got["KUBECONFIG"])
	assert.Equal(t, "dev-admin", got["ATMOS_IDENTITY"])
}

// TestAuthShellEnvDoesNotMutateInput verifies the prepared environment slice is left unchanged.
func TestAuthShellEnvDoesNotMutateInput(t *testing.T) {
	prepared := []string{"HOME=/home/user", "TEAM=old"}

	env := authShellEnv(prepared, "dev-admin", 1, map[string]string{"TEAM": "platform"})

	assert.Equal(t, []string{"HOME=/home/user", "TEAM=old"}, prepared)
	assert.Equal(t, "platform", envpkg.SliceToMap(env)["TEAM"])
}
