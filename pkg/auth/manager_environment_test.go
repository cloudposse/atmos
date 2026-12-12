package auth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	envpkg "github.com/cloudposse/atmos/pkg/env"
)

// sep is the OS-specific path list separator (: on Unix, ; on Windows).
var sep = string(os.PathListSeparator)

func TestComposeEnvironmentVariables_Empty(t *testing.T) {
	result := composeEnvironmentVariables(nil, nil)
	assert.NotNil(t, result)
	assert.Empty(t, result)
}

func TestComposeEnvironmentVariables_BaseOnly(t *testing.T) {
	base := map[string]string{"FOO": "bar"}
	result := composeEnvironmentVariables(base, nil)
	assert.Equal(t, "bar", result["FOO"])
}

func TestComposeEnvironmentVariables_AdditionsOnly(t *testing.T) {
	additions := map[string]string{"FOO": "bar"}
	result := composeEnvironmentVariables(nil, additions)
	assert.Equal(t, "bar", result["FOO"])
}

func TestComposeEnvironmentVariables_LastWriteWins(t *testing.T) {
	base := map[string]string{"FOO": "old"}
	additions := map[string]string{"FOO": "new"}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, "new", result["FOO"])
}

func TestComposeEnvironmentVariables_KubeconfigAppend(t *testing.T) {
	pathA := filepath.Join("path", "a")
	pathB := filepath.Join("path", "b")
	base := map[string]string{"KUBECONFIG": pathA}
	additions := map[string]string{"KUBECONFIG": pathB}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, pathA+sep+pathB, result["KUBECONFIG"])
}

func TestComposeEnvironmentVariables_KubeconfigDedup(t *testing.T) {
	pathA := filepath.Join("path", "a")
	base := map[string]string{"KUBECONFIG": pathA}
	additions := map[string]string{"KUBECONFIG": pathA}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, pathA, result["KUBECONFIG"])
}

func TestComposeEnvironmentVariables_KubeconfigEmptyBase(t *testing.T) {
	pathA := filepath.Join("path", "a")
	base := map[string]string{}
	additions := map[string]string{"KUBECONFIG": pathA}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, pathA, result["KUBECONFIG"])
}

func TestComposeEnvironmentVariables_KubeConfigPathAppend(t *testing.T) {
	pathA := filepath.Join("path", "a")
	pathB := filepath.Join("path", "b")
	base := map[string]string{"KUBE_CONFIG_PATH": pathA}
	additions := map[string]string{"KUBE_CONFIG_PATH": pathB}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, pathA+sep+pathB, result["KUBE_CONFIG_PATH"])
}

func TestComposeEnvironmentVariables_KubeConfigPathDedup(t *testing.T) {
	pathA := filepath.Join("path", "a")
	base := map[string]string{"KUBE_CONFIG_PATH": pathA}
	additions := map[string]string{"KUBE_CONFIG_PATH": pathA}
	result := composeEnvironmentVariables(base, additions)
	assert.Equal(t, pathA, result["KUBE_CONFIG_PATH"])
}

func TestAppendPathList_EmptyExisting(t *testing.T) {
	newPath := filepath.Join("new", "path")
	result := appendPathList("", newPath)
	assert.Equal(t, newPath, result)
}

func TestAppendPathList_EmptyNew(t *testing.T) {
	existing := filepath.Join("existing", "path")
	result := appendPathList(existing, "")
	assert.Equal(t, existing, result)
}

func TestAppendPathList_Append(t *testing.T) {
	pathA := filepath.Join("path", "a")
	pathB := filepath.Join("path", "b")
	result := appendPathList(pathA, pathB)
	assert.Equal(t, pathA+sep+pathB, result)
}

func TestAppendPathList_Dedup(t *testing.T) {
	pathA := filepath.Join("path", "a")
	pathB := filepath.Join("path", "b")
	result := appendPathList(pathA+sep+pathB, pathA)
	assert.Equal(t, pathA+sep+pathB, result)
}

func TestAppendPathList_DedupMiddle(t *testing.T) {
	pathA := filepath.Join("path", "a")
	pathB := filepath.Join("path", "b")
	pathC := filepath.Join("path", "c")
	result := appendPathList(pathA+sep+pathB+sep+pathC, pathB)
	assert.Equal(t, pathA+sep+pathB+sep+pathC, result)
}

func TestOverlayIntegrationEnvironment_KubeconfigGoesFirst(t *testing.T) {
	sep := string(os.PathListSeparator)
	inherited := filepath.Join("home", "user", ".kube", "config")
	atmosPath := filepath.Join("xdg", "atmos", "kube", "config")

	for _, key := range []string{"KUBECONFIG", "KUBE_CONFIG_PATH"} {
		base := map[string]string{key: inherited, "AWS_PROFILE": "base"}
		result := overlayIntegrationEnvironment(base, map[string]string{key: atmosPath, "AWS_PROFILE": "integration"})

		// The integration's kubeconfig is first, so its current context is selected.
		// The inherited path is kept after it.
		assert.Equal(t, atmosPath+sep+inherited, result[key], "key %q", key)
		// Other keys keep last-write-wins.
		assert.Equal(t, "integration", result["AWS_PROFILE"])
	}
}

func TestOverlayIntegrationEnvironment_NoInheritedKubeconfig(t *testing.T) {
	atmosPath := filepath.Join("xdg", "atmos", "kube", "config")

	// Nothing inherited: the integration's path is the only entry.
	result := overlayIntegrationEnvironment(nil, map[string]string{"KUBECONFIG": atmosPath})
	assert.Equal(t, atmosPath, result["KUBECONFIG"])

	// No integration variables: the base is returned unchanged.
	base := map[string]string{"KUBECONFIG": "inherited"}
	assert.Equal(t, map[string]string{"KUBECONFIG": "inherited"}, overlayIntegrationEnvironment(base, nil))
}

func TestOverlayIntegrationEnvironment_KeepsIntegrationOrder(t *testing.T) {
	sep := string(os.PathListSeparator)
	inherited := filepath.Join("home", "user", ".kube", "config")
	first := filepath.Join("xdg", "atmos", "kube", "first")
	second := filepath.Join("xdg", "atmos", "kube", "second")

	// Two integrations are collected in configuration order, then placed ahead of
	// the inherited path as a group.
	var collected map[string]string
	collected = composeEnvironmentVariables(collected, map[string]string{"KUBECONFIG": first})
	collected = composeEnvironmentVariables(collected, map[string]string{"KUBECONFIG": second})
	result := overlayIntegrationEnvironment(map[string]string{"KUBECONFIG": inherited}, collected)

	assert.Equal(t, first+sep+second+sep+inherited, result["KUBECONFIG"])
}

func TestPrependPathList(t *testing.T) {
	sep := string(os.PathListSeparator)
	assert.Equal(t, "a", prependPathList("", "a"))
	assert.Equal(t, "a", prependPathList("a", ""))
	assert.Equal(t, "b"+sep+"a", prependPathList("a", "b"))
	assert.Equal(t, "a"+sep+"b", prependPathList("a"+sep+"b", "a"), "already first: unchanged")
	assert.Equal(t, "b"+sep+"a"+sep+"c", prependPathList("a"+sep+"b"+sep+"c", "b"), "moved to the front, listed once")
	assert.Equal(t, "x"+sep+"y"+sep+"a", prependPathList("a"+sep+"y", "x"+sep+"y"), "a list keeps its own order")
	assert.Equal(t, "b"+sep+"a", prependPathList("a"+sep, "b"), "empty entries are dropped")
}

// The environment `atmos auth exec` and `atmos auth shell` prepare starts from the shell's
// variables merged with the `env` section of atmos.yaml. When both set KUBECONFIG, the
// atmos.yaml value is the inherited one: the integration's path goes ahead of it and the
// shell's own paths are not in the list.
func TestOverlayIntegrationEnvironment_GlobalKubeconfigReplacesShellKubeconfig(t *testing.T) {
	shellPath := filepath.Join("home", "user", ".kube", "config")
	globalPath := filepath.Join("repo", "kube", "config")
	atmosPath := filepath.Join("xdg", "atmos", "kube", "config")

	base := environListToMap(envpkg.MergeGlobalEnv(
		[]string{"KUBECONFIG=" + shellPath},
		map[string]string{"KUBECONFIG": globalPath},
	))
	result := overlayIntegrationEnvironment(base, map[string]string{"KUBECONFIG": atmosPath})

	assert.Equal(t, atmosPath+sep+globalPath, result["KUBECONFIG"])
	assert.NotContains(t, result["KUBECONFIG"], shellPath)
}

// With only the shell setting KUBECONFIG, the shell's paths are the inherited ones and stay.
func TestOverlayIntegrationEnvironment_ShellKubeconfigKeptWithoutGlobal(t *testing.T) {
	shellPath := filepath.Join("home", "user", ".kube", "config")
	atmosPath := filepath.Join("xdg", "atmos", "kube", "config")

	base := environListToMap(envpkg.MergeGlobalEnv(
		[]string{"KUBECONFIG=" + shellPath},
		map[string]string{"AWS_REGION": "us-east-2"},
	))
	result := overlayIntegrationEnvironment(base, map[string]string{"KUBECONFIG": atmosPath})

	assert.Equal(t, atmosPath+sep+shellPath, result["KUBECONFIG"])
}
