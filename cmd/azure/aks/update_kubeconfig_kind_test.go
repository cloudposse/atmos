package aks

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	azureCloud "github.com/cloudposse/atmos/pkg/auth/cloud/azure"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecuteAKSUpdateKubeconfigViaIntegration_RejectsOtherKinds covers
// `update-kubeconfig --integration <name>`: only an azure/aks integration may
// run, so naming an azure/acr integration (or one that is not configured) fails
// before anything is authenticated or executed.
func TestExecuteAKSUpdateKubeconfigViaIntegration_RejectsOtherKinds(t *testing.T) {
	tests := []struct {
		name        string
		integration string
		wantErr     error
	}{
		{name: "azure/acr integration", integration: "dev/acr", wantErr: errUtils.ErrIntegrationWrongKind},
		{name: "unknown integration", integration: "missing", wantErr: errUtils.ErrIntegrationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreSeams(t)
			initCliConfig = okInitConfig
			fake := &fakeAuthManager{}
			newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
				return fake, nil
			}

			err := executeAKSUpdateKubeconfigViaIntegration(tt.integration, "", "")

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, fake.gotName, "the integration must not be executed")
		})
	}
}

// TestUpdateKubeconfigCmd_RunE_DirectBranchHonorsKubeconfigEnv covers the
// direct `--cluster-name --resource-group --identity` path: the
// ATMOS_KUBECONFIG environment variable bound to --kubeconfig selects the file
// written when the flag is not passed.
func TestUpdateKubeconfigCmd_RunE_DirectBranchHonorsKubeconfigEnv(t *testing.T) {
	restoreSeams(t)
	initCliConfig = okInitConfig
	newAuthManager = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		return &fakeAuthManager{whoami: &types.WhoamiInfo{
			Credentials: &types.AzureCredentials{SubscriptionID: "sub-x"},
		}}, nil
	}
	newAKSClient = func(context.Context, types.ICredentials, string) (azureCloud.AKSClient, error) {
		return nil, nil
	}
	describeCluster = func(_ context.Context, _ azureCloud.AKSClient, sub, rg, name string) (*azureCloud.AKSClusterInfo, error) {
		return &azureCloud.AKSClusterInfo{
			Name:                     name,
			ResourceGroup:            rg,
			SubscriptionID:           sub,
			ID:                       "/subscriptions/" + sub + "/resourceGroups/" + rg + "/providers/Microsoft.ContainerService/managedClusters/" + name,
			Endpoint:                 "https://aks.example.test:443",
			CertificateAuthorityData: base64.StdEncoding.EncodeToString([]byte("test-ca")),
		}, nil
	}
	isolateKubeconfigFlag(t)
	envPath := filepath.Join(t.TempDir(), "kube", "from-env")
	t.Setenv("ATMOS_KUBECONFIG", envPath)
	setFlag(t, "cluster-name", "aks-dev")
	setFlag(t, "resource-group", "rg-aks-cus")
	setFlag(t, "identity", "dev")

	require.NoError(t, updateKubeconfigCmd.RunE(updateKubeconfigCmd, []string{}))

	assert.FileExists(t, envPath, "the kubeconfig is written to the ATMOS_KUBECONFIG path")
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
