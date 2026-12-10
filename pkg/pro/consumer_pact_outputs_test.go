//go:build pact

package pro

import (
	"encoding/json"
	"testing"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

// TestPact_UploadExecMetadata_Outputs verifies the consumer contract for POST /api/v1/atmos/exec
// carrying the `outputs` extension (version 1) next to another extension of the same record
// (contracts/execution-record-outputs-v1.md). Each read carries the values of one source component,
// or an `error` instead of values.
func TestPact_UploadExecMetadata_Outputs(t *testing.T) {
	t.Parallel()

	mockProvider := newHTTPMockProvider(t)

	err := mockProvider.
		AddInteraction().
		Given("workspace exists and accepts execution metadata").
		UponReceiving("a request to upload execution metadata that carries component outputs").
		WithRequest("POST", "/api/v1/atmos/exec", func(b *consumer.V2RequestBuilder) {
			b.Header("Authorization", matchers.Like("Bearer test-token")).
				Header("Content-Type", matchers.S("application/json")).
				JSONBody(body{
					"execution_id":     matchers.Like("a1a1b5e3-4567-4d4e-bf4a-4567890abcde"),
					"atmos_pro_run_id": matchers.Like("run-12345"),
					"atmos_version":    matchers.Like("1.2.3"),
					"atmos_os":         matchers.Like("linux"),
					"atmos_arch":       matchers.Like("amd64"),
					"command":          matchers.Like("terraform plan"),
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
						"version":    matchers.Like(2),
						"components": matchers.EachLike(body{"component": matchers.Like("app")}, 1),
						"outputs": body{
							"version": matchers.Like(1),
							"reads": matchers.EachLike(body{
								"component": matchers.Like("app-image"),
								"stack":     matchers.Like("prod"),
								"type":      matchers.Like("container"),
								"values":    matchers.Like(map[string]any{"image": "registry/app:1.2"}),
							}, 1),
						},
					},
				})
		}).
		WillRespondWith(200, func(b *consumer.V2ResponseBuilder) {
			b.JSONBody(body{"success": matchers.Like(true)})
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newPactClient(config)
			data, err := json.Marshal(map[string]any{
				"version":    2,
				"components": []any{map[string]any{"component": "app"}},
				"outputs": map[string]any{
					"version": 1,
					"reads": []any{map[string]any{
						"component": "app-image",
						"stack":     "prod",
						"type":      "container",
						"values":    map[string]any{"image": "registry/app:1.2"},
					}},
				},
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
				Command:       "terraform plan",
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
