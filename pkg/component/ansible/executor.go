package ansible

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/dependencies"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/generate"
	u "github.com/cloudposse/atmos/pkg/utils"
)

var (
	setupComponentAuthForCLI = e.SetupComponentAuthForCLI
	processStacks            = e.ProcessStacks
)

// Flags represents Ansible command-line flags.
type Flags struct {
	// Playbook specifies the Ansible playbook file to run.
	// Can be set via --playbook/-p flag or settings.ansible.playbook in stack manifest.
	Playbook string

	// Inventory specifies the Ansible inventory source.
	// Can be set via --inventory/-i flag or settings.ansible.inventory in stack manifest.
	Inventory string
}

// checkConfig validates that the necessary Ansible configuration is present.
func checkConfig(atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "ansible.checkConfig")()

	if atmosConfig.Components.Ansible.BasePath == "" {
		return errUtils.ErrMissingAnsibleBasePath
	}
	return nil
}

func processStacksWithAuth(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) error {
	var authManager auth.AuthManager
	if info.Identity != "" {
		// Ansible owns -i for inventory, so only explicit --identity/ATMOS_IDENTITY
		// should trigger Atmos auth setup before YAML function processing.
		var err error
		authManager, err = setupComponentAuthForCLI(atmosConfig, info)
		if err != nil {
			return err
		}
	}

	processedInfo, err := processStacks(atmosConfig, *info, true, true, true, nil, authManager)
	if err != nil {
		return err
	}

	*info = processedInfo
	return nil
}

// ExecutePlaybook executes an Ansible playbook command.
func ExecutePlaybook(
	ctx context.Context,
	info *schema.ConfigAndStacksInfo,
	flags *Flags,
) error {
	defer perf.Track(nil, "ansible.ExecutePlaybook")()

	atmosConfig, err := cfg.InitCliConfig(*info, true)
	if err != nil {
		return err
	}

	// Validate ansible configuration.
	if err := checkConfig(&atmosConfig); err != nil {
		return err
	}

	// Add the `command` from `components.ansible.command` from `atmos.yaml`.
	if info.Command == "" {
		if atmosConfig.Components.Ansible.Command != "" {
			info.Command = atmosConfig.Components.Ansible.Command
		} else {
			info.Command = cfg.AnsibleComponentType
		}
	}

	if err := processStacksWithAuth(&atmosConfig, info); err != nil {
		return err
	}

	if len(info.Stack) < 1 {
		return errUtils.ErrMissingStack
	}

	if !info.ComponentIsEnabled {
		log.Info("Component is not enabled and skipped", "component", info.ComponentFromArg)
		return nil
	}

	run := func(locked context.Context) error {
		return runPlaybook(locked, &atmosConfig, info, flags)
	}
	if info.DryRun || !source.HasSource(info.ComponentSection) {
		return run(ctx)
	}
	target, err := source.ResolveProvisionPath(&atmosConfig, cfg.AnsibleComponentType, info.FinalComponent, info.ComponentSection)
	if err != nil {
		return err
	}
	return runWithCheckoutLock(ctx, target.Dir, run)
}

func runWithCheckoutLock(ctx context.Context, root string, run func(context.Context) error) error {
	// Reject a nested temporary root before even creating a coordination file there.
	if _, err := os.Stat(root); err == nil {
		if _, err := privateVarsBase(root); err != nil {
			return err
		}
	}
	return source.WithCheckoutLock(ctx, root, run)
}

func runPlaybook(ctx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, flags *Flags) error {
	componentPath, err := preparePlaybookPath(ctx, atmosConfig, info)
	if err != nil {
		return err
	}

	// Resolve playbook and inventory configuration.
	playbookConfig, err := resolvePlaybookConfig(flags, &info.ComponentSettingsSection)
	if err != nil {
		return err
	}

	checkout, err := checkSelectedPlaybook(atmosConfig, info, componentPath, playbookConfig.Playbook)
	if err != nil {
		return err
	}

	return withPlaybookVars(ctx, checkout, info, func(varFilePath string) error {
		return runPreparedPlaybook(ctx, atmosConfig, info, playbookConfig, playbookExecution{componentPath, varFilePath})
	})
}

type playbookExecution struct{ directory, variables string }

func runPreparedPlaybook(ctx context.Context, atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, playbookConfig *PlaybookConfig, paths playbookExecution) error {
	componentPath, varFilePath := paths.directory, paths.variables
	logPlaybookContext(info, playbookConfig, componentPath)

	// Build command arguments.
	cmdArgs, err := buildCommandArgs(info, playbookConfig, varFilePath)
	if err != nil {
		return err
	}

	// Convert ComponentEnvSection to ComponentEnvList.
	e.ConvertComponentEnvSectionToList(info)

	// Prepare ENV vars.
	envVars, err := prepareEnvVars(atmosConfig, info.ComponentEnvList)
	if err != nil {
		return err
	}
	log.Debug("Prepared Ansible environment", "variable_count", len(envVars))

	// In dry-run mode, print the command that would be executed.
	if info.DryRun {
		return data.Writeln(strings.Join(append([]string{cmdArgs.Command}, cmdArgs.Args...), " "))
	}

	return executePlaybookCommandWithRetry(ctx, atmosConfig, info, cmdArgs, componentPath, envVars)
}

func checkSelectedPlaybook(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, dir, playbook string) (string, error) {
	if info.DryRun || !source.HasSource(info.ComponentSection) {
		return dir, nil
	}
	target, err := source.ResolveTarget(config, cfg.AnsibleComponentType, info.FinalComponent, info.ComponentSection)
	if err != nil {
		return "", err
	}
	return target.Dir, validateSourcePlaybook(target.Dir, dir, playbook)
}

const playbookVarsMode = 0o600

// Only a dry run displays the conventional filename. Never write variables
// into a checkout where an authored file could have that name.
func withPlaybookVars(ctx context.Context, checkout string, info *schema.ConfigAndStacksInfo, run func(string) error) (result error) {
	if info.DryRun {
		return run(constructVarfilePath(checkout, info))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	base, err := privateVarsBase(checkout)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(base, "atmos-ansible-vars-")
	if err != nil {
		return fmt.Errorf("%w: create private Ansible variables directory: %w", errUtils.ErrFileOperation, err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			result = errors.Join(result, fmt.Errorf("%w: remove private Ansible variables: %w", errUtils.ErrFileOperation, err))
		}
	}()
	file := filepath.Join(dir, "vars.yaml")
	if err := u.WriteToFileAsYAML(file, info.ComponentVarsSection, playbookVarsMode); err != nil {
		return fmt.Errorf("%w: write private Ansible variables: %w", errUtils.ErrFileOperation, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return run(file)
}

func privateVarsBase(checkout string) (string, error) {
	root, err := filepath.Abs(checkout)
	if err != nil {
		return "", fmt.Errorf("%w: resolve checkout path: %w", errUtils.ErrFileOperation, err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("%w: resolve checkout links: %w", errUtils.ErrFileOperation, err)
	}
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("%w: resolve temporary path: %w", errUtils.ErrFileOperation, err)
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("%w: resolve temporary directory links: %w", errUtils.ErrFileOperation, err)
	}
	if rel, err := filepath.Rel(root, base); err == nil && filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: Ansible temporary directory must be outside the checkout", errUtils.ErrFileOperation)
	}
	return base, nil
}

func logPlaybookContext(info *schema.ConfigAndStacksInfo, playbookConfig *PlaybookConfig, componentPath string) {
	// Log context for debugging.
	var inheritance string
	if len(info.ComponentInheritanceChain) > 0 {
		inheritance = info.ComponentFromArg + " -> " + strings.Join(info.ComponentInheritanceChain, " -> ")
	}

	log.Debug(
		"Ansible context",
		"executable", info.Command,
		"command", info.SubCommand,
		"atmos component", info.ComponentFromArg,
		"atmos stack", info.StackFromArg,
		"ansible component", info.BaseComponentPath,
		"ansible playbook", playbookConfig.Playbook,
		"ansible inventory", playbookConfig.Inventory,
		"working directory", componentPath,
		"inheritance", inheritance,
		"arguments and flags", info.AdditionalArgsAndFlags,
	)
}

// executePlaybookCommandWithRetry runs the resolved ansible-playbook command through
// e.ExecuteShellCommandWithRetry. Extracted from ExecutePlaybook so the retry wiring can
// be unit-tested directly with a fake invoke, without standing up ExecutePlaybook's full
// stack-processing/auth preamble or requiring a real ansible-playbook binary.
func executePlaybookCommandWithRetry(
	ctx context.Context,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	cmdArgs *CommandArgs,
	componentPath string,
	envVars []string,
) error {
	return e.ExecuteShellCommandWithRetry(
		atmosConfig,
		info,
		info.SubCommand,
		func(o ...e.ShellCommandOption) error {
			return e.ExecuteShellCommand(
				*atmosConfig,
				cmdArgs.Command,
				cmdArgs.Args,
				componentPath,
				envVars,
				info.DryRun,
				info.RedirectStdErr,
				o...,
			)
		},
		e.WithProcessContext(ctx),
	)
}

// ExecuteVersion executes the ansible version command.
func ExecuteVersion(ctx context.Context, info *schema.ConfigAndStacksInfo) error {
	defer perf.Track(nil, "ansible.ExecuteVersion")()

	atmosConfig, err := cfg.InitCliConfig(*info, false)
	if err != nil {
		return err
	}

	// Get ansible command from config, defaulting to "ansible".
	command := atmosConfig.Components.Ansible.Command
	if info.ComponentCommand != "" {
		command = info.ComponentCommand
	}
	if command == "" {
		command = "ansible"
	}

	// Execute ansible --version directly.
	return e.ExecuteShellCommand(
		atmosConfig,
		command,
		[]string{"--version"},
		"",    // dir
		nil,   // env
		false, // dryRun
		"",    // redirectStdError
		e.WithProcessContext(ctx),
	)
}

// GetPlaybookFromSettings extracts the playbook from settings.ansible.playbook.
func GetPlaybookFromSettings(settingsSection *schema.AtmosSectionMapType) (string, error) {
	defer perf.Track(nil, "ansible.GetPlaybookFromSettings")()

	if settingsSection == nil {
		return "", nil
	}

	ansibleSection, ok := (*settingsSection)["ansible"].(map[string]any)
	if !ok {
		return "", nil
	}

	playbook, ok := ansibleSection["playbook"].(string)
	if !ok {
		return "", nil
	}

	return playbook, nil
}

// GetInventoryFromSettings extracts the inventory from settings.ansible.inventory.
func GetInventoryFromSettings(settingsSection *schema.AtmosSectionMapType) (string, error) {
	defer perf.Track(nil, "ansible.GetInventoryFromSettings")()

	if settingsSection == nil {
		return "", nil
	}

	ansibleSection, ok := (*settingsSection)["ansible"].(map[string]any)
	if !ok {
		return "", nil
	}

	inventory, ok := ansibleSection["inventory"].(string)
	if !ok {
		return "", nil
	}

	return inventory, nil
}

// constructVarfileName constructs the variable file name for an Ansible component.
// Component names containing path separators are sanitized to avoid creating nested directories.
func constructVarfileName(info *schema.ConfigAndStacksInfo) string {
	defer perf.Track(nil, "ansible.constructVarfileName")()

	// Sanitize component name by replacing path separators with dashes.
	// This ensures the varfile name is a flat filename, not a nested path.
	sanitizedComponent := strings.ReplaceAll(info.Component, "/", "-")
	sanitizedComponent = strings.ReplaceAll(sanitizedComponent, string(filepath.Separator), "-")
	return fmt.Sprintf("%s-%s.ansible.vars.yaml", info.ContextPrefix, sanitizedComponent)
}

// constructVarfilePath constructs the full path to the variable file.
func constructVarfilePath(componentPath string, info *schema.ConfigAndStacksInfo) string {
	defer perf.Track(nil, "ansible.constructVarfilePath")()
	return filepath.Join(componentPath, constructVarfileName(info))
}

// constructWorkingDir resolves the local component before source provisioning.
func constructWorkingDir(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (string, error) {
	return u.GetComponentPath(config, cfg.AnsibleComponentType, info.ComponentFolderPrefix, info.FinalComponent)
}

// getGenerateSectionFromComponent extracts the generate section from a component configuration.
// Returns nil if the component has no generate section defined.
func getGenerateSectionFromComponent(componentSection map[string]any) map[string]any {
	if componentSection == nil {
		return nil
	}

	generateSection, ok := componentSection["generate"].(map[string]any)
	if !ok {
		return nil
	}

	return generateSection
}

// maybeAutoGenerateFiles conditionally generates files for a component before path validation.
// It generates files when:
//   - auto_generate_files is enabled in the Ansible configuration.
//   - the component has a generate section.
//   - not in dry-run mode (to avoid filesystem modifications).
//
// Returns nil if generation is skipped or succeeds, error otherwise.
func maybeAutoGenerateFiles(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	componentPath string,
) error {
	defer perf.Track(atmosConfig, "ansible.maybeAutoGenerateFiles")()

	// Skip if auto-generation is disabled or in dry-run mode.
	if !atmosConfig.Components.Ansible.AutoGenerateFiles || info.DryRun {
		return nil
	}

	// Skip if component has no generate section.
	generateSection := getGenerateSectionFromComponent(info.ComponentSection)
	if generateSection == nil {
		return nil
	}

	if source.HasSource(info.ComponentSection) {
		target, err := source.ResolveTarget(atmosConfig, cfg.AnsibleComponentType, info.FinalComponent, info.ComponentSection)
		if err != nil {
			return err
		}
		if err := generateCheckoutInputs(target.Dir, componentPath, info, generateSection); err != nil {
			return errors.Join(errUtils.ErrFileOperation, err)
		}
		return nil
	}
	// Ensure component directory exists for file generation.
	if mkdirErr := os.MkdirAll(componentPath, 0o755); mkdirErr != nil { //nolint:revive
		return errors.Join(errUtils.ErrCreateDirectory, fmt.Errorf("auto-generation: %w", mkdirErr))
	}

	// Generate files before path validation.
	results, genErr := generate.GenerateFiles(generateSection, componentPath, generate.BuildTemplateContext(info), generate.GenerateConfig{})
	return generationErrors(results, genErr)
}

func generationErrors(results []generate.GenerateResult, genErr error) error {
	for _, result := range results {
		if result.Error != nil {
			genErr = errors.Join(genErr, result.Error)
		}
	}
	if genErr != nil {
		return errors.Join(errUtils.ErrFileOperation, genErr)
	}

	return nil
}

// resolveComponentPath resolves the component path, handling JIT source provisioning if needed.
// It returns the resolved component path or an error if the component cannot be found.
func resolveComponentPath(
	parent context.Context,
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	initialPath string,
) (string, error) {
	defer perf.Track(atmosConfig, "ansible.resolveComponentPath")()

	// Local components can be entirely generated. For a source, fetch first so
	// generation neither masks a missing checkout nor writes into a stale local tree.
	sourced := source.HasSource(info.ComponentSection)
	if !sourced {
		if err := maybeAutoGenerateFiles(atmosConfig, info, initialPath); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	componentPath, componentPathExists, err := component.ProvisionAndResolveComponentPath(
		ctx, provisioner.OutputWriters{}, atmosConfig, info, cfg.AnsibleComponentType, initialPath,
	)
	if err != nil {
		return "", err
	}
	if componentPathExists || component.DryRunDefersMissingPath(info) {
		if sourced {
			if err := maybeAutoGenerateFiles(atmosConfig, info, componentPath); err != nil {
				return "", err
			}
		}
		// The runner resolves --extra-vars from inside the component directory.
		return filepath.Abs(componentPath)
	}

	// If still doesn't exist, return the error.
	basePath, basePathErr := u.GetComponentBasePath(atmosConfig, "ansible")
	if basePathErr != nil {
		return "", fmt.Errorf(
			"%w: '%s' points to the Ansible component '%s', but failed to resolve base path: %v",
			errUtils.ErrInvalidComponent,
			info.ComponentFromArg,
			info.FinalComponent,
			basePathErr,
		)
	}
	return "", fmt.Errorf(
		"%w: '%s' points to the Ansible component '%s', but it does not exist in '%s'",
		errUtils.ErrInvalidComponent,
		info.ComponentFromArg,
		info.FinalComponent,
		basePath,
	)
}

// preparePlaybookPath checks authorization before generating or provisioning any files.
func preparePlaybookPath(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (string, error) {
	defer perf.Track(config, "ansible.preparePlaybookPath")()

	if err := validateComponentMetadata(info); err != nil {
		return "", err
	}
	valid, err := e.ValidateComponent(config, info.ComponentFromArg, info.ComponentSection, "", "", nil, 0)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", fmt.Errorf("%w: the component '%s' did not pass the validation policies", errUtils.ErrInvalidComponent, info.ComponentFromArg)
	}
	initialPath, err := constructWorkingDir(config, info)
	if err != nil {
		return "", errors.Join(errUtils.ErrPathResolution, fmt.Errorf("component path: %w", err))
	}
	info.ComponentEnvList, err = ensureDependencies(config, info)
	if err != nil {
		return "", err
	}
	return resolveComponentPath(ctx, config, info, initialPath)
}

// validateComponentMetadata checks if the component can be provisioned based on metadata.
// Returns an error if the component is abstract or locked and the subcommand is "playbook".
func validateComponentMetadata(info *schema.ConfigAndStacksInfo) error {
	// Check if the component is allowed to be provisioned (`metadata.type` attribute).
	// For Ansible, only `playbook` runs automation that changes infrastructure.
	if info.ComponentIsAbstract && info.SubCommand == "playbook" {
		return fmt.Errorf("%w: the component '%s' cannot be provisioned because it's marked as abstract (metadata.type: abstract)",
			errUtils.ErrAbstractComponentCantBeProvisioned,
			filepath.Join(info.ComponentFolderPrefix, info.Component))
	}

	// Check if the component is locked (`metadata.locked` is set to true).
	if info.ComponentIsLocked && info.SubCommand == "playbook" {
		return fmt.Errorf("%w: component '%s' cannot be modified (metadata.locked: true)",
			errUtils.ErrLockedComponentCantBeProvisioned,
			filepath.Join(info.ComponentFolderPrefix, info.Component))
	}

	return nil
}

// ensureDependencies resolves component dependencies over the project's .tool-versions
// manifest and returns the updated environment list. Explicit dependencies.tools are
// installed; the ansible executable is installed when the manifest pins it; other
// manifest tools join PATH only if already installed.
func ensureDependencies(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
) ([]string, error) {
	defer perf.Track(atmosConfig, "ansible.ensureDependencies")()

	tenv, err := dependencies.ForComponent(atmosConfig, cfg.AnsibleComponentType, info.StackSection, info.ComponentSection)
	if err != nil {
		return nil, errors.Join(errUtils.ErrDependencyResolution, err)
	}

	// Propagate the toolchain PATH into the subprocess environment only. This does
	// NOT modify the global process environment.
	return append(info.ComponentEnvList, tenv.EnvVars()...), nil
}

// PlaybookConfig holds the resolved playbook and inventory configuration.
type PlaybookConfig struct {
	Playbook  string
	Inventory string
}

// resolvePlaybookConfig resolves the playbook and inventory from flags and settings.
// Flag values take precedence over settings values.
func resolvePlaybookConfig(
	flags *Flags,
	settingsSection *schema.AtmosSectionMapType,
) (*PlaybookConfig, error) {
	defer perf.Track(nil, "ansible.resolvePlaybookConfig")()

	config := &PlaybookConfig{}

	// Resolve playbook: flag takes precedence over settings.
	if flags.Playbook != "" {
		config.Playbook = flags.Playbook
	} else {
		playbookSetting, err := GetPlaybookFromSettings(settingsSection)
		if err != nil {
			return nil, err
		}
		config.Playbook = playbookSetting
	}

	// Resolve inventory: flag takes precedence over settings.
	if flags.Inventory != "" {
		config.Inventory = flags.Inventory
	} else {
		inventorySetting, err := GetInventoryFromSettings(settingsSection)
		if err != nil {
			return nil, err
		}
		config.Inventory = inventorySetting
	}

	return config, nil
}

// CommandArgs holds the command and arguments for execution.
type CommandArgs struct {
	Command string
	Args    []string
}

// buildCommandArgs builds the command and arguments based on subcommand type.
// For "playbook" subcommand, it uses ansible-playbook with appropriate flags.
// For other subcommands, it uses the base ansible command.
func buildCommandArgs(
	info *schema.ConfigAndStacksInfo,
	playbookConfig *PlaybookConfig,
	varFilePath string,
) (*CommandArgs, error) {
	defer perf.Track(nil, "ansible.buildCommandArgs")()

	result := &CommandArgs{
		Command: info.Command,
		Args:    []string{},
	}

	if info.SubCommand == "playbook" {
		// If playbook is not specified, return error.
		if playbookConfig.Playbook == "" {
			return nil, errUtils.ErrAnsiblePlaybookMissing
		}

		// Add extra-vars file using full path for workdir/source provisioning scenarios.
		result.Args = append(result.Args, "--extra-vars", "@"+varFilePath)

		// Add inventory if specified.
		if playbookConfig.Inventory != "" {
			result.Args = append(result.Args, "-i", playbookConfig.Inventory)
		}

		// Add any additional args and flags.
		result.Args = append(result.Args, info.AdditionalArgsAndFlags...)

		// Add the playbook as the last argument.
		result.Args = append(result.Args, playbookConfig.Playbook)

		// Override command to ansible-playbook for playbook subcommand.
		result.Command = "ansible-playbook"
		if info.ComponentCommand != "" {
			result.Command = info.ComponentCommand
		}
	} else {
		// For other subcommands, use the base ansible command with the subcommand.
		result.Args = append(result.Args, info.SubCommand)
		result.Args = append(result.Args, info.AdditionalArgsAndFlags...)
	}

	return result, nil
}

// prepareEnvVars prepares the environment variables for command execution.
func prepareEnvVars(atmosConfig *schema.AtmosConfiguration, envList []string) ([]string, error) {
	defer perf.Track(atmosConfig, "ansible.prepareEnvVars")()

	envVars := append(envList, fmt.Sprintf("ATMOS_CLI_CONFIG_PATH=%s", atmosConfig.CliConfigPath))

	basePath, err := filepath.Abs(atmosConfig.BasePath)
	if err != nil {
		return nil, errors.Join(errUtils.ErrPathResolution, fmt.Errorf("failed to resolve base path: %w", err))
	}

	envVars = append(envVars, fmt.Sprintf("ATMOS_BASE_PATH=%s", basePath))
	return envVars, nil
}
