package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	awsIdentity "github.com/cloudposse/atmos/pkg/aws/identity"
	log "github.com/cloudposse/atmos/pkg/logger"
)

const oidcReport = "_ATMOS_TEST_OIDC_REPORT"

// runOIDCChild checks that the SDK can resolve the synthetic session without contacting AWS.
func runOIDCChild(path string) int {
	env := map[string]string{}
	for _, key := range []string{"AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN"} {
		if value, ok := os.LookupEnv(key); ok {
			env[key] = value
		}
	}
	ctx := context.Background()
	cfg, err := awsIdentity.LoadConfigWithAuth(ctx, "", "", 0, nil)
	if err != nil {
		return 2
	}
	session, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return 3
	}
	env["resolved"] = session.AccessKeyID
	data, err := json.Marshal(env)
	if err != nil || os.WriteFile(path, data, 0o600) != nil {
		return 4
	}
	return 0
}

func setupOIDCExec(t *testing.T, provider, runner, production string) func() []string {
	t.Helper()
	setupMockAuthFixture(t)
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "ATMOS_XDG_CONFIG_HOME", "ATMOS_XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv("ATMOS_AUTH_REALM", "")
	t.Setenv("AWS_PROFILE", "inherited")
	t.Setenv("AWS_ACCESS_KEY_ID", "synthetic-inherited")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "synthetic-inherited-secret")
	t.Setenv("AWS_SESSION_TOKEN", "synthetic-inherited-session")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("ATMOS_OIDC_TOKEN", "synthetic-gitlab-job-token")
	if provider == "github" {
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", "https://127.0.0.1/unused")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "synthetic-request-token")
		t.Setenv("ACTIONS_ID_TOKEN", "synthetic-github-job-token")
	}
	realm, endpoint, actions := mockOIDCSTS(t, provider)
	t.Setenv("AWS_ENDPOINT_URL_STS", endpoint)
	config := fmt.Sprintf(`base_path: .
auth:
  realm: %q
  keyring:
    type: memory
  providers:
    gitlab:
      kind: %s/oidc
      spec:
        audience: sts.amazonaws.com
  identities:
    runner:%s
      kind: aws/assume-role
      via:
        provider: gitlab
      principal:
        assume_role: arn:aws:iam::123456789012:role/GitLabRunner
        region: eu-west-1
      spec:
        endpoint_url: %q
    production:%s
      kind: aws/assume-role
      via:
        identity: runner
      principal:
        assume_role: arn:aws:iam::123456789012:role/GitLabProduction
        region: eu-west-1
      spec:
        endpoint_url: %q
`, realm, provider, runner, endpoint, production, endpoint)
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(config), 0o600))
	viper.Reset()
	return actions
}

func mockOIDCSTS(t *testing.T, provider string) (string, string, func() []string) {
	t.Helper()
	realm := "gitlab-exec-" + strings.ToLower(rand.Text())
	actions := []string{}
	var actionsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.NoError(t, r.ParseForm()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		action := r.Form.Get("Action")
		actionsMu.Lock()
		actions = append(actions, action)
		actionsMu.Unlock()
		role := "runner"
		if action == "AssumeRole" {
			role = "production"
		} else {
			assert.Equal(t, "AssumeRoleWithWebIdentity", action)
			assert.Equal(t, "synthetic-"+provider+"-job-token", r.Form.Get("WebIdentityToken"))
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprintf(w, `<%[1]sResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><%[1]sResult><Credentials><AccessKeyId>%[2]s-key</AccessKeyId><SecretAccessKey>%[2]s-synthetic-secret</SecretAccessKey><SessionToken>%[2]s-session</SessionToken><Expiration>%[3]s</Expiration></Credentials></%[1]sResult></%[1]sResponse>`, action, role, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	}))
	t.Cleanup(server.Close)
	return realm, server.URL, func() []string {
		actionsMu.Lock()
		defer actionsMu.Unlock()
		return slices.Clone(actions)
	}
}

func executeOIDCChild(t *testing.T, target string) (string, error) {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	report := filepath.Join(t.TempDir(), "report.json")
	t.Setenv(oidcReport, report)
	cmd := newIdentityFlowTestCmd(t)
	require.NoError(t, cmd.ParseFlags([]string{"--identity=" + target, "--", binary}))
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	log.SetOutput(&stderr)
	defer log.SetOutput(os.Stderr)
	err = executeAuthExecCommand(cmd, nil)
	for _, role := range []string{"runner", "production"} {
		for _, suffix := range []string{"-key", "-synthetic-secret", "-session"} {
			assert.NotContains(t, stderr.String(), role+suffix)
		}
	}
	return report, err
}

func TestOIDCCredentialDelivery(t *testing.T) {
	const env = "\n      credentials: {delivery: env}"
	for _, tc := range []struct{ name, provider, target, runner, production string }{
		{"gitlab profile", "gitlab", "runner", "", ""},
		{"github profile", "github", "runner", "", ""},
		{"gitlab env", "gitlab", "runner", env, ""},
		{"chained env", "gitlab", "production", "", env},
		{"intermediate env", "gitlab", "production", env, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions := setupOIDCExec(t, tc.provider, tc.runner, tc.production)
			report, err := executeOIDCChild(t, tc.target)
			require.NoError(t, err)
			expected := []string{"AssumeRoleWithWebIdentity"}
			delivery := tc.runner
			if tc.target == "production" {
				expected = append(expected, "AssumeRole")
				delivery = tc.production
			}
			assert.Equal(t, expected, actions())
			data, err := os.ReadFile(report)
			require.NoError(t, err)
			var child map[string]string
			require.NoError(t, json.Unmarshal(data, &child))
			assert.Equal(t, tc.target+"-key", child["resolved"])
			if delivery == "" {
				assert.Equal(t, tc.target, child["AWS_PROFILE"])
				assert.FileExists(t, child["AWS_CONFIG_FILE"])
				for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
					assert.NotContains(t, child, key)
				}
				contents, err := os.ReadFile(child["AWS_SHARED_CREDENTIALS_FILE"])
				require.NoError(t, err)
				for _, value := range []string{"[" + tc.target + "]", tc.target + "-key", tc.target + "-synthetic-secret", tc.target + "-session"} {
					assert.Contains(t, string(contents), value)
				}
				return
			}
			assert.Equal(t, map[string]string{
				"resolved":              tc.target + "-key",
				"AWS_ACCESS_KEY_ID":     tc.target + "-key",
				"AWS_SECRET_ACCESS_KEY": tc.target + "-synthetic-secret",
				"AWS_SESSION_TOKEN":     tc.target + "-session",
				"AWS_SECURITY_TOKEN":    tc.target + "-session",
			}, child)
			require.NoError(t, filepath.WalkDir(os.Getenv("ATMOS_XDG_CONFIG_HOME"), func(path string, entry fs.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					assert.NotContains(t, []string{"credentials", "config"}, entry.Name(), path)
				}
				return err
			}))
		})
	}
}

func TestOIDCDeliveryRejectedBeforeSTS(t *testing.T) {
	for _, tc := range []struct{ name, setting, token string }{
		{"invalid", "\n      credentials: {delivery: wrong}", "synthetic"},
		{"empty", "", " "},
		{"missing", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions := setupOIDCExec(t, "gitlab", tc.setting, "")
			if tc.token == "" {
				require.NoError(t, os.Unsetenv("ATMOS_OIDC_TOKEN"))
			} else {
				t.Setenv("ATMOS_OIDC_TOKEN", tc.token)
			}
			report, err := executeOIDCChild(t, "runner")
			require.Error(t, err)
			if tc.setting != "" {
				assert.ErrorIs(t, err, errUtils.ErrInvalidCredentialDelivery)
			} else {
				assert.Contains(t, strings.Join(errUtils.AllHints(err), " "), "id_tokens.ATMOS_OIDC_TOKEN")
			}
			assert.Empty(t, actions())
			assert.NoFileExists(t, report)
		})
	}
}

func TestOIDCEnvExport(t *testing.T) {
	actions := setupOIDCExec(t, "gitlab", "\n      credentials: {delivery: env}", "")
	cmd, _ := newCredentialProcessEnvCmd(t, "--identity=runner")
	cmd.SetContext(t.Context())
	require.ErrorIs(t, executeAuthEnvCommand(cmd, nil), errUtils.ErrNoCredentialsFound)
	assert.Empty(t, actions())
	cmd, _ = newCredentialProcessEnvCmd(t, "--identity=runner", "--login")
	cmd.SetContext(t.Context())
	out, err := cpCaptureStdout(t, func() error { return executeAuthEnvCommand(cmd, nil) })
	require.NoError(t, err)
	for _, value := range []string{"runner-key", "runner-synthetic-secret", "runner-session"} {
		assert.Contains(t, out, value)
	}
	assert.Equal(t, []string{"AssumeRoleWithWebIdentity"}, actions())
}
