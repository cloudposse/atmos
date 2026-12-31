//go:build pact

package pro

import (
	"encoding/json"
	"testing"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestPact_UploadExecMetadata_DescribeAffected_UnknownBase verifies the
// consumer contract for `describe affected` extension version 2 when no base
// commit is known (for example after a forced push). The CLI sends an empty
// base_sha and never fails the command.
func TestPact_UploadExecMetadata_DescribeAffected_UnknownBase(t *testing.T) {
	t.Parallel()

	mockProvider := newHTTPMockProvider(t)

	err := mockProvider.
		AddInteraction().
		Given("workspace exists and accepts execution metadata").
		UponReceiving("a request to upload describe-affected execution metadata with an unknown base commit").
		WithRequest("POST", "/api/v1/atmos/exec", func(b *consumer.V2RequestBuilder) {
			b.Header("Authorization", matchers.Like("Bearer test-token")).
				Header("Content-Type", matchers.S("application/json")).
				JSONBody(body{
					"execution_id":     matchers.Like("a1a1b5e3-4567-4d4e-bf4a-4567890abcde"),
					"atmos_pro_run_id": matchers.Like("run-12345"),
					"atmos_version":    matchers.Like("1.2.3"),
					"atmos_os":         matchers.Like("linux"),
					"atmos_arch":       matchers.Like("amd64"),
					"command":          matchers.Like("describe affected"),
					"args":             []interface{}{},
					"flags":            []interface{}{},
					"exit_code":        matchers.Like(0),
					"git_sha":          matchers.Like("abc123def456"),
					"repo_url":         matchers.Like("https://github.com/org/repo"),
					"repo_name":        matchers.Like("repo"),
					"repo_owner":       matchers.Like("org"),
					"repo_host":        matchers.Like("github.com"),
					"metrics": body{
						"wall_time_ms":       matchers.Like(900),
						"user_cpu_time_ms":   matchers.Like(400),
						"system_cpu_time_ms": matchers.Like(80),
					},
					"data": body{
						"version":  2,
						"head_sha": matchers.Like("9fceb02"),
						"base_sha": matchers.Like(""),
						"stacks":   []interface{}{},
					},
				})
		}).
		WillRespondWith(200, func(b *consumer.V2ResponseBuilder) {
			b.JSONBody(body{"success": matchers.Like(true)})
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newPactClient(config)
			data, err := json.Marshal(map[string]any{
				"version":  2,
				"head_sha": "9fceb02",
				"base_sha": "",
				"stacks":   []schema.Affected{},
			})
			if err != nil {
				return err
			}
			return client.UploadExecMetadata(&dtos.ExecUploadRequest{
				ExecutionID:   "a1a1b5e3-4567-4d4e-bf4a-4567890abcde",
				AtmosProRunID: "run-12345",
				AtmosVersion:  "1.2.3",
				AtmosOS:       "linux",
				AtmosArch:     "amd64",
				Command:       "describe affected",
				Args:          []string{},
				Flags:         []string{},
				ExitCode:      0,
				GitSHA:        "abc123def456",
				RepoURL:       "https://github.com/org/repo",
				RepoName:      "repo",
				RepoOwner:     "org",
				RepoHost:      "github.com",
				Metrics: dtos.ResourceUsageMetrics{
					WallTimeMS:      900,
					UserCPUTimeMS:   400,
					SystemCPUTimeMS: 80,
				},
				Data: data,
			})
		})
	require.NoError(t, err)
}
