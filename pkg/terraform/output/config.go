package output

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	provSource "github.com/cloudposse/atmos/pkg/provisioner/source"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// ComponentConfig holds validated configuration for terraform output execution.
type ComponentConfig struct {
	// BaseEnvironment is the authoritative sanitized identity environment when non-nil.
	BaseEnvironment []string
	// ReadOnlyState prevents output lookups from creating absent workspaces.
	ReadOnlyState bool
	// Executable is the path to the terraform/opentofu executable.
	Executable string
	// Workspace is the terraform workspace name.
	Workspace string
	// ComponentPath is the path to the component directory.
	ComponentPath string
	// BackendType is the backend type (e.g., "s3", "gcs", "azurerm").
	BackendType string
	// Backend contains the backend configuration.
	Backend map[string]any
	// Providers contains provider overrides.
	Providers map[string]any
	// Env contains environment variables from the component.
	Env map[string]any
	// AutoGenerateBackend indicates whether to auto-generate backend.tf.json.
	AutoGenerateBackend bool
	// InitMode is the effective components.terraform.init.mode policy (see
	// schema.Terraform.EffectiveInitMode): whether Atmos runs `terraform init` at
	// all before resolving outputs.
	InitMode schema.TerraformInitMode
	// InitReconfigure is the effective components.terraform.init.reconfigure policy
	// (see schema.Terraform.EffectiveInitReconfigure): when `-reconfigure` is added
	// to `terraform init`.
	InitReconfigure schema.TerraformInitReconfigure
	// InitUpgrade is the effective components.terraform.init.upgrade policy (see
	// schema.Terraform.EffectiveInitUpgrade): when `-upgrade` is added to
	// `terraform init`.
	InitUpgrade schema.TerraformInitUpgrade
	// WorkdirReprovisioned indicates a JIT workdir was freshly synced this run
	// (ensureWorkdirProvisioned found no prior copy on disk). A fresh workdir has
	// no .terraform/ directory, so init must run unconditionally — this forces
	// autoinit.Decide via Request.Force rather than trusting a stale fingerprint.
	WorkdirReprovisioned bool
	// AutoProvisionWorkdirForOutputs controls whether the executor auto-provisions
	// JIT working directories before terraform init.
	AutoProvisionWorkdirForOutputs bool
	// PassVars mirrors components.terraform.init.pass_vars. When true, the
	// component's vars are exported as TF_VAR_* so that `terraform init` can
	// resolve init-time variable dependencies (e.g. a module `version` bound to
	// var.foo) while resolving !terraform.output. See issue #1412.
	PassVars bool
	// Vars holds the component's resolved vars section, used to build TF_VAR_*
	// environment variables when PassVars is true.
	Vars map[string]any
}

// IsComponentProcessable determines if a component should be processed for terraform output.
// Returns (enabled, abstract) flags from the component's metadata and vars sections.
func IsComponentProcessable(sections map[string]any) (enabled bool, abstract bool) {
	defer perf.Track(nil, "output.IsComponentProcessable")()

	abstract = false
	enabled = true

	// Check metadata section for abstract flag.
	if metadataSection, ok := sections[cfg.MetadataSectionName]; ok {
		if metadata, ok := metadataSection.(map[string]any); ok {
			abstract = isComponentAbstract(metadata)
		}
	}

	// Check vars section for enabled flag.
	if varsSection, ok := sections[cfg.VarsSectionName]; ok {
		if vars, ok := varsSection.(map[string]any); ok {
			enabled = isComponentEnabled(vars)
		}
	}

	return enabled, abstract
}

// isComponentAbstract checks if the component metadata indicates it's abstract.
func isComponentAbstract(metadataSection map[string]any) bool {
	if metadataType, ok := metadataSection["type"].(string); ok {
		return metadataType == "abstract"
	}
	return false
}

// isComponentEnabled checks if the component vars section indicates it's enabled.
func isComponentEnabled(varsSection map[string]any) bool {
	if enabled, ok := varsSection["enabled"].(bool); ok {
		return enabled
	}
	return true // Default to enabled if not specified.
}

// extractRequiredFields extracts required fields from sections into config.
func extractRequiredFields(atmosConfig *schema.AtmosConfiguration, sections map[string]any, component, stack string, config *ComponentConfig) error {
	if err := extractCommandFields(sections, component, stack, config); err != nil {
		return err
	}

	// Extract component_path (required).
	componentPath, err := extractComponentPath(atmosConfig, sections, component, stack)
	if err != nil {
		return err
	}
	config.ComponentPath = componentPath

	return nil
}

// extractCommandFields extracts the executable and workspace every output read requires.
func extractCommandFields(sections map[string]any, component, stack string, config *ComponentConfig) error {
	// Extract executable (required).
	executable, ok := sections[cfg.CommandSectionName].(string)
	if !ok {
		return errUtils.Build(errUtils.ErrMissingExecutable).
			WithExplanationf("Component '%s' in stack '%s'.", component, stack).
			Err()
	}
	config.Executable = executable

	// Extract workspace (required).
	workspace, ok := sections[cfg.WorkspaceSectionName].(string)
	if !ok {
		return errUtils.Build(errUtils.ErrMissingWorkspace).
			WithExplanationf("Component '%s' in stack '%s'.", component, stack).
			Err()
	}
	config.Workspace = workspace

	return nil
}

// extractComponentPath extracts and resolves the absolute component path from sections.
// It uses utils.GetComponentPath to ensure consistent path resolution across the codebase.
func extractComponentPath(atmosConfig *schema.AtmosConfiguration, sections map[string]any, component, stack string) (string, error) {
	// Validate component_info exists.
	componentInfo, ok := sections["component_info"]
	if !ok {
		return "", errUtils.Build(errUtils.ErrMissingComponentInfo).
			WithExplanationf("Component '%s' in stack '%s'.", component, stack).
			Err()
	}

	componentInfoMap, ok := componentInfo.(map[string]any)
	if !ok {
		return "", errUtils.Build(errUtils.ErrInvalidComponentInfoS).
			WithExplanationf("Component '%s' in stack '%s'.", component, stack).
			Err()
	}

	// Get component type (terraform, helmfile, etc.).
	componentType, ok := componentInfoMap["component_type"].(string)
	if !ok {
		componentType = "terraform" // Default to terraform for backward compatibility.
	}

	// Get the base component name (the actual component, not the stack component name).
	// This handles derived components correctly.
	baseComponent, _ := sections[cfg.ComponentSectionName].(string)
	if baseComponent == "" {
		return "", errUtils.Build(errUtils.ErrMissingComponentPath).
			WithExplanationf("Component '%s' in stack '%s' has no base component defined.", component, stack).
			Err()
	}

	// Get component folder prefix if it exists in metadata.
	componentFolderPrefix := ""
	if metadata, ok := sections[cfg.MetadataSectionName].(map[string]any); ok {
		if prefix, ok := metadata["component_folder_prefix"].(string); ok {
			componentFolderPrefix = prefix
		}
	}

	// A stack-level `components.terraform.base_path` selects the folder that holds the component.
	if componentType == cfg.TerraformComponentType {
		track, err := basepath.FromSection(atmosConfig, sections)
		if err != nil {
			return "", err
		}
		componentFolderPrefix = basepath.Join(track, componentFolderPrefix)
	}

	// Use utils.GetComponentPath for consistent path resolution.
	// This ensures proper handling of BasePath, environment variables, and absolute paths.
	componentPath, err := u.GetComponentPath(atmosConfig, componentType, componentFolderPrefix, baseComponent)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrMissingComponentPath).
			WithCause(err).
			WithExplanationf("Component '%s' in stack '%s'.", component, stack).
			Err()
	}

	// When workdir provisioning is active, all terraform operations must target the
	// workdir, not the base component directory. The workdir path is deterministic
	// (built from basePath + componentType + stack + instance name) so we can
	// reconstruct it here even when _workdir_path is absent from freshly-described
	// sections (e.g. during hook execution where DescribeComponent is called fresh).
	if !provWorkdir.IsWorkdirEnabled(sections) {
		return componentPath, nil
	}
	return outputWorkdirPath(atmosConfig, componentType, component, stack, sections)
}

// outputWorkdirPath resolves a provisioned output directory without falling back to its source.
func outputWorkdirPath(atmosConfig *schema.AtmosConfiguration, componentType, component, stack string, sections map[string]any) (string, error) {
	if provSource.HasSource(sections) {
		target, err := provSource.ResolveTarget(atmosConfig, componentType, component, sections)
		if err != nil {
			return "", err
		}
		return target.Dir, nil
	}
	basePath := atmosConfig.BasePath
	if basePath == "" {
		basePath = "."
	}
	// Propagate path validation errors rather than redirecting Terraform to the source
	// directory, which could mix stacks or reuse the wrong local state.
	return provWorkdir.BuildPath(basePath, componentType, component, stack, sections)
}

// extractOptionalFields extracts optional fields from sections into config.
func extractOptionalFields(sections map[string]any, config *ComponentConfig) {
	if backendType, ok := sections[cfg.BackendTypeSectionName].(string); ok {
		config.BackendType = backendType
	}
	if backend, ok := sections[cfg.BackendSectionName].(map[string]any); ok {
		config.Backend = backend
	}
	if providers, ok := sections[cfg.ProvidersSectionName].(map[string]any); ok {
		config.Providers = providers
	}
	if env, ok := sections[cfg.EnvSectionName].(map[string]any); ok {
		config.Env = env
	}
	if vars, ok := sections[cfg.VarsSectionName].(map[string]any); ok {
		config.Vars = vars
	}
}

// ExtractComponentConfig extracts and validates component configuration from sections.
// Returns an error with appropriate sentinel if required fields are missing.
// The autoGenerateBackend and init.* policy flags are read directly from atmosConfig,
// the latter via the Effective* accessors so the legacy init_run_reconfigure setting
// keeps working.
func ExtractComponentConfig(atmosConfig *schema.AtmosConfiguration, sections map[string]any, component, stack string) (*ComponentConfig, error) {
	defer perf.Track(atmosConfig, "output.ExtractComponentConfig")()

	config := newComponentConfig(atmosConfig, sections)
	if err := extractRequiredFields(atmosConfig, sections, component, stack, config); err != nil {
		return nil, err
	}

	extractOptionalFields(sections, config)

	return config, nil
}

// extractConfigurationStateConfig extracts what a plugin-owned state read needs. That read runs
// in a scratch or the unit's own initialized directory, never in the component's execution
// workdir, so the workdir path is not resolved and its configuration cannot fail the read.
func extractConfigurationStateConfig(atmosConfig *schema.AtmosConfiguration, sections map[string]any, component, stack string) (*ComponentConfig, error) {
	config := newComponentConfig(atmosConfig, sections)
	if err := extractCommandFields(sections, component, stack, config); err != nil {
		return nil, err
	}
	extractOptionalFields(sections, config)
	return config, nil
}

// newComponentConfig applies the project-wide output defaults.
func newComponentConfig(atmosConfig *schema.AtmosConfiguration, sections map[string]any) *ComponentConfig {
	return &ComponentConfig{
		AutoGenerateBackend:            schema.GenerateBackendFileForSection(atmosConfig, sections),
		InitMode:                       atmosConfig.Components.Terraform.EffectiveInitMode(),
		InitReconfigure:                atmosConfig.Components.Terraform.EffectiveInitReconfigure(),
		InitUpgrade:                    atmosConfig.Components.Terraform.EffectiveInitUpgrade(),
		AutoProvisionWorkdirForOutputs: atmosConfig.Components.Terraform.AutoProvisionWorkdirForOutputs,
		PassVars:                       atmosConfig.Components.Terraform.Init.PassVars,
	}
}

// ValidateBackendConfig validates that backend configuration is complete for backend generation.
func ValidateBackendConfig(config *ComponentConfig, component, stack string) error {
	defer perf.Track(nil, "output.ValidateBackendConfig")()

	if config.BackendType == "" {
		return errUtils.Build(errUtils.ErrBackendFileGeneration).
			WithExplanationf("Component '%s' in stack '%s' has an invalid 'backend_type' section.", component, stack).
			Err()
	}

	if config.Backend == nil {
		return errUtils.Build(errUtils.ErrBackendFileGeneration).
			WithExplanationf("Component '%s' in stack '%s' has an invalid 'backend' section.", component, stack).
			Err()
	}

	return nil
}

// GetComponentInfo returns a formatted string for logging purposes.
func GetComponentInfo(component, stack string) string {
	defer perf.Track(nil, "output.GetComponentInfo")()

	return fmt.Sprintf("component %q in stack %q", component, stack)
}
