package kube

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd"
)

// TestSharedContext_TwoIdentitiesSameClusterRepointTheContext pins the defined
// contract the kubeconfig docs describe: two identities that write the same
// cluster to the same file without an alias share one context name, and the
// context points at the user of the identity provisioned most recently. So
// `--context` cannot select the earlier identity; a distinct alias (or a
// separate file) per identity keeps them apart.
func TestSharedContext_TwoIdentitiesSameClusterRepointTheContext(t *testing.T) {
	const clusterID = "arn:aws:eks:us-east-2:111111111111:cluster/shared"

	infoFor := func(identity string) *ClusterInfo {
		info := namedClusterInfo("shared", "https://shared.eks.amazonaws.com", clusterID, "us-east-2")
		info.Identity = identity
		return info
	}
	admin, reader := infoFor("admin"), infoFor("reader")
	require.NotEqual(t, UserName(admin), UserName(reader), "each identity must get its own user")

	t.Run("default context name is shared and follows the latest write", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "kubeconfig")
		mgr, err := NewKubeconfigManager(path, "")
		require.NoError(t, err)

		_, err = mgr.WriteClusterConfig(admin, "", "merge")
		require.NoError(t, err)
		loaded, err := clientcmd.LoadFromFile(path)
		require.NoError(t, err)
		require.Contains(t, loaded.Contexts, clusterID)
		require.Equal(t, UserName(admin), loaded.Contexts[clusterID].AuthInfo)

		_, err = mgr.WriteClusterConfig(reader, "", "merge")
		require.NoError(t, err)
		loaded, err = clientcmd.LoadFromFile(path)
		require.NoError(t, err)

		require.Len(t, loaded.Contexts, 1, "both identities write the one default context name")
		assert.Equal(t, UserName(reader), loaded.Contexts[clusterID].AuthInfo,
			"the shared context points at the identity provisioned most recently")
	})

	t.Run("a distinct alias per identity keeps both contexts selectable", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "kubeconfig")
		mgr, err := NewKubeconfigManager(path, "")
		require.NoError(t, err)

		_, err = mgr.WriteClusterConfig(admin, "shared-admin", "merge")
		require.NoError(t, err)
		_, err = mgr.WriteClusterConfig(reader, "shared-reader", "merge")
		require.NoError(t, err)

		loaded, err := clientcmd.LoadFromFile(path)
		require.NoError(t, err)
		require.Contains(t, loaded.Contexts, "shared-admin")
		require.Contains(t, loaded.Contexts, "shared-reader")
		assert.Equal(t, UserName(admin), loaded.Contexts["shared-admin"].AuthInfo)
		assert.Equal(t, UserName(reader), loaded.Contexts["shared-reader"].AuthInfo)
	})
}

// TestSharedContext_MissingFirstKubeconfigFallsThrough is a prerequisite check
// for the documented KUBECONFIG order: Kubernetes clients skip a listed file
// that does not exist and take the current context from the next file. With the
// integration's file listed first, deleting it therefore hands the current
// context to the inherited file without an error.
func TestSharedContext_MissingFirstKubeconfigFallsThrough(t *testing.T) {
	dir := t.TempDir()
	integrationPath := filepath.Join(dir, "integration")
	inheritedPath := filepath.Join(dir, "inherited")

	integration, err := NewKubeconfigManager(integrationPath, "")
	require.NoError(t, err)
	_, err = integration.WriteClusterConfig(
		namedClusterInfo("selected", "https://selected.eks.amazonaws.com", "arn:aws:eks:us-east-2:111111111111:cluster/selected", "us-east-2"),
		"selected", "merge",
	)
	require.NoError(t, err)

	inherited, err := NewKubeconfigManager(inheritedPath, "")
	require.NoError(t, err)
	_, err = inherited.WriteClusterConfig(
		namedClusterInfo("other", "https://other.eks.amazonaws.com", "arn:aws:eks:us-west-2:222222222222:cluster/other", "us-west-2"),
		"other", "merge",
	)
	require.NoError(t, err)

	currentContext := func() string {
		rules := &clientcmd.ClientConfigLoadingRules{Precedence: []string{integrationPath, inheritedPath}}
		merged, loadErr := rules.Load()
		require.NoError(t, loadErr)
		return merged.CurrentContext
	}

	require.Equal(t, "selected", currentContext(), "the integration's file is first, so its context is current")

	require.NoError(t, os.Remove(integrationPath))
	assert.Equal(t, "other", currentContext(), "a missing first file is skipped without an error")
}
