package auth

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	authpkg "github.com/cloudposse/atmos/pkg/auth"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/signals"
)

// TestAuthShellGitLabCredentialScope exercises the shell entrypoint with old shared
// credentials present, including missing tokens, nested scopes and launch failures.
func TestAuthShellGitLabCredentialScope(t *testing.T) {
	for _, tc := range []struct {
		name         string
		target       string
		exitCode     int
		missingToken bool
		missingShell bool
		inherited    bool
		interrupt    bool
		failChain    bool
	}{
		{name: "fresh direct role", target: "runner"},
		{name: "fresh chained role", target: "production"},
		{name: "chained role failure", target: "production", failChain: true},
		{name: "child failure", target: "runner", exitCode: 7},
		{name: "missing token with cached session", target: "runner", missingToken: true},
		{name: "missing shell", target: "runner", missingShell: true},
		{name: "interrupted authentication", target: "runner", interrupt: true},
		{name: "enclosing invocation", target: "runner", inherited: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, actions := setupGitLabExecFixture(t, tc.failChain, func() error {
				if tc.interrupt {
					assert.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
				}
				return nil
			})
			require.NoError(t, awsCloud.SetupFiles("gitlab", tc.target, &types.AWSCredentials{
				AccessKeyID: "previous-job-key", SecretAccessKey: "synthetic-secret", SessionToken: "previous-job-session",
				Region: "eu-west-1", Expiration: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			}, "", files.GetRealm()))
			require.NoError(t, os.MkdirAll("stacks", 0o700))
			config, err := os.OpenFile("atmos.yaml", os.O_APPEND|os.O_WRONLY, 0)
			require.NoError(t, err)
			_, err = config.WriteString("\nenv:\n  AWS_SHARED_CREDENTIALS_FILE: unrelated-profile\n  AWS_PROFILE: unrelated\n  AWS_ACCESS_KEY_ID: synthetic-unrelated\n")
			require.NoError(t, err)
			require.NoError(t, config.Close())
			beforeCredentials, err := os.ReadFile(files.GetCredentialsPath("gitlab"))
			require.NoError(t, err)
			beforeConfig, err := os.ReadFile(files.GetConfigPath("gitlab"))
			require.NoError(t, err)
			if tc.missingToken {
				t.Setenv("ATMOS_OIDC_TOKEN", "")
			}
			if tc.inherited {
				parentDir := t.TempDir()
				t.Setenv(authpkg.AuthExecCredentialFilesBasePathEnv, parentDir)
				sentinel := filepath.Join(parentDir, "parent")
				require.NoError(t, os.WriteFile(sentinel, []byte("synthetic"), 0o600))
				t.Cleanup(func() { assert.FileExists(t, sentinel) })
			}
			binary, err := os.Executable()
			require.NoError(t, err)
			if tc.missingShell {
				binary = filepath.Join(t.TempDir(), "missing-shell")
			}
			t.Setenv("ATMOS_TEST_GITLAB_EXEC_CHILD", "1")
			t.Setenv("ATMOS_TEST_GITLAB_EXEC_TARGET", tc.target)
			t.Setenv("ATMOS_TEST_GITLAB_EXEC_EXIT_CODE", strconv.Itoa(tc.exitCode))
			cmd := newIdentityFlowTestCmd(t)
			shellParser.RegisterFlags(cmd)
			require.NoError(t, cmd.ParseFlags([]string{
				"--identity=" + tc.target, "--shell=" + binary,
				"--", "-test.run=^TestGitLabExecChildProcess$",
			}))

			err = executeAuthShellCommand(cmd, nil)

			switch {
			case tc.interrupt:
				require.Error(t, err)
				assert.Equal(t, 143, errUtils.GetExitCode(err))
				assert.Equal(t, []string{"AssumeRoleWithWebIdentity"}, actions())
			case tc.missingToken:
				require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
				assert.Empty(t, actions(), "a missing current job token must fail before STS")
			case tc.missingShell:
				require.Error(t, err)
			case tc.failChain:
				require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
				assert.Equal(t, []string{"AssumeRoleWithWebIdentity", "AssumeRole"}, actions())
			default:
				assert.Equal(t, tc.exitCode, errUtils.GetExitCode(err))
				if tc.exitCode == 0 {
					require.NoError(t, err)
				}
				assert.NotEmpty(t, actions(), "the previous job's cached session must not bypass STS")
			}
			stored, err := awsCloud.LoadINIFile(files.GetCredentialsPath("gitlab"))
			require.NoError(t, err)
			assert.Equal(t, "previous-job-key", stored.Section(tc.target).Key("aws_access_key_id").String())
			afterCredentials, err := os.ReadFile(files.GetCredentialsPath("gitlab"))
			require.NoError(t, err)
			assert.Equal(t, beforeCredentials, afterCredentials)
			afterConfig, err := os.ReadFile(files.GetConfigPath("gitlab"))
			require.NoError(t, err)
			assert.Equal(t, beforeConfig, afterConfig)
			directories, err := filepath.Glob(filepath.Join(os.TempDir(), "atmos-auth-shell-*"))
			require.NoError(t, err)
			assert.Empty(t, directories, "the shell must remove only its own credential directory")
		})
	}
}

// TestAuthShellShutdownAtRelease verifies that a late shutdown wins only when the child did not handle it.
func TestAuthShellShutdownAtRelease(t *testing.T) {
	for _, handled := range []bool{false, true} {
		t.Run(strconv.FormatBool(handled), func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			dir := t.TempDir()
			scope := &authExecContext{ctx: ctx, credentialDir: dir, releaseSignals: func() {
				require.NoDirExists(t, dir)
				require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
				release()
			}}
			var resultErr error = errUtils.ExitCodeError{Code: 7}
			finishAuthShell(scope, &resultErr, true, handled)
			if handled {
				assert.Equal(t, 7, errUtils.GetExitCode(resultErr))
			} else {
				assert.Equal(t, 143, errUtils.GetExitCode(resultErr))
			}
		})
	}
}
