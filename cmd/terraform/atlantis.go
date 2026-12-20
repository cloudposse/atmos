package terraform

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/ci"
	runner "github.com/cloudposse/atmos/pkg/ci/providers/atlantis"
	tfcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/planout"
)

// Read only Atlantis step variables, independently of Atmos configuration files.
func atlantisEnv() *viper.Viper {
	v := viper.New()
	v.AutomaticEnv()
	return v
}

func atlantisStep(cmd *cobra.Command) bool {
	return (cmd.Name() == "plan" || cmd.Name() == "apply") && runner.Active() && ci.ModeEnabled(cmd)
}

func atlantisProjectFromEnv(env *viper.Viper) atlantis.Project {
	return atlantis.Project{
		Name:            env.GetString("PROJECT_NAME"),
		Dir:             env.GetString("REPO_REL_DIR"),
		Workspace:       env.GetString("WORKSPACE"),
		Template:        env.GetString(atlantis.ProjectTemplateEnv),
		DefaultTemplate: env.GetString(atlantis.DefaultProjectTemplateEnv),
		Scope:           env.GetString(atlantis.ProjectScopeEnv),
	}
}

func resolveAtlantisTarget(cmd *cobra.Command, info *schema.ConfigAndStacksInfo) error {
	if !atlantisStep(cmd) || info.ComponentFromArg != "" {
		return nil
	}
	config, err := cfg.InitCliConfig(*info, true)
	if err != nil {
		return err
	}
	stacks, _, _, err := e.FindStacksMap(&config, false)
	if err != nil {
		return err
	}
	selected := atlantisProjectFromEnv(atlantisEnv())
	component, stack, err := atlantis.ResolveProject(&config, stacks, e.NamingResolver(), &selected)
	if err != nil {
		return err
	}
	if info.Stack != "" && info.Stack != stack {
		return fmt.Errorf("%w: Atlantis project %q targets stack %q", errUtils.ErrAtlantisRepositoryConfig, selected.Name, stack)
	}
	info.ComponentFromArg, info.Stack = component, stack
	return cmd.Flags().Set("stack", stack)
}

func atlantisPlanArgs(info *schema.ConfigAndStacksInfo, plan string) {
	args := info.AdditionalArgsAndFlags
	if !slices.ContainsFunc(args, func(s string) bool {
		key, _, _ := strings.Cut(s, "=")
		return key == "-input" || key == "--input"
	}) {
		args = append(args, "-input=false")
	}
	if !planout.Contains(args) && info.PlanSkipPlanfile != "true" {
		args = append(args, "-out="+plan)
	}
	info.AdditionalArgsAndFlags = args
}

func routeAtlantisPlan(cmd *cobra.Command, info *schema.ConfigAndStacksInfo) (string, error) {
	if !atlantisStep(cmd) {
		return "", nil
	}
	env := atlantisEnv()
	plan := env.GetString("PLANFILE")
	if plan == "" {
		return "", fmt.Errorf("%w: Atlantis did not supply PLANFILE", errUtils.ErrAtlantisRepositoryConfig)
	}
	if cmd.Name() == "plan" {
		atlantisPlanArgs(info, plan)
		return "", nil
	}
	return routeAtlantisApply(info, plan, env)
}

func routeAtlantisApply(info *schema.ConfigAndStacksInfo, plan string, env *viper.Viper) (string, error) {
	guard := env.GetString("ATMOS_ATLANTIS_APPROVAL_DIR")
	if info.UseTerraformPlan || info.PlanFile != "" {
		if guard != "" {
			return "", fmt.Errorf("%w: reviewed apply cannot override PLANFILE", errUtils.ErrAtlantisRepositoryConfig)
		}
		return "", nil
	}
	info.UseTerraformPlan = true
	info.PlanFile = plan
	if guard == "" {
		return "", nil
	}
	revision, err := git.GetCurrentCommitSHA()
	if err != nil {
		return "", err
	}
	if revision != env.GetString("HEAD_COMMIT") {
		return "", fmt.Errorf("%w: Atlantis checkout changed", errUtils.ErrAtlantisRepositoryConfig)
	}
	// Flag parsing alone cannot distinguish a missing binding from an unmanaged plan.
	config, err := cfg.InitCliConfig(*info, true)
	if err != nil {
		return "", err
	}
	resolved, err := e.ProcessStacks(&config, *info, true, false, false, nil, nil)
	if err != nil {
		return "", err
	}
	snapshot, err := reviewedSnapshot(guard, revision, plan, &resolved)
	if err != nil {
		return "", err
	}
	info.PlanFile = snapshot
	return snapshot, nil
}

// Hash the exact bytes Terraform will read, then consume the approval atomically.
// Replanning can replace the original path even without a new Git revision.
func reviewedSnapshot(dir, revision, plan string, info *schema.ConfigAndStacksInfo) (string, error) {
	if err := validateReviewPaths(dir, revision, plan); err != nil {
		return "", err
	}
	private, err := os.MkdirTemp("", "atmos-reviewed-")
	if err != nil {
		return "", err
	}
	snapshot := filepath.Join(private, "reviewed.tfplan")
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(private)
		}
	}()
	digest, err := copyReviewedPlan(plan, snapshot)
	if err != nil {
		return "", err
	}
	if err := tfcomponent.SnapshotPlanRecord(plan, snapshot, info); err != nil {
		return "", err
	}
	if err := consumePlanApproval(dir, revision, digest); err != nil {
		return "", err
	}
	keep = true
	return snapshot, nil
}

func copyReviewedPlan(plan, snapshot string) ([]byte, error) {
	src, err := os.OpenInRoot(filepath.Dir(plan), filepath.Base(plan))
	if err != nil {
		return nil, err
	}
	defer src.Close()
	const snapshotMode = 0o600
	dst, err := os.OpenFile(snapshot, os.O_WRONLY|os.O_CREATE|os.O_EXCL, snapshotMode)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dst, hash), src)
	closeErr := dst.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return hash.Sum(nil), nil
}

func validateReviewPaths(dir, revision, plan string) error {
	if !filepath.IsAbs(plan) || !filepath.IsAbs(dir) || filepath.Clean(plan) != plan || filepath.Clean(dir) != dir || !filepath.IsLocal(revision) || filepath.Base(revision) != revision {
		return fmt.Errorf("%w: expected absolute Atlantis plan and approval paths", errUtils.ErrAtlantisRepositoryConfig)
	}
	return nil
}

func consumePlanApproval(dir, revision string, digest []byte) error {
	approvals, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer approvals.Close()
	marker := fmt.Sprintf("approved-%s-%x", revision, digest)
	fi, err := approvals.Lstat(marker)
	if err != nil || !fi.IsDir() {
		return fmt.Errorf("%w: plan changed or approval already consumed", errUtils.ErrAtlantisRepositoryConfig)
	}
	return approvals.Remove(marker)
}
