// Package clean provides functionality to clean up Terraform state and artifacts.
package clean

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"golang.org/x/term"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/xdg"
)

// Flags for clean options.
const (
	ForceFlag                 = "--force"
	EverythingFlag            = "--everything"
	SkipTerraformLockFileFlag = "--skip-lock-file"
)

// File and directory patterns for Terraform artifacts.
const (
	// TerraformDir is the standard Terraform working directory.
	TerraformDir = ".terraform"
	// TerraformLockFile is the dependency lock file.
	TerraformLockFile = ".terraform.lock.hcl"
	// TerraformVarFileGlob is the glob pattern for generated variable files.
	TerraformVarFileGlob = "*.tfvars.json"
	// TerraformStateDir is the directory for local state files.
	TerraformStateDir = "terraform.tfstate.d"
	// BackendConfigFile is the auto-generated backend configuration file.
	BackendConfigFile = "backend.tf.json"
	// ProvidersOverrideFile is the auto-generated provider override file.
	ProvidersOverrideFile = "providers_override.tf.json"
)

// StackProcessor defines the interface for stack operations needed by clean.
type StackProcessor interface {
	// ProcessStacks processes stacks and returns component configuration.
	ProcessStacks(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error)

	// ExecuteDescribeStacks describes stacks for the clean operation.
	ExecuteDescribeStacks(
		atmosConfig *schema.AtmosConfiguration,
		filterByStack string,
		components []string,
	) (map[string]any, error)

	// GetGenerateFilenamesForComponent returns auto-generated filenames for a component.
	GetGenerateFilenamesForComponent(componentSection map[string]any) []string

	// CollectComponentsDirectoryObjects collects directory objects for components.
	CollectComponentsDirectoryObjects(basePath string, componentPaths []string, patterns []string) ([]Directory, error)

	// ConstructTerraformComponentVarfileName constructs the varfile name.
	ConstructTerraformComponentVarfileName(info *schema.ConfigAndStacksInfo) string

	// ConstructTerraformComponentPlanfileName constructs the planfile name.
	ConstructTerraformComponentPlanfileName(info *schema.ConfigAndStacksInfo) string

	// GetAllStacksComponentsPaths returns all component paths from stacks.
	GetAllStacksComponentsPaths(stacksMap map[string]any) []string
}

// Service provides clean operations for Terraform components.
type Service struct {
	processor StackProcessor
}

// NewService creates a new clean service with the given stack processor.
func NewService(processor StackProcessor) *Service {
	defer perf.Track(nil, "clean.NewService")()

	return &Service{
		processor: processor,
	}
}

// Options holds options for the clean operation.
type Options struct {
	Component    string
	Stack        string
	Force        bool
	Everything   bool
	SkipLockFile bool
	DryRun       bool
	Cache        bool
}

// Execute cleans up Terraform state and artifacts for a component.
func (s *Service) Execute(opts *Options, atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "clean.Execute")()

	if opts == nil {
		return errUtils.ErrNilParam
	}

	log.Debug(
		"Execute called",
		"component", opts.Component,
		"stack", opts.Stack,
		"force", opts.Force,
		"everything", opts.Everything,
		"skipLockFile", opts.SkipLockFile,
		"dryRun", opts.DryRun,
		"cache", opts.Cache,
	)

	// Handle --cache flag: clean the plugin cache directory.
	if opts.Cache {
		return s.cleanPluginCache(opts, atmosConfig)
	}

	// Build ConfigAndStacksInfo for HandleSubCommand.
	info := schema.ConfigAndStacksInfo{
		ComponentFromArg: opts.Component,
		Stack:            opts.Stack,
		StackFromArg:     opts.Stack,
		SubCommand:       "clean",
		ComponentType:    "terraform",
		DryRun:           opts.DryRun,
	}

	// Build AdditionalArgsAndFlags for backward compatibility with HandleSubCommand.
	if opts.Force {
		info.AdditionalArgsAndFlags = append(info.AdditionalArgsAndFlags, ForceFlag)
	}
	if opts.Everything {
		info.AdditionalArgsAndFlags = append(info.AdditionalArgsAndFlags, EverythingFlag)
	}
	if opts.SkipLockFile {
		info.AdditionalArgsAndFlags = append(info.AdditionalArgsAndFlags, SkipTerraformLockFileFlag)
	}

	// Resolve component name via ProcessStacks when a component is provided.
	componentPath := atmosConfig.TerraformDirAbsolutePath
	if opts.Component != "" {
		resolvedInfo, err := s.processor.ProcessStacks(atmosConfig, info)
		if err != nil {
			return err
		}
		info = s.resolveTemplatedComponentFolder(atmosConfig, info, resolvedInfo)

		// Use resolved terraform component path.
		terraformComponent := info.Context.BaseComponent
		if terraformComponent == "" {
			terraformComponent = opts.Component
		}
		// A stack-level `components.terraform.base_path` places the component under its track folder.
		if terraformComponent, err = basepath.Folder(atmosConfig, info.ComponentSection, terraformComponent); err != nil {
			return err
		}
		componentPath = filepath.Join(atmosConfig.TerraformDirAbsolutePath, terraformComponent)
	}

	return s.HandleSubCommand(&info, componentPath, atmosConfig)
}

// cleanPluginCache cleans the Terraform plugin cache directory.
func (s *Service) cleanPluginCache(opts *Options, atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "clean.cleanPluginCache")()

	// Get the plugin cache directory path.
	// First check if user has a custom plugin cache configured.
	pluginCacheDir := atmosConfig.Components.Terraform.PluginCacheDir

	// Use XDG cache directory if no custom path configured.
	if pluginCacheDir == "" {
		cacheDir, err := xdg.GetXDGCacheDir("terraform/plugins", xdg.DefaultCacheDirPerm)
		if err != nil {
			return fmt.Errorf("failed to get plugin cache directory: %w", err)
		}
		pluginCacheDir = cacheDir
	}

	// Check if the directory exists.
	if _, err := os.Stat(pluginCacheDir); os.IsNotExist(err) {
		ui.Writeln("")
		ui.Success("Plugin cache directory does not exist, nothing to clean")
		ui.Writeln("")
		return nil
	}

	// Dry run mode.
	if opts.DryRun {
		ui.Writeln("Dry run mode: the following directory would be deleted:")
		ui.Writeln(fmt.Sprintf("  %s", pluginCacheDir))
		return nil
	}

	// Prompt for confirmation unless --force is set.
	if !opts.Force {
		message := fmt.Sprintf("This will delete the Terraform plugin cache directory: %s", pluginCacheDir)
		ui.Writeln(message)
		ui.Writeln("")
		confirmed, err := confirmDeletion()
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}
	}

	// Delete the plugin cache directory.
	if err := os.RemoveAll(pluginCacheDir); err != nil {
		return fmt.Errorf("failed to delete plugin cache directory: %w", err)
	}

	ui.Writeln("")
	ui.Success(fmt.Sprintf("Deleted plugin cache directory: %s", pluginCacheDir))
	ui.Writeln("")
	return nil
}

// HandleSubCommand handles the 'clean' subcommand logic.
func (s *Service) HandleSubCommand(info *schema.ConfigAndStacksInfo, componentPath string, atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "clean.HandleSubCommand")()

	if info.SubCommand != "clean" {
		return nil
	}

	cleanPath, err := s.buildCleanPath(info, componentPath)
	if err != nil {
		return err
	}

	relativePath, err := buildRelativePath(atmosConfig.BasePath, componentPath, info.Context.BaseComponent)
	if err != nil {
		return err
	}

	force := slices.Contains(info.AdditionalArgsAndFlags, ForceFlag)
	filesToClear := s.initializeFilesToClear(*info, atmosConfig)

	folders, err := s.collectAllFolders(info, atmosConfig, cleanPath, filesToClear)
	if err != nil {
		return err
	}

	tfDataDirFolders, tfDataDir := collectTFDataDirFolders(cleanPath)
	total := countFilesToDelete(folders, tfDataDirFolders)

	if total == 0 {
		ui.Writeln("")
		ui.Success("Nothing to delete")
		ui.Writeln("")
		return nil
	}

	if info.DryRun {
		printDryRunOutput(folders, tfDataDirFolders, atmosConfig.BasePath, total)
		return nil
	}

	if !force {
		message := buildConfirmationMessage(info, total)
		if confirmed, err := promptForConfirmation(tfDataDirFolders, tfDataDir, message); err != nil || !confirmed {
			return err
		}
	}

	executeCleanDeletion(folders, tfDataDirFolders, relativePath, atmosConfig)
	return nil
}

// buildCleanPath determines the path to clean based on component info.
func (s *Service) buildCleanPath(info *schema.ConfigAndStacksInfo, componentPath string) (string, error) {
	if info.ComponentFromArg != "" && info.StackFromArg == "" {
		if info.Context.BaseComponent == "" {
			return "", fmt.Errorf("%w: %s", ErrComponentNotFound, info.ComponentFromArg)
		}
		return filepath.Join(componentPath, info.Context.BaseComponent), nil
	}
	return componentPath, nil
}

// buildRelativePath creates the relative path for display purposes.
func buildRelativePath(basePath, componentPath string, baseComponent string) (string, error) {
	relativePath, err := getRelativePath(basePath, componentPath)
	if err != nil {
		return "", err
	}
	if baseComponent != "" {
		relativePath = strings.Replace(relativePath, baseComponent, "", 1)
		relativePath = strings.TrimPrefix(relativePath, string(filepath.Separator))
	}
	return relativePath, nil
}

// initializeFilesToClear builds the list of file patterns to delete.
//
//nolint:gocritic // hugeParam: value type is required as info is modified within the function
func (s *Service) initializeFilesToClear(info schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) []string {
	if info.ComponentFromArg == "" {
		return []string{TerraformDir, TerraformLockFile, TerraformVarFileGlob, TerraformStateDir, ProvidersOverrideFile}
	}
	varFile := s.processor.ConstructTerraformComponentVarfileName(&info)
	planFile := s.processor.ConstructTerraformComponentPlanfileName(&info)
	files := []string{TerraformDir, varFile, planFile, ProvidersOverrideFile}

	if !slices.Contains(info.AdditionalArgsAndFlags, SkipTerraformLockFileFlag) {
		files = append(files, TerraformLockFile)
	}

	if schema.GenerateBackendFile(atmosConfig, &info) {
		files = append(files, BackendConfigFile)
	}

	// Include auto-generated files from the generate section.
	if atmosConfig.Components.Terraform.AutoGenerateFiles {
		generateFiles := s.processor.GetGenerateFilenamesForComponent(info.ComponentSection)
		files = append(files, generateFiles...)
	}

	return files
}

// collectAllFolders collects all folders to clean including stack-specific folders.
func (s *Service) collectAllFolders(info *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration, cleanPath string, filesToClear []string) ([]Directory, error) {
	allComponentsRelativePaths, err := s.getComponentsToClean(info, atmosConfig)
	if err != nil {
		return nil, err
	}

	folders, err := s.processor.CollectComponentsDirectoryObjects(atmosConfig.TerraformDirAbsolutePath, allComponentsRelativePaths, filesToClear)
	if err != nil {
		log.Debug("error collecting folders and files", "error", err)
		return nil, err
	}

	if info.Component != "" && info.Stack != "" {
		if stackFolders, err := GetStackTerraformStateFolder(cleanPath, info.Stack); err != nil {
			log.Debug("error getting stack terraform state folders", "error", err)
		} else if stackFolders != nil {
			folders = append(folders, stackFolders...)
		}
	}
	return folders, nil
}

// getComponentsToClean determines which components should be cleaned.
func (s *Service) getComponentsToClean(info *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) ([]string, error) {
	if info.ComponentFromArg != "" {
		componentToClean := info.FinalComponent
		if componentToClean == "" && info.Context.BaseComponent != "" {
			componentToClean = info.Context.BaseComponent
		}
		if componentToClean == "" {
			componentToClean = info.ComponentFromArg
		}
		log.Debug("Clean: Using component from arg", "ComponentFromArg", info.ComponentFromArg, "FinalComponent", info.FinalComponent, "BaseComponent", info.Context.BaseComponent, "componentToClean", componentToClean)
		// The folder prefix already holds the nested folder of `metadata.component` and the track selected by
		// a stack-level `components.terraform.base_path`, so it is joined with the final component name.
		if info.FinalComponent != "" && info.ComponentFolderPrefix != "" {
			return []string{filepath.Join(filepath.FromSlash(info.ComponentFolderPrefix), info.FinalComponent)}, nil
		}
		componentToClean, err := basepath.Folder(atmosConfig, info.ComponentSection, componentToClean)
		if err != nil {
			return nil, err
		}
		return []string{componentToClean}, nil
	}

	log.Debug("Clean: No component from arg, calling ExecuteDescribeStacks", "StackFromArg", info.StackFromArg)
	stacksMap, err := s.processor.ExecuteDescribeStacks(atmosConfig, info.StackFromArg, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDescribeStack, err)
	}
	stacksMap, err = qualifyComponentTracks(atmosConfig, stacksMap, func(stack, component string, section map[string]any) (string, bool) {
		return s.renderedComponentFolder(atmosConfig, stack, component, section)
	})
	if err != nil {
		return nil, err
	}
	return s.processor.GetAllStacksComponentsPaths(stacksMap), nil
}

// renderFolderFunc returns the folder a component whose folder is a template renders to in a stack,
// and false when the folder is not a template or cannot be rendered.
type renderFolderFunc func(stack, component string, section map[string]any) (string, bool)

// qualifyComponentTracks returns a copy of the stacks map where the `component` of every Terraform
// component is prefixed with the track folder selected by the stack-level `components.terraform.base_path`.
// A templated component folder is replaced by what render returns for it. The input map is not
// modified. Entries that do not have the expected shape are kept as they are.
func qualifyComponentTracks(atmosConfig *schema.AtmosConfiguration, stacksMap map[string]any, render renderFolderFunc) (map[string]any, error) {
	result := make(map[string]any, len(stacksMap))
	for stackName, stackData := range stacksMap {
		result[stackName] = stackData
		stack, _ := stackData.(map[string]any)
		components, _ := stack["components"].(map[string]any)
		terraform, _ := components["terraform"].(map[string]any)
		if terraform == nil {
			continue
		}
		qualified := make(map[string]any, len(terraform))
		for name, componentData := range terraform {
			qualified[name] = componentData
			section, _ := componentData.(map[string]any)
			physical, ok := section["component"].(string)
			if !ok {
				continue
			}
			folder, err := qualifiedComponentFolder(atmosConfig, &componentFolderInput{stack: stackName, component: name, physical: physical, section: section}, render)
			if err != nil {
				return nil, err
			}
			entry := maps.Clone(section)
			entry["component"] = folder
			qualified[name] = entry
		}
		componentsCopy := maps.Clone(components)
		componentsCopy["terraform"] = qualified
		stackCopy := maps.Clone(stack)
		stackCopy["components"] = componentsCopy
		result[stackName] = stackCopy
	}
	return result, nil
}

// componentFolderInput names a component of a described stack and its section.
type componentFolderInput struct {
	stack, component, physical string
	section                    map[string]any
}

// qualifiedComponentFolder returns the folder to clean for a described component: the rendered
// folder when its folder is a template, else its `component` under the stack's track.
func qualifiedComponentFolder(atmosConfig *schema.AtmosConfiguration, in *componentFolderInput, render renderFolderFunc) (string, error) {
	if render != nil {
		if folder, ok := render(in.stack, in.component, in.section); ok {
			return folder, nil
		}
	}
	return basepath.Folder(atmosConfig, in.section, in.physical)
}

// countFilesToDelete counts the total number of files to delete.
func countFilesToDelete(folders []Directory, tfDataDirFolders []Directory) int {
	count := 0
	for _, folder := range folders {
		count += len(folder.Files)
	}
	for _, folder := range tfDataDirFolders {
		count += len(folder.Files)
	}
	return count
}

// printDryRunOutput prints what would be deleted in dry-run mode.
func printDryRunOutput(folders []Directory, tfDataDirFolders []Directory, basePath string, total int) {
	ui.Writeln("Dry run mode: the following files would be deleted:")
	printFolderFiles(folders, basePath)
	printFolderFiles(tfDataDirFolders, basePath)
	ui.Writeln(fmt.Sprintf("\nTotal: %d files would be deleted", total))
}

// printFolderFiles prints files from a list of folders.
func printFolderFiles(folders []Directory, basePath string) {
	for _, folder := range folders {
		for _, file := range folder.Files {
			fileRel, err := getRelativePath(basePath, file.FullPath)
			if err != nil {
				fileRel = file.Name
			}
			ui.Writeln(fmt.Sprintf("  %s", fileRel))
		}
	}
}

// buildConfirmationMessage builds the confirmation message for deletion.
func buildConfirmationMessage(info *schema.ConfigAndStacksInfo, total int) string {
	if info.ComponentFromArg == "" {
		return fmt.Sprintf("This will delete %v local terraform state files affecting all components", total)
	}
	if info.Component != "" && info.Stack != "" {
		return fmt.Sprintf("This will delete %v local terraform state files for component '%s' in stack '%s'", total, info.Component, info.Stack)
	}
	if info.ComponentFromArg != "" {
		return fmt.Sprintf("This will delete %v local terraform state files for component '%s'", total, info.ComponentFromArg)
	}
	return "This will delete selected terraform state files"
}

// promptForConfirmation prompts user for confirmation and returns true if confirmed.
func promptForConfirmation(tfDataDirFolders []Directory, tfDataDir string, message string) (bool, error) {
	if len(tfDataDirFolders) > 0 {
		ui.Writeln(fmt.Sprintf("Found ENV var %s=%s", EnvTFDataDir, tfDataDir))
		ui.Writeln(fmt.Sprintf("Do you want to delete the folder '%s'? ", tfDataDir))
	}
	ui.Writeln(message)
	ui.Writeln("")
	return confirmDeletion()
}

// confirmDeletion prompts the user for confirmation before deletion.
// If not in a TTY (e.g., CI/CD, tests), returns false to prevent deletion without explicit --force flag.
func confirmDeletion() (bool, error) {
	// Check if stdin is a TTY.
	// In non-interactive environments (tests, CI/CD), we should require --force flag.
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		log.Debug("Not a TTY, skipping interactive confirmation (use --force to bypass)")
		return false, errUtils.ErrInteractiveNotAvailable
	}

	message := "Are you sure?"
	confirm, err := confirmDeleteTerraformLocal(message)
	if err != nil {
		return false, err
	}
	if !confirm {
		log.Warn("Mission aborted.")
		return false, nil
	}
	return true, nil
}

// confirmDeleteTerraformLocal shows a confirmation dialog.
func confirmDeleteTerraformLocal(message string) (confirm bool, err error) {
	confirm = false
	t := utils.NewAtmosHuhTheme()
	confirmPrompt := utils.NewAtmosConfirm().
		Title(message).
		Affirmative("Yes!").
		Negative("No.").
		Value(&confirm).WithTheme(t)
	if err := confirmPrompt.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return confirm, fmt.Errorf("%w", errUtils.ErrUserAborted)
		}
		return confirm, err
	}

	return confirm, nil
}
