package cmd

import (
	"encoding/json"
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

	"github.com/cloudposse/atmos/pkg/schema"
)

// freshnessImageRequest is one request the test registry received.
type freshnessImageRequest struct {
	Method string
	Path   string
	Auth   string
}

// newFreshnessRegistry starts an in-memory registry that demands basic credentials, and returns its
// host and a reader of the requests it received.
func newFreshnessRegistry(t *testing.T) (string, func() []freshnessImageRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []freshnessImageRequest
	inner := containerregistry.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		requests = append(requests, freshnessImageRequest{Method: r.Method, Path: r.URL.Path, Auth: auth})
		mu.Unlock()
		if auth == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), func() []freshnessImageRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]freshnessImageRequest(nil), requests...)
	}
}

// authenticatedManifestTags returns the tags probed with credentials, in order.
func authenticatedManifestTags(requests []freshnessImageRequest) []string {
	var tags []string
	for _, r := range requests {
		if _, tag, ok := strings.Cut(r.Path, "/manifests/"); ok && r.Method == http.MethodHead && r.Auth != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func TestCustomCommandFreshnessImages_UseInvocationRootsAndStepEnv(t *testing.T) {
	_ = NewTestKit(t)
	ensureIOInitialized(t)
	exited := captureCustomCommandExit(t)

	host, requests := newFreshnessRegistry(t)
	dockerDir := t.TempDir()
	payload, err := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": "dTpw"}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dockerDir, "config.json"), payload, 0o600))

	workDir := t.TempDir()
	customCmd := registerCustomCommandForTest(t, workDir, &schema.Command{
		Name:      "freshness-images",
		Arguments: []schema.CommandArgument{{Name: "version", Required: true}},
		Steps: []schema.Task{{
			Name:    "build",
			Type:    schema.TaskTypeShell,
			Command: `echo built > out.txt`,
			// The step env alone supplies the registry credentials; there is no identity.
			Env: map[string]string{"DOCKER_CONFIG": dockerDir},
			Artifacts: &schema.Artifacts{
				Images: []string{host + "/app:{{ .Arguments.version }}"},
			},
		}},
	})

	customCmd.PreRun(customCmd, []string{"1.2.3"})
	customCmd.Run(customCmd, []string{"1.2.3"})

	assert.False(t, exited(), "the freshness check must resolve the argument and authenticate with the step env")
	assert.Equal(t, []string{"1.2.3"}, authenticatedManifestTags(requests()), "the registry is probed for the rendered reference")
	got, err := os.ReadFile(filepath.Join(workDir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "built", strings.TrimSpace(string(got)), "the image is missing, so the step runs")
}
