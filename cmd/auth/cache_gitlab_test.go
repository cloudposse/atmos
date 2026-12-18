package auth

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	authpkg "github.com/cloudposse/atmos/pkg/auth"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/credentialprocess"
	"github.com/cloudposse/atmos/pkg/auth/types"
)

// TestGitLabCachedCredentialConsumers verifies that consumers of the passive cache
// cannot skip the current token by finding a previous job's unexpired AWS session.
func TestGitLabCachedCredentialConsumers(t *testing.T) {
	for _, consumer := range []string{"env login", "env without login", "credential process", "whoami", "integration environment"} {
		for _, missingToken := range []bool{false, true} {
			name := consumer + "/current token"
			if missingToken {
				name = consumer + "/missing token"
			}
			t.Run(name, func(t *testing.T) {
				files, actions := setupGitLabExecFixture(t, false)
				require.NoError(t, awsCloud.SetupFiles("gitlab", "runner", &types.AWSCredentials{
					AccessKeyID: "previous-job-key", SecretAccessKey: "synthetic-secret", SessionToken: "previous-session",
					Region: "eu-west-1", Expiration: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
				}, "", files.GetRealm()))
				if missingToken {
					t.Setenv("ATMOS_OIDC_TOKEN", "")
				}
				cmd := newIdentityFlowTestCmd(t)
				cmd.SetContext(t.Context())
				envParser.RegisterFlags(cmd)
				args := []string{"--identity=runner", "--login"}
				switch consumer {
				case "credential process":
					args = []string{"--identity=runner", "--format=credential-process"}
				case "env without login":
					args = []string{"--identity=runner"}
				}
				require.NoError(t, cmd.ParseFlags(args))
				var err error
				switch consumer {
				case "env login", "env without login", "credential process":
					err = executeAuthEnvCommand(cmd, nil)
				default:
					_, manager, setupErr := loadAuthManagerForEnv(cmd, viper.GetViper())
					require.NoError(t, setupErr)
					if consumer == "whoami" {
						_, err = manager.Whoami(context.Background(), "runner")
					} else {
						_, err = manager.EnsureIdentityEnvironment(context.Background(), "runner")
					}
				}
				switch {
				case consumer == "env without login":
					require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
					assert.Empty(t, actions(), "passive export must not authenticate or expose a previous session")
				case missingToken:
					require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
					assert.Empty(t, actions())
				default:
					require.NoError(t, err)
					assert.Equal(t, []string{"AssumeRoleWithWebIdentity"}, actions())
				}
			})
		}
	}
}

// Returning a credential document must not authorize passive export of a shared profile.
func TestGitLabCredentialProcessKeepsProfilesPrivate(t *testing.T) {
	t.Setenv(authpkg.AuthExecCredentialFilesBasePathEnv, "")
	files, actions := setupGitLabExecFixture(t, false)
	cmd := newIdentityFlowTestCmd(t)
	_, manager, err := loadAuthManagerForEnv(cmd, viper.GetViper())
	require.NoError(t, err)

	doc, err := credentialprocess.Produce(t.Context(), manager, "production")
	require.NoError(t, err)
	require.True(t, json.Valid(doc))
	assert.Equal(t, []string{"AssumeRoleWithWebIdentity", "AssumeRole"}, actions())
	_, err = manager.GetEnvironmentVariables("production")
	assert.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	assertGitLabExecSharedProfilesPreserved(t, files)
}

// TestGitLabEnvLoginPinsEachExport verifies that a later job cannot replace a prior export.
func TestGitLabEnvLoginPinsEachExport(t *testing.T) {
	files, actions := setupGitLabExecFixture(t, false)
	export := func() map[string]string {
		t.Helper()
		cmd := newIdentityFlowTestCmd(t)
		cmd.SetContext(t.Context())
		envParser.RegisterFlags(cmd)
		output := filepath.Join(t.TempDir(), "export.json")
		require.NoError(t, cmd.ParseFlags([]string{"--identity=runner", "--login", "--format=json", "--output-file=" + output}))
		require.NoError(t, executeAuthEnvCommand(cmd, nil))
		data, err := os.ReadFile(output)
		require.NoError(t, err)
		var env map[string]string
		require.NoError(t, json.Unmarshal(data, &env))
		return env
	}
	t.Setenv(authpkg.AuthExecCredentialFilesBasePathEnv, "")
	first := export()
	second := export()
	for _, key := range []string{"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		require.FileExists(t, first[key])
		require.FileExists(t, second[key])
		assert.NotEqual(t, first[key], second[key])
	}
	// A nested export belongs to the enclosing scope and disappears with it.
	parent := t.TempDir()
	t.Setenv(authpkg.AuthExecCredentialFilesBasePathEnv, parent)
	nested := export()
	for _, key := range []string{"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		rel, err := filepath.Rel(parent, nested[key])
		require.NoError(t, err)
		require.True(t, filepath.IsLocal(rel))
		require.FileExists(t, nested[key])
	}
	require.NoError(t, cleanupAuthCredentialScope(&authExecContext{credentialDir: parent}))
	assert.NoFileExists(t, nested["AWS_SHARED_CREDENTIALS_FILE"])
	assert.FileExists(t, first["AWS_SHARED_CREDENTIALS_FILE"])
	assert.FileExists(t, second["AWS_SHARED_CREDENTIALS_FILE"])
	assert.Equal(t, []string{"AssumeRoleWithWebIdentity", "AssumeRoleWithWebIdentity", "AssumeRoleWithWebIdentity"}, actions())
	assertGitLabExecSharedProfilesPreserved(t, files)
}

func TestGitLabEnvLoginCleansUpFailedExport(t *testing.T) {
	t.Setenv(authpkg.AuthExecCredentialFilesBasePathEnv, "")
	_, actions := setupGitLabExecFixture(t, false)
	cmd := newIdentityFlowTestCmd(t)
	cmd.SetContext(t.Context())
	envParser.RegisterFlags(cmd)
	require.NoError(t, cmd.ParseFlags([]string{"--identity=runner", "--login", "--output-file=" + t.TempDir()}))
	require.Error(t, executeAuthEnvCommand(cmd, nil))
	require.Equal(t, []string{"AssumeRoleWithWebIdentity"}, actions())
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), "atmos-auth-env-*"))
	require.NoError(t, err)
	assert.Empty(t, dirs)
}
