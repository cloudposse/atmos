package eks

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecuteEKSUpdateKubeconfigViaIntegration_RejectsOtherKinds covers
// `update-kubeconfig --integration <name>` without --dry-run: only an aws/eks
// integration may run, so naming an aws/ecr integration (or one that is not
// configured) fails before anything is authenticated or executed.
func TestExecuteEKSUpdateKubeconfigViaIntegration_RejectsOtherKinds(t *testing.T) {
	tests := []struct {
		name        string
		integration string
		wantErr     error
	}{
		{name: "aws/ecr integration", integration: "prod/ecr", wantErr: errUtils.ErrIntegrationWrongKind},
		{name: "unknown integration", integration: "missing", wantErr: errUtils.ErrIntegrationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreEKSSeams(t)
			initCliConfig = okEKSInitConfig
			fake := &fakeEKSAuthManager{}
			newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
				return fake, nil
			}

			err := executeEKSUpdateKubeconfigViaIntegration(tt.integration, "", "")

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, fake.gotName, "the integration must not be executed")
		})
	}

	t.Run("aws/eks integration runs", func(t *testing.T) {
		restoreEKSSeams(t)
		initCliConfig = okEKSInitConfig
		fake := &fakeEKSAuthManager{}
		newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
			return fake, nil
		}

		require.NoError(t, executeEKSUpdateKubeconfigViaIntegration("prod/eks", "", ""))
		assert.Equal(t, "prod/eks", fake.gotName)
	})
}

// TestUpdateKubeconfig_DirectPathHonorsKubeconfigEnv covers the direct
// `--identity --name` path: the ATMOS_KUBECONFIG environment variable bound to
// --kubeconfig selects the file written when the flag is not passed.
func TestUpdateKubeconfig_DirectPathHonorsKubeconfigEnv(t *testing.T) {
	restoreEKSSeams(t)
	serveDryRunEKS(t)
	initCliConfig = okEKSInitConfig
	fake, _ := newDryRunAuthManager(t, dryRunWhoami())
	newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		return fake, nil
	}
	isolateKubeconfigFlag(t)
	envPath := filepath.Join(t.TempDir(), "kube", "from-env")
	t.Setenv("ATMOS_KUBECONFIG", envPath)
	setUpdateKubeconfigFlags(t, map[string]string{"identity": "foo", "name": "bar", "region": "eu-central-1"})

	require.NoError(t, updateKubeconfigCmd.RunE(updateKubeconfigCmd, nil))

	assert.FileExists(t, envPath, "the kubeconfig is written to the ATMOS_KUBECONFIG path")
}

// TestUpdateKubeconfig_DirectPathFlagBeatsKubeconfigEnv is the precedence
// check: an explicit --kubeconfig wins over ATMOS_KUBECONFIG.
func TestUpdateKubeconfig_DirectPathFlagBeatsKubeconfigEnv(t *testing.T) {
	restoreEKSSeams(t)
	serveDryRunEKS(t)
	initCliConfig = okEKSInitConfig
	fake, _ := newDryRunAuthManager(t, dryRunWhoami())
	newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		return fake, nil
	}
	isolateKubeconfigFlag(t)
	dir := t.TempDir()
	envPath := filepath.Join(dir, "from-env")
	flagPath := filepath.Join(dir, "from-flag")
	t.Setenv("ATMOS_KUBECONFIG", envPath)
	setUpdateKubeconfigFlags(t, map[string]string{"identity": "foo", "name": "bar", "region": "eu-central-1", "kubeconfig": flagPath})

	require.NoError(t, updateKubeconfigCmd.RunE(updateKubeconfigCmd, nil))

	assert.FileExists(t, flagPath)
	assert.NoFileExists(t, envPath)
}

// isolateKubeconfigFlag keeps a failure from writing to the real default
// kubeconfig (the XDG config directories point at a temp directory) and clears
// the --kubeconfig flag, which earlier tests on the shared command may leave
// marked as changed, so the environment binding is what this test exercises.
func isolateKubeconfigFlag(t *testing.T) {
	t.Helper()
	xdgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgHome)
	t.Setenv("ATMOS_XDG_CONFIG_HOME", xdgHome)
	flag := updateKubeconfigCmd.Flags().Lookup("kubeconfig")
	require.NotNil(t, flag)
	require.NoError(t, flag.Value.Set(""))
	flag.Changed = false
}
