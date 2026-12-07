package list

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	e "github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	gitops "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/pro"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestListAndUploadCommandDefinedInstance(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*"]
commands:
  - name: service
    commands:
      - name: plan
        component: {type: inventoryscript}
`), 0o600))
	require.NoError(t, os.Mkdir("stacks", 0o700))
	require.NoError(t, os.WriteFile("stacks/prod.yaml", []byte("name: prod\ncomponents:\n  inventoryscript:\n    app:\n      vars: {enabled: true}\n"), 0o600))
	e.ClearFindStacksMapCache()
	t.Cleanup(e.ClearFindStacksMapCache)
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	instances, _, err := processInstances(&config, nil, true, true, nil, "", false, nil, nil, nil)
	require.NoError(t, err)
	require.Len(t, instances, 1)
	require.Equal(t, "inventoryscript", instances[0].ComponentType)

	requests := make(chan dtos.InstancesUploadRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/instances" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req dtos.InstancesUploadRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- req
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	ctrl := gomock.NewController(t)
	repo := &gogit.Repository{}
	git := gitops.NewMockRepositoryOperations(ctrl)
	git.EXPECT().GetLocalRepo().Return(repo, nil)
	git.EXPECT().GetRepoInfo(repo).Return(gitops.RepoInfo{RepoUrl: "https://github.com/org/repo", RepoName: "repo", RepoOwner: "org", RepoHost: "github.com"}, nil)
	loader := cfg.NewMockLoader(ctrl)
	loader.EXPECT().InitCliConfig(gomock.Any(), false).Return(config, nil)
	factory := pro.NewMockClientFactory(ctrl)
	factory.EXPECT().NewClient(gomock.Any()).Return(&pro.AtmosProAPIClient{BaseURL: server.URL, BaseAPIEndpoint: "api", APIToken: "dummy"}, nil)
	require.NoError(t, uploadInstancesWithDeps(instances, git, loader, factory))
	request := <-requests
	require.Len(t, request.Instances, 1)
	got := request.Instances[0]
	require.Equal(t, "inventoryscript", got.ComponentType)
	require.Equal(t, "prod", got.Stack)
	require.Equal(t, "app", got.Component)
}
