package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// TestCustomCommand_IdentityFlagNoOptDefVal verifies custom commands register --identity via
// the shared flags.WithIdentityFlag() builder, so a bare --identity (no value) is legal and
// carries the interactive-selection sentinel instead of failing with "flag needs an argument".
func TestCustomCommand_IdentityFlagNoOptDefVal(t *testing.T) {
	testDir := "../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	_ = NewTestKit(t)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	atmosConfig.Commands = []schema.Command{
		{
			Name:  "ci-build",
			Steps: schema.Tasks{{Type: "shell", Command: "true"}},
		},
	}

	err = processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd)
	require.NoError(t, err)

	buildCmd := findSubcommand(RootCmd, "ci-build")
	require.NotNil(t, buildCmd, "ci-build command should be registered")

	identityFlag := buildCmd.PersistentFlags().Lookup(customCommandKeyIdentity)
	require.NotNil(t, identityFlag, "identity flag should be registered on custom command")
	assert.Equal(t, cfg.IdentityFlagSelectValue, identityFlag.NoOptDefVal,
		"bare --identity must carry the select sentinel, matching every other Atmos command")
	assert.Equal(t, "i", identityFlag.Shorthand, "identity flag should support the -i shorthand like other commands")
}

// TestPrepareCustomCommandAuth_SelectValue verifies that passing the interactive-selection
// sentinel (produced by a bare --identity) resolves to a concrete identity via
// GetDefaultIdentity(forceSelect=true) before the cache check and Authenticate call, instead of
// being passed through literally (which would fail with ErrIdentityNotFound).
func TestPrepareCustomCommandAuth_SelectValue(t *testing.T) {
	ctrl := gomock.NewController(t)
	mgr := types.NewMockAuthManager(ctrl)

	mgr.EXPECT().GetDefaultIdentity(true).Return("resolved-identity", nil)
	mgr.EXPECT().GetCachedCredentials(gomock.Any(), "resolved-identity").
		Return(nil, assert.AnError)
	mgr.EXPECT().Authenticate(gomock.Any(), "resolved-identity").
		Return(&types.WhoamiInfo{Credentials: &types.AWSCredentials{}}, nil)

	orig := newCustomCommandAuthManagerFn
	newCustomCommandAuthManagerFn = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		return mgr, nil
	}
	t.Cleanup(func() { newCustomCommandAuthManagerFn = orig })

	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{Identities: map[string]schema.Identity{"resolved-identity": {Kind: "aws/user"}}},
	}

	result, resolvedIdentity, err := prepareCustomCommandAuth(atmosConfig, cfg.IdentityFlagSelectValue, "ci-build", true)
	require.NoError(t, err)

	require.NotNil(t, result)
	assert.Same(t, mgr, result)
	assert.Equal(t, "resolved-identity", resolvedIdentity,
		"caller must receive the resolved identity, not the select sentinel, for use in "+
			"PrepareShellEnvironment/ExecuteCustomCommandControlStep")
}

func TestPrepareCustomCommandAuth_DisabledIdentity(t *testing.T) {
	previous := newCustomCommandAuthManagerFn
	newCustomCommandAuthManagerFn = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		t.Fatal("disabled identity must not initialize authentication")
		return nil, nil
	}
	t.Cleanup(func() { newCustomCommandAuthManagerFn = previous })
	manager, identity, err := prepareCustomCommandAuth(&schema.AtmosConfiguration{}, cfg.IdentityFlagDisabledValue, "deploy", true)
	require.NoError(t, err)
	assert.Nil(t, manager)
	assert.Empty(t, identity, "a disabled identity must not be forwarded to control-step children")
}

func TestCustomCommandCachedCredentialDenialReportsToDependencySink(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "credentials.yaml"), []byte(`apiVersion: atmos/v1
kind: Policy
metadata: {name: cached}
spec:
  policies:
    deny-identity:
      on: credentials
      action: deny
      rule: "true"
`), 0o600))
	t.Setenv("ATMOS_POLICY_DIR", dir)
	restore, err := admission.BeginInvocation()
	require.NoError(t, err)
	t.Cleanup(restore)
	denial := guard.Credentials(t.Context(), &guard.CredentialsInput{Delivery: guard.CredentialIdentityDelivery})
	require.ErrorIs(t, denial, errUtils.ErrPolicyDenied)
	require.True(t, guard.IsCredentialPolicyFailure(denial))

	mgr := types.NewMockAuthManager(gomock.NewController(t))
	mgr.EXPECT().GetCachedCredentials(gomock.Any(), "operator").Return(nil, denial)
	previous := newCustomCommandAuthManagerFn
	newCustomCommandAuthManagerFn = func(*schema.AuthConfig, types.CredentialStore, types.Validator, *schema.ConfigAndStacksInfo, string) (types.AuthManager, error) {
		return mgr, nil
	}
	t.Cleanup(func() { newCustomCommandAuthManagerFn = previous })

	config := &schema.Command{Name: "cached-denial", Identity: "operator", Steps: schema.Tasks{{Type: "shell", Command: "true"}}}
	command := &cobra.Command{Use: config.Name, Annotations: map[string]string{}}
	command.SetContext(dependencyContext(t).Context())
	executeCustomCommand(schema.AtmosConfiguration{BasePath: dir}, command, nil, &cobra.Command{Use: "atmos"}, config)
	require.ErrorIs(t, adapters.DependencyError(command), errUtils.ErrPolicyDenied)
}
