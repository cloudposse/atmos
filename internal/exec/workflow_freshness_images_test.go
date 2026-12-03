package exec

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	containerregistry "github.com/google/go-containerregistry/pkg/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// imageRequest is one request the test registry received.
type imageRequest struct {
	Method string
	Path   string
	Auth   string
}

// newBasicAuthRegistry starts an in-memory registry that demands basic credentials, and returns its
// host and a reader of the requests it received.
func newBasicAuthRegistry(t *testing.T) (string, func() []imageRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []imageRequest
	inner := containerregistry.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		requests = append(requests, imageRequest{Method: r.Method, Path: r.URL.Path, Auth: auth})
		mu.Unlock()
		if auth == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), func() []imageRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]imageRequest(nil), requests...)
	}
}

// writeDockerConfig writes a Docker config that authenticates against host and returns its directory.
func writeDockerConfig(t *testing.T, host string) string {
	t.Helper()
	dir := t.TempDir()
	payload, err := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": "dTpw"}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), payload, 0o600))
	return dir
}

// manifestTags returns the tags of the manifests the registry was asked about with credentials, in
// order. The unauthenticated request that draws the challenge is left out.
func manifestTags(requests []imageRequest) []string {
	var tags []string
	for _, r := range requests {
		if _, tag, ok := strings.Cut(r.Path, "/manifests/"); ok && r.Method == http.MethodHead && r.Auth != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func TestWorkflowFreshnessImages_UseStepEnvAndCurrentStack(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	host, requests := newBasicAuthRegistry(t)
	goodConfig := writeDockerConfig(t, host)
	badConfig := t.TempDir()

	config, definition, path := artifactWorkflow(t, fmt.Sprintf(`
workflows:
  publish:
    env:
      DOCKER_CONFIG: "%s"
    steps:
      - name: first
        type: shell
        command: echo first
        stack: stack-one
        env:
          DOCKER_CONFIG: "%s"
        artifacts:
          images:
            - "%s/app:{{ .flags.stack }}"
      - name: second
        type: shell
        command: echo second
        stack: stack-two
        env:
          DOCKER_CONFIG: "%s"
        artifacts:
          images:
            - "%s/app:{{ .flags.stack }}"
`, yamlPath(badConfig), yamlPath(goodConfig), host, yamlPath(goodConfig), host))

	require.NoError(t, ExecuteWorkflow(*config, "publish", path, definition, false, "", "", ""))

	// Each step probes the tag of its own stack (neither empty nor the previous step's), with the
	// credentials of its own DOCKER_CONFIG: the workflow's points at an empty directory, so a probe
	// without the step env could not authenticate.
	assert.Equal(t, []string{"stack-one", "stack-two"}, manifestTags(requests()))
}

func TestWorkflowFreshnessImages_CommandLineStackWins(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	host, requests := newBasicAuthRegistry(t)
	goodConfig := writeDockerConfig(t, host)
	config, definition, path := artifactWorkflow(t, fmt.Sprintf(`
workflows:
  publish:
    stack: workflow-stack
    steps:
      - name: only
        type: shell
        command: echo only
        env:
          DOCKER_CONFIG: "%s"
        artifacts:
          images:
            - "%s/app:{{ .flags.stack }}"
`, yamlPath(goodConfig), host))

	require.NoError(t, ExecuteWorkflow(*config, "publish", path, definition, false, "cli-stack", "", ""))
	assert.Equal(t, []string{"cli-stack"}, manifestTags(requests()))
}

// TestWorkflowFreshnessImages_RenderWithStepEnvironment covers an image reference that reads
// `.env.IMAGE_TAG` while the process environment sets a different IMAGE_TAG. Workflow execution exposes
// the base environment, the workflow env, the persistent env-step exports and the step env to a step's
// templates, later layers winning, so each reference renders with the value its step runs with.
func TestWorkflowFreshnessImages_RenderWithStepEnvironment(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)
	t.Setenv("IMAGE_TAG", "stale")

	host, requests := newBasicAuthRegistry(t)
	goodConfig := writeDockerConfig(t, host)

	config, definition, path := artifactWorkflow(t, fmt.Sprintf(`
workflows:
  publish:
    env:
      DOCKER_CONFIG: "%[1]s"
      IMAGE_TAG: workflow-tag
    steps:
      - name: workflow-env
        type: shell
        command: echo one
        artifacts:
          images:
            - "%[2]s/app:{{ .env.IMAGE_TAG }}"
      - name: step-env
        type: shell
        command: echo two
        env:
          IMAGE_TAG: step-tag
        artifacts:
          images:
            - "%[2]s/app:{{ .env.IMAGE_TAG }}"
`, yamlPath(goodConfig), host))

	require.NoError(t, ExecuteWorkflow(*config, "publish", path, definition, false, "", "", ""))
	assert.Equal(t, []string{"workflow-tag", "step-tag"}, manifestTags(requests()), "each step probes the tag from the environment it runs with, not the process value")
}
