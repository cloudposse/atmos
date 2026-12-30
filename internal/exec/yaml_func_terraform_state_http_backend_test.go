package exec

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestYamlFuncTerraformStateHTTPBackend resolves !terraform.state through a stack whose components
// keep their state in the `http` backend.
//
// See: https://github.com/cloudposse/atmos/issues/1384
func TestYamlFuncTerraformStateHTTPBackend(t *testing.T) {
	ResetStateCache()
	t.Cleanup(ResetStateCache)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if username, password, ok := r.BasicAuth(); !ok || username != "atmos" || password != "test-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/test-network_vpc" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{
			"version": 4,
			"terraform_version": "1.9.0",
			"outputs": {
				"vpc_id": {"value": "vpc-123", "type": "string"},
				"subnet_ids": {"value": ["subnet-1", "subnet-2"], "type": ["list", "string"]}
			}
		}`))
	}))
	t.Cleanup(server.Close)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", "")
	t.Setenv("ATMOS_BASE_PATH", "")
	t.Setenv("ATMOS_TEST_HTTP_BACKEND_URL", server.URL)
	t.Setenv("ATMOS_TEST_HTTP_BACKEND_PASSWORD", "test-password")
	t.Chdir("../../tests/fixtures/scenarios/atmos-terraform-state-http-backend")

	sections, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            "app",
		Stack:                "test",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
	})
	require.NoError(t, err)

	vars, ok := sections["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "vpc-123", vars["foo"])
	assert.Equal(t, "subnet-2", vars["bar"])
	assert.Equal(t, "not-provisioned", vars["baz"])
}
