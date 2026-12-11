package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

const authExecPolicyFixture = `apiVersion: atmos/v1
kind: Policy
metadata: {name: restricted-exec}
spec:
  policies:
    wrong-target:
      on: credentials
      action: deny
      rule: >-
        input.delivery == 'environment' &&
        !(input.command_path == ['auth', 'exec'] &&
        has(input.aws) && input.identity == 'operator' &&
        input.aws.account_id == '111122223333' &&
        input.aws.permission_set == 'Operator')
`

func TestAuthExecPolicyUsesEffectivePermissionSet(t *testing.T) {
	setupMockAuthFixture(t)
	commandRoot := &cobra.Command{Use: "atmos"}
	previousContext := authExecCmd.Context()
	authExecCmd.SetContext(guard.WithCommandPath(t.Context(), []string{"auth", "exec"}))
	t.Cleanup(func() { authExecCmd.SetContext(previousContext) })
	commandRoot.AddCommand(authCmd)
	t.Cleanup(func() { commandRoot.RemoveCommand(authCmd) })
	root, err := os.Getwd()
	require.NoError(t, err)
	t.Setenv("ATMOS_XDG_CONFIG_HOME", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("ATMOS_IDENTITY", "")

	// Give the real identity a synthetic SSO session. The first auth exec
	// obtains new role credentials via the SSO API; later calls use AWS files.
	cache := filepath.Join(root, "atmos", "aws-sso", "sessions")
	require.NoError(t, os.MkdirAll(cache, 0o700))
	startURL := "https://example.awsapps.com/start"
	// SHA-1 of the start URL followed by "|us-east-1", the SSO cache key.
	cacheFile := filepath.Join(cache, "11080252e228b0ae52535b250a9112cf182a7b64.json")
	expiration := time.Now().Add(time.Hour)
	token := fmt.Sprintf(`{"accessToken":"synthetic-token","expiresAt":%q,"region":"us-east-1","startUrl":%q}`, expiration.Format(time.RFC3339), startURL)
	require.NoError(t, os.WriteFile(cacheFile, []byte(token), 0o600))

	var roleCalls atomic.Int32
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/assignment/accounts":
			_, _ = fmt.Fprint(w, `{"accountList":[{"accountId":"111122223333","accountName":"operations"}]}`)
		case "/federation/credentials":
			roleCalls.Add(1)
			assert.Equal(t, "111122223333", r.URL.Query().Get("account_id"))
			assert.Equal(t, "Operator", r.URL.Query().Get("role_name"))
			_, _ = fmt.Fprintf(w, `{"roleCredentials":{"accessKeyId":"synthetic-key","secretAccessKey":"synthetic-secret","sessionToken":"synthetic-session","expiration":%d}}`, expiration.UnixMilli())
		default:
			t.Errorf("unexpected Identity Center API path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(portal.Close)
	writeConfig := func(account, permissionSet string) {
		t.Helper()
		config := fmt.Sprintf(`base_path: "./"
auth:
  providers:
    sso:
      kind: aws/iam-identity-center
      start_url: %s
      region: us-east-1
  identities:
    operator:
      kind: aws/permission-set
      default: true
      via: {provider: sso}
      principal:
        name: %s
        account: {%s}
      spec: {endpoint_url: %s}
`, startURL, permissionSet, account, portal.URL)
		require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(config), 0o600))
	}
	writeConfig("name: operations", "Operator")
	policies := filepath.Join(root, "policy.d")
	require.NoError(t, os.Mkdir(policies, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(policies, "exec.yaml"), []byte(authExecPolicyFixture), 0o600))
	t.Setenv("ATMOS_POLICY_DIR", policies)

	child, err := os.Executable()
	require.NoError(t, err)
	runChild := func(t *testing.T, flags []string, identityEnv string, denied bool) {
		t.Helper()
		resetAuthCmdFlags(t, authExecCmd)
		viper.Reset()
		t.Cleanup(viper.Reset)
		t.Setenv("ATMOS_IDENTITY", identityEnv)
		report := filepath.Join(t.TempDir(), "child.json")
		t.Setenv(authExecChildEnv, "1")
		t.Setenv(authExecChildReportEnv, report)
		t.Setenv(authExecChildExitEnv, "0")
		require.NoError(t, authExecCmd.ParseFlags(append(flags, "--", child)))
		err := executeAuthExecCommand(authExecCmd, authExecCmd.Flags().Args())
		if denied {
			require.ErrorIs(t, err, errUtils.ErrPolicyDenied)
			require.NoFileExists(t, report)
		} else {
			require.NoError(t, err)
			require.FileExists(t, report)
		}
		assert.Equal(t, int32(1), roleCalls.Load())
	}

	// Check fresh credentials and populate the cache even when go test selects
	// just one of the subtests below.
	runChild(t, nil, "", false)
	for _, tc := range []struct {
		name          string
		account       string
		permissionSet string
		identityEnv   string
		flags         []string
		denied        bool
	}{
		{name: "cached credentials with explicit canonicalized identity", flags: []string{"--identity=OPERATOR"}},
		{name: "cached credentials with environment identity", identityEnv: "operator"},
		{name: "disabled authentication", flags: []string{"--identity=false"}, denied: true},
		{name: "retargeted account under the same cached name", account: "id: '999988887777'", permissionSet: "Operator", denied: true},
		{name: "retargeted permission set under the same cached name", account: "name: operations", permissionSet: "Other", denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.account != "" {
				writeConfig(tc.account, tc.permissionSet)
			}
			runChild(t, tc.flags, tc.identityEnv, tc.denied)
		})
	}
}
