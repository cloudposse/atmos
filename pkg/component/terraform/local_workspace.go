package terraform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
	terraformadoption "github.com/cloudposse/atmos/pkg/terraform/adoption"
	"github.com/cloudposse/atmos/pkg/terraform/backend"
)

// A standalone adopted root already has a native workspace. Set it on the
// plan or apply process, including implicit init, so another terminal keeps its selection.
func scopeLocalWorkspace(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, directory string) error {
	workspace, ok := standaloneExecutionWorkspace(config, info)
	if !ok {
		return nil
	}
	dataDir := resolveDataDir(directory, effectiveDataDir(config, info))
	openTofu, err := terraformadoption.UsesOpenTofuForLocalState(ctx, directory, info.Command)
	if err != nil {
		return err
	}
	layout, err := backend.ResolveLocalStateWithOptions(directory, openTofu, backend.LocalStateOptions{
		DataDir: dataDir, UseCachedPaths: true, RejectBackendChange: true,
	})
	if errors.Is(err, backend.ErrNonLocalBackend) {
		return nil
	}
	if err != nil {
		return err
	}
	exists, err := localWorkspaceExists(layout.Workspaces, workspace)
	if err != nil || !exists {
		// Preserve normal implicit creation on a hand-authored first deployment.
		return err
	}
	if err := checkConfigurationWorkspace(info); err != nil {
		return err
	}
	// Standalone plans with a declared workspace use the backend in the root.
	// A missing Atmos init marker says nothing about its native backend cache.
	// Let the engine validate that cache on both the initial init and any retry.
	// The executor loads config by value for this invocation.
	if info.SubCommand == "plan" && config.Components.Terraform.EffectiveInitReconfigure() == schema.TerraformInitReconfigureAuto {
		config.Components.Terraform.Init.Reconfigure = schema.TerraformInitReconfigureNever
	}
	info.ComponentEnvList = append(info.ComponentEnvList, "TF_WORKSPACE="+workspace)
	return nil
}

func localWorkspaceExists(workspacesDir, workspace string) (bool, error) {
	if workspace == "default" {
		return true, nil
	}
	_, err := os.Stat(filepath.Join(workspacesDir, workspace))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: inspect workspace %q: %w", errUtils.ErrTerraformWorkspaceOp, workspace, err)
	}
	return true, nil
}

func standaloneExecutionWorkspace(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (string, bool) {
	workspace, _ := info.ComponentMetadataSection["terraform_workspace"].(string)
	root, _ := info.ComponentMetadataSection["component"].(string)
	scoped := info.SubCommand == "plan" || info.SubCommand == subcommandApply || info.SubCommand == subcommandDeploy
	return workspace, scoped && !config.Components.Terraform.AutoGenerateBackendFile &&
		stackadoption.StandaloneStacks(&config.Stacks) && !schema.ConfigurationOwned(info.ComponentSettingsSection) &&
		root != "" && workspace != "" && workspace == info.TerraformWorkspace
}

func hasScopedWorkspace(info *schema.ConfigAndStacksInfo) bool {
	workspace, _ := envListLookup(info.ComponentEnvList)("TF_WORKSPACE")
	return workspace != ""
}
