package exec

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
	componentcfg "github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/datafetcher"
	"github.com/cloudposse/atmos/pkg/downloader"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/validator"
)

const atmosManifestDefaultFileName = "schemas/atmos/atmos-manifest/1.0/atmos-manifest.json"

// ExecuteValidateStacksCmd executes `validate stacks` command.
func ExecuteValidateStacksCmd(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "exec.ExecuteValidateStacksCmd")()

	// Initialize spinner.
	s := spinner.New("Validating Atmos Stacks...")
	s.Start()

	// Process CLI arguments.
	info, err := ProcessCommandLineArgs("", cmd, args, nil)
	if err != nil {
		s.Stop()
		return err
	}

	atmosConfig, err := cfg.InitCliConfig(info, true)
	if err != nil {
		s.Stop()
		return err
	}

	flags := cmd.Flags()
	schemasAtmosManifestFlag, err := flags.GetString("schemas-atmos-manifest")
	if err != nil {
		s.Stop()
		return err
	}

	if schemasAtmosManifestFlag != "" {
		atmosConfig.SetSchemaRegistry("atmos", schema.SchemaRegistry{
			Manifest: schemasAtmosManifestFlag,
		})
	}

	err = ValidateStacksWithOptions(&atmosConfig, WithDependencyValidation())
	if err != nil {
		s.Error("Stack validation failed")
		return err
	}
	s.Success("All stacks validated successfully")
	log.Debug("Stack validation completed")
	return nil
}

// ValidateStacks validates Atmos stack configuration.
func ValidateStacks(atmosConfig *schema.AtmosConfiguration) error {
	return ValidateStacksWithOptions(atmosConfig)
}

// ValidateStacksWithOptions validates Atmos stack configuration with the selected optional checks.
func ValidateStacksWithOptions(atmosConfig *schema.AtmosConfiguration, opts ...ValidateStacksOption) error {
	defer perf.Track(atmosConfig, "exec.ValidateStacksWithOptions")()

	var options validateStacksOptions
	for _, opt := range opts {
		opt(&options)
	}
	// A project can use Atmos strictly for CLI configuration, components, or
	// workflows and legitimately have no stacks directory. Validation is a
	// no-op in that case; a missing imported manifest is still reported later
	// once a stack base directory exists and manifests are discovered.
	// Discovered components are still validated without a stacks directory.
	stacksDirMissing := false
	if atmosConfig.StacksBaseAbsolutePath != "" {
		if _, err := os.Stat(atmosConfig.StacksBaseAbsolutePath); os.IsNotExist(err) {
			if !atmosConfig.HasComponentDiscovery() {
				return nil
			}
			stacksDirMissing = true
		} else if err != nil {
			return err
		}
	}

	var validationErrorMessages []string

	// 1. Process top-level stack manifests and detect duplicate components in the same stack
	stacksMap, _, _, err := FindStacksMap(atmosConfig, false)
	if err != nil {
		return err
	}

	terraformComponentStackMap, err := createComponentStackMap(atmosConfig, stacksMap, cfg.TerraformSectionName)
	if err != nil {
		return err
	}

	errorList, err := checkComponentStackMap(stacksMap, cfg.TerraformSectionName, terraformComponentStackMap)
	if err != nil {
		return err
	}
	validationErrorMessages = append(validationErrorMessages, errorList...)

	helmfileComponentStackMap, err := createComponentStackMap(atmosConfig, stacksMap, cfg.HelmfileSectionName)
	if err != nil {
		return err
	}

	errorList, err = checkComponentStackMap(stacksMap, cfg.HelmfileSectionName, helmfileComponentStackMap)
	if err != nil {
		return err
	}
	validationErrorMessages = append(validationErrorMessages, errorList...)

	// Required component dependencies whose target is missing, abstract, or disabled fail every command
	// that runs components in dependency order, so report them here as well.
	if options.dependencies {
		errorList, err = requiredDependencyMessages(atmosConfig, stacksMap)
		if err != nil {
			return err
		}
		validationErrorMessages = append(validationErrorMessages, errorList...)
	}

	// Additional manifests may contain imports absent from the selected stacks. Give
	// those reads a validation view so they cannot alter the discovered inventory.
	if runtime, ok := atmosConfig.ComponentConfigurations.(schema.ComponentConfigurationValidationRuntime); ok {
		validationConfig := *atmosConfig
		validationConfig.ComponentConfigurations = runtime.ForValidation()
		atmosConfig = &validationConfig
	}

	// 2. Check all YAML stack manifests defined in the infrastructure
	// It will check YAML syntax and all the Atmos sections defined in the manifests

	// Check if the Atmos manifest JSON Schema is configured and the file exists
	// The path to the Atmos manifest JSON Schema can be absolute path or a path relative to the `base_path` setting in `atmos.yaml`
	var atmosManifestJsonSchemaFilePath string
	manifestSchema := atmosConfig.GetSchemaRegistry("atmos")
	atmosManifestJsonSchemaFileAbsPath := filepath.Join(atmosConfig.BasePath, manifestSchema.Manifest)

	switch {
	case manifestSchema.Manifest == "":
		// If the validation schema location is not specified, use the embedded one
		f, err := getEmbeddedSchemaPath(atmosConfig)
		if err != nil {
			return err
		}
		atmosManifestJsonSchemaFilePath = f
		log.Debug("Atmos JSON Schema is not configured. Using the default embedded schema")
	case u.FileExists(manifestSchema.Manifest):
		atmosManifestJsonSchemaFilePath = manifestSchema.Manifest
	case u.FileExists(atmosManifestJsonSchemaFileAbsPath):
		atmosManifestJsonSchemaFilePath = atmosManifestJsonSchemaFileAbsPath
	case u.IsURL(manifestSchema.Manifest):
		atmosManifestJsonSchemaFilePath, err = downloadSchemaFromURL(atmosConfig)
		if err != nil {
			return err
		}
	default:
		//nolint:err113 // we should update this later currently it is used as error to be sent to TUI
		return fmt.Errorf("Schema file '%s' not found. Configure via:\n"+
			"1. 'schemas.atmos.manifest' in atmos.yaml\n"+
			"2. ATMOS_SCHEMAS_ATMOS_MANIFEST env var\n"+
			"3. --schemas-atmos-manifest flag\n\n"+
			"Accepts: absolute path, path relative to base_path, or URL",
			manifestSchema.Manifest)
	}

	stackConfigFilesAbsolutePaths, err := stackManifestsToValidate(atmosConfig, stacksDirMissing)
	if err != nil {
		return err
	}
	inputs, err := expandManifestInputs(stackConfigFilesAbsolutePaths, atmosConfig.TrackProvenance, false, nil)
	if err != nil {
		return err
	}
	warnDeprecatedStackFields(atmosConfig, atmosManifestJsonSchemaFilePath, inputs)

	log.Debug("Validating all YAML files in the folder and all subfolders (excluding template files)",
		"folder", filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath))

	// Track imported files to avoid processing them at the top level
	// This ensures we see the full import chain in error messages
	importedFiles := make(map[string]bool)
	allImportsConfig := make(map[string]map[string]any)

	// First pass: identify all imported files
	for _, input := range inputs {
		firstPassResult, err := validateManifestInput(atmosConfig, input, true, atmosManifestJsonSchemaFilePath)
		// The first pass is best-effort import discovery; processing errors are
		// reported by the second pass.
		if err != nil {
			continue
		}

		// Track all imported files
		for importPath := range firstPassResult.ImportsConfig {
			importedFiles[importPath] = true
			allImportsConfig[importPath] = firstPassResult.ImportsConfig[importPath]
		}
	}

	// Second pass: process every top-level file for schema validation. The
	// earlier FindStacksMap call resolves component inheritance as logical groups.
	for _, input := range inputs {
		filePath := input.path
		relativeFilePath := u.TrimBasePathFromPath(atmosConfig.StacksBaseAbsolutePath+"/", filePath)

		// Normalize the path to match how imports are stored (without extension)
		relativeFilePathNoExt := relativeFilePath
		ext := filepath.Ext(relativeFilePath)
		if ext != "" {
			relativeFilePathNoExt = strings.TrimSuffix(relativeFilePath, ext)
		}

		// Skip if this file is imported by another file
		if importedFiles[relativeFilePathNoExt] {
			log.Debug("Skipping imported file (will be processed via parent)", "file", relativeFilePath)
			continue
		}
		_, err := validateManifestInput(atmosConfig, input, false, atmosManifestJsonSchemaFilePath)
		if err != nil {
			// Collect the error from ProcessYAMLConfigFile
			validationErrorMessages = append(validationErrorMessages, err.Error())
		}
	}

	discoveredErrors, err := validateDiscoveredManifests(atmosConfig, atmosManifestJsonSchemaFilePath)
	if err != nil {
		return err
	}
	validationErrorMessages = append(validationErrorMessages, discoveredErrors...)

	if len(validationErrorMessages) > 0 {
		return errors.New(strings.Join(dedupeStrings(validationErrorMessages), "\n\n"))
	}

	return nil
}

func validateManifestInput(config *schema.AtmosConfiguration, input stackManifestInput, ignoreMissing bool, schemaPath string) (*schema.StackManifestProcessingResult, error) {
	options := input.options(&StackLoadOptions{IgnoreMissingFiles: ignoreMissing})
	return processManifestWithOptions(config, config.StacksBaseAbsolutePath, input.path, options, schemaPath)
}

// stackManifestsToValidate returns the YAML manifests whose schema is validated.
// A discovery-only project has no YAML stack directory, so it validates exactly
// the manifests that stacks.included_paths selected instead of treating the
// project root (and atmos.yaml itself) as a directory of stack manifests.
func stackManifestsToValidate(atmosConfig *schema.AtmosConfiguration, stacksDirMissing bool) ([]string, error) {
	if stacksDirMissing {
		return nil, nil
	}
	if atmosConfig.HasComponentDiscovery() && atmosConfig.Stacks.BasePath == "" {
		return atmosConfig.StackConfigFilesAbsolutePaths, nil
	}

	// Include (process and validate) all YAML files in the `stacks` folder in all subfolders
	includedPaths := []string{"**/*"}
	// Don't exclude any YAML files for validation except template files and user-configured exclusions
	excludedPaths := []string{
		// Exclude template files from validation since they may contain invalid YAML before being rendered
		"**/*.tmpl",
		"**/*.yaml.tmpl",
		"**/*.yml.tmpl",
	}
	// Also exclude paths specified in the atmos.yaml stacks.excluded_paths config
	// This prevents non-Atmos YAML files (e.g., Helm Chart.yaml) from being validated as stack manifests
	excludedPaths = append(excludedPaths, atmosConfig.Stacks.ExcludedPaths...)

	includeStackAbsPaths, err := u.JoinPaths(atmosConfig.StacksBaseAbsolutePath, includedPaths)
	if err != nil {
		return nil, err
	}

	for _, path := range atmosConfig.StackConfigFilesAbsolutePaths {
		if manifest.IsHCL(path) {
			includeStackAbsPaths = append(includeStackAbsPaths, path)
		}
	}
	stackConfigFilesAbsolutePaths, _, err := cfg.FindAllStackConfigsInPaths(atmosConfig, includeStackAbsPaths, excludedPaths)
	return stackConfigFilesAbsolutePaths, err
}

func warnDeprecatedStackFields(atmosConfig *schema.AtmosConfiguration, schemaPath string, inputs []stackManifestInput) {
	deprecatedSchema, err := validator.LoadDeprecatedYAMLSchema(atmosConfig, schemaPath)
	if err != nil {
		log.Warn("Unable to load schema for deprecated-field warnings", "schema", schemaPath, "error", err)
		return
	}
	for _, input := range inputs {
		file := input.path
		content, positions, err := manifestSource(file, true, input.options(nil))
		if err != nil {
			log.Warn("Unable to read stack file for deprecated-field warnings", "file", file, "error", err)
			continue
		}
		fields, err := deprecatedSchema.FindYAMLFields([]byte(content))
		if err != nil {
			log.Warn("Unable to scan stack file for deprecated-field warnings", "file", file, "error", err)
			continue
		}
		if positions == nil {
			positions = schemaFilePositions(file)
		}
		for _, field := range fields {
			position := u.GetYAMLPosition(positions, validator.NormalizeSchemaPath(field.Path))
			message := validator.FormatDeprecatedField(field)
			ui.Warningf("%s:%d:%d: warning: %s", displayPath(file), position.Line, position.Column, message)
		}
	}
}

// dedupeStrings drops exact-duplicate entries while preserving first-seen order.
// An imported manifest can be reached and schema-validated more than once while
// resolving a stack's import graph, so the same violation can otherwise be
// reported more than once for a single underlying mistake.
func dedupeStrings(messages []string) []string {
	seen := make(map[string]struct{}, len(messages))
	deduped := make([]string, 0, len(messages))
	for _, msg := range messages {
		if _, ok := seen[msg]; ok {
			continue
		}
		seen[msg] = struct{}{}
		deduped = append(deduped, msg)
	}
	return deduped
}

func createComponentStackMap(
	atmosConfig *schema.AtmosConfiguration,
	stacksMap map[string]any,
	componentType string,
) (map[string]map[string][]string, error) {
	defer perf.Track(atmosConfig, "exec.createComponentStackMap")()

	var varsSection map[string]any
	var metadataSection map[string]any
	var settingsSection map[string]any
	var envSection map[string]any
	var providersSection map[string]any
	var authSection map[string]any
	var overridesSection map[string]any
	var backendSection map[string]any
	var backendTypeSection string
	var stackName string
	var err error
	terraformComponentStackMap := make(map[string]map[string][]string)

	for stackManifest, stackSection := range stacksMap {
		if componentsSection, ok := stackSection.(map[string]any)[cfg.ComponentsSectionName].(map[string]any); ok {
			if terraformSection, ok := componentsSection[componentType].(map[string]any); ok {
				for componentName, compSection := range terraformSection {
					componentSection, ok := compSection.(map[string]any)

					if metadataSection, ok = componentSection[cfg.MetadataSectionName].(map[string]any); !ok {
						metadataSection = map[string]any{}
					}

					// Don't check abstract components (they are never provisioned)
					if IsComponentAbstract(metadataSection) {
						continue
					}

					if varsSection, ok = componentSection[cfg.VarsSectionName].(map[string]any); !ok {
						varsSection = map[string]any{}
					}

					if settingsSection, ok = componentSection[cfg.SettingsSectionName].(map[string]any); !ok {
						settingsSection = map[string]any{}
					}

					if envSection, ok = componentSection[cfg.EnvSectionName].(map[string]any); !ok {
						envSection = map[string]any{}
					}

					if authSection, ok = componentSection[cfg.AuthSectionName].(map[string]any); !ok {
						authSection = map[string]any{}
					}

					if providersSection, ok = componentSection[cfg.ProvidersSectionName].(map[string]any); !ok {
						providersSection = map[string]any{}
					}

					if overridesSection, ok = componentSection[cfg.OverridesSectionName].(map[string]any); !ok {
						overridesSection = map[string]any{}
					}

					if backendSection, ok = componentSection[cfg.BackendSectionName].(map[string]any); !ok {
						backendSection = map[string]any{}
					}

					if backendTypeSection, ok = componentSection[cfg.BackendTypeSectionName].(string); !ok {
						backendTypeSection = ""
					}

					configAndStacksInfo := schema.ConfigAndStacksInfo{
						ComponentFromArg:          componentName,
						Stack:                     stackName,
						ComponentMetadataSection:  metadataSection,
						ComponentVarsSection:      varsSection,
						ComponentSettingsSection:  settingsSection,
						ComponentEnvSection:       envSection,
						ComponentProvidersSection: providersSection,
						ComponentAuthSection:      authSection,
						ComponentOverridesSection: overridesSection,
						ComponentBackendSection:   backendSection,
						ComponentBackendType:      backendTypeSection,
						ComponentSection: map[string]any{
							cfg.VarsSectionName:        varsSection,
							cfg.MetadataSectionName:    metadataSection,
							cfg.SettingsSectionName:    settingsSection,
							cfg.EnvSectionName:         envSection,
							cfg.AuthSectionName:        authSection,
							cfg.ProvidersSectionName:   providersSection,
							cfg.OverridesSectionName:   overridesSection,
							cfg.BackendSectionName:     backendSection,
							cfg.BackendTypeSectionName: backendTypeSection,
						},
					}

					// Find the Atmos stack name. Precedence matches the rest of the CLI
					// (resolveStackName, used by `describe stacks`/`list stacks`, and
					// processStackContextPrefix, used by `terraform plan` and friends):
					// manifest `name:` > name_template > name_pattern > filename. Neither
					// name_template nor name_pattern is required -- filename-based zero-config
					// stack naming (#1934) applies here too, so `validate stacks` no longer
					// hard-fails on a repo that every other command resolves stacks for fine.
					if comp, ok := configAndStacksInfo.ComponentSection[cfg.ComponentSectionName].(string); !ok || comp == "" {
						configAndStacksInfo.ComponentSection[cfg.ComponentSectionName] = componentName
					}
					var resolvedContext schema.Context
					stackName, resolvedContext, err = ResolveStackName(atmosConfig, stackManifest, getStackManifestName(stackSection), configAndStacksInfo, varsSection)
					if err != nil {
						return nil, err
					}
					configAndStacksInfo.Context = resolvedContext

					_, ok = terraformComponentStackMap[componentName]
					if !ok {
						terraformComponentStackMap[componentName] = make(map[string][]string)
					}
					terraformComponentStackMap[componentName][stackName] = append(terraformComponentStackMap[componentName][stackName], stackManifest)
				}
			}
		}
	}

	return terraformComponentStackMap, nil
}

func checkComponentStackMap(stacksMap map[string]any, componentType string, componentStackMap map[string]map[string][]string) ([]string, error) {
	defer perf.Track(nil, "exec.checkComponentStackMap")()

	var res []string

	for componentName, componentSection := range componentStackMap {
		for stackName, stackManifests := range componentSection {
			message, err := checkDuplicateComponentConfig(stacksMap, componentType, componentName, stackName, stackManifests)
			if err != nil {
				return nil, err
			}
			if message != "" {
				res = append(res, message)
			}
		}
	}

	return res, nil
}

func checkDuplicateComponentConfig(
	stacksMap map[string]any,
	componentType string,
	componentName string,
	stackName string,
	stackManifests []string,
) (string, error) {
	if len(stackManifests) < 2 {
		return "", nil
	}

	componentConfigs := make([]map[string]any, 0, len(stackManifests))
	for _, stackManifestName := range stackManifests {
		componentConfig, err := getValidationComponentConfig(stacksMap, componentType, componentName, stackManifestName)
		if err != nil {
			return "", err
		}
		componentConfigs = append(componentConfigs, componentConfig)
	}

	if componentcfg.ConfigsEqual(componentConfigs) {
		return "", nil
	}

	var describeCommands string
	for _, stackManifestName := range stackManifests {
		describeCommands += fmt.Sprintf("\n- atmos describe component %s -s %s", componentName, stackManifestName)
	}

	return fmt.Sprintf(
		"The Atmos component '%[1]s' in the stack '%[2]s' is defined in more than one top-level stack manifest file: %[3]s.\n\n"+
			"The component configurations in the stack manifests are different.\n\n"+
			"To check and compare the component configurations in the stack manifests, run the following commands: %[4]s\n\n"+
			"You can use the '--file' flag to write the results of the above commands to files (refer to https://atmos.tools/cli/commands/describe/component).\n"+
			"You can then use the Linux 'diff' command to compare the files line by line and show the differences (refer to https://man7.org/linux/man-pages/man1/diff.1.html)\n\n"+
			"When searching for the component '%[1]s' in the stack '%[2]s', Atmos can't decide which stack "+
			"manifest file to use to get configuration for the component.\n"+
			"This is a stack misconfiguration.\n\n"+
			"Consider the following solutions to fix the issue:\n"+
			"- Ensure that the same instance of the Atmos '%[1]s' component in the stack '%[2]s' is only defined once (in one YAML stack manifest file)\n"+
			"- When defining multiple instances of the same component in the stack, ensure each has a unique name\n"+
			"- Use multiple-inheritance to combine multiple configurations together (refer to https://atmos.tools/core-concepts/stacks/inheritance)\n\n",
		componentName,
		stackName,
		strings.Join(stackManifests, ", "),
		describeCommands,
	), nil
}

func getValidationComponentConfig(
	stacksMap map[string]any,
	componentType string,
	componentName string,
	stackManifestName string,
) (map[string]any, error) {
	stackConfig, ok := stacksMap[stackManifestName].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: could not find stack manifest %q", errUtils.ErrInvalidStackManifest, stackManifestName)
	}

	components, ok := stackConfig[cfg.ComponentsSectionName].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: components section is missing in stack manifest %q", errUtils.ErrComponentsSectionNotFound, stackManifestName)
	}

	componentTypeConfig, ok := components[componentType].(map[string]any)
	if !ok {
		return nil, fmt.Errorf(
			"%w: components.%s section is missing in stack manifest %q",
			validationComponentTypeError(componentType),
			componentType,
			stackManifestName,
		)
	}

	componentConfig, ok := componentTypeConfig[componentName].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: component %q is missing in stack manifest %q", errUtils.ErrComponentNotDefined, componentName, stackManifestName)
	}

	return componentConfig, nil
}

func validationComponentTypeError(componentType string) error {
	switch componentType {
	case cfg.TerraformSectionName:
		return errUtils.ErrInvalidComponentsTerraform
	case cfg.HelmfileSectionName:
		return errUtils.ErrInvalidComponentsHelmfile
	default:
		return errUtils.ErrInvalidComponentsSection
	}
}

// downloadSchemaFromURL downloads the Atmos JSON Schema file from the provided URL.
func downloadSchemaFromURL(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "exec.downloadSchemaFromURL")()

	manifestSchema := atmosConfig.GetSchemaRegistry("atmos")
	manifestURL := manifestSchema.Manifest
	parsedURL, err := url.Parse(manifestURL)
	if err != nil {
		return "", fmt.Errorf("invalid URL '%s': %w", manifestURL, err)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme '%s' for schema manifest", parsedURL.Scheme)
	}

	tempDir := os.TempDir()
	fileName, err := u.GetFileNameFromURL(manifestURL)
	if err != nil || fileName == "" {
		return "", fmt.Errorf("failed to get the file name from the URL '%s': %w", manifestURL, err)
	}

	atmosManifestJsonSchemaFilePath := filepath.Join(tempDir, fileName)

	if err = downloader.NewGoGetterDownloader(atmosConfig).Fetch(manifestURL, atmosManifestJsonSchemaFilePath, downloader.ClientModeFile, 30*time.Second); err != nil {
		return "", fmt.Errorf("failed to download the Atmos JSON Schema file '%s' from the URL '%s': %w", fileName, manifestURL, err)
	}

	return atmosManifestJsonSchemaFilePath, nil
}

func getEmbeddedSchemaPath(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "exec.getEmbeddedSchemaPath")()

	fetcher := datafetcher.NewDataFetcher(atmosConfig)
	embedded, err := fetcher.GetData("atmos://schema/atmos/manifest/1.0")
	if err != nil {
		return "", err
	}

	tempDir := os.TempDir()
	atmosManifestJsonSchemaFilePath := filepath.Join(tempDir, atmosManifestDefaultFileName)

	err = u.EnsureDir(atmosManifestJsonSchemaFilePath)
	if err != nil {
		return "", err
	}

	err = os.WriteFile(atmosManifestJsonSchemaFilePath, embedded, 0o644)
	if err != nil {
		return "", err
	}

	return atmosManifestJsonSchemaFilePath, nil
}
