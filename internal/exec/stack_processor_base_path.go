package exec

import (
	"fmt"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/component/basepath"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// terraformStackBasePath is the stack-level `components.terraform.base_path` setting of one stack.
type terraformStackBasePath struct {
	// Value is the setting as written in the stack manifest, or empty when the stack does not set it.
	value string
	// ComponentsDir is the directory that holds the stack's Terraform components.
	componentsDir string
}

// splitTerraformStackBasePath separates the stack-level `components.terraform.base_path` setting from the
// stack's Terraform components and validates it.
//
// It returns the setting with the directory that holds the stack's components, and the components without
// the setting. When the stack does not set it, the directory is terraformComponentsBasePath.
func splitTerraformStackBasePath(
	atmosConfig *schema.AtmosConfiguration,
	components map[string]any,
	terraformComponentsBasePath string,
	stackName string,
) (terraformStackBasePath, map[string]any, error) {
	result := terraformStackBasePath{componentsDir: terraformComponentsBasePath}

	value, rest, err := basepath.Split(components)
	if err != nil {
		return result, nil, fmt.Errorf("%w in the stack '%s'", err, stackName)
	}
	if value == "" {
		return result, rest, nil
	}

	track, err := basepath.Track(atmosConfig.BasePathAbsolute, atmosConfig.TerraformDirAbsolutePath, value)
	if err != nil {
		return result, nil, fmt.Errorf("%w in the stack '%s'", err, stackName)
	}

	result.value = value
	result.componentsDir = filepath.Join(terraformComponentsBasePath, filepath.FromSlash(track))
	return result, rest, nil
}

// applyTerraformStackBasePath prepends the track folder of a stack-level `components.terraform.base_path`
// to the component folder used to resolve a Terraform component's directory.
func applyTerraformStackBasePath(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	if info.ComponentType != cfg.TerraformComponentType {
		return nil
	}
	track, err := basepath.FromSection(atmosConfig, info.ComponentSection)
	if err != nil {
		return fmt.Errorf("%w in the stack '%s'", err, info.Stack)
	}
	info.ComponentFolderPrefix = basepath.Join(track, info.ComponentFolderPrefix)
	return nil
}
