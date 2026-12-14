package exec

import (
	"fmt"
	"path/filepath"

	terraformcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	log "github.com/cloudposse/atmos/pkg/logger"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// constructTerraformComponentWorkingDir delegates to the Terraform component.
func constructTerraformComponentWorkingDir(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	return terraformcomponent.ConstructTerraformComponentWorkingDir(atmosConfig, info)
}

// constructTerraformComponentPlanfileName delegates to the Terraform component.
func constructTerraformComponentPlanfileName(info *schema.ConfigAndStacksInfo) string {
	return terraformcomponent.ConstructTerraformComponentPlanfileName(info)
}

// constructTerraformComponentVarfileName delegates to the Terraform component.
func constructTerraformComponentVarfileName(info *schema.ConfigAndStacksInfo) string {
	return terraformcomponent.ConstructTerraformComponentVarfileName(info)
}

// constructTerraformComponentVarfilePath delegates to the Terraform component.
func constructTerraformComponentVarfilePath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	return terraformcomponent.ConstructTerraformComponentVarfilePath(atmosConfig, info)
}

// constructTerraformComponentPlanfilePath delegates to the Terraform component.
func constructTerraformComponentPlanfilePath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	return terraformcomponent.ConstructTerraformComponentPlanfilePath(atmosConfig, info)
}

// constructHelmfileComponentWorkingDir constructs the working dir for a helmfile component in a stack.
func constructHelmfileComponentWorkingDir(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	// Check if a provisioner (source or workdir) set a workdir path.
	// This takes precedence over the standard component path.
	// Use filepath.FromSlash to normalize path separators for cross-platform compatibility.
	if workdirPath, ok := info.ComponentSection[provWorkdir.WorkdirPathKey].(string); ok && workdirPath != "" {
		return filepath.FromSlash(workdirPath)
	}

	// If we have a resolved absolute path, use GetComponentPath.
	// Otherwise, just construct the path directly (for tests and simple cases).
	if atmosConfig.HelmfileDirAbsolutePath != "" {
		path, err := u.GetComponentPath(atmosConfig, "helmfile", info.ComponentFolderPrefix, info.FinalComponent)
		if err == nil {
			return path
		}
		// Log error but still try to return something.
		log.Debug("Failed to resolve component path, falling back to construction", "error", err)
	}

	// Direct path construction without converting to absolute.
	// This maintains compatibility with tests that use simple paths.
	return filepath.Join(
		atmosConfig.BasePath,
		atmosConfig.Components.Helmfile.BasePath,
		info.ComponentFolderPrefix,
		info.FinalComponent,
	)
}

// constructHelmfileComponentVarfileName constructs the varfile name for a helmfile component in a stack.
func constructHelmfileComponentVarfileName(info *schema.ConfigAndStacksInfo) string {
	var varFile string
	if len(info.ComponentFolderPrefixReplaced) == 0 {
		varFile = fmt.Sprintf("%s-%s.helmfile.vars.yaml", info.ContextPrefix, info.Component)
	} else {
		varFile = fmt.Sprintf("%s-%s-%s.helmfile.vars.yaml", info.ContextPrefix, info.ComponentFolderPrefixReplaced, info.Component)
	}
	return varFile
}

// constructHelmfileComponentVarfilePath constructs the varfile path for a helmfile component in a stack.
func constructHelmfileComponentVarfilePath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	return filepath.Join(
		constructHelmfileComponentWorkingDir(atmosConfig, info),
		constructHelmfileComponentVarfileName(info),
	)
}

// constructPackerComponentVarfileName constructs the varfile name for a Packer component in a stack.
func constructPackerComponentVarfileName(info *schema.ConfigAndStacksInfo) string {
	var varFile string
	if len(info.ComponentFolderPrefixReplaced) == 0 {
		varFile = fmt.Sprintf("%s-%s.packer.vars.json", info.ContextPrefix, info.Component)
	} else {
		varFile = fmt.Sprintf("%s-%s-%s.packer.vars.json", info.ContextPrefix, info.ComponentFolderPrefixReplaced, info.Component)
	}
	return varFile
}

// constructPackerComponentVarfilePath constructs the varfile path for a Packer component in a stack.
func constructPackerComponentVarfilePath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	return filepath.Join(
		constructPackerComponentWorkingDir(atmosConfig, info),
		constructPackerComponentVarfileName(info),
	)
}

// constructPackerComponentWorkingDir constructs the working dir for a Packer component in a stack.
func constructPackerComponentWorkingDir(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	// Check if a provisioner (source or workdir) set a workdir path.
	// This takes precedence over the standard component path.
	// Use filepath.FromSlash to normalize path separators for cross-platform compatibility.
	if workdirPath, ok := info.ComponentSection[provWorkdir.WorkdirPathKey].(string); ok && workdirPath != "" {
		return filepath.FromSlash(workdirPath)
	}

	// If we have a resolved absolute path, use GetComponentPath.
	// Otherwise, just construct the path directly (for tests and simple cases).
	if atmosConfig.PackerDirAbsolutePath != "" {
		path, err := u.GetComponentPath(atmosConfig, "packer", info.ComponentFolderPrefix, info.FinalComponent)
		if err == nil {
			return path
		}
		// Log error but still try to return something.
		log.Debug("Failed to resolve component path, falling back to construction", "error", err)
	}

	// Direct path construction without converting to absolute.
	// This maintains compatibility with tests that use simple paths.
	return filepath.Join(
		atmosConfig.BasePath,
		atmosConfig.Components.Packer.BasePath,
		info.ComponentFolderPrefix,
		info.FinalComponent,
	)
}

// constructNativeComponentWorkingDir constructs the component directory for a native
// Kubernetes or Helm component in a stack. A workdir path set by a provisioner takes
// precedence over the configured component base path.
func constructNativeComponentWorkingDir(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, componentType string) string {
	if workdirPath, ok := info.ComponentSection[provWorkdir.WorkdirPathKey].(string); ok && workdirPath != "" {
		return filepath.FromSlash(workdirPath)
	}

	path, err := u.GetComponentPath(atmosConfig, componentType, info.ComponentFolderPrefix, info.FinalComponent)
	if err != nil {
		log.Debug("Failed to resolve component path", "component_type", componentType, "error", err)
		return ""
	}
	return path
}
