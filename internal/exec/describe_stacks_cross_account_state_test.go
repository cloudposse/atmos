package exec

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/degradation"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The fake S3 endpoint below serves each account's state bucket only to that account's access
// key, which is how an S3 bucket policy scoped to one account behaves. Requests signed by any
// other key get the 403 AccessDenied a real cross-account read gets.
var crossAccountStateBuckets = map[string]string{
	"dev-state":  "AKIADEVACCOUNT000000",
	"prod-state": "AKIAPRODACCOUNT00000",
}

const crossAccountStateBody = `{"version":4,"terraform_version":"1.9.0","outputs":{"bucket_name":{"value":"prod-data-bucket","type":"string"}}}`

func newCrossAccountS3(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)[0]
		authorization := r.Header.Get("Authorization")
		mu.Lock()
		requests = append(requests, bucket)
		mu.Unlock()
		if key, ok := crossAccountStateBuckets[bucket]; ok && strings.Contains(authorization, "Credential="+key+"/") {
			_, _ = w.Write([]byte(crossAccountStateBody))
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`))
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// setupCrossAccountRepository lays out the #2566 topology: `app` in the dev account reads `vpc`
// state from the prod account, and each stack declares its own default identity.
func setupCrossAccountRepository(t *testing.T, edition string) *schema.AtmosConfiguration {
	t.Helper()
	return setupCrossAccountRepositoryWithApp(t, edition, `    app:
      vars:
        bucket: !terraform.state vpc prod bucket_name
`)
}

// deferredCrossAccountApp declares the cross-account read in the component's vars and a concrete
// map for the same key in the stack's `overrides` layer. The two layers conflict, so the stack
// merger defers the value and it is resolved by the deferred pass, not the main YAML-function pass.
const deferredCrossAccountApp = `    app:
      vars:
        bucket: !terraform.state vpc prod bucket_name
overrides:
  vars:
    bucket:
      team: platform
`

func setupCrossAccountRepositoryWithApp(t *testing.T, edition, app string) *schema.AtmosConfiguration {
	t.Helper()
	dir := t.TempDir()
	stack := func(stage string, extra string) string {
		return `vars:
  stage: ` + stage + `
auth:
  identities:
    ` + stage + `-admin:
      kind: aws/user
      default: true
      credentials:
        profile: ` + stage + `
terraform:
  backend_type: s3
  backend:
    s3:
      bucket: ` + stage + `-state
      key: terraform.tfstate
      region: us-east-1
components:
  terraform:
    vpc:
      vars: {}
` + extra
	}
	files := map[string]string{
		"atmos.yaml": `base_path: .
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_template: "{{ .vars.stage }}"
`,
		filepath.Join("components", "terraform", "vpc", "main.tf"): "",
		filepath.Join("components", "terraform", "app", "main.tf"): "",
		filepath.Join("stacks", "prod.yaml"):                       stack("prod", ""),
		filepath.Join("stacks", "dev.yaml"):                        stack("dev", app),
		"credentials": `[dev]
aws_access_key_id = AKIADEVACCOUNT000000
aws_secret_access_key = dev-secret
[prod]
aws_access_key_id = AKIAPRODACCOUNT00000
aws_secret_access_key = prod-secret
`,
	}
	if edition != "" {
		files["atmos.yaml"] += "edition: \"" + edition + "\"\n"
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "ATMOS_EDITION"} {
		t.Setenv(key, "")
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "missing-config"))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	ClearFindStacksMapCache()
	ClearResolutionContext()
	t.Cleanup(ClearFindStacksMapCache)
	t.Cleanup(ClearResolutionContext)
	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return &ac
}

// configureStackIdentities stands in for authenticating each stack's default identity: the
// identity for stack S yields the credentials profile named by credentialProfile(S).
func configureStackIdentities(t *testing.T, ac *schema.AtmosConfiguration, endpoint string, credentialProfile func(stack string) string) {
	t.Helper()
	ctrl := gomock.NewController(t)
	factory := authdeferred.NewMockAuthFactory(ctrl)
	credentials := filepath.Join(ac.BasePath, "credentials")
	factory.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ *schema.AtmosConfiguration, config *schema.AuthConfig, stack string) (auth.AuthManager, error) {
			require.Contains(t, config.Identities, stack+"-admin", "the target stack's own identity must be selected")
			require.True(t, config.Identities[stack+"-admin"].Default)
			manager := types.NewMockAuthManager(ctrl)
			manager.EXPECT().GetStackInfo().Return(&schema.ConfigAndStacksInfo{AuthContext: &schema.AuthContext{AWS: &schema.AWSAuthContext{
				Profile:         credentialProfile(stack),
				CredentialsFile: credentials,
				ConfigFile:      filepath.Join(ac.BasePath, "missing-config"),
				Region:          "us-east-1",
				EndpointURL:     endpoint,
			}}}).AnyTimes()
			return manager, nil
		},
	).AnyTimes()
	authdeferred.ConfigureAuth(ac, "")
	setDeferredAuthFactory(ac, factory)
}

func describeCrossAccount(t *testing.T, ac *schema.AtmosConfiguration, mode string) (map[string]any, *degradation.Collector, error) {
	t.Helper()
	opts, collector := ErrorOptionsFromMode(mode)
	manager, _ := ac.AuthManager.(auth.AuthManager)
	result, err := ExecuteDescribeStacksWithOptions(ac, "", nil, nil, nil, false, true, true, false, nil, manager, false, opts)
	return result, collector, err
}

func appBucket(t *testing.T, result map[string]any) any {
	t.Helper()
	vars := result["dev"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)["vars"].(map[string]any)
	return vars["bucket"]
}

// TestDescribeStacksCrossAccountState_PerStackIdentity confirms the #2566 scenario on deferred
// authentication: an unfiltered `describe stacks` reads prod's state with prod's own identity,
// so the value resolves in every error mode with no degradation.
func TestDescribeStacksCrossAccountState_PerStackIdentity(t *testing.T) {
	for _, mode := range []string{"warn", "strict"} {
		t.Run(mode, func(t *testing.T) {
			ac := setupCrossAccountRepository(t, "")
			server, requests := newCrossAccountS3(t)
			configureStackIdentities(t, ac, server.URL, func(stack string) string { return stack })

			result, collector, err := describeCrossAccount(t, ac, mode)

			require.NoError(t, err)
			assert.Equal(t, "prod-data-bucket", appBucket(t, result))
			assert.Contains(t, *requests, "prod-state")
			if collector != nil {
				assert.Zero(t, collector.Count())
			}
		})
	}
}

// When the environment genuinely cannot read the target account (here every identity resolves
// to dev's keys), the refused read degrades in warn mode, fails in strict mode with hints, and
// keeps failing in warn mode for a project pinned before the edition change.
func TestDescribeStacksCrossAccountState_Inaccessible(t *testing.T) {
	devKeysOnly := func(string) string { return "dev" }

	t.Run("warn degrades", func(t *testing.T) {
		ac := setupCrossAccountRepository(t, "")
		server, _ := newCrossAccountS3(t)
		configureStackIdentities(t, ac, server.URL, devKeysOnly)

		result, collector, err := describeCrossAccount(t, ac, "warn")

		require.NoError(t, err)
		assert.Equal(t, degradation.AtmosComputedValue{}, appBucket(t, result))
		assert.Equal(t, 1, collector.Count())
	})

	t.Run("strict fails with hints", func(t *testing.T) {
		ac := setupCrossAccountRepository(t, "")
		server, _ := newCrossAccountS3(t)
		configureStackIdentities(t, ac, server.URL, devKeysOnly)

		_, _, err := describeCrossAccount(t, ac, "strict")

		require.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
		hints := strings.Join(cockroachErrors.GetAllHints(err), "\n")
		assert.Contains(t, hints, "--error-mode=warn")
		assert.Contains(t, hints, "--skip terraform.state")
	})

	t.Run("earlier edition keeps warn fatal", func(t *testing.T) {
		ac := setupCrossAccountRepository(t, editionBeforeInaccessibleStateDegradation)
		server, _ := newCrossAccountS3(t)
		configureStackIdentities(t, ac, server.URL, devKeysOnly)

		_, _, err := describeCrossAccount(t, ac, "warn")

		require.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
		assert.Contains(t, strings.Join(cockroachErrors.GetAllHints(err), "\n"), "`edition` pin")
	})
}

// TestDescribeStacksCrossAccountState_DeferredMergeHints covers a `!terraform.state` value that
// the stack merger defers because another layer sets the same key: the refused read surfaces from
// the deferred pass and must carry the same hints as the main pass.
func TestDescribeStacksCrossAccountState_DeferredMergeHints(t *testing.T) {
	ac := setupCrossAccountRepositoryWithApp(t, "", deferredCrossAccountApp)
	server, requests := newCrossAccountS3(t)
	configureStackIdentities(t, ac, server.URL, func(string) string { return "dev" })

	_, _, err := describeCrossAccount(t, ac, "strict")

	require.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.Contains(t, *requests, "prod-state", "the deferred value must actually be resolved")
	hints := strings.Join(cockroachErrors.GetAllHints(err), "\n")
	assert.Contains(t, hints, "--error-mode=warn")
	assert.Contains(t, hints, "--skip terraform.state")
}
