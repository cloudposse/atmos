package exec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// The steps of ValidateStacksWithOptions, in the order it runs them.

// newValidateStacksOptions applies the options passed to ValidateStacksWithOptions.
func newValidateStacksOptions(opts []ValidateStacksOption) validateStacksOptions {
	var options validateStacksOptions
	for _, opt := range opts {
		opt(&options)
	}
	return options
}

// stacksDirectoryState reports whether the stacks directory is missing, and whether validation has
// nothing to do.
//
// A project can use Atmos strictly for CLI configuration, components, or
// workflows and legitimately have no stacks directory. Validation is a
// no-op in that case; a missing imported manifest is still reported later
// once a stack base directory exists and manifests are discovered.
// Discovered components are still validated without a stacks directory.
func stacksDirectoryState(atmosConfig *schema.AtmosConfiguration) (missing, skip bool, err error) {
	if atmosConfig.StacksBaseAbsolutePath == "" {
		return false, false, nil
	}
	_, statErr := os.Stat(atmosConfig.StacksBaseAbsolutePath)
	switch {
	case os.IsNotExist(statErr):
		return true, !atmosConfig.HasComponentDiscovery(), nil
	case statErr != nil:
		return false, false, statErr
	default:
		return false, false, nil
	}
}

// componentStackMessages reports Terraform and Helmfile components defined more than once in the same
// stack and, when requested, required component dependencies whose target cannot be used.
func componentStackMessages(atmosConfig *schema.AtmosConfiguration, stacksMap map[string]any, options *validateStacksOptions) ([]string, error) {
	var messages []string
	for _, sectionName := range []string{cfg.TerraformSectionName, cfg.HelmfileSectionName} {
		componentStackMap, err := createComponentStackMap(atmosConfig, stacksMap, sectionName)
		if err != nil {
			return nil, err
		}
		errorList, err := checkComponentStackMap(stacksMap, sectionName, componentStackMap)
		if err != nil {
			return nil, err
		}
		messages = append(messages, errorList...)
	}

	// Required component dependencies whose target is missing, abstract, or disabled fail every command
	// that runs components in dependency order, so report them here as well.
	if !options.dependencies {
		return messages, nil
	}
	errorList, err := requiredDependencyMessages(atmosConfig, stacksMap)
	if err != nil {
		return nil, err
	}
	return append(messages, errorList...), nil
}

// validationView returns the configuration used to read manifests during validation.
//
// Additional manifests may contain imports absent from the selected stacks. Give
// those reads a validation view so they cannot alter the discovered inventory.
func validationView(atmosConfig *schema.AtmosConfiguration) *schema.AtmosConfiguration {
	runtime, ok := atmosConfig.ComponentConfigurations.(schema.ComponentConfigurationValidationRuntime)
	if !ok {
		return atmosConfig
	}
	validationConfig := *atmosConfig
	validationConfig.ComponentConfigurations = runtime.ForValidation()
	return &validationConfig
}

// resolveManifestSchemaPath returns the path of the Atmos manifest JSON Schema to validate with.
//
// Check if the Atmos manifest JSON Schema is configured and the file exists
// The path to the Atmos manifest JSON Schema can be absolute path or a path relative to the `base_path` setting in `atmos.yaml`.
func resolveManifestSchemaPath(atmosConfig *schema.AtmosConfiguration) (string, error) {
	manifestSchema := atmosConfig.GetSchemaRegistry("atmos")
	atmosManifestJsonSchemaFileAbsPath := filepath.Join(atmosConfig.BasePath, manifestSchema.Manifest)

	switch {
	case manifestSchema.Manifest == "":
		// If the validation schema location is not specified, use the embedded one
		log.Debug("Atmos JSON Schema is not configured. Using the default embedded schema")
		return getEmbeddedSchemaPath(atmosConfig)
	case u.FileExists(manifestSchema.Manifest):
		return manifestSchema.Manifest, nil
	case u.FileExists(atmosManifestJsonSchemaFileAbsPath):
		return atmosManifestJsonSchemaFileAbsPath, nil
	case u.IsURL(manifestSchema.Manifest):
		return downloadSchemaFromURL(atmosConfig)
	default:
		//nolint:err113,staticcheck // ST1005: user-facing TUI text moved unchanged; we should update this later.
		return "", fmt.Errorf("Schema file '%s' not found. Configure via:\n"+
			"1. 'schemas.atmos.manifest' in atmos.yaml\n"+
			"2. ATMOS_SCHEMAS_ATMOS_MANIFEST env var\n"+
			"3. --schemas-atmos-manifest flag\n\n"+
			"Accepts: absolute path, path relative to base_path, or URL",
			manifestSchema.Manifest)
	}
}

// manifestValidationMessages validates every stack manifest against the schema and the Atmos sections,
// and returns one message per manifest that fails.
func manifestValidationMessages(atmosConfig *schema.AtmosConfiguration, stacksDirMissing bool, schemaPath string) ([]string, error) {
	stackConfigFilesAbsolutePaths, err := stackManifestsToValidate(atmosConfig, stacksDirMissing)
	if err != nil {
		return nil, err
	}
	inputs, err := expandManifestInputs(stackConfigFilesAbsolutePaths, atmosConfig.TrackProvenance, false, nil)
	if err != nil {
		return nil, err
	}
	warnDeprecatedStackFields(atmosConfig, schemaPath, inputs)

	log.Debug("Validating all YAML files in the folder and all subfolders (excluding template files)",
		"folder", filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath))

	messages := topLevelManifestMessages(atmosConfig, inputs, schemaPath)
	discoveredErrors, err := validateDiscoveredManifests(atmosConfig, schemaPath)
	if err != nil {
		return nil, err
	}
	return append(messages, discoveredErrors...), nil
}

// topLevelManifestMessages processes every top-level manifest for schema validation. The earlier
// FindStacksMap call resolves component inheritance as logical groups.
//
// Track imported files to avoid processing them at the top level
// This ensures we see the full import chain in error messages.
func topLevelManifestMessages(atmosConfig *schema.AtmosConfiguration, inputs []stackManifestInput, schemaPath string) []string {
	importedFiles := importedManifests(atmosConfig, inputs, schemaPath)

	var messages []string
	for _, input := range inputs {
		relativeFilePath := u.TrimBasePathFromPath(atmosConfig.StacksBaseAbsolutePath+"/", input.path)

		// Normalize the path to match how imports are stored (without extension)
		relativeFilePathNoExt := strings.TrimSuffix(relativeFilePath, filepath.Ext(relativeFilePath))

		// Skip if this file is imported by another file
		if importedFiles[relativeFilePathNoExt] {
			log.Debug("Skipping imported file (will be processed via parent)", "file", relativeFilePath)
			continue
		}
		if _, err := validateManifestInput(atmosConfig, input, false, schemaPath); err != nil {
			// Collect the error from ProcessYAMLConfigFile
			messages = append(messages, err.Error())
		}
	}
	return messages
}

// importedManifests returns the manifests imported by any of the inputs, keyed by their import path.
func importedManifests(atmosConfig *schema.AtmosConfiguration, inputs []stackManifestInput, schemaPath string) map[string]bool {
	importedFiles := make(map[string]bool)
	for _, input := range inputs {
		firstPassResult, err := validateManifestInput(atmosConfig, input, true, schemaPath)
		// The first pass is best-effort import discovery; processing errors are
		// reported by the second pass.
		if err != nil {
			log.Trace("Skipping import discovery for manifest", "file", input.path, "error", err)
			continue
		}

		// Track all imported files
		for importPath := range firstPassResult.ImportsConfig {
			importedFiles[importPath] = true
		}
	}
	return importedFiles
}
