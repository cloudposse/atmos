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

// TestCustomCommandFreshnessImages_UseComponentData covers a step whose image reference and whose
// command env (DOCKER_CONFIG) both need the custom component, which does not exist until the step is
// prepared. The lookup resolves the component once, probes the registry for the tag the component
// holds, and authenticates with the config directory the component data selects.
func TestCustomCommandFreshnessImages_UseComponentData(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: resolves a component from stack config")
	}

	testDir := "../examples/custom-components"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)
	_ = NewTestKit(t)
	ensureIOInitialized(t)
	exited := captureCustomCommandExit(t)

	host, requests := newFreshnessRegistry(t)
	// The component's env section holds DEPLOY_REGION=us-east-1; the credentials live under that name.
	dockerRoot := t.TempDir()
	regionDir := filepath.Join(dockerRoot, "us-east-1")
	require.NoError(t, os.MkdirAll(regionDir, 0o700))
	payload, err := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": "dTpw"}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(regionDir, "config.json"), payload, 0o600))

	workDir := t.TempDir()
	customCmd := registerCustomCommandForTest(t, workDir, &schema.Command{
		Name:      "freshness-component-images",
		Component: &schema.CommandComponent{Type: "example"},
		Arguments: []schema.CommandArgument{{Name: "component", Provides: "component", Required: true}},
		Flags:     []schema.CommandFlag{{Name: "stack", Shorthand: "s", Provides: "stack", Required: true}},
		Env: []schema.CommandEnv{
			{Key: "CONFIG_ROOT", Value: dockerRoot},
			{Key: "DOCKER_CONFIG", Value: "{{ .env.CONFIG_ROOT }}/{{ .Component.env.DEPLOY_REGION }}"},
		},
		Steps: []schema.Task{{
			Name:    "build",
			Type:    schema.TaskTypeShell,
			Command: `echo built > out.txt`,
			Artifacts: &schema.Artifacts{
				Images: []string{host + "/app:{{ .Component.vars.version }}"},
			},
		}},
	})
	require.NoError(t, customCmd.PersistentFlags().Set("stack", "dev"))

	customCmd.PreRun(customCmd, []string{"deploy-app"})
	customCmd.Run(customCmd, []string{"deploy-app"})

	assert.False(t, exited(), "the freshness check must resolve the component and authenticate with its config directory")
	assert.Equal(t, []string{"1.0.0"}, authenticatedManifestTags(requests()), "the registry is probed for the tag the component holds")
	got, err := os.ReadFile(filepath.Join(workDir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "built", strings.TrimSpace(string(got)), "the image is missing, so the step runs")
}

// TestCustomCommandFreshnessImages_SequentialEnv covers a command env entry that renders against an
// earlier entry, with a different value for the same key in the process environment. A global `env`
// base (atmos.yaml) is covered at the pkg/workflow level, because the harness cannot set it.
func TestCustomCommandFreshnessImages_SequentialEnv(t *testing.T) {
	t.Run("a command env entry renders against an earlier entry", func(t *testing.T) {
		_ = NewTestKit(t)
		ensureIOInitialized(t)
		exited := captureCustomCommandExit(t)
		t.Setenv("FRESHNESS_CONFIG_DIR", t.TempDir()) // The process value the first entry replaces.

		host, requests := newFreshnessRegistry(t)
		dockerDir := writeFreshnessDockerConfig(t, host)
		workDir := t.TempDir()
		customCmd := registerCustomCommandForTest(t, workDir, &schema.Command{
			Name: "freshness-sequential-env",
			Env: []schema.CommandEnv{
				{Key: "FRESHNESS_CONFIG_DIR", Value: dockerDir},
				{Key: "DOCKER_CONFIG", Value: "{{ .env.FRESHNESS_CONFIG_DIR }}"},
			},
			Steps: []schema.Task{{
				Name:      "build",
				Type:      schema.TaskTypeShell,
				Command:   `echo built > out.txt`,
				Artifacts: &schema.Artifacts{Images: []string{host + "/app:sequential"}},
			}},
		})

		customCmd.PreRun(customCmd, nil)
		customCmd.Run(customCmd, nil)

		assert.False(t, exited())
		assert.Equal(t, []string{"sequential"}, authenticatedManifestTags(requests()), "the lookup uses the entry the command sets, not the process value")
	})
}

// writeFreshnessDockerConfig writes a Docker config directory that authenticates against host.
func writeFreshnessDockerConfig(t *testing.T, host string) string {
	t.Helper()
	dir := t.TempDir()
	payload, err := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": "dTpw"}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), payload, 0o600))
	return dir
}
