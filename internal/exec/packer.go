package exec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	terraformcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependencies"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/schema"
	tfgenerate "github.com/cloudposse/atmos/pkg/terraform/generate"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const componentTypePacker = "packer"

// processStacksForPacker is a seam over ProcessStacks so tests can observe the
// arguments the packer executor passes (notably the auth manager) without running
// the full stack-processing pipeline.
var processStacksForPacker = ProcessStacks

// executePackerShellCommand is a seam over ExecuteShellCommand for the main packer
// subprocess invocation so tests can observe the environment (including Atmos Auth
// credentials) delivered to the packer process without launching a real binary.
var executePackerShellCommand = ExecuteShellCommand

// PackerFlags represents Packer command-line flags passed to ExecutePacker and ExecutePackerOutput.
type PackerFlags struct {
	// Template specifies the Packer template file or directory path.
	// If empty, defaults to "." (component working directory), which tells Packer to load all *.pkr.hcl files.
	// Can be set via --template/-t flag or settings.packer.template in stack manifest.
	Template string

	// Query specifies a YQ expression to extract data from the Packer manifest.
	// Used by ExecutePackerOutput to query the manifest.json file.
	// Can be set via --query/-q flag.
	Query string
}

// ExecutePacker executes Packer commands.
func ExecutePacker(
	info *schema.ConfigAndStacksInfo,
	packerFlags *PackerFlags,
) (resultErr error) {
	defer perf.Track(nil, "exec.ExecutePacker")()
	defer attachComponentReporting(&resultErr, info, "packer", info.SubCommand)

	atmosConfig, err := cfg.InitCliConfig(*info, true)
	if err != nil {
		return err
	}

	// Validate packer configuration.
	if err := checkPackerConfig(&atmosConfig); err != nil {
		return err
	}

	// Add the `command` from `components.packer.command` from `atmos.yaml`.
	if info.ComponentCommand != "" {
		info.Command = info.ComponentCommand
	}
	if info.Command == "" {
		if atmosConfig.Components.Packer.Command != "" {
			info.Command = atmosConfig.Components.Packer.Command
		} else {
			info.Command = cfg.PackerComponentType
		}
	}

	if info.SubCommand == "version" {
		tenv, err := dependencies.ForComponent(&atmosConfig, componentTypePacker, nil, nil)
		if err != nil {
			return err
		}
		if info.DryRun {
			printHelmfilePreview(tenv.Resolve(info.Command), []string{info.SubCommand})
			return nil
		}
		return ExecuteShellCommand(
			atmosConfig,
			tenv.Resolve(info.Command),
			[]string{info.SubCommand},
			"",
			tenv.EnvVars(),
			false,
			info.RedirectStdErr,
		)
	}

	// Set up authentication (merge global + component auth, create and authenticate the
	// AuthManager, inject the store auth resolver). Mirrors terraform (setupTerraformAuth)
	// and helmfile (SetupComponentAuthForCLI). Without this, packer ran unauthenticated and
	// its datasources failed with "No valid credential sources found".
	authManager, err := terraformExecutor.SetupComponentAuthForCLI(&atmosConfig, info)
	if err != nil {
		return err
	}

	*info, err = processStacksForPacker(&atmosConfig, *info, true, true, true, nil, authManager)
	if err != nil {
		return err
	}

	if len(info.Stack) < 1 {
		return errUtils.ErrMissingStack
	}

	if !info.ComponentIsEnabled {
		log.Info("Component is not enabled and skipped", "component", info.ComponentFromArg)
		return nil
	}

	// Check if the component exists as a Packer component.
	componentPath, err := u.GetComponentPath(&atmosConfig, componentTypePacker, info.ComponentFolderPrefix, info.FinalComponent)
	if err != nil {
		return fmt.Errorf("failed to resolve component path: %w", err)
	}

	// Auto-generate files BEFORE path validation when the following conditions hold.
	// 1. auto_generate_files is enabled.
	// 2. Component has a generate section.
	// 3. Not in dry-run mode (to avoid filesystem modifications).
	// This allows generating entire components from stack configuration.
	if atmosConfig.Components.Packer.AutoGenerateFiles && !info.DryRun { //nolint:nestif
		generateSection := tfgenerate.GetGenerateSectionFromComponent(info.ComponentSection)
		if generateSection != nil {
			// Ensure component directory exists for file generation.
			if mkdirErr := os.MkdirAll(componentPath, 0o755); mkdirErr != nil { //nolint:revive
				return errors.Join(errUtils.ErrCreateDirectory, fmt.Errorf("auto-generation: %w", mkdirErr))
			}

			// Generate files before path validation.
			if genErr := GenerateFilesForComponent(&atmosConfig, info, componentPath); genErr != nil {
				return errors.Join(errUtils.ErrFileOperation, genErr)
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	componentPath, componentPathExists, err := component.ProvisionAndResolveComponentPath(
		ctx, provisioner.OutputWriters{}, &atmosConfig, info, cfg.PackerComponentType, componentPath,
	)
	if err != nil {
		return err
	}
	if !componentPathExists && !component.DryRunDefersMissingPath(info) {
		basePath, _ := u.GetComponentBasePath(&atmosConfig, componentTypePacker)
		return fmt.Errorf(
			"%w: '%s' points to the Packer component '%s', but it does not exist in '%s'",
			errUtils.ErrInvalidComponent,
			info.ComponentFromArg,
			info.FinalComponent,
			basePath,
		)
	}

	// Check if the component is allowed to be provisioned (`metadata.type` attribute).
	// For Packer, only `build` creates external resources (AMIs, images, etc.).
	// Other commands (init, validate, inspect, fmt, console) are read-only or local operations.
	if info.ComponentIsAbstract && info.SubCommand == "build" {
		return fmt.Errorf("%w: the component '%s' cannot be provisioned because it's marked as abstract (metadata.type: abstract)",
			errUtils.ErrAbstractComponentCantBeProvisioned,
			filepath.Join(info.ComponentFolderPrefix, info.Component))
	}

	// Check if the component is locked (`metadata.locked` is set to true).
	if info.ComponentIsLocked && info.SubCommand == "build" {
		return fmt.Errorf("%w: component '%s' cannot be modified (metadata.locked: true)",
			errUtils.ErrLockedComponentCantBeProvisioned,
			filepath.Join(info.ComponentFolderPrefix, info.Component))
	}

	// Resolve and install component dependencies.
	tenv, err := dependencies.ForComponent(&atmosConfig, componentTypePacker, info.StackSection, info.ComponentSection)
	if err != nil {
		return err
	}
	info.ComponentEnvList = append(info.ComponentEnvList, tenv.EnvVars()...)

	// Check if the component 'settings.validation' section is specified and validate the component.
	valid, err := ValidateComponent(
		&atmosConfig,
		info.ComponentFromArg,
		info.ComponentSection,
		"",
		"",
		nil,
		0,
	)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf(
			"%w: the component '%s' did not pass the validation policies",
			errUtils.ErrInvalidComponent,
			info.ComponentFromArg,
		)
	}

	// Find Packer template.
	// It can be specified in the `settings.packer.template` section in the Atmos component manifest,
	// or on the command line via the flag `--template <template> (shorthand `-t`)`.
	template := packerFlags.Template
	if template == "" {
		packerSettingTemplate, err := GetPackerTemplateFromSettings(&info.ComponentSettingsSection)
		if err != nil {
			return err
		}

		if packerSettingTemplate != "" {
			template = packerSettingTemplate
		}
	}
	// If no template specified, default to "." (component working directory).
	// Packer will load all *.pkr.hcl files from the component directory.
	// This allows users to organize Packer configurations across multiple files.
	// For example: variables.pkr.hcl, main.pkr.hcl, locals.pkr.hcl.
	if template == "" {
		template = "."
	}

	// Print component variables.
	log.Debug("Variables for component in stack", "component", info.ComponentFromArg, "stack", info.Stack, "variables", info.ComponentVarsSection)

	// Write variables to a file.
	varFilePath := constructPackerComponentVarfilePath(&atmosConfig, info)
	varFilePath, err = filepath.Abs(varFilePath)
	if err != nil {
		return fmt.Errorf("failed to resolve Packer variable file path: %w", err)
	}

	log.Debug("Writing the variables to file", "file", varFilePath)

	if !info.DryRun {
		varFilePath, err = writePackerRunVariables(varFilePath, info.ComponentVarsSection)
		if err != nil {
			return err
		}
		defer func() {
			if removeErr := os.Remove(varFilePath); removeErr != nil && !os.IsNotExist(removeErr) {
				log.Trace("Failed to remove var file during cleanup", "error", removeErr, "file", varFilePath)
			}
		}()

	}

	var inheritance string
	if len(info.ComponentInheritanceChain) > 0 {
		inheritance = info.ComponentFromArg + " -> " + strings.Join(info.ComponentInheritanceChain, " -> ")
	}

	workingDir := constructPackerComponentWorkingDir(&atmosConfig, info)

	log.Debug(
		"Packer context",
		"executable", info.Command,
		"command", info.SubCommand,
		"atmos component", info.ComponentFromArg,
		"atmos stack", info.StackFromArg,
		"packer component", info.BaseComponentPath,
		"packer template", template,
		"working directory", workingDir,
		"inheritance", inheritance,
		"arguments and flags", info.AdditionalArgsAndFlags,
	)

	// Prepare arguments and flags.
	allArgsAndFlags := []string{}
	allArgsAndFlags = append(allArgsAndFlags, info.SubCommand)
	allArgsAndFlags = append(allArgsAndFlags, []string{"-var-file", varFilePath}...)
	allArgsAndFlags = append(allArgsAndFlags, info.AdditionalArgsAndFlags...)
	allArgsAndFlags = append(allArgsAndFlags, template)

	// Convert ComponentEnvSection to ComponentEnvList.
	ConvertComponentEnvSectionToList(info)

	// Prepare ENV vars.
	envVars := append(info.ComponentEnvList, fmt.Sprintf("ATMOS_CLI_CONFIG_PATH=%s", atmosConfig.CliConfigPath))
	basePath, err := filepath.Abs(atmosConfig.BasePath)
	if err != nil {
		return err
	}
	envVars = append(envVars, fmt.Sprintf("ATMOS_BASE_PATH=%s", basePath))

	// Inject Atmos Auth credentials for the resolved identity into the subprocess
	// environment (file-based creds, region, emulator/static creds). No-op when auth
	// is disabled or no identity is configured. Mirrors helmfile's credential injection.
	envVars, err = prepareComponentAuthEnvironment(authManager, info.Identity, envVars, atmosConfig.Env)
	if err != nil {
		return err
	}

	log.Debug("Prepared Packer environment", "variable_count", len(envVars))

	// With --dry-run, print the masked command that would run instead of running Packer.
	if info.DryRun {
		printHelmfilePreview(tenv.Resolve(info.Command), allArgsAndFlags)
		return nil
	}

	// Resolve info.Command to the toolchain-installed binary (if any), mirroring
	// the "version" subcommand branch above and the terraform/helmfile executors.
	// Without this, a component-level `dependencies.tools.packer` constraint
	// installs the pinned Packer version but the subprocess still fails with
	// "executable file not found in $PATH", because exec.Command resolves the
	// binary via the process's real PATH at call time, not via the PATH=...
	// entry later added to envVars.
	return executePackerCommandWithRetry(&atmosConfig, info, tenv, terraformcomponent.RetryExecParams{
		AllArgsAndFlags: allArgsAndFlags,
		ComponentPath:   componentPath,
		EnvVars:         envVars,
	})
}

// executePackerCommandWithRetry runs the resolved packer subcommand through
// ExecuteShellCommandWithRetry. Extracted from ExecutePacker so the retry wiring can
// be unit-tested directly with a fake invoke, without standing up ExecutePacker's full
// stack-processing/toolchain preamble or requiring a real packer binary. The inner call
// goes through the executePackerShellCommand seam (not ExecuteShellCommand directly) so
// auth-credential-injection tests that swap that seam still intercept the real subprocess
// invocation, retry or not.
func executePackerCommandWithRetry(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	tenv *dependencies.ToolchainEnvironment,
	params terraformcomponent.RetryExecParams,
) error {
	return terraformcomponent.ExecuteShellCommandWithRetry(
		atmosConfig,
		info,
		info.SubCommand,
		func(o ...ShellCommandOption) error {
			return executePackerShellCommand(
				*atmosConfig,
				tenv.Resolve(info.Command),
				params.AllArgsAndFlags,
				params.ComponentPath,
				params.EnvVars,
				info.DryRun,
				info.RedirectStdErr,
				o...,
			)
		},
		WithEnvironment(info.SanitizedEnv),
	)
}

// writePackerRunVariables gives each invocation a private file, including two
// simultaneous plans against the same template and stack.
func writePackerRunVariables(path string, vars map[string]any) (string, error) {
	data, err := u.ConvertToJSON(vars)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".atmos-*.packer.vars.json")
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}
