package exec

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	cfnmanifest "github.com/cloudposse/atmos/pkg/component/aws/cloudformation/manifest"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// extractComponentSections extracts all component sections (vars, settings, env, etc.).
//
//nolint:gocognit,nestif,revive,cyclop,funlen // Extracts multiple configuration sections with type-specific handling.
func extractComponentSections(opts *ComponentProcessorOptions, result *ComponentProcessorResult) error {
	defer perf.Track(opts.AtmosConfig, "exec.extractComponentSections")()

	explicitTags, err := u.ExplicitYAMLTags(opts.AtmosConfig)
	if err != nil {
		return err
	}

	// Sections set to `!unset` are treated as absent here and recorded so the final merge
	// drops the inherited and global layers for them. The caller's options stay untouched.
	if componentMap, unsetSections := splitUnsetSections(opts.ComponentMap, explicitTags); len(unsetSections) > 0 {
		result.ComponentUnsetSections = unsetSections
		stripped := *opts
		stripped.ComponentMap = componentMap
		opts = &stripped
	}

	// Extract vars section.
	if i, ok := opts.ComponentMap[cfg.VarsSectionName]; ok {
		componentVars, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.vars' in the file '%s'", errUtils.ErrInvalidComponentVars, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentVars = componentVars
	}

	// Extract locals section (for template processing, not passed to terraform/helmfile).
	if i, ok := opts.ComponentMap[cfg.LocalsSectionName]; ok {
		componentLocals, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.locals' in the file '%s'", errUtils.ErrInvalidComponentLocals, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentLocals = componentLocals
	}

	// Extract settings section.
	if i, ok := opts.ComponentMap[cfg.SettingsSectionName]; ok {
		componentSettings, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.settings' in the file '%s'", errUtils.ErrInvalidComponentSettings, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentSettings = componentSettings

		// Terraform-specific: validate spacelift settings.
		if opts.ComponentType == cfg.TerraformComponentType {
			if i, ok := componentSettings["spacelift"]; ok {
				_, ok = i.(map[string]any)
				if !ok {
					return fmt.Errorf("%w: 'components.%s.%s.settings.spacelift' in the file '%s'", errUtils.ErrInvalidSpaceLiftSettings, opts.ComponentType, opts.Component, opts.StackName)
				}
			}
		}
	}

	// Extract env section.
	if i, ok := opts.ComponentMap[cfg.EnvSectionName]; ok {
		componentEnv, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.env' in the file '%s'", errUtils.ErrInvalidComponentEnv, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentEnv = componentEnv
	}

	// Terraform-specific: extract providers section.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.ProvidersSectionName]; ok {
			componentProviders, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.providers' in the file '%s'", errUtils.ErrInvalidComponentProviders, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentProviders = componentProviders
		} else {
			result.ComponentProviders = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Terraform component mocks are literal output values used only when the
	// caller explicitly selects --use-mocks.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.MocksSectionName]; ok {
			componentMocks, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.mocks' in the file '%s'", errUtils.ErrInvalidConfig, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentMocks = componentMocks
		}
	}

	// Terraform-specific: extract required_providers section (DEV-3124).
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.RequiredProvidersSectionName]; ok {
			componentRequiredProviders, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.required_providers' in the file '%s'", errUtils.ErrInvalidComponentRequiredProviders, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentRequiredProviders = componentRequiredProviders
		} else {
			result.ComponentRequiredProviders = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Terraform-specific: extract required_version section (DEV-3124).
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.RequiredVersionSectionName]; ok {
			componentRequiredVersion, ok := i.(string)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.required_version' in the file '%s'", errUtils.ErrInvalidComponentRequiredVersion, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentRequiredVersion = componentRequiredVersion
		}
	}

	// Extract hooks section for component types with lifecycle hooks.
	if supportsComponentHooks(opts.ComponentType) {
		if i, ok := opts.ComponentMap[cfg.HooksSectionName]; ok {
			componentHooks, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.hooks' in the file '%s'", errUtils.ErrInvalidComponentHooks, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentHooks = componentHooks
		} else {
			result.ComponentHooks = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Terraform-specific: extract test section.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.TestSectionName]; ok {
			componentTest, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.test' in the file '%s'", errUtils.ErrInvalidConfig, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentTest = componentTest
		}
	}

	// Extract secrets section (declarations). Available for all component types.
	if i, ok := opts.ComponentMap[cfg.SecretsSectionName]; ok {
		componentSecrets, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.secrets' in the file '%s'", errUtils.ErrInvalidComponentSecrets, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentSecrets = componentSecrets
	}

	// Extract auth section.
	if i, ok := opts.ComponentMap[cfg.AuthSectionName]; ok {
		componentAuth, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.auth' in the file '%s'", errUtils.ErrInvalidComponentAuth, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentAuth = componentAuth
	} else {
		result.ComponentAuth = make(map[string]any, componentSmallMapCapacity)
	}

	// Extract retry section (component-level).  The value is kept as a raw map here so it
	// can be deep-merged with any base-component retry config; decoding to the typed
	// schema.RetryConfig happens after the final merge.
	if i, ok := opts.ComponentMap[cfg.RetrySectionName]; ok {
		componentRetry, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.retry' in the file '%s'", errUtils.ErrInvalidConfig, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentRetry = componentRetry
	}

	// Extract provision section (for workdir provisioning).
	if supportsSourceProvision(opts.ComponentType) {
		if i, ok := opts.ComponentMap[cfg.ProvisionSectionName]; ok {
			componentProvision, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.provision' in the file '%s'", errUtils.ErrInvalidComponentProvision, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentProvision = componentProvision
		} else {
			result.ComponentProvision = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Extract metadata section.
	if i, ok := opts.ComponentMap[cfg.MetadataSectionName]; ok {
		componentMetadata, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.metadata' in the file '%s'", errUtils.ErrInvalidComponentMetadata, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentMetadata = componentMetadata
	}

	// Extract dependencies section (for toolchain tool dependencies).
	if i, ok := opts.ComponentMap[cfg.DependenciesSectionName]; ok {
		componentDependencies, ok := i.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.dependencies' in the file '%s'", errUtils.ErrInvalidComponentDependencies, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentDependencies = componentDependencies
	}

	// Terraform-specific: extract backend configuration.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.BackendTypeSectionName]; ok {
			componentBackendType, ok := i.(string)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.backend_type' in the file '%s'", errUtils.ErrInvalidComponentBackendType, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentBackendType = componentBackendType
		}

		if i, ok := opts.ComponentMap[cfg.BackendSectionName]; ok {
			componentBackendSection, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.backend' in the file '%s'", errUtils.ErrInvalidComponentBackend, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentBackendSection = componentBackendSection
		} else {
			result.ComponentBackendSection = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Terraform-specific: extract remote state backend configuration.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.RemoteStateBackendTypeSectionName]; ok {
			componentRemoteStateBackendType, ok := i.(string)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.remote_state_backend_type' in the file '%s'", errUtils.ErrInvalidComponentRemoteStateBackendType, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentRemoteStateBackendType = componentRemoteStateBackendType
		}

		if i, ok := opts.ComponentMap[cfg.RemoteStateBackendSectionName]; ok {
			componentRemoteStateBackendSection, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.remote_state_backend' in the file '%s'", errUtils.ErrInvalidComponentRemoteStateBackend, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentRemoteStateBackendSection = componentRemoteStateBackendSection
		} else {
			result.ComponentRemoteStateBackendSection = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Extract source configuration.
	if supportsSourceProvision(opts.ComponentType) {
		if i, ok := opts.ComponentMap[cfg.SourceSectionName]; ok {
			componentSourceSection, ok := normalizeComponentSourceSection(i)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.source' in the file '%s'", errUtils.ErrInvalidComponentSource, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentSourceSection = componentSourceSection
		} else {
			result.ComponentSourceSection = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Extract the executable command.
	if i, ok := opts.ComponentMap[cfg.CommandSectionName]; ok {
		componentCommand, ok := i.(string)
		if !ok {
			return fmt.Errorf("%w: 'components.%s.%s.command' in the file '%s'", errUtils.ErrInvalidComponentCommand, opts.ComponentType, opts.Component, opts.StackName)
		}
		result.ComponentCommand = componentCommand
	}

	// Extract generate section for file generation.
	if supportsGenerate(opts.ComponentType) {
		if i, ok := opts.ComponentMap[cfg.GenerateSectionName]; ok {
			componentGenerate, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.generate' in the file '%s'", errUtils.ErrInvalidComponentGenerate, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentGenerate = componentGenerate
		} else {
			result.ComponentGenerate = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Extract flags section (terraform CLI execution flag defaults). Terraform-only —
	// no helmfile/packer equivalent.
	if opts.ComponentType == cfg.TerraformComponentType {
		if i, ok := opts.ComponentMap[cfg.FlagsSectionName]; ok {
			componentFlags, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.flags' in the file '%s'", errUtils.ErrInvalidComponentFlags, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentFlags = componentFlags
		} else {
			result.ComponentFlags = make(map[string]any, componentSmallMapCapacity)
		}
	}

	// Kubernetes-specific manifest/render sections.
	if opts.ComponentType == cfg.KubernetesComponentType {
		if i, ok := opts.ComponentMap[cfg.ProviderSectionName]; ok {
			componentProvider, ok := i.(string)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.provider' in the file '%s'", errUtils.ErrInvalidConfig, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentProvider = componentProvider
		}

		if i, ok := opts.ComponentMap[cfg.PathsSectionName]; ok {
			result.ComponentPaths = i
		}

		if i, ok := opts.ComponentMap[cfg.ManifestsSectionName]; ok {
			result.ComponentManifests = i
		}

		if i, ok := opts.ComponentMap[cfg.ValidateSectionName]; ok {
			result.ComponentValidate = i
		}

		if i, ok := opts.ComponentMap[cfg.RenderSectionName]; ok {
			componentRender, ok := i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: 'components.%s.%s.render' in the file '%s'", errUtils.ErrInvalidConfig, opts.ComponentType, opts.Component, opts.StackName)
			}
			result.ComponentRender = componentRender
		}
	}

	// Native Helm component fields are captured as a single bag and deep-merged
	// with base-component inheritance in mergeComponentConfigurations.
	if opts.ComponentType == cfg.HelmComponentType {
		result.ComponentHelm = extractHelmComponentSection(opts.ComponentMap)
	}

	// Native aws/cloudformation component fields are captured as a single bag
	// and deep-merged with base-component inheritance in mergeComponentConfigurations.
	if opts.ComponentType == cfg.CloudFormationComponentType {
		result.ComponentCloudFormation = extractCloudFormationComponentSection(opts.ComponentMap)
	}

	// Extract the Helm CLI plugins list (helm and helmfile components). The value
	// is kept as a raw list (any) so it deep-merges/replaces correctly with
	// base-component inheritance in mergeComponentConfigurations.
	if supportsPlugins(opts.ComponentType) {
		if i, ok := opts.ComponentMap[cfg.PluginsSectionName]; ok {
			result.ComponentPlugins = i
		}
	}

	return nil
}

// helmComponentSectionKeys are the native Helm component fields that participate
// in base-component inheritance and flow through to the final component config.
var helmComponentSectionKeys = []string{
	cfg.ChartSectionName,
	cfg.ValuesSectionName,
	cfg.ValuesFilesSectionName,
	cfg.RepositoriesSectionName,
	cfg.RenderSectionName,
	"version",
	"repository",
	"namespace",
	"name",
	cfg.HelmReleaseSectionName,
	cfg.HelmCreateNamespaceSectionName,
	cfg.HelmKubeVersionSectionName,
	cfg.HelmAPIVersionsSectionName,
}

// helmLifecycleSectionKeys are the native Helm fields a stack-level `helm:`
// section applies to every Helm component in the stack.
var helmLifecycleSectionKeys = []string{
	cfg.ValuesSectionName,
	cfg.RepositoriesSectionName,
	cfg.RenderSectionName,
	cfg.HelmReleaseSectionName,
	cfg.HelmCreateNamespaceSectionName,
}

// helmOverrideSectionKeys are native Helm fields accepted in a component or
// type-level overrides block. Keep this intentionally narrow until other Helm
// fields have documented override semantics.
//
// `create_namespace` is deliberately NOT included yet: making it work through an
// overrides block also requires adding it to the `helm_overrides` JSON schema
// (which is `additionalProperties: false`) and wiring the type/global-level
// override propagation, neither of which this focused fix covers. Tracked as a
// follow-up.
var helmOverrideSectionKeys = []string{
	cfg.ValuesSectionName,
}

// extractHelmComponentSection copies the recognized Helm fields out of a
// component map into a standalone bag (nil-safe; only present keys are copied).
func extractHelmComponentSection(componentMap map[string]any) map[string]any {
	bag := make(map[string]any)
	for _, key := range helmComponentSectionKeys {
		if value, ok := componentMap[key]; ok {
			// A bare `values:` key decodes to nil. Treat it as omitted so an
			// accidental empty key cannot silently erase inherited Helm values.
			if key == cfg.ValuesSectionName && value == nil {
				continue
			}
			bag[key] = value
		}
	}
	return bag
}

// extractHelmLifecycleSection copies only lifecycle fields from stack-level
// helm defaults so unrelated type-level configuration is not injected into
// every component manifest.
func extractHelmLifecycleSection(section map[string]any) map[string]any {
	bag := make(map[string]any)
	for _, key := range helmLifecycleSectionKeys {
		if value, ok := section[key]; ok {
			if key == cfg.ValuesSectionName && value == nil {
				continue
			}
			bag[key] = value
		}
	}
	return bag
}

// extractHelmOverrideSection copies only native Helm fields with documented
// override semantics from a component or type-level overrides block.
func extractHelmOverrideSection(section map[string]any) map[string]any {
	bag := make(map[string]any)
	for _, key := range helmOverrideSectionKeys {
		if value, ok := section[key]; ok {
			if key == cfg.ValuesSectionName && value == nil {
				continue
			}
			bag[key] = value
		}
	}
	return bag
}

// cloudFormationComponentSectionKeys are the native aws/cloudformation component
// fields that participate in base-component inheritance and flow through to the
// final component config.
var cloudFormationComponentSectionKeys = []string{
	cfg.TemplateSectionName,
	cfg.TemplatePathSectionName,
	cfg.ParametersSectionName,
	cfg.CapabilitiesSectionName,
	cfg.TagsSectionName,
	cfg.StackPolicySectionName,
	cfg.RoleArnSectionName,
	cfg.NotificationArnsSectionName,
	cfg.DisableRollbackSectionName,
	cfg.TerminationProtectionSectionName,
	cfg.TimeoutInMinutesSectionName,
	cfg.StackNameSectionName,
}

// extractCloudFormationComponentSection copies the recognized aws/cloudformation
// fields out of a component map into a standalone bag (nil-safe; only present
// keys are copied).
func extractCloudFormationComponentSection(componentMap map[string]any) map[string]any {
	bag := make(map[string]any)
	for _, key := range cloudFormationComponentSectionKeys {
		if value, ok := componentMap[key]; ok {
			bag[key] = value
		}
	}
	for key, value := range cfnmanifest.DefaultsSection(componentMap) {
		bag[key] = value
	}
	return bag
}

func supportsComponentHooks(componentType string) bool {
	return componentType == cfg.TerraformComponentType ||
		componentType == cfg.KubernetesComponentType ||
		componentType == cfg.HelmComponentType ||
		componentType == cfg.HelmfileComponentType ||
		componentType == cfg.CloudFormationComponentType
}

func supportsGenerate(componentType string) bool {
	return componentType == cfg.AnsibleComponentType ||
		componentType == cfg.TerraformComponentType ||
		componentType == cfg.KubernetesComponentType ||
		componentType == cfg.HelmComponentType
}

// supportsPlugins reports whether a component type honors the `plugins` section
// (Helm CLI plugins). Both helm and helmfile components support it: helmfile
// requires plugins like helm-diff; helm honors them for helm-binary passthrough.
func supportsPlugins(componentType string) bool {
	return componentType == cfg.HelmComponentType || componentType == cfg.HelmfileComponentType
}

func supportsSourceProvision(componentType string) bool {
	switch componentType {
	case cfg.TerraformComponentType, cfg.HelmfileComponentType, cfg.PackerComponentType, cfg.AnsibleComponentType, cfg.KubernetesComponentType, cfg.HelmComponentType, cfg.CloudFormationComponentType:
		return true
	default:
		return false
	}
}

// sourceURIKey is the field name for the go-getter URI within a component `source` map.
const sourceURIKey = "uri"

// normalizeComponentSourceSection coerces a component `source` value into the map form used
// throughout stack processing. It accepts the documented "simple form" — a bare go-getter URI
// string, normalized to `{uri: <string>}` — as well as the full map form. An empty string means no
// source (empty map). It returns ok=false for any other type so callers can raise
// ErrInvalidComponentSource. This keeps the stack processor consistent with the JIT source
// provisioner (pkg/provisioner/source), which has always accepted both forms.
func normalizeComponentSourceSection(raw any) (map[string]any, bool) {
	switch v := raw.(type) {
	case map[string]any:
		return v, true
	case string:
		if v == "" {
			return map[string]any{}, true
		}
		return map[string]any{sourceURIKey: v}, true
	default:
		return nil, false
	}
}
