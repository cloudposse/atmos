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
// An unevaluated YAML function is returned as the plain string "!tag argument" in every result:
// the maps hold plain strings, and the YAML documents hold plain string scalars instead of
// custom tags, so tools without Atmos tag support (such as Terraform's yamldecode) can read them.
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
	listResult, mapResult, rawStackConfigs, _, err := exec.ProcessYAMLConfigFiles(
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
		return listResult, mapResult, rawStackConfigs, err
	}
	names := make([]string, len(filePaths))
	for i, filePath := range filePaths {
		names[i] = exec.StackFileName(stacksBasePath, filePath)
	}
	plainStacks := yamlsource.PlainMap(mapResult)
	listResult, err = plainStackDocuments(listResult, names, mapResult, plainStacks)
	if err != nil {
		return nil, nil, nil, err
	}
	return listResult, plainStacks, plainStackConfigs(rawStackConfigs), nil
}

// ProcessYAMLConfigFile takes a path to a YAML stack manifest, recursively
// processes and deep-merges all the imports, and returns the processing result.
//
// PUBLIC API - DO NOT REMOVE. Unevaluated YAML functions in the result are returned as plain
// "!tag argument" strings, never as Atmos's internal source transport.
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
	// Plain returns a value of the input's type: the same pointer, or a converted copy.
	return yamlsource.Plain(result).(*schema.StackManifestProcessingResult), nil
}
