//nolint:revive // Legacy config loading file exceeds the standard file length limit.
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/joho/godotenv"
	"github.com/spf13/viper"
	goyaml "go.yaml.in/yaml/v3"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/provisioning"
	"github.com/cloudposse/atmos/pkg/condition"
	"github.com/cloudposse/atmos/pkg/config/casemap"
	"github.com/cloudposse/atmos/pkg/config/projectroot"
	"github.com/cloudposse/atmos/pkg/duration"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/filetype"
	"github.com/cloudposse/atmos/pkg/flags/osargs"
	"github.com/cloudposse/atmos/pkg/function/parser"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/version"
	"github.com/cloudposse/atmos/pkg/xdg"
)

//go:embed atmos.yaml
var embeddedConfigData []byte

const (
	// MaximumImportLvL defines the maximum import level allowed.
	MaximumImportLvL = 10
	// CommandsKey is the configuration key for commands.
	commandsKey = "commands"
	envKey      = "env"
	// YamlType is the configuration file type.
	yamlType = "yaml"
	// YamlPathDelimiter separates nested YAML path elements.
	yamlPathDelimiter = "."
)

var defaultHomeDirProvider = filesystem.NewOSHomeDirProvider()

var (
	ErrResolvedConfigFileNotFound    = errors.New("resolved config file not found")
	errUnsupportedCommandEnvValue    = errors.New("unsupported command env value")
	errUnsupportedCommandEnvValueKey = errors.New("unsupported command env value key")
)

// osGetwd wraps os.Getwd, allowing tests to simulate CWD errors.
var osGetwd = os.Getwd

// resetMergedConfigFiles registers a fresh, empty file tracker for v. Call at
// the start of LoadConfig, immediately after v is created.
//
// Backed by the mutex-guarded mergedFilesReg registry (global_viper.go),
// keyed by v's identity: LoadConfig can run concurrently across
// DAG-scheduler worker goroutines (pkg/scheduler), one call per graph node,
// so tracked files can no longer live in a single shared slice or tracker --
// each call's v gets its own.
func resetMergedConfigFiles(v *viper.Viper) {
	mergedFilesReg.start(v)
}

// trackMergedConfigFile records a config file path, merged while loading v,
// for case-sensitive key extraction.
func trackMergedConfigFile(v *viper.Viper, path string) {
	content, err := os.ReadFile(path)
	if err != nil {
		log.Trace("Skipping source tracking for unreadable file", "file", path, "error", err)
		return
	}
	mergedFilesReg.track(v, path, content)
}

// LoadedConfigFiles returns the physical config files merged during the most
// recently completed LoadConfig call. Embedded defaults and runtime/env
// overrides are not included.
//
// Only meaningful for callers that run a single LoadConfig call and read the
// result immediately afterward (e.g. `atmos config list`) -- it is not safe
// to correlate with a specific concurrent LoadConfig call. Concurrent callers
// needing a specific call's files should use collectConfigSourcesForCasePreservation(v, ...).
func LoadedConfigFiles() []string {
	return lastLoadedFiles.get()
}

const (
	profileKey       = "profile"
	commaDelimiter   = ","
	profileDelimiter = commaDelimiter
	// AtmosCliConfigPathEnvVar is the environment variable name for CLI config path.
	AtmosCliConfigPathEnvVar = projectroot.CliConfigPathEnvVar
	// CwdKey is the log key for current working directory.
	cwdKey = "cwd"
)

// ParseProfilesFromOsArgs parses --profile flags from os.Args.
// This is used both as a fallback for commands with DisableFlagParsing=true (terraform, helmfile, packer)
// and for early profile extraction before Cobra parses flags (same pattern as --chdir).
func ParseProfilesFromOsArgs(args []string) []string {
	profiles := osargs.ParseStringSlice(args, profileKey)
	if len(profiles) == 0 {
		return nil
	}

	// Post-process: trim whitespace and filter empty values (maintains compatibility with manual parsing).
	result := make([]string, 0, len(profiles))
	for _, profile := range profiles {
		trimmed := strings.TrimSpace(profile)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}

	if len(result) == 0 {
		return nil
	}
	return result
}

// FixViperEnvStringSliceQuirk handles Viper's quirky environment variable parsing for
// StringSlice flags in general -- not just --profile/ATMOS_PROFILE, which is where this was
// first found and fixed. Viper does NOT parse comma-separated environment variables correctly:
//   - "dev,staging,prod" → []string{"dev,staging,prod"} (single element, NOT split)
//   - "dev staging prod" → []string{"dev", "staging", "prod"} (splits on whitespace)
//   - " dev , staging " → []string{"dev", ",", "staging"} (splits on whitespace, keeps commas!)
//
// Callers should apply this only to values actually sourced from an environment variable (e.g.
// after confirming via os.LookupEnv) -- CLI-flag-sourced values are already parsed correctly by
// pflag/Cobra and must not be re-split.
func FixViperEnvStringSliceQuirk(profiles []string) []string {
	var parsed []string

	for _, p := range profiles {
		trimmed := strings.TrimSpace(p)
		// Skip empty strings and standalone commas (from Viper's whitespace split).
		if trimmed == "" || trimmed == "," {
			continue
		}

		// If this element contains commas, split it further.
		if strings.Contains(trimmed, ",") {
			for _, part := range strings.Split(trimmed, ",") {
				if partTrimmed := strings.TrimSpace(part); partTrimmed != "" {
					parsed = append(parsed, partTrimmed)
				}
			}
		} else {
			// No commas, use as-is.
			parsed = append(parsed, trimmed)
		}
	}

	return parsed
}

// ParseProfilesFromEnvString parses comma-separated profiles from an environment variable value.
// Trims whitespace and filters empty entries.
func ParseProfilesFromEnvString(envValue string) []string {
	var result []string
	for _, v := range strings.Split(envValue, profileDelimiter) {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// ConfigSelection holds the config-selection flags parsed early from os.Args
// before Cobra is initialized (same pattern as profile early-parsing).
// The parsing lives in projectroot so policy discovery shares it.
type ConfigSelection = projectroot.ConfigSelection

// ParseConfigSelectionFromOsArgs parses --base-path, --config, and --config-path
// flags from os.Args. This is used for early extraction before Cobra parses
// flags, so that InitCliConfig receives the correct config location.
func ParseConfigSelectionFromOsArgs(args []string) ConfigSelection {
	return projectroot.ParseConfigSelectionFromOsArgs(args)
}

// ConfigSelectionFromEnv reads config-selection values from environment variables
// as fallbacks when not provided via CLI flags.
func ConfigSelectionFromEnv() ConfigSelection {
	return projectroot.ConfigSelectionFromEnv()
}

// EarlyConfigAndStacksInfoFromArgs builds the initial config-selection values
// before Cobra and Viper have parsed global flags. It is used by cmd/root.go
// before the first InitCliConfig call so custom commands and aliases are loaded
// from the selected config location.
func EarlyConfigAndStacksInfoFromArgs(args []string) schema.ConfigAndStacksInfo {
	profilesFromArg := ParseProfilesFromOsArgs(args)
	if len(profilesFromArg) == 0 {
		//nolint:forbidigo // Must use os.Getenv: profile is processed before Viper configuration loads.
		if envProfiles := os.Getenv("ATMOS_PROFILE"); envProfiles != "" {
			profilesFromArg = ParseProfilesFromEnvString(envProfiles)
		}
	}

	configSel := ParseConfigSelectionFromOsArgs(args)
	envSel := ConfigSelectionFromEnv()
	configSel.ApplyFallbacks(envSel)

	return schema.ConfigAndStacksInfo{
		ProfilesFromArg:         profilesFromArg,
		AtmosBasePath:           configSel.BasePath,
		AtmosConfigFilesFromArg: configSel.Config,
		AtmosConfigDirsFromArg:  configSel.ConfigPath,
	}
}

// getProfilesFromFallbacks handles fallback profile loading when Viper doesn't have profiles set.
// Returns profiles and source ("flag" or "env") for logging.
func getProfilesFromFallbacks() ([]string, string) {
	// Fallback: For commands with DisableFlagParsing=true, Cobra never parses flags,
	// so Viper won't have flag values. Manually parse os.Args as fallback.
	profiles := ParseProfilesFromOsArgs(os.Args)
	if len(profiles) > 0 {
		return profiles, "flag"
	}

	// Check environment variable directly as final fallback.
	if envProfiles := os.Getenv("ATMOS_PROFILE"); envProfiles != "" { //nolint:forbidigo
		result := ParseProfilesFromEnvString(envProfiles)
		if len(result) > 0 {
			return result, "env"
		}
	}

	return nil, ""
}

// getConfigSelectionFromFlagsOrEnv retrieves --config/--config-path/--base-path selection
// directly from os.Args/env, for use as a LoadConfig fallback when the caller's
// ConfigAndStacksInfo didn't carry a selection.
//
// Mirrors getProfilesFromFlagsOrEnv below. Dozens of call sites across the codebase call
// InitCliConfig with an empty schema.ConfigAndStacksInfo{}, which previously silently
// discarded whatever --config/--config-path/--base-path (or ATMOS_CONFIG/ATMOS_CONFIG_PATH/
// ATMOS_BASE_PATH) selection cmd/root.go correctly parsed once at startup via
// EarlyConfigAndStacksInfoFromArgs -- breaking any internal re-invocation of InitCliConfig
// mid-command (cloudposse/atmos#2868, e.g. `atmos --config <file> terraform plan` falling
// back to plain auto-discovery and failing with "failed to find import").
// ParseConfigSelectionFromOsArgs/ConfigSelectionFromEnv are pure os.Args/os.Getenv parsers
// (unlike the profile fallback, they don't need a global-viper leg first, since --config/
// --config-path/--base-path are never bound through pflag/viper the way --profile is), so
// this is safe to call unconditionally as a fallback -- it's the exact same mechanism
// EarlyConfigAndStacksInfoFromArgs already uses for the one call site that gets this right
// today.
func getConfigSelectionFromFlagsOrEnv() ConfigSelection {
	sel := ParseConfigSelectionFromOsArgs(os.Args)
	sel.ApplyFallbacks(ConfigSelectionFromEnv())
	return sel
}

// getProfilesFromFlagsOrEnv retrieves profiles from --profile flag or ATMOS_PROFILE env var.
// This is a helper function to reduce nesting complexity in LoadConfig.
// Returns profiles and source ("env" or "flag") for logging.
//
// NOTE: This function reads from Viper's global singleton, which has flag values synced
// by syncGlobalFlagsToViper() in cmd/root.go PersistentPreRun before InitCliConfig is called.
//
// IMPORTANT: For commands with DisableFlagParsing=true (terraform, helmfile, packer,
// auth exec), Cobra never parses flags, so we fall back to parseProfilesFromOsArgs()
// to manually parse the --profile flag from os.Args. This ensures profiles work for
// all commands — including the profile-fallback re-exec path, which inserts
// `--profile <picked>` into argv but cannot rely on Cobra to parse it.
//
// We cannot use viper.IsSet(profileKey) to gate this logic: pflag's BindPFlag marks
// the key as "set" even when no value was actually parsed (the default empty slice
// counts as "set"). Instead, we check whether GetStringSlice returns a non-empty
// value and always fall back to os.Args / env var parsing when it does not.
func getProfilesFromFlagsOrEnv() ([]string, string) {
	profiles := GlobalViper().GetStringSlice(profileKey)
	_, envSet := os.LookupEnv("ATMOS_PROFILE")

	// Environment variable path - needs special parsing for Viper quirks.
	if envSet && len(profiles) > 0 {
		parsed := FixViperEnvStringSliceQuirk(profiles)
		if len(parsed) > 0 {
			return parsed, "env"
		}
	}

	// CLI flag path - already parsed correctly by pflag/Cobra (when parsing happened).
	if len(profiles) > 0 && !envSet {
		return profiles, "flag"
	}

	// Viper did not yield a usable value. Fall back to manual os.Args / env parsing,
	// which handles the DisableFlagParsing case (terraform, helmfile, packer, auth exec).
	return getProfilesFromFallbacks()
}

// resolveProfileSelectionSentinel checks profiles for the bare `--profile` interactive-selection
// sentinel (ProfileFlagSelectValue) and, if present, resolves it via the registered
// ProfileSelector (see profile_selector.go). Returns profiles unchanged (nil error) when the
// sentinel is not present, so this is safe to call unconditionally on any non-empty profile list.
//
// Any explicit profile names given alongside the bare flag (e.g. `--profile foo --profile`) are
// passed to the selector as "preselected" so the picker starts with them pre-checked instead of
// nothing checked -- the user typed them explicitly, so they shouldn't have to re-pick them. The
// user's final choice in the form (including deliberately unchecking one) is still what's returned.
//
// On success, the resolved profile list is also written back to the global Viper singleton
// (the same instance getProfilesFromFlagsOrEnv reads from) so any other same-process reader of
// the raw --profile flag/env within this process -- e.g. a later InitCliConfig call passing an
// empty schema.ConfigAndStacksInfo{}, or flags.ParseGlobalFlags/BuildConfigAndStacksInfo -- sees
// the resolved names instead of the sentinel.
func resolveProfileSelectionSentinel(tempConfig *schema.AtmosConfiguration, profiles []string) ([]string, error) {
	defer perf.Track(tempConfig, "config.resolveProfileSelectionSentinel")()

	if !slices.Contains(profiles, ProfileFlagSelectValue) {
		return profiles, nil
	}

	if profileSelector == nil {
		return nil, errUtils.Build(errUtils.ErrProfileSelectionUnavailable).
			WithExplanation("The --profile flag was used without a value, which requests interactive profile selection").
			WithExplanation("No interactive profile picker is registered in this process").
			WithHint("Specify --profile=<name> explicitly instead of using the bare flag").
			WithHint("Run `atmos profile list` to see all available profiles").
			WithExitCode(2).
			Err()
	}

	preselected := make([]string, 0, len(profiles))
	for _, p := range profiles {
		if p != ProfileFlagSelectValue {
			preselected = append(preselected, p)
		}
	}

	resolved, err := profileSelector(tempConfig, preselected)
	if err != nil {
		// Propagate as-is: this may be errUtils.ErrUserAborted (user cancelled the picker),
		// errUtils.ErrInteractiveModeNotAvailable (no TTY/CI), errUtils.ErrNoOptionsAvailable
		// (no profiles discovered), or a discovery error -- all are already well-formed,
		// user-facing errors from the selector implementation.
		return nil, err
	}

	// Write back to the global Viper singleton so other same-process readers of the raw
	// --profile flag/env see the resolved names, not the sentinel, on subsequent reads.
	GlobalViper().Set(profileKey, resolved)

	log.Debug("Interactive profile selection resolved", "preselected", preselected, "resolved", resolved)

	return resolved, nil
}

// LoadConfig loads the Atmos configuration from multiple sources in order of precedence:
// * Embedded atmos.yaml (`atmos/pkg/config/atmos.yaml`)
// * System dir (`/usr/local/etc/atmos` on Linux, `%LOCALAPPDATA%/atmos` on Windows).
// * Home directory (~/.atmos).
// * Current working directory.
// * ENV vars.
// * Command-line arguments.
//
// NOTE: Global flags (like --profile) must be synced to Viper before calling this function.
// This is done by syncGlobalFlagsToViper() in cmd/root.go PersistentPreRun.
func LoadConfig(configAndStacksInfo *schema.ConfigAndStacksInfo) (atmosConfig schema.AtmosConfiguration, loadErr error) {
	v := viper.New()

	// Register a fresh merged-file tracker for this call's v, and publish its
	// final contents to LoadedConfigFiles()'s single-caller cache on return.
	// Deferred immediately so every exit path (error or success) cleans up the
	// registry entry -- see mergedFilesRegistry's doc comment in global_viper.go.
	resetMergedConfigFiles(v)
	defer func() {
		files := mergedFilesReg.finish(v)
		lastLoadedFiles.set(files)
		if loadErr == nil {
			atmosConfig.CLIConfigSources = schema.CLIConfigSources{
				Loaded:        slices.Clone(files),
				SelectedFiles: slices.Clone(configAndStacksInfo.AtmosConfigFilesFromArg),
				SelectedDirs:  slices.Clone(configAndStacksInfo.AtmosConfigDirsFromArg),
			}
		}
	}()

	return readConfig(v, configAndStacksInfo)
}

func readConfig(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo) (schema.AtmosConfiguration, error) {
	var atmosConfig schema.AtmosConfiguration
	v.SetConfigType("yaml")
	v.SetTypeByDefaultValue(true)
	setDefaultConfiguration(v)
	// Load embed atmos.yaml
	if err := loadEmbeddedConfig(v); err != nil {
		return atmosConfig, err
	}
	// Record any runtime base-path override so import resolution anchors dot-prefixed
	// values to the current working directory (runtime source) rather than the config
	// directory. Runtime overrides are otherwise applied after imports are processed.
	if runtimeBasePath := resolveRuntimeBasePath(configAndStacksInfo); runtimeBasePath != "" {
		v.Set(runtimeBasePathOverrideKey, runtimeBasePath)
	}
	applyConfigSelectionFallback(configAndStacksInfo)
	if err := loadSelectedConfig(v, configAndStacksInfo, &atmosConfig); err != nil {
		return atmosConfig, err
	}
	setEnv(v)

	// Promote ATMOS_* variables declared in the base config `env:` section
	// (e.g. via `env: !include .env`) into the process environment BEFORE resolving
	// profiles. This lets a project pin ATMOS_PROFILE (and other ATMOS_* settings) in a
	// `.env` file. It runs before profile resolution so the pinned ATMOS_PROFILE is
	// honored within this same LoadConfig call. Real environment variables always win;
	// an already-set variable is never overwritten.
	promoteAtmosEnvFromConfig(v)

	// Load profiles if specified via --profile flag, ATMOS_PROFILE env var, or
	// the `profiles.default` field in the base atmos.yaml.
	// Profiles are loaded after base config but before final unmarshaling.
	// This allows profiles to override base config settings.
	//
	// Resolution precedence (highest to lowest):
	// 1. --profile flag
	// 2. ATMOS_PROFILE env var
	// 3. profiles.default from the base atmos.yaml (implicit default)
	//
	// Note: Global flags are bound to viper.GetViper() (global singleton), not the local viper instance.
	// The `profiles.default` field is read from the LOCAL viper `v`, which has the base
	// atmos.yaml loaded at this point. A default profile's own `profiles.default` is
	// ignored to avoid cycles and surprise (see PRD: interactive-profile-suggestion).
	applyProfileSelectionFallback(v, configAndStacksInfo)

	if err := loadSelectedProfiles(v, configAndStacksInfo, &atmosConfig); err != nil {
		return atmosConfig, err
	}

	// ATMOS_AI_SEND_CONTEXT is applied after profiles, because a profile with imports writes its
	// settings with v.Set and would otherwise replace the environment override, and after env
	// promotion, so a value declared in the config's env section applies too.
	setAISendContextEnv(v)

	// Apply the edition pin (if any) as a rollback overlay on the defaults layer.
	// This must run after every config source has merged (so the `edition:` key is
	// visible) and before the final unmarshal; SetDefault never beats user-set values.
	if err := applyEditionDefaults(v); err != nil {
		return atmosConfig, fmt.Errorf("apply edition defaults: %w", err)
	}

	// Viper's SetTypeByDefaultValue coerces any non-boolean logs.color to false during
	// the unmarshal below, so reject it first while the raw value is still visible.
	if err := validateLogsColorConfig(v); err != nil {
		return atmosConfig, err
	}

	// https://gist.github.com/chazcheadle/45bf85b793dea2b71bd05ebaa3c28644
	// https://sagikazarmark.hu/blog/decoding-custom-formats-with-viper/
	err := v.Unmarshal(&atmosConfig, atmosDecodeHook(v))
	if err != nil {
		return atmosConfig, err
	}
	recordUnknownTerraformSections(v, &atmosConfig)

	if atmosConfig.Settings.Functions.Exec.Concurrency() < 1 {
		return atmosConfig, fmt.Errorf("%w: settings.functions.exec.max_concurrency must be at least 1", errUtils.ErrInvalidConfig)
	}

	atmosConfig.ActiveProfiles = append([]string{}, configAndStacksInfo.ProfilesFromArg...)

	if err := validateLoadedConfig(v, &atmosConfig); err != nil {
		return atmosConfig, err
	}

	if err := finalizeLoadedConfig(v, &atmosConfig); err != nil {
		return atmosConfig, err
	}

	return atmosConfig, nil
}

func finalizeLoadedConfig(v *viper.Viper, atmosConfig *schema.AtmosConfiguration) error {
	extractEnvMapsFromViper(v, atmosConfig)

	// Fix auth.identities after Viper unmarshal.
	// Viper treats dots in map keys as nested paths, which breaks identity names like "product.usa".
	// We need to re-parse identities directly from YAML to preserve dots in keys.
	if err := fixAuthIdentities(v, atmosConfig); err != nil {
		return err
	}
	if err := resolveScaffoldConfig(v, atmosConfig); err != nil {
		return err
	}
	// Rebuild artifacts from the retained sources: Viper lowercases keys and forgets which
	// file declared options.path once imports are merged.
	if err := resolveArtifactsConfig(v, atmosConfig); err != nil {
		return err
	}

	// Post-process to preserve case-sensitive map keys.
	// Viper lowercases all YAML map keys, but we need to preserve original case
	// for identity names and environment variables.
	preserveCaseSensitiveMaps(v, atmosConfig)
	restoreCaseSensitiveEnvMaps(atmosConfig)
	restoreCaseSensitiveCommandEnvMaps(atmosConfig)

	// Apply git root discovery for default base path.
	// This enables running Atmos from any subdirectory, similar to Git.
	if err := applyGitRootBasePath(atmosConfig); err != nil {
		log.Debug("Failed to apply git root base path", "error", err)
		// Don't fail config loading if this step fails, just log it.
	}

	// Sync profiles.base_path from the loaded atmos.yaml into the global viper.
	// LoadConfig uses a local viper instance, so values read from atmos.yaml
	// are not automatically reachable via viper.GetViper(). The auth profile
	// fallback (pkg/auth/profile_fallback.go) reads profiles.base_path from
	// the global viper when searching for candidate profiles; without this
	// sync, custom profile locations configured in atmos.yaml are invisible
	// to the fallback and no candidates are found.
	//
	// NOTE: viper.Set() writes to viper's override layer, which sits ABOVE
	// any future BindPFlag/BindEnv bindings on the same key. There is no
	// such binding today, but if a `--profiles-base-path` flag (or
	// equivalent env binding) is ever added, this sync will silently shadow
	// it. Either drop this sync at that point or guard with IsSet().
	if atmosConfig.Profiles.BasePath != "" {
		GlobalViper().Set("profiles.base_path", atmosConfig.Profiles.BasePath)
	}

	// Sync vendor.update.* and vendor.ci.* from the loaded atmos.yaml into the global viper for
	// the same reason as the profiles.base_path sync above: cmd/vendor's Component Updater code
	// (cmd/vendor/update.go, cmd/vendor/component_updater.go, pkg/vendoring/updater) reads these
	// as plain dotted viper.GetViper() keys, since none of them have a corresponding CLI flag to
	// bind through pkg/flags. Without this sync, every atmos.yaml-only setting here (update
	// groups, execution/batching mode, PR title/body/labels/draft/reviewers/assignees, summary
	// enablement) is silently ignored and the command always falls back to its hardcoded
	// defaults, regardless of what atmos.yaml declares.
	bridgeVendorUpdaterConfig(atmosConfig)

	// Bridge the first-class `container.runtime.auto_start` YAML setting to the env
	// var that container runtime detection reads (pkg/container). PromoteAtmosEnv
	// respects precedence: an explicitly-set ATMOS_CONTAINER_RUNTIME_AUTO_START
	// always wins over config and is never overwritten.
	if atmosConfig.Container.Runtime.AutoStart {
		envpkg.PromoteAtmosEnv(map[string]string{"ATMOS_CONTAINER_RUNTIME_AUTO_START": "true"})
	}

	return nil
}

func validateLoadedConfig(v *viper.Viper, atmosConfig *schema.AtmosConfiguration) error {
	if v.IsSet("toolchain.download_idle_timeout") && atmosConfig.Toolchain.DownloadIdleTimeout <= 0 {
		return fmt.Errorf("%w: toolchain.download_idle_timeout (ATMOS_TOOLCHAIN_DOWNLOAD_IDLE_TIMEOUT) must be positive", errUtils.ErrInvalidDuration)
	}

	if err := applyPluginPolicy(v, atmosConfig); err != nil {
		return err
	}

	if err := validateSkillSources(atmosConfig); err != nil {
		return err
	}

	if err := validateKubernetesProvider(atmosConfig.Components.Kubernetes.Provider); err != nil {
		return err
	}

	// Validate components.terraform.flags against its raw viper map, not the just-unmarshalled
	// atmosConfig.Components.Terraform.Flags: the typed TerraformFlags decode above silently
	// drops any unrecognized key (e.g. a typo like `lock_timout`), so a global-level typo would
	// otherwise never surface. Stack-level and component-level `flags:` typos are already caught
	// later, once a component is resolved, by validateFlagsKeys in
	// internal/exec/terraform_execute_helpers_args.go — this is the equivalent check for the
	// fleet-wide default.
	if err := schema.ValidateTerraformFlagsKeys(v.GetStringMap("components.terraform.flags")); err != nil {
		return fmt.Errorf("atmos.yaml components.terraform.flags: %w", err)
	}
	if err := atmosConfig.CI.Comments.Validate(); err != nil {
		return errUtils.Build(err).
			WithHint("Set `ci.comments.behavior` to `create`, `update`, or `upsert`, or remove it to use the default (`upsert`).").
			Err()
	}
	if err := atmosConfig.Components.Terraform.PlanDiff.Validate(); err != nil {
		return errUtils.Build(err).
			WithHint("Each entry names one top-level attribute on every resource of a type, such as `aws_db_instance.latest_restorable_time`; resource addresses, module paths, and wildcards are not supported.").
			Err()
	}

	return nil
}

// supportedKubernetesProviders lists the values components.kubernetes.provider accepts.
// An empty value means the runtime default (kubectl).
var supportedKubernetesProviders = []string{"", "kubectl", "kustomize"}

// validateKubernetesProvider rejects an unsupported components.kubernetes.provider when
// atmos.yaml is loaded, instead of failing later on the first Kubernetes command.
func validateKubernetesProvider(provider string) error {
	if slices.Contains(supportedKubernetesProviders, provider) {
		return nil
	}
	return errUtils.Build(fmt.Errorf("%w: %q", errUtils.ErrInvalidKubernetesProvider, provider)).
		WithHint("Set `components.kubernetes.provider` in atmos.yaml to `kubectl` or `kustomize`.").
		Err()
}

func applyConfigSelectionFallback(configAndStacksInfo *schema.ConfigAndStacksInfo) {
	// Fall back to --config/--config-path/--base-path parsed directly from os.Args/env when
	// the caller passed a ConfigAndStacksInfo that didn't carry a selection at all. This
	// mirrors the profile fallback below (getProfilesFromFlagsOrEnv) and fixes
	// cloudposse/atmos#2868: many internal call sites across the codebase call
	// InitCliConfig(schema.ConfigAndStacksInfo{}, ...) with an empty struct, which otherwise
	// silently drops a --config/--config-path/--base-path selection that a prior, correctly-
	// populated InitCliConfig call in the same process already honored.
	if len(configAndStacksInfo.AtmosConfigFilesFromArg) == 0 &&
		len(configAndStacksInfo.AtmosConfigDirsFromArg) == 0 &&
		configAndStacksInfo.AtmosBasePath == "" {
		if sel := getConfigSelectionFromFlagsOrEnv(); len(sel.Config) > 0 || len(sel.ConfigPath) > 0 || sel.BasePath != "" {
			configAndStacksInfo.AtmosConfigFilesFromArg = sel.Config
			configAndStacksInfo.AtmosConfigDirsFromArg = sel.ConfigPath
			configAndStacksInfo.AtmosBasePath = sel.BasePath
			log.Debug("Config selection loaded from os.Args/env fallback",
				"config", sel.Config, "config_path", sel.ConfigPath, "base_path", sel.BasePath)
		}
	}
}

func loadSelectedConfig(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) error {
	// Whether config was selected via --config/--config-path: merge it and fall through into
	// the same profile-loading/edition/final-unmarshal tail every other config source uses
	// below, instead of returning immediately (see mergeConfigFromCLIArgs' doc comment).
	if len(configAndStacksInfo.AtmosConfigFilesFromArg) > 0 || len(configAndStacksInfo.AtmosConfigDirsFromArg) > 0 {
		configPaths, dirs, err := mergeConfigFromCLIArgs(v, configAndStacksInfo)
		if err != nil {
			return err
		}
		atmosConfig.CliConfigPath = connectPaths(configPaths)
		atmosConfig.BasePathConfigDir = dirs.basePath
		atmosConfig.ProfilesBasePathConfigDir = dirs.profilesBasePath
		return nil
	}
	return loadConventionalConfig(v, configAndStacksInfo, atmosConfig)
}

func loadConventionalConfig(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) error {
	// Load configuration from different sources.
	if err := loadConfigSources(v, configAndStacksInfo); err != nil {
		return err
	}
	standaloneLoaded, err := loadMissingConfigDefaults(v)
	if err != nil {
		return err
	}
	atmosConfig.StandaloneFragmentsLoaded = standaloneLoaded
	if v.ConfigFileUsed() != "" {
		// get dir of atmosConfigFilePath
		atmosConfigDir := filepath.Dir(v.ConfigFileUsed())
		atmosConfig.CliConfigPath = atmosConfigDir
		// Set the CLI config path in the atmosConfig struct
		if !filepath.IsAbs(atmosConfig.CliConfigPath) {
			absPath, err := filepath.Abs(atmosConfig.CliConfigPath)
			if err != nil {
				return err
			}
			atmosConfig.CliConfigPath = absPath
		}
	}
	return nil
}

// loadMissingConfigDefaults falls back to the built-in defaults and standalone fragments when no
// config file was found. It reports whether the working directory's fragments were merged.
func loadMissingConfigDefaults(v *viper.Viper) (bool, error) {
	// If no config file is used, fall back to the default CLI config.
	if v.ConfigFileUsed() != "" {
		return false, nil
	}

	log.Debug("'atmos.yaml' CLI config was not found", "paths", "system dir, home dir, current dir, parent dirs, ENV vars")
	log.Debug("Refer to https://atmos.tools/cli/configuration for details on how to configure 'atmos.yaml'")
	log.Debug("Using the default CLI config")

	if err := mergeDefaultConfig(v); err != nil {
		return false, err
	}

	// Load standalone fragments: the Git root's first, then the working directory's when the
	// edition enables it. This keeps custom commands defined in .atmos.d at the repo root
	// working from any subdirectory.
	cwd, err := os.Getwd()
	if err != nil {
		return false, err
	}
	return mergeStandaloneImports(cwd, v)
}

func applyProfileSelectionFallback(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo) {
	if len(configAndStacksInfo.ProfilesFromArg) == 0 {
		profiles, source := getProfilesFromFlagsOrEnv()
		if len(profiles) > 0 {
			configAndStacksInfo.ProfilesFromArg = profiles
			log.Debug("Profiles loaded from CLI "+source, "profiles", profiles)
		} else if defaultProfile := strings.TrimSpace(v.GetString("profiles.default")); defaultProfile != "" {
			configAndStacksInfo.ProfilesFromArg = []string{defaultProfile}
			log.Debug("Profile loaded from profiles.default in atmos.yaml", "profile", defaultProfile)
		}
	}
}

func loadSelectedProfiles(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) error {
	if len(configAndStacksInfo.ProfilesFromArg) == 0 {
		return nil
	}

	// First, do a temporary unmarshal to get CliConfigPath and Profiles config.
	// We need these to discover and load profile directories.
	var tempConfig schema.AtmosConfiguration
	if err := v.Unmarshal(&tempConfig, atmosDecodeHook(v)); err != nil {
		return err
	}

	// Copy the already-computed CLI config directory into tempConfig.
	// This ensures relative profile paths resolve against the actual CLI config directory
	// rather than the current working directory.
	tempConfig.CliConfigPath = atmosConfig.CliConfigPath
	// Same for the directory that declared profiles.base_path (if any), so
	// discoverProfileLocations resolves it against the correct --config file's directory
	// rather than always the first one (cloudposse/atmos#2867).
	tempConfig.ProfilesBasePathConfigDir = atmosConfig.ProfilesBasePathConfigDir

	// Resolve the bare `--profile` interactive-selection sentinel, if present.
	// This runs regardless of whether ProfilesFromArg came from the fallback above or
	// was already populated by the caller (e.g. internal/exec.ProcessCommandLineArgs,
	// cmd/describe_component.go's buildConfigAndStacksInfoFromFlags, or
	// flags.BuildConfigAndStacksInfo), since those callers read the raw --profile flag
	// directly and may hand LoadConfig a ProfilesFromArg that still contains the sentinel.
	resolvedProfiles, err := resolveProfileSelectionSentinel(&tempConfig, configAndStacksInfo.ProfilesFromArg)
	if err != nil {
		return err
	}
	// Normalize before activation so repeated profiles cannot reapply overrides or side effects.
	configAndStacksInfo.ProfilesFromArg = uniqueProfileNames(resolvedProfiles)

	if len(configAndStacksInfo.ProfilesFromArg) > 0 {
		// Load each profile in order (left-to-right precedence).
		if err := loadProfiles(v, configAndStacksInfo.ProfilesFromArg, &tempConfig); err != nil {
			return err
		}

		log.Debug("Profiles loaded successfully",
			"profiles", configAndStacksInfo.ProfilesFromArg,
			"count", len(configAndStacksInfo.ProfilesFromArg))
	}

	return nil
}

func mergeMainImportContext(tempViper *viper.Viper, content []byte) error {
	// Now load the main config temporarily to process explicit imports.
	// We need this because the import paths are defined in the main config.
	importContent, err := importContextYAML(content)
	if err != nil {
		return fmt.Errorf("%w: prepare import context: %w", errUtils.ErrMergeConfiguration, err)
	}
	if err := tempViper.MergeConfig(bytes.NewReader(importContent)); err != nil {
		return fmt.Errorf("%w: merge main config: %w", errUtils.ErrMergeConfiguration, err)
	}

	return nil
}

// bridgeVendorUpdaterConfig mirrors atmosConfig.Vendor.Update and atmosConfig.Vendor.CI into the
// global viper singleton at the exact dotted keys the Component Updater reads (see the call site
// above for why this is needed). Each leaf is set individually -- rather than Set-ing an entire
// struct/map at a parent key -- because viper's dotted-path Get only reliably resolves through
// values it previously stored itself as nested maps, not arbitrary Go structs.
func bridgeVendorUpdaterConfig(atmosConfig *schema.AtmosConfiguration) {
	v := GlobalViper()

	update := atmosConfig.Vendor.Update
	if update.Execution.Mode != "" {
		v.Set("vendor.update.execution.mode", update.Execution.Mode)
	}
	if update.Batching.Mode != "" {
		v.Set("vendor.update.batching.mode", update.Batching.Mode)
	}
	for name, group := range update.Groups {
		prefix := "vendor.update.groups." + name
		v.Set(prefix+".include", group.Include)
		v.Set(prefix+".exclude", group.Exclude)
	}

	bridgeVendorCIConfig(v, atmosConfig)
}

func bridgeVendorCIConfig(v *SafeViper, atmosConfig *schema.AtmosConfiguration) {
	pr := atmosConfig.Vendor.CI.PullRequest
	if pr.Provider != "" {
		v.Set("vendor.ci.pull_request.provider", pr.Provider)
	}
	if pr.BaseBranch != "" {
		v.Set("vendor.ci.pull_request.base_branch", pr.BaseBranch)
	}
	if pr.BranchPrefix != "" {
		v.Set("vendor.ci.pull_request.branch_prefix", pr.BranchPrefix)
	}
	if pr.Title != "" {
		v.Set("vendor.ci.pull_request.title", pr.Title)
	}
	if pr.Body != "" {
		v.Set("vendor.ci.pull_request.body", pr.Body)
	}
	if len(pr.Labels) > 0 {
		v.Set("vendor.ci.pull_request.labels", pr.Labels)
	}
	if pr.Draft {
		v.Set("vendor.ci.pull_request.draft", pr.Draft)
	}
	if len(pr.Reviewers) > 0 {
		v.Set("vendor.ci.pull_request.reviewers", pr.Reviewers)
	}
	if len(pr.Assignees) > 0 {
		v.Set("vendor.ci.pull_request.assignees", pr.Assignees)
	}
	if pr.Organization != "" {
		v.Set("vendor.ci.pull_request.organization", pr.Organization)
	}
	if pr.Project != "" {
		v.Set("vendor.ci.pull_request.project", pr.Project)
	}
	if pr.Repository != "" {
		v.Set("vendor.ci.pull_request.repository", pr.Repository)
	}

	if atmosConfig.Vendor.CI.Summary.Enabled != nil {
		v.Set("vendor.ci.summary.enabled", *atmosConfig.Vendor.CI.Summary.Enabled)
	}
}

func setEnv(v *viper.Viper) {
	// Base path configuration.
	bindEnv(v, "base_path", "ATMOS_BASE_PATH")

	// Terraform plugin cache configuration.
	bindEnv(v, "components.terraform.plugin_cache", "ATMOS_COMPONENTS_TERRAFORM_PLUGIN_CACHE")
	bindEnv(v, "components.terraform.plugin_cache_dir", "ATMOS_COMPONENTS_TERRAFORM_PLUGIN_CACHE_DIR")
	bindEnv(v, "components.terraform.cache.enabled", "ATMOS_COMPONENTS_TERRAFORM_CACHE_ENABLED")
	bindEnv(v, "components.terraform.cache.location", "ATMOS_COMPONENTS_TERRAFORM_CACHE_LOCATION")
	bindEnv(v, "components.terraform.auto_provision_workdir_for_outputs", "ATMOS_COMPONENTS_TERRAFORM_AUTO_PROVISION_WORKDIR_FOR_OUTPUTS")

	bindEnv(v, "settings.github_token", "GITHUB_TOKEN")
	bindEnv(v, "settings.inject_github_token", "ATMOS_INJECT_GITHUB_TOKEN")
	bindEnv(v, "settings.atmos_github_token", "ATMOS_GITHUB_TOKEN")
	bindEnv(v, "settings.atmos_pro_github_token", "ATMOS_PRO_GITHUB_TOKEN")
	bindEnv(v, "settings.github_username", "ATMOS_GITHUB_USERNAME", "GITHUB_ACTOR", "GITHUB_USERNAME")

	bindEnv(v, "settings.bitbucket_token", "BITBUCKET_TOKEN")
	bindEnv(v, "settings.atmos_bitbucket_token", "ATMOS_BITBUCKET_TOKEN")
	bindEnv(v, "settings.inject_bitbucket_token", "ATMOS_INJECT_BITBUCKET_TOKEN")
	bindEnv(v, "settings.bitbucket_username", "BITBUCKET_USERNAME")

	bindEnv(v, "settings.gitlab_token", "GITLAB_TOKEN")
	bindEnv(v, "settings.inject_gitlab_token", "ATMOS_INJECT_GITLAB_TOKEN")
	bindEnv(v, "settings.atmos_gitlab_token", "ATMOS_GITLAB_TOKEN")

	bindEnv(v, "settings.terminal.pager", "ATMOS_PAGER", "PAGER")
	bindEnv(v, "settings.terminal.color", "ATMOS_COLOR", "COLOR")
	bindEnv(v, "settings.terminal.no_color", "ATMOS_NO_COLOR", "NO_COLOR")
	bindEnv(v, "settings.terminal.force_color", "ATMOS_FORCE_COLOR")
	bindEnv(v, "settings.terminal.theme", "ATMOS_THEME", "THEME")
	bindEnv(v, "settings.terminal.speed", "ATMOS_TERMINAL_SPEED")
	bindEnv(v, "settings.terminal.help.filter", "ATMOS_HELP_FILTER")
	bindEnv(v, "settings.terminal.links", "ATMOS_TERMINAL_LINKS")

	bindEnv(v, "settings.metrics.enabled", "ATMOS_SETTINGS_METRICS_ENABLED")

	bindEnv(v, "diagnostics.enabled", "ATMOS_DIAGNOSTICS_ENABLED")
	bindEnv(v, "diagnostics.file", "ATMOS_DIAGNOSTICS_FILE")
	bindEnv(v, "diagnostics.include_output", "ATMOS_DIAGNOSTICS_INCLUDE_OUTPUT")

	// Experimental feature handling
	bindEnv(v, "settings.experimental", "ATMOS_EXPERIMENTAL")

	// Edition pin (date anchor for defaults; see pkg/edition).
	bindEnv(v, "edition", "ATMOS_EDITION")

	// Describe command defaults.
	bindEnv(v, "describe.provenance", "ATMOS_DESCRIBE_PROVENANCE")
	bindEnv(v, "describe.component.filter", "ATMOS_DESCRIBE_COMPONENT_FILTER")

	setServiceEnv(v)
}

func setServiceEnv(v *viper.Viper) {
	// Atmos Pro settings
	bindEnv(v, "settings.pro.enabled", "ATMOS_PRO_ENABLED")
	bindEnv(v, "settings.pro.errors.enabled", "ATMOS_PRO_ERRORS_ENABLED")
	bindEnv(v, "settings.pro.base_url", AtmosProBaseUrlEnvVarName)
	bindEnv(v, "settings.pro.endpoint", AtmosProEndpointEnvVarName)
	bindEnv(v, "settings.pro.token", AtmosProTokenEnvVarName)
	bindEnv(v, "settings.pro.workspace_id", AtmosProWorkspaceIDEnvVarName)
	bindEnv(v, "settings.pro.exec.sync_timeout", AtmosProExecSyncTimeoutEnvVarName)
	bindEnv(v, "settings.pro.github_run_id", "GITHUB_RUN_ID")
	bindEnv(v, "settings.pro.atmos_pro_run_id", AtmosProRunIDEnvVarName)

	// GitHub Actions CI context for Atmos Pro.
	bindEnv(v, "settings.pro.github_head_ref", "GITHUB_HEAD_REF")

	// GitHub OIDC for Atmos Pro.
	bindEnv(v, "settings.pro.github_oidc.request_url", "ACTIONS_ID_TOKEN_REQUEST_URL")
	bindEnv(v, "settings.pro.github_oidc.request_token", "ACTIONS_ID_TOKEN_REQUEST_TOKEN")

	// Telemetry settings
	bindEnv(v, "settings.telemetry.enabled", "ATMOS_TELEMETRY_ENABLED")
	bindEnv(v, "settings.telemetry.token", "ATMOS_TELEMETRY_TOKEN")
	bindEnv(v, "settings.telemetry.endpoint", "ATMOS_TELEMETRY_ENDPOINT")
	bindEnv(v, "settings.telemetry.logging", "ATMOS_TELEMETRY_LOGGING")

	// Toolchain path overrides apply before automatic dependencies and version bootstrap.
	// Bind both manifest names so a configured alias cannot defeat the environment override.
	bindEnv(v, "toolchain.file_path", "ATMOS_TOOLCHAIN_FILE_PATH")
	bindEnv(v, "toolchain.versions_file", "ATMOS_TOOLCHAIN_FILE_PATH")
	bindEnv(v, "toolchain.install_path", "ATMOS_TOOLCHAIN_INSTALL_PATH")
	bindEnv(v, "toolchain.download_idle_timeout", "ATMOS_TOOLCHAIN_DOWNLOAD_IDLE_TIMEOUT")

	// Frozen toolchain installs apply to explicit installs and automatic dependencies.
	bindEnv(v, "toolchain.frozen_lock_file", "ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE")

	// Automatic install policy (never, declared, auto, always).
	bindEnv(v, "toolchain.install", "ATMOS_TOOLCHAIN_INSTALL")

	// CI cache settings (env overrides for schema fields with no CLI flag).
	bindEnv(v, "ci.cache.enabled", "ATMOS_CI_CACHE_ENABLED")
	bindEnv(v, "ci.cache.auto", "ATMOS_CI_CACHE_AUTO")

	// CI log-group settings (env override for the schema field with no CLI flag).
	bindEnv(v, "ci.groups.mode", "ATMOS_CI_GROUPS_MODE")

	// Fork safety gate opt-out. The same variable also releases the `atmos git clone` gate (cmd/git/flags.go),
	// so one setting releases both the clone gate and the reporter's posting gate.
	bindEnv(v, "ci.allow_unsafe_fork_execution", "ATMOS_ALLOW_UNSAFE_FORK_EXECUTION")

	// AI stack context opt-in (ATMOS_AI_SEND_CONTEXT) is applied in LoadConfig after profiles are
	// loaded, by setAISendContextEnv, not bound here.

	// Cast recording dimensions (env override for recording pipelines, e.g. docs screengrabs).
	bindEnv(v, "cast.recording.width", "ATMOS_CAST_RECORDING_WIDTH")
	bindEnv(v, "cast.recording.height", "ATMOS_CAST_RECORDING_HEIGHT")

	// Session-mode cast shell initialization default (clean, user, or an rc file path). Empty means clean.
	bindEnv(v, "cast.session.shell_init", "ATMOS_CAST_SESSION_SHELL_INIT")

	// Profiler settings
	bindEnv(v, "profiler.enabled", "ATMOS_PROFILER_ENABLED")
	bindEnv(v, "profiler.host", "ATMOS_PROFILER_HOST")
	bindEnv(v, "profiler.port", "ATMOS_PROFILER_PORT")
	bindEnv(v, "profiler.file", "ATMOS_PROFILE_FILE")
	bindEnv(v, "profiler.profile_type", "ATMOS_PROFILE_TYPE")
}

func bindEnv(v *viper.Viper, key ...string) {
	if err := v.BindEnv(key...); err != nil {
		errUtils.CheckErrorPrintAndExit(err, "", "")
	}
}

// setDefaultConfiguration set default configuration for the viper instance.
//
// EDITIONS CONTRACT: this function always states the CURRENT defaults. Changing
// any value here changes behavior for every user on upgrade, so it requires a
// dated journal entry in pkg/edition/journal.go in the same PR (the snapshot
// test in default_snapshot_test.go enforces this). Adding a NEW key needs no
// journal entry — only regenerate the snapshot. Projects pinned to an earlier
// edition get pre-change values re-applied by applyEditionDefaults.
func setDefaultConfiguration(v *viper.Viper) {
	v.SetDefault("init.repository", schema.DefaultInitRepository)
	v.SetDefault("init.ref", "")
	v.SetDefault("init.git", true)
	v.SetDefault("init.depth", 1)
	v.SetDefault("vendor.max_concurrency", 4)
	// Minimal CLI configs used to leave these unset (false). Earlier editions
	// preserve that behavior; explicit configuration always takes precedence.
	v.SetDefault("templates.settings.enabled", true)
	v.SetDefault("templates.settings.sprig.enabled", true)
	v.SetDefault("templates.settings.gomplate.enabled", true)
	// Start or initialize the Podman machine when it is selected and not running.
	// Docker remains preferred whenever it is already available.
	v.SetDefault("container.runtime.auto_start", true)

	// EKS is opt-in since PR #1903 (journaled in pkg/edition; previously this
	// SetDefault contradicted defaultCliConfig and kept the old behavior alive).
	v.SetDefault("components.helmfile.use_eks", false)
	// Component directories default to components/<type> when atmos.yaml omits base_path
	// (journaled in pkg/edition). Earlier editions keep an unset base_path, which resolves
	// component directories at the project root.
	v.SetDefault("components.helmfile.base_path", "components/helmfile")
	v.SetDefault("components.helm.base_path", "components/helm")
	v.SetDefault("components.kubernetes.base_path", "components/kubernetes")
	v.SetDefault("components.terraform.append_user_agent",
		fmt.Sprintf("Atmos/%s (Cloud Posse; +https://atmos.tools)", version.Version))
	// Plugin cache enabled by default for zero-config performance.
	v.SetDefault("components.terraform.plugin_cache", true)
	v.SetDefault("components.terraform.auto_provision_workdir_for_outputs", true)
	// Pre-existing bug fix, not a behavior change: init_run_reconfigure's documented/intended
	// default has always been true (see defaultCliConfig in pkg/config/default.go), but this key
	// was never set here at all, so any project WITH an atmos.yaml (the vast majority of real
	// usage -- defaultCliConfig, layer (c), only applies when no atmos.yaml exists) silently got
	// Go's zero value (false) instead, via EffectiveInitReconfigure's legacy fallback. No journal
	// entry: the intended default never changed, layer (a) was just missing it -- same class of
	// layer-disagreement bug as the historical logs.level/pager/use_eks cases documented in
	// docs/prd/editions.md.
	v.SetDefault("components.terraform.init_run_reconfigure", true)
	// terraform init only runs when something that affects it changed, since 2026-09-12
	// (journaled in pkg/edition; previously always, since init.mode didn't exist). A project
	// pinned to an edition before that date gets "always" restored by applyEditionDefaults --
	// byte-for-byte the prior unconditional behavior, no explicit init.mode: always needed.
	v.SetDefault("components.terraform.init.mode", "auto")
	// -upgrade is added automatically once Terraform/OpenTofu reports one is required, since
	// 2026-09-12 (journaled in pkg/edition; previously never, since Atmos had no way to pass
	// -upgrade automatically before this setting existed). A project pinned to an edition before
	// that date gets "never" restored by applyEditionDefaults.
	v.SetDefault("components.terraform.init.upgrade", "auto")
	// With --use-mocks, Terraform state/output lookups use real state when it exists and fall
	// back to component mocks only on a recoverable miss, since 2026-10-01 (journaled in
	// pkg/edition; previously always, since mocks short-circuited every lookup and real state
	// was never read). A project pinned to an edition before that date gets "always" restored
	// by applyEditionDefaults -- byte-for-byte the prior hermetic behavior.
	v.SetDefault("components.terraform.mocks.mode", "fallback")
	// components.terraform.init.reconfigure is deliberately NOT given a Viper default here,
	// unlike init.mode/init.upgrade above. EffectiveInitReconfigure's legacy fallback
	// (deprecated init_run_reconfigure) depends on t.Init.Reconfigure being genuinely empty
	// when the user hasn't set it explicitly; a blanket SetDefault here would make it always
	// non-empty via Viper's defaults layer, permanently short-circuiting that fallback and
	// silently breaking init_run_reconfigure: false's "never" mapping for any project that set
	// it. See docs/prd/editions.md's Roadmap for why this one is a documented KindBehavior gap
	// (a reinterpretation of an existing value, not a gate-able default) instead of a KindValue
	// entry like its siblings.

	// Token injection defaults for all supported Git hosting providers.
	v.SetDefault("settings.inject_github_token", true)
	v.SetDefault("settings.inject_bitbucket_token", true)
	v.SetDefault("settings.inject_gitlab_token", true)

	setRuntimeDefaults(v)
}

func setRuntimeDefaults(v *viper.Viper) {
	// Both logging defaults are journaled in pkg/edition (stderr since PR #1050,
	// Warning since PR #1430). The embedded atmos.yaml must never set them — it
	// would shadow these values and break edition rollback (test-enforced).
	v.SetDefault("logs.file", "/dev/stderr")
	v.SetDefault("logs.level", "Warning")
	v.SetDefault("logs.color", true)
	v.SetDefault("diagnostics.enabled", false)
	v.SetDefault("diagnostics.file", "")
	v.SetDefault("diagnostics.include_output", false)

	v.SetDefault("settings.functions.exec.max_concurrency", 1)
	v.SetDefault("settings.terminal.color", true)
	v.SetDefault("settings.terminal.no_color", false)
	v.SetDefault("settings.terminal.pager", "false") // String value to match the field type
	v.SetDefault("settings.terminal.speed", 0.0)
	v.SetDefault("settings.terminal.mask.enabled", true)
	// Warn once per feature every 24 hours; earlier editions restore warn.
	v.SetDefault("settings.experimental", "warn-daily")
	// Provenance annotations in `describe component` output, on by default (journaled in pkg/edition).
	v.SetDefault("describe.provenance", true)
	// Scope of `describe component` output: the stack-manifest ("schema") sections
	// by default rather than every computed internal field (journaled in pkg/edition).
	v.SetDefault("describe.component.filter", "schema")
	// Focused bare `--help` output (no GLOBAL FLAGS section), on by default (journaled in pkg/edition).
	v.SetDefault("settings.terminal.help.filter", true)
	// Graceful degradation for unresolved YAML functions in list/describe commands
	// (journaled in pkg/edition; previously any unresolved value aborted the command).
	v.SetDefault("list.error_mode", "warn")
	v.SetDefault("describe.error_mode", "warn")
	// Metadata inheritance from base components (journaled in pkg/edition; previously
	// metadata was per-component only).
	v.SetDefault("stacks.inherit.metadata", true)
	// Note: force_color is ENV-only (ATMOS_FORCE_COLOR), no config default
	v.SetDefault("cast.recording.width", 120)
	v.SetDefault("cast.recording.height", 36)
	v.SetDefault("docs.generate.readme.output", "./README.md")

	// Toolchain lockfile is written by default for reproducible installs across
	// platforms and CI (journaled in pkg/edition; previously opt-in via
	// use_lock_file: true).
	v.SetDefault("toolchain.use_lock_file", true)

	// Component runs install their own executable pinned in .tool-versions and use other
	// already-installed listed tools, since 2026-10-09 (journaled in pkg/edition; previously
	// only explicit dependencies were installed, since toolchain.install didn't exist). A
	// project pinned to an edition before that date gets "declared" restored by
	// applyEditionDefaults. defaultCliConfig deliberately omits the field so a pin is never
	// shadowed by the config layer.
	v.SetDefault("toolchain.install", "auto")

	// Atmos Pro defaults
	v.SetDefault("settings.pro.base_url", AtmosProDefaultBaseUrl)
	v.SetDefault("settings.pro.endpoint", AtmosProDefaultEndpoint)

	// Toolchain lockfile enabled by default — reproducible builds are the whole point.
	// Users who want the old "re-resolve every time" behavior set use_lock_file: false
	// or pass `--no-lockfile` on the CLI.
	v.SetDefault("toolchain.use_lock_file", true)
}

// loadConfigSources loads configuration from multiple sources in priority order,
// delegating reading configs from each source and returning early if any step fails.
//
// Config loading order (lowest to highest priority, later wins):
//  1. System dir (/usr/local/etc/atmos) - lowest priority
//  2. Home dir (~/.atmos)
//  3. Parent directory search (fallback for unusual structures)
//  4. Git root (repo-root/atmos.yaml)
//  5. CWD only (./atmos.yaml, NO parent search)
//  6. Env var (ATMOS_CLI_CONFIG_PATH) - overrides discovery
//  7. CLI arg (--config-path) - highest priority
//
// Note: Viper merges configs, so later sources override earlier ones.
func loadConfigSources(v *viper.Viper, configAndStacksInfo *schema.ConfigAndStacksInfo) error {
	// Load in order from lowest to highest priority (Viper merges, later wins).

	// 1. System dir (lowest priority).
	if err := readSystemConfig(v); err != nil {
		return err
	}

	// 2. Home dir.
	if err := readHomeConfig(v); err != nil {
		return err
	}

	// 3. Parent directory search (fallback).
	if err := readParentDirConfig(v); err != nil {
		return err
	}

	// 4. Git root.
	if err := readGitRootConfig(v); err != nil {
		return err
	}

	// 5. CWD only.
	if err := readWorkDirConfigOnly(v); err != nil {
		return err
	}

	// 6. Env var (ATMOS_CLI_CONFIG_PATH) - overrides discovery.
	if err := readEnvAmosConfigPath(v); err != nil {
		return err
	}

	// 7. CLI arg (highest priority).
	return readAtmosConfigCli(v, configAndStacksInfo.AtmosCliConfigPath)
}

// readSystemConfig load config from system dir.
func readSystemConfig(v *viper.Viper) error {
	configFilePath := systemConfigDir()

	if len(configFilePath) > 0 {
		log.Trace("Checking for atmos.yaml in system config", "path", configFilePath)
		err := mergeConfig(v, configFilePath, CliConfigFileName, false)
		var configNotFoundErr viper.ConfigFileNotFoundError
		if errors.As(err, &configNotFoundErr) {
			return nil
		}
		return err
	}
	return nil
}

// readHomeConfig load config from user's HOME dir.
func readHomeConfig(v *viper.Viper) error {
	return readHomeConfigWithProvider(v, defaultHomeDirProvider)
}

// readHomeConfigWithProvider loads config from user's HOME dir using a HomeDirProvider.
func readHomeConfigWithProvider(v *viper.Viper, homeProvider filesystem.HomeDirProvider) error {
	configFilePath, err := homeConfigDir(homeProvider)
	if err != nil {
		return err
	}
	log.Trace("Checking for atmos.yaml in home directory", "path", configFilePath)
	err = mergeConfig(v, configFilePath, CliConfigFileName, true)
	if err != nil {
		var configNotFoundErr viper.ConfigFileNotFoundError
		if errors.As(err, &configNotFoundErr) {
			return nil
		}
		return err
	}

	return nil
}

// readWorkDirConfigOnly tries to load atmos.yaml from CWD only (no parent search).
func readWorkDirConfigOnly(v *viper.Viper) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}

	// First try the current directory.
	log.Trace("Checking for atmos.yaml in working directory", "path", wd)
	err = mergeConfig(v, wd, CliConfigFileName, true)
	if err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if errors.As(err, &configFileNotFoundError) {
			return nil
		}
		return err
	}
	log.Trace("Found atmos.yaml in current directory", "path", wd)
	return nil
}

// readGitRootConfig tries to load atmos.yaml from the git repository root.
// This is a fallback search - it only runs when CWD does NOT have local Atmos config.
func readGitRootConfig(v *viper.Viper) error {
	gitRoot, err := gitRootConfigSearchDir("")
	if err != nil {
		return err
	}
	if gitRoot == "" {
		return nil
	}

	err = mergeConfig(v, gitRoot, CliConfigFileName, true)
	if err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if errors.As(err, &configFileNotFoundError) {
			return nil
		}
		return err
	}
	log.Trace("Found atmos.yaml at git root", "path", gitRoot)
	return nil
}

// readParentDirConfig searches parent directories for atmos.yaml (fallback).
// This is a fallback search - it only runs when CWD does NOT have local Atmos config.
func readParentDirConfig(v *viper.Viper) error {
	// If ATMOS_CLI_CONFIG_PATH is set, don't search parent directories.
	// This allows tests and users to explicitly control config discovery.
	if envConfigPath() != "" {
		return nil
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}

	// Search parent directories for atmos.yaml (skipped when CWD has local config).
	configDir := parentConfigSearchDir(wd)
	if configDir == "" {
		return nil
	}

	// Found config in a parent directory, merge it.
	err = mergeConfig(v, configDir, CliConfigFileName, true)
	if err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if errors.As(err, &configFileNotFoundError) {
			return nil
		}
		return err
	}

	log.Trace("Found atmos.yaml in parent directory", "path", configDir)
	return nil
}

// Deprecated: readWorkDirConfig is kept for backward compatibility.
// Use readWorkDirConfigOnly, readGitRootConfig, and readParentDirConfig instead.
func readWorkDirConfig(v *viper.Viper) error {
	if err := readWorkDirConfigOnly(v); err != nil {
		return err
	}
	if err := readGitRootConfig(v); err != nil {
		return err
	}
	return readParentDirConfig(v)
}

// findAtmosConfigInParentDirs searches for atmos.yaml in parent directories.
// It walks up the directory tree from the given starting directory until
// it finds an atmos.yaml file or reaches the filesystem root.
// Returns the directory containing atmos.yaml, or empty string if not found.
func findAtmosConfigInParentDirs(startDir string) string {
	return projectroot.FindConfigInParentDirs(startDir)
}

func readEnvAmosConfigPath(v *viper.Viper) error {
	atmosPath := envConfigPath()
	if atmosPath == "" {
		return nil
	}
	log.Trace("Checking for atmos.yaml from ATMOS_CLI_CONFIG_PATH", "path", atmosPath)
	err := mergeConfig(v, atmosPath, CliConfigFileName, true)
	if err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if errors.As(err, &configFileNotFoundError) {
			log.Debug("config not found ENV var "+AtmosCliConfigPathEnvVar, "file", atmosPath)
			return nil
		}
		return err
	}
	log.Trace("Found config ENV", AtmosCliConfigPathEnvVar, atmosPath)

	return nil
}

func readAtmosConfigCli(v *viper.Viper, atmosCliConfigPath string) error {
	if len(atmosCliConfigPath) == 0 {
		return nil
	}
	err := mergeConfig(v, atmosCliConfigPath, CliConfigFileName, true)
	var configNotFoundErr viper.ConfigFileNotFoundError
	if errors.As(err, &configNotFoundErr) {
		log.Debug("config not found", "file", atmosCliConfigPath)
		return nil
	}
	return err
}

func recoverConfigRead(v *viper.Viper, path, fileName string, readErr error) (bool, error) {
	if !canRetryWithResolvedDotenvMergeIncludes(readErr) {
		return false, nil
	}
	err := readConfigWithResolvedDotenvMergeIncludes(v, path, fileName)
	if err == nil {
		return true, nil
	}
	if guard.IsPolicyError(err) {
		return false, err
	}
	return false, nil
}

// loadConfigFile reads a configuration file and returns a temporary Viper instance with its contents.
func loadConfigFile(path string, fileName string) (*viper.Viper, error) {
	tempViper := viper.New()
	tempViper.AddConfigPath(path)
	tempViper.SetConfigName(fileName)
	tempViper.SetConfigType(yamlType)

	err := tempViper.ReadInConfig()
	if err == nil {
		return tempViper, nil
	}
	if recovered, retryErr := recoverConfigRead(tempViper, path, fileName, err); recovered || retryErr != nil {
		if retryErr != nil {
			return nil, retryErr
		}
		return tempViper, nil
	}
	// Return sentinel error unwrapped for type checking
	var configFileNotFoundError viper.ConfigFileNotFoundError
	if errors.As(err, &configFileNotFoundError) {
		return nil, err
	}
	// Wrap error with context using proper chaining.
	// This preserves the full error chain for debugging while adding our sentinel error.
	return nil, fmt.Errorf("%w: %s/%s: %w", errUtils.ErrReadConfig, path, fileName, err)
}

func canRetryWithResolvedDotenvMergeIncludes(err error) bool {
	return err != nil && strings.Contains(err.Error(), "map merge requires map or sequence of maps")
}

func readConfigWithResolvedDotenvMergeIncludes(v *viper.Viper, path, fileName string) error {
	configFile, err := findConfigFile(path, fileName)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(configFile) // configFile is resolved from Atmos config search paths.
	if err != nil {
		return err
	}
	content, err = resolveDotenvMergeIncludeKeys(configFile, content)
	if err != nil {
		return err
	}
	v.SetConfigFile(configFile)
	return v.ReadConfig(bytes.NewReader(content))
}

func findConfigFile(path, fileName string) (string, error) {
	candidates := []string{fileName}
	if filepath.Ext(fileName) == "" {
		candidates = []string{fileName + ".yaml", fileName + ".yml", fileName}
	}
	for _, candidate := range candidates {
		configFile := filepath.Join(path, candidate)
		info, err := os.Stat(configFile) // configFile is resolved from Atmos config search paths.
		if err == nil && !info.IsDir() {
			return configFile, nil
		}
	}
	return "", fmt.Errorf("%w: %q in %q", ErrResolvedConfigFileNotFound, fileName, path)
}

func resolveDotenvMergeIncludeKeys(configFile string, content []byte) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return content, err
	}

	changed, err := resolveDotenvMergeIncludeKeysInNode(configFile, &root)
	if err != nil || !changed {
		return content, err
	}

	resolved, err := yaml.Marshal(&root)
	if err != nil {
		return nil, err
	}
	return resolved, nil
}

func resolveDotenvMergeIncludeKeysInNode(configFile string, node *yaml.Node) (bool, error) {
	if node == nil {
		return false, nil
	}

	changed := false
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			valueNode := node.Content[i+1]
			if keyNode.Value != "<<" {
				continue
			}
			nodeChanged, err := resolveDotenvMergeIncludeValue(configFile, valueNode)
			if err != nil {
				return false, err
			}
			changed = changed || nodeChanged
		}
	}

	for _, child := range node.Content {
		childChanged, err := resolveDotenvMergeIncludeKeysInNode(configFile, child)
		if err != nil {
			return false, err
		}
		changed = changed || childChanged
	}
	return changed, nil
}

func resolveDotenvMergeIncludeValue(configFile string, node *yaml.Node) (bool, error) {
	if isDotenvIncludeNode(node) {
		resolvedNode, err := loadDotenvIncludeAsYAMLNode(configFile, node.Value)
		if err != nil {
			return false, err
		}
		*node = *resolvedNode
		return true, nil
	}
	if node.Kind != yaml.SequenceNode {
		return false, nil
	}

	changed := false
	for _, child := range node.Content {
		if !isDotenvIncludeNode(child) {
			continue
		}
		resolvedNode, err := loadDotenvIncludeAsYAMLNode(configFile, child.Value)
		if err != nil {
			return false, err
		}
		*child = *resolvedNode
		changed = true
	}
	return changed, nil
}

func loadDotenvIncludeAsYAMLNode(configFile, includeValue string) (*yaml.Node, error) {
	includeFile, ok := parseDotenvIncludeFile(includeValue)
	// A dotenv include is a local file: a URL-shaped target would be joined onto the config
	// directory and echoed, with any credential it carries, in the read error.
	if !ok || strings.Contains(includeFile, "://") {
		return nil, fmt.Errorf("%w: %s", u.ErrIncludeYamlFunctionInvalidFile, redactIncludeValue(includeValue))
	}
	if !filepath.IsAbs(includeFile) {
		includeFile = filepath.Join(filepath.Dir(configFile), includeFile)
	}

	if err := admitConfigInclude(configFile, includeFile); err != nil {
		return nil, err
	}
	res, err := filetype.ParseFileByExtension(os.ReadFile, includeFile)
	if err != nil {
		return nil, err
	}
	yamlBytes, err := yaml.Marshal(res)
	if err != nil {
		return nil, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(yamlBytes, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: %s", u.ErrIncludeYamlFunctionInvalidFile, redactIncludeValue(includeValue))
	}
	return doc.Content[0], nil
}

// readConfigFileContent reads the content of a configuration file.
func readConfigFileContent(configFilePath string) ([]byte, error) {
	content, err := os.ReadFile(configFilePath)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrReadConfig, configFilePath, err)
	}
	return content, nil
}

// processConfigImportsAndReapply processes imports and re-applies the original config for proper precedence.
func processConfigImportsAndReapply(path string, tempViper *viper.Viper, content []byte, runtimeBasePath string) (interface{}, error) {
	configDir := path
	configFileForIncludes := path
	if info, err := os.Stat(path); err == nil && !info.IsDir() { // path is an Atmos config path selected by the loader or tests.
		configDir = filepath.Dir(path)
	} else {
		configFileForIncludes = filepath.Join(path, AtmosConfigFileName)
	}

	content, err := resolveDotenvMergeIncludeKeys(configFileForIncludes, content)
	if err != nil {
		return nil, fmt.Errorf("%w: parse main config: %w", errUtils.ErrMergeConfiguration, err)
	}

	// Parse the main config to get its commands separately. Command entries can
	// contain YAML functions such as !include, so decode them through the
	// YAML-function path instead of raw Viper settings.
	mainCommands, err := extractCommandsWithYamlFunctionsForFile(content, configFileForIncludes)
	if err != nil {
		return nil, fmt.Errorf("%w: parse main config commands: %w", errUtils.ErrMergeConfiguration, err)
	}

	// Process default imports (e.g., .atmos.d) first.
	// These don't need the main config to be loaded.
	if err := mergeDefaultImports(configDir, tempViper); err != nil {
		if !errors.Is(err, errUtils.ErrAtmosDirConfigNotFound) {
			return nil, err
		}
		log.Debug("error process default imports", "path", configDir, "error", err)
	}
	defaultCommands := tempViper.Get(commandsKey)

	if err := mergeMainImportContext(tempViper, content); err != nil {
		return nil, err
	}

	// Process imports against the defaults so an imported !unset clears them too.
	// An empty override keeps the main file's raw commands out of this phase when
	// there are no defaults; main commands are applied after all imports below.
	if defaultCommands == nil {
		defaultCommands = []interface{}{}
	}
	tempViper.Set(commandsKey, defaultCommands)

	// Process explicit imports.
	// This will read the import paths from the config and process them.
	_, basePathSource, err := parseBasePathDeclaration(content)
	if err != nil {
		return nil, fmt.Errorf("%w: parse main config base path: %w", errUtils.ErrMergeConfiguration, err)
	}
	if _, err := mergeImports(tempViper, configDir, basePathSource, runtimeBasePath); err != nil {
		// Optional missing imports are handled by the import resolver. Setup, policy,
		// and required-import errors must never silently discard shared configuration.
		return nil, err
	}

	// Get commands after defaults and explicit imports (without main commands).
	importedCommands := tempViper.Get(commandsKey)

	// Re-apply this config file's content after processing its imports.
	// This ensures proper precedence: each config file's own settings override
	// the settings from any files it imports (directly or transitively).
	if err := tempViper.MergeConfig(bytes.NewReader(content)); err != nil {
		return nil, fmt.Errorf("%w: re-applying main config after processing imports: %w", errUtils.ErrMergeConfiguration, err)
	}

	// Defaults and imports have already merged in order. Do not merge defaults
	// again: a later imported !unset may have deliberately removed them.
	finalCommands := importedCommands

	// Add main, with main overriding all others on duplicates. Strict: the
	// directory's own atmos.yaml is authoritative for any command name it
	// defines directly, so it must not inherit a same-named command's
	// subcommands from a discovered default (e.g. an unrelated ancestor
	// project's git-root .atmos.d) just because it doesn't repeat `commands:`.
	if mainCommands != nil {
		finalCommands = mergeMainCommandArray(finalCommands, mainCommands)
	}

	if commandsAreUnset(content) {
		finalCommands = []interface{}{}
	}
	tempViper.Set(commandsKey, finalCommands)

	return finalCommands, nil
}

// marshalViperToYAML marshals a Viper instance's settings to YAML.
func marshalViperToYAML(tempViper *viper.Viper) ([]byte, error) {
	allSettings := tempViper.AllSettings()
	yamlBytes, err := yaml.Marshal(allSettings)
	if err != nil {
		return nil, errors.Join(errUtils.ErrFailedMarshalConfigToYaml, err)
	}
	return yamlBytes, nil
}

// mergeYAMLIntoViper merges YAML content into a Viper instance.
func mergeYAMLIntoViper(v *viper.Viper, configFilePath string, yamlContent []byte) error {
	v.SetConfigFile(configFilePath)
	if err := v.MergeConfig(strings.NewReader(string(yamlContent))); err != nil {
		return errors.Join(errUtils.ErrMerge, err)
	}
	return nil
}

// mergeConfig merges a config file and its imports with proper precedence.
// Each config file's settings override the settings from files it imports.
// This creates a hierarchy where the importing file always takes precedence over imported files.
func mergeConfig(v *viper.Viper, path string, fileName string, processImports bool) error {
	// Load the configuration file
	tempViper, err := loadConfigFile(path, fileName)
	if err != nil {
		return err
	}

	configFilePath := tempViper.ConfigFileUsed()
	defer mergedFilesReg.attach(v, tempViper)()

	// Read the config file's content
	content, err := readConfigFileContent(configFilePath)
	if err != nil {
		return err
	}
	content, err = resolveDotenvMergeIncludeKeys(configFilePath, content)
	if err != nil {
		return err
	}

	// Process imports if requested
	var processedCommands interface{}
	if processImports {
		processedCommands, err = processConfigImportsAndReapply(configFilePath, tempViper, content, v.GetString(runtimeBasePathOverrideKey))
		if err != nil {
			return err
		}
	}

	providersBeforeEvaluation := tempViper.GetStringMap("auth.providers")

	// Process YAML functions. Custom commands are decoded separately, anchored to this config
	// file and the project base path, so their !include paths do not depend on the working directory.
	if err := preprocessAtmosYamlFuncExceptCommands(content, tempViper, configFilePath); err != nil {
		return errors.Join(errUtils.ErrPreprocessYAMLFunctions, err)
	}
	if processImports {
		if err := mergeDeferredProvisionedIdentities(tempViper, providersBeforeEvaluation, configFilePath); err != nil {
			return err
		}
	}
	if processedCommands == nil {
		processedCommands, err = extractCommandsWithYamlFunctionsForFile(content, configFilePath)
		if err != nil {
			return errors.Join(errUtils.ErrPreprocessYAMLFunctions, err)
		}
	}

	// Marshal to YAML
	yamlBytes, err := marshalViperToYAML(tempViper)
	if err != nil {
		return err
	}

	// Merge into the main Viper instance
	if err := mergeYAMLIntoViper(v, configFilePath, yamlBytes); err != nil {
		return err
	}
	if processedCommands != nil {
		v.Set(commandsKey, processedCommands)
	}
	// The main file is applied after its imports and must be reconstructed last.
	mergedFilesReg.track(v, configFilePath, content)
	return nil
}

// shouldExcludePathForTesting checks if a directory path should be excluded from .atmos.d loading during testing.
// It compares the given directory path against a list of excluded paths from the TEST_EXCLUDE_ATMOS_D environment variable.
// Returns true if the path should be excluded, false otherwise.
func shouldExcludePathForTesting(dirPath string) bool {
	//nolint:forbidigo // TEST_EXCLUDE_ATMOS_D is specifically for test isolation, not application configuration.
	excludePaths := os.Getenv("TEST_EXCLUDE_ATMOS_D")
	if excludePaths == "" {
		return false
	}

	// Canonicalize the directory path we're checking.
	absDirPath, err := filepath.Abs(filepath.Clean(dirPath))
	if err != nil {
		absDirPath = dirPath
	}

	// Split paths using the OS-specific path list separator.
	for _, excludePath := range strings.Split(excludePaths, string(os.PathListSeparator)) {
		if excludePath == "" {
			continue
		}

		// Canonicalize the exclude path.
		absExcludePath, err := filepath.Abs(filepath.Clean(excludePath))
		if err != nil {
			continue
		}

		// Check if the current directory is within or equals the excluded path.
		// We currently only check for exact matches, but this could be extended
		// to check for containment using filepath.Rel if needed.
		pathsMatch := false
		if runtime.GOOS == "windows" {
			// Case-insensitive comparison on Windows.
			pathsMatch = strings.EqualFold(absDirPath, absExcludePath)
		} else {
			pathsMatch = absDirPath == absExcludePath
		}

		if pathsMatch {
			return true
		}
	}

	return false
}

// loadAtmosConfigsFromDirectory loads all YAML configuration files from a directory
// and merges them into the destination viper instance.
// This is used by both .atmos.d/ loading and profile loading.
//
// The directory can contain:
//   - YAML files (.yaml, .yml)
//   - Subdirectories with YAML files
//   - Special files like atmos.yaml (loaded with priority)
//
// Files are loaded in order:
//  1. Priority files (atmos.yaml) first
//  2. Sorted by depth (shallower first)
//  3. Lexicographic order within same depth
//
// Parameters:
//   - searchPattern: Glob pattern for finding files (e.g., "/path/to/dir/**/*")
//   - dst: Destination viper instance to merge configs into
//   - source: Description for error messages (e.g., ".atmos.d", "profile 'developer'")
//
// Returns error if files can't be read or YAML is invalid.
func loadAtmosConfigsFromDirectory(searchPattern string, dst *viper.Viper, source string) error {
	return loadAtmosConfigsFromDirectoryWithMerge(searchPattern, dst, source, mergeConfigFile)
}

type configFileMergeFunc func(path string, v *viper.Viper) error

func loadAtmosConfigsFromDirectoryWithMerge(searchPattern string, dst *viper.Viper, source string, mergeFile configFileMergeFunc) error {
	// Find all config files using existing search infrastructure.
	foundPaths, err := SearchAtmosConfig(searchPattern)
	if err != nil {
		return fmt.Errorf("%w: failed to search for configuration files in %s: %w", errUtils.ErrParseFile, source, err)
	}
	// No files found is not an error - just means directory is empty.
	if len(foundPaths) == 0 {
		log.Trace("No configuration files found", "source", source, "pattern", searchPattern)
		return nil
	}

	// Load and merge each file.
	for _, filePath := range foundPaths {
		if err := mergeFile(filePath, dst); err != nil {
			return fmt.Errorf("%w: failed to load configuration file from %s: %s: %w", errUtils.ErrParseFile, source, filePath, err)
		}

		log.Trace("Loaded configuration file", "path", filePath, "source", source)
	}

	log.Debug("Loaded configuration directory",
		"source", source,
		"files", len(foundPaths),
		"pattern", searchPattern)

	return nil
}

// mergeDefaultImports merges default imports (`atmos.d/`,`.atmos.d/`)
// from a specified directory into the destination configuration.
// It also searches the git/worktree root for .atmos.d with lower priority.
// Returns an error (wrapping errUtils.ErrParseFile) if a file in either
// directory fails to parse; errUtils.ErrAtmosDirConfigNotFound is returned
// when dirPath itself doesn't exist, which callers treat as non-fatal.
func mergeDefaultImports(dirPath string, dst *viper.Viper) error {
	isDir := false
	if stat, err := os.Stat(dirPath); err == nil && stat.IsDir() {
		isDir = true
	}
	if !isDir {
		return errUtils.ErrAtmosDirConfigNotFound
	}

	// Check if we should exclude .atmos.d from this directory during testing.
	if shouldExcludePathForTesting(dirPath) {
		// Silently skip without logging to avoid test output pollution.
		return nil
	}

	// Search git/worktree root FIRST (lower priority - gets overridden by config dir).
	// This enables .atmos.d to be discovered at the repo root even when running from subdirectories.
	gitRootErr := loadAtmosDFromGitRoot(dirPath, dst)

	// Search the config directory (higher priority - loaded second, overrides git root).
	log.Trace("Checking for .atmos.d in config directory", "path", dirPath)
	dirErr := loadAtmosDFromDirectory(dirPath, dst)

	return errors.Join(gitRootErr, dirErr)
}

// loadAtmosDFromGitRoot searches for .atmos.d/ at the git repository root
// and loads its configuration if different from the config directory.
func loadAtmosDFromGitRoot(dirPath string, dst *viper.Viper) error {
	absGitRoot := atmosDGitRootDir(dirPath, "")
	if absGitRoot == "" {
		return nil
	}

	log.Trace("Checking for .atmos.d in git root", "path", absGitRoot)
	return loadAtmosDFromDirectory(absGitRoot, dst)
}

// loadAtmosDFromDirectory searches for atmos.d/ and .atmos.d/ in the given directory
// and loads their configurations into the destination viper instance.
// Returns an error (wrapping errUtils.ErrParseFile) if a file in either
// directory fails to parse. Stat/permission errors on the directories
// themselves remain non-fatal and are only logged.
func loadAtmosDFromDirectory(dirPath string, dst *viper.Viper) error {
	var atmosDErr, dotAtmosDErr error

	// Search for `atmos.d/` configurations.
	atmosDPath := atmosDDirPath(dirPath, AtmosDefaultImportsDirName)
	if stat, err := os.Stat(atmosDPath); err == nil && stat.IsDir() {
		log.Debug("Found atmos.d directory, loading configurations", "path", atmosDPath)
		searchPattern := filepath.Join(atmosDPath, "**", "*")
		atmosDErr = loadAtmosConfigsFromDirectory(searchPattern, dst, "atmos.d")
	} else if err != nil && !os.IsNotExist(err) {
		log.Debug("Failed to stat atmos.d directory", "path", atmosDPath, "error", err)
	} else {
		log.Trace("No atmos.d directory found", "path", atmosDPath)
	}

	// Search for `.atmos.d` configurations.
	dotAtmosDPath := atmosDDirPath(dirPath, DotAtmosDefaultImportsDirName)
	if stat, err := os.Stat(dotAtmosDPath); err == nil && stat.IsDir() {
		log.Debug("Found .atmos.d directory, loading configurations", "path", dotAtmosDPath)
		searchPattern := filepath.Join(dotAtmosDPath, "**", "*")
		dotAtmosDErr = loadAtmosConfigsFromDirectory(searchPattern, dst, ".atmos.d")
	} else if err != nil && !os.IsNotExist(err) {
		log.Debug("Failed to stat .atmos.d directory", "path", dotAtmosDPath, "error", err)
	} else {
		log.Trace("No .atmos.d directory found", "path", dotAtmosDPath)
	}

	return errors.Join(atmosDErr, dotAtmosDErr)
}

func importBasePathDeclaration(content []byte) (bool, string, error) {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil {
		return false, "", err
	}
	if len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return false, "", nil
	}
	for i := 0; i < len(root.Content[0].Content); i += 2 {
		if root.Content[0].Content[i].Value != "base_path" {
			continue
		}
		if root.Content[0].Content[i+1].Tag == u.AtmosYamlFuncCwd {
			return true, basePathSourceRuntime, nil
		}
		return true, "", nil
	}
	return false, "", nil
}

// declaresProfilesBasePath reports whether the given config file content declares a top-level
// `profiles.base_path` key, mirroring importBasePathDeclaration's approach but walking one level
// deeper into the `profiles:` mapping. Used to track which specific --config file declared
// profiles.base_path when multiple files are given, so a relative value resolves against that
// file's directory instead of always the first --config file's (cloudposse/atmos#2867).
func declaresProfilesBasePath(content []byte) (bool, error) {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil {
		return false, err
	}
	if len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return false, nil
	}
	for i := 0; i < len(root.Content[0].Content); i += 2 {
		if root.Content[0].Content[i].Value != "profiles" {
			continue
		}
		profilesNode := root.Content[0].Content[i+1]
		if profilesNode.Kind != goyaml.MappingNode {
			return false, nil
		}
		for j := 0; j < len(profilesNode.Content); j += 2 {
			if profilesNode.Content[j].Value == "base_path" {
				return true, nil
			}
		}
		return false, nil
	}
	return false, nil
}

// parseBasePathDeclaration is a seam over importBasePathDeclaration. Call sites that
// re-parse content Viper has already validated route through it so tests can inject a
// parse failure and exercise the error-propagation path.
var parseBasePathDeclaration = importBasePathDeclaration

// ResolveConfigImportBasePath resolves a base path declared by an imported config
// file through the canonical source-aware category model (see resolveAbsolutePath).
// When the file declares no base_path, the parent's fallback base path is used.
func ResolveConfigImportBasePath(basePath, configFile, fallback string) (string, error) {
	defer perf.Track(nil, "config.ResolveConfigImportBasePath")()

	content, err := readConfigFileContent(configFile)
	if err != nil {
		return "", err
	}
	declared, source, err := importBasePathDeclaration(content)
	if err != nil {
		return "", err
	}
	if !declared {
		return fallback, nil
	}
	return resolveAbsolutePath(basePath, filepath.Dir(configFile), source)
}

// runtimeBasePathOverrideKey is an internal Viper key that carries a runtime base-path
// override (ATMOS_BASE_PATH, --base-path, or the atmos_base_path provider param) from
// LoadConfig into import resolution. It lives only on the main Viper instance, which is
// never marshaled to output, so it does not leak into merged configuration.
const runtimeBasePathOverrideKey = "__atmos_runtime_base_path_override__"

// resolveRuntimeBasePath returns the base path supplied by a runtime source, or "" when
// none is set. The AtmosBasePath struct field (--base-path flag or atmos_base_path
// provider param) takes precedence over the ATMOS_BASE_PATH environment variable, and an
// empty value is treated as unset.
func resolveRuntimeBasePath(configAndStacksInfo *schema.ConfigAndStacksInfo) string {
	if configAndStacksInfo != nil {
		if bp := strings.TrimSpace(configAndStacksInfo.AtmosBasePath); bp != "" {
			return bp
		}
	}
	//nolint:forbidigo // Read before Viper env binding, mirroring ConfigSelectionFromEnv.
	if bp := strings.TrimSpace(os.Getenv("ATMOS_BASE_PATH")); bp != "" {
		return bp
	}
	return ""
}

// effectiveImportBasePath chooses the base path and source for import resolution. A
// runtime override wins over a config-file declaration and anchors dot-prefixed values
// to the current working directory (see resolveAbsolutePath); otherwise the declared
// value and its source are used unchanged.
func effectiveImportBasePath(runtimeBasePath, declared, declaredSource string) (string, string) {
	if runtimeBasePath != "" {
		return runtimeBasePath, basePathSourceRuntime
	}
	return declared, declaredSource
}

// mergeImports processes imports from the atmos configuration and merges them into the destination configuration.
func mergeImports(dst *viper.Viper, configDir, basePathSource, runtimeBasePath string) (string, error) {
	src, err := decodeConfigForImports(dst)
	if err != nil {
		return "", err
	}

	src.Edition = resolveEditionPin(dst)

	// Inject provisioned identity imports before processing.
	if err := injectProvisionedIdentityImports(&src); err != nil {
		log.Debug("Failed to inject provisioned identity imports", "error", err)
		// Non-fatal: continue with config loading even if injection fails.
	}

	basePath, basePathSource := effectiveImportBasePath(runtimeBasePath, src.BasePath, basePathSource)
	basePathBeforeImports := basePath
	src.BasePath, err = resolveAbsolutePath(basePath, configDir, basePathSource)
	if err != nil {
		return "", err
	}
	importBasePathDir, err := processConfigImportsWithBasePathSource(&src, dst)
	if err != nil {
		return "", err
	}
	if basePathBeforeImports != "" || dst.GetString("base_path") == "" {
		return "", nil
	}
	return importBasePathDir, nil
}

// injectProvisionedIdentityImports adds provisioned identity files to the import list.
// Provisioned identities are written to XDG cache during authentication and should be
// imported BEFORE manual configuration to allow manual config to override.
func injectProvisionedIdentityImports(src *schema.AtmosConfiguration) error {
	// Check if there are any auth providers configured.
	if len(src.Auth.Providers) == 0 {
		return nil
	}

	// Get XDG cache directory for provisioned identities.
	// Uses ATMOS_XDG_CACHE_HOME or XDG_CACHE_HOME if set, otherwise ~/.cache/atmos/auth.
	// Note: xdg.GetXDGCacheDir already prepends "atmos/" to the path.
	const authSubDir = "auth"
	const authDirPerms = 0o700
	baseProvisioningDir, err := xdg.GetXDGCacheDir(authSubDir, authDirPerms)
	if err != nil {
		return fmt.Errorf("failed to get provisioning cache directory: %w", err)
	}

	// Collect provisioned identity files for each provider.
	var provisionedImports []string

	for providerName := range src.Auth.Providers {
		provisionedFile := filepath.Join(baseProvisioningDir, providerName, provisioning.ProvisionedFileName)

		// Check if provisioned file exists.
		if _, err := os.Stat(provisionedFile); err == nil {
			log.Debug("Found provisioned identities file", "provider", providerName, "file", provisionedFile)
			provisionedImports = append(provisionedImports, provisionedFile)
		}
	}

	// Inject provisioned imports BEFORE existing imports.
	// This ensures manual config (in existing imports) takes precedence over provisioned config.
	if len(provisionedImports) > 0 {
		log.Debug("Injecting provisioned identity imports", "count", len(provisionedImports))
		// Provisioned identity files are optional (fail-open): inject them as string-form imports.
		src.Import = append(schema.ConfigImportsFromPaths(provisionedImports), src.Import...)
	}

	return nil
}

// mergeConfigFile merges a new configuration file with an existing config into Viper.
// For command arrays, it appends rather than replaces to allow extending commands via imports.
func mergeConfigFile(
	path string,
	v *viper.Viper,
) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content, err = resolveDotenvMergeIncludeKeys(path, content)
	if err != nil {
		return err
	}

	// Save existing commands before merge.
	existingCommands := v.Get(commandsKey)

	// Extract commands separately because viper.MergeConfig doesn't overwrite
	// arrays. Commands are decoded through the YAML-function path so nested
	// !include/!exec values are resolved before the command tree is merged.
	newCommands, err := extractCommandsWithYamlFunctionsForFile(content, path)
	if err != nil {
		return err
	}

	// Do the normal merge for all other settings (non-array values).
	// This preserves viper's merge behavior for nested maps.
	err = v.MergeConfig(bytes.NewReader(content))
	if err != nil {
		return err
	}

	err = preprocessAtmosYamlFuncExceptCommands(content, v, path)
	if err != nil {
		return err
	}

	// Now handle command merging manually.
	// Merge commands: when duplicates exist, the file being processed (new) takes precedence.
	// This ensures local/main config can override imported/remote commands.
	if commandsAreUnset(content) {
		v.Set(commandsKey, []interface{}{})
	} else if existingCommands != nil || newCommands != nil {
		// Second parameter wins on duplicates, so new commands override existing
		merged := mergeCommandArrays(existingCommands, newCommands)
		v.Set(commandsKey, merged)
	}

	// Retain successful merges before temporary import files are removed.
	mergedFilesReg.track(v, path, content)
	return nil
}

// preprocessAtmosYamlFuncExceptCommands runs preprocessAtmosYamlFunc over everything but the
// top-level `commands` key, which extractCommandsWithYamlFunctionsForFile decodes with its own
// include scope. Git hook steps use the same step-aware decoder before generic processing.
func preprocessAtmosYamlFuncExceptCommands(content []byte, v *viper.Viper, sourceFile string) error {
	return preprocessConfigYAML(content, v, sourceFile, false)
}

func preprocessConfigYAML(content []byte, v *viper.Viper, sourceFile string, skipArtifacts bool) error {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil {
		return err
	}
	if err := rejectStarlarkTags(&root, sourceFile); err != nil {
		return err
	}
	if len(root.Content) > 0 && root.Content[0].Kind == goyaml.MappingNode {
		mapping := root.Content[0]
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == commandsKey {
				if mapping.Content[i+1].Tag == "!unset" {
					v.Set(commandsKey, []interface{}{})
				}
				mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
				break
			}
		}
	}
	evaluated, err := prepareArtifactsNode(&root, v, sourceFile, skipArtifacts)
	if err != nil {
		return err
	}
	// Process the parsed tree directly: aliases can refer to anchors under commands,
	// so serializing the filtered tree would leave dangling aliases on the next parse.
	if err := preprocessGitHookSteps(&root, v, sourceFile); err != nil {
		return err
	}
	rememberConfigOrigins(&root, sourceFile)
	if err := prepareDevcontainerKeys(&root, v); err != nil {
		return err
	}
	if err := processConfigNodeWithAuthSource(&root, v, sourceFile); err != nil {
		return err
	}
	if evaluated != nil {
		mergedFilesReg.rememberArtifacts(v, sourceFile, evaluated)
	}
	return nil
}

// prepareArtifactsNode evaluates the artifact section once and removes its function tags.
func prepareArtifactsNode(root *goyaml.Node, v *viper.Viper, sourceFile string, skip bool) (*evaluatedArtifacts, error) {
	node := findYAMLMappingPath(root, artifactsSectionKey)
	if node == nil {
		return nil, nil
	}
	if skip {
		// The profile section was already evaluated when it was merged.
		*node = goyaml.Node{Kind: goyaml.ScalarNode, Tag: "!!null", Value: "null"}
		return nil, nil
	}
	if node.Tag == "!unset" {
		return nil, nil
	}
	evaluated, err := evaluateArtifactsForLoad(node, sourceFile)
	if err != nil {
		return nil, err
	}
	if err := node.Encode(evaluated.section); err != nil {
		return nil, err
	}
	v.Set(artifactsSectionKey, evaluated.section)
	return evaluated, nil
}

// processConfigNodeWithAuthSource retains identities introduced by a whole-auth include.
// Record only its resolved data, so reconstruction preserves literal names without
// evaluating the include again or retaining Viper's dot-split identity prefixes.
func processConfigNodeWithAuthSource(root *goyaml.Node, v *viper.Viper, sourceFile string) error {
	auth := findYAMLMappingPath(root, AuthSectionName)
	includedAuth := auth != nil && auth.Kind == goyaml.ScalarNode && isIncludeTag(auth.Tag)
	if err := processNode(root, v, ""); err != nil {
		return err
	}
	if !includedAuth {
		return nil
	}
	// Decode and marshal as data: function-like strings must not become executable tags.
	var resolved any
	if err := auth.Decode(&resolved); err != nil {
		return err
	}
	content, err := goyaml.Marshal(map[string]any{AuthSectionName: resolved})
	if err != nil {
		return err
	}
	mergedFilesReg.track(v, sourceFile, content)
	return nil
}

// commandsAreUnset distinguishes explicit removal from an omitted commands block.
// An empty list cannot represent removal because imports append command lists.
func commandsAreUnset(content []byte) bool {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil || len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return false
	}
	mapping := root.Content[0]
	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == commandsKey {
			return mapping.Content[i+1].Tag == "!unset"
		}
	}
	return false
}

func extractCommandsWithYamlFunctionsForFile(content []byte, sourceFile string) (interface{}, error) {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil {
		return nil, err
	}
	if err := rejectStarlarkTags(&root, sourceFile); err != nil {
		return nil, err
	}
	if len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return nil, nil
	}

	for i := 0; i < len(root.Content[0].Content); i += 2 {
		keyNode := root.Content[0].Content[i]
		if keyNode.Value != commandsKey {
			continue
		}
		return decodeNodeWithYamlFunctionsForFile(root.Content[0].Content[i+1], sourceFile)
	}

	return nil, nil
}

func mergeConfigFileWithImports(path string, v *viper.Viper) error {
	// path is a resolved Atmos configuration/profile file path selected by the loader.
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content, err = resolveDotenvMergeIncludeKeys(path, content)
	if err != nil {
		return err
	}

	tempViper := viper.New()
	tempViper.SetConfigType(yamlType)
	tempViper.SetConfigFile(path)
	if err = tempViper.ReadConfig(bytes.NewReader(content)); err != nil {
		return err
	}

	// Read the raw `import:` value (not GetStringSlice) so object-form entries
	// (skip_if_missing, when) survive; NormalizeConfigImports accepts both forms. A malformed
	// object entry is a hard error, not a silent omission.
	imports, err := NormalizeConfigImports(tempViper.Get("import"), &schema.AtmosConfiguration{Edition: resolveEditionPin(v)})
	if err != nil {
		return err
	}
	if err := applyProfileImports(v, tempViper, path, content, imports); err != nil {
		return err
	}

	if err = mergeConfigFile(path, v); err != nil {
		return err
	}
	if len(imports) == 0 {
		return nil
	}
	if err = preprocessConfigYAML(content, tempViper, path, true); err != nil {
		return err
	}
	overlayProfileSettings(v, tempViper.AllSettings(), "")
	return nil
}

func applyProfileImports(v, tempViper *viper.Viper, path string, content []byte, imports schema.ConfigImports) error {
	if len(imports) == 0 {
		return nil
	}
	var importConfig schema.AtmosConfiguration
	if err := v.UnmarshalKey("settings", &importConfig.Settings, atmosDecodeHook(v)); err != nil {
		return err
	}
	importConfig.Import = imports
	importConfig.Edition = resolveEditionPin(v)
	_, basePathSource, sourceErr := parseBasePathDeclaration(content)
	if sourceErr != nil {
		return fmt.Errorf("%w: parse config base path: %w", errUtils.ErrMergeConfiguration, sourceErr)
	}
	basePath, basePathSource := effectiveImportBasePath(v.GetString(runtimeBasePathOverrideKey), tempViper.GetString("base_path"), basePathSource)
	var err error
	importConfig.BasePath, err = resolveAbsolutePath(basePath, filepath.Dir(path), basePathSource)
	if err != nil {
		return err
	}
	if err = processConfigImports(&importConfig, v); err != nil {
		return err
	}
	return nil
}

func overlayProfileSettings(v *viper.Viper, settings map[string]any, prefix string) {
	for key, value := range settings {
		if key == "import" || key == commandsKey || (prefix == "" && key == artifactsSectionKey) {
			continue
		}
		path := key
		if prefix != "" {
			path = prefix + yamlPathDelimiter + key
		}
		if nested, ok := value.(map[string]any); ok {
			overlayProfileSettings(v, nested, path)
			continue
		}
		v.Set(path, value)
	}
}

// mergeCommandArrays merges two command arrays, appending new commands to existing ones.
// This allows imports to extend commands rather than replace them.
// When duplicates exist based on name, the second parameter takes precedence (override behavior).
// This ensures local commands can override imported/remote commands.
func mergeCommandArrays(first, second interface{}) []interface{} {
	return mergeNormalizedCommandArrays(normalizeCommandArray(first), normalizeCommandArray(second), false)
}

// mergeMainCommandArray merges commands gathered from `.atmos.d`/imports (first)
// against a directory's own inline atmos.yaml `commands:` block (second). Unlike
// mergeCommandArrays, when second's definition of a command omits a nested
// `commands:` key, the merged result has none either -- it does not silently
// inherit a same-named command's subcommand tree from first. That matters when
// first was discovered from a git-root `.atmos.d` belonging to a different,
// unrelated outer project (e.g. this directory has no `.git` of its own and sits
// inside someone else's monorepo): the directory's own atmos.yaml is authoritative
// for any command name it defines directly, so a coincidental name collision with
// an ancestor's `.atmos.d` command must not graft that command's subcommands on.
//
// Composing multiple `.atmos.d`/import fragments of the SAME project still goes
// through the lenient mergeCommandArrays (see mergeConfigFile and
// processConfigImportsAndReapply's default/imported-commands step): a fragment
// that omits `commands:` there is expected to preserve another fragment's
// subcommands, which is how "Split commands across files" (see the
// atmos-migration skill) is meant to work. Only the boundary between discovered
// defaults and the directory's own complete atmos.yaml uses strict mode.
func mergeMainCommandArray(first, second interface{}) []interface{} {
	return mergeNormalizedCommandArrays(normalizeCommandArray(first), normalizeCommandArray(second), true)
}

func normalizeCommandArray(commands interface{}) []interface{} {
	cmdSlice := commandSlice(commands)
	if len(cmdSlice) == 0 {
		return nil
	}

	var result []interface{}
	for _, cmd := range cmdSlice {
		normalized := normalizeCommandDefinition(cmd)
		if normalized == nil {
			continue
		}
		result = mergeNormalizedCommandArrays(result, []interface{}{normalized}, false)
	}

	return result
}

func commandSlice(commands interface{}) []interface{} {
	if commands == nil {
		return nil
	}
	if cmdSlice, ok := commands.([]interface{}); ok {
		return cmdSlice
	}

	value := reflect.ValueOf(commands)
	if value.Kind() != reflect.Slice {
		return nil
	}

	result := make([]interface{}, 0, value.Len())
	for i := 0; i < value.Len(); i++ {
		result = append(result, value.Index(i).Interface())
	}
	return result
}

func normalizeCommandDefinition(cmd interface{}) interface{} {
	cmdMap, ok := cmd.(map[string]interface{})
	if !ok {
		return cmd
	}

	normalized := make(map[string]interface{}, len(cmdMap))
	for key, value := range cmdMap {
		if key == commandsKey {
			normalized[key] = normalizeCommandArray(value)
			continue
		}
		normalized[key] = value
	}

	name, ok := normalized["name"].(string)
	if !ok {
		return normalized
	}

	path := strings.Fields(name)
	if len(path) <= 1 {
		return normalized
	}

	leaf := make(map[string]interface{}, len(normalized))
	for key, value := range normalized {
		leaf[key] = value
	}
	leaf["name"] = path[len(path)-1]

	var current interface{} = leaf
	for i := len(path) - 2; i >= 0; i-- {
		current = map[string]interface{}{
			"name":      path[i],
			commandsKey: []interface{}{current},
		}
	}

	return current
}

// mergeNormalizedCommandArrays merges two already-normalized command arrays by
// name, later entries overriding earlier ones. The strict flag is forwarded to
// mergeCommandDefinitions for every name collision -- see mergeMainCommandArray
// for what it changes and why. Every current caller passes an already-deduped
// `first`/`second` (normalizeCommandArray or a prior merge step already
// resolved same-source collisions), so strict only takes effect at the
// first-vs-second boundary, which is the boundary it is meant for.
func mergeNormalizedCommandArrays(first, second []interface{}, strict bool) []interface{} {
	// Build a map of commands by name, with later entries overriding earlier ones.
	commandMap := make(map[string]interface{})
	var orderedNames []string

	// Helper function to process a command list.
	processCommands := func(commands []interface{}) {
		for _, cmd := range commands {
			name, ok := commandName(cmd)
			if !ok {
				continue
			}

			// If this name hasn't been seen before, track its order.
			if _, exists := commandMap[name]; !exists {
				orderedNames = append(orderedNames, name)
			}

			// Store or merge the command. Nested command groups are merged
			// recursively so imports can extend a shared command tree.
			if existing, exists := commandMap[name]; exists {
				commandMap[name] = mergeCommandDefinitions(existing, cmd, strict)
			} else {
				commandMap[name] = cmd
			}
		}
	}

	// Process first set (will be overridden by second if duplicates).
	processCommands(first)

	// Process second set (overrides first if duplicate names).
	processCommands(second)

	// Build result in the order commands were first seen.
	var result []interface{}
	for _, name := range orderedNames {
		if cmd, exists := commandMap[name]; exists {
			result = append(result, cmd)
		}
	}

	return result
}

// mergeCommandDefinitions deep-merges two command definitions that share a
// name, second's fields taking precedence. When strict is true and second
// does not itself define a nested `commands:` key, second is treated as a
// complete, standalone leaf command: it replaces first outright instead of
// being field-merged with it. A field-by-field merge would otherwise leave
// dangling references into first's dropped `commands:` tree (for example a
// `default:` naming a subcommand that no longer exists once `commands:` is
// gone), so strict mode does not partially merge here at all -- see
// mergeMainCommandArray for why this distinction exists. When second does
// define `commands:`, or strict is false, the normal field-by-field merge
// runs and nested `commands:` arrays are deep-merged if both sides have one.
func mergeCommandDefinitions(first, second interface{}, strict bool) interface{} {
	firstMap, ok := first.(map[string]interface{})
	if !ok {
		return second
	}
	secondMap, ok := second.(map[string]interface{})
	if !ok {
		return second
	}

	if _, secondHasCommands := secondMap[commandsKey]; strict && !secondHasCommands {
		return second
	}

	// Start with the first map's size. Avoid len(first)+len(second) here
	// because CodeQL correctly treats unchecked allocation arithmetic as a
	// potential overflow, and the map will grow if secondMap adds new keys.
	merged := make(map[string]interface{}, len(firstMap))
	for key, value := range firstMap {
		merged[key] = value
	}

	for key, value := range secondMap {
		if key == commandsKey {
			if existing, ok := merged[key]; ok {
				merged[key] = mergeCommandArrays(existing, value)
				continue
			}
		}
		merged[key] = value
	}
	return merged
}

func commandName(command interface{}) (string, bool) {
	switch cmd := command.(type) {
	case map[string]interface{}:
		name, ok := cmd["name"].(string)
		return name, ok && name != ""
	case map[interface{}]interface{}:
		name, ok := cmd["name"].(string)
		return name, ok && name != ""
	case schema.Command:
		return cmd.Name, cmd.Name != ""
	default:
		return "", false
	}
}

// loadEmbeddedConfig loads the embedded atmos.yaml configuration.
func loadEmbeddedConfig(v *viper.Viper) error {
	// Create a reader from the embedded YAML data
	reader := bytes.NewReader(embeddedConfigData)

	// Merge the embedded configuration into Viper
	if err := v.MergeConfig(reader); err != nil {
		return errors.Join(errUtils.ErrMergeEmbeddedConfig, err)
	}

	return nil
}

// caseSensitivePaths lists the YAML paths that need case preservation.
// Viper lowercases all map keys, but these sections need original case.
var caseSensitivePaths = []string{
	"ai.skills",              // Source labels preserve their declared spelling.
	envKey,                   // Environment variables (e.g., GITHUB_TOKEN)
	"templates.settings.env", // Template env variables (e.g., AWS_PROFILE)
	"auth.identities",        // Auth identity names (e.g., SuperAdmin)
}

// collectConfigSourcesForCasePreservation returns source snapshots in merge order.
// Direct callers without a tracker fall back to the main configuration file.
func collectConfigSourcesForCasePreservation(v *viper.Viper, mainConfig string) []mergedConfigSource {
	sources := mergedFilesReg.snapshot(v)
	for _, source := range sources {
		if source.path == mainConfig {
			return sources
		}
	}
	if mainConfig != "" {
		if content, err := os.ReadFile(mainConfig); err == nil {
			sources = append(sources, mergedConfigSource{path: mainConfig, content: string(content)})
		}
	}
	return sources
}

// mergeCaseMapsFromSource merges a retained source's case mappings into the accumulated result.
// Later files override earlier ones (same precedence as config merging).
func mergeCaseMapsFromSource(source mergedConfigSource, mergedCaseMaps *casemap.CaseMaps) {
	configFile, rawYAML := source.path, []byte(source.content)

	fileCaseMaps, err := casemap.ExtractFromYAML(rawYAML, caseSensitivePaths)
	if err != nil {
		log.Trace("Failed to extract case mappings", "file", configFile, "error", err)
		mergeDotenvIncludeCaseMaps(configFile, rawYAML, mergedCaseMaps)
		return
	}

	for _, path := range caseSensitivePaths {
		fileMap := fileCaseMaps.Get(path)
		if fileMap == nil {
			continue
		}
		existingMap := mergedCaseMaps.Get(path)
		if existingMap == nil {
			existingMap = make(casemap.CaseMap)
		}
		for k, v := range fileMap {
			existingMap[k] = v
		}
		mergedCaseMaps.Set(path, existingMap)
	}

	mergeRecursiveEnvCaseKeys(rawYAML, mergedCaseMaps)
	mergeRecursiveStepCaseKeys(rawYAML, mergedCaseMaps)
	mergeDotenvIncludeCaseMaps(configFile, rawYAML, mergedCaseMaps)
}

// mergeRecursiveEnvCaseKeys folds env-var key casing from nested `env:` blocks
// (custom-command and step-level) into the shared "env" case map, so they restore
// the same way the top-level `env:` section does.
func mergeRecursiveEnvCaseKeys(rawYAML []byte, mergedCaseMaps *casemap.CaseMaps) {
	envKeys, err := casemap.CollectEnvKeysRecursive(rawYAML)
	if err != nil || len(envKeys) == 0 {
		return
	}
	existingMap := mergedCaseMaps.Get(envKey)
	if existingMap == nil {
		existingMap = make(casemap.CaseMap)
	}
	for k, v := range envKeys {
		existingMap[k] = v
	}
	mergedCaseMaps.Set(envKey, existingMap)
}

// Case map paths for the user-defined keys of step `vars:` and `outputs:` mappings. They are kept
// apart from the shared "env" map because a name is only unique within its own mapping.
const (
	stepVarsCaseKey    = "steps.vars"
	stepOutputsCaseKey = "steps.outputs"
)

// mergeRecursiveStepCaseKeys folds the authored key case of every `vars:` and `outputs:` mapping
// (for example an `env` step's `SHARED_VAR` or a step's `myOutput`) into their case maps. Viper
// lowercases map keys while merging step lists, so without it later steps cannot see those names.
func mergeRecursiveStepCaseKeys(rawYAML []byte, mergedCaseMaps *casemap.CaseMaps) {
	for field, path := range map[string]string{"vars": stepVarsCaseKey, "outputs": stepOutputsCaseKey} {
		keys, err := casemap.CollectKeysRecursive(rawYAML, field)
		if err != nil || len(keys) == 0 {
			continue
		}
		existingMap := mergedCaseMaps.Get(path)
		if existingMap == nil {
			existingMap = make(casemap.CaseMap)
		}
		for k, v := range keys {
			existingMap[k] = v
		}
		mergedCaseMaps.Set(path, existingMap)
	}
}

// populateLegacyIdentityCaseMap copies auth.identities case mappings to the legacy IdentityCaseMap field.
func populateLegacyIdentityCaseMap(caseMaps *casemap.CaseMaps, atmosConfig *schema.AtmosConfiguration) {
	identityCaseMap := caseMaps.Get("auth.identities")
	if identityCaseMap == nil {
		return
	}
	if atmosConfig.Auth.IdentityCaseMap == nil {
		atmosConfig.Auth.IdentityCaseMap = make(map[string]string)
	}
	for k, v := range identityCaseMap {
		atmosConfig.Auth.IdentityCaseMap[k] = v
	}
}

// atmosDecodeHook returns the combined decode hooks for Atmos configuration unmarshaling.
// This includes:
// - The shared duration hook (pkg/duration) and the default StringToSliceHookFunc
// - Custom TasksDecodeHook for flexible command steps parsing (strings or structs).
func atmosDecodeHook(configs ...*viper.Viper) viper.DecoderConfigOption {
	strict := true
	if len(configs) > 0 {
		var err error
		strict, err = u.ExplicitYAMLTags(&schema.AtmosConfiguration{Edition: resolveEditionPin(configs[0])})
		if err != nil {
			return viper.DecodeHook(func(_ reflect.Type, _ reflect.Type, _ any) (any, error) { return nil, err })
		}
	}
	return viper.DecodeHook(getAtmosDecodeHookFunc(strict))
}

// getAtmosDecodeHookFunc returns the decode hook function used for Atmos config unmarshaling.
// Extracted as a separate function to allow reuse in both Viper and mapstructure contexts.
func getAtmosDecodeHookFunc(strict ...bool) mapstructure.DecodeHookFunc {
	return mapstructure.ComposeDecodeHookFunc(
		duration.DecodeHook(),
		terraformConfigurationDecodeHook(),
		schema.RetryConfigDecodeHook(),
		mapstructure.StringToSliceHookFunc(SliceSeparator),
		commandEnvMapDecodeHook(),
		schema.SkillRefDecodeHook(),
		condition.DecodeHook(strict...),
		schema.ConfigImportsDecodeHook(),
		schema.WorkflowStepDecodeHook(),
		schema.TasksDecodeHook(strict...),
		schema.UnitDependencyDecodeHook(),
	)
}

func commandEnvMapDecodeHook() mapstructure.DecodeHookFuncType {
	commandEnvSliceType := reflect.TypeOf([]schema.CommandEnv{})

	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if to != commandEnvSliceType || from.Kind() != reflect.Map {
			return data, nil
		}

		envMap, ok := commandEnvMapFromAny(data)
		if !ok {
			return data, nil
		}

		keys := make([]string, 0, len(envMap))
		for key := range envMap {
			keys = append(keys, key)
		}
		slices.Sort(keys)

		result := make([]schema.CommandEnv, 0, len(keys))
		for _, key := range keys {
			envVar, err := commandEnvFromMapEntry(key, envMap[key])
			if err != nil {
				return nil, err
			}
			result = append(result, envVar)
		}
		return result, nil
	}
}

func commandEnvMapFromAny(data any) (map[string]any, bool) {
	mapValue := reflect.ValueOf(data)
	if mapValue.Kind() != reflect.Map {
		return nil, false
	}

	envMap := make(map[string]any, mapValue.Len())
	for _, mapKey := range mapValue.MapKeys() {
		key, ok := mapKey.Interface().(string)
		if !ok {
			return nil, false
		}
		envMap[key] = mapValue.MapIndex(mapKey).Interface()
	}
	return envMap, true
}

func commandEnvFromMapEntry(key string, value any) (schema.CommandEnv, error) {
	envVar := schema.CommandEnv{Key: key}
	switch v := value.(type) {
	case nil:
		return envVar, nil
	case string:
		envVar.Value = v
		return envVar, nil
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		envVar.Value = fmt.Sprint(v)
		return envVar, nil
	case map[string]any:
		return commandEnvFromValueMap(envVar, v), nil
	case map[string]string:
		valueMap := make(map[string]any, len(v))
		for mapKey, mapValue := range v {
			valueMap[mapKey] = mapValue
		}
		return commandEnvFromValueMap(envVar, valueMap), nil
	case map[any]any:
		valueMap := make(map[string]any, len(v))
		for mapKey, mapValue := range v {
			stringKey, ok := mapKey.(string)
			if !ok {
				return envVar, fmt.Errorf("%w for %q: %T", errUnsupportedCommandEnvValueKey, key, mapKey)
			}
			valueMap[stringKey] = mapValue
		}
		return commandEnvFromValueMap(envVar, valueMap), nil
	default:
		return envVar, fmt.Errorf("%w for %q: %T", errUnsupportedCommandEnvValue, key, value)
	}
}

func commandEnvFromValueMap(envVar schema.CommandEnv, value map[string]any) schema.CommandEnv {
	if rawValue, ok := value["value"]; ok && rawValue != nil {
		envVar.Value = fmt.Sprint(rawValue)
	}
	if rawValueCommand, ok := commandEnvValueCommand(value); ok && rawValueCommand != nil {
		envVar.ValueCommand = fmt.Sprint(rawValueCommand)
	}
	return envVar
}

func commandEnvValueCommand(value map[string]any) (any, bool) {
	for _, key := range []string{"valueCommand", "valuecommand", "value_command"} {
		if raw, ok := value[key]; ok {
			return raw, true
		}
	}
	return nil, false
}

// preserveCaseSensitiveMaps extracts original case for registered paths from raw YAML files.
// This creates a mapping that can be used to restore original case when accessing these maps.
// It processes all merged config files (main config + imports) with later files taking precedence.
// This function operates on a best-effort basis - errors are logged but don't fail config loading.
func preserveCaseSensitiveMaps(v *viper.Viper, atmosConfig *schema.AtmosConfiguration) {
	restoreDevcontainerKeys(atmosConfig.Devcontainer)
	restoreMCPEnvironmentKeys(atmosConfig.MCP.Servers)
	sources := collectConfigSourcesForCasePreservation(v, v.ConfigFileUsed())
	if len(sources) == 0 {
		return
	}

	mergedCaseMaps := casemap.New()
	for _, source := range sources {
		mergeCaseMapsFromSource(source, mergedCaseMaps)
	}

	atmosConfig.CaseMaps = mergedCaseMaps
	populateLegacyIdentityCaseMap(mergedCaseMaps, atmosConfig)
	if mapping := mergedCaseMaps.Get("ai.skills"); len(mapping) > 0 {
		restored := make(map[string]*schema.AISkillConfig, len(atmosConfig.AI.Skills))
		for key, value := range atmosConfig.AI.Skills {
			if original, ok := mapping[strings.ToLower(key)]; ok {
				key = original
			}
			restored[key] = value
		}
		atmosConfig.AI.Skills = restored
	}

	log.Trace("Preserved case-sensitive map keys", "paths", caseSensitivePaths, "files_processed", len(sources))
}

// promoteAtmosEnvFromConfig promotes ATMOS_-prefixed keys from the base config `env:`
// section into the process environment so Atmos itself honors them (notably ATMOS_PROFILE).
// The `env:` section is read with original key case preserved, because viper lowercases
// map keys but environment variable names are case-sensitive.
func promoteAtmosEnvFromConfig(v *viper.Viper) {
	defer perf.Track(nil, "config.promoteAtmosEnvFromConfig")()

	envMap := caseSensitiveEnvFromViper(v)
	if promoted := envpkg.PromoteAtmosEnv(envMap); len(promoted) > 0 {
		log.Debug("Promoted ATMOS_* env vars from config 'env' section", "keys", promoted)
	}
}

// caseSensitiveEnvFromViper returns the `env:` section from viper with original key case
// restored from the source config files (including dotenv files included via `!include`).
// Returns nil when there is no `env:` section.
func caseSensitiveEnvFromViper(v *viper.Viper) map[string]string {
	lower := v.GetStringMapString(envKey)
	if len(lower) == 0 {
		return nil
	}

	caseMaps := casemap.New()
	for _, source := range collectConfigSourcesForCasePreservation(v, v.ConfigFileUsed()) {
		mergeCaseMapsFromSource(source, caseMaps)
	}
	envCase := caseMaps.Get(envKey)

	result := make(map[string]string, len(lower))
	for lowerKey, value := range lower {
		key := lowerKey
		if original, ok := envCase[lowerKey]; ok {
			key = original
		}
		result[key] = value
	}
	return result
}

func extractEnvMapsFromViper(v *viper.Viper, atmosConfig *schema.AtmosConfiguration) {
	// Manually extract top-level env fields to avoid mapstructure tag collision.
	// Both AtmosConfiguration.Env and Command.Env use "env" but with different types
	// (map[string]string vs []CommandEnv), causing mapstructure to silently drop Commands.
	// Using mapstructure:"-" on the Env fields and extracting manually here fixes this.
	if envMap := v.GetStringMapString(envKey); len(envMap) > 0 {
		atmosConfig.Env = envMap
	}
	if envMap := v.GetStringMapString("templates.settings.env"); len(envMap) > 0 {
		atmosConfig.Templates.Settings.Env = envMap
	}
}

func restoreCaseSensitiveEnvMaps(atmosConfig *schema.AtmosConfiguration) {
	if caseSensitiveEnv := atmosConfig.GetCaseSensitiveMap(envKey); len(caseSensitiveEnv) > 0 {
		atmosConfig.Env = caseSensitiveEnv
	}
	if caseSensitiveEnv := atmosConfig.GetCaseSensitiveMap("templates.settings.env"); len(caseSensitiveEnv) > 0 {
		atmosConfig.Templates.Settings.Env = caseSensitiveEnv
	}
	restoreCaseSensitiveCommandEnvMaps(atmosConfig)
	for _, hook := range atmosConfig.Git.Hooks {
		restoreGitHookStepEnv(hook.Steps, atmosConfig.CaseMaps)
	}
}

func restoreCaseSensitiveCommandEnvMaps(atmosConfig *schema.AtmosConfiguration) {
	if atmosConfig.CaseMaps == nil {
		return
	}
	envCaseMap := atmosConfig.CaseMaps.Get(envKey)
	if len(envCaseMap) == 0 {
		return
	}
	restoreCaseSensitiveCommandEnvKeys(atmosConfig.Commands, envCaseMap)
}

func restoreCaseSensitiveCommandEnvKeys(commands []schema.Command, envCaseMap casemap.CaseMap) {
	for i := range commands {
		for j := range commands[i].Env {
			if key, ok := envCaseMap[strings.ToLower(commands[i].Env[j].Key)]; ok {
				commands[i].Env[j].Key = key
			}
		}
		restoreCaseSensitiveCommandEnvKeys(commands[i].Commands, envCaseMap)
	}
}

func mergeDotenvIncludeCaseMaps(configFile string, rawYAML []byte, mergedCaseMaps *casemap.CaseMaps) {
	var root yaml.Node
	if err := yaml.Unmarshal(rawYAML, &root); err != nil {
		log.Trace("Failed to parse YAML for dotenv include case mappings", "file", configFile, "error", err)
		return
	}

	for _, path := range []string{envKey, "templates.settings.env"} {
		node := findYAMLPathNode(&root, strings.Split(path, yamlPathDelimiter))
		mergeDotenvIncludeCaseMapFromNode(configFile, path, node, mergedCaseMaps)
	}
}

func findYAMLPathNode(node *yaml.Node, parts []string) *yaml.Node {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		return findYAMLPathNode(node.Content[0], parts)
	}
	if len(parts) == 0 {
		return node
	}
	if node.Kind != yaml.MappingNode {
		return nil
	}
	currentPart := parts[0]
	remainingParts := []string(nil)
	if len(parts) > 1 {
		remainingParts = parts[1:]
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == currentPart {
			return findYAMLPathNode(node.Content[i+1], remainingParts)
		}
	}
	return nil
}

func mergeDotenvIncludeCaseMapFromNode(configFile, path string, node *yaml.Node, mergedCaseMaps *casemap.CaseMaps) {
	if node == nil {
		return
	}
	if isDotenvIncludeNode(node) {
		mergeDotenvIncludeCaseMap(configFile, path, node.Value, mergedCaseMaps)
		return
	}
	if node.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i < len(node.Content); i += 2 {
		keyNode := node.Content[i]
		valueNode := node.Content[i+1]
		if keyNode.Value != "<<" {
			mergeCaseMapKey(path, keyNode.Value, mergedCaseMaps)
			continue
		}
		if isDotenvIncludeNode(valueNode) {
			mergeDotenvIncludeCaseMap(configFile, path, valueNode.Value, mergedCaseMaps)
		}
		if valueNode.Kind == yaml.SequenceNode {
			for _, child := range valueNode.Content {
				if isDotenvIncludeNode(child) {
					mergeDotenvIncludeCaseMap(configFile, path, child.Value, mergedCaseMaps)
				}
			}
		}
	}
}

func mergeCaseMapKey(path, key string, mergedCaseMaps *casemap.CaseMaps) {
	if key == "" {
		return
	}
	caseMap := mergedCaseMaps.Get(path)
	if caseMap == nil {
		caseMap = make(casemap.CaseMap)
	}
	caseMap[strings.ToLower(key)] = key
	mergedCaseMaps.Set(path, caseMap)
}

func isDotenvIncludeNode(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.Tag == u.AtmosYamlFuncInclude
}

func mergeDotenvIncludeCaseMap(configFile, path, includeValue string, mergedCaseMaps *casemap.CaseMaps) {
	includeFile, ok := parseDotenvIncludeFile(includeValue)
	if !ok {
		return
	}
	if !filepath.IsAbs(includeFile) {
		includeFile = filepath.Join(filepath.Dir(configFile), includeFile)
	}

	if err := admitConfigInclude(configFile, includeFile); err != nil {
		return
	}
	data, err := os.ReadFile(includeFile)
	if err != nil {
		log.Trace("Skipping dotenv include case map extraction for unreadable file", "file", includeFile, "error", err)
		return
	}
	envMap, err := godotenv.UnmarshalBytes(data)
	if err != nil {
		log.Trace("Skipping dotenv include case map extraction for invalid dotenv file", "file", includeFile, "error", err)
		return
	}

	for key := range envMap {
		mergeCaseMapKey(path, key, mergedCaseMaps)
	}
}

func parseDotenvIncludeFile(includeValue string) (string, bool) {
	parsed, err := parser.ParseInclude(includeValue)
	if err != nil {
		return "", false
	}
	includeFile := parsed.Path
	if includeFile == "" {
		return "", false
	}
	ext := filetype.GetFileExtension(filetype.ExtractFilenameFromPath(includeFile))
	return includeFile, ext == ".env"
}

// fixAuthIdentities reconstructs identities from retained YAML without Viper's
// dot-splitting. Merge raw maps before decoding so partial overrides preserve
// imported fields, including explicit false and other zero-value overrides.
func fixAuthIdentities(v *viper.Viper, atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "config.fixAuthIdentities")()

	identityMaps := make(map[string]map[string]any)
	for _, source := range collectConfigSourcesForCasePreservation(v, v.ConfigFileUsed()) {
		mergeAuthIdentitiesFromSource(source, identityMaps)
	}

	mergedIdentities := make(map[string]schema.Identity)
	for name, identityData := range identityMaps {
		// Keep fields resolved from whole-auth expressions, which raw source traversal cannot see.
		identity := atmosConfig.Auth.Identities[name]
		decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
			Result:           &identity,
			WeaklyTypedInput: true,
			DecodeHook:       getAtmosDecodeHookFunc(),
		})
		if err != nil {
			log.Trace("Failed to create decoder for identity", "name", name, "error", err)
			continue
		}
		if err := decoder.Decode(identityData); err != nil {
			log.Warn("Failed to decode identity", "name", name, "error", err)
			if existing, ok := atmosConfig.Auth.Identities[name]; ok {
				mergedIdentities[name] = existing
			}
			continue
		}
		mergedIdentities[name] = identity
	}

	// Replace the incorrectly parsed identities with the correctly parsed ones.
	if len(mergedIdentities) > 0 {
		atmosConfig.Auth.Identities = mergedIdentities
	}
	return nil
}

// mergeAuthIdentitiesFromSource preserves literal identity names and YAML functions.
func mergeAuthIdentitiesFromSource(source mergedConfigSource, identities map[string]map[string]any) {
	var rawNode goyaml.Node
	if err := goyaml.Unmarshal([]byte(source.content), &rawNode); err != nil {
		log.Trace("Failed to parse YAML for identity extraction", "file", source.path, "error", err)
		return
	}
	identitiesNode := findYAMLMappingPath(&rawNode, "auth", "identities")
	if identitiesNode == nil || identitiesNode.Kind != goyaml.MappingNode {
		return
	}
	for i := 0; i < len(identitiesNode.Content); i += 2 {
		name := strings.ToLower(identitiesNode.Content[i].Value)
		raw, err := decodeNodeWithYamlFunctionsForFile(identitiesNode.Content[i+1], source.path)
		if err != nil {
			log.Trace("Failed to process YAML functions for identity", "name", name, "error", err)
			continue
		}
		identityData, ok := raw.(map[string]any)
		if !ok {
			log.Trace("Skipping invalid identity", "name", name, "file", source.path)
			continue
		}
		merged, err := merge.MergeWithOptions(nil, []map[string]any{identities[name], identityData}, false, false)
		if err != nil {
			log.Trace("Failed to merge identity", "name", name, "error", err)
			continue
		}
		identities[name] = merged
	}
}

// findYAMLMappingPath walks a YAML document or mapping node to the node reached by
// following the given sequence of mapping keys, returning nil if any key along the
// path is missing or a non-mapping node is encountered before the path is consumed.
func findYAMLMappingPath(node *goyaml.Node, path ...string) *goyaml.Node {
	if node == nil {
		return nil
	}
	if node.Kind == goyaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		return findYAMLMappingPath(node.Content[0], path...)
	}
	if len(path) == 0 {
		return node
	}
	if node.Kind != goyaml.MappingNode {
		return nil
	}
	head, tail := path[0], path[1:]
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == head {
			return findYAMLMappingPath(node.Content[i+1], tail...)
		}
	}
	return nil
}

// uniqueProfileNames keeps the names exactly as typed, drops blanks and duplicates, and preserves
// activation order. The result is never nil.
func uniqueProfileNames(names []string) []string {
	result := make([]string, 0, len(names))
	for _, name := range names {
		if name != "" && !slices.Contains(result, name) {
			result = append(result, name)
		}
	}
	return result
}
