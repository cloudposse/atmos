package atlantis

import (
	"io"
	"testing"

	"github.com/cloudposse/atmos/pkg/ci/providers/generic"
	"github.com/stretchr/testify/require"
)

func TestAtlantisRunContext(t *testing.T) {
	t.Setenv("PLANFILE", "/tmp/plan")
	t.Setenv("PULL_NUM", "42")
	t.Setenv("ATLANTIS_TERRAFORM_VERSION", "")
	require.False(t, Active())
	t.Setenv("ATLANTIS_TERRAFORM_VERSION", "1.10.0")
	t.Setenv("PROJECT_NAME", "demo-hello")
	t.Setenv("BASE_REPO_OWNER", "author")
	t.Setenv("BASE_REPO_NAME", "hello")
	t.Setenv("HEAD_REPO_OWNER", "other")
	r := (&runner{generic.NewProvider()}).BindOutput(io.Discard)
	require.True(t, r.Detect())
	ctx, err := r.Context()
	require.NoError(t, err)
	require.Equal(t, "atlantis", ctx.Provider)
	require.Equal(t, "author/hello", ctx.Repository)
	require.Equal(t, 42, ctx.PullRequest.Number)
	require.True(t, ctx.PullRequest.Fork)
	require.Equal(t, "demo-hello", ctx.Job)
}
