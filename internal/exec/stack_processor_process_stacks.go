package exec

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pkg/errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	cfnmanifest "github.com/cloudposse/atmos/pkg/component/aws/cloudformation/manifest"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	cfg "github.com/cloudposse/atmos/pkg/config"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const (
	// ErrFormatWithFile is the error format string for errors with file context.
	errFormatWithFile = "%w in file '%s'"
)

// globalMetadataAllowedKeys are the only `metadata:` fields permitted at the
// stack-manifest root (global scope). Everything else is a structural/identity
// field (component, inherits, type, name, terraform_workspace) that would be
// actively harmful if silently applied to every component in the stack.
var globalMetadataAllowedKeys = map[string]bool{
	"labels":                       true,
	"tags":                         true,
	"custom":                       true,
	"enabled":                      true,
	"locked":                       true,
	"terraform_workspace_pattern":  true,
	"terraform_workspace_template": true,
}

// validateGlobalMetadataSection filters/validates a stack-manifest-root `metadata:`
// block. Any key outside the allowlist is a hard error (fail-closed), not a
// silent no-op — this is the exact bug this feature fixes: metadata.labels set
// at the stack root used to silently do nothing.
func validateGlobalMetadataSection(raw map[string]any, stackName string) (map[string]any, error) {
	var disallowed []string
	for k := range raw {
		if !globalMetadataAllowedKeys[k] {
			disallowed = append(disallowed, k)
		}
	}
	if len(disallowed) > 0 {
		sort.Strings(disallowed)
		return nil, errUtils.Build(errUtils.ErrGlobalMetadataFieldNotAllowed).
			WithContext("file", stackName).
			WithContext("fields", disallowed).
			WithExplanation("Global metadata only supports: labels, tags, custom, enabled, locked, terraform_workspace_pattern, terraform_workspace_template").
			WithHint("Move component-identity fields (component, inherits, type, name, terraform_workspace) under components.<type>.<name>.metadata").
			Err()
	}
	return raw, nil
}

// ProcessStackConfig processes a stack configuration.
//
//nolint:gocognit,nestif,revive,cyclop,funlen // Core stack processing logic with complex configuration handling.
func ProcessStackConfig(
	atmosConfig *schema.AtmosConfiguration,
	stacksBasePath string,
	terraformComponentsBasePath string,
	helmfileComponentsBasePath string,
	packerComponentsBasePath string,
	ansibleComponentsBasePath string,
	stack string,
	config map[string]any,
	processStackDeps bool,
	processComponentDeps bool,
	componentTypeFilter string,
	componentStackMap map[string]map[string][]string,
	importsConfig map[string]map[string]any,
	checkBaseComponentExists bool,
) (map[string]any, StackComponentDeferredContexts, error) {
	defer perf.Track(atmosConfig, "exec.ProcessStackConfig")()

	stackName := strings.TrimSuffix(
		strings.TrimSuffix(
			u.TrimBasePathFromPath(stacksBasePath+"/", stack),
			u.DefaultStackConfigFileExtension,
		),
		".yml",
	)

	if err := validateStackHookEvents(atmosConfig.Edition, config); err != nil {
		return nil, nil, fmt.Errorf("stack %q: %w", stackName, err)
	}

	// Extract the stack-level 'name' field (logical name override) if present.
	var stackManifestName string
	if i, ok := config[cfg.NameSectionName]; ok {
		if name, ok := i.(string); ok {
			stackManifestName = name
		}
	}

	// Extract the stack-level 'version' section (e.g. `version.track`, asserting
	// which Atmos Version Tracker track this stack resolves `!version`/
	// `{{ .version.* }}` against) if present. Imports are already deep-merged
	// into `config` by this point, so a single map assertion is sufficient.
	var stackVersionSection map[string]any
	if versionSection, ok := config[cfg.VersionSectionName].(map[string]any); ok {
		stackVersionSection = versionSection
	}

	globalVarsSection := map[string]any{}
	globalHooksSection := map[string]any{}
	globalSettingsSection := map[string]any{}
	globalEnvSection := map[string]any{}
	globalGenerateSection := map[string]any{}
	globalTerraformSection := map[string]any{}
	globalHelmfileSection := map[string]any{}
	globalPackerSection := map[string]any{}
	globalAnsibleSection := map[string]any{}
	globalKubernetesSection := map[string]any{}
	globalHelmSection := map[string]any{}
	globalCloudFormationSection := map[string]any{}
	globalComponentsSection := map[string]any{}
	globalAuthSection := map[string]any{}
	globalSecretsSection := map[string]any{}
	globalMetadataSection := map[string]any{}
	globalRetrySection := map[string]any{}

	terraformVars := map[string]any{}
	terraformSettings := map[string]any{}
	terraformEnv := map[string]any{}
	terraformCommand := ""
	terraformProviders := map[string]any{}
	terraformHooks := map[string]any{}
	terraformGenerate := map[string]any{}
	terraformAuth := map[string]any{}
	terraformDependencies := map[string]any{}
	terraformFlags := map[string]any{}

	helmfileVars := map[string]any{}
	helmfileSettings := map[string]any{}
	helmfileEnv := map[string]any{}
	helmfileCommand := ""
	helmfileAuth := map[string]any{}
	helmfileDependencies := map[string]any{}

	packerVars := map[string]any{}
	packerSettings := map[string]any{}
	packerEnv := map[string]any{}
	packerCommand := ""
	packerAuth := map[string]any{}
	packerDependencies := map[string]any{}

	ansibleVars := map[string]any{}
	ansibleSettings := map[string]any{}
	ansibleEnv := map[string]any{}
	ansibleCommand := ""
	ansibleAuth := map[string]any{}
	ansibleDependencies := map[string]any{}
	ansibleSource := map[string]any{}
	ansibleProvision := map[string]any{}

	kubernetesVars := map[string]any{}
	kubernetesSettings := map[string]any{}
	kubernetesEnv := map[string]any{}
	kubernetesCommand := ""
	kubernetesAuth := map[string]any{}
	kubernetesDependencies := map[string]any{}
	kubernetesHooks := map[string]any{}
	kubernetesGenerate := map[string]any{}
	kubernetesSource := map[string]any{}
	kubernetesProvision := map[string]any{}
	kubernetesProvider := ""
	var kubernetesPaths any
	var kubernetesManifests any
	kubernetesRender := map[string]any{}
	var kubernetesValidate any

	helmVars := map[string]any{}
	helmSettings := map[string]any{}
	helmEnv := map[string]any{}
	helmCommand := ""
	helmAuth := map[string]any{}
	helmDependencies := map[string]any{}
	helmHooks := map[string]any{}
	helmGenerate := map[string]any{}
	helmSource := map[string]any{}
	helmProvision := map[string]any{}

	cloudFormationVars := map[string]any{}
	cloudFormationSettings := map[string]any{}
	cloudFormationEnv := map[string]any{}
	cloudFormationCommand := ""
	cloudFormationAuth := map[string]any{}
	cloudFormationDependencies := map[string]any{}
	cloudFormationHooks := map[string]any{}
	cloudFormationSource := map[string]any{}
	cloudFormationProvision := map[string]any{}

	terraformComponents := map[string]any{}
	helmfileComponents := map[string]any{}
	packerComponents := map[string]any{}
	ansibleComponents := map[string]any{}
	kubernetesComponents := map[string]any{}
	helmComponents := map[string]any{}
	cloudFormationComponents := map[string]any{}
	allComponents := map[string]any{}
	// allDeferredContexts collects, per component type, the per-component ComponentDeferredContexts
	// bundle produced by processComponentsInParallel — the plumbing that lets a later,
	// per-invocation stage resolve deferred YAML functions and deep-merge them against concrete
	// overrides (see docs/prd/deferred-yaml-functions-evaluation-in-merge.md's completion plan).
	// Custom (non-built-in) component types don't go through mergeComponentConfigurations/deferred
	// merge at all, so they have no entry here.
	allDeferredContexts := StackComponentDeferredContexts{}

	// Global sections.
	if i, ok := config[cfg.VarsSectionName]; ok {
		globalVarsSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidVarsSection, stackName)
		}
	}

	if i, ok := config[cfg.HooksSectionName]; ok {
		globalHooksSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, errors.Wrapf(errUtils.ErrInvalidHooksSection, " '%s'", stackName)
		}
	}

	if i, ok := config[cfg.SettingsSectionName]; ok {
		globalSettingsSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidSettingsSection, stackName)
		}
	}

	if i, ok := config[cfg.EnvSectionName]; ok {
		globalEnvSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidEnvSection, stackName)
		}
	}

	if i, ok := config[cfg.GenerateSectionName]; ok {
		globalGenerateSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidGenerateSection, stackName)
		}
	}

	if i, ok := config[cfg.TerraformSectionName]; ok {
		globalTerraformSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformSection, stackName)
		}
	}

	if i, ok := config[cfg.HelmfileSectionName]; ok {
		globalHelmfileSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileSection, stackName)
		}
	}

	if i, ok := config[cfg.PackerSectionName]; ok {
		globalPackerSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerSection, stackName)
		}
	}

	if i, ok := config[cfg.AnsibleSectionName]; ok {
		globalAnsibleSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleSection, stackName)
		}
	}

	if i, ok := config[cfg.KubernetesSectionName]; ok {
		globalKubernetesSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
		}
	}

	if i, ok := config[cfg.HelmSectionName]; ok {
		globalHelmSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
		}
	}

	if i, ok := config[cfg.CloudFormationSectionName]; ok {
		globalCloudFormationSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
		}
		if err := cfnmanifest.RejectTypeGenerate(stackName, globalCloudFormationSection); err != nil {
			return nil, nil, err
		}
	}

	if i, ok := config[cfg.ComponentsSectionName]; ok {
		globalComponentsSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentsSection, stackName)
		}
	}

	if i, ok := config[cfg.AuthSectionName]; ok {
		globalAuthSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAuthSection, stackName)
		}
	}

	// Stack-level (global) metadata defaults — a restricted allowlist of fields that
	// make sense stack-wide (data bags and gates). Structural/identity fields
	// (component, inherits, type, name, terraform_workspace) are rejected with a
	// clear error rather than silently doing nothing, since that silent no-op is
	// exactly the confusing behavior this feature fixes.
	if i, ok := config[cfg.MetadataSectionName]; ok {
		globalMetadataSectionRaw, ok := i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidGlobalMetadataSection, stackName)
		}
		validatedGlobalMetadata, err := validateGlobalMetadataSection(globalMetadataSectionRaw, stackName)
		if err != nil {
			return nil, nil, err
		}
		globalMetadataSection = validatedGlobalMetadata
	}

	// Stack-level (global) retry defaults, the lowest-precedence layer in the retry
	// merge (global -> base -> component -> overrides). Unlike global metadata, every
	// RetryConfig field is meaningful at stack scope, so no field allowlist is needed --
	// just confirm the section is a map, matching the validation already applied to
	// components.<type>.<name>.retry and .overrides.retry.
	if i, ok := config[cfg.RetrySectionName]; ok {
		globalRetrySectionRaw, ok := i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidGlobalRetrySection, stackName)
		}
		globalRetrySection = globalRetrySectionRaw
	}

	// Stack-level (global) secrets declarations/providers; merged into every component's
	// secrets section so providers and declarations can be defined once per stack.
	if i, ok := config[cfg.SecretsSectionName]; ok {
		globalSecretsSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentSecrets, stackName)
		}
	}

	// Terraform section.
	if i, ok := globalTerraformSection[cfg.CommandSectionName]; ok {
		terraformCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformCommand, stackName)
		}
	}

	if i, ok := globalTerraformSection[cfg.VarsSectionName]; ok {
		terraformVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformVars, stackName)
		}
	}

	globalAndTerraformVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, terraformVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.HooksSectionName]; ok {
		terraformHooks, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("%w '%s'", errUtils.ErrInvalidTerraformHooksSection, stackName)
		}
	}

	globalAndTerraformHooks, err := m.Merge(atmosConfig, []map[string]any{globalHooksSection, terraformHooks})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.GenerateSectionName]; ok {
		terraformGenerate, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformGenerateSection, stackName)
		}
	}

	globalAndTerraformGenerate, err := m.Merge(atmosConfig, []map[string]any{globalGenerateSection, terraformGenerate})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.FlagsSectionName]; ok {
		terraformFlags, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformFlagsSection, stackName)
		}
	}

	// Flags has no cross-component-type root layer (unlike vars/generate) —
	// these are terraform/tofu-specific CLI flags with no helmfile/packer
	// equivalent — so the atmos.yaml fleet-wide default (converted to a map)
	// takes the place of a "global" layer here, merged with the stack-level
	// `terraform: flags:` block.
	atmosYamlFlagsBytes, err := json.Marshal(atmosConfig.Components.Terraform.Flags)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: failed to marshal global terraform flags: %w", errUtils.ErrInvalidTerraformFlagsSection, err)
	}
	var atmosYamlFlags map[string]any
	if err := json.Unmarshal(atmosYamlFlagsBytes, &atmosYamlFlags); err != nil {
		return nil, nil, fmt.Errorf("%w: failed to unmarshal global terraform flags: %w", errUtils.ErrInvalidTerraformFlagsSection, err)
	}

	globalAndTerraformFlags, err := m.Merge(atmosConfig, []map[string]any{atmosYamlFlags, terraformFlags})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.SettingsSectionName]; ok {
		terraformSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformSettings, stackName)
		}
	}

	globalAndTerraformSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, terraformSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.EnvSectionName]; ok {
		terraformEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformEnv, stackName)
		}
	}

	// Include atmos.yaml global env as lowest priority in the merge chain.
	atmosConfigEnv := envpkg.ConvertMapStringToAny(atmosConfig.Env)
	globalAndTerraformEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, terraformEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalTerraformSection[cfg.ProvidersSectionName]; ok {
		terraformProviders, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformProviders, stackName)
		}
	}

	if i, ok := globalTerraformSection[cfg.AuthSectionName]; ok {
		terraformAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformAuth, stackName)
		}
	}

	globalAndTerraformAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, terraformAuth}))
	if err != nil {
		return nil, nil, err
	}

	// Global backend.
	globalBackendType := ""
	globalBackendSection := map[string]any{}

	if i, ok := globalTerraformSection[cfg.BackendTypeSectionName]; ok {
		globalBackendType, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformBackendType, stackName)
		}
	}

	if i, ok := globalTerraformSection[cfg.BackendSectionName]; ok {
		globalBackendSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformBackend, stackName)
		}
	}

	// Global remote state backend.
	globalRemoteStateBackendType := ""
	globalRemoteStateBackendSection := map[string]any{}

	if i, ok := globalTerraformSection[cfg.RemoteStateBackendTypeSectionName]; ok {
		globalRemoteStateBackendType, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformRemoteStateType, stackName)
		}
	}

	if i, ok := globalTerraformSection[cfg.RemoteStateBackendSectionName]; ok {
		globalRemoteStateBackendSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformRemoteStateSection, stackName)
		}
	}

	// Global source.
	globalSourceSection := map[string]any{}

	if i, ok := globalTerraformSection[cfg.SourceSectionName]; ok {
		globalSourceSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformSource, stackName)
		}
	}

	// Global provision.
	globalProvisionSection := map[string]any{}

	if i, ok := globalTerraformSection[cfg.ProvisionSectionName]; ok {
		globalProvisionSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformProvision, stackName)
		}
	}

	// Global dependencies section (Scope 1).
	globalDependenciesSection := map[string]any{}

	if i, ok := config[cfg.DependenciesSectionName]; ok {
		globalDependenciesSection, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidDependenciesSection, stackName)
		}
	}

	// Terraform dependencies section (Scope 2).
	if i, ok := globalTerraformSection[cfg.DependenciesSectionName]; ok {
		terraformDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidTerraformDependencies, stackName)
		}
	}

	globalAndTerraformDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, terraformDependencies})
	if err != nil {
		return nil, nil, err
	}

	// Helmfile section.
	if i, ok := globalHelmfileSection[cfg.CommandSectionName]; ok {
		helmfileCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileCommand, stackName)
		}
	}

	if i, ok := globalHelmfileSection[cfg.VarsSectionName]; ok {
		helmfileVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileVars, stackName)
		}
	}

	globalAndHelmfileVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, helmfileVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmfileSection[cfg.SettingsSectionName]; ok {
		helmfileSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileSettings, stackName)
		}
	}

	globalAndHelmfileSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, helmfileSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmfileSection[cfg.EnvSectionName]; ok {
		helmfileEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileEnv, stackName)
		}
	}

	// Include atmos.yaml global env as lowest priority in the merge chain.
	globalAndHelmfileEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, helmfileEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmfileSection[cfg.AuthSectionName]; ok {
		helmfileAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileAuth, stackName)
		}
	}

	globalAndHelmfileAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, helmfileAuth}))
	if err != nil {
		return nil, nil, err
	}

	// Helmfile dependencies section (Scope 2).
	if i, ok := globalHelmfileSection[cfg.DependenciesSectionName]; ok {
		helmfileDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHelmfileDependencies, stackName)
		}
	}

	globalAndHelmfileDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, helmfileDependencies})
	if err != nil {
		return nil, nil, err
	}

	// Helmfile hooks section: root-level `hooks:` merged with `helmfile.hooks:`,
	// gated by edition (see resolveGlobalAndHelmfileHooks).
	globalAndHelmfileHooks, err := resolveGlobalAndHelmfileHooks(atmosConfig, globalHooksSection, globalHelmfileSection, stackName)
	if err != nil {
		return nil, nil, err
	}

	// Packer section.
	if i, ok := globalPackerSection[cfg.CommandSectionName]; ok {
		packerCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerCommand, stackName)
		}
	}

	if i, ok := globalPackerSection[cfg.VarsSectionName]; ok {
		packerVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerVars, stackName)
		}
	}

	globalAndPackerVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, packerVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalPackerSection[cfg.SettingsSectionName]; ok {
		packerSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerSettings, stackName)
		}
	}

	globalAndPackerSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, packerSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalPackerSection[cfg.EnvSectionName]; ok {
		packerEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerEnv, stackName)
		}
	}

	// Include atmos.yaml global env as lowest priority in the merge chain.
	globalAndPackerEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, packerEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalPackerSection[cfg.AuthSectionName]; ok {
		packerAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerAuth, stackName)
		}
	}

	globalAndPackerAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, packerAuth}))
	if err != nil {
		return nil, nil, err
	}

	// Packer dependencies section (Scope 2).
	if i, ok := globalPackerSection[cfg.DependenciesSectionName]; ok {
		packerDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidPackerDependencies, stackName)
		}
	}

	globalAndPackerDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, packerDependencies})
	if err != nil {
		return nil, nil, err
	}

	// Ansible section.
	if i, ok := globalAnsibleSection[cfg.CommandSectionName]; ok {
		ansibleCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleCommand, stackName)
		}
	}

	if i, ok := globalAnsibleSection[cfg.VarsSectionName]; ok {
		ansibleVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleVars, stackName)
		}
	}

	globalAndAnsibleVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, ansibleVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalAnsibleSection[cfg.SettingsSectionName]; ok {
		ansibleSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleSettings, stackName)
		}
	}

	globalAndAnsibleSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, ansibleSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalAnsibleSection[cfg.EnvSectionName]; ok {
		ansibleEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleEnv, stackName)
		}
	}

	// Include atmos.yaml global env as lowest priority in the merge chain.
	globalAndAnsibleEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, ansibleEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalAnsibleSection[cfg.AuthSectionName]; ok {
		ansibleAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleAuth, stackName)
		}
	}

	globalAndAnsibleAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, ansibleAuth}))
	if err != nil {
		return nil, nil, err
	}

	if raw, ok := globalAnsibleSection[cfg.SourceSectionName]; ok {
		ansibleSource, ok = normalizeComponentSourceSection(raw)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentSource, stackName)
		}
	}
	if raw, ok := globalAnsibleSection[cfg.ProvisionSectionName]; ok {
		ansibleProvision, ok = raw.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentProvision, stackName)
		}
	}

	// Ansible dependencies section (Scope 2).
	if i, ok := globalAnsibleSection[cfg.DependenciesSectionName]; ok {
		ansibleDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAnsibleDependencies, stackName)
		}
	}

	globalAndAnsibleDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, ansibleDependencies})
	if err != nil {
		return nil, nil, err
	}

	// Kubernetes section.
	if i, ok := globalKubernetesSection[cfg.CommandSectionName]; ok {
		kubernetesCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentCommand, stackName)
		}
	}

	if i, ok := globalKubernetesSection[cfg.VarsSectionName]; ok {
		kubernetesVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidVarsSection, stackName)
		}
	}

	globalAndKubernetesVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, kubernetesVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.HooksSectionName]; ok {
		kubernetesHooks, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHooksSection, stackName)
		}
	}

	globalAndKubernetesHooks, err := m.Merge(atmosConfig, []map[string]any{globalHooksSection, kubernetesHooks})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.GenerateSectionName]; ok {
		kubernetesGenerate, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidGenerateSection, stackName)
		}
	}

	globalAndKubernetesGenerate, err := m.Merge(atmosConfig, []map[string]any{globalGenerateSection, kubernetesGenerate})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.SettingsSectionName]; ok {
		kubernetesSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidSettingsSection, stackName)
		}
	}

	globalAndKubernetesSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, kubernetesSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.EnvSectionName]; ok {
		kubernetesEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidEnvSection, stackName)
		}
	}

	globalAndKubernetesEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, kubernetesEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.AuthSectionName]; ok {
		kubernetesAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAuthSection, stackName)
		}
	}

	globalAndKubernetesAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, kubernetesAuth}))
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.DependenciesSectionName]; ok {
		kubernetesDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidDependenciesSection, stackName)
		}
	}

	globalAndKubernetesDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, kubernetesDependencies})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalKubernetesSection[cfg.SourceSectionName]; ok {
		kubernetesSource, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentSource, stackName)
		}
	}

	if i, ok := globalKubernetesSection[cfg.ProvisionSectionName]; ok {
		kubernetesProvision, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentProvision, stackName)
		}
	}

	// Stack-global Kubernetes provider/paths/manifests/render defaults. These form
	// the lowest-precedence layer (below base and component) in the final merge.
	if i, ok := globalKubernetesSection[cfg.ProviderSectionName]; ok {
		kubernetesProvider, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
		}
	}

	if i, ok := globalKubernetesSection[cfg.PathsSectionName]; ok {
		kubernetesPaths = i
	}

	if i, ok := globalKubernetesSection[cfg.ManifestsSectionName]; ok {
		kubernetesManifests = i
	}

	if i, ok := globalKubernetesSection[cfg.RenderSectionName]; ok {
		kubernetesRender, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
		}
	}

	if i, ok := globalKubernetesSection[cfg.ValidateSectionName]; ok {
		kubernetesValidate = i
	}

	// Helm section.
	helmLifecycleDefaults := extractHelmLifecycleSection(globalHelmSection)

	if i, ok := globalHelmSection[cfg.CommandSectionName]; ok {
		helmCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentCommand, stackName)
		}
	}

	if i, ok := globalHelmSection[cfg.VarsSectionName]; ok {
		helmVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidVarsSection, stackName)
		}
	}

	globalAndHelmVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, helmVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.HooksSectionName]; ok {
		helmHooks, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHooksSection, stackName)
		}
	}

	globalAndHelmHooks, err := m.Merge(atmosConfig, []map[string]any{globalHooksSection, helmHooks})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.GenerateSectionName]; ok {
		helmGenerate, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidGenerateSection, stackName)
		}
	}

	globalAndHelmGenerate, err := m.Merge(atmosConfig, []map[string]any{globalGenerateSection, helmGenerate})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.SettingsSectionName]; ok {
		helmSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidSettingsSection, stackName)
		}
	}

	globalAndHelmSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, helmSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.EnvSectionName]; ok {
		helmEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidEnvSection, stackName)
		}
	}

	globalAndHelmEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, helmEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.AuthSectionName]; ok {
		helmAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAuthSection, stackName)
		}
	}

	globalAndHelmAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, helmAuth}))
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.DependenciesSectionName]; ok {
		helmDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidDependenciesSection, stackName)
		}
	}

	globalAndHelmDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, helmDependencies})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalHelmSection[cfg.SourceSectionName]; ok {
		helmSource, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentSource, stackName)
		}
	}

	if i, ok := globalHelmSection[cfg.ProvisionSectionName]; ok {
		helmProvision, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentProvision, stackName)
		}
	}

	// aws/cloudformation section.
	if i, ok := globalCloudFormationSection[cfg.CommandSectionName]; ok {
		cloudFormationCommand, ok = i.(string)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentCommand, stackName)
		}
	}

	if i, ok := globalCloudFormationSection[cfg.VarsSectionName]; ok {
		cloudFormationVars, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidVarsSection, stackName)
		}
	}

	globalAndCloudFormationVars, err := m.Merge(atmosConfig, []map[string]any{globalVarsSection, cloudFormationVars})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.HooksSectionName]; ok {
		cloudFormationHooks, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidHooksSection, stackName)
		}
	}

	globalAndCloudFormationHooks, err := m.Merge(atmosConfig, []map[string]any{globalHooksSection, cloudFormationHooks})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.SettingsSectionName]; ok {
		cloudFormationSettings, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidSettingsSection, stackName)
		}
	}

	globalAndCloudFormationSettings, err := m.Merge(atmosConfig, []map[string]any{globalSettingsSection, cloudFormationSettings})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.EnvSectionName]; ok {
		cloudFormationEnv, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidEnvSection, stackName)
		}
	}

	globalAndCloudFormationEnv, err := m.Merge(atmosConfig, []map[string]any{atmosConfigEnv, globalEnvSection, cloudFormationEnv})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.AuthSectionName]; ok {
		cloudFormationAuth, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidAuthSection, stackName)
		}
	}

	globalAndCloudFormationAuth, err := m.Merge(atmosConfig, auth.ClearSupersededAuthDefaults([]map[string]any{globalAuthSection, cloudFormationAuth}))
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.DependenciesSectionName]; ok {
		cloudFormationDependencies, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidDependenciesSection, stackName)
		}
	}

	globalAndCloudFormationDependencies, err := m.Merge(atmosConfig, []map[string]any{globalDependenciesSection, cloudFormationDependencies})
	if err != nil {
		return nil, nil, err
	}

	if i, ok := globalCloudFormationSection[cfg.SourceSectionName]; ok {
		cloudFormationSource, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentSource, stackName)
		}
	}

	if i, ok := globalCloudFormationSection[cfg.ProvisionSectionName]; ok {
		cloudFormationProvision, ok = i.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentProvision, stackName)
		}
	}

	// Convert atmosConfig.Auth struct to map[string]any once before parallel processing.
	// This prevents race conditions when processAuthConfig is called from multiple goroutines.
	// A realm Atmos derived (no auth.realm or ATMOS_AUTH_REALM) is left out of the map.
	atmosAuthConfig, err := auth.GlobalAuthSectionForComponents(&atmosConfig.Auth)
	if err != nil {
		return nil, nil, err
	}

	// Process all Terraform components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.TerraformComponentType {
		if allTerraformComponents, ok := globalComponentsSection[cfg.TerraformComponentType]; ok {
			allTerraformComponentsMap, ok := allTerraformComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentsTerraform, stackName)
			}

			// A string `base_path` is the stack-level setting that selects the directory of the stack's components.
			stackBasePath, componentsOnly, basePathErr := splitTerraformStackBasePath(atmosConfig, allTerraformComponentsMap, terraformComponentsBasePath, stackName)
			if basePathErr != nil {
				return nil, nil, basePathErr
			}
			allTerraformComponentsMap = componentsOnly

			// Build options for each Terraform component.
			buildTerraformOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:                   cfg.TerraformComponentType,
					Component:                       component,
					Stack:                           stack,
					StackName:                       stackName,
					ComponentMap:                    componentMap,
					AllComponentsMap:                allTerraformComponentsMap,
					ComponentsBasePath:              stackBasePath.componentsDir,
					CheckBaseComponentExists:        checkBaseComponentExists,
					GlobalVars:                      globalAndTerraformVars,
					GlobalSettings:                  globalAndTerraformSettings,
					GlobalEnv:                       globalAndTerraformEnv,
					GlobalAuth:                      globalAndTerraformAuth,
					GlobalSecrets:                   globalSecretsSection,
					GlobalDependencies:              globalAndTerraformDependencies,
					GlobalMetadata:                  globalMetadataSection,
					GlobalComponentRetry:            globalRetrySection,
					GlobalCommand:                   terraformCommand,
					AtmosGlobalAuthMap:              atmosAuthConfig,
					TerraformProviders:              terraformProviders,
					GlobalAndTerraformHooks:         globalAndTerraformHooks,
					GlobalAndTerraformGenerate:      globalAndTerraformGenerate,
					GlobalAndTerraformFlags:         globalAndTerraformFlags,
					GlobalBackendType:               globalBackendType,
					GlobalBackendSection:            globalBackendSection,
					GlobalRemoteStateBackendType:    globalRemoteStateBackendType,
					GlobalRemoteStateBackendSection: globalRemoteStateBackendSection,
					GlobalSourceSection:             globalSourceSection,
					GlobalProvisionSection:          globalProvisionSection,
					AtmosConfig:                     atmosConfig,
				}, nil
			}

			var err error
			var terraformComponentsDeferredContexts map[string]ComponentDeferredContexts
			terraformComponents, terraformComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allTerraformComponentsMap, buildTerraformOpts)
			if err != nil {
				return nil, nil, err
			}
			basepath.Annotate(terraformComponents, stackBasePath.value)
			allDeferredContexts[cfg.TerraformComponentType] = terraformComponentsDeferredContexts
		}
	}

	// Process all Helmfile components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.HelmfileComponentType {
		if allHelmfileComponents, ok := globalComponentsSection[cfg.HelmfileComponentType]; ok {
			allHelmfileComponentsMap, ok := allHelmfileComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentsHelmfile, stackName)
			}

			// Build options for each Helmfile component.
			buildHelmfileOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:            cfg.HelmfileComponentType,
					Component:                component,
					Stack:                    stack,
					StackName:                stackName,
					ComponentMap:             componentMap,
					AllComponentsMap:         allHelmfileComponentsMap,
					ComponentsBasePath:       helmfileComponentsBasePath,
					CheckBaseComponentExists: checkBaseComponentExists,
					GlobalVars:               globalAndHelmfileVars,
					GlobalSettings:           globalAndHelmfileSettings,
					GlobalEnv:                globalAndHelmfileEnv,
					GlobalAuth:               globalAndHelmfileAuth,
					GlobalSecrets:            globalSecretsSection,
					GlobalDependencies:       globalAndHelmfileDependencies,
					GlobalAndTerraformHooks:  globalAndHelmfileHooks,
					GlobalMetadata:           globalMetadataSection,
					GlobalComponentRetry:     globalRetrySection,
					GlobalCommand:            helmfileCommand,
					GlobalPlugins:            globalHelmfileSection[cfg.PluginsSectionName],
					AtmosGlobalAuthMap:       atmosAuthConfig,
					AtmosConfig:              atmosConfig,
				}, nil
			}

			var err error
			var helmfileComponentsDeferredContexts map[string]ComponentDeferredContexts
			helmfileComponents, helmfileComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allHelmfileComponentsMap, buildHelmfileOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.HelmfileComponentType] = helmfileComponentsDeferredContexts
		}
	}

	// Process all Packer components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.PackerComponentType {
		if allPackerComponents, ok := globalComponentsSection[cfg.PackerComponentType]; ok {
			allPackerComponentsMap, ok := allPackerComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentsPacker, stackName)
			}

			// Build options for each Packer component.
			buildPackerOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:            cfg.PackerComponentType,
					Component:                component,
					Stack:                    stack,
					StackName:                stackName,
					ComponentMap:             componentMap,
					AllComponentsMap:         allPackerComponentsMap,
					ComponentsBasePath:       packerComponentsBasePath,
					CheckBaseComponentExists: checkBaseComponentExists,
					GlobalVars:               globalAndPackerVars,
					GlobalSettings:           globalAndPackerSettings,
					GlobalEnv:                globalAndPackerEnv,
					GlobalAuth:               globalAndPackerAuth,
					GlobalSecrets:            globalSecretsSection,
					GlobalDependencies:       globalAndPackerDependencies,
					GlobalMetadata:           globalMetadataSection,
					GlobalComponentRetry:     globalRetrySection,
					GlobalCommand:            packerCommand,
					AtmosGlobalAuthMap:       atmosAuthConfig,
					AtmosConfig:              atmosConfig,
				}, nil
			}

			var err error
			var packerComponentsDeferredContexts map[string]ComponentDeferredContexts
			packerComponents, packerComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allPackerComponentsMap, buildPackerOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.PackerComponentType] = packerComponentsDeferredContexts
		}
	}

	// Process all Ansible components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.AnsibleComponentType {
		if allAnsibleComponents, ok := globalComponentsSection[cfg.AnsibleComponentType]; ok {
			allAnsibleComponentsMap, ok := allAnsibleComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidComponentsAnsible, stackName)
			}

			// Build options for each Ansible component.
			buildAnsibleOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:            cfg.AnsibleComponentType,
					Component:                component,
					Stack:                    stack,
					StackName:                stackName,
					ComponentMap:             componentMap,
					AllComponentsMap:         allAnsibleComponentsMap,
					ComponentsBasePath:       ansibleComponentsBasePath,
					CheckBaseComponentExists: checkBaseComponentExists,
					GlobalVars:               globalAndAnsibleVars,
					GlobalSettings:           globalAndAnsibleSettings,
					GlobalEnv:                globalAndAnsibleEnv,
					GlobalAuth:               globalAndAnsibleAuth,
					GlobalSecrets:            globalSecretsSection,
					GlobalDependencies:       globalAndAnsibleDependencies,
					GlobalMetadata:           globalMetadataSection,
					GlobalComponentRetry:     globalRetrySection,
					GlobalCommand:            ansibleCommand,
					GlobalSourceSection:      ansibleSource,
					GlobalProvisionSection:   ansibleProvision,
					AtmosGlobalAuthMap:       atmosAuthConfig,
					AtmosConfig:              atmosConfig,
				}, nil
			}

			var err error
			var ansibleComponentsDeferredContexts map[string]ComponentDeferredContexts
			ansibleComponents, ansibleComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allAnsibleComponentsMap, buildAnsibleOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.AnsibleComponentType] = ansibleComponentsDeferredContexts
		}
	}

	// Process all Kubernetes components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.KubernetesComponentType {
		if allKubernetesComponents, ok := globalComponentsSection[cfg.KubernetesComponentType]; ok {
			allKubernetesComponentsMap, ok := allKubernetesComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
			}

			kubernetesComponentsBasePath := ""
			if atmosConfig != nil {
				kubernetesComponentsBasePath = atmosConfig.KubernetesDirAbsolutePath
				if kubernetesComponentsBasePath == "" {
					kubernetesComponentsBasePath = atmosConfig.Components.Kubernetes.BasePath
				}
			}

			// Build options for each Kubernetes component.
			buildKubernetesOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:              cfg.KubernetesComponentType,
					Component:                  component,
					Stack:                      stack,
					StackName:                  stackName,
					ComponentMap:               componentMap,
					AllComponentsMap:           allKubernetesComponentsMap,
					ComponentsBasePath:         kubernetesComponentsBasePath,
					CheckBaseComponentExists:   checkBaseComponentExists,
					GlobalVars:                 globalAndKubernetesVars,
					GlobalSettings:             globalAndKubernetesSettings,
					GlobalEnv:                  globalAndKubernetesEnv,
					GlobalAuth:                 globalAndKubernetesAuth,
					GlobalSecrets:              globalSecretsSection,
					GlobalDependencies:         globalAndKubernetesDependencies,
					GlobalMetadata:             globalMetadataSection,
					GlobalComponentRetry:       globalRetrySection,
					GlobalCommand:              kubernetesCommand,
					AtmosGlobalAuthMap:         atmosAuthConfig,
					GlobalAndTerraformHooks:    globalAndKubernetesHooks,
					GlobalAndTerraformGenerate: globalAndKubernetesGenerate,
					GlobalSourceSection:        kubernetesSource,
					GlobalProvisionSection:     kubernetesProvision,
					GlobalKubernetesProvider:   kubernetesProvider,
					GlobalKubernetesPaths:      kubernetesPaths,
					GlobalKubernetesManifests:  kubernetesManifests,
					GlobalKubernetesRender:     kubernetesRender,
					GlobalKubernetesValidate:   kubernetesValidate,
					AtmosConfig:                atmosConfig,
				}, nil
			}

			var err error
			var kubernetesComponentsDeferredContexts map[string]ComponentDeferredContexts
			kubernetesComponents, kubernetesComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allKubernetesComponentsMap, buildKubernetesOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.KubernetesComponentType] = kubernetesComponentsDeferredContexts
		}
	}

	// Process all Helm components in parallel.
	if componentTypeFilter == "" || componentTypeFilter == cfg.HelmComponentType {
		if allHelmComponents, ok := globalComponentsSection[cfg.HelmComponentType]; ok {
			allHelmComponentsMap, ok := allHelmComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
			}

			helmComponentsBasePath := ""
			if atmosConfig != nil {
				helmComponentsBasePath = atmosConfig.HelmDirAbsolutePath
				if helmComponentsBasePath == "" {
					helmComponentsBasePath = atmosConfig.Components.Helm.BasePath
				}
			}

			// Build options for each Helm component.
			buildHelmOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:              cfg.HelmComponentType,
					Component:                  component,
					Stack:                      stack,
					StackName:                  stackName,
					ComponentMap:               componentMap,
					AllComponentsMap:           allHelmComponentsMap,
					ComponentsBasePath:         helmComponentsBasePath,
					CheckBaseComponentExists:   checkBaseComponentExists,
					GlobalVars:                 globalAndHelmVars,
					GlobalSettings:             globalAndHelmSettings,
					GlobalEnv:                  globalAndHelmEnv,
					GlobalAuth:                 globalAndHelmAuth,
					GlobalSecrets:              globalSecretsSection,
					GlobalDependencies:         globalAndHelmDependencies,
					GlobalMetadata:             globalMetadataSection,
					GlobalComponentRetry:       globalRetrySection,
					GlobalCommand:              helmCommand,
					GlobalPlugins:              globalHelmSection[cfg.PluginsSectionName],
					AtmosGlobalAuthMap:         atmosAuthConfig,
					GlobalAndTerraformHooks:    globalAndHelmHooks,
					GlobalAndTerraformGenerate: globalAndHelmGenerate,
					GlobalSourceSection:        helmSource,
					GlobalProvisionSection:     helmProvision,
					GlobalHelmLifecycle:        helmLifecycleDefaults,
					AtmosConfig:                atmosConfig,
				}, nil
			}

			var err error
			var helmComponentsDeferredContexts map[string]ComponentDeferredContexts
			helmComponents, helmComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allHelmComponentsMap, buildHelmOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.HelmComponentType] = helmComponentsDeferredContexts
		}
	}

	// Process all aws/cloudformation components in parallel. Each built-in
	// component type builds its own component-processing block with the same
	// shape by design — they're independently maintained per type (not all
	// types set every Global* field, e.g. GlobalDependencies), and extracting
	// a shared builder would need a variadic/options mechanism that doesn't
	// exist here and isn't worth introducing for this.
	if componentTypeFilter == "" || componentTypeFilter == cfg.CloudFormationComponentType {
		if allCloudFormationComponents, ok := globalComponentsSection[cfg.CloudFormationComponentType]; ok {
			allCloudFormationComponentsMap, ok := allCloudFormationComponents.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf(errFormatWithFile, errUtils.ErrInvalidConfig, stackName)
			}

			cloudFormationComponentsBasePath := ""
			if atmosConfig != nil {
				cloudFormationComponentsBasePath = atmosConfig.CloudFormationDirAbsolutePath
				if cloudFormationComponentsBasePath == "" {
					cloudFormationComponentsBasePath = atmosConfig.Components.CloudFormation.BasePath
				}
			}

			// Build options for each aws/cloudformation component.
			buildCloudFormationOpts := func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error) {
				return &ComponentProcessorOptions{
					ComponentType:                cfg.CloudFormationComponentType,
					GlobalCloudFormationDefaults: cfnmanifest.DefaultsSection(config),
					TypeCloudFormationDefaults:   cfnmanifest.DefaultsSection(globalCloudFormationSection),
					Component:                    component,
					Stack:                        stack,
					StackName:                    stackName,
					ComponentMap:                 componentMap,
					AllComponentsMap:             allCloudFormationComponentsMap,
					ComponentsBasePath:           cloudFormationComponentsBasePath,
					CheckBaseComponentExists:     checkBaseComponentExists,
					GlobalVars:                   globalAndCloudFormationVars,
					GlobalSettings:               globalAndCloudFormationSettings,
					GlobalEnv:                    globalAndCloudFormationEnv,
					GlobalAuth:                   globalAndCloudFormationAuth,
					GlobalDependencies:           globalAndCloudFormationDependencies,
					GlobalMetadata:               globalMetadataSection,
					GlobalComponentRetry:         globalRetrySection,
					GlobalCommand:                cloudFormationCommand,
					GlobalSecrets:                globalSecretsSection,
					AtmosGlobalAuthMap:           atmosAuthConfig,
					GlobalAndTerraformHooks:      globalAndCloudFormationHooks,
					GlobalSourceSection:          cloudFormationSource,
					GlobalProvisionSection:       cloudFormationProvision,
					AtmosConfig:                  atmosConfig,
				}, nil
			}

			var err error
			var cloudFormationComponentsDeferredContexts map[string]ComponentDeferredContexts
			cloudFormationComponents, cloudFormationComponentsDeferredContexts, err = processComponentsInParallel(atmosConfig, allCloudFormationComponentsMap, buildCloudFormationOpts)
			if err != nil {
				return nil, nil, err
			}
			allDeferredContexts[cfg.CloudFormationComponentType] = cloudFormationComponentsDeferredContexts
		}
	}

	allComponents[cfg.TerraformComponentType] = terraformComponents
	allComponents[cfg.HelmfileComponentType] = helmfileComponents
	allComponents[cfg.PackerComponentType] = packerComponents
	allComponents[cfg.AnsibleComponentType] = ansibleComponents
	allComponents[cfg.KubernetesComponentType] = kubernetesComponents
	allComponents[cfg.HelmComponentType] = helmComponents
	allComponents[cfg.CloudFormationComponentType] = cloudFormationComponents

	// Include custom component types (component types not processed above).
	// Custom components don't need the same processing as built-in types - they just
	// pass through with global vars/settings merged. This enables custom commands to
	// access component configuration via {{ .Component.* }} templates.
	for componentType, components := range globalComponentsSection {
		if cfg.IsBuiltinStackKind(componentType) {
			continue // Already processed above.
		}
		// Skip if filter is set and doesn't match this custom type.
		if componentTypeFilter != "" && componentTypeFilter != componentType {
			continue
		}
		componentsMap, ok := components.(map[string]any)
		if !ok {
			continue
		}
		// The stack-level component-type section (e.g. top-level `container:` or
		// `emulator:`) provides defaults for every component of this type, the same
		// way `terraform:` does for Terraform components.
		typeDefaults, typeDefaultsErr := customComponentTypeDefaults(config, componentType, stackName)
		if typeDefaultsErr != nil {
			return nil, nil, typeDefaultsErr
		}
		// For each custom component, merge global vars/settings into component section.
		processedComponents := make(map[string]any)
		for componentName, componentConfig := range componentsMap {
			componentMap, ok := componentConfig.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("%w: custom component '%s' in type '%s' must be a map, got %T in stack '%s'",
					errUtils.ErrInvalidComponentMapType, componentName, componentType, componentConfig, stackName)
			}
			// Resolve `metadata.inherits` and deep-merge base components so custom
			// component types (e.g. container) honor catalog/abstract defaults the
			// same way built-in types do. This deep-merges ALL top-level component
			// keys (image/build/run/composition/vars/...), not just vars/settings/env.
			resolvedMap, inheritErr := resolveCustomComponentInheritance(atmosConfig, componentMap, componentsMap, map[string]bool{})
			if inheritErr != nil {
				return nil, nil, inheritErr
			}
			// Component-type defaults sit beneath the component's own (and inherited) config.
			componentMap, err = mergeCustomComponentTypeDefaults(
				effectiveAtmosConfig(atmosConfig, globalSettingsSection), typeDefaults, resolvedMap,
			)
			if err != nil {
				return nil, nil, err
			}
			// Merge global vars into component vars.
			componentVars := map[string]any{}
			for k, v := range globalVarsSection {
				componentVars[k] = v
			}
			if vars, ok := componentMap[cfg.VarsSectionName].(map[string]any); ok {
				for k, v := range vars {
					componentVars[k] = v
				}
			}
			componentMap[cfg.VarsSectionName] = componentVars
			// Merge global settings into component settings.
			componentSettings := map[string]any{}
			for k, v := range globalSettingsSection {
				componentSettings[k] = v
			}
			if settings, ok := componentMap[cfg.SettingsSectionName].(map[string]any); ok {
				for k, v := range settings {
					componentSettings[k] = v
				}
			}
			if len(componentSettings) > 0 {
				componentMap[cfg.SettingsSectionName] = componentSettings
			}
			// Merge global env into component env.
			componentEnv := map[string]any{}
			for k, v := range globalEnvSection {
				componentEnv[k] = v
			}
			if envMap, ok := componentMap[cfg.EnvSectionName].(map[string]any); ok {
				for k, v := range envMap {
					componentEnv[k] = v
				}
			}
			if len(componentEnv) > 0 {
				componentMap[cfg.EnvSectionName] = componentEnv
			}
			// Deep-merge global metadata into component metadata (component-local wins),
			// consistent with how built-in component types merge metadata in
			// mergeComponentConfigurations, so nested maps like `labels`/`custom`
			// retain non-conflicting keys from both sides instead of being replaced wholesale.
			componentLocalMetadata, _ := componentMap[cfg.MetadataSectionName].(map[string]any)
			componentMetadata, mergeErr := m.Merge(atmosConfig, []map[string]any{globalMetadataSection, componentLocalMetadata})
			if mergeErr != nil {
				return nil, nil, mergeErr
			}
			if len(componentMetadata) > 0 {
				componentMap[cfg.MetadataSectionName] = componentMetadata
			}
			// Deep-merge global retry into component retry (component-local wins, and
			// any base-component retry was already folded into componentMap by
			// resolveCustomComponentInheritance above), consistent with how built-in
			// component types merge retry in mergeComponentConfigurations. Derive the
			// effective merge config from the component's resolved settings so
			// `settings.list_merge_strategy: append` is honored for retry.conditions
			// too, not just replaced wholesale.
			componentLocalRetry, _ := componentMap[cfg.RetrySectionName].(map[string]any)
			effectiveCfg := effectiveAtmosConfig(atmosConfig, componentSettings)
			componentRetry, retryMergeErr := m.Merge(effectiveCfg, []map[string]any{globalRetrySection, componentLocalRetry})
			if retryMergeErr != nil {
				return nil, nil, retryMergeErr
			}
			if len(componentRetry) > 0 {
				componentMap[cfg.RetrySectionName] = componentRetry
			}
			// Add metadata fields expected by the template system.
			componentMap["component"] = componentName
			componentMap[cfg.ComponentTypeSectionName] = componentType
			processedComponents[componentName] = componentMap
		}
		allComponents[componentType] = processedComponents
	}

	result := map[string]any{
		cfg.ComponentsSectionName: allComponents,
	}

	// Include the stack-level 'name' field if it was set.
	if stackManifestName != "" {
		result[cfg.NameSectionName] = stackManifestName
	}

	// Include the stack-level 'version' section if it was set, so
	// `EffectiveTrackFromStack` can resolve the stack-asserted track.
	if stackVersionSection != nil {
		result[cfg.VersionSectionName] = stackVersionSection
	}

	return result, allDeferredContexts, nil
}

// resolveCustomComponentInheritance resolves a custom component's
// `metadata.inherits` chain and deep-merges the base components (in listed
// order, later wins) beneath the component's own config (highest precedence).
// It deep-merges ALL top-level keys, so custom component types honor catalog and
// abstract defaults like built-in types do. `visited` tracks the current
// resolution path to guard against inheritance cycles (backtracked per branch so
// diamond inheritance still resolves). Components with no `metadata.inherits` are
// returned unchanged.
func resolveCustomComponentInheritance(
	atmosConfig *schema.AtmosConfiguration,
	componentMap map[string]any,
	allComponents map[string]any,
	visited map[string]bool,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "exec.resolveCustomComponentInheritance")()

	bases, err := customComponentInheritsBases(componentMap)
	if err != nil {
		return nil, err
	}
	if len(bases) == 0 {
		return componentMap, nil
	}

	merged := map[string]any{}
	for _, baseName := range bases {
		if visited[baseName] {
			continue // cycle guard
		}
		baseConfig, ok := allComponents[baseName].(map[string]any)
		if !ok {
			continue // unknown base — lenient skip (mirrors describe's tolerance)
		}

		visited[baseName] = true
		resolvedBase, err := resolveCustomComponentInheritance(atmosConfig, baseConfig, allComponents, visited)
		delete(visited, baseName) // backtrack so siblings can reuse a shared ancestor
		if err != nil {
			return nil, err
		}

		sanitizedBase, err := sanitizeBaseForInheritance(resolvedBase)
		if err != nil {
			return nil, err
		}
		// Merge this base's identities under the spellings already inherited, so a later base overrides an
		// earlier one under a single key even when the two spell an identity differently.
		alignBaseAuthSpellings(merged, sanitizedBase)
		if merged, err = m.Merge(atmosConfig, []map[string]any{merged, sanitizedBase}); err != nil {
			return nil, err
		}
	}

	selfCopy, err := m.DeepCopyMap(componentMap)
	if err != nil {
		return nil, err
	}
	// A default identity declared by the component supersedes the defaults it inherits.
	clearSupersededInheritedAuthDefaults(merged, selfCopy)
	return m.Merge(atmosConfig, []map[string]any{merged, selfCopy})
}

// customComponentInheritsBases returns the ordered base component names from a
// component's `metadata.inherits` list. A `metadata.inherits` that is present
// but not a list is a config error and is reported rather than silently ignored.
func customComponentInheritsBases(componentMap map[string]any) ([]string, error) {
	metadata, ok := componentMap[cfg.MetadataSectionName].(map[string]any)
	if !ok {
		return nil, nil
	}
	rawInherits, exists := metadata[cfg.InheritsSectionName]
	if !exists {
		return nil, nil
	}
	inherits, ok := rawInherits.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: custom component metadata.%s must be a list", errUtils.ErrInvalidComponentMetadataInherits, cfg.InheritsSectionName)
	}
	bases := make([]string, 0, len(inherits))
	for _, item := range inherits {
		name, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%w: custom component metadata.%s must contain only strings", errUtils.ErrInvalidComponentMetadataInherits, cfg.InheritsSectionName)
		}
		if name != "" {
			bases = append(bases, name)
		}
	}
	return bases, nil
}

// sanitizeBaseForInheritance deep-copies a base component and strips the
// per-component metadata fields (`type`, `inherits`, `component`) so an abstract
// base does not poison a concrete component (e.g. mark it abstract).
func sanitizeBaseForInheritance(base map[string]any) (map[string]any, error) {
	clone, err := m.DeepCopyMap(base)
	if err != nil {
		return nil, err
	}
	if metadata, ok := clone[cfg.MetadataSectionName].(map[string]any); ok {
		delete(metadata, "type")
		delete(metadata, cfg.InheritsSectionName)
		delete(metadata, cfg.ComponentSectionName)
		if len(metadata) == 0 {
			delete(clone, cfg.MetadataSectionName)
		}
	}
	return clone, nil
}

// componentProcessResult holds the result of processing a single component in parallel.
type componentProcessResult struct {
	component        string
	comp             map[string]any
	deferredContexts ComponentDeferredContexts
	err              error
}

// componentWork holds the component name and its processing options.
type componentWork struct {
	component string
	opts      *ComponentProcessorOptions
}

// buildComponentWork pre-builds all component options before parallel processing.
// This ensures each goroutine gets isolated copies of global configurations,
// preventing race conditions in the merge library.
func buildComponentWork(
	componentsMap map[string]any,
	optsBuilder func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error),
) ([]componentWork, error) {
	work := make([]componentWork, 0, len(componentsMap))

	for cmp, v := range componentsMap {
		componentMap, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w for component %s", errUtils.ErrInvalidComponentMapType, cmp)
		}

		opts, err := optsBuilder(cmp, componentMap)
		if err != nil {
			return nil, err
		}

		work = append(work, componentWork{component: cmp, opts: opts})
	}

	return work, nil
}

// processComponentsInParallel processes all components of a specific type in parallel.
// This function parallelizes the expensive component processing work while ensuring
// all errors are properly captured and returned.
//
// IMPORTANT: To avoid race conditions during parallel processing, we must ensure that
// each goroutine gets its own copy of shared data structures. The optsBuilder function
// is responsible for creating independent copies of global configuration maps.
func processComponentsInParallel(
	atmosConfig *schema.AtmosConfiguration,
	componentsMap map[string]any,
	optsBuilder func(component string, componentMap map[string]any) (*ComponentProcessorOptions, error),
) (map[string]any, map[string]ComponentDeferredContexts, error) {
	defer perf.Track(atmosConfig, "exec.processComponentsInParallel")()

	if len(componentsMap) == 0 {
		return map[string]any{}, map[string]ComponentDeferredContexts{}, nil
	}

	// Pre-build all component options before starting parallel processing.
	work, err := buildComponentWork(componentsMap, optsBuilder)
	if err != nil {
		return nil, nil, err
	}

	// Create channels for results.
	results := make(chan componentProcessResult, len(work))
	var wg sync.WaitGroup

	// Process each component in parallel.
	for _, w := range work {
		wg.Add(1)
		go func(component string, opts *ComponentProcessorOptions) {
			defer wg.Done()

			// Process the component (expensive: inheritance, backend, settings, etc.).
			result, err := processComponent(opts)
			if err != nil {
				results <- componentProcessResult{component: component, err: err}
				return
			}

			// Merge component configurations.
			comp, deferredContexts, err := mergeComponentConfigurations(atmosConfig, opts, result)
			results <- componentProcessResult{component: component, comp: comp, deferredContexts: deferredContexts, err: err}
		}(w.component, w.opts)
	}

	// Close results channel when all goroutines are done.
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results from all goroutines.
	processedComponents := make(map[string]any, len(work))
	processedDeferredContexts := make(map[string]ComponentDeferredContexts, len(work))
	for result := range results {
		if result.err != nil {
			return nil, nil, result.err
		}
		processedComponents[result.component] = result.comp
		processedDeferredContexts[result.component] = result.deferredContexts
	}

	return processedComponents, processedDeferredContexts, nil
}
