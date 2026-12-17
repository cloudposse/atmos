package auth

import (
	"context"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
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
