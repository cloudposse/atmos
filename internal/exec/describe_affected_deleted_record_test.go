package exec

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecute_DeletedFieldsReachTheExecutionRecord proves that `deleted` and
// `deletion_type` are part of the stacks that the execution record carries,
// with and without the legacy --upload flag (which strips unused fields).
func TestExecute_DeletedFieldsReachTheExecutionRecord(t *testing.T) {
	for _, upload := range []bool{false, true} {
		t.Run("upload="+boolString(upload), func(t *testing.T) {
			t.Setenv("CI", "true")

			var mu sync.Mutex
			var received []dtos.ExecUploadRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/atmos/exec") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var req dtos.ExecUploadRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				mu.Lock()
				received = append(received, req)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true}`))
			}))
			defer server.Close()

			atmosConfig := &schema.AtmosConfiguration{}
			atmosConfig.Settings.Pro.BaseURL = server.URL
			atmosConfig.Settings.Pro.Token = "test-token"

			d := stubDescribeAffectedExec(atmosConfig)
			head := plumbing.NewHashReference(testRefHeadName, plumbing.NewHash(testHeadSHA))
			base := plumbing.NewHashReference(testRefBaseName, plumbing.NewHash(testBaseSHA))
			d.executeDescribeAffectedWithTargetRefCheckout = func(
				_ *schema.AtmosConfiguration, _, _, _ string, _, _ bool, _ string, _, _ bool,
				_ []string, _ AffectedFilter, _ auth.AuthManager, _ bool, _ DescribeStacksErrorOptions,
			) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
				return []schema.Affected{
					{Stack: "ue1-dev", Component: "vpc", ComponentType: "terraform", Deleted: true, DeletionType: "component"},
					{Stack: "ue1-dev", Component: "eks", ComponentType: "terraform"},
				}, head, base, "", nil
			}

			err := d.Execute(&DescribeAffectedCmdArgs{
				Format:           "matrix",
				GithubOutputFile: t.TempDir() + "/github_output",
				Upload:           upload,
				CLIConfig:        atmosConfig,
			})
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, received, 1)
			var decoded struct {
				Stacks []map[string]any `json:"stacks"`
			}
			require.NoError(t, json.Unmarshal(received[0].Data, &decoded))
			require.Len(t, decoded.Stacks, 2)

			assert.Equal(t, "vpc", decoded.Stacks[0]["component"])
			assert.Equal(t, true, decoded.Stacks[0]["deleted"])
			assert.Equal(t, "component", decoded.Stacks[0]["deletion_type"])

			assert.Equal(t, "eks", decoded.Stacks[1]["component"])
			assert.NotContains(t, decoded.Stacks[1], "deleted", "an instance that is not deleted carries no deleted key")
		})
	}
}
