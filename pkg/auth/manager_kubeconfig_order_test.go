package auth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/cloudposse/atmos/pkg/auth/integrations/aws" // Registers aws/eks.
	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels: a rename of these fields fails the build here.
var (
	_ = schema.AuthConfig{Edition: "2026"}
	_ = schema.KubeconfigSettings{Path: "config"}
)

// kubeconfigOrderManager returns a manager whose `dev` identity has two EKS integrations with
// separate kubeconfig files. The integration names are chosen so that map iteration and name
// order can differ.
func kubeconfigOrderManager(t *testing.T, pin string) (m *manager, alpha, zulu string) {
	t.Helper()

	dir := t.TempDir()
	alpha = filepath.Join(dir, "alpha", "config")
	zulu = filepath.Join(dir, "zulu", "config")
	eks := func(name, path string) schema.Integration {
		return schema.Integration{
			Kind: "aws/eks",
			Via:  &schema.IntegrationVia{Identity: "dev"},
			Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{
				Name: name, Region: "us-east-2", Kubeconfig: &schema.KubeconfigSettings{Path: path},
			}},
		}
	}

	return &manager{config: &schema.AuthConfig{
		Edition: pin,
		Integrations: map[string]schema.Integration{
			"zulu-eks":  eks("zulu", zulu),
			"alpha-eks": eks("alpha", alpha),
		},
	}}, alpha, zulu
}

// The manager entry point puts the integrations' kubeconfig files ahead of an inherited one, in
// integration name order, for unpinned projects and for pins on or after the transition.
func TestComposeIntegrationEnvironment_KubeconfigFirstFromTransition(t *testing.T) {
	sep := string(os.PathListSeparator)
	inherited := filepath.Join("home", "user", ".kube", "config")

	for _, pin := range []string{"", "2026-12-08", "2026-12", "2027"} {
		t.Run("pin="+pin, func(t *testing.T) {
			m, alpha, zulu := kubeconfigOrderManager(t, pin)

			// Map iteration is random: repeat so an unsorted collection would be caught.
			for range 20 {
				env, err := m.composeIntegrationEnvironment("dev", map[string]string{"KUBECONFIG": inherited, "KEEP": "1"})
				require.NoError(t, err)
				assert.Equal(t, alpha+sep+zulu+sep+inherited, env["KUBECONFIG"])
				assert.Equal(t, alpha+sep+zulu, env["KUBE_CONFIG_PATH"])
				assert.Equal(t, "1", env["KEEP"])
			}
		})
	}
}

// Projects pinned before the transition keep the earlier order: the inherited KUBECONFIG stays
// first and the integrations' files follow it.
func TestComposeIntegrationEnvironment_InheritedFirstBeforeTransition(t *testing.T) {
	sep := string(os.PathListSeparator)
	inherited := filepath.Join("home", "user", ".kube", "config")

	for _, pin := range []string{"2026-12-07", "2026-11", "2025"} {
		t.Run("pin="+pin, func(t *testing.T) {
			m, alpha, zulu := kubeconfigOrderManager(t, pin)

			for range 20 {
				env, err := m.composeIntegrationEnvironment("dev", map[string]string{"KUBECONFIG": inherited})
				require.NoError(t, err)
				assert.Equal(t, inherited+sep+alpha+sep+zulu, env["KUBECONFIG"])
				assert.Equal(t, alpha+sep+zulu, env["KUBE_CONFIG_PATH"])
			}
		})
	}
}

// An invalid pin is reported, not silently resolved to either order.
func TestComposeIntegrationEnvironment_InvalidPin(t *testing.T) {
	m, _, _ := kubeconfigOrderManager(t, "not-a-date")

	_, err := m.composeIntegrationEnvironment("dev", map[string]string{})
	require.Error(t, err)
	assert.ErrorIs(t, err, edition.ErrInvalidEdition)
}

// An identity without integrations does not consult the pin at all.
func TestComposeIntegrationEnvironment_NoIntegrationsIgnoresPin(t *testing.T) {
	m, _, _ := kubeconfigOrderManager(t, "not-a-date")

	env, err := m.composeIntegrationEnvironment("other", map[string]string{"KUBECONFIG": "inherited"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"KUBECONFIG": "inherited"}, env)
}

// The linked integrations come back in name order on every call.
func TestFindIntegrationsForIdentity_Sorted(t *testing.T) {
	m, _, _ := kubeconfigOrderManager(t, "")

	for range 20 {
		assert.Equal(t, []string{"alpha-eks", "zulu-eks"}, m.findIntegrationsForIdentity("dev", false))
	}
}
