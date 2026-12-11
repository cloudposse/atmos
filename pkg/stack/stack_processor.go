package stack

import (
	"github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// ProcessYAMLConfigFiles takes a list of paths to stack manifests, processes and deep-merges all imports, and returns a list of stack configs.
//
// PUBLIC API - DO NOT REMOVE. Programs that embed Atmos call it (for example
// terraform-provider-utils, data "utils_stack_config_yaml" and "utils_spacelift_stack_config").
// An unevaluated YAML function is never returned as Atmos's internal source transport: the maps
// hold yamlsource.Unevaluated values (see yamlsource.Public), and the YAML documents hold the
// tagged nodes the Atmos CLI prints, such as `!env "AWS_REGION"`. On an edition before explicit
// YAML tags both hold the legacy "!tag argument" strings instead (see yamlsource.Unevaluated).
func ProcessYAMLConfigFiles(
	atmosConfig *schema.AtmosConfiguration,
	stacksBasePath string,
	terraformComponentsBasePath string,
	helmfileComponentsBasePath string,
	packerComponentsBasePath string,
	ansibleComponentsBasePath string,
	filePaths []string,
	processStackDeps bool,
	processComponentDeps bool,
	ignoreMissingFiles bool,
) (
	[]string,
	map[string]any,
	map[string]map[string]any,
	error,
) {
	defer perf.Track(atmosConfig, "stack.ProcessYAMLConfigFiles")()

	// Deliberately discards internal/exec.ProcessYAMLConfigFiles' deferred-contexts return value:
	// this package re-exports a stable public API, and internal/exec.ComponentDeferredContexts is
	// an internal-only type callers outside the module could never meaningfully use.
	documents, mapResult, rawStackConfigs, _, err := exec.ProcessYAMLConfigFiles(
		atmosConfig,
		stacksBasePath,
		terraformComponentsBasePath,
		helmfileComponentsBasePath,
		packerComponentsBasePath,
		ansibleComponentsBasePath,
		filePaths,
		processStackDeps,
		processComponentDeps,
		ignoreMissingFiles,
	)
	if err != nil {
		return nil, mapResult, rawStackConfigs, err
	}
	// HCL files can expand into several documents. Each document carries the
	// exact key assigned by the processor, in manifest order.
	names := make([]string, len(documents))
	listResult := make([]string, len(documents))
	for i, document := range documents {
		names[i] = document.Name
		listResult[i] = document.YAML
	}
	publicStacks := yamlsource.PublicMap(mapResult)
	listResult, err = publicStackDocuments(listResult, names, mapResult, publicStacks)
	if err != nil {
		return nil, nil, nil, err
	}
	return listResult, publicStacks, publicStackConfigs(rawStackConfigs), nil
}

// ProcessYAMLConfigFile takes a path to a YAML stack manifest, recursively
// processes and deep-merges all the imports, and returns the processing result.
//
// PUBLIC API - DO NOT REMOVE. Unevaluated YAML functions in the result are returned as
// yamlsource.Unevaluated values, never as Atmos's internal source transport (on an edition
// before explicit YAML tags they stay "!tag argument" strings; see yamlsource.Unevaluated).
func ProcessYAMLConfigFile(
	atmosConfig *schema.AtmosConfiguration,
	basePath string,
	filePath string,
	importsConfig map[string]map[string]any,
	context map[string]any,
	ignoreMissingFiles bool,
	skipTemplatesProcessingInImports bool,
	ignoreMissingTemplateValues bool,
	skipIfMissing bool,
	parentTerraformOverridesInline map[string]any,
	parentTerraformOverridesImports map[string]any,
	parentHelmfileOverridesInline map[string]any,
	parentHelmfileOverridesImports map[string]any,
	atmosManifestJsonSchemaFilePath string,
) (*schema.StackManifestProcessingResult, error) {
	defer perf.Track(atmosConfig, "stack.ProcessYAMLConfigFile")()

	result, err := exec.ProcessYAMLConfigFile(
		atmosConfig,
		basePath,
		filePath,
		importsConfig,
		context,
		ignoreMissingFiles,
		skipTemplatesProcessingInImports,
		ignoreMissingTemplateValues,
		skipIfMissing,
		parentTerraformOverridesInline,
		parentTerraformOverridesImports,
		parentHelmfileOverridesInline,
		parentHelmfileOverridesImports,
		atmosManifestJsonSchemaFilePath,
	)
	if err != nil || result == nil {
		return result, err
	}
	// Public returns a value of the input's type: the same pointer, or a converted copy.
	return yamlsource.Public(result).(*schema.StackManifestProcessingResult), nil
}
