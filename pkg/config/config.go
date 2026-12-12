package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/scriptinventory"
	terminalenv "github.com/cloudposse/atmos/pkg/terminal/env"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/version"
)

const (
	configTrue = "true"

	// BasePathSourceRuntime indicates the base path came from a runtime source
	// (env var ATMOS_BASE_PATH, CLI flag --base-path, or provider param atmos_base_path).
	basePathSourceRuntime = "runtime"

	// CwdResolutionErrFmt is the error format for CWD-relative path resolution failures.
	cwdResolutionErrFmt = "Cannot resolve path %q relative to CWD"
)

// InitCliConfig finds and merges CLI configurations in the following order: system dir, home dir, current dir, ENV vars, command-line arguments
// https://dev.to/techschoolguru/load-config-from-file-environment-variables-in-golang-with-viper-2j2d
// https://medium.com/@bnprashanth256/reading-configuration-files-and-environment-variables-in-go-golang-c2607f912b63
//
// NOTE: Global flags (like --profile) must be synced to Viper before calling this function.
// This is done by syncGlobalFlagsToViper() in cmd/root.go PersistentPreRun.
//
// TODO: Change configAndStacksInfo to pointer.
// Temporarily suppressing gocritic warnings; refactoring InitCliConfig would require extensive changes.
//
//nolint:gocritic
func InitCliConfig(configAndStacksInfo schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error) {
	return InitCliConfigWithContext(context.Background(), configAndStacksInfo, processStacks)
}

// InitCliConfigWithContext retains cancellation for invocation-owned configuration providers.
//
//nolint:gocritic // Copy invocation options; initialization must not mutate the caller.
func InitCliConfigWithContext(ctx context.Context, configAndStacksInfo schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error) {
	defer perf.Track(nil, "config.InitCliConfigWithContext")()

	atmosConfig, err := processAtmosConfigs(&configAndStacksInfo)
	if err != nil {
		return atmosConfig, err
	}
	// Process the base path specified by the Terraform provider `atmos_base_path` parameter
	// or CLI `--base-path` flag. This overrides all other base path configs.
	// Mark as runtime source so resolveAbsolutePath uses CWD for dot-prefixed paths
	// instead of config-dir. Bare paths still go through git root search.
	if configAndStacksInfo.AtmosBasePath != "" {
		atmosConfig.BasePath = configAndStacksInfo.AtmosBasePath
		atmosConfig.BasePathSource = basePathSourceRuntime
	}

	// After unmarshalling, ensure AppendUserAgent is set if still empty
	if atmosConfig.Components.Terraform.AppendUserAgent == "" {
		atmosConfig.Components.Terraform.AppendUserAgent = fmt.Sprintf("Atmos/%s (Cloud Posse; +https://atmos.tools)", version.Version)
	}

	atmosConfig.ScriptStacks, err = scriptinventory.ReadEnvironment()
	if err != nil {
		return atmosConfig, err
	}

	// Check config
	err = checkConfig(&atmosConfig, processStacks)
	if err != nil {
		return atmosConfig, err
	}

	err = AtmosConfigAbsolutePaths(&atmosConfig)
	if err != nil {
		return atmosConfig, err
	}

	setAuthRealm(&atmosConfig)
	// The auth manager receives only the auth config, so it carries the edition pin with it.
	atmosConfig.Auth.Edition = atmosConfig.Edition

	// Set log config BEFORE processing stacks so pre-hooks (including auth) see the correct log level.
	setLogConfig(&atmosConfig)

	if processStacks {
		err = processStackConfigs(&atmosConfig, &configAndStacksInfo, atmosConfig.IncludeStackAbsolutePaths, atmosConfig.ExcludeStackAbsolutePaths)
		if err != nil {
			return atmosConfig, err
		}
	}

	atmosConfig.ComponentProviderOptions = configAndStacksInfo.ComponentProviderOptions
	if err := configuration.Attach(ctx, &atmosConfig, configAndStacksInfo.SubCommand); err != nil {
		return atmosConfig, err
	}
	atmosConfig.Initialized = true
	return atmosConfig, nil
}

// setLogConfig applies early logging, color, and pager overrides before stack processing.
// It also configures the global log level so authentication pre-hooks honor those settings.
func setLogConfig(atmosConfig *schema.AtmosConfiguration) {
	// TODO: This is a quick patch to mitigate the issue we can look for better code later
	// Issue: https://linear.app/cloudposse/issue/DEV-3093/create-a-cli-command-core-library
	if configEnvValue("ATMOS_LOGS_LEVEL") != "" {
		atmosConfig.Logs.Level = configEnvValue("ATMOS_LOGS_LEVEL")
	}
	flagKeyValue := parseFlags()
	if v, ok := flagKeyValue["logs-level"]; ok {
		atmosConfig.Logs.Level = v
	}
	if configEnvValue("ATMOS_LOGS_FILE") != "" {
		atmosConfig.Logs.File = configEnvValue("ATMOS_LOGS_FILE")
	}
	if v, ok := flagKeyValue["logs-file"]; ok {
		atmosConfig.Logs.File = v
	}
	// Handle ATMOS_VERBOSE environment variable (lower precedence than --logs-level flag).
	if configEnvValue("ATMOS_VERBOSE") == configTrue {
		atmosConfig.Logs.Level = "Debug"
	}
	// Handle verbose flag (higher precedence than environment).
	if v, ok := flagKeyValue["verbose"]; ok && v == configTrue {
		atmosConfig.Logs.Level = "Debug"
	}
	setTerminalOverrides(atmosConfig, flagKeyValue)

	// Configure the global logger with the log level from flags/env/config.
	// This ensures auth pre-hooks (executed during processStackConfigs) respect the log level.
	// Parse and convert log level using existing utilities for consistency.
	logLevel, err := log.ParseLogLevel(atmosConfig.Logs.Level)
	if err != nil {
		// Default to Warning on parse error.
		logLevel = log.LogLevelWarning
	}
	log.SetLevel(log.ConvertLogLevel(logLevel))
}

func setTerminalOverrides(atmosConfig *schema.AtmosConfiguration, flagKeyValue map[string]string) {
	// Resolve boolean color flags without consuming the following command name.
	if options := terminalenv.ColorOptionsFromArgs(os.Args[1:]); options.NoColorSet {
		atmosConfig.Settings.Terminal.NoColor = options.NoColor
		atmosConfig.Settings.Terminal.Color = !options.NoColor
	}

	// Handle --pager global flag
	if v, ok := flagKeyValue["pager"]; ok {
		atmosConfig.Settings.Terminal.Pager = v
	}

	// Handle NO_PAGER environment variable (standard CLI convention)
	// Check this after --pager flag so CLI flag takes precedence
	// NO_PAGER is environment-only and disables the pager unless explicitly overridden.
	if configEnvValue("NO_PAGER") != "" {
		// Check if --pager flag was explicitly provided
		if _, hasPagerFlag := flagKeyValue["pager"]; !hasPagerFlag {
			// NO_PAGER is set, and no explicit --pager flag was provided, disable the pager
			atmosConfig.Settings.Terminal.Pager = "false"
		}
	}
}

// TODO: This function works well, but we should generally avoid implementing manual flag parsing,
// as Cobra typically handles this.

// If there's no alternative, this approach may be necessary.
// However, this TODO serves as a reminder to revisit and verify if a better solution exists.

// Function to manually parse flags with double dash "--" like Cobra.
func parseFlags() map[string]string {
	return parseFlagsFromArgs(os.Args)
}

// rootBoolFlags lists the global boolean flags (without the leading dashes) that
// parseFlagsFromArgs must not let consume the next argument unless it is an explicit
// true/false literal.
var rootBoolFlags = map[string]bool{
	"ai":               true,
	"force-color":      true,
	"force-tty":        true,
	"heatmap":          true,
	"interactive":      true,
	"logs-color":       true,
	"mask":             true,
	"no-color":         true,
	"profiler-enabled": true,
	"verbose":          true,
}

// parseFlagsFromArgs parses flags from the given args slice.
// This function is exposed for testing purposes.
func parseFlagsFromArgs(args []string) map[string]string {
	flags := make(map[string]string)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		// Check if the argument starts with '--' (double dash)
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		// Strip the '--' prefix and check if it's followed by a value
		arg = arg[2:]
		switch {
		case strings.Contains(arg, "="):
			// Case like --flag=value
			parts := strings.SplitN(arg, "=", 2)
			flags[parts[0]] = parts[1]
		case rootBoolFlags[arg]:
			// Boolean flag: only an explicit true/false literal is its value, so that
			// "--verbose version" does not swallow the command name.
			flags[arg] = configTrue
			if i+1 < len(args) && terminalenv.IsBoolLiteral(args[i+1]) {
				flags[arg] = strings.ToLower(args[i+1])
				i++ // Skip the next argument as it's the value.
			}
		case i+1 < len(args) && !strings.HasPrefix(args[i+1], "--"):
			// Case like --flag value
			flags[arg] = args[i+1]
			i++ // Skip the next argument as it's the value
		default:
			// Case where flag has no value, e.g., --flag (we set it to configTrue)
			flags[arg] = configTrue
		}
	}
	return flags
}

func processAtmosConfigs(configAndStacksInfo *schema.ConfigAndStacksInfo) (schema.AtmosConfiguration, error) {
	atmosConfig, err := LoadConfig(configAndStacksInfo)
	if err != nil {
		return atmosConfig, err
	}
	atmosConfig.ProcessSchemas()

	// Process ENV vars
	err = processEnvVars(&atmosConfig)
	if err != nil {
		return atmosConfig, err
	}

	// Process command-line args
	err = processCommandLineArgs(&atmosConfig, configAndStacksInfo)
	if err != nil {
		return atmosConfig, err
	}

	// Process stores config
	err = processStoreConfig(&atmosConfig)
	if err != nil {
		return atmosConfig, err
	}
	return atmosConfig, nil
}

// AtmosConfigAbsolutePaths converts all base paths in the configuration to absolute paths.
// See docs/prd/base-path-resolution-semantics.md for the full convention.
//
// Value categories (see PRD "Core Convention: Empty vs Dot vs Bare"):
//   - Empty ("") → git root → config dir → CWD (smart default)
//   - Dot (".", "./foo", "..", "../foo") → source-dependent anchor:
//     config-file source → config dir; runtime source → CWD
//   - Bare ("foo", "foo/bar") → git root search, source-independent
//   - Absolute ("/abs/path") → pass through
//
// The source parameter controls how dot-prefixed paths (".", "./foo", "..", "../foo") resolve:
//   - "runtime" (env var, CLI flag, provider param): dot = CWD (shell convention)
//   - "" or "config" (atmos.yaml): dot = config dir (config-file convention)
//
// Bare paths ("foo", "stacks") always go through git root search regardless of source.
// See docs/prd/base-path-resolution-semantics.md for the full convention.
func resolveAbsolutePath(path string, cliConfigPath string, source string) (string, error) {
	return resolveAbsolutePathFrom("", path, cliConfigPath, source)
}

// resolveAbsolutePathFrom is resolveAbsolutePath anchored to wd instead of the process working
// directory. An empty wd means the process working directory.
func resolveAbsolutePathFrom(wd, path string, cliConfigPath string, source string) (string, error) {
	// If already absolute, return as-is.
	if filepath.IsAbs(path) {
		return path, nil
	}

	sep := string(filepath.Separator)

	// Check for explicit relative paths: ".", "./...", "..", or "../..."
	// These resolve relative to atmos.yaml location (config-file-relative).
	// This follows the convention of tsconfig.json, package.json, .eslintrc.
	isExplicitRelative := path == "." ||
		path == ".." ||
		strings.HasPrefix(path, "./") ||
		strings.HasPrefix(path, "."+sep) ||
		strings.HasPrefix(path, "../") ||
		strings.HasPrefix(path, ".."+sep)

	// For dot-prefixed paths: resolve based on source.
	if isExplicitRelative {
		return resolveDotPrefixPath(wd, path, cliConfigPath, source)
	}

	// For empty path or simple relative paths (like "stacks", "components/terraform"):
	// Try git root first, passing source so fallback paths are source-aware.
	return tryResolveWithGitRoot(wd, path, cliConfigPath, source)
}

// absPathOrError resolves a path to absolute form, wrapping any error with ErrPathResolution.
func absPathOrError(wd, path, context string) (string, error) {
	absPath, err := absoluteFrom(wd, path)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrPathResolution).
			WithCause(err).
			WithExplanation(context).
			Err()
	}
	return absPath, nil
}

// resolveDotPrefixPath resolves dot-prefixed paths (".", "./foo", "..", "../foo").
// The anchor depends on the source: runtime → CWD, config → config directory.
func resolveDotPrefixPath(wd, path, cliConfigPath, source string) (string, error) {
	if source == basePathSourceRuntime {
		// Runtime source: dot means CWD (shell convention).
		return absPathOrError(wd, path, fmt.Sprintf(cwdResolutionErrFmt, path))
	}

	// Config source: dot means config directory (config-file convention).
	if cliConfigPath != "" {
		return absPathOrError(wd, filepath.Join(cliConfigPath, path),
			fmt.Sprintf("Cannot resolve path %q relative to config %q", path, cliConfigPath))
	}

	// No config path: fall back to CWD (last resort).
	return absPathOrError(wd, path, fmt.Sprintf("Cannot resolve path %q", path))
}

// tryResolveWithGitRoot attempts to resolve a path using git root as the base.
// If git root is unavailable, falls back to tryResolveWithConfigPath (which is
// source-aware). This function only handles empty and bare paths — dot-prefixed
// paths are routed to resolveDotPrefixPath() before reaching here.
func tryResolveWithGitRoot(wd, path string, cliConfigPath string, source string) (string, error) {
	gitRoot := getGitRootOrEmptyFrom(wd)
	if gitRoot == "" {
		return tryResolveWithConfigPath(wd, path, cliConfigPath, source)
	}

	// Git root available - resolve relative to it.
	if path == "" {
		return gitRoot, nil
	}

	// For simple relative paths, try git root first but fall back to CWD if the
	// git-root-joined path doesn't exist. This handles the case where ATMOS_BASE_PATH
	// is set to a CWD-relative path (e.g., ".terraform/modules/monorepo") but the
	// git root is a different directory.
	gitRootJoined := filepath.Join(gitRoot, path)
	if _, statErr := os.Stat(gitRootJoined); statErr == nil {
		return gitRootJoined, nil
	} else if !os.IsNotExist(statErr) {
		return "", errUtils.Build(errUtils.ErrStatFile).
			WithCause(statErr).
			WithExplanation(fmt.Sprintf("Cannot access path: %q", gitRootJoined)).
			Err()
	}

	// Git root path doesn't exist — try CWD-relative.
	cwdJoined, err := absPathOrError(wd, path, fmt.Sprintf(cwdResolutionErrFmt, path))
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(cwdJoined); statErr == nil {
		log.Trace("Path not found at git root, using CWD-relative path",
			"path", path, "git_root", gitRoot, "resolved", cwdJoined)
		return cwdJoined, nil
	} else if !os.IsNotExist(statErr) {
		return "", errUtils.Build(errUtils.ErrStatFile).
			WithCause(statErr).
			WithExplanation(fmt.Sprintf("Cannot access path: %q", cwdJoined)).
			Err()
	}

	// Neither exists — return git root path (original behavior) so the error message
	// is consistent with pre-fix behavior.
	return gitRootJoined, nil
}

// tryResolveWithConfigPath resolves a path using cliConfigPath as the base,
// with os.Stat validation and CWD fallback. For runtime sources, CWD is tried
// first (user expectation on CI). For config sources, config dir is tried first.
func tryResolveWithConfigPath(wd, path, cliConfigPath, source string) (string, error) {
	// For runtime sources, try CWD first — the user set a relative path in a shell
	// context (env var, CLI flag, provider param), so they expect CWD-relative.
	if source == basePathSourceRuntime && path != "" {
		if resolved, ok := tryCWDRelative(wd, path); ok {
			return resolved, nil
		}
	}

	if cliConfigPath == "" {
		return absPathOrError(wd, path, fmt.Sprintf("Cannot resolve path %q", path))
	}
	return resolveFromConfigDirectory(wd, path, cliConfigPath, source)
}

func resolveFromConfigDirectory(wd, path, cliConfigPath, source string) (string, error) {
	if path == "" {
		return absPathOrError(wd, cliConfigPath, fmt.Sprintf("Cannot resolve config path %q", cliConfigPath))
	}
	configJoined, err := absPathOrError(wd, filepath.Join(cliConfigPath, path), fmt.Sprintf("Cannot resolve path %q relative to config %q", path, cliConfigPath))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(configJoined); err == nil {
		return configJoined, nil
	}
	if source != basePathSourceRuntime {
		if resolved, ok := tryCWDRelative(wd, path); ok {
			return resolved, nil
		}
	}
	// Neither exists; retain the config-relative path for consistent diagnostics.
	return configJoined, nil
}

// tryCWDRelative attempts to resolve a path relative to CWD and returns it if it exists on disk.
// Permission/access errors are logged (matching tryResolveWithGitRoot behavior) rather than silently ignored.
func tryCWDRelative(wd, path string) (string, bool) {
	cwdJoined, err := absPathOrError(wd, path, fmt.Sprintf(cwdResolutionErrFmt, path))
	if err != nil {
		return "", false
	}
	if _, statErr := os.Stat(cwdJoined); statErr == nil {
		log.Trace("Path resolved relative to CWD", "path", path, "resolved", cwdJoined)
		return cwdJoined, true
	} else if !os.IsNotExist(statErr) {
		log.Trace("Permission or access error checking CWD path", "path", cwdJoined, "error", statErr)
	}
	return "", false
}

// getGitRootOrEmpty returns the git repository root path, or empty string if not in a git repo.
// This is used for base path resolution to anchor simple relative paths to the repo root.
func getGitRootOrEmpty() string {
	return getGitRootOrEmptyFrom("")
}

// getGitRootOrEmptyFrom is getGitRootOrEmpty anchored to wd; an empty wd means the process working directory.
func getGitRootOrEmptyFrom(wd string) string {
	// Check if git root discovery is disabled.
	if configEnvValue("ATMOS_GIT_ROOT_BASEPATH") == "false" {
		return ""
	}

	gitRoot, err := processGitRoot(wd, "!repo-root")
	if err != nil {
		log.Trace("Git root detection failed", "error", err)
		return ""
	}

	// ProcessTagGitRoot returns "." when called with just "!repo-root" and no default.
	// We need to convert it to an absolute path.
	if gitRoot == "" || gitRoot == "." {
		// Get absolute path of current directory as fallback.
		cwd, err := workingDirOrProcess(wd)
		if err != nil {
			return ""
		}
		// Check if we're at git root by looking for .git.
		if _, err := os.Stat(filepath.Join(cwd, ".git")); err == nil {
			return cwd
		}
		return ""
	}

	return gitRoot
}

// ResolveBasePath resolves a base_path value to an absolute directory with the same convention
// AtmosConfigAbsolutePaths applies to atmos.yaml's base_path, anchored to workingDir instead of the
// process working directory (an empty workingDir means the process working directory). The configDir
// argument is the directory of the configuration file that declared basePath, and source is "runtime"
// when the value came from a flag or environment variable.
func ResolveBasePath(workingDir, basePath, configDir, source string) (string, error) {
	defer perf.Track(nil, "config.ResolveBasePath")()

	resolved, err := resolveAbsolutePathFrom(workingDir, basePath, configDir, source)
	if err != nil {
		return "", err
	}
	return u.CleanDuplicatedPath(resolved), nil
}

func AtmosConfigAbsolutePaths(atmosConfig *schema.AtmosConfiguration) error {
	// First, resolve the base path itself to an absolute path.
	// Relative paths are resolved relative to atmos.yaml location. Normally that's
	// atmosConfig.CliConfigPath, but when multiple --config files or --config-path directories
	// were merged, CliConfigPath becomes a ";"-joined multi-directory string (see connectPaths) --
	// not a valid single directory to join a relative path against. BasePathConfigDir tracks the
	// directory of whichever source actually declared base_path (or the first source, if none did)
	// for exactly that case; it's empty for the single-source path, where CliConfigPath is already
	// the correct single directory.
	basePathAnchor := atmosConfig.CliConfigPath
	if atmosConfig.BasePathConfigDir != "" {
		basePathAnchor = atmosConfig.BasePathConfigDir
	}
	var atmosBasePathAbs string
	var err error
	atmosBasePathAbs, err = resolveAbsolutePath(atmosConfig.BasePath, basePathAnchor, atmosConfig.BasePathSource)
	if err != nil {
		return err
	}

	// Clean up any path duplication that might occur from incorrect configuration or symlink resolution.
	atmosBasePathAbs = u.CleanDuplicatedPath(atmosBasePathAbs)

	// Store the absolute base path in BasePathAbsolute field.
	// This allows other code (like schema validation) to use the absolute path while
	// preserving the original BasePath value (which may be relative) for display/serialization.
	atmosConfig.BasePathAbsolute = atmosBasePathAbs

	// Convert stacks base path to an absolute path.
	// Now we join the absolute base path with the stacks base path.
	stacksBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Stacks.BasePath)
	stacksBaseAbsPath, err := filepath.Abs(stacksBasePath)
	if err != nil {
		return err
	}
	// Clean up any path duplication that might occur from incorrect configuration or symlink resolution.
	stacksBaseAbsPath = u.CleanDuplicatedPath(stacksBaseAbsPath)
	atmosConfig.StacksBaseAbsolutePath = stacksBaseAbsPath

	// Convert the included stack paths to absolute paths
	includeStackAbsPaths, err := u.JoinPaths(stacksBaseAbsPath, atmosConfig.Stacks.IncludedPaths)
	if err != nil {
		return err
	}
	atmosConfig.IncludeStackAbsolutePaths = includeStackAbsPaths

	// Convert the excluded stack paths to absolute paths
	excludeStackAbsPaths, err := u.JoinPaths(stacksBaseAbsPath, atmosConfig.Stacks.ExcludedPaths)
	if err != nil {
		return err
	}
	atmosConfig.ExcludeStackAbsolutePaths = excludeStackAbsPaths

	return resolveComponentAbsolutePaths(atmosConfig, atmosBasePathAbs)
}

func resolveComponentAbsolutePaths(atmosConfig *schema.AtmosConfiguration, atmosBasePathAbs string) error {
	// Convert Terraform dir to an absolute path.
	terraformBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Terraform.BasePath)
	terraformDirAbsPath, err := filepath.Abs(terraformBasePath)
	if err != nil {
		return err
	}
	atmosConfig.TerraformDirAbsolutePath = terraformDirAbsPath

	// Convert Helmfile dir to an absolute path.
	helmfileBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Helmfile.BasePath)
	helmfileDirAbsPath, err := filepath.Abs(helmfileBasePath)
	if err != nil {
		return err
	}
	atmosConfig.HelmfileDirAbsolutePath = helmfileDirAbsPath

	// Convert Packer dir to an absolute path.
	packerBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Packer.BasePath)
	packerDirAbsPath, err := filepath.Abs(packerBasePath)
	if err != nil {
		return err
	}
	atmosConfig.PackerDirAbsolutePath = packerDirAbsPath

	// Convert Ansible dir to an absolute path.
	ansibleBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Ansible.BasePath)
	ansibleDirAbsPath, err := filepath.Abs(ansibleBasePath)
	if err != nil {
		return err
	}
	atmosConfig.AnsibleDirAbsolutePath = ansibleDirAbsPath

	// Convert Kubernetes dir to an absolute path.
	kubernetesBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Kubernetes.BasePath)
	kubernetesDirAbsPath, err := filepath.Abs(kubernetesBasePath)
	if err != nil {
		return err
	}
	atmosConfig.KubernetesDirAbsolutePath = kubernetesDirAbsPath

	// Convert Helm dir to an absolute path.
	helmBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Helm.BasePath)
	helmDirAbsPath, err := filepath.Abs(helmBasePath)
	if err != nil {
		return err
	}
	atmosConfig.HelmDirAbsolutePath = helmDirAbsPath

	return resolvePublishingAbsolutePaths(atmosConfig, atmosBasePathAbs)
}

func resolvePublishingAbsolutePaths(atmosConfig *schema.AtmosConfiguration, atmosBasePathAbs string) error {
	// Convert Container dir to an absolute path. Unlike Terraform/Helmfile/etc.,
	// components.container.base_path is a brand-new field: existing atmos.yaml
	// files never set it, and defaultCliConfig's own default only applies via
	// mergeDefaultConfig when no config file is found at all. Default it
	// defensively here so containerDirAbsolutePath (and any other reader of
	// Components.Container.BasePath) always sees "components/container"
	// instead of silently falling back to the bare project root.
	if atmosConfig.Components.Container.BasePath == "" {
		atmosConfig.Components.Container.BasePath = "components/container"
	}
	containerBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.Container.BasePath)
	containerDirAbsPath, err := absPathOrError("", containerBasePath, "container base path")
	if err != nil {
		return err
	}
	atmosConfig.ContainerDirAbsolutePath = containerDirAbsPath

	// Convert aws/cloudformation dir to an absolute path. Mirrors the Container fix above:
	// components."aws/cloudformation".base_path is a brand-new field, so existing atmos.yaml
	// files never set it, and defaultCliConfig's own default only applies via
	// mergeDefaultConfig when no config file is found at all. Default it defensively here so
	// CloudFormationDirAbsolutePath (and any other reader of Components.CloudFormation.BasePath)
	// always sees "components/cloudformation" instead of silently falling back to the bare
	// project root.
	if atmosConfig.Components.CloudFormation.BasePath == "" {
		atmosConfig.Components.CloudFormation.BasePath = "components/cloudformation"
	}
	cloudFormationBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Components.CloudFormation.BasePath)
	cloudFormationDirAbsPath, err := absPathOrError("", cloudFormationBasePath, "aws/cloudformation base path")
	if err != nil {
		return err
	}
	atmosConfig.CloudFormationDirAbsolutePath = cloudFormationDirAbsPath

	// Convert Vendor base path to an absolute path. Consumers previously re-joined the raw
	// (possibly still-relative) atmosConfig.BasePath at call time instead of using a
	// precomputed absolute path -- the same bug shape #2864 fixed for the top-level
	// base_path itself, just not yet applied here.
	vendorBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Vendor.BasePath)
	vendorDirAbsPath, err := absPathOrError("", vendorBasePath, "vendor base path")
	if err != nil {
		return err
	}
	atmosConfig.VendorDirAbsolutePath = vendorDirAbsPath

	// Convert Workflows base path to an absolute path (same rationale as Vendor above).
	workflowsBasePath := u.JoinPath(atmosBasePathAbs, atmosConfig.Workflows.BasePath)
	workflowsDirAbsPath, err := absPathOrError("", workflowsBasePath, "workflows base path")
	if err != nil {
		return err
	}
	atmosConfig.WorkflowsDirAbsolutePath = workflowsDirAbsPath

	return nil
}

func processStackConfigs(atmosConfig *schema.AtmosConfiguration, configAndStacksInfo *schema.ConfigAndStacksInfo, includeStackAbsPaths, excludeStackAbsPaths []string) error {
	// If the specified stack name is a logical name, find all stack manifests in the provided paths
	stackFiles, err := FindAllStackConfigsInPathsForStack(
		atmosConfig,
		configAndStacksInfo.Stack,
		includeStackAbsPaths,
		excludeStackAbsPaths,
	)
	if err != nil && (!atmosConfig.AllowsEmptyStackInventory() || !errors.Is(err, errUtils.ErrNoStackManifestsFound)) {
		return err
	}

	if len(stackFiles.AbsolutePaths) < 1 && !atmosConfig.AllowsEmptyStackInventory() {
		j, err := u.ConvertToYAML(includeStackAbsPaths)
		if err != nil {
			return err
		}
		errorMessage := fmt.Sprintf("\nno stack manifests found in the provided "+
			"paths:\n%s\n\nCheck if `base_path`, 'stacks.base_path', 'stacks.included_paths' and 'stacks.excluded_paths' are correctly set in CLI config "+
			"files or ENV vars.", j)
		return fmt.Errorf("%w: %s", errUtils.ErrNoStackManifestsFound, errorMessage)
	}

	atmosConfig.StackConfigFilesAbsolutePaths = stackFiles.AbsolutePaths
	atmosConfig.StackConfigFilesRelativePaths = stackFiles.RelativePaths

	if stackFiles.Physical {
		log.Debug("The stack matches the stack manifest",
			"stack", configAndStacksInfo.Stack,
			"manifest", stackFiles.RelativePaths[0])
		atmosConfig.StackType = "Directory"
	} else {
		// The stack is a logical name
		atmosConfig.StackType = "Logical"
	}

	return nil
}
