package terraform

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAtlantisPlanRouting(t *testing.T) {
	t.Setenv("ATLANTIS_TERRAFORM_VERSION", "1.10.0")
	t.Setenv("PULL_NUM", "7")
	t.Setenv("ATMOS_CI_WORKER_MODE", "true")
	t.Setenv("ATMOS_ATLANTIS_APPROVAL_DIR", "")
	t.Setenv("PLANFILE", "/tmp/plan with spaces")
	plan := &cobra.Command{Use: "plan"}
	apply := &cobra.Command{Use: "apply"}
	info := schema.ConfigAndStacksInfo{}
	_, err := routeAtlantisPlan(plan, &info)
	require.NoError(t, err)
	require.Equal(t, []string{"-input=false", "-out=/tmp/plan with spaces"}, info.AdditionalArgsAndFlags)
	info.AdditionalArgsAndFlags = []string{"-input=true", "-out=explicit"}
	_, err = routeAtlantisPlan(plan, &info)
	require.NoError(t, err)
	require.Equal(t, []string{"-input=true", "-out=explicit"}, info.AdditionalArgsAndFlags)
	info = schema.ConfigAndStacksInfo{}
	_, err = routeAtlantisPlan(apply, &info)
	require.NoError(t, err)
	require.True(t, info.UseTerraformPlan)
	require.Equal(t, os.Getenv("PLANFILE"), info.PlanFile)
	info.PlanFile = "explicit"
	_, err = routeAtlantisPlan(apply, &info)
	require.NoError(t, err)
	require.Equal(t, "explicit", info.PlanFile)
	t.Setenv("PLANFILE", "")
	_, err = routeAtlantisPlan(apply, &schema.ConfigAndStacksInfo{})
	require.Error(t, err)
	t.Setenv("ATMOS_CI_WORKER_MODE", "false")
	require.False(t, atlantisStep(plan))
}

func TestAtlantisReviewedSnapshot(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "saved.tfplan")
	reviewed := []byte("reviewed")
	marker := filepath.Join(dir, fmt.Sprintf("approved-abc-%x", sha256.Sum256(reviewed)))
	require.NoError(t, os.Mkdir(marker, 0o700))
	require.NoError(t, os.WriteFile(plan, []byte("replacement"), 0o600))
	_, err := reviewedSnapshot(dir, "abc", plan, &schema.ConfigAndStacksInfo{})
	require.Error(t, err)
	require.DirExists(t, marker)
	require.NoError(t, os.WriteFile(plan, reviewed, 0o600))
	snapshot, err := reviewedSnapshot(dir, "abc", plan, &schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(snapshot)) })
	_, err = reviewedSnapshot(dir, "abc", plan, &schema.ConfigAndStacksInfo{})
	require.Error(t, err)
	require.NoError(t, os.WriteFile(plan, []byte("later"), 0o600))
	data, err := os.ReadFile(snapshot)
	require.NoError(t, err)
	require.Equal(t, reviewed, data)
}

func TestAtlantisRejectsUnsafeReviewPaths(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan")
	data := []byte("reviewed")
	require.NoError(t, os.WriteFile(plan, data, 0o600))
	marker := filepath.Join(dir, fmt.Sprintf("approved-abc-%x", sha256.Sum256(data)))
	require.NoError(t, os.Mkdir(marker, 0o700))
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(plan, link))
	for _, tc := range []struct{ dir, revision, plan string }{
		{dir, "abc", "plan"},
		{dir, "abc", dir + "/../" + filepath.Base(dir) + "/plan"},
		{dir, "abc", link},
		{".", "abc", plan},
		{dir, "../abc", plan},
	} {
		snapshot, err := reviewedSnapshot(tc.dir, tc.revision, tc.plan, &schema.ConfigAndStacksInfo{})
		require.Error(t, err)
		require.Empty(t, snapshot)
		require.DirExists(t, marker)
	}
}

func TestAtlantisInvalidRecordPreservesApproval(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "saved.tfplan")
	data := []byte("reviewed")
	require.NoError(t, os.WriteFile(plan, data, 0o600))
	marker := filepath.Join(dir, fmt.Sprintf("approved-abc-%x", sha256.Sum256(data)))
	require.NoError(t, os.Mkdir(marker, 0o700))
	info := &schema.ConfigAndStacksInfo{ComponentSettingsSection: map[string]any{
		"configuration": map[string]any{schema.ConfigurationOwnedKey: true},
	}}
	_, err := reviewedSnapshot(dir, "abc", plan, info)
	require.Error(t, err)
	require.DirExists(t, marker)
	require.NoError(t, os.WriteFile(plan+".atmos.json", []byte("invalid"), 0o600))
	_, err = reviewedSnapshot(dir, "abc", plan, info)
	require.Error(t, err)
	require.DirExists(t, marker)
}

func TestAtlantisProjectTemplateFromEnv(t *testing.T) {
	t.Setenv("PROJECT_NAME", "infra-dev")
	t.Setenv("REPO_REL_DIR", "infra")
	t.Setenv("WORKSPACE", "custom")
	t.Setenv("ATMOS_ATLANTIS_PROJECT_TEMPLATE", "infra")
	t.Setenv("ATMOS_ATLANTIS_DEFAULT_PROJECT_TEMPLATE", "default-infra")
	t.Setenv("ATMOS_ATLANTIS_PROJECT_SCOPE", `[["dev","app"]]`)
	selected := atlantisProjectFromEnv(atlantisEnv())
	require.Equal(t, "infra-dev", selected.Name)
	require.Equal(t, "infra", selected.Dir)
	require.Equal(t, "custom", selected.Workspace)
	require.Equal(t, "infra", selected.Template)
	require.Equal(t, "default-infra", selected.DefaultTemplate)
	require.Equal(t, `[["dev","app"]]`, selected.Scope)

	t.Setenv("ATMOS_ATLANTIS_PROJECT_TEMPLATE", "")
	require.Empty(t, atlantisProjectFromEnv(atlantisEnv()).Template)
}
