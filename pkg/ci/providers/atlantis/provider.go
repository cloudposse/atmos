// Package atlantis adapts Atlantis run steps to Atmos CI.
package atlantis

import (
	"io"
	"os"
	"strconv"

	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/ci/internal/provider"
	"github.com/cloudposse/atmos/pkg/ci/providers/generic"
	"github.com/cloudposse/atmos/pkg/perf"
)

type runner struct{ provider.Provider }

func init() { ci.Register(&runner{generic.NewProvider()}) }

func (r *runner) Name() string {
	defer perf.Track(nil, "atlantis.runner.Name")()
	return "atlantis"
}

func (r *runner) BindOutput(w io.Writer) provider.Provider {
	defer perf.Track(nil, "atlantis.runner.BindOutput")()
	if binder, ok := r.Provider.(provider.OutputBinder); ok {
		return &runner{binder.BindOutput(w)}
	}
	return r
}

// Active requires an Atlantis-specific variable. PLANFILE alone is not a CI signal.
func Active() bool {
	defer perf.Track(nil, "atlantis.Active")()
	number, err := strconv.Atoi(os.Getenv("PULL_NUM"))
	return err == nil && number > 0 && os.Getenv("ATLANTIS_TERRAFORM_VERSION") != ""
}

func (r *runner) Detect() bool {
	defer perf.Track(nil, "atlantis.runner.Detect")()
	return Active()
}

func (r *runner) Context() (*provider.Context, error) {
	defer perf.Track(nil, "atlantis.runner.Context")()
	number, err := strconv.Atoi(os.Getenv("PULL_NUM"))
	if err != nil {
		return nil, err
	}
	owner, name := os.Getenv("BASE_REPO_OWNER"), os.Getenv("BASE_REPO_NAME")
	head := os.Getenv("HEAD_BRANCH_NAME")
	return &provider.Context{
		Provider: r.Name(), Job: os.Getenv("PROJECT_NAME"), Actor: os.Getenv("PULL_AUTHOR"),
		Branch: head, SHA: os.Getenv("HEAD_COMMIT"), EventName: "pull_request",
		RepoOwner: owner, RepoName: name, Repository: owner + "/" + name,
		PullRequest: &provider.PRInfo{
			Number: number, HeadRef: head, BaseRef: os.Getenv("BASE_BRANCH_NAME"),
			Fork: owner != os.Getenv("HEAD_REPO_OWNER") || name != os.Getenv("HEAD_REPO_NAME"),
		},
	}, nil
}
