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

// The component auth path decodes the auth section from its map form, which cannot carry the
// edition pin. The hook restores the pin from the project configuration, so a project pinned
// before the transition keeps the inherited KUBECONFIG first.
func TestComponentAuthConfigFromStack_KeepsEditionPin(t *testing.T) {
	sep := string(os.PathListSeparator)
	inherited := filepath.Join("home", "user", ".kube", "config")

	tests := []struct {
		pin            string
		inheritedFirst bool
	}{
		{pin: "2026-12-07", inheritedFirst: true},
		{pin: "2026-12-08", inheritedFirst: false},
		{pin: "", inheritedFirst: false},
	}
	for _, tt := range tests {
		t.Run("pin="+tt.pin, func(t *testing.T) {
			source, alpha, zulu := kubeconfigOrderManager(t, tt.pin)

			// The same map round trip the stack processor applies to the merged auth config.
			section, err := AuthConfigToMap(source.config)
			require.NoError(t, err)
			require.NotContains(t, section, "edition")
			require.NotContains(t, section, "Edition")

			// Prerequisite: a plain decode loses the pin, which is the loss the hook repairs.
			stackInfo := &schema.ConfigAndStacksInfo{ComponentAuthSection: section}
			plain, err := decodeAuthConfigFromStack(stackInfo)
			require.NoError(t, err)
			require.Empty(t, plain.Edition)

			authConfig, err := componentAuthConfigFromStack(&schema.AtmosConfiguration{Edition: tt.pin}, stackInfo)
			require.NoError(t, err)
			assert.Equal(t, tt.pin, authConfig.Edition)

			m := &manager{config: &authConfig}
			env, err := m.composeIntegrationEnvironment("dev", map[string]string{"KUBECONFIG": inherited})
			require.NoError(t, err)
			want := alpha + sep + zulu + sep + inherited
			if tt.inheritedFirst {
				want = inherited + sep + alpha + sep + zulu
			}
			assert.Equal(t, want, env["KUBECONFIG"])
		})
	}
}

// An undecodable section is still reported, and a nil argument leaves the config untouched.
func TestRestoreComponentAuthMetadata(t *testing.T) {
	_, err := componentAuthConfigFromStack(
		&schema.AtmosConfiguration{Edition: "2026-12-07"},
		&schema.ConfigAndStacksInfo{ComponentAuthSection: map[string]any{"identities": "bad"}},
	)
	require.Error(t, err)

	authConfig := schema.AuthConfig{Edition: "2026-11"}
	RestoreComponentAuthMetadata(&authConfig, nil)
	assert.Equal(t, "2026-11", authConfig.Edition)
	RestoreComponentAuthMetadata(nil, &schema.AtmosConfiguration{Edition: "2026-12-07"})

	RestoreComponentAuthMetadata(&authConfig, &schema.AtmosConfiguration{Edition: "2026-12-07"})
	assert.Equal(t, "2026-12-07", authConfig.Edition)
}
