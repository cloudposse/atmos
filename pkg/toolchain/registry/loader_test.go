package registry

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestCreateRegistry_RefValidation tests that ref is only allowed with GitHub URLs.
func TestCreateRegistry_RefValidation(t *testing.T) {
	tests := []struct {
		name string
		// githubServer, when non-empty, is set as GITHUB_SERVER_URL for this sub-test only, so
		// isGitHubURL's GHES branch (RepoEndpoints().Host) is exercised without leaking into
		// sibling sub-tests.
		githubServer string
		config       schema.ToolchainRegistry
		wantErr      bool
		errContains  string
	}{
		{
			name: "ref without source should error",
			config: schema.ToolchainRegistry{
				Type: "aqua",
				Ref:  "v1.0.0",
			},
			wantErr:     true,
			errContains: "'ref' requires 'source' to be set",
		},
		{
			name: "ref with github.com URL should succeed",
			config: schema.ToolchainRegistry{
				Type:   "aqua",
				Source: "https://github.com/myorg/registry",
				Ref:    "v1.0.0",
			},
			wantErr: false,
		},
		{
			name:         "ref with a configured GitHub Enterprise Server source URL should succeed",
			githubServer: "https://ghes.example.com",
			config: schema.ToolchainRegistry{
				Type:   "aqua",
				Source: "https://ghes.example.com/myorg/registry",
				Ref:    "v1.0.0",
			},
			wantErr: false,
		},
		{
			name: "ref with raw.githubusercontent.com URL should error",
			config: schema.ToolchainRegistry{
				Type:   "aqua",
				Source: "https://raw.githubusercontent.com/myorg/registry/main/registry.yaml",
				Ref:    "v1.0.0",
			},
			wantErr:     true,
			errContains: "'ref' is only supported for github.com (or configured GitHub Enterprise Server) URLs",
		},
		{
			name: "ref with non-GitHub URL should error",
			config: schema.ToolchainRegistry{
				Type:   "aqua",
				Source: "https://example.com/registry.yaml",
				Ref:    "v1.0.0",
			},
			wantErr:     true,
			errContains: "'ref' is only supported for github.com (or configured GitHub Enterprise Server) URLs",
		},
		{
			name: "no ref with any URL should succeed",
			config: schema.ToolchainRegistry{
				Type:   "aqua",
				Source: "https://example.com/registry.yaml",
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Always set (even to "") so rejection cases don't inherit an unrelated
			// configured host from the parent test process's environment.
			t.Setenv("GITHUB_SERVER_URL", tt.githubServer)

			_, err := createRegistry(&tt.config)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			assert.ErrorIs(t, err, ErrRegistryConfiguration)
			if tt.errContains != "" {
				assert.Contains(t, err.Error(), tt.errContains)
			}
		})
	}
}

// TestIsGitHubURL tests the isGitHubURL helper function.
func TestIsGitHubURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://github.com/owner/repo", true},
		{"https://github.com/owner/repo/path/file.yaml", true},
		{"https://raw.githubusercontent.com/owner/repo/main/file.yaml", false},
		{"https://example.com/registry.yaml", false},
		{"https://gitlab.com/owner/repo", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := isGitHubURL(tt.url); got != tt.want {
				t.Errorf("isGitHubURL(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestCustomBrowseSourceFetchesRawIndex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/raw/team/tools/release/registry.yaml":
			_, _ = w.Write([]byte("packages: [{repo_owner: team, repo_name: fixture, type: http}]"))
		case "/raw/team/tools/broken/registry.yaml":
			_, _ = w.Write([]byte("packages: ["))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_SERVER_URL", srv.URL)
	config := &schema.ToolchainRegistry{Type: "aqua", Source: srv.URL + "/team/tools/blob/release/registry.yaml"}
	reg, err := createRegistry(config)
	require.NoError(t, err)
	tool, err := reg.GetTool("team", "fixture")
	require.NoError(t, err)
	require.Equal(t, "team", tool.RepoOwner)

	config.Ref = "broken"
	reg, err = createRegistry(config)
	require.NoError(t, err)
	_, err = reg.GetToolWithVersion("team", "fixture", "v1")
	require.ErrorIs(t, err, ErrRegistryParse)
}
